// Package replyparser accepts only explicit routing and response syntax.
package replyparser

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/iiishop/human-api/internal/core"
)

var delay = regexp.MustCompile(`^(later|稍后)\s+([1-9][0-9]*[mh])$`)

// Parse receives a trusted reference or requires an explicit full code.
func Parse(r core.HumanRequest, ref, text string) (core.Response, error) {
	text = strings.TrimSpace(text)
	if ref != "" && ref != r.ID {
		return core.Response{}, core.Invalid
	}
	if head := strings.Fields(text); len(head) > 0 && strings.HasPrefix(strings.ToUpper(head[0]), "H-") {
		if !strings.EqualFold(head[0], r.ShortID) {
			return core.Response{}, core.Invalid
		}
		text = strings.TrimSpace(text[len(head[0]):])
	} else if ref == "" {
		return core.Response{}, core.Invalid
	}
	return Answer(r, text, nil)
}

// Answer parses a single message after the adapter has resolved its request.
func Answer(r core.HumanRequest, text string, files []core.Attachment) (core.Response, error) {
	a := core.Response{Action: "answer", Attachments: files}
	if len(files) > 0 && r.Kind != "ask" && r.Kind != "input" {
		return a, core.Invalid
	}
	switch r.Kind {
	case "confirm":
		s := strings.ToLower(strings.TrimSpace(text))
		switch s {
		case "y", "yes", "ok", "同意", "确认", "好":
			a.Action = "approve"
		case "n", "no", "拒绝", "取消", "不同意":
			a.Action = "reject"
		default:
			m := delay.FindStringSubmatch(s)
			if m == nil {
				return a, core.Invalid
			}
			if _, err := core.Duration(m[2]); err != nil {
				return a, err
			}
			a.Action = "snooze"
			a.Duration = m[2]
		}
	case "choose", "review":
		// Preserve the original note, including punctuation, by consuming the
		// separators directly from the unmodified input.
		s := strings.TrimSpace(text)
		for {
			n := 0
			for n < len(s) && s[n] >= '0' && s[n] <= '9' {
				n++
			}
			i, err := strconv.Atoi(s[:n])
			if err != nil {
				return a, core.Invalid
			}
			a.Selected = append(a.Selected, i)
			tail := s[n:]
			s = strings.TrimLeftFunc(tail, unicode.IsSpace)
			if s == "" {
				break
			}
			if sep, size := utf8.DecodeRuneInString(s); strings.ContainsRune(",、，", sep) {
				s = strings.TrimSpace(s[size:])
				continue
			}
			if len(tail) == len(s) {
				return a, core.Invalid
			}
			if s[0] < '0' || s[0] > '9' {
				a.Note = s
				break
			}
		}
	case "ask", "input":
		if !r.Multiline && strings.ContainsAny(text, "\r\n") {
			return a, core.Invalid
		}
		a.Text = text
	default:
		return a, core.Invalid
	}
	return a, r.Validate(a)
}
