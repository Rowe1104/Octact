package node

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
)

func TestLANExecReply(t *testing.T) {
	read := func(code int, raw string) (json.RawMessage, error) {
		return readLANExecReply(&http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(raw))})
	}
	for _, tc := range []struct {
		status int
		raw    string
	}{
		{200, `{}`},
		{200, `{"exit_code":0,"stdout":"","stderr":"","timed_out":false,"truncated":false,"duration_ms":0,"extra":"private"}`},
		{200, `{"exit_code":0,"stdout":"\ufffd","stderr":"","timed_out":false,"truncated":false,"duration_ms":0}`},
		{200, `{"exit_code":0,"stdout":"","stderr":"","timed_out":false,"truncated":null,"duration_ms":0}`},
		{200, `{"exit_code":0,"stdout":"","stderr":"","timed_out":false,"truncated":false,"duration_ms":0`},
		{400, `{"error_code":"ERR_PRIVATE_ARGUMENT"}`},
		{500, `{"error_code":"ERR_BUSY","error_code":"ERR_TIMEOUT"}`},
		{503, ""},
	} {
		if out, err := read(tc.status, tc.raw); err != protocol.ErrOutcomeUnknown || out != nil {
			t.Fatal("untrusted command receipt")
		}
	}
	if _, err := read(400, `{"error_code":"ERR_NOT_FOUND"}`); err != protocol.ErrNotFound {
		t.Fatal("lost peer rejection")
	}
	payload := strings.Repeat("文", maxExecOutputBytes/3+1)
	wire, _ := json.Marshal(result{"exit_code": 0, "duration_ms": 1, "stdout": payload, "stderr": payload, "truncated": false, "timed_out": false})
	out, err := read(200, string(wire))
	var got struct {
		Stdout, Stderr string
		Truncated      bool
	}
	if err != nil || json.Unmarshal(out, &got) != nil || !got.Truncated || got.Stdout != got.Stderr || got.Stdout != payload[:maxExecOutputBytes/3*3] || !utf8.ValidString(got.Stdout) {
		t.Fatal("unsafe truncation")
	}
}

func TestLANExecLocalReceiptLoss(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error("incomplete request")
		}
		requests.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	rt := localapi.Runtime{Addr: srv.Listener.Addr().String(), LANAccess: localapi.LANAccess{LANExec: true}}
	_, err := rt.Call(t.Context(), "cli", "exec", json.RawMessage(`{"host":"lab","command":"ok"}`))
	if err == nil || err.Error() != "ERR_OUTCOME_UNKNOWN" || requests.Load() != 1 {
		t.Fatal("local receipt loss misreported or replayed")
	}
}
