package bb

import (
	"context"
	"log"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

type Adapter struct {
	c         *client
	gate      chan struct{}
	public    string
	originals bool
}

func New(db *store.Store, dir, public string) (*Adapter, error) {
	c, e := fromEnv(db, dir)
	if e != nil {
		return nil, e
	}
	if public != "" {
		u, e := url.Parse(public)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(public, "() \r\n") {
			return nil, core.Invalid
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if ip := net.ParseIP(host); host == "localhost" || strings.HasSuffix(host, ".localhost") || ip != nil && !ip.IsGlobalUnicast() {
			return nil, core.Invalid
		}
	}
	return &Adapter{c: c, gate: make(chan struct{}, 1), public: strings.TrimRight(public, "/"), originals: os.Getenv("HUMAN_BB_ORIGINALS") == "1"}, nil
}

func (a *Adapter) Managed() bool { return true }

func (a *Adapter) Name() string { return "bb" }

func (a *Adapter) Capabilities() []string {
	return []string{"markdown", "attachments", "respond", "snooze"}
}

func (a *Adapter) ConfigSchema() map[string]string {
	return map[string]string{"enabled": "boolean", "scope": "environment"}
}

func (a *Adapter) Config() core.Config {
	return core.Config{Enabled: true, Type: a.Name(), Receipts: true, Fields: map[string]string{"scope": a.c.scope}}
}

func (a *Adapter) ValidateConfig(c core.Config) error {
	if c.Type != a.Name() || c.SecretEnv != "" || c.Secret != "" || c.URL != "" || len(c.Fields) != 1 || c.Fields["scope"] != a.c.scope || !c.Receipts {
		return core.Invalid
	}
	return nil
}

func (a *Adapter) with(ctx context.Context, c core.Config, fn func(*client) error) error {
	if e := a.ValidateConfig(c); e != nil {
		return e
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case a.gate <- struct{}{}:
	}
	defer func() { <-a.gate }()
	if e := a.c.connect(ctx); e != nil {
		return e
	}
	return fn(a.c)
}

func (a *Adapter) Test(ctx context.Context) error {
	return a.with(ctx, a.Config(), func(c *client) error {
		return c.send(ctx, uuid.NewString(), "", "human-api 连接测试，无需回复", "", nil)
	})
}

func (a *Adapter) StartInbound(ctx context.Context, cfg core.Config, in core.Inbound) error {
	if e := a.ValidateConfig(cfg); e != nil {
		return e
	}
	go func() {
		delay := time.Second
		for ctx.Err() == nil {
			e := a.with(ctx, cfg, func(c *client) error { return c.poll(ctx, in) })
			if e != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("BB receive failed (%T), retry in %s", e, delay)
			} else {
				delay = time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if e != nil {
				delay = min(30*time.Second, delay*2)
			}
		}
	}()
	return nil
}

func (a *Adapter) TestCard(ctx context.Context, c core.Config, _ string) error {
	if err := a.ValidateConfig(c); err != nil {
		return err
	}
	return a.Test(ctx)
}

func (a *Adapter) Target() string {
	mode := "server"
	if a.c.local {
		mode = "local"
	}
	return mode + " · " + a.c.account + " → " + a.c.peer + " · " + a.c.conversation
}
