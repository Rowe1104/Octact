package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestMCPServeV2Tools(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		defer outW.Close()
		done <- Serve(t.Context(), inR, outW, "0.3.0-test", func(_ context.Context, source, action string, args json.RawMessage) (json.RawMessage, error) {
			if source != "mcp" {
				t.Errorf("unexpected source %q", source)
			}
			return json.Marshal(map[string]any{"echo_action": action, "args": json.RawMessage(args)})
		})
	}()

	scan := bufio.NewScanner(outR)
	scan.Buffer(make([]byte, 64<<10), 1<<20)
	send := func(msg string) {
		if _, err := io.WriteString(inW, msg+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	readLine := func() string {
		if !scan.Scan() {
			t.Fatalf("unexpected EOF: %v", scan.Err())
		}
		return scan.Text()
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	initResp := readLine()
	if !strings.Contains(initResp, `"protocolVersion":"2025-11-25"`) {
		t.Fatalf("unexpected initialize response: %s", initResp)
	}

	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	listResp := readLine()
	for _, tool := range []string{`"hosts_list"`, `"exec"`, `"fs_transfer"`, `"log_tail"`, `"process_start"`, `"pty_open"`, `"tunnel_open"`, `"gui_windows"`, `"audit_export"`} {
		if !strings.Contains(listResp, tool) {
			t.Fatalf("tools/list missing %s: %s", tool, listResp)
		}
	}

	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"exec","arguments":{"host":"local","command":"echo hi"}}}`)
	callResp := readLine()
	if !strings.Contains(callResp, `echo_action`) || !strings.Contains(callResp, `exec`) {
		t.Fatalf("tools/call unexpected: %s", callResp)
	}

	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
