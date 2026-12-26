package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iiishop/human-api/internal/channels"
	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

func fixture(t *testing.T) (*Server, string) {
	dir := t.TempDir()
	s, e := store.Open(filepath.Join(dir, "db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { root.Close() })
	app := &Server{Store: s, Root: root, Registry: core.Registry(channels.Local{}, channels.Webhook{})}
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	h, e := app.Start(ctx)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return app, server.URL + "/api"
}

func TestFiles(t *testing.T) {
	app, base := fixture(t)
	external := filepath.Join(t.TempDir(), "secret")
	if e := os.WriteFile(external, []byte("outside"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := app.Root.Symlink(external, "link"); e != nil {
		t.Fatal(e)
	}
	if e := app.Root.WriteFile("safe", []byte("inside"), 0600); e != nil {
		t.Fatal(e)
	}
	post := func(ct string, body io.Reader, code int) core.HumanRequest {
		t.Helper()
		res, e := http.Post(base+"/requests", ct, body)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		if res.StatusCode != code {
			t.Fatal(res.StatusCode)
		}
		var r core.HumanRequest
		if code == 200 {
			if e = json.NewDecoder(res.Body).Decode(&r); e != nil {
				t.Fatal(e)
			}
		}
		return r
	}
	for _, p := range []string{"../secret", external, "link"} {
		b, _ := json.Marshal(map[string]any{"kind": "ask", "title": "file", "paths": []string{p}})
		post("application/json", bytes.NewReader(b), 400)
	}
	post("application/json", strings.NewReader(`{"kind":"ask","title":"file","attachments":[{"name":"../file","data":"YQ=="}]}`), 400)
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("request", `{"kind":"review","title":"files","paths":["safe"]}`)
	f, _ := w.CreateFormFile("attachments", "a.diff")
	io.WriteString(f, "diff")
	w.Close()
	r := post(w.FormDataContentType(), &b, 200)
	if len(r.Attachments) != 2 {
		t.Fatal(r)
	}
	for i, a := range r.Attachments {
		for _, id := range []string{r.ID, "other"} {
			res, e := http.Get(base + "/requests/" + id + "/attachments/" + a.ID)
			if e != nil {
				t.Fatal(e)
			}
			data, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if id != r.ID && res.StatusCode != 404 || id == r.ID && string(data) != []string{"diff", "inside"}[i] {
				t.Fatal(id, string(data))
			}
		}
	}
	if core.Files([]core.Attachment{{Name: "huge", Data: make([]byte, core.MaxBytes+1)}}) == nil {
		t.Fatal("oversize")
	}
}

func TestReplayAndTicker(t *testing.T) {
	app, base := fixture(t)
	q, e := app.Store.Create(core.Create{Kind: "ask", Title: "event", Timeout: "20ms"})
	if e != nil {
		t.Fatal(e)
	}
	ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
	defer stop()
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/events", nil)
	req.Header.Set("Last-Event-ID", "0")
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	scan := bufio.NewScanner(res.Body)
	for _, status := range []string{"pending", "expired"} {
		if !scan.Scan() || !scan.Scan() || !scan.Scan() || !strings.Contains(scan.Text(), q.ID) || !strings.Contains(scan.Text(), status) || !scan.Scan() {
			t.Fatal(status, scan.Text(), scan.Err())
		}
	}
}

func TestCallbackScope(t *testing.T) {
	app, base := fixture(t)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer hook.Close()
	if e := app.Store.Configure("bridge", core.Config{Type: "webhook", URL: hook.URL, Enabled: true}); e != nil {
		t.Fatal(e)
	}
	r, e := app.Store.Create(core.Create{Kind: "ask", Title: "token", Channels: []string{"bridge"}})
	if e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/channels/bridge/inbound", "/channels/local/inbound", "/requests/" + r.ID + "/respond"} {
		res, e := http.Post(base+path, "application/json", strings.NewReader(`{"id":"`+r.ID+`","action":"answer","text":"wrong","access_token":"invalid"}`))
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatal(path, res.StatusCode)
		}
	}
	x, e := app.Store.Get(r.ID)
	if e != nil || !x.Active() {
		t.Fatal(x, e)
	}
}

func TestStaleSnooze(t *testing.T) {
	app, base := fixture(t)
	q, e := app.Store.Create(core.Create{Kind: "confirm", Title: "test"})
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []int{200, 409} {
		req, _ := http.NewRequest("POST", base+"/requests/"+q.ID+"/respond", strings.NewReader(`{"action":"snooze","duration":"30m"}`))
		req.Header.Set("If-Match", q.Updated.Format(time.RFC3339Nano))
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatal(res.StatusCode)
		}
	}
}

func TestRequiredReview(t *testing.T) {
	_, base := fixture(t)
	res, e := http.Post(base+"/requests", "application/json", strings.NewReader(`{"kind":"review","title":"required","attachments":[{"name":"pic","data":"YQ=="}],"selection_constraints":{"require_annotate":true}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	var q core.HumanRequest
	if json.NewDecoder(res.Body).Decode(&q) != nil || !q.Constraints.AllowAnnotate {
		t.Fatal(q)
	}
	for _, answer := range []string{`{"action":"answer","selected":[1]}`, `{"action":"answer","selected":[1],"annotations":[{"index":1,"x":null,"y":0,"width":1,"height":1,"note":"edge"}]}`} {
		r, e := http.Post(base+"/requests/"+q.ID+"/respond", "application/json", strings.NewReader(answer))
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 400 {
			t.Fatal(r.StatusCode)
		}
	}
}
