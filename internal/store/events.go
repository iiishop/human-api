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
		_, e := s.db.Exec("DELETE FROM outbox WHERE seq=? AND name=?", d.Sequence, d.Channel)
		return e
	}
	_, e := s.db.Exec("UPDATE outbox SET attempts=attempts+1,retry=?+min(60000,1000*(1<<min(attempts,6))) WHERE seq=? AND name=?", time.Now().UnixMilli(), d.Sequence, d.Channel)
	return e
}
