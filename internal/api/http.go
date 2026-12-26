package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iiishop/human-api/internal/channels"
	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

type Server struct {
	Store    *store.Store
	Registry core.ChannelRegistry
	Root     *os.Root
	ctx      context.Context
	mu       sync.Mutex
	cancel   map[string]context.CancelFunc
}

func (s *Server) Start(ctx context.Context) (http.Handler, error) {
	s.ctx = ctx
	s.cancel = map[string]context.CancelFunc{}
	configs, e := s.Store.Channels()
	if e != nil {
		return nil, e
	}
	for name, c := range configs {
		if e = s.startInbound(name, c); e != nil {
			return nil, e
		}
	}
	go channels.Dispatch(ctx, s.Store, s.Registry)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if e := s.Store.Expire(); e != nil {
					log.Print(e)
				}
			}
		}
	}()
	m := http.NewServeMux()
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) { send(w, map[string]bool{"ok": true}, nil) })
	m.HandleFunc("POST /api/requests", s.create)
	m.HandleFunc("GET /api/requests", func(w http.ResponseWriter, r *http.Request) { v, e := s.Store.List(); send(w, v, e) })
	m.HandleFunc("GET /api/requests/{id}", s.get)
	m.HandleFunc("GET /api/requests/{id}/wait", s.get)
	m.HandleFunc("GET /api/events", s.events)
	m.HandleFunc("GET /api/requests/{id}/attachments/{key}", func(w http.ResponseWriter, r *http.Request) {
		data, e := s.Store.File(r.PathValue("id"), r.PathValue("key"))
		if e != nil {
			send(w, nil, e)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Write(data)
	})
	m.HandleFunc("POST /api/requests/{id}/respond", s.respond)
	m.HandleFunc("POST /api/requests/{id}/cancel", s.respond)
	m.HandleFunc("GET /api/channels", s.config)
	m.HandleFunc("PUT /api/channels/{name}", s.config)
	m.HandleFunc("POST /api/channels/{name}/inbound", s.respond)
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		if host != "localhost" && !net.ParseIP(host).IsLoopback() {
			send(w, nil, core.Forbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
		m.ServeHTTP(w, r)
	})), nil
}

func send(w http.ResponseWriter, v any, e error) {
	w.Header().Set("Content-Type", "application/json")
	if e != nil {
		code := 500
		switch {
		case errors.Is(e, core.Invalid):
			code = 400
		case errors.Is(e, core.Forbidden):
			code = 403
		case errors.Is(e, sql.ErrNoRows):
			code = 404
		case errors.Is(e, core.Conflict):
			code = 409
		default:
			log.Print(e)
			e = errors.New("internal error")
		}
		w.WriteHeader(code)
		v = map[string]string{"error": e.Error()}
	}
	json.NewEncoder(w).Encode(v)
}

func parse(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return core.Invalid
	}
	return nil
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		core.Create
		Paths []string `json:"paths,omitempty"`
	}
	var src io.Reader = r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if r.ParseMultipartForm(core.MaxBytes) != nil {
			send(w, nil, core.Invalid)
			return
		}
		src = strings.NewReader(r.FormValue("request"))
	}
	if parse(src, &in) != nil {
		send(w, nil, core.Invalid)
		return
	}
	if r.MultipartForm != nil {
		for _, part := range r.MultipartForm.File["attachments"] {
			f, e := part.Open()
			if e != nil {
				send(w, nil, e)
				return
			}
			data, e := io.ReadAll(f)
			f.Close()
			if e != nil {
				send(w, nil, e)
				return
			}
			in.Attachments = append(in.Attachments, core.Attachment{Name: part.Filename, Data: data})
		}
	}
	remaining := core.MaxBytes
	for _, path := range in.Paths {
		if s.Root == nil || !filepath.IsLocal(path) {
			send(w, nil, core.Invalid)
			return
		}
		info, e := s.Root.Stat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() > int64(remaining) {
			send(w, nil, core.Invalid)
			return
		}
		file, e := core.ReadFile(s.Root.Open, path, remaining)
		if e != nil {
			send(w, nil, core.Invalid)
			return
		}
		remaining -= len(file.Data)
		in.Attachments = append(in.Attachments, file)
	}
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		in.Key = k
	}
	v, e := s.Store.Create(in.Create)
	send(w, v, e)
}

func (s *Server) respond(w http.ResponseWriter, r *http.Request) {
	var a core.Reply
	via := "local"
	if strings.HasSuffix(r.URL.Path, "/cancel") {
		a.Action = "cancel"
	} else if parse(r.Body, &a) != nil {
		send(w, nil, core.Invalid)
		return
	}
	if name := r.PathValue("name"); name != "" {
		if name == "local" || a.ID == "" {
			send(w, nil, core.Forbidden)
			return
		}
		via = name
	} else {
		if a.ID != "" && a.ID != r.PathValue("id") {
			send(w, nil, core.Invalid)
			return
		}
		a.ID = r.PathValue("id")
	}
	v, e := s.Store.Apply(a, via)
	send(w, v, e)
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	wait := strings.HasSuffix(r.URL.Path, "/wait")
	d := 30 * time.Second
	if str := r.URL.Query().Get("timeout"); str != "" {
		var e error
		d, e = core.Duration(str)
		if e != nil {
			send(w, nil, e)
			return
		}
	}
	until := time.Now().Add(d)
	for {
		v, e := s.Store.Get(r.PathValue("id"))
		if e != nil || !wait || !v.Active() || !time.Now().Before(until) {
			send(w, v, e)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(min(100*time.Millisecond, time.Until(until))):
		}
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	seq, e := s.Store.Latest()
	if last := r.Header.Get("Last-Event-ID"); last != "" {
		seq, e = strconv.ParseInt(last, 10, 64)
		if e != nil {
			send(w, nil, core.Invalid)
			return
		}
	}
	if e != nil {
		send(w, nil, e)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	flush := http.NewResponseController(w).Flush
	if flush() != nil {
		return
	}
	for {
		n, event, body, e := s.Store.Next(seq)
		if errors.Is(e, sql.ErrNoRows) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		if e != nil {
			return
		}
		fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", n, event, body)
		if flush() != nil {
			return
		}
		seq = n
	}
}

var validName = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

func (s *Server) startInbound(name string, c core.Config) error {
	if c.Enabled {
		a := s.Registry[c.Type]
		if a == nil {
			return core.Invalid
		}
		ctx, stop := context.WithCancel(s.ctx)
		if e := a.StartInbound(ctx, c, func(reply core.Reply) (core.HumanRequest, error) { return s.Store.Apply(reply, name) }); e != nil {
			stop()
			return e
		}
		if old := s.cancel[name]; old != nil {
			old()
		}
		s.cancel[name] = stop
	} else if old := s.cancel[name]; old != nil {
		old()
		delete(s.cancel, name)
	}
	return nil
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == "PUT" {
		var c core.Config
		n := r.PathValue("name")
		if parse(r.Body, &c) != nil || !validName.MatchString(n) {
			send(w, nil, core.Invalid)
			return
		}
		if c.Type == "" {
			c.Type = n
		}
		a := s.Registry[c.Type]
		// A process-managed route cannot be aliased or replaced by a PUT.
		type managed interface{ Managed() bool }
		for _, adapter := range []core.ChannelAdapter{a, s.Registry[n]} {
			if m, ok := adapter.(managed); ok && m.Managed() {
				send(w, nil, core.Forbidden)
				return
			}
		}
		if (n == "local") != (c.Type == "local") || a == nil || a.ValidateConfig(c) != nil {
			send(w, nil, core.Invalid)
			return
		}
		if e := s.Store.Configure(n, c); e != nil {
			send(w, nil, e)
			return
		}
		if e := s.startInbound(n, c); e != nil {
			send(w, nil, e)
			return
		}
	}
	all, e := s.Store.Channels()
	for n, c := range all {
		c.Secret = ""
		c.URL = ""
		c.Fields = nil
		all[n] = c
	}
	types := map[string]any{}
	for n, a := range s.Registry {
		types[n] = map[string]any{"capabilities": a.Capabilities(), "schema": a.ConfigSchema()}
	}
	send(w, map[string]any{"instances": all, "types": types}, e)
}
