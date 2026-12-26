package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iiishop/human-api/internal/core"
)

func TestInFlightIsolation(t *testing.T) {
	s := start(t)
	started := make(chan struct{})
	released := make(chan struct{})
	resolved := make(chan struct{}, 1)
	var resolutions atomic.Int32
	type result struct {
		title   string
		code    int
		elapsed time.Duration
	}
	answers := make(chan result, 4)
	// The first receiver of A holds its HTTP response past both deadlines.
	// Either route may arrive first. The other route and B must stay usable.
	var first atomic.Bool
	for _, name := range []string{"a", "b", "c"} {
		var requests atomic.Int32
		hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var d core.Delivery
			if err := json.NewDecoder(r.Body).Decode(&d); err != nil || d.Channel != name {
				t.Errorf("bad delivery to %s: %v", name, err)
				return
			}
			if d.Event == "resolution" {
				select {
				case <-released:
				default:
					t.Error("resolution overtook request")
				}
				if resolutions.Add(1) == 1 {
					resolved <- struct{}{}
				} else {
					t.Error("duplicate resolution")
				}
				return
			}
			if requests.Add(1) != 1 {
				t.Errorf("duplicate request to %s", name)
				return
			}
			if d.Request.Title == "A" && first.CompareAndSwap(false, true) {

				close(started)
				time.Sleep(2 * time.Second)
				close(released)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			code, _ := call("POST", s.url+"/api/channels/"+name+"/inbound", obj{"id": d.Request.ID, "access_token": d.Token, "action": "answer", "text": name})
			select {
			case answers <- result{d.Request.Title, code, time.Since(d.Request.Created)}:
			default:
				t.Error("duplicate request")
			}
		}))
		defer hook.Close()
		if code, b := call("PUT", s.url+"/api/channels/"+name, obj{"type": "webhook", "url": hook.URL, "enabled": true}); code != 200 {
			t.Fatal(code, string(b))
		}
	}
	create := func(title string, routes ...string) string {
		code, b := call("POST", s.url+"/api/requests", obj{"kind": "ask", "title": title, "channels": routes, "timeout": "1s"})
		if code != 200 {
			t.Fatal(code, string(b))
		}
		return decode(t, b)["id"].(string)
	}
	a := create("A", "a", "b")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("slow receiver not called")
	}
	b := create("B", "c")
	seen := map[string]bool{}
	for range 2 {
		select {
		case got := <-answers:
			t.Logf("%s callback HTTP %d after %v", got.title, got.code, got.elapsed)
			if seen[got.title] || got.code != 200 {
				t.Error(got)
			}
			seen[got.title] = true
		case <-time.After(4 * time.Second):
			t.Fatal("missing callback")
		}
	}
	for _, id := range []string{a, b} {
		_, body := call("GET", s.url+"/api/requests/"+id, nil)
		if status := decode(t, body)["status"]; status != "answered" {
			t.Error(id, status)
		}
	}
	select {
	case <-resolved:
	case <-time.After(4 * time.Second):
		t.Fatal("missing ordered resolution")
	}
	if !seen["A"] || !seen["B"] {
		t.Fatal(seen)
	}
}

func TestWebhookRetryOrder(t *testing.T) {
	s := start(t)
	events := make(chan core.Delivery, 4)
	var attempts atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var d core.Delivery
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			t.Error(err)
			return
		}
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		select {
		case events <- d:
		default:
			t.Error("extra delivery")
		}
	}))
	defer hook.Close()
	if code, b := call("PUT", s.url+"/api/channels/bridge", obj{"type": "webhook", "url": hook.URL, "enabled": true}); code != 200 {
		t.Fatal(code, string(b))
	}
	code, b := call("POST", s.url+"/api/requests", obj{"kind": "ask", "title": "retry"})
	if code != 200 {
		t.Fatal(code, string(b))
	}
	id := decode(t, b)["id"].(string)
	next := func() core.Delivery {
		select {
		case d := <-events:
			return d
		case <-time.After(4 * time.Second):
			t.Fatal("missing delivery")
			return core.Delivery{}
		}
	}
	first := next()
	if code, b := call("POST", s.url+"/api/requests/"+id+"/respond", obj{"action": "answer", "text": "done"}); code != 200 {
		t.Fatal(code, string(b))
	}
	retry, resolution := next(), next()
	if first.Event != "request" || retry.Event != "request" || first.Sequence != retry.Sequence || first.Token != retry.Token || resolution.Event != "resolution" || resolution.Sequence <= retry.Sequence || attempts.Load() != 3 {
		t.Fatalf("unexpected retry order: %s %s %s", first.Event, retry.Event, resolution.Event)
	}
}
