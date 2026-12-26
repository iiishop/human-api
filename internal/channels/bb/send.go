package bb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"github.com/iiishop/human-api/internal/contactsheet"
	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/formatter"
)

type intent struct {
	Text, File, Hash, Media string
	Sent                    *message
}

func (c *client) upload(ctx context.Context, name string, data []byte) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if e := form.WriteField("target_account", c.peer); e != nil {
		return "", e
	}
	part, e := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename="%s"`, name)}, "Content-Type": {http.DetectContentType(data)}})
	if e != nil {
		return "", e
	}
	if _, e = part.Write(data); e != nil {
		return "", e
	}
	if e = form.Close(); e != nil {
		return "", e
	}
	b, e := c.http(ctx, "/media", form.FormDataContentType(), body.Bytes(), 1<<20)
	if e != nil {
		return "", e
	}
	var m media
	if json.Unmarshal(b, &m) != nil || m.ID == "" || m.Size != len(data) {
		return "", offline
	}
	return m.ID, nil
}

func (c *client) lookup(ctx context.Context, op string) (*message, error) {
	var result struct {
		ID      string `json:"operation_id"`
		Status  string
		Message *message
	}
	var e error
	if c.local {
		e = c.call(ctx, "/v2/operations/get", object{"operation_id": op}, &result)
	} else {
		e = c.call(ctx, "/operations/"+op, nil, &result)
	}
	if e == status(404) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if result.ID != op || result.Status != "succeeded" || result.Message == nil {
		return nil, offline
	}
	return result.Message, nil
}

// Freeze time-dependent text and the uploaded media reference before submit.
// On response loss, reconcile under the original operation before retrying.
func (c *client) send(ctx context.Context, key, owner, text, file string, data []byte) error {
	op := digest(c.scope + "|" + key)
	old, e := c.db.State(c.scope, op)
	if e != nil {
		return e
	}
	v := intent{Text: text, File: file, Hash: digest(string(data))}
	save := func() error { b, _ := json.Marshal(v); return c.db.Save(c.scope, op, string(b)) }
	if old != "" {
		if json.Unmarshal([]byte(old), &v) != nil || v.Hash != digest(string(data)) || v.File != file {
			return core.Conflict
		}
		if v.Sent == nil {
			v.Sent, e = c.lookup(ctx, op)
			if e != nil {
				return e
			}
		}
	} else {
		if file != "" && !c.local {
			v.Media, e = c.upload(ctx, file, data)
			if e != nil {
				return e
			}
		}
		if e = save(); e != nil {
			return e
		}
	}
	if v.Sent == nil {
		if owner != "" {
			if e = c.db.Save(c.scope, "pending/"+op, owner); e != nil {
				return e
			}
		}
		req := object{"target_account": c.peer}
		path := "/messages"
		if c.local {
			req["operation_id"] = op
			path = "/v2/chat/send_message"
		} else {
			req["client_nonce"] = op
		}
		if file == "" {
			req["body_format"] = "markdown"
			req["content"] = []object{{"type": "text", "text": v.Text}}
		} else if c.local {
			path = "/v2/chat/send_attachment"
			req["source"] = object{"base64": data, "filename": file, "mime_type": http.DetectContentType(data)}
		} else {
			path = "/messages/attachments"
			req["media_id"] = v.Media
		}
		v.Sent = &message{}
		if e = c.call(ctx, path, req, v.Sent); e != nil {
			return e
		}
	}
	m := v.Sent
	if !c.valid(*m, c.account, c.peer) {
		return core.Forbidden
	}
	if e = save(); e != nil {
		return e
	}
	if owner != "" {
		if e = c.db.Bind(c.scope, m.ID, m.Position, owner); e != nil {
			return e
		}
		return c.db.Save(c.scope, "pending/"+op, "")
	}
	return nil
}

func (a *Adapter) SendRequest(ctx context.Context, cfg core.Config, d core.Delivery) error {
	return a.with(ctx, cfg, func(c *client) error {
		r := d.Request
		key := fmt.Sprintf("%s/%d/", r.ID, d.Sequence)
		if !r.Active() {
			return c.send(ctx, key+"resolution", "", formatter.Receipt(r, d.Channel), "", nil)
		}
		current, e := c.db.Get(r.ID)
		if e != nil {
			return e
		}
		if !current.Active() || !current.Updated.Equal(r.Updated) {
			return core.Skipped
		}
		if e = c.send(ctx, "welcome", "", "只有一条待办时，直接发消息也会作为答复。多条待办请引用原消息。", "", nil); e != nil {
			return e
		}
		var missing []int
		var originals [][]byte
		if r.Kind == "review" {
			for _, f := range r.Attachments {
				data, e := c.db.File(r.ID, f.ID)
				if e != nil {
					return e
				}
				originals = append(originals, data)
			}
			for i := 0; i < len(originals); i += 10 {
				page, bad, e := contactsheet.Page(r.ShortID, i+1, len(originals), originals[i:min(i+10, len(originals))])
				if e != nil {
					return e
				}
				missing = append(missing, bad...)
				name := fmt.Sprintf("%s-overview-%d.png", r.ShortID, i/10+1)
				if e = c.send(ctx, key+name, r.ID, "", name, page); e != nil {
					return e
				}
			}
		}
		link := ""
		if a.public != "" {
			link = a.public + "/requests/" + r.ID
		}
		text := formatter.Phone(r, time.Now(), link, missing)
		for i, part := range formatter.Parts(r, text) {
			if e = c.send(ctx, key+fmt.Sprint("question/", i), r.ID, part, "", nil); e != nil {
				return e
			}
		}
		if a.originals {
			for i, data := range originals {
				ext := map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp"}[http.DetectContentType(data)]
				if ext == "" {
					continue
				}
				name := fmt.Sprintf("%s-original-%d.%s", r.ShortID, i+1, ext)
				if e = c.send(ctx, key+name, r.ID, "", name, data); e != nil {
					return e
				}
			}
		}
		return nil
	})
}

func (a *Adapter) SendReminder(ctx context.Context, c core.Config, d core.Delivery) error {
	return a.SendRequest(ctx, c, d)
}

func (a *Adapter) SendResolution(ctx context.Context, c core.Config, d core.Delivery) error {
	return a.SendRequest(ctx, c, d)
}

// A response can be waiting on BB before the outbox retries its lost ack.
// Restore message bindings before deciding whether a bare answer is unique.
func (c *client) reconcile(ctx context.Context) error {
	pending, e := c.db.StatePrefix(c.scope, "pending/")
	if e != nil {
		return e
	}
	for key, owner := range pending {
		op := strings.TrimPrefix(key, "pending/")
		m, e := c.lookup(ctx, op)
		if e != nil {
			return e
		}
		if m != nil {
			if !c.valid(*m, c.account, c.peer) {
				return core.Forbidden
			}
			raw, e := c.db.State(c.scope, op)
			if e != nil {
				return e
			}
			var v intent
			if json.Unmarshal([]byte(raw), &v) != nil {
				return core.Conflict
			}
			v.Sent = m
			b, _ := json.Marshal(v)
			if e = c.db.Save(c.scope, op, string(b)); e != nil {
				return e
			}
			if e = c.db.Bind(c.scope, m.ID, m.Position, owner); e != nil {
				return e
			}
		}
		if e = c.db.Save(c.scope, key, ""); e != nil {
			return e
		}
	}
	return nil
}
