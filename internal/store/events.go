package store

import (
	"encoding/json"
	"time"

	"github.com/iiishop/human-api/internal/core"
)

func (s *Store) Latest() (seq int64, e error) {
	e = s.db.QueryRow("SELECT coalesce(max(seq),0) FROM changes").Scan(&seq)
	return
}

func (s *Store) Next(after int64) (seq int64, event, body string, e error) {
	e = s.db.QueryRow("SELECT seq,event,body FROM changes WHERE seq>? ORDER BY seq LIMIT 1", after).Scan(&seq, &event, &body)
	return
}

type DeliveryKey struct {
	Sequence int64
	Channel  string
}

// Pending excludes active sends without removing them from the durable queue.
// A later event on the same request and channel must still wait for its predecessor.
func (s *Store) Pending(active ...DeliveryKey) (d core.Delivery, c core.Config, e error) {
	var body, config string
	e = s.db.QueryRow(`SELECT seq,name,config,event,body FROM outbox o JOIN changes USING(seq)
WHERE retry<=? AND NOT EXISTS(SELECT 1 FROM outbox prev WHERE prev.owner=o.owner AND prev.name=o.name AND prev.seq<o.seq)
AND NOT EXISTS (SELECT 1 FROM json_each(?) a
  WHERE a.value ->> 'Sequence' = o.seq AND a.value ->> 'Channel' = o.name)
ORDER BY seq LIMIT 1`, time.Now().UnixMilli(), encode(active)).Scan(&d.Sequence, &d.Channel, &config, &d.Event, &body)
	if e != nil {
		return
	}
	if e = json.Unmarshal([]byte(config), &c); e != nil {
		return
	}
	if e = json.Unmarshal([]byte(body), &d.Request); e != nil {
		return
	}
	if d.Request.Active() {
		d.Token = s.ChannelToken(d.Request, d.Channel)
	}
	return
}

func (s *Store) Ack(d core.Delivery, ok bool) error {
	if ok {
		tx, e := s.db.Begin()
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if _, e = tx.Exec("INSERT INTO deliveries SELECT seq,name,owner,? FROM outbox WHERE seq=? AND name=?", time.Now().UTC().Format(time.RFC3339Nano), d.Sequence, d.Channel); e != nil {
			return e
		}
		if _, e = tx.Exec("DELETE FROM outbox WHERE seq=? AND name=?", d.Sequence, d.Channel); e != nil {
			return e
		}
		return tx.Commit()
	}
	_, e := s.db.Exec("UPDATE outbox SET attempts=attempts+1,retry=?+min(60000,1000*(1<<min(attempts,6))) WHERE seq=? AND name=?", time.Now().UnixMilli(), d.Sequence, d.Channel)
	return e
}

// Deliveries counts acknowledged requests and reminders, never queued routes or receipts.
func (s *Store) Deliveries() (map[string][]string, error) {
	rows, e := s.db.Query(`SELECT DISTINCT owner,name FROM deliveries JOIN changes USING(seq) WHERE event IN ('request','reminder') ORDER BY owner,name`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := map[string][]string{}
	for rows.Next() {
		var id, name string
		if e = rows.Scan(&id, &name); e != nil {
			return nil, e
		}
		result[id] = append(result[id], name)
	}
	return result, rows.Err()
}

type AuditEntry struct {
	Event   string `json:"event"`
	At      string `json:"at"`
	Channel string `json:"channel,omitempty"`
	Status  string `json:"status,omitempty"`
	Expires string `json:"expires_at,omitempty"`
}

func (s *Store) Audit(id string) ([]AuditEntry, error) {
	r, e := s.Get(id)
	if e != nil {
		return nil, e
	}
	rows, e := s.db.Query(`
 SELECT event,body->>'updated_at',coalesce(body->>'answered_via',''),body->>'status',body->>'expires_at'
 FROM changes WHERE json_extract(body,'$.id')=?
 UNION ALL
 SELECT 'delivered_'||event,at,name,'','' FROM deliveries JOIN changes USING(seq) WHERE owner=?
 ORDER BY 2`, r.ID, r.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var entries []AuditEntry
	for rows.Next() {
		var item AuditEntry
		if e = rows.Scan(&item.Event, &item.At, &item.Channel, &item.Status, &item.Expires); e != nil {
			return nil, e
		}
		entries = append(entries, item)
	}
	return entries, rows.Err()
}

// Skip retires obsolete intents without manufacturing a successful delivery.
func (s *Store) Skip(d core.Delivery) error {
	_, e := s.db.Exec("DELETE FROM outbox WHERE seq=? AND name=?", d.Sequence, d.Channel)
	return e
}
