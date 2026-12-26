package channels

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

// Local delivery is the committed changes feed served by /api/events.
type Local struct{}

func (Local) Name() string                    { return "local" }
func (Local) Capabilities() []string          { return []string{"events", "respond"} }
func (Local) ConfigSchema() map[string]string { return map[string]string{"enabled": "boolean"} }
func (Local) ValidateConfig(c core.Config) error {
	if c.URL != "" || c.Secret != "" || len(c.Fields) > 0 {
		return core.Invalid
	}
	return nil
}

func (Local) StartInbound(context.Context, core.Config, core.Inbound) error    { return nil }
func (Local) SendRequest(context.Context, core.Config, core.Delivery) error    { return nil }
func (Local) SendReminder(context.Context, core.Config, core.Delivery) error   { return nil }
func (Local) SendResolution(context.Context, core.Config, core.Delivery) error { return nil }

type Webhook struct{ Local }

func (Webhook) Name() string           { return "webhook" }
func (Webhook) Capabilities() []string { return []string{"json", "callback", "hmac-sha256"} }
func (Webhook) ConfigSchema() map[string]string {
	return map[string]string{"enabled": "boolean", "url": "url", "secret": "password"}
}

func (Webhook) ValidateConfig(c core.Config) error {
	u, e := url.Parse(c.URL)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return core.Invalid
	}
	return nil
}

func (Webhook) SendRequest(ctx context.Context, c core.Config, d core.Delivery) error {
	b, e := json.Marshal(d)
	if e != nil {
		return e
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.URL, bytes.NewReader(b))
	if e != nil {
		return e
	}
	r.Header.Set("Content-Type", "application/json")
	if c.Secret != "" {
		m := hmac.New(sha256.New, []byte(c.Secret))
		m.Write(b)
		r.Header.Set("X-Human-Signature", "sha256="+hex.EncodeToString(m.Sum(nil)))
	}
	client := http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(r)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("webhook HTTP %d", res.StatusCode)
	}
	return nil
}

func (w Webhook) SendReminder(ctx context.Context, c core.Config, d core.Delivery) error {
	return w.SendRequest(ctx, c, d)
}

func (w Webhook) SendResolution(ctx context.Context, c core.Config, d core.Delivery) error {
	return w.SendRequest(ctx, c, d)
}

func Dispatch(ctx context.Context, s *store.Store, reg core.ChannelRegistry) {
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		d, c, e := s.Pending()
		if e != nil {
			if !errors.Is(e, sql.ErrNoRows) {
				log.Print("outbox read failed: ", e)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			continue
		}
		a := reg[c.Type]
		if a == nil {
			e = core.Invalid
		} else {
			switch d.Event {
			case "request":
				e = a.SendRequest(ctx, c, d)
			case "reminder":
				e = a.SendReminder(ctx, c, d)
			case "resolution":
				e = a.SendResolution(ctx, c, d)
			}
		}
		if e != nil {
			log.Printf("delivery %d to %s failed, retry scheduled", d.Sequence, d.Channel)
		}
		if err := s.Ack(d, e == nil); err != nil {
			log.Print("outbox ack failed: ", err)
			<-ticker.C
		}
	}
}
