package bb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

const machine = "10000001"
const phone = "10000002"
const private = "synthetic-only-secret"

type fake struct {
	starts, gets int
	download     object
	sync.Mutex
	t                              *testing.T
	local, lose, disconnect, wrong bool
	history                        []object
	ops                            map[string]object
	uploads                        [][]byte
	texts                          []string
	lookups                        int
}

func (f *fake) appendMsg(from, to, body, quote string, extra object) object {
	n := len(f.history) + 1
	m := object{"id": fmt.Sprintf("m%d", n), "position": n, "sender_account": from, "target_account": to, "kind": "body", "content": []object{{"type": "text", "text": body}}}
	if quote != "" {
		m["reply_to"] = object{"message_id": quote, "sender_account": machine}
	}
	for k, v := range extra {
		m[k] = v
	}
	f.history = append(f.history, m)
	return m
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	path := r.URL.Path
	var p object
	if r.Method == "POST" && path != "/media" {
		if e := json.NewDecoder(r.Body).Decode(&p); e != nil {
			f.t.Error(e)
		}
	}
	auth := object{"account": machine, "auth_generation": "generation"}
	ident := identity{machine, "generation", "consumer", 1}
	raw := func(x any) { json.NewEncoder(w).Encode(x) }
	if path == "/auth/login" && p["account"] == machine && p["password"] == private {
		raw(object{"account": machine, "token": private})
		return
	}
	if path == "/v2/protocol/negotiate" {
		raw(object{"contract": "dea467-local-v2", "selected_version": 2, "owner_header": "X-BB-Consumer-Key"})
		return
	}
	if path == "/v2/status" {
		raw(object{"protocol_version": 2, "auth": auth})
		return
	}
	if f.local {
		if r.Header.Get("X-BB-Consumer-Key") != private {
			f.t.Error("consumer key missing")
		}
		if path == "/v2/consumers/create" {
			raw(object{"identity": ident, "session_id": p["session_id"], "active": true})
			return
		}
		b, _ := json.Marshal(p["expected_identity"])
		var got identity
		json.Unmarshal(b, &got)
		if got != ident {
			f.t.Error("identity missing")
		}
	} else if r.Header.Get("Authorization") != "Bearer "+private {
		f.t.Error("missing auth")
	}
	reply := func(x any) {
		if f.local {
			if f.wrong {
				ident.Revision++
			}
			raw(object{"identity": ident, "result": x})
		} else {
			raw(x)
		}
	}
	switch {
	case path == "/media":
		file, _, e := r.FormFile("file")
		if e != nil {
			f.t.Error(e)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		f.uploads = append(f.uploads, data)
		raw(media{ID: "sheet", Size: len(data)})
	case path == "/media/photo":
		w.Write(f.uploads[0])
	case path == "/v2/downloads/start":
		f.starts++
		dest := filepath.Join(p["directory"].(string), "phone.png")
		f.download = object{"status": "pending", "operation_id": p["operation_id"], "origin_identity": ident, "task_id": "task", "planned_path": dest}
		w.WriteHeader(http.StatusAccepted)
		reply(f.download)
	case path == "/v2/downloads/get":
		f.gets++
		if p["task_id"] != "task" || f.download == nil {
			f.t.Error("unexpected task")
			return
		}
		dest := f.download["planned_path"].(string)
		if e := os.WriteFile(dest, f.uploads[0], 0600); e != nil {
			f.t.Error(e)
		}
		f.download["status"] = "succeeded"
		f.download["actual_path"] = dest
		reply(f.download)
	case path == "/v2/chat/read_messages" || path == "/conversations/"+phone+"/messages":
		if f.disconnect {
			f.disconnect = false
			http.Error(w, private, 503)
			return
		}
		pos, _ := strconv.Atoi(r.URL.Query().Get("after_position"))
		if f.local {
			pos = int(p["after_position"].(float64))
			if p["account"] != phone {
				f.t.Error("peer")
			}
		}
		var items []object
		for _, m := range f.history[pos:] {
			if f.local {
				m = object{"message": m, "blocks": []any{}}
			}
			items = append(items, m)
		}
		reply(object{"items": items, "has_more": false, "next_position": len(f.history)})
	case path == "/v2/operations/get" || strings.HasPrefix(path, "/operations/"):
		f.lookups++
		op := strings.TrimPrefix(path, "/operations/")
		if f.local {
			op = p["operation_id"].(string)
		}
		if m, ok := f.ops[op]; ok {
			reply(object{"operation_id": op, "status": "succeeded", "kind": "message", "message": m})
		} else {
			w.WriteHeader(404)
		}
	case path == "/messages" || path == "/messages/attachments" || path == "/v2/chat/send_message" || path == "/v2/chat/send_attachment":
		if p["target_account"] != phone {
			f.t.Error("target")
		}
		key := "client_nonce"
		if f.local {
			key = "operation_id"
		}
		op := p[key].(string)
		if f.ops[op] != nil {
			f.t.Error("unexpected replay")
		}
		var body string
		var extra object
		if content, ok := p["content"]; ok {
			if p["body_format"] != "markdown" {
				f.t.Error("markdown")
			}
			body = content.([]any)[0].(map[string]any)["text"].(string)
			f.texts = append(f.texts, body)
		} else {
			if f.local {
				b, _ := base64.StdEncoding.DecodeString(p["source"].(map[string]any)["base64"].(string))
				f.uploads = append(f.uploads, b)
			} else if p["media_id"] != "sheet" {
				f.t.Error("media")
			}
			extra = object{"kind": "attachment", "attachment": media{ID: "sheet"}}
		}
		m := f.appendMsg(machine, phone, body, "", extra)
		f.ops[op] = m
		if f.lose && strings.Contains(body, "**[#") {
			f.lose = false
			http.Error(w, private, 503)
			return
		}
		reply(m)
	default:
		f.t.Error("unknown endpoint", path)
		w.WriteHeader(404)
	}
}

func samples() []core.Attachment {
	var out []core.Attachment
	for i := 0; i < 10; i++ {
		img := image.NewRGBA(image.Rect(0, 0, 400, 300))
		for x := 0; x < 400; x++ {
			for y := 0; y < 300; y++ {
				c := color.RGBA{uint8(120 + i*12), uint8(180 + y/5), 235, 255}
				if (x-80-i*22)*(x-80-i*22)+(y-87)*(y-87) < 2500 {
					c = color.RGBA{255, 232, 155, 255}
				}
				if y > 110+(x+i*20)%210/2 {
					c = color.RGBA{90, 139, uint8(110 + i*12), 255}
				}
				if y > 270-x/5 {
					c = color.RGBA{30, 65, uint8(65 + i*12), 255}
				}
				img.SetRGBA(x, y, c)
			}
		}
		var b bytes.Buffer
		png.Encode(&b, img)
		out = append(out, core.Attachment{Name: fmt.Sprintf("%d.png", i+1), Data: b.Bytes()})
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	for _, mode := range []string{"server", "local"} {
		t.Run(mode, func(t *testing.T) {
			var logs bytes.Buffer
			old := log.Writer()
			log.SetOutput(&logs)
			defer log.SetOutput(old)
			f := &fake{t: t, local: mode == "local", lose: true, ops: map[string]object{}}
			srv := httptest.NewServer(f)
			defer srv.Close()
			for k, v := range map[string]string{"URL": srv.URL, "ACCOUNT": machine, "PEER": phone, "MODE": mode, "PASSWORD": private, "CONSUMER_KEY": private, "ORIGINALS": "1"} {
				t.Setenv("HUMAN_BB_"+k, v)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "test.db")
			var s *store.Store
			var a *Adapter
			open := func() {
				var e error
				s, e = store.Open(path)
				if e != nil {
					t.Fatal(e)
				}
				a, e = New(s, dir, "")
				if e != nil {
					t.Fatal(e)
				}
				if e = s.Configure("bb", a.Config()); e != nil {
					t.Fatal(e)
				}
			}
			open()
			defer func() { s.Close() }()
			ctx := context.Background()
			flush := func() error {
				for {
					d, c, e := s.Pending()
					if e == sql.ErrNoRows {
						return nil
					}
					if e != nil {
						return e
					}
					e = a.SendRequest(ctx, c, d)
					if e == core.Skipped {
						current, err := s.Get(d.Request.ID)
						if err != nil || current.Active() && current.Updated.Equal(d.Request.Updated) {
							t.Fatal("skipped current request", err)
						}
						if err = s.Skip(d); err != nil {
							return err
						}
						continue
					}
					if e != nil {
						return e
					}
					if e = s.Ack(d, true); e != nil {
						return e
					}
				}
			}
			drain := func() {
				if e := flush(); e != nil {
					t.Fatal(e)
				}
			}
			poll := func() error {
				return a.with(ctx, a.Config(), func(c *client) error {
					return c.poll(ctx, func(reply core.Reply) (core.HumanRequest, error) { return s.Apply(reply, "bb") })
				})
			}
			pull := func() {
				if e := poll(); e != nil {
					t.Fatal(e)
				}
			}
			makeReq := func(q core.Create) core.HumanRequest {
				q.SourceHost = "studio"
				q.SourceApp = "render"
				q.Channels = []string{"bb"}
				r, e := s.Create(q)
				if e != nil {
					t.Fatal(e)
				}
				return r
			}
			get := func(r core.HumanRequest) core.HumanRequest {
				v, e := s.Get(r.ID)
				if e != nil {
					t.Fatal(e)
				}
				return v
			}
			reply := func(body, ref string) { f.appendMsg(phone, machine, body, ref, nil) }
			reply("old", "")
			ask := makeReq(core.Create{Kind: "ask", Title: "今晚的预览版叫什么？", Multiline: true})
			if e := flush(); e != status(503) {
				t.Fatal(e)
			}
			s.Close()
			open()
			pull()
			if f.lookups != 1 {
				t.Fatal("poll ran before reconciliation")
			}
			drain()

			if f.lookups != 1 {
				t.Fatal("missing reconciliation")
			}
			askID := f.history[len(f.history)-1]["id"].(string)
			choose := makeReq(core.Create{Kind: "choose", Title: "导出哪些尺寸？", Options: []string{"横版", "方版", "竖版"}, Constraints: core.Constraints{Min: 1, Max: 2}})
			confirm := makeReq(core.Create{Kind: "confirm", Title: "永久删除 3 份旧样张？", Danger: true, Body: "无法撤回。"})
			drain()
			confirmID := f.history[len(f.history)-1]["id"].(string)
			reply("y", "")
			reply("maybe", confirmID)
			reply(choose.ShortID+" 2", askID)
			reply("y", "unknown")
			f.appendMsg("10000003", machine, "y", confirmID, nil)
			f.appendMsg(phone, machine, "y", confirmID, object{"conversation": object{"type": "group", "id": "other"}})
			f.appendMsg(phone, machine, "y", confirmID, object{"status": "recalled"})
			f.disconnect = true
			if e := poll(); e != status(503) {
				t.Fatal(e)
			}
			pull()
			if !get(ask).Active() || !get(choose).Active() || !get(confirm).Active() || !strings.Contains(strings.Join(f.texts, ""), "3 条") {
				t.Fatal("unsafe routing")
			}
			if !strings.Contains(strings.Join(f.texts, "\n"), "[#"+confirm.ShortID+"] 未提交。请引用原提问回 `y` 批准、`n` 拒绝") {
				t.Error("incorrect confirmation retry target")
			}
			reply("n", confirmID)
			pull()
			drain()
			if get(confirm).Status != "rejected" || !strings.Contains(f.texts[len(f.texts)-1], "[#"+confirm.ShortID+"] 已拒绝") || !get(ask).Active() || !get(choose).Active() {
				t.Fatal("correction did not reject only the original question")
			}
			confirm = makeReq(core.Create{Kind: "confirm", Title: "确认归档样张？"})
			drain()
			confirmID = f.history[len(f.history)-1]["id"].(string)
			reply("20261226 冬日\n预览", askID)
			reply(choose.ShortID[2:]+" 1、3 说明", "")
			reply("稍后 1h", confirmID)
			pull()
			s.Close()
			open()
			pull()
			drain()
			if get(ask).Response == nil || get(ask).Response.Text != "20261226 冬日\n预览" || get(choose).Response.Note != "说明" || get(confirm).Expires.Sub(confirm.Expires) != time.Hour {
				t.Fatal("wrong response")
			}
			reply("y", askID)
			reply("n", "missing")
			f.appendMsg(phone, machine, "y", "", object{"reply_to": object{"message_id": confirmID, "sender_account": machine, "recalled": true}})
			reply("[#"+ask.ShortID+"] y", confirmID)
			reply("H-000 y", "")
			pull()
			if !get(confirm).Active() {
				t.Fatal("stale fallback")
			}
			reply("好", "")
			pull()
			drain()
			if get(confirm).Response.Action != "approve" {
				t.Fatal("approval")
			}
			review := makeReq(core.Create{Kind: "review", Title: "选出三张封面", Attachments: samples(), Constraints: core.Constraints{Min: 3, Max: 3}})
			start := len(f.history)
			drain()
			if len(f.uploads) != 11 {
				t.Fatal(len(f.uploads))
			}
			sheet := f.uploads[0]
			img, e := png.Decode(bytes.NewReader(sheet))
			if e != nil || img.Bounds().Dx() != 1440 || img.Bounds().Dy() != 1992 {
				t.Fatal("sheet", e)
			}
			for i := 0; i < 10; i++ {
				x, y := 24+i%3*472, 104+i/3*472
				red, _, _, _ := img.At(x+24, y+12).RGBA()
				if red > 10000 {
					t.Fatal("badge", i)
				}
				red, _, _, _ = img.At(x+30, y+150).RGBA()
				if red < 25000 || red > 64000 {
					t.Fatal("image", i)
				}
			}
			for _, i := range []int{start, start + 1, start + 6} {
				_, id, e := s.Candidates(a.c.scope, f.history[i]["id"].(string), 999)
				if e != nil || id != review.ID {
					t.Fatal("unbound page", e)
				}
			}
			reply("2,5", f.history[start+1]["id"].(string))
			pull()
			if !get(review).Active() || !strings.Contains(f.texts[len(f.texts)-1], "请引用原提问，重发全部编号") {
				t.Error("selection correction")
			}
			reply("2,5,7 光影更好", f.history[start+6]["id"].(string))
			pull()
			drain()
			if get(review).Response.Note != "光影更好" {
				t.Fatal("selection")
			}
			input := makeReq(core.Create{Kind: "input", Title: "请补交打样记录", AllowFile: true})
			drain()
			inputID := f.history[len(f.history)-1]["id"].(string)
			f.appendMsg(phone, machine, "do not submit", "", object{"kind": "attachment", "attachment": media{ID: "invalid", Size: core.MaxBytes + 1}})
			pull()
			if !get(input).Active() {
				t.Fatal("partial result")
			}
			if !strings.Contains(f.texts[len(f.texts)-1], "请引用原提问，重发完整内容") {
				t.Error("attachment correction")
			}
			next := makeReq(core.Create{Kind: "input", Title: "输入批次"})
			drain()
			nextID := f.history[len(f.history)-1]["id"].(string)
			f.appendMsg(phone, machine, "", inputID, object{"kind": "attachment", "attachment": media{ID: "photo", Name: "../unsafe", Size: len(sheet)}})
			reply("20261226 冬日", nextID)
			if f.local {
				pull()
				pos, err := s.Cursor(a.c.scope)
				if err != nil || pos != int64(len(f.history)-2) || f.starts != 1 || f.gets != 0 || !get(input).Active() || !get(next).Active() {
					t.Fatal("pending download advanced cursor")
				}
				s.Close()
				open()
			}
			pull()
			drain()
			pull()
			if f.local && (f.starts != 1 || f.gets != 1) {
				t.Fatal("download replayed")
			}
			if got := get(next).Response; got == nil || got.Text != "20261226 冬日" {
				t.Error("follow-up input lost")
			}
			copies, err := filepath.Glob(filepath.Join(dir, "reply-*", "*"))
			if err != nil || len(copies) != 1 {
				t.Fatal("expected one delivered file", copies, err)
			}
			result := get(input).Response
			if result == nil || len(result.LocalPaths) != 1 || !strings.HasPrefix(result.LocalPaths[0], dir) {
				t.Fatal("paths")
			}
			b, e := os.ReadFile(result.LocalPaths[0])
			if e != nil || !bytes.Equal(b, sheet) {
				t.Fatal("download")
			}
			exp := makeReq(core.Create{Kind: "ask", Title: "等待超时", Timeout: "1ms"})
			time.Sleep(3 * time.Millisecond)
			if get(exp).Status != "expired" {
				t.Fatal("expiry")
			}
			drain()
			if f.local {
				f.wrong = true
				if e = poll(); e != core.Forbidden {
					t.Fatal("stale fence", e)
				}
			}
			all := strings.Join(f.texts, "\n\n")
			if !strings.Contains(all, "已过期") || !strings.Contains(all, "已回传") || strings.Contains(all+logs.String(), private) || strings.Contains(all, dir) {
				t.Fatal("receipts or disclosure")
			}
			if dest := os.Getenv("BB_SAMPLE_DIR"); dest != "" && !f.local {
				if e = os.WriteFile(filepath.Join(dest, "cards.md"), []byte(all), 0600); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(dest, "overview.png"), sheet, 0600); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestLocalDownloadStatus(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := &client{db: db, local: true, id: identity{machine, "generation", "consumer", 1}, scope: "local", dir: t.TempDir(), secret: private}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p object
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		if r.URL.Path == "/v2/downloads/start" {
			dest := filepath.Join(p["directory"].(string), "photo.png")
			if err := os.WriteFile(dest, []byte("image"), 0600); err != nil {
				t.Error(err)
				return
			}
			json.NewEncoder(w).Encode(object{"identity": c.id, "result": object{"operation_id": p["operation_id"], "origin_identity": c.id, "task_id": "task", "planned_path": dest, "actual_path": dest, "status": "succeeded"}})
		}
	}))
	defer srv.Close()
	c.base = srv.URL
	file, err := c.localFile(t.Context(), "instant", "photo", 100)
	if err != nil || string(file.Data) != "image" {
		t.Fatal("immediate download", err)
	}
	if _, err = c.localFile(t.Context(), "instant", "photo", 100); err != status(http.StatusAccepted) {
		t.Fatal("unexpected status accepted for get", err)
	}
}
