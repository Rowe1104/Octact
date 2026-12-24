package app_test

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"octact/core/app"
)

type target struct{}

func (target) Target() (string, string) { return "linux", "arm64" }

func TestRun(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		var out, diag bytes.Buffer
		code := app.Run(target{}, []string{arg}, &out, &diag)
		if code != 0 || diag.Len() != 0 {
			t.Fatal(code, diag.String())
		}
		for _, s := range []string{app.Version, "linux/arm64", runtime.Version(), "revision=", "protocol=1.0 methods=[]"} {
			if !strings.Contains(out.String(), s) {
				t.Error(out.String())
			}
		}
	}
	for _, args := range [][]string{nil, {"version", "x"}, {"serve"}, {"exec", "secret"}, {"mcp"}, {"--json"}} {
		var out, diag bytes.Buffer
		code := app.Run(target{}, args, &out, &diag)
		if code != 2 || out.Len() != 0 || diag.String() != "usage: octact version\n" {
			t.Error(code, out.String(), diag.String())
		}
	}
}
