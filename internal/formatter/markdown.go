package formatter

import (
	"fmt"
	"strings"

	"github.com/iiishop/human-api/internal/core"
)

func Markdown(r core.HumanRequest) string {
	var b strings.Builder
	if r.Danger {
		b.WriteString("⚠️ **Confirmation required**\n\n")
	}
	fmt.Fprintf(&b, "**%s · %s**\n\n%s\n\n", r.ShortID, r.Title, r.Body)
	for i, opt := range r.Options {
		fmt.Fprintf(&b, "%d. %s\n", i+1, opt)
	}
	switch r.Kind {
	case "confirm":
		b.WriteString("Reply y / n")
	case "choose", "review":
		fmt.Fprintf(&b, "\nSelect %d–%d by number, separated by commas", r.Constraints.Min, r.Constraints.Max)
	default:
		b.WriteString("Reply with text")
	}
	return b.String()
}
