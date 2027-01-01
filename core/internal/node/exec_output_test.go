package node

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Mirror the independent raw byte limits applied by the two platform writers.
type cappedExecHost struct {
	fixture
	stdout, stderr string
}

func (h cappedExecHost) Exec(_ context.Context, req ports.ExecRequest) (ports.ExecResult, error) {
	capture := func(s string) []byte { return []byte(s[:min(len(s), req.MaxOut)]) }
	return ports.ExecResult{
		Stdout:    capture(h.stdout),
		Stderr:    capture(h.stderr),
		Truncated: len(h.stdout) > req.MaxOut || len(h.stderr) > req.MaxOut,
	}, nil
}

func TestExecOutputBoundary(t *testing.T) {
	const limit = 512 << 10
	check := func(t *testing.T, stdout, stderr, wantOut, wantErr string, truncated bool) {
		t.Helper()
		e := New(cappedExecHost{stdout: stdout, stderr: stderr}, t.TempDir(), "test")
		v, err := e.handleExec(t.Context(), []byte(`{"command":"sample"}`))
		if err != nil {
			t.Fatal(err)
		}
		got := v.(result)
		if got["stdout"] != wantOut || got["stderr"] != wantErr || got["truncated"] != truncated {
			t.Fatalf("stdout match=%t stderr match=%t truncated=%v, want %t", got["stdout"] == wantOut, got["stderr"] == wantErr, got["truncated"], truncated)
		}
	}
	// A full but untruncated sibling may end in bytes that look like a
	// partial UTF-8 rune. It must still use the normal console decoder.
	sibling := strings.Repeat("a", limit-2) + "\xe4\xb8"
	wantSibling := protocol.DecodeConsole([]byte(sibling))
	for _, ch := range []string{"é", "中", "🐙"} {
		for n := 1; n < len(ch); n++ {
			t.Run(fmt.Sprintf("%s/%d", ch, n), func(t *testing.T) {
				const head = "中文\n&\"\\🐙"
				prefix := head + strings.Repeat("x", limit-n-len(head))
				check(t, prefix+ch, sibling, prefix, wantSibling, true)
				check(t, sibling, prefix+ch+"more", wantSibling, prefix, true)
				// The capture window can split the next rune too.
				check(t, prefix+ch+"🐙", prefix+ch+"x中", prefix, prefix, true)
			})
		}
	}
	t.Run("aligned", func(t *testing.T) {
		full := strings.Repeat("🐙", limit/4)
		check(t, full, sibling, full, wantSibling, false)
		check(t, full+"x", full+"xyz", full, full, true)
	})
	t.Run("BOM", func(t *testing.T) {
		prefix := strings.Repeat("文", limit/3-1)
		check(t, "\xef\xbb\xbf"+prefix+"字", "", prefix, "", true)
	})
	t.Run("GB18030", func(t *testing.T) {
		// GB18030 涓汉 starts like UTF-8 为, but the final BA rules it out.
		for _, n := range []int{0, 1, limit/2 - 1} {
			pad := strings.Repeat("a", limit-2-2*n)
			raw := strings.Repeat("\xc2\xb7", n) + pad + "\xe4\xb8\xba\xba"
			want := strings.Repeat("路", n) + pad + "涓"
			check(t, raw, raw+"more", want, want, true)
		}
	})
	t.Run("invalid lookahead", func(t *testing.T) {
		// The same bytes after the boundary may be invalid at EOF but
		// still possible at a capture limit. Check both streams separately.
		prefix := strings.Repeat("a", limit-2)
		raw := prefix + "为"
		for _, tail := range []string{"\xe4", "\xe4\xb8", "x\xba!", "\xf0\x80!", "\xed\xa0!", "\xf4\x90!"} {
			check(t, raw+tail, "", wantSibling, "", true)
		}
		check(t, raw+"\xe4", raw+"中文", wantSibling, prefix, true)
	})
	t.Run("fallback", func(t *testing.T) {
		check(t, sibling+"!", sibling, wantSibling, wantSibling, true)
		for _, raw := range []string{
			"\xff\xfe" + strings.Repeat("\x2d\x4e", limit/2-1),
			"\xfe\xff" + strings.Repeat("\x4e\x2d", limit/2-1),
			strings.Repeat("\xd6\xd0", limit/2-1) + "\xe4\xb8",
			strings.Repeat("a", limit-2) + "\xf0\x80",
			strings.Repeat("a", limit-2) + "\xff\xe4",
			"\ufffd" + strings.Repeat("a", limit-5) + "\xe4\xb8",
			strings.Repeat("a", limit-2) + "\xef\xbf",
		} {
			want := protocol.DecodeConsole([]byte(raw))
			if !utf8.ValidString(want) || strings.ContainsRune(want, utf8.RuneError) {
				t.Fatal("invalid reference text")
			}
			check(t, raw+"!", raw, want, want, true)
			// Even a continuation byte must not override an invalid
			// prefix, UTF-16 BOM or a replacement character.
			check(t, raw+"\xbd", raw, want, want, true)
		}
	})
}
