package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"octact/core/internal/protocol"
)

func TestCommands(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		action string
		want   protocol.Object
	}{
		{[]string{"status"}, "host_status", protocol.Object{}},
		{[]string{"status", "a"}, "host_status", protocol.Object{"host": "a"}},
		{[]string{"hosts"}, "hosts_list", protocol.Object{"ping": true}},
		{[]string{"hosts", "add", "-", "--alias", "a"}, "hosts_add", protocol.Object{"code": "secret", "alias": "a"}},
		{[]string{"hosts", "rm", "b"}, "hosts_delete", protocol.Object{"host": "b"}},
		{[]string{"hosts", "code"}, "connection_code", protocol.Object{}},
		{[]string{"exec", "--host", "a", "echo hi"}, "exec", protocol.Object{"host": "a", "command": "echo hi"}},
		{[]string{"exec", "go", "test", "a b"}, "exec", protocol.Object{"argv": []string{"go", "test", "a b"}}},
		{[]string{"audit", "--action", "exec", "--host", "a", "--limit", "3"}, "audit_query", protocol.Object{"action": "exec", "host": "a", "limit": 3}},
		{[]string{"audit", "--export", "jsonl"}, "audit_export", protocol.Object{"format": "jsonl"}},
		{[]string{"reset-token"}, "reset_token", protocol.Object{}},
	} {
		action, p, err := parse(tc.args, strings.NewReader("secret\n"))
		if err != nil || action != tc.action || !reflect.DeepEqual(p, tc.want) {
			t.Errorf("%v %s %v %v", tc.args, action, p, err)
		}
	}
	for _, args := range [][]string{{"hosts", "add"}, {"hosts", "rm", ""}, {"exec", "--host", "x"}, {"audit", "--export", "txt"}, {"audit", "--limit", "0"}, {"audit", "--limit", "3", "--limit", "4"}, {"status", "a", "b"}, {"reset-token", "now"}} {
		if _, _, err := parse(args, strings.NewReader("")); err == nil {
			t.Error(args)
		}
	}
	for _, args := range [][]string{{"--agent"}, {"--remove", ""}, {"--list", "x"}, {"--prompt", "arg"}} {
		if _, _, err := Setup(args); err == nil {
			t.Error(args)
		}
	}
}

func TestStatusCommandBoundary(t *testing.T) {
	for _, args := range [][]string{
		{"hosts", "add", "-", "--alias", "同事"}, {"v2", "hosts_add", "-"}, {"v2", "shutdown"}, {"v2", "exec", "-"},
		{"setup"}, {"setup", "--agent", "orca"}, {"mcp"}, {"serve"}, {"status", "同事"}, {"audit"}, {"reset-token"},
	} {
		if err := CheckStatusCommand(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"v2", "invite_issue", "-"}, {"invite_redeem", "-"}, {"v2", "invite_status", "-"},
		{"hosts", "add", "inline"}, {"v2", "hosts_add", "{}"}, {"hosts_add", "{}"},
		{"v2", "exec"}, {"v2", "exec", "{}"}, {"v2", "exec", "-", "-"}, {"v2", "host_status?x"}, {"v2", "settings_update"}, {"v2", "mcp"}, {"setup", "--agent", "all"}, {"setup", "--remove", "codex"}, {"exec"},
	} {
		if CheckStatusCommand(args) == nil {
			t.Errorf("unexpected command %v", args)
		}
	}
}

func TestRawExportAndCompatibility(t *testing.T) {
	var out bytes.Buffer
	call := func(_ context.Context, source, name string, args json.RawMessage) (json.RawMessage, error) {
		if source != "cli" || name != "audit_export" || string(args) != `{"format":"csv"}` {
			t.Error(source, name, string(args))
		}
		return json.RawMessage(`{"content":"id,action\n1,exec\n"}`), nil
	}
	if err := Command(t.Context(), []string{"audit", "--export", "csv"}, nil, &out, call); err != nil || out.String() != "id,action\n1,exec\n" {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := Run(t.Context(), []string{"audit_export", "-"}, strings.NewReader(`{"format":"csv"}`), &out, call); err != nil || !json.Valid(out.Bytes()) {
		t.Fatal(err, out.String())
	}
}
