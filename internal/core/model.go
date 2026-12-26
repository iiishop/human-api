package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

var (
	Skipped   = errors.New("obsolete delivery")
	Invalid   = errors.New("invalid request or response")
	Conflict  = errors.New("already resolved or idempotency mismatch")
	Forbidden = errors.New("invalid channel or token")
)

const MaxBytes = 8 << 20

type Attachment struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Size int    `json:"size,omitempty"`
	Data []byte `json:"data,omitempty"`
}

type Constraints struct {
	Min             int  `json:"min,omitempty"`
	Max             int  `json:"max,omitempty"`
	Ordered         bool `json:"ordered,omitempty"`
	RequireAnnotate bool `json:"require_annotate,omitempty"`
	AllowAnnotate   bool `json:"allow_annotate,omitempty"`
}

type Create struct {
	Kind        string       `json:"kind,omitempty"`
	Title       string       `json:"title"`
	Body        string       `json:"body,omitempty"`
	SourceHost  string       `json:"source_host,omitempty"`
	SourceApp   string       `json:"source_app,omitempty"`
	Options     []string     `json:"options,omitempty"`
	Constraints Constraints  `json:"selection_constraints,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Channels    []string     `json:"channels,omitempty"`
	Key         string       `json:"idempotency_key,omitempty"`
	Timeout     string       `json:"timeout,omitempty"`
	Danger      bool         `json:"danger,omitempty"`
	Multiline   bool         `json:"multiline,omitempty"`
	DiffIndex   int          `json:"diff_index,omitempty"`
	AllowFile   bool         `json:"allow_file,omitempty"`
}

type HumanRequest struct {
	Create
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Status   string    `json:"status"`
	Expires  time.Time `json:"expires_at"`
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
	Response *Response `json:"response_json,omitempty"`
	By       string    `json:"answered_by,omitempty"`
	Via      string    `json:"answered_via,omitempty"`
}

type Annotation struct {
	Index  int     `json:"index"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Note   string  `json:"note,omitempty"`
}

// Zero is a valid edge, but missing or null coordinates are not positions.
func (b *Annotation) UnmarshalJSON(data []byte) error {
	type plain Annotation
	var wire struct {
		plain
		X *float64 `json:"x"`
		Y *float64 `json:"y"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&wire) != nil || wire.X == nil || wire.Y == nil {
		return Invalid
	}
	*b = Annotation(wire.plain)
	b.X, b.Y = *wire.X, *wire.Y
	return nil
}

type Response struct {
	Note        string       `json:"note,omitempty"`
	LocalPaths  []string     `json:"local_paths,omitempty"`
	Action      string       `json:"action"`
	Text        string       `json:"text,omitempty"`
	Selected    []int        `json:"selected,omitempty"`
	Annotations []Annotation `json:"annotations,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Duration    string       `json:"duration,omitempty"`
}

type Reply struct {
	ExpectedUpdate string      `json:"-"`
	Checkpoint     *Checkpoint `json:"-"`
	Response
	ID    string `json:"id,omitempty"`
	By    string `json:"answered_by,omitempty"`
	Token string `json:"access_token,omitempty"`
}

func (r HumanRequest) Active() bool { return r.Status == "pending" || r.Status == "snoozed" }

func Files(files []Attachment) error {
	total := 0
	for _, f := range files {
		total += len(f.Data)
		if len(f.Name) > 255 || !filepath.IsLocal(f.Name) || strings.ContainsAny(f.Name, "/\\:\r\n\x00") || f.Name == "." || len(f.Data) == 0 || total > MaxBytes || f.ID != "" || f.Size != 0 {
			return Invalid
		}
	}
	return nil
}

func Duration(s string) (time.Duration, error) {
	d, e := time.ParseDuration(s)
	if e != nil || d <= 0 || d > 365*24*time.Hour {
		return 0, Invalid
	}
	return d, nil
}

func (c *Create) Prepare() (time.Duration, error) {
	if strings.TrimSpace(c.Title) == "" || Files(c.Attachments) != nil {
		return 0, Invalid
	}
	if c.DiffIndex < 0 || c.DiffIndex > len(c.Attachments) || c.Kind != "review" && (c.Constraints.AllowAnnotate || c.Constraints.RequireAnnotate) {
		return 0, Invalid
	}
	if c.Constraints.RequireAnnotate {
		c.Constraints.AllowAnnotate = true
	}
	switch c.Kind {
	case "review":
		if len(c.Attachments) == 0 {
			return 0, Invalid
		}
		c.Options = nil
		for _, f := range c.Attachments {
			c.Options = append(c.Options, f.Name)
		}
	case "choose":
		if len(c.Options) == 0 {
			return 0, Invalid
		}
		for _, o := range c.Options {
			if strings.TrimSpace(o) == "" {
				return 0, Invalid
			}
		}
	case "ask", "confirm", "input":
		if len(c.Options) > 0 || c.Constraints != (Constraints{}) {
			return 0, Invalid
		}
	default:
		return 0, Invalid
	}
	if len(c.Options) > 0 {
		s := &c.Constraints
		if s.Ordered && s.Min == 0 && s.Max == 0 {
			s.Min = len(c.Options)
		}
		if s.Min == 0 {
			s.Min = 1
		}
		if s.Max == 0 {
			s.Max = s.Min
		}
		if s.Min < 1 || s.Max < s.Min || s.Max > len(c.Options) {
			return 0, Invalid
		}
	}
	if c.Timeout == "" {
		c.Timeout = "30m"
	}
	return Duration(c.Timeout)
}

func (r HumanRequest) Validate(a Response) error {
	if len(a.LocalPaths) > 0 || a.Note != "" && (len(r.Options) == 0 || a.Action != "answer") {
		return Invalid
	}
	if Files(a.Attachments) != nil {
		return Invalid
	}
	if len(a.Attachments) > 0 && r.Kind != "ask" && !(r.Kind == "input" && r.AllowFile) {
		return Invalid
	}
	if a.Action != "snooze" && a.Duration != "" {
		return Invalid
	}
	switch a.Action {
	case "snooze", "reject", "cancel":
		if len(a.Selected)+len(a.Annotations)+len(a.Attachments) > 0 {
			return Invalid
		}
	case "approve":
		if r.Kind != "confirm" || len(a.Selected)+len(a.Annotations) > 0 {
			return Invalid
		}
	case "answer":
		if r.Kind == "confirm" {
			return Invalid
		}
		if len(r.Options) == 0 && strings.TrimSpace(a.Text) == "" && len(a.Attachments) == 0 {
			return Invalid
		}
		s := r.Constraints
		if len(a.Selected) < s.Min || len(a.Selected) > s.Max {
			return Invalid
		}
		seen := map[int]bool{}
		for _, i := range a.Selected {
			if i < 1 || i > len(r.Options) || seen[i] {
				return Invalid
			}
			seen[i] = true
		}
		if s.RequireAnnotate && len(a.Annotations) == 0 {
			return Invalid
		}
		for _, b := range a.Annotations {
			if strings.TrimSpace(b.Note) == "" || !seen[b.Index] || !s.AllowAnnotate || b.X < 0 || b.Y < 0 || b.Width <= 0 || b.Height <= 0 || b.X+b.Width > 1 || b.Y+b.Height > 1 {
				return Invalid
			}
		}
	default:
		return Invalid
	}
	return nil
}
