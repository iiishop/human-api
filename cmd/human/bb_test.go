package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBBCLI(t *testing.T) {
	const secret = "synthetic-cli-secret"
	const self = "10000001"
	const peer = "10000002"
	var mu sync.Mutex
	n := 0
	fail := true
	var reply obj
	ack := make(chan bool, 1)
	uploaded := make(chan bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/media":
			file, meta, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			file.Close()
			enc.Encode(obj{"media_id": "sheet", "byte_size": meta.Size})
		case "/messages/attachments":
			n++
			enc.Encode(obj{"id": fmt.Sprint(n), "position": n, "kind": "attachment", "sender_account": self, "target_account": peer})
		case "/auth/login":
			enc.Encode(obj{"account": self, "token": secret})
		case "/messages":
			var p struct{ Content []struct{ Text string } }
			if json.NewDecoder(r.Body).Decode(&p) != nil || len(p.Content) != 1 {
				t.Error("invalid request")
				return
			}
			text := p.Content[0].Text
			n++
			id := fmt.Sprint(n)
			enc.Encode(obj{"id": id, "position": n, "kind": "body", "sender_account": self, "target_account": peer})
			if strings.Contains(text, "Review") {
				select {
				case uploaded <- true:
				default:
					t.Error("duplicate review")
				}
			}
			if strings.Contains(text, "Proceed") {
				n++
				reply = obj{"id": fmt.Sprint(n), "position": n, "kind": "body", "sender_account": peer, "target_account": self, "reply_to": obj{"message_id": id, "sender_account": self}, "content": []obj{{"type": "text", "text": "yes"}}}
			}
			if strings.Contains(text, "已批准") {
				select {
				case ack <- true:
				default:
					t.Error("duplicate")
				}
			}
		case "/conversations/" + peer + "/messages":
			if fail {
				fail = false
				http.Error(w, secret, 503)
				return
			}
			if reply != nil {
				enc.Encode(obj{"items": []obj{reply}})
			} else {
				enc.Encode(obj{"items": []obj{}})
			}
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	for k, v := range map[string]string{"MODE": "server", "ACCOUNT": self, "PEER": peer, "PASSWORD": secret, "URL": server.URL} {
		t.Setenv("HUMAN_BB_"+k, v)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("console"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HUMAN_WEB_DIR", dir)
	s := start(t)
	consoleReview(t, s, dir, uploaded)
	out, e := s.cmd("channel", "test", "bb", "--db", s.path).CombinedOutput()
	if e != nil || strings.Contains(string(out), secret) || decode(t, out)["sent"] != true {
		t.Fatal("test message", e)
	}
	code, b := call("GET", s.url+"/api/channels", nil)
	if code != 200 || strings.Contains(string(b), secret) || strings.Contains(string(b), server.URL) {
		t.Fatal("configuration exposure")
	}
	if code, _ := call("PUT", s.url+"/api/channels/bb", obj{"type": "webhook", "url": server.URL, "enabled": true}); code != 403 {
		t.Fatal("managed route replaced")
	}
	out, e = s.cmd("confirm", "Proceed", "--channel", "bb,local", "--timeout", "8s").CombinedOutput()
	if e != nil || strings.Contains(string(out), secret) || decode(t, out)["answered_via"] != "bb" {
		t.Fatal("CLI response", e)
	}
	path := s.url + "/api/requests/" + decode(t, out)["id"].(string)
	if code, _ := call("POST", path+"/respond", obj{"action": "reject"}); code != 409 {
		t.Fatal("late response", code)
	}
	if code, b := call("GET", path, nil); code != 200 || decode(t, b)["answered_via"] != "bb" || decode(t, b)["response_json"].(obj)["action"] != "approve" {
		t.Fatal("wrong winner")
	}
	select {
	case <-ack:
	case <-time.After(3 * time.Second):
		t.Fatal("missing resolution")
	}
	if code, _ := call("POST", s.url+"/api/channels/bb/test", nil); code != 200 {
		t.Fatal("BB test card", code)
	}
	if code, b := call("PATCH", s.url+"/api/channels/bb", obj{"enabled": false}); code != 200 || decode(t, b)["instances"].(obj)["bb"].(obj)["enabled"] != false {
		t.Fatal("disable BB", code)
	}
	for _, path := range []string{s.path, s.path + "-wal"} {
		b, e = os.ReadFile(path)
		if e != nil || strings.Contains(string(b), secret) {
			t.Fatal("database check", e)
		}
	}
}
