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

func TestPhone(t *testing.T) {
	r := core.HumanRequest{ID: "id", Create: core.Create{Kind: "confirm"}}
	for raw, want := range map[string]string{"YES": "approve", "ok": "approve", "同意": "approve", "确认": "approve", "好": "approve", "NO": "reject", "拒绝": "reject", "取消": "reject", "不同意": "reject", "later 30m": "snooze", "稍后 1h": "snooze", "稍后 0h": "", "好像不行": "", "later 1.1h": ""} {
		a, e := Parse(r, "id", raw)
		if (e == nil) != (want != "") || e == nil && a.Action != want {
			t.Error(raw, a, e)
		}
	}
	r.Kind = "choose"
	r.Options = []string{"a", "b", "c"}
	r.Constraints = core.Constraints{Min: 2, Max: 2}
	for _, raw := range []string{"2 3", "2、3", "2，3", "2, 3"} {
		a, e := Parse(r, "id", raw+" 第2张更好")
		if e != nil || a.Note != "第2张更好" {
			t.Error(raw, a, e)
		}
	}
	for _, raw := range []string{"1,2,", "1,2 3", "1,2 3abc", "1,,2", "1,2, 注"} {
		if _, e := Parse(r, "id", raw); e == nil {
			t.Error(raw)
		}
	}
}
