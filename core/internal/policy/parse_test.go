package policy

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"octact/core/internal/protocol"
)

func example(t testing.TB) string {
	t.Helper()
	b, err := os.ReadFile("../../../examples/policy.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetTargetOnlyChangesOneOutboundRoute(t *testing.T) {
	raw := []byte(example(t))
	before, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	added, e := SetTarget(raw, "desktop-test", true)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := SetTarget(added, "desktop-test", true); e == nil {
		t.Fatal("stale route request")
	}
	if _, e := SetTarget(raw, "../external", true); e == nil {
		t.Fatal("invalid alias")
	}
	restored, e := SetTarget(added, "desktop-test", false)
	if e != nil {
		t.Fatal(e)
	}
	after, e := Parse(restored)
	if e != nil || after.ResourceDigest() != before.ResourceDigest() || after.config.Server != before.config.Server || strings.Join(after.config.Targets, ",") != strings.Join(before.config.Targets, ",") || strings.Join(after.config.Inbound, ",") != strings.Join(before.config.Inbound, ",") {
		t.Fatal("route changed unrelated settings")
	}
}

func TestParse(t *testing.T) {
	raw := example(t)
	s, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := s.config
	if c.Server.Enabled || !c.Server.Private || c.GUI.Quality != 78 || c.Exec.Output != 524288 || c.Audit.Files != 10 || len(s.denied) != 3 {
		t.Fatal("wrong policy values")
	}
	exact := append([]byte(raw+"\n#"), bytes.Repeat([]byte{' '}, MaxBytes-len(raw)-2)...)
	if _, err = Parse(exact); err != nil {
		t.Fatal(err)
	}
	if _, err = Parse(append(exact, ' ')); err != protocol.ErrLimit {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "\xff" + raw, "\ufeff" + raw, "#\ufffd\n" + raw, raw + "\n---\n", raw + "\n---\n" + raw, raw + "\n...\ninvalid"} {
		if s, err = Parse([]byte(bad)); err == nil || s != nil {
			t.Fatal("accepted invalid document")
		}
	}
	for _, change := range [][2]string{
		{"version: 1", "version: 2"}, {"version: 1", "version: 1.0"}, {"version: 1", "version: !!int 1"}, {"version: 1", "version: ! 1"},
		{"version: 1", "version: &v 1"}, {"version: 1", "version: 1\n'version': 1"}, {"server:", "extra: false\nserver:"},
		{"enabled: false", "enabled: 'false'"}, {"enabled: false", "enabled: false\n  enabled: true"}, {"enabled: false", "enabled: 0"},
		{"enabled: false", "enabled: &off false\n  <<: *off"}, {"allow_public: false", "allow_public: true"}, {"enabled: true", "enabled: false"},
		{"max_files: 10", "max_files: 1"}, {"retain_days: 30", "retain_days: null"}, {"rotate_bytes: 10485760", "rotate_bytes: 0"},
		{"timeout_max_sec: 300", "timeout_max_sec: 301"}, {"max_output_bytes: 524288", "max_output_bytes: 524289"},
		{"edge: 1280", "edge: 1281"}, {"quality: 78", "quality: 29"}, {"active_ms: 3000", "active_ms: 60001"},
		{"**/*.db\"", "**/*.txt\""}, {"**/.env.*", "a**b"}, {"**/.env.*", "../x"}, {"denied_patterns:", "denied_patterns: [invalid]\n  other:"},
		{"(?i)mkfs", "("}, {"default_scopes: [readonly]", "default_scopes: [readonly, exec]"},
		{"local_scopes: [readonly]", "local_scopes: [exec]"}, {"local_scopes: [readonly]", "local_scopes: [readonly, gui.input]"},
		{"local_scopes: [readonly]", "local_scopes: [readonly, gui.inspect, gui.input]"},
		{"[readonly]", "[readonly, readonly]"}, {"[readonly]", "[readonly, admin]"}, {"[readonly]", "! [readonly]"},
		{"outbound_targets: []", "outbound_targets: [local]"}, {"outbound_targets: []", "outbound_targets: [Bench]"},
		{"allowed_programs: []", "allowed_programs: [tool]"}, {"allowed_read_roots: []", "allowed_read_roots: ['/']"},
		{"allowed_write_roots: []", "allowed_write_roots: ['C:\x5c..\\x']"}, {"allowed_read_roots: []", "allowed_read_roots: ['/x/NUL.txt']"},
		{"allowed_endpoints: []", "allowed_endpoints: ['8.8.8.8:53']"}, {"allowed_destinations: []", "allowed_destinations: ['localhost:80']"},
		{"127.0.0.1:7680", "[::ffff:8.8.8.8]:80"}, {"127.0.0.1:7680", "\\uFFFD"},
	} {
		bad := strings.Replace(raw, change[0], change[1], 1)
		if _, err := Parse([]byte(bad)); err == nil || bad == raw {
			t.Error(change)
		}
	}
}

func TestPathsAndAddresses(t *testing.T) {
	raw := strings.NewReplacer("allowed_programs: []", "allowed_programs: ['E:\\工具 目录\\测试😀.exe', '/opt/中文/O''Neil/é']", "allowed_endpoints: []", "allowed_endpoints: ['[fd00::1]:1', '100.64.0.1:65535']").Replace(example(t))
	if _, err := Parse([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	for _, ep := range []string{"[::1]:80", "[::ffff:10.0.0.1]:80", "100.127.255.255:90", "172.16.0.1:23", "192.168.0.1:443"} {
		if !validAddress(ep) {
			t.Error(ep)
		}
	}
	for _, ep := range []string{"0.0.0.0:80", "[::]:80", "[fd00::1%eth0]:80", "10.0.0.1:0", "[fe80::1]:80", "::1:80", "10.0.0.1:65536", "100.128.0.1:22", "127.0.0.1:080"} {
		if validAddress(ep) {
			t.Error(ep)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(example(f)))
	f.Add([]byte("x: &a [*a]"))
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := Parse(b)
		if (err == nil) != (s != nil) {
			t.Fatal("inconsistent parse result")
		}
	})
}
