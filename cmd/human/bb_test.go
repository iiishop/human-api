package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		enc := json.NewEncoder(w)
		switch r.URL.Path {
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
	s := start(t)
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
	out, e = s.cmd("confirm", "Proceed", "--channel", "bb", "--timeout", "8s").CombinedOutput()
	if e != nil || strings.Contains(string(out), secret) || decode(t, out)["answered_via"] != "bb" {
		t.Fatal("CLI response", e)
	}
	select {
	case <-ack:
	case <-time.After(3 * time.Second):
		t.Fatal("missing resolution")
	}
	for _, path := range []string{s.path, s.path + "-wal"} {
		b, e = os.ReadFile(path)
		if e != nil || strings.Contains(string(b), secret) {
			t.Fatal("database check", e)
		}
	}
}
