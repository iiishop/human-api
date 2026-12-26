package bb

import (
	"testing"

	"github.com/iiishop/human-api/internal/core"
)

func TestReferenceFence(t *testing.T) {
	r := core.HumanRequest{ID: "one", ShortID: "H-4F212345", Status: "pending", Create: core.Create{Kind: "confirm"}}
	for _, test := range []struct {
		ref, body string
		ok        bool
	}{
		{"bad", "y", false}, {"one", "H-123 y", false}, {"one", "abc y", false}, {"one", "y", true}, {"", "4f2 y", true}, {"", "y", true}, {"", "H-000 y", false},
	} {
		got, _, _ := route([]core.HumanRequest{r}, test.ref, test.body)
		if (got.ID == "one") != test.ok {
			t.Error(test)
		}
	}
}

func TestFreeTextNumbers(t *testing.T) {
	for _, kind := range []string{"ask", "input"} {
		r := core.HumanRequest{ID: "one", ShortID: "H-4F212345", Status: "pending", Create: core.Create{Kind: kind}}
		other := core.HumanRequest{ID: "two", ShortID: "H-4F2ABCDE", Status: "pending"}
		for _, raw := range []string{"20261226 冬日", "2026 冬日", "12345678"} {
			for _, ref := range []string{"", "one"} {
				all := []core.HumanRequest{r}
				if ref != "" {
					all = append(all, other)
				}
				got, text, _ := route(all, ref, raw)
				if got.ID != r.ID || text != raw {
					t.Errorf("%s ref=%q lost %q", kind, ref, raw)
				}
			}
		}
		for _, raw := range []string{"H-20261226 冬日", "H-4F2ABCDE y", "4F2 y", "4F2ABCDE y"} {
			if got, _, _ := route([]core.HumanRequest{r, other}, r.ID, raw); got.ID != "" {
				t.Errorf("unsafe match %q", raw)
			}
		}
	}
}
