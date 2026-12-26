package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/iiishop/human-api/internal/api"
	"github.com/iiishop/human-api/internal/channels"
	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
	"github.com/spf13/pflag"
)

type client string

func (c client) request(ctx context.Context, method, path string, body, out any) error {
	b, e := json.Marshal(body)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, method, string(c)+"/api/requests"+path, bytes.NewReader(b))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := (&http.Client{Timeout: 40 * time.Second}).Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("%d %s", res.StatusCode, data)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (c client) submit(ctx context.Context, q core.Create, async bool) (r core.HumanRequest, e error) {
	e = c.request(ctx, "POST", "", q, &r)
	for e == nil && !async && r.Active() {
		e = c.request(ctx, "GET", "/"+r.ID+"/wait", nil, &r)
	}
	return
}

func serve(addr, path, root, public, web string) error {
	host, _, e := net.SplitHostPort(addr)
	if e != nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("use a loopback IP and port")
	}
	path, e = database(path)
	if e != nil {
		return e
	}
	l, e := net.Listen("tcp", addr)
	if e != nil {
		return e
	}
	defer l.Close()
	s, e := store.Open(path)
	if e != nil {
		return e
	}
	defer s.Close()
	app := api.Server{Store: s, Registry: core.Registry(channels.Local{}, channels.Webhook{})}
	if e = configureBB(s, app.Registry, path, public); e != nil {
		return e
	}
	if web != "" {
		app.Web, e = os.OpenRoot(web)
		if e != nil {
			return e
		}
		defer app.Web.Close()
		if f, err := app.Web.Stat("index.html"); err != nil || !f.Mode().IsRegular() {
			return errors.New("web directory requires index.html")
		}
	}
	if root != "" {
		app.Root, e = os.OpenRoot(root)
		if e != nil {
			return e
		}
		defer app.Root.Close()
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	handler, e := app.Start(ctx)
	if e != nil {
		return e
	}
	fmt.Printf("{\"url\":\"http://%s\"}\n", l.Addr())
	return (&http.Server{Handler: handler, ReadTimeout: 30 * time.Second, ReadHeaderTimeout: 5 * time.Second}).Serve(l)
}

func main() {
	code, e := run(os.Args[1:])
	if e != nil {
		json.NewEncoder(os.Stderr).Encode(map[string]string{"error": e.Error()})
		os.Exit(1)
	}
	os.Exit(code)
}

func run(args []string) (int, error) {
	if len(args) == 0 {
		return 1, errors.New("usage: human serve|ask|choose|confirm|review|input|status|list|cancel|respond|mcp")
	}
	op := args[0]
	f := pflag.NewFlagSet(op, pflag.ContinueOnError)
	var q core.Create
	q.SourceHost, _ = os.Hostname()
	q.SourceApp = "human"
	q.Kind = op
	server := f.String("server", "http://127.0.0.1:8787", "service URL")
	listen := f.String("listen", "127.0.0.1:8787", "loopback IP:port")
	public := f.String("public-url", "", "HTTPS base for recipient-authorized request cards")
	db := f.String("db", "", "SQLite file")
	web := f.String("web-dir", os.Getenv("HUMAN_WEB_DIR"), "Vite build directory")
	root := f.String("attachment-root", "", "allow path registration under this directory")
	output := f.String("output", "json", "output format")
	async := f.Bool("async", false, "return after creation")
	f.StringVar(&q.Timeout, "timeout", "30m", "request lifetime")
	f.StringVar(&q.SourceHost, "host-label", q.SourceHost, "source host")
	f.StringVar(&q.Key, "idempotency-key", "", "deduplicate creation")
	f.StringSliceVar(&q.Channels, "channel", nil, "channel names")
	f.StringVar(&q.Body, "body", "", "details")
	f.StringSliceVar(&q.Options, "options", nil, "choices")
	multi := f.Bool("multi", false, "multiple choices")
	f.IntVar(&q.Constraints.Min, "min", 0, "minimum choices")
	f.IntVar(&q.Constraints.Max, "max", 0, "maximum choices")
	f.BoolVar(&q.Constraints.Ordered, "sort", false, "rank selections (all by default)")
	f.BoolVar(&q.Constraints.RequireAnnotate, "require-annotate", false, "require a review annotation")
	f.BoolVar(&q.Constraints.AllowAnnotate, "annotate", false, "allow rectangles")
	f.BoolVar(&q.Danger, "danger", false, "dangerous operation")
	f.BoolVar(&q.Multiline, "multiline", false, "multiline text")
	f.BoolVar(&q.AllowFile, "allow-file", false, "allow file input")
	paths := f.StringArray("attach", nil, "local file (repeatable)")
	diff := f.String("diff", "", "diff file")
	var a core.Reply
	f.StringVar(&a.Action, "action", "answer", "answer, approve, reject or snooze")
	f.StringVar(&a.Text, "text", "", "answer text")
	f.StringVar(&a.By, "by", "", "responder")
	f.StringVar(&a.Duration, "duration", "", "snooze duration")
	f.IntSliceVar(&a.Selected, "select", nil, "indices for respond or count for choose/review")
	raw := f.String("json", "", "response JSON")
	if e := f.Parse(args[1:]); e != nil {
		if errors.Is(e, pflag.ErrHelp) {
			return 0, nil
		}
		return 1, e
	}
	if *output != "json" {
		return 1, core.Invalid
	}
	c := client(strings.TrimSuffix(*server, "/"))
	ctx := context.Background()
	switch op {
	case "channel":
		if f.NArg() != 2 || f.Arg(0) != "test" || f.Arg(1) != "bb" {
			return 1, core.Invalid
		}
		if e := testBB(ctx, *db); e != nil {
			return 1, e
		}
		return 0, nil
	case "serve":
		if f.Changed("server") && !f.Changed("listen") {
			u, err := url.Parse(*server)
			if err != nil || u.Scheme != "http" || u.Host == "" {
				return 1, core.Invalid
			}
			*listen = u.Host
		}
		return 0, serve(*listen, *db, *root, *public, *web)
	case "mcp":
		return 0, mcpServe(ctx, c)
	case "list":
		var all []core.HumanRequest
		if e := c.request(ctx, "GET", "", nil, &all); e != nil {
			return 1, e
		}
		return 0, json.NewEncoder(os.Stdout).Encode(all)
	}
	if f.NArg() < 1 {
		return 1, core.Invalid
	}
	q.Title = f.Arg(0)
	if op == "review" {
		q.Title = "Review"
		*paths = append(f.Args(), *paths...)
	}
	if op == "choose" || op == "review" {
		if len(a.Selected) > 0 {
			if len(a.Selected) != 1 || a.Selected[0] < 1 {
				return 1, core.Invalid
			}
			q.Constraints.Min = a.Selected[0]
			q.Constraints.Max = a.Selected[0]
		}
	}
	if *multi && q.Constraints.Max == 0 {
		q.Constraints.Max = len(q.Options)
		if op == "review" {
			q.Constraints.Max = len(*paths)
		}
	}
	if *diff != "" {
		*paths = append(*paths, *diff)
		q.DiffIndex = len(*paths)
	}
	remaining := core.MaxBytes
	for _, path := range *paths {
		info, e := os.Stat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() > int64(remaining) {
			return 1, core.Invalid
		}
		file, e := core.ReadFile(os.Open, path, remaining)
		if e != nil {
			return 1, e
		}
		remaining -= len(file.Data)
		q.Attachments = append(q.Attachments, file)
	}
	var r core.HumanRequest
	var e error
	path := "/" + url.PathEscape(f.Arg(0))
	switch op {
	case "status":
		e = c.request(ctx, "GET", path, nil, &r)
	case "cancel":
		e = c.request(ctx, "POST", path+"/cancel", nil, &r)
	case "respond":
		a.Attachments = q.Attachments
		if *raw != "" {
			if e = json.Unmarshal([]byte(*raw), &a); e != nil {
				return 1, e
			}
		}
		e = c.request(ctx, "POST", path+"/respond", a, &r)
	case "ask", "confirm", "choose", "input", "review":
		r, e = c.submit(ctx, q, *async)
	default:
		return 1, core.Invalid
	}
	if e != nil {
		return 1, e
	}
	code := 0
	if !*async && op != "status" && op != "respond" && op != "cancel" {
		code = map[string]int{"rejected": 2, "expired": 3, "cancelled": 4}[r.Status]
	}
	return code, json.NewEncoder(os.Stdout).Encode(r)
}
