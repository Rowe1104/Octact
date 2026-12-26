package cli

import (
	"strings"
	"testing"
)

func TestGUIParse(t *testing.T) {
	for _, args := range [][]string{
		{"gui", "capture", "--params", `{"window":"w"}`},
		{"gui", "capture", "--output", "relative", "--params", `{"window":"w"}`},
		{"gui", "capture", "--output", "/out.jpg", "--params", `{"window":"w","stream":"x"}`},
		{"gui", "windows", "--output", "/out.jpg"},
		{"gui", "wait", "--params", `{"condition":"text","query":"a"}`},
	} {
		if _, err := Parse(args, nil); err == nil {
			t.Fatal(args)
		}
	}
	c, e := Parse([]string{"gui", "capture", "--target", "lab", "--output", "/out.jpg", "--params-stdin", "--json"}, strings.NewReader(`{"window":"w"}`))
	if e != nil || !c.JSON || c.Call.Target != "lab" || c.Output != "/out.jpg" || c.Call.Payload["stream"] == nil {
		t.Fatal(c, e)
	}
}
