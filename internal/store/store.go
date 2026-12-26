package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/iiishop/human-api/internal/core"
	_ "modernc.org/sqlite"
)

type Store struct {
	db  *sql.DB
	key []byte
}

func Open(path string) (*Store, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	f, e := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	f.Close()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	db, e := sql.Open("sqlite", u.String()+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	_, e = db.Exec(channelSchema + `
CREATE TABLE IF NOT EXISTS signing(id INTEGER PRIMARY KEY, key BLOB);
INSERT OR IGNORE INTO signing VALUES(1,randomblob(32));
CREATE TABLE IF NOT EXISTS channels(name TEXT PRIMARY KEY,config TEXT NOT NULL);
INSERT OR IGNORE INTO channels VALUES('local','{"type":"local","enabled":true}');
CREATE TABLE IF NOT EXISTS requests(id TEXT PRIMARY KEY,short TEXT COLLATE NOCASE UNIQUE,idem TEXT UNIQUE,digest BLOB,deadline INTEGER,body TEXT,routes TEXT);
CREATE INDEX IF NOT EXISTS due ON requests(deadline);
CREATE TABLE IF NOT EXISTS files(owner TEXT,id TEXT,data BLOB,PRIMARY KEY(owner,id));
CREATE TABLE IF NOT EXISTS changes(seq INTEGER PRIMARY KEY,event TEXT,body TEXT);
CREATE INDEX IF NOT EXISTS request_history ON changes(json_extract(body,'$.id'),seq);
CREATE TABLE IF NOT EXISTS deliveries(seq INTEGER,name TEXT,owner TEXT,at TEXT,PRIMARY KEY(seq,name));
CREATE INDEX IF NOT EXISTS delivered_owner ON deliveries(owner,name);
CREATE TABLE IF NOT EXISTS outbox(seq INTEGER,name TEXT,owner TEXT,config TEXT,retry INTEGER DEFAULT 0,attempts INTEGER DEFAULT 0,PRIMARY KEY(seq,name));
CREATE INDEX IF NOT EXISTS delivery_order ON outbox(owner,name,seq);
`)
	if e == nil {
		e = db.QueryRow("SELECT key FROM signing").Scan(&s.key)
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func encode(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}

func (s *Store) Configure(name string, c core.Config) error {
	if c.Secret != "" || c.Legacy {
		return core.Invalid
	}
	_, e := s.db.Exec("INSERT OR REPLACE INTO channels VALUES(?,?)", name, encode(c))
	return e
}

type Routes map[string]core.Config
type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func readChannels(db queryer) (Routes, error) {
	rows, e := db.Query("SELECT name,config FROM channels ORDER BY name")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := Routes{}
	for rows.Next() {
		var n, b string
		var c core.Config
		if e = rows.Scan(&n, &b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(b), &c); e != nil {
			return nil, e
		}
		// Quarantine pre-environment configurations without destroying the
		// original record. Explicit replacement or clearing is required.
		if c.Secret != "" {
			c.Secret = ""
			c.Enabled = false
			c.Legacy = true
		}
		out[n] = c
	}
	return out, rows.Err()
}

func (s *Store) Channels() (Routes, error) { return readChannels(s.db) }

func files(tx *sql.Tx, id string, items []core.Attachment) error {
	for i, f := range items {
		key := uuid.NewString()
		if _, e := tx.Exec("INSERT INTO files VALUES(?,?,?)", id, key, f.Data); e != nil {
			return e
		}
		items[i] = core.Attachment{ID: key, Name: f.Name, Size: len(f.Data)}
	}
	return nil
}

func (s *Store) File(id, key string) ([]byte, error) {
	var data []byte
	e := s.db.QueryRow("SELECT data FROM files WHERE owner=? AND id=?", id, key).Scan(&data)
	return data, e
}

// Every state change and its delivery intents commit together.
func commit(tx *sql.Tx, r core.HumanRequest, routes Routes, event string) error {
	var deadline any
	if r.Active() {
		deadline = r.Expires.UnixMilli()
	}
	body := encode(r)
	if _, e := tx.Exec("UPDATE requests SET body=?,deadline=? WHERE id=?", body, deadline, r.ID); e != nil {
		return e
	}
	result, e := tx.Exec("INSERT INTO changes(event,body) VALUES(?,?)", event, body)
	if e != nil {
		return e
	}
	seq, e := result.LastInsertId()
	if e != nil {
		return e
	}
	for n, c := range routes {
		// Never copy a legacy signing key into a new outbox row.
		if c.Secret != "" {
			continue
		}
		if event == "resolution" && n == r.Via && !c.Receipts {
			continue
		}
		if _, e = tx.Exec("INSERT INTO outbox(seq,name,owner,config) VALUES(?,?,?,?)", seq, n, r.ID, encode(c)); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func (s *Store) Create(c core.Create) (r core.HumanRequest, err error) {
	c.Attachments = slices.Clone(c.Attachments)
	d, e := c.Prepare()
	if e != nil {
		return r, e
	}
	digest := sha256.Sum256([]byte(encode(c)))
	tx, e := s.db.Begin()
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	var key any
	if c.Key != "" {
		key = c.Key
		var prev []byte
		var id string
		e = tx.QueryRow("SELECT id,digest FROM requests WHERE idem=?", key).Scan(&id, &prev)
		if e == nil {
			if !hmac.Equal(prev, digest[:]) {
				return r, core.Conflict
			}
			if e = tx.Rollback(); e != nil {
				return r, e
			}
			return s.Get(id)
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return r, e
		}
	}
	all, e := readChannels(tx)
	if e != nil {
		return r, e
	}
	if len(c.Channels) == 0 {
		for n, cfg := range all {
			if cfg.Enabled {
				c.Channels = append(c.Channels, n)
			}
		}
	}
	c.Channels = slices.Clone(c.Channels)
	slices.Sort(c.Channels)
	c.Channels = slices.Compact(c.Channels)
	routes := Routes{}
	for _, n := range c.Channels {
		if !all[n].Enabled {
			return r, core.Invalid
		}
		routes[n] = all[n]
	}
	if len(routes) == 0 {
		return r, core.Invalid
	}
	now := time.Now().UTC()
	r = core.HumanRequest{Create: c, ID: uuid.NewString(), ShortID: "H-" + strings.ToUpper(uuid.NewString()[:8]), Status: "pending", Created: now, Updated: now, Expires: now.Add(d)}
	if _, e = tx.Exec("INSERT INTO requests(id,short,idem,digest,routes) VALUES(?,?,?,?,?)", r.ID, r.ShortID, key, digest[:], encode(routes)); e != nil {
		return r, e
	}
	if e = files(tx, r.ID, r.Attachments); e != nil {
		return r, e
	}
	return r, commit(tx, r, routes, "request")
}

func (s *Store) ChannelToken(r core.HumanRequest, channel string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(r.ID + "|" + r.Updated.Format(time.RFC3339Nano) + "|" + channel))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Store) Get(id string) (core.HumanRequest, error) { return s.Apply(core.Reply{ID: id}, "") }

func (s *Store) Apply(a core.Reply, via string) (r core.HumanRequest, err error) {
	// BEGIN IMMEDIATE serializes the read/check/write even across connections.
	tx, e := s.db.Begin()
	if e != nil {
		return r, e
	}
	defer tx.Rollback()
	var body, config string
	if e = tx.QueryRow("SELECT body,routes FROM requests WHERE id=? OR short=?", a.ID, a.ID).Scan(&body, &config); e != nil {
		return r, e
	}
	if e = json.Unmarshal([]byte(body), &r); e != nil {
		return r, e
	}
	now := time.Now().UTC()
	if !r.Active() {
		if via == "" && r.Response != nil {
			var paths string
			e = tx.QueryRow("SELECT paths FROM consumed WHERE owner=? AND paths!='null'", r.ID).Scan(&paths)
			if e == nil {
				e = json.Unmarshal([]byte(paths), &r.Response.LocalPaths)
			}
			if e != nil && e != sql.ErrNoRows {
				return r, e
			}
		}
		if via != "" {
			return r, core.Conflict
		}
		return r, nil
	}
	expired := !now.Before(r.Expires)
	if via == "" && !expired {
		return r, nil
	}
	var routes Routes
	if e = json.Unmarshal([]byte(config), &routes); e != nil {
		return r, e
	}
	if expired {
		r.Updated = now
		r.Status = "expired"
		if e = commit(tx, r, routes, "resolution"); e != nil {
			return r, e
		}
		if via != "" {
			return r, core.Conflict
		}
		return r, nil
	}
	if a.ExpectedUpdate != "" && a.ExpectedUpdate != r.Updated.Format(time.RFC3339Nano) {
		return r, core.Conflict
	}
	if via != "local" {
		if _, ok := routes[via]; !ok || !hmac.Equal([]byte(a.Token), []byte(s.ChannelToken(r, via))) || a.Action == "cancel" {
			return r, core.Forbidden
		}
	} else if a.Action != "cancel" && !routes[via].Enabled {
		return r, core.Forbidden
	}
	if a.Checkpoint != nil {
		if e = checkpoint(tx, r.ID, a.Checkpoint); e != nil {
			return r, e
		}
	}
	if e = r.Validate(a.Response); e != nil {
		return r, e
	}
	r.Updated = now
	switch a.Action {
	case "snooze":
		d, e := core.Duration(a.Duration)
		if e != nil {
			return r, e
		}
		r.Status = "snoozed"
		r.Expires = r.Expires.Add(d)
		return r, commit(tx, r, routes, "reminder")
	case "reject":
		r.Status = "rejected"
	case "cancel":
		r.Status = "cancelled"
	default:
		r.Status = "answered"
	}
	a.Attachments = slices.Clone(a.Attachments)
	if e = files(tx, r.ID, a.Attachments); e != nil {
		return r, e
	}
	r.Response = &a.Response
	r.By = a.By
	if r.By == "" {
		r.By = via
	}
	r.Via = via
	return r, commit(tx, r, routes, "resolution")
}

func (s *Store) Expire() error {
	for {
		var id string
		e := s.db.QueryRow("SELECT id FROM requests WHERE deadline<=? LIMIT 1", time.Now().UnixMilli()-1).Scan(&id)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if _, e = s.Get(id); e != nil {
			return e
		}
	}
}

func (s *Store) List() ([]core.HumanRequest, error) {
	if e := s.Expire(); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT body FROM requests ORDER BY rowid DESC")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []core.HumanRequest{}
	for rows.Next() {
		var b string
		var r core.HumanRequest
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(b), &r); e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
