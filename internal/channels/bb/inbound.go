package bb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/formatter"
	"github.com/iiishop/human-api/internal/replyparser"
)

var errDownloading = errors.New("BB download in progress")

func (c *client) poll(ctx context.Context, in core.Inbound) error {
	if e := c.reconcile(ctx); e != nil {
		return e
	}
	pos, e := c.db.Cursor(c.scope)
	if e != nil {
		return e
	}
	items, e := c.read(ctx, pos)
	if e != nil {
		return e
	}
	for _, m := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m.Position <= pos {
			continue
		}
		if c.valid(m, c.peer, c.account) {
			seen, e := c.db.Seen(c.scope, m.ID)
			if e != nil {
				return e
			}
			if !seen {
				e = c.receive(ctx, in, m)
				if e == errDownloading {
					// Resume this message on the normal poll cadence, without acknowledging
					// it or allowing later messages to overtake it.
					return nil
				}
				if e != nil {
					return e
				}
			}
		}
		if e = c.db.Advance(c.scope, m.Position); e != nil {
			return e
		}
		pos = m.Position
	}
	return nil
}

func (c *client) receive(ctx context.Context, in core.Inbound, m message) error {
	hint := func(text string) error {
		if text == "" {
			return nil
		}
		return c.send(ctx, "hint/"+m.ID, "", text, "", nil)
	}
	// Do not respond to chat history preceding the first delivery.
	first, e := c.db.FirstDelivery(c.scope)
	if e != nil || first == 0 || m.Position <= first {
		return e
	}
	const stale = "引用已失效，请引用仍待处理的原消息回复。"
	var ref string
	if q := m.Quote; q != nil {
		if q.Recalled || q.ID == "" || q.Sender != c.account {
			return hint(stale)
		}
		ref = q.ID
	}
	all, id, e := c.db.Candidates(c.scope, ref, m.Position)
	if e == sql.ErrNoRows {
		return hint(stale)
	}
	if e != nil {
		return e
	}
	if len(all) == 0 {
		return nil
	}
	var body strings.Builder
	var parts []media
	for _, p := range m.Content {
		switch p.Type {
		case "text":
			body.WriteString(p.Text)
		case "image":
			parts = append(parts, p.media)
		default:
			return hint("请引用原消息，用文字或附件回复。")
		}
	}
	if m.Attachment != nil {
		parts = append(parts, *m.Attachment)
	}
	r, text, why := route(all, id, body.String())
	if r.ID == "" {
		return hint(why)
	}
	missing := "[#" + r.ShortID + "] 附件未完整取回，未提交。请引用原提问，重发完整内容。"
	if m.Kind == "attachment" && m.Attachment == nil {
		return hint(missing)
	}
	invalid := func() error { return hint("[#" + r.ShortID + "] 未提交。" + formatter.Correction(r)) }
	if len(parts) > 0 && !(r.Kind == "ask" || r.Kind == "input" && r.AllowFile) {
		return invalid()
	}
	check := &core.Checkpoint{Scope: c.scope, Event: m.ID, Position: m.Position}
	var files []core.Attachment
	remaining := core.MaxBytes
	for i, p := range parts {
		key := digest(fmt.Sprintf("%s/%s/%d/%s", c.scope, m.ID, i, p.ID))
		f, e := c.download(ctx, key, p, remaining)
		if e != nil {
			if errors.Is(e, core.Invalid) || e == status(404) || e == status(403) {
				return hint(missing)
			}
			return e
		}
		remaining -= len(f.Data)
		files = append(files, f)
	}
	a, e := replyparser.Answer(r, text, files)
	if e != nil {
		return invalid()
	}
	if len(files) > 0 {
		dir, e := os.MkdirTemp(c.dir, "reply-")
		if e != nil {
			return e
		}
		for i, f := range files {
			path := filepath.Join(dir, fmt.Sprintf("%03d.bin", i+1))
			if e = os.WriteFile(path, f.Data, 0600); e != nil {
				return errors.Join(e, os.RemoveAll(dir))
			}
			check.Paths = append(check.Paths, path)
		}
	}
	if ctx.Err() != nil {
		if len(check.Paths) > 0 {
			return errors.Join(ctx.Err(), os.RemoveAll(filepath.Dir(check.Paths[0])))
		}
		return ctx.Err()
	}
	_, e = in(core.Reply{Response: a, By: c.peer, ID: r.ID, Token: c.db.ChannelToken(r, "bb"), Checkpoint: check})
	if e == core.Invalid || e == core.Forbidden || e == core.Conflict {
		if len(check.Paths) > 0 {
			if err := os.RemoveAll(filepath.Dir(check.Paths[0])); err != nil {
				return err
			}
		}
		return hint(stale)
	}
	return e
}

var mediaID = regexp.MustCompile("^[A-Za-z0-9_-]{1,200}$")

func (c *client) download(ctx context.Context, key string, m media, limit int) (core.Attachment, error) {
	var f core.Attachment
	if !mediaID.MatchString(m.ID) || m.Size < 0 || m.Size > limit || limit <= 0 {
		return f, core.Invalid
	}
	if e := os.MkdirAll(c.dir, 0700); e != nil {
		return f, e
	}
	var e error
	if c.local {
		f, e = c.localFile(ctx, key, m.ID, limit)
	} else {
		f.Data, e = c.http(ctx, "/media/"+m.ID, "", nil, limit)
	}
	if e != nil {
		return f, e
	}
	if len(f.Data) == 0 || m.Size != 0 && len(f.Data) != m.Size {
		return f, core.Invalid
	}
	f.Name = m.Name
	if core.Files([]core.Attachment{f}) != nil {
		f.Name = "attachment.bin"
	}
	return f, nil
}

func (c *client) localFile(ctx context.Context, key, id string, limit int) (core.Attachment, error) {
	var empty core.Attachment
	dir := filepath.Join(c.dir, key)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return empty, e
	}
	var result struct {
		Task   string   `json:"task_id"`
		Op     string   `json:"operation_id"`
		Origin identity `json:"origin_identity"`
		Path   string   `json:"actual_path"`
		Status string
	}
	task, e := c.db.State(c.scope, "download/"+key)
	if e != nil {
		return empty, e
	}
	if task == "" {
		e = c.call(ctx, "/v2/downloads/start", object{"operation_id": key, "media_id": id, "directory": dir}, &result)
	} else {
		e = c.call(ctx, "/v2/downloads/get", object{"task_id": task}, &result)
	}
	if e != nil {
		return empty, e
	}
	if result.Origin != c.id || result.Op != key || result.Task == "" || task != "" && task != result.Task {
		return empty, core.Forbidden
	}
	if task == "" {
		if e = c.db.Save(c.scope, "download/"+key, result.Task); e != nil {
			return empty, e
		}
	}
	if result.Status == "failed" {
		return empty, core.Invalid
	}
	if result.Status == "pending" || result.Status == "running" {
		return empty, errDownloading
	}
	if result.Status != "succeeded" {
		return empty, offline
	}
	rel, e := filepath.Rel(dir, result.Path)
	if e != nil || !filepath.IsLocal(rel) {
		return empty, core.Invalid
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return empty, e
	}
	defer root.Close()
	return core.ReadFile(root.Open, rel, limit)
}
