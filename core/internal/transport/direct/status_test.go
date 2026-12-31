package direct

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"octact/core/internal/protocol"
)

type exchangeBuffer struct {
	io.Reader
	io.Writer
}

func TestStatusOnly(t *testing.T) {
	a, b := identity(t, "A"), identity(t, "B")
	caller := a.Settings().NodeID
	token := b.Settings().Token
	var calls int
	src := func(context.Context) (protocol.PeerStatus, error) {
		calls++
		return protocol.PeerStatus{}, errors.New("unavailable")
	}
	for _, tc := range []struct {
		line, extra string
		want        int
	}{
		{"POST /v2/status", "", 400},
		{"GET /v2/settings", "", 400},
		{"GET /v2/status?x", "", 400},
		{"GET /v2/status", "Content-Length: 1\r\n", 400},
		{"GET /v2/status", "Authorization: Bearer " + token + "\r\n", 401},
		{"GET /v2/status", "X-Octact-Peer: " + caller + "\r\n", 401},
		{"GET /v2/status", "", 500},
	} {
		raw := tc.line + " HTTP/1.1\r\nHost: test\r\nX-Octact-Peer: " + caller + "\r\nAuthorization: Bearer " + token + "\r\n" + tc.extra + "\r\n"
		var reply bytes.Buffer
		serveStatus(t.Context(), exchangeBuffer{strings.NewReader(raw), &reply}, b, caller, src)
		res, err := http.ReadResponse(bufio.NewReader(&reply), nil)
		if err != nil || res.StatusCode != tc.want {
			t.Fatalf("%s expected HTTP %d", tc.line, tc.want)
		}
		res.Body.Close()
	}
	if calls != 1 {
		t.Fatalf("collector reached %d times", calls)
	}
}

func TestRequireCompleteResponse(t *testing.T) {
	pin := strings.Repeat("1", 64)
	body := `{"node_id":"` + pin + `","name":"测试","version":"2"}`
	for _, tc := range []struct {
		name, body string
		extra      int
		want       error
	}{
		{"truncated", body, 10, io.ErrUnexpectedEOF},
		{"wrong node", strings.Replace(body, pin, strings.Repeat("2", 64), 1), 0, protocol.ErrAuth},
		{"duplicated ID", `{"node_id":"` + pin + `",` + body[1:], 0, protocol.ErrParse},
		{"oversize", body + strings.Repeat(" ", maxStatus), 0, protocol.ErrLimit},
		{"encoding", body + "\xff", 0, protocol.ErrEncoding},
		{"replacement", strings.Replace(body, "测试", `\ufffd`, 1), 0, protocol.ErrEncoding},
		{"extra response", body + body, 0, protocol.ErrParse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "https://127.0.0.1/v2/status", nil)
			if err != nil {
				t.Fatal(err)
			}
			wire := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(tc.body)+tc.extra, tc.body)
			got, err := roundTrip(exchangeBuffer{strings.NewReader(wire), io.Discard}, req, pin)
			if !errors.Is(err, tc.want) || got != (protocol.PeerStatus{}) {
				t.Fatalf("unexpected status or error: %v", err)
			}
		})
	}
}
