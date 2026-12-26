package replyparser

import (
	"strings"
	"testing"

	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/formatter"
)

func TestRouting(t *testing.T) {
	r := core.HumanRequest{ID: "one", ShortID: "H-ab12", Create: core.Create{Title: "question", Kind: "choose", Options: []string{"a", "b", "c"}, Constraints: core.Constraints{Min: 1, Max: 2}}}
	for _, tc := range []struct {
		ref, text string
		ok        bool
	}{
		{"one", "1,3", true}, {"", "H-ab12 1,2", true}, {"two", "H-ab12 1", false}, {"one", "H-aaaa 1", false}, {"", "1", false}, {"one", "1,1", false}, {"one", "4", false},
	} {
		if _, e := Parse(r, tc.ref, tc.text); (e == nil) != tc.ok {
			t.Error(tc, e)
		}
	}
	if md := formatter.Markdown(r); !strings.Contains(md, "H-ab12") || !strings.Contains(md, "3. c") {
		t.Fatal(md)
	}
}
