package store

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/iiishop/human-api/internal/core"
)

func TestRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Configure("remote", core.Config{Enabled: true, Type: "webhook"}); e != nil {
		t.Fatal(e)
	}
	q := core.Create{Kind: "choose", Title: "pick", Channels: []string{"remote"}, Options: []string{"a", "b"}, Key: "one"}
	r, e := s.Create(q)
	if e != nil {
		t.Fatal(e)
	}
	dup, e := s.Create(q)
	if e != nil || dup.ID != r.ID {
		t.Fatal(dup, e)
	}
	q.Title = "other"
	if _, e = s.Create(q); e != core.Conflict {
		t.Fatal(e)
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	d, _, e := s.Pending()
	if e != nil || d.Request.ID != r.ID {
		t.Fatal(d, e)
	}
	a := core.Reply{ID: r.ShortID, Response: core.Response{Action: "snooze", Duration: "1m"}}
	if _, e = s.Apply(a, "remote"); e != core.Forbidden {
		t.Fatal(e)
	}
	a.Token = d.Token
	x, e := s.Apply(a, "remote")
	if e != nil || x.Status != "snoozed" || x.Expires.Sub(r.Expires) != time.Minute {
		t.Fatal(x, e)
	}
	if _, e = s.Apply(a, "remote"); e != core.Forbidden {
		t.Fatal("stale token", e)
	}
	if e = s.Ack(d, true); e != nil {
		t.Fatal(e)
	}
	d, _, e = s.Pending()
	if e != nil || d.Event != "reminder" {
		t.Fatal(d, e)
	}
	a.Token = d.Token
	a.Response = core.Response{Action: "answer", Selected: []int{3}}
	if _, e = s.Apply(a, "remote"); e != core.Invalid {
		t.Fatal(e)
	}
	a.Selected = []int{2}
	if x, e = s.Apply(a, "remote"); e != nil || x.Via != "remote" {
		t.Fatal(x, e)
	}
	if _, e = s.Apply(a, "remote"); e != core.Conflict {
		t.Fatal(e)
	}
	if e = s.Skip(d); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	history, e := reopened.Audit(r.ID)
	if e != nil || len(history) != 4 || history[1].Event != "reminder" || history[2].Event != "delivered_request" || history[3].Channel != "remote" {
		t.Fatal(history, e)
	}
	delivered, e := reopened.Deliveries()
	if e != nil || len(delivered[r.ID]) != 1 || delivered[r.ID][0] != "remote" {
		t.Fatal(delivered, e)
	}
}

func TestConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	var stores []*Store
	for range 2 {
		s, e := Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		stores = append(stores, s)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			s := stores[i%2]
			r, e := s.Create(core.Create{Kind: "ask", Title: "one", Key: "same"})
			if e != nil {
				t.Error(e)
				return
			}
			_, e = s.Apply(core.Reply{ID: r.ID, Response: core.Response{Action: "answer", Text: "ok"}}, "local")
			if e != nil && e != core.Conflict {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if seq, e := stores[0].Latest(); e != nil || seq != 2 {
		t.Fatal(seq, e)
	}
}

func TestExpired(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "data.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	r, e := s.Create(core.Create{Kind: "ask", Title: "soon", Timeout: "1ns"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(core.Reply{ID: r.ID, Response: core.Response{Action: "cancel"}}, "local"); e != core.Conflict {
		t.Fatal(e)
	}
	if x, e := s.Get(r.ID); e != nil || x.Status != "expired" {
		t.Fatal(x, e)
	}
}

func TestIdempotentFiles(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "data.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q := core.Create{Kind: "review", Title: "submission", Key: "one", Attachments: []core.Attachment{{Name: "file", Data: []byte("sample")}}}
	r, e := s.Create(q)
	if e != nil {
		t.Fatal(e)
	}
	dup, e := s.Create(q)
	if e != nil || dup.ID != r.ID {
		t.Fatal("request mutated on create", e)
	}
}

func TestRetryIsolation(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q := core.Create{Kind: "ask", Title: "one"}
	r, e := s.Create(q)
	if e != nil {
		t.Fatal(e)
	}
	d, _, e := s.Pending()
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Ack(d, false); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(core.Reply{ID: r.ID, Response: core.Response{Action: "cancel"}}, "local"); e != nil {
		t.Fatal(e)
	}
	q.Title = "two"
	other, e := s.Create(q)
	if e != nil {
		t.Fatal(e)
	}
	if d, _, e = s.Pending(); e != nil || d.Request.ID != other.ID {
		t.Fatal("unrelated request blocked", e)
	}
}

func TestLegacySigningConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(`INSERT INTO channels VALUES('old','{"type":"webhook","enabled":true,"secret":"legacy-fixture","url":"https://example.invalid"}')`); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q, e := s.Create(core.Create{Kind: "ask", Title: "test"})
	if e != nil || len(q.Channels) != 1 || q.Channels[0] != "local" {
		t.Fatal(q, e)
	}
	all, e := s.Channels()
	if e != nil || all["old"].Enabled || all["old"].Secret != "" || all["old"].URL == "" {
		t.Fatal("unsafe legacy config", e)
	}
	if e = s.Configure("raw", core.Config{Type: "webhook", Secret: "legacy-fixture"}); e != core.Invalid {
		t.Fatal(e)
	}
}
