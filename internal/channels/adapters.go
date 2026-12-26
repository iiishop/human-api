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
	"os"
	"regexp"
	"slices"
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
	if c.URL != "" || c.Secret != "" || c.SecretEnv != "" || len(c.Fields) > 0 {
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
	return map[string]string{"enabled": "boolean", "url": "url", "secret_env": "environment"}
}

var signingRef = regexp.MustCompile(`^HUMAN_WEBHOOK_[A-Z0-9_]{1,96}$`)

func (Webhook) ValidateConfig(c core.Config) error {
	if c.Secret != "" || len(c.Fields) > 0 || c.SecretEnv != "" && (!signingRef.MatchString(c.SecretEnv) || os.Getenv(c.SecretEnv) == "") {
		return core.Invalid
	}
	u, e := url.Parse(c.URL)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return core.Invalid
	}
	return nil
}

func (Webhook) SendRequest(ctx context.Context, c core.Config, d core.Delivery) error {
	if err := (Webhook{}).ValidateConfig(c); err != nil {
		return err
	}
	b, e := json.Marshal(d)
	if e != nil {
		return e
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.URL, bytes.NewReader(b))
	if e != nil {
		return e
	}
	r.Header.Set("Content-Type", "application/json")
	if c.SecretEnv != "" {
		m := hmac.New(sha256.New, []byte(os.Getenv(c.SecretEnv)))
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

func send(ctx context.Context, a core.ChannelAdapter, c core.Config, d core.Delivery) error {
	if a == nil {
		return core.Invalid
	}
	switch d.Event {
	case "request":
		return a.SendRequest(ctx, c, d)
	case "reminder":
		return a.SendReminder(ctx, c, d)
	case "resolution":
		return a.SendResolution(ctx, c, d)
	default:
		return core.Invalid
	}
}

func Dispatch(ctx context.Context, s *store.Store, reg core.ChannelRegistry) {
	const maxInFlight = 16
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	// One scheduler owns the in-flight keys until each worker finishes its ack.
	active := make([]store.DeliveryKey, 0, maxInFlight)
	done := make(chan store.DeliveryKey, maxInFlight)
	for ctx.Err() == nil {
		if len(active) < maxInFlight {
			d, c, err := s.Pending(active...)
			if err == nil {
				key := store.DeliveryKey{Sequence: d.Sequence, Channel: d.Channel}
				active = append(active, key)
				go func() {
					err := send(ctx, reg[c.Type], c, d)
					if err != nil && !errors.Is(err, core.Skipped) {
						log.Printf("delivery %d to %s failed, retry scheduled", d.Sequence, d.Channel)
					}
					if errors.Is(err, core.Skipped) {
						err = s.Skip(d)
					} else {
						err = s.Ack(d, err == nil)
					}
					if err != nil {
						log.Printf("outbox ack %d to %s failed: %v", d.Sequence, d.Channel, err)
						select {
						case <-ctx.Done():
							return
						case <-time.After(time.Second):
						}
					}
					done <- key
				}()
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				log.Print("outbox read failed: ", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case key := <-done:
			i := slices.Index(active, key)
			active = slices.Delete(active, i, i+1)
		case <-ticker.C:
		}
	}
}

func (w Webhook) TestCard(ctx context.Context, c core.Config, name string) error {
	return w.SendRequest(ctx, c, core.Delivery{Event: "test", Channel: name, Request: core.HumanRequest{Create: core.Create{Title: "human-api 连接测试，无需回复"}}})
}
