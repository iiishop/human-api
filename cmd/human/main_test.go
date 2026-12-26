package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite"
)

type obj = map[string]any

func decode(t *testing.T, b []byte) obj {
	t.Helper()
	var x obj
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return x
}

func call(method, url string, body any) (int, []byte) {
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest(method, url, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	res, e := http.DefaultClient.Do(r)
	if e != nil {
		return 0, []byte(e.Error())
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

type service struct {
	bin, url, path string
	ctx            context.Context
}

func (s service) cmd(args ...string) *exec.Cmd {
	return exec.CommandContext(s.ctx, s.bin, append(args, "--server", s.url, "--output", "json")...)
}

var buildArgs = []string{"build"}

func start(t *testing.T) service {
	d := t.TempDir()
	t.Setenv("GORACE", "halt_on_error=1 atexit_sleep_ms=0")
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(stop)
	s := service{filepath.Join(d, "human"), "", filepath.Join(d, "test.db"), ctx}
	if b, e := exec.CommandContext(ctx, "go", append(buildArgs, "-o", s.bin, ".")...).CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
	p := exec.CommandContext(ctx, s.bin, "serve", "--listen", "127.0.0.1:0", "--db", s.path)
	out, _ := p.StdoutPipe()
	var logs bytes.Buffer
	p.Stderr = &logs
	if e := p.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		stop()
		p.Wait()
		if strings.Contains(logs.String(), "synthetic-cli-secret") {
			t.Error("BB credential in server logs")
			return
		}
		if t.Name() == "TestBBCLI" && !strings.Contains(logs.String(), "BB receive failed") {
			t.Error("disconnect not exercised")
		}
		if strings.Contains(logs.String(), "DATA RACE") {
			t.Error(logs.String())
		}
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	var ready struct{ URL string }
	if e := json.NewDecoder(out).Decode(&ready); e != nil {
		t.Fatal(e)
	}
	s.url = ready.URL
	return s
}

func TestFirstResponse(t *testing.T) {
	t.Setenv("HUMAN_WEBHOOK_TEST", "synthetic")
	s := start(t)
	db, e := sql.Open("sqlite", s.path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	events := make(chan obj, 8)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte("synthetic"))
		mac.Write(b)
		if r.Header.Get("X-Human-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Error("invalid signature")
		}
		var event obj
		if json.Unmarshal(b, &event) != nil {
			t.Error("invalid event")
			return
		}
		if event["event"] == "resolution" {
			var count int
			if err := db.QueryRow("SELECT count(*) FROM changes WHERE event='resolution'").Scan(&count); err != nil || count != 1 {
				t.Errorf("broadcast before commit: %v %d", err, count)
			}
		}
		events <- event
	}))
	defer hook.Close()
	for _, name := range []string{"bridge", "witness"} {
		code, b := call("PUT", s.url+"/api/channels/"+name, obj{"type": "webhook", "enabled": true, "url": hook.URL, "secret_env": "HUMAN_WEBHOOK_TEST"})
		if code != 200 || bytes.Contains(b, []byte("synthetic")) {
			t.Fatalf("%d %s", code, b)
		}
	}
	p := s.cmd("ask", "test")
	var stdout bytes.Buffer
	p.Stdout = &stdout
	if e = p.Start(); e != nil {
		t.Fatal(e)
	}
	next := func() obj {
		select {
		case evt := <-events:
			return evt
		case <-time.After(5 * time.Second):
			t.Fatal("missing event")
			return nil
		}
	}
	event := next()
	id := event["request"].(obj)["id"].(string)
	next()
	path := s.url + "/api/requests/" + id
	callback := fmt.Sprint(s.url, "/api/channels/", event["channel"], "/inbound")
	remote := obj{"id": id, "action": "answer", "text": "remote", "access_token": event["access_token"]}
	results := make(chan int, 2)
	go func() {
		code, _ := call("POST", path+"/respond", obj{"action": "answer", "text": "local"})
		results <- code
	}()
	go func() { code, _ := call("POST", callback, remote); results <- code }()
	a, b := <-results, <-results
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatal(a, b)
	}
	if e = p.Wait(); e != nil {
		t.Fatal(e)
	}
	x := decode(t, stdout.Bytes())
	_, stored := call("GET", path, nil)
	if x["status"] != "answered" || strings.TrimSpace(string(stored)) != strings.TrimSpace(stdout.String()) {
		t.Fatal(x, string(stored))
	}
	if got := next(); got["event"] != "resolution" || got["channel"] == x["answered_via"] {
		t.Fatal(got)
	}
}

func TestCLI(t *testing.T) {
	s := start(t)
	file := filepath.Join(t.TempDir(), "synthetic.diff")
	if e := os.WriteFile(file, []byte("+test"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		args, reply []string
		code        int
		status      string
	}{
		{[]string{"ask", "why"}, []string{"respond", "--text", "ok"}, 0, "answered"},
		{[]string{"choose", "pick", "--options", "a,b,c", "--multi", "--min", "1", "--max", "2"}, []string{"respond", "--select", "1,3"}, 0, "answered"},
		{[]string{"confirm", "change", "--danger", "--diff", file}, []string{"respond", "--action", "approve"}, 0, "answered"},
		{[]string{"review", file, file, "--select", "1", "--annotate"}, []string{"respond", "--json", `{"selected":[2],"annotations":[{"index":2,"x":0.2,"y":0,"width":0.5,"height":1,"note":"edge"}]}`}, 0, "answered"},
		{[]string{"input", "notes", "--multiline", "--allow-file"}, []string{"respond", "--text", "line1\nline2", "--attach", file}, 0, "answered"},
		{[]string{"confirm", "reject"}, []string{"respond", "--action", "reject"}, 2, "rejected"},
		{[]string{"ask", "timeout", "--timeout", "150ms"}, nil, 3, "expired"},
		{[]string{"input", "cancel"}, []string{"cancel"}, 4, "cancelled"},
	} {
		t.Run(tc.args[0]+tc.status, func(t *testing.T) {
			p := s.cmd(tc.args...)
			var out bytes.Buffer
			p.Stdout = &out
			if e := p.Start(); e != nil {
				t.Fatal(e)
			}
			var expected []byte
			if tc.reply != nil {
				var id string
				for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
					code, b := call("GET", s.url+"/api/requests", nil)
					var list []obj
					if code != 200 || json.Unmarshal(b, &list) != nil {
						t.Fatal(string(b))
					}
					if len(list) > 0 && list[0]["status"] == "pending" {
						id = list[0]["id"].(string)
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if id == "" {
					t.Fatal("no pending request")
				}
				var e error
				expected, e = s.cmd(append(tc.reply, id)...).CombinedOutput()
				if e != nil {
					t.Fatal(e, string(expected))
				}
			}
			p.Wait()
			if p.ProcessState.ExitCode() != tc.code || decode(t, out.Bytes())["status"] != tc.status || expected != nil && !bytes.Equal(expected, out.Bytes()) {
				t.Fatal(p.ProcessState, out.String(), string(expected))
			}
		})
	}
}

func TestMCP(t *testing.T) {
	s := start(t)
	c := mcp.NewClient(&mcp.Implementation{Name: "integration", Version: "1"}, nil)
	session, e := c.Connect(s.ctx, &mcp.CommandTransport{Command: s.cmd("mcp")}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	list, e := session.ListTools(s.ctx, nil)
	if e != nil || len(list.Tools) != 6 {
		t.Fatal(list, e)
	}
	invoke := func(name string, args obj) obj {
		res, e := session.CallTool(s.ctx, &mcp.CallToolParams{Name: "human_" + name, Arguments: args})
		if e != nil {
			t.Fatal(e)
		}
		if res.IsError {
			t.Fatal(res.Content[0])
		}
		b, _ := json.Marshal(res.StructuredContent)
		return decode(t, b)
	}
	for _, kind := range []string{"ask", "choose", "confirm", "review", "input"} {
		args := obj{"title": "sample", "async": true}
		if kind == "choose" {
			args["options"] = []string{"a", "b"}
		}
		if kind == "review" {
			args["attachments"] = []obj{{"name": "a.diff", "data": "YQ=="}}
		}
		r := invoke(kind, args)
		id := r["id"].(string)
		if r["kind"] != kind || r["status"] != "pending" {
			t.Fatal(r)
		}
		if code, _ := call("POST", s.url+"/api/requests/"+id+"/respond", obj{"action": "reject"}); code != 200 {
			t.Fatal(code)
		}
		if x := invoke("get_status", obj{"id": id}); x["status"] != "rejected" {
			t.Fatal(x)
		}
	}
}

func TestBlockingMCP(t *testing.T) {
	s := start(t)
	c := mcp.NewClient(&mcp.Implementation{Name: "integration", Version: "1"}, nil)
	session, e := c.Connect(s.ctx, &mcp.CommandTransport{Command: s.cmd("mcp")}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			code, b := call("GET", s.url+"/api/requests", nil)
			var list []obj
			if code == 200 && json.Unmarshal(b, &list) == nil && len(list) > 0 {
				call("POST", s.url+"/api/requests/"+list[0]["id"].(string)+"/respond", obj{"action": "answer", "text": "confirmed"})
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	res, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "human_ask", Arguments: obj{"title": "blocking"}})
	if e != nil || res.IsError {
		t.Fatal(e, res)
	}
	b, _ := json.Marshal(res.StructuredContent)
	if r := decode(t, b); r["status"] != "answered" || r["response_json"].(obj)["text"] != "confirmed" {
		t.Fatal(r)
	}
}
