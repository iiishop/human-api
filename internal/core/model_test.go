package core

import "testing"

func TestResponseConstraints(t *testing.T) {
	r := HumanRequest{Create: Create{Kind: "review", Options: []string{"a", "b"}, Constraints: Constraints{Min: 1, Max: 1, AllowAnnotate: true}}}
	for _, a := range []Response{
		{Action: "answer", Selected: []int{1}, Annotations: []Annotation{{Index: 1, Width: 1, Height: 1, Note: " "}}},
		{Action: "answer", Selected: []int{1, 2}},
		{Action: "approve"},
		{Action: "answer", Selected: []int{1}, Annotations: []Annotation{{Index: 2, Width: 1, Height: 1}}},
		{Action: "answer", Selected: []int{1}, Annotations: []Annotation{{Index: 1, X: 0.1, Width: 1, Height: 1}}},
	} {
		if r.Validate(a) == nil {
			t.Error(a)
		}
	}
}
