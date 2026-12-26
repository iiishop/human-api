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
