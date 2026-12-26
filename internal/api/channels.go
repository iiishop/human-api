package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

type tester interface {
	TestCard(context.Context, core.Config, string) error
}

func managed(a core.ChannelAdapter) bool {
	m, ok := a.(interface{ Managed() bool })
	return ok && m.Managed()
}

func revision(c core.Config) string {
	c.Secret = ""
	b, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, e := s.Store.Channels()
	if e != nil {
		send(w, nil, e)
		return
	}
	n := r.PathValue("name")
	old, exists := all[n]
	if match := r.Header.Get("If-Match"); match != "" && (!exists || match != revision(old)) {
		send(w, nil, core.Conflict)
		return
	}
	if r.Header.Get("If-None-Match") == "*" && exists {
		send(w, nil, core.Conflict)
		return
	}
	switch r.Method {
	case "POST":
		t, ok := s.Registry[old.Type].(tester)
		if !exists {
			send(w, nil, sql.ErrNoRows)
			return
		}
		if !ok || !old.Enabled {
			send(w, nil, core.Invalid)
			return
		}
		s.testChannel(w, r, t, n, old)
		return
	case "PATCH", "PUT":
		c, e := s.updateConfig(r, n, all)
		if e != nil {
			send(w, nil, e)
			return
		}
		all[n] = c
	}
	types := map[string]any{}
	for name, a := range s.Registry {
		_, test := a.(tester)
		types[name] = map[string]any{"capabilities": a.Capabilities(), "schema": a.ConfigSchema(), "managed": managed(a), "multiple": name != "local" && !managed(a), "test": test}
	}
	instances := map[string]any{}
	for name, c := range all {
		a := s.Registry[c.Type]
		target := ""
		if v, ok := a.(interface{ Target() string }); ok {
			target = v.Target()
		} else if u, err := url.Parse(c.URL); err == nil && u.Host != "" {
			target = u.Scheme + "://" + u.Host + "/…"
		}
		last, e := s.Store.State("channel-test/"+name, revision(c))
		if e != nil {
			send(w, nil, e)
			return
		}
		view := map[string]any{"type": c.Type, "enabled": c.Enabled, "target": target, "revision": revision(c), "secret_configured": c.SecretEnv != "" || managed(a), "available": a != nil, "requires_reconfiguration": c.Legacy}
		if last != "" {
			view["last_test"] = json.RawMessage(last)
		}
		instances[name] = view
	}
	send(w, map[string]any{"instances": instances, "types": types}, nil)
}

func (s *Server) updateConfig(r *http.Request, n string, all store.Routes) (core.Config, error) {
	old, exists := all[n]
	var c core.Config
	if r.Method == "PATCH" {
		var change struct {
			Enabled *bool `json:"enabled"`
		}
		if !exists {
			return c, sql.ErrNoRows
		}
		if parse(r.Body, &change) != nil || change.Enabled == nil {
			return c, core.Invalid
		}
		if old.Legacy {
			return c, core.Invalid
		}
		c = old
		c.Enabled = *change.Enabled
	} else {
		var input struct {
			core.Config
			Clear bool `json:"clear_secret"`
		}
		if parse(r.Body, &input) != nil || !validName.MatchString(n) {
			return c, core.Invalid
		}
		c = input.Config
		if c.Type == "" {
			c.Type = n
		}
		if managed(s.Registry[c.Type]) || managed(s.Registry[n]) {
			return c, core.Forbidden
		}
		if c.Secret != "" || c.Receipts || exists && old.Type != c.Type || input.Clear && c.SecretEnv != "" {
			return c, core.Invalid
		}
		if c.URL == "" {
			c.URL = old.URL
		}
		if !input.Clear && c.SecretEnv == "" {
			if old.Legacy || old.SecretEnv != "" && old.URL != c.URL {
				return c, core.Invalid
			}
			c.SecretEnv = old.SecretEnv
		}
	}
	a := s.Registry[c.Type]
	if (n == "local") != (c.Type == "local") || a == nil || a.ValidateConfig(c) != nil {
		return c, core.Invalid
	}
	if !c.Enabled {
		backup := false
		for name, v := range all {
			if name != n && v.Enabled {
				backup = true
			}
		}
		if !backup {
			return c, core.Conflict
		}
	}
	if e := s.Store.Configure(n, c); e != nil {
		return c, e
	}
	if e := s.startInbound(n, c); e != nil {
		return c, e
	}
	return c, nil
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request, t tester, n string, c core.Config) {
	save := func(status string) error {
		b, _ := json.Marshal(map[string]any{"status": status, "at": time.Now().UTC()})
		return s.Store.Save("channel-test/"+n, revision(c), string(b))
	}
	if e := save("unknown"); e != nil {
		send(w, nil, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if e := t.TestCard(ctx, c, n); e != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": "delivery unconfirmed"})
		return
	}
	send(w, map[string]bool{"sent": true}, save("sent"))
}
