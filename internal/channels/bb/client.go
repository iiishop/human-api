// Package bb implements the same-server direct conversation contract.
package bb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

type object map[string]any
type identity struct {
	Account    string `json:"account"`
	Generation string `json:"auth_generation"`
	Consumer   string `json:"consumer_id"`
	Revision   int    `json:"binding_revision"`
}
type media struct {
	ID   string `json:"media_id"`
	Name string `json:"filename"`
	Size int    `json:"byte_size"`
}
type message struct {
	ID           string                     `json:"id"`
	Position     int64                      `json:"position"`
	Sender       string                     `json:"sender_account"`
	Target       string                     `json:"target_account"`
	Kind         string                     `json:"kind"`
	Status       string                     `json:"status"`
	Recall       string                     `json:"recall_state"`
	Conversation *struct{ ID, Type string } `json:"conversation"`
	Quote        *struct {
		ID       string `json:"message_id"`
		Sender   string `json:"sender_account"`
		Recalled bool   `json:"recalled"`
	} `json:"reply_to"`
	Content []struct {
		Type, Text string
		media
	} `json:"content"`
	Attachment *media `json:"attachment"`
}
type client struct {
	db                                                           *store.Store
	local                                                        bool
	base, account, peer, conversation, secret, token, scope, dir string
	id                                                           identity
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

var accountPattern = regexp.MustCompile(`^[1-9][0-9]{7}$`)

func fromEnv(db *store.Store, dir string) (*client, error) {
	mode := os.Getenv("HUMAN_BB_MODE")
	c := &client{db: db, dir: dir, local: mode == "local", base: strings.TrimRight(os.Getenv("HUMAN_BB_URL"), "/"), account: os.Getenv("HUMAN_BB_ACCOUNT"), peer: os.Getenv("HUMAN_BB_PEER")}
	c.secret = os.Getenv("HUMAN_BB_PASSWORD")
	if c.local {
		c.secret = os.Getenv("HUMAN_BB_CONSUMER_KEY")
	}
	u, e := url.Parse(c.base)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || c.secret == "" || !accountPattern.MatchString(c.account) || !accountPattern.MatchString(c.peer) || c.peer == c.account || (!c.local && mode != "server") {
		return nil, core.Invalid
	}
	loop := net.ParseIP(u.Hostname()).IsLoopback()
	if (u.Scheme != "https" && !(loop && u.Scheme == "http")) || c.local && !loop {
		return nil, core.Invalid
	}
	c.conversation = "dm:" + min(c.account, c.peer) + ":" + max(c.account, c.peer)
	c.scope = digest(strings.Join([]string{"bb", mode, c.base, c.account, c.conversation, c.peer}, "|"))
	return c, nil
}

var transport = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var offline = errors.New("BB unavailable")

type status int

func (s status) Error() string { return fmt.Sprintf("BB HTTP %d", int(s)) }

// Never return request URLs, response bodies, headers or transport errors.
func (c *client) http(ctx context.Context, path, typ string, data []byte, limit int) ([]byte, error) {
	method := "GET"
	if data != nil {
		method = "POST"
	}
	req, e := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(data))
	if e != nil {
		return nil, offline
	}
	if typ != "" {
		req.Header.Set("Content-Type", typ)
	}
	if c.local {
		if path != "/v2/status" && path != "/v2/protocol/negotiate" {
			req.Header.Set("X-BB-Consumer-Key", c.secret)
		}
	} else if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, e := transport.Do(req)
	if e != nil {
		return nil, offline
	}
	defer res.Body.Close()
	want := http.StatusOK
	if c.local && path == "/v2/downloads/start" {
		want = http.StatusAccepted
	}
	if res.StatusCode != want {
		if res.StatusCode == 401 {
			c.token = ""
		}
		return nil, status(res.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if len(b) > limit {
		return nil, core.Invalid
	}
	if e != nil {
		return nil, offline
	}
	return b, nil
}

func (c *client) call(ctx context.Context, path string, in object, out any) error {
	fenced := c.local && c.id.Consumer != "" && !strings.HasPrefix(path, "/v2/consumers/")
	if fenced {
		in["expected_identity"] = c.id
	}
	var data []byte
	if in != nil {
		data, _ = json.Marshal(in)
	}
	b, e := c.http(ctx, path, "application/json", data, 16<<20)
	if e != nil {
		return e
	}
	if fenced {
		var env struct {
			Identity identity
			Result   json.RawMessage
		}
		if json.Unmarshal(b, &env) != nil || env.Identity != c.id {
			return core.Forbidden
		}
		b = env.Result
	}
	if json.Unmarshal(b, out) != nil {
		return offline
	}
	return nil
}

func (c *client) connect(ctx context.Context) error {
	if !c.local {
		if c.token != "" {
			return nil
		}
		var login struct{ Account, Token string }
		if e := c.call(ctx, "/auth/login", object{"account": c.account, "password": c.secret}, &login); e != nil {
			return e
		}
		if login.Account != c.account || login.Token == "" {
			return core.Forbidden
		}
		c.token = login.Token
		return nil
	}
	if c.id.Consumer != "" {
		return nil
	}
	var n struct {
		Contract string
		Version  int    `json:"selected_version"`
		Header   string `json:"owner_header"`
	}
	if e := c.call(ctx, "/v2/protocol/negotiate", object{"supported_versions": []int{2}}, &n); e != nil {
		return e
	}
	if n.Contract != "dea467-local-v2" || n.Version != 2 || n.Header != "X-BB-Consumer-Key" {
		return core.Forbidden
	}
	var s struct{ Auth identity }
	if e := c.call(ctx, "/v2/status", object{}, &s); e != nil {
		return e
	}
	if s.Auth.Account != c.account || s.Auth.Generation == "" {
		return core.Forbidden
	}
	auth := object{"account": c.account, "auth_generation": s.Auth.Generation}
	session := "human_" + c.scope
	var b struct {
		Identity identity
		Session  string `json:"session_id"`
		Active   bool
	}
	if e := c.call(ctx, "/v2/consumers/create", object{"expected_auth": auth, "session_id": session}, &b); e != nil {
		return e
	}
	id := b.Identity
	if id.Account != c.account || id.Consumer == "" || id.Revision < 1 || b.Session != session {
		return core.Forbidden
	}
	pinned, e := c.db.State(c.scope, "identity")
	if e != nil {
		return e
	}
	if !b.Active || id.Generation != s.Auth.Generation {
		if pinned != "" {
			return core.Forbidden
		}
		expected := identity{c.account, s.Auth.Generation, id.Consumer, id.Revision + 1}
		if e = c.call(ctx, "/v2/consumers/bind", object{"expected_auth": auth, "consumer_id": id.Consumer, "expected_binding_revision": id.Revision, "session_id": session}, &b); e != nil {
			// A lost CAS response can still mean that the enrollment is active.
			if err := c.call(ctx, "/v2/consumers/get", object{"expected_auth": auth, "consumer_id": id.Consumer}, &b); err != nil {
				return err
			}
		}
		if b.Identity != expected || !b.Active || b.Session != session {
			return core.Forbidden
		}
		id = b.Identity
	}
	encoded, _ := json.Marshal(id)
	if pinned != "" && pinned != string(encoded) {
		return core.Forbidden
	}
	if e = c.db.Save(c.scope, "identity", string(encoded)); e != nil {
		return e
	}
	c.id = id
	return nil
}

func (c *client) read(ctx context.Context, pos int64) ([]message, error) {
	if c.local {
		var page struct{ Items []struct{ Message message } }
		e := c.call(ctx, "/v2/chat/read_messages", object{"account": c.peer, "after_position": pos, "limit": 50}, &page)
		var items []message
		for _, item := range page.Items {
			items = append(items, item.Message)
		}
		return items, e
	}
	var page struct{ Items []message }
	e := c.call(ctx, fmt.Sprintf("/conversations/%s/messages?after_position=%d&limit=50", c.peer, pos), nil, &page)
	return page.Items, e
}

func (c *client) valid(m message, from, to string) bool {
	return m.ID != "" && m.Position > 0 && m.Sender == from && m.Target == to && (m.Conversation == nil || m.Conversation.Type == "direct" && m.Conversation.ID == c.conversation) && (m.Kind == "body" || m.Kind == "attachment") && m.Status == "" && m.Recall != "pending"
}
