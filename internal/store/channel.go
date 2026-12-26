package store

import (
	"database/sql"
	"encoding/json"

	"github.com/iiishop/human-api/internal/core"
)

const channelSchema = `
CREATE TABLE IF NOT EXISTS checkpoints(scope TEXT PRIMARY KEY,position INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS consumed(scope TEXT,event TEXT,owner TEXT,paths TEXT,PRIMARY KEY(scope,event));
CREATE INDEX IF NOT EXISTS consumed_owner ON consumed(owner);
CREATE TABLE IF NOT EXISTS channel_state(scope TEXT,key TEXT,value TEXT,PRIMARY KEY(scope,key));
CREATE TABLE IF NOT EXISTS bindings(scope TEXT,message TEXT,position INTEGER,owner TEXT,PRIMARY KEY(scope,message));
CREATE INDEX IF NOT EXISTS binding_position ON bindings(scope,position);
CREATE INDEX IF NOT EXISTS binding_owner ON bindings(scope,owner,position);
`

func (s *Store) State(scope, key string) (string, error) {
	var v string
	e := s.db.QueryRow("SELECT value FROM channel_state WHERE scope=? AND key=?", scope, key).Scan(&v)
	if e == sql.ErrNoRows {
		return "", nil
	}
	return v, e
}

func (s *Store) Save(scope, key, v string) error {
	if v == "" {
		_, e := s.db.Exec("DELETE FROM channel_state WHERE scope=? AND key=?", scope, key)
		return e
	}
	_, e := s.db.Exec("INSERT OR REPLACE INTO channel_state VALUES(?,?,?)", scope, key, v)
	return e
}

func (s *Store) Bind(scope, message string, pos int64, id string) error {
	res, e := s.db.Exec(`INSERT INTO bindings VALUES(?,?,?,?) ON CONFLICT(scope,message) DO UPDATE SET owner=excluded.owner WHERE owner=excluded.owner AND position=excluded.position`, scope, message, pos, id)
	if e != nil {
		return e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return core.Conflict
	}
	return nil
}

// Candidates uses the remote position, never the local clock or a list of
// currently pending requests alone. Even closed references retain their owner.
func (s *Store) Candidates(scope, ref string, pos int64) ([]core.HumanRequest, string, error) {
	var id string
	if ref != "" {
		if e := s.db.QueryRow("SELECT owner FROM bindings WHERE scope=? AND message=? AND position<?", scope, ref, pos).Scan(&id); e != nil {
			return nil, "", e
		}
	}
	if e := s.Expire(); e != nil {
		return nil, "", e
	}
	rows, e := s.db.Query(`SELECT CASE WHEN deadline IS NULL THEN json_object('id',id,'short_id',short) ELSE body END FROM requests WHERE id IN (SELECT owner FROM bindings WHERE scope=? AND position<?)`, scope, pos)
	if e != nil {
		return nil, "", e
	}
	defer rows.Close()
	var all []core.HumanRequest
	for rows.Next() {
		var r core.HumanRequest
		var b string
		if e = rows.Scan(&b); e != nil {
			return nil, "", e
		}
		if e = json.Unmarshal([]byte(b), &r); e != nil {
			return nil, "", e
		}
		all = append(all, r)
	}
	return all, id, rows.Err()
}

func (s *Store) Cursor(scope string) (int64, error) {
	var p int64
	e := s.db.QueryRow("SELECT coalesce(max(position),0) FROM checkpoints WHERE scope=?", scope).Scan(&p)
	return p, e
}

func (s *Store) Seen(scope, event string) (bool, error) {
	var b bool
	e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM consumed WHERE scope=? AND event=?)", scope, event).Scan(&b)
	return b, e
}

const advance = `INSERT INTO checkpoints VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET position=max(position,excluded.position)`

func (s *Store) Advance(scope string, pos int64) error {
	_, e := s.db.Exec(advance, scope, pos)
	return e
}

func checkpoint(tx *sql.Tx, id string, p *core.Checkpoint) error {
	if _, e := tx.Exec("INSERT INTO consumed VALUES(?,?,?,?)", p.Scope, p.Event, id, encode(p.Paths)); e != nil {
		return e
	}
	_, e := tx.Exec(advance, p.Scope, p.Position)
	return e
}

// StatePrefix returns only unfinished journal entries for an adapter.
func (s *Store) StatePrefix(scope, prefix string) (map[string]string, error) {
	rows, e := s.db.Query("SELECT key,value FROM channel_state WHERE scope=? AND substr(key,1,length(?))=? AND value<>''", scope, prefix, prefix)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var k, v string
		if e = rows.Scan(&k, &v); e != nil {
			return nil, e
		}
		result[k] = v
	}
	return result, rows.Err()
}

func (s *Store) FirstDelivery(scope string) (int64, error) {
	var pos int64
	e := s.db.QueryRow("SELECT coalesce(min(position),0) FROM bindings WHERE scope=?", scope).Scan(&pos)
	return pos, e
}
