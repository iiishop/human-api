package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func consoleReview(t *testing.T, s service, dir string, uploaded <-chan bool) {

	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1200, 600))); err != nil {
		t.Fatal(err)
	}
	args := []string{"review"}
	for _, n := range []string{"a.png", "b.png", "c.png"} {
		path := filepath.Join(dir, n)
		if err := os.WriteFile(path, img.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	p := s.cmd(append(args, "--select", "2", "--annotate", "--timeout", "10s")...)
	var out bytes.Buffer
	p.Stdout = &out
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p.ProcessState == nil {
			p.Process.Kill()
			p.Wait()
		}
	}()
	var list []obj
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		_, b := call("GET", s.url+"/api/requests", nil)
		if json.Unmarshal(b, &list) == nil && len(list) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(list) != 1 {
		t.Fatal(list)
	}
	id := list[0]["id"].(string)
	base := s.url + "/api/requests/" + id
	if code, b := call("GET", s.url+"/r/"+id, nil); code != 200 || string(b) != "console" {
		t.Error("card", code)
	}
	if code, _ := call("GET", s.url+"/api/unknown", nil); code != 404 {
		t.Error("api fallback", code)
	}
	key := list[0]["attachments"].([]any)[2].(obj)["id"].(string)
	if code, b := call("GET", base+"/attachments/"+key, nil); code != 200 || !bytes.Equal(b, img.Bytes()) {
		t.Fatal("original", code)
	}
	select {
	case <-uploaded:
	case <-time.After(5 * time.Second):
		t.Fatal("missing BB contact sheet")
	}
	box := obj{"index": 3, "x": 0.1, "y": 0.2, "width": 0.4, "height": 0.4, "note": "加深左边缘"}
	answer := obj{"action": "answer", "selected": []int{3, 1}, "annotations": []obj{box}}
	if code, b := call("POST", base+"/respond", answer); code != 200 {
		t.Fatal(code, string(b))
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(answer)
	got, _ := json.Marshal(decode(t, out.Bytes())["response_json"])
	if !bytes.Equal(want, got) {
		t.Fatal(out.String())
	}
	if code, b := call("GET", base+"/audit", nil); code != 200 || !strings.Contains(string(b), "resolution") {
		t.Error("audit", code)
	}
}

func TestConsoleChannel(t *testing.T) {
	t.Setenv("HUMAN_WEBHOOK_TEST", "private-signing-value")
	s := start(t)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Human-Signature") == "" {
			t.Error("unsigned")
		}
		w.WriteHeader(204)
	}))
	defer hook.Close()
	path := s.url + "/api/channels/bridge"
	cfg := obj{"type": "webhook", "enabled": true, "url": hook.URL + "/private"}
	cfg["secret"] = "raw"
	if code, _ := call("PUT", path, cfg); code != 400 {
		t.Error("plaintext", code)
	}
	delete(cfg, "secret")
	cfg["secret_env"] = "HUMAN_WEBHOOK_TEST"
	if code, b := call("PUT", path, cfg); code != 200 || bytes.Contains(b, []byte("private")) {
		t.Fatal("reference", code)
	}
	if code, _ := call("POST", path+"/test", nil); code != 200 {
		t.Fatal(code)
	}
	if _, b := call("GET", s.url+"/api/requests", nil); strings.TrimSpace(string(b)) != "[]" {
		t.Fatal(string(b))
	}
	if code, _ := call("PATCH", path, obj{"enabled": false}); code != 200 {
		t.Fatal(code)
	}
	if code, _ := call("POST", path+"/test", nil); code == 200 {
		t.Fatal("disabled")
	}
}

func TestConsoleConstraints(t *testing.T) {
	s := start(t)
	b, e := s.cmd("choose", "rank", "--options", "a,b,c", "--sort", "--async").CombinedOutput()
	if e != nil {
		t.Fatal(e, string(b))
	}
	q := decode(t, b)
	if q["selection_constraints"].(obj)["ordered"] != true {
		t.Fatal(q)
	}
	path := s.url + "/api/requests/" + q["id"].(string) + "/respond"
	if code, _ := call("POST", path, obj{"action": "answer", "selected": []int{1}}); code != 400 {
		t.Fatal(code)
	}
	if code, _ := call("POST", path, obj{"action": "answer", "selected": []int{3, 1, 2}}); code != 200 {
		t.Fatal(code)
	}
}

func TestConsoleNoStaleTarget(t *testing.T) {
	t.Setenv("HUMAN_WEBHOOK_SIGN", "synthetic")
	s := start(t)
	path := s.url + "/api/channels/test_hook"
	cfg := obj{"type": "webhook", "enabled": true, "url": "http://127.0.0.1:1/a", "secret_env": "HUMAN_WEBHOOK_SIGN"}
	code, b := call("PUT", path, cfg)
	if code != 200 {
		t.Fatal(code)
	}
	rev := decode(t, b)["instances"].(obj)["test_hook"].(obj)["revision"].(string)
	delete(cfg, "secret_env")
	cfg["url"] = "http://127.0.0.1:1/b"
	if code, _ := call("PUT", path, cfg); code != 400 {
		t.Fatal("credential reused", code)
	}
	cfg["clear_secret"] = true
	if code, _ := call("PUT", path, cfg); code != 200 {
		t.Fatal(code)
	}
	req, _ := http.NewRequest("POST", path+"/test", nil)
	req.Header.Set("If-Match", rev)
	r, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	if r.StatusCode != 409 {
		t.Fatal(r.StatusCode)
	}
}
