// Package replyparser accepts only explicit routing and response syntax.
package replyparser

import (
	"strconv"
	"strings"

	"github.com/iiishop/human-api/internal/core"
)

// Parse receives the request ID resolved from a trusted message reference.
// Without a reference the first field must be the request's short code.
func Parse(r core.HumanRequest, ref, text string) (core.Response, error) {
	var a core.Response
	if ref != "" && ref != r.ID {
		return a, core.Invalid
	}
	text = strings.TrimSpace(text)
	head, rest, _ := strings.Cut(text, " ")
	if strings.HasPrefix(strings.ToUpper(head), "H-") {
		if !strings.EqualFold(head, r.ShortID) {
			return a, core.Invalid
		}
		text = strings.TrimSpace(rest)
	} else if ref == "" {
		return a, core.Invalid
	}
	a.Action = "answer"
	switch r.Kind {
	case "confirm":
		switch strings.ToLower(text) {
		case "y":
			a.Action = "approve"
		case "n":
			a.Action = "reject"
		default:
			return a, core.Invalid
		}
	case "choose", "review":
		for _, part := range strings.Split(text, ",") {
			i, e := strconv.Atoi(strings.TrimSpace(part))
			if e != nil {
				return a, core.Invalid
			}
			a.Selected = append(a.Selected, i)
		}
	case "ask", "input":
		a.Text = text
	default:
		return a, core.Invalid
	}
	return a, r.Validate(a)
}
