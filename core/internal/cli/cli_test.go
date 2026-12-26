package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"octact/core/internal/protocol"
)

const (
	testFP   = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	testUUID = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
	testURI  = "octact://pair?v=1&ep=10.20.0.8:7680&fp=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&tok=BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB&scopes=readonly"
)

func wireError(code protocol.Code, msg string) protocol.Object {
	env, _ := protocol.FailureEnvelope(code, "")
	e := env["error"].(protocol.Object)
	e["message"] = msg
	return e
}

type fakeBackend struct {
	callFn      func(ctx context.Context, req CallRequest) (CallResponse, error)
	hostsFn     func(ctx context.Context) ([]HostInfo, error)
	adminFn     func(ctx context.Context, req AdminRequest) (AdminResponse, error)
	pauseFn     func(ctx context.Context, req PauseRequest) (AdminResponse, error)
	syncApplyFn func(ctx context.Context, req SyncApplyRequest) (CallResponse, error)
	logFollowFn func(ctx context.Context, req LogFollowRequest, onLine func(string) error) (CallResponse, error)
}

func (f *fakeBackend) Call(ctx context.Context, req CallRequest) (CallResponse, error) {
	if f.callFn != nil {
		return f.callFn(ctx, req)
	}
	return CallResponse{Result: protocol.Object{"ok": true}}, nil
}

func (f *fakeBackend) Hosts(ctx context.Context) ([]HostInfo, error) {
	if f.hostsFn != nil {
		return f.hostsFn(ctx)
	}
	return nil, nil
}

func (f *fakeBackend) Admin(ctx context.Context, req AdminRequest) (AdminResponse, error) {
	if f.adminFn != nil {
		return f.adminFn(ctx, req)
	}
	return AdminResponse{Result: protocol.Object{"ok": true}}, nil
}

func (f *fakeBackend) Pause(ctx context.Context, req PauseRequest) (AdminResponse, error) {
	if f.pauseFn != nil {
		return f.pauseFn(ctx, req)
	}
	return AdminResponse{Result: protocol.Object{"ok": true}}, nil
}

func (f *fakeBackend) SyncApply(ctx context.Context, req SyncApplyRequest) (CallResponse, error) {
	if f.syncApplyFn != nil {
		return f.syncApplyFn(ctx, req)
	}
	return CallResponse{Result: protocol.Object{"matched": []any{}, "revision": strings.Repeat("a", 64)}}, nil
}

func (f *fakeBackend) LogFollow(ctx context.Context, req LogFollowRequest, onLine func(string) error) (CallResponse, error) {
	if f.logFollowFn != nil {
		return f.logFollowFn(ctx, req, onLine)
	}
	return CallResponse{Result: protocol.Object{"lines": []any{}, "truncated": false}}, nil
}

type fakeTTY struct {
	exclusive     bool
	readBuf       []byte
	readErr       error
	revealFn      func(ctx context.Context, secret []byte) error
	revealedCopy  string
	seenSecretRef []byte
}

func (t *fakeTTY) IsExclusiveTTY() bool { return t.exclusive }

func (t *fakeTTY) ReadSecretLine(_ context.Context, _ string) ([]byte, error) {
	if t.readErr != nil {
		return nil, t.readErr
	}
	buf := append([]byte(nil), t.readBuf...)
	t.seenSecretRef = buf
	return buf, nil
}

func (t *fakeTTY) RevealSecret(ctx context.Context, secret []byte) error {
	t.revealedCopy = string(secret)
	t.seenSecretRef = secret
	if t.revealFn != nil {
		return t.revealFn(ctx, secret)
	}
	return nil
}

func fixedNow() time.Time { return time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC) }

func decodeSingleJSONLine(t *testing.T, raw []byte) protocol.Object {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("expected single JSON line, got %q", string(raw))
	}
	obj, err := protocol.ParseStrictJSON([]byte(lines[0]), protocol.MaxControl)
	if err != nil {
		t.Fatalf("invalid JSON line %q: %v", lines[0], err)
	}
	return obj
}

func TestAll40ErrorExitCodes(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/architecture/interfaces.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile(`(?m)^\| (-[0-9]+) \| (ERR_[A-Z_]+) \| ([0-9]+) \|`).FindAllStringSubmatch(string(doc), -1)
	if len(rows) != 40 {
		t.Fatalf("expected 40 v1 error rows, got %d", len(rows))
	}
	for _, row := range rows {
		code := protocol.Code(row[2])
		wantExit, err := strconv.Atoi(row[3])
		if err != nil {
			t.Fatal(err)
		}
		t.Run(string(code), func(t *testing.T) {
			if n, ok := code.Number(); !ok || strconv.Itoa(n) != row[1] {
				t.Fatalf("wrong numeric code %v", n)
			}
			if got := ExitCode(code); got != wantExit {
				t.Fatalf("ExitCode(%s) = %d, want %d", code, got, wantExit)
			}
			var stdout, stderr bytes.Buffer
			b := &fakeBackend{
				callFn: func(context.Context, CallRequest) (CallResponse, error) {
					return CallResponse{Error: wireError(code, "denied")}, nil
				},
			}
			exit := Run(context.Background(), []string{"status", "--json"}, Options{
				Backend: b,
				Stdout:  &stdout,
				Stderr:  &stderr,
				Now:     fixedNow,
			})
			if exit != wantExit {
				t.Fatalf("Run exit = %d, want %d", exit, wantExit)
			}
			if stderr.Len() != 0 {
				t.Fatalf("unexpected stderr in --json mode: %q", stderr.String())
			}
			env := decodeSingleJSONLine(t, stdout.Bytes())
			if env["ok"] != false {
				t.Fatalf("expected ok=false, got %v", env)
			}
			gotCode, ok := protocol.ErrorCode(env["error"].(protocol.Object))
			if !ok || gotCode != code {
				t.Fatalf("got error code %q, want %q", gotCode, code)
			}
		})
	}
}

func TestBusinessCommandsAndFormatting(t *testing.T) {
	t.Run("hosts with nulls", func(t *testing.T) {
		linux := "linux"
		online := true
		lat := int64(12)
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			hostsFn: func(context.Context) ([]HostInfo, error) {
				return []HostInfo{
					{Alias: "bench-a", OS: &linux, Online: &online, LatencyMS: &lat},
					{Alias: "bench-b"},
				}, nil
			},
		}
		exit := Run(context.Background(), []string{"hosts", "--json"}, Options{Backend: b, Stdout: &stdout, Stderr: &stderr})
		if exit != 0 || stderr.Len() != 0 {
			t.Fatalf("exit=%d stderr=%q", exit, stderr.String())
		}
		env := decodeSingleJSONLine(t, stdout.Bytes())
		if env["ok"] != true {
			t.Fatal(env)
		}
		if _, hasReqID := env["request_id"]; hasReqID {
			t.Fatal("read-only hosts should not have request_id")
		}
		items := env["result"].(protocol.Object)["items"].([]any)
		if len(items) != 2 {
			t.Fatal(items)
		}
		second := items[1].(protocol.Object)
		if second["alias"] != "bench-b" || second["os"] != nil || second["online"] != nil || second["latency_ms"] != nil {
			t.Fatalf("expected null unknown values, got %v", second)
		}
	})

	t.Run("status default target and timeout", func(t *testing.T) {
		var gotReq CallRequest
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			callFn: func(_ context.Context, req CallRequest) (CallResponse, error) {
				gotReq = req
				return CallResponse{Result: protocol.Object{"node_id": testFP, "os": "linux", "arch": "amd64", "default_shell": "sh", "path_sep": "/", "case_sensitive_fs": true, "display_server": "headless", "gui_ready": false, "gui_unavailable_reason": "ERR_HEADLESS_DISPLAY", "displays": []any{}, "scopes": []string{"readonly"}, "paused": false}}, nil
			},
		}
		exit := Run(context.Background(), []string{"status", "--json"}, Options{Backend: b, Stdout: &stdout, Stderr: &stderr})
		if exit != 0 {
			t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
		}
		if gotReq.Target != "local" || gotReq.TimeoutMS != 30000 || gotReq.Method != "node.status" || gotReq.RequestID != "" {
			t.Fatalf("unexpected call req: %+v", gotReq)
		}
	})

	t.Run("doctor and request-status with params-stdin", func(t *testing.T) {
		var gotReq CallRequest
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			callFn: func(_ context.Context, req CallRequest) (CallResponse, error) {
				gotReq = req
				return CallResponse{Result: protocol.Object{"state": "unknown"}}, nil
			},
		}
		in := strings.NewReader(`{"request_id":"` + testUUID + `"}`)
		exit := Run(context.Background(), []string{"request-status", "--target", "bench-b", "--timeout-ms", "5000", "--params-stdin", "--json"}, Options{
			Backend: b,
			Stdin:   in,
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if exit != 0 {
			t.Fatalf("exit=%d out=%s", exit, stdout.String())
		}
		if gotReq.Target != "bench-b" || gotReq.TimeoutMS != 5000 || gotReq.Method != "node.request_status" {
			t.Fatalf("unexpected req: %+v", gotReq)
		}
		if gotReq.Payload["request_id"] != testUUID {
			t.Fatalf("unexpected payload: %v", gotReq.Payload)
		}
	})

	t.Run("exec shorthand auto request_id and nonzero exit 50", func(t *testing.T) {
		var gotReq CallRequest
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			callFn: func(_ context.Context, req CallRequest) (CallResponse, error) {
				gotReq = req
				return CallResponse{Result: protocol.Object{
					"exit_code": 7,
					"stdout":    "out",
					"stderr":    "fail",
					"truncated": false,
				}}, nil
			},
		}
		exit := Run(context.Background(), []string{"exec", "--target", "bench-a", "--json", "--", "/bin/sh", "-c", "exit 7"}, Options{
			Backend: b,
			Stdout:  &stdout,
			Stderr:  &stderr,
			Now:     fixedNow,
		})
		if exit != 50 {
			t.Fatalf("expected exit 50 for non-zero exec, got %d", exit)
		}
		if !protocol.ValidUUIDv7(gotReq.RequestID) {
			t.Fatalf("expected auto UUIDv7 request_id, got %q", gotReq.RequestID)
		}
		wantArgv := []any{"/bin/sh", "-c", "exit 7"}
		if !reflect.DeepEqual(gotReq.Payload["argv"], wantArgv) {
			t.Fatalf("got argv %v, want %v", gotReq.Payload["argv"], wantArgv)
		}
		env := decodeSingleJSONLine(t, stdout.Bytes())
		if env["ok"] != false || env["request_id"] != gotReq.RequestID {
			t.Fatalf("unexpected env: %v", env)
		}
		res := env["result"].(protocol.Object)
		if res["stdout"] != "out" || res["exit_code"].(json.Number).String() != "7" {
			t.Fatalf("result not preserved: %v", res)
		}
	})

	t.Run("exec timeout preserves request_id and exits 40", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			callFn: func(context.Context, CallRequest) (CallResponse, error) {
				return CallResponse{}, context.DeadlineExceeded
			},
		}
		exit := Run(context.Background(), []string{"exec", "--request-id", testUUID, "--json", "--", "sleep", "5"}, Options{
			Backend: b,
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if exit != 40 {
			t.Fatalf("expected exit 40, got %d", exit)
		}
		env := decodeSingleJSONLine(t, stdout.Bytes())
		if env["ok"] != false || env["request_id"] != testUUID {
			t.Fatalf("expected request_id on timeout, got %v", env)
		}
		code, _ := protocol.ErrorCode(env["error"].(protocol.Object))
		if code != ErrTimeout {
			t.Fatalf("expected ERR_TIMEOUT, got %s", code)
		}
	})

	t.Run("sync manifest and sync apply", func(t *testing.T) {
		var gotApply SyncApplyRequest
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			syncApplyFn: func(_ context.Context, req SyncApplyRequest) (CallResponse, error) {
				gotApply = req
				return CallResponse{Result: protocol.Object{"matched": []any{"a.txt"}, "revision": strings.Repeat("b", 64)}}, nil
			},
		}
		exit := Run(context.Background(), []string{"sync", "apply", "--target", "bench-b", "--source", `E:\build\dist`, "--root", "/opt/app", "--json"}, Options{
			Backend: b,
			Stdout:  &stdout,
			Stderr:  &stderr,
			Now:     fixedNow,
		})
		if exit != 0 {
			t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
		}
		if gotApply.Source != `E:\build\dist` || gotApply.Root != "/opt/app" || !protocol.ValidUUIDv7(gotApply.RequestID) {
			t.Fatalf("unexpected sync apply req: %+v", gotApply)
		}
		env := decodeSingleJSONLine(t, stdout.Bytes())
		if env["ok"] != true || env["request_id"] != gotApply.RequestID {
			t.Fatalf("unexpected env: %v", env)
		}
	})

	t.Run("log tail follow streams lines then terminal JSON", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			logFollowFn: func(_ context.Context, req LogFollowRequest, onLine func(string) error) (CallResponse, error) {
				if !protocol.ValidFingerprint(req.Payload["stream"].(string)) || req.Payload["path"] != "/var/log/app.log" {
					t.Fatalf("unexpected payload: %v", req.Payload)
				}
				if err := onLine("第一行"); err != nil {
					return CallResponse{}, err
				}
				if err := onLine("second line"); err != nil {
					return CallResponse{}, err
				}
				return CallResponse{Result: protocol.Object{"lines": []any{}, "truncated": false}}, nil
			},
		}
		exit := Run(context.Background(), []string{"log", "tail", "--follow", "--params", `{"path":"/var/log/app.log","lines":10}`, "--json"}, Options{
			Backend: b,
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if exit != 0 || stderr.Len() != 0 {
			t.Fatalf("exit=%d stderr=%q", exit, stderr.String())
		}
		lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
		if len(lines) != 3 {
			t.Fatalf("expected 3 JSON lines, got %d: %q", len(lines), stdout.String())
		}
		l1, err := protocol.ParseStrictJSON([]byte(lines[0]), protocol.MaxControl)
		if err != nil || l1["event"] != "line" || l1["line"] != "第一行" {
			t.Fatalf("bad line 1: %v %v", l1, err)
		}
		l2, err := protocol.ParseStrictJSON([]byte(lines[1]), protocol.MaxControl)
		if err != nil || l2["event"] != "line" || l2["line"] != "second line" {
			t.Fatalf("bad line 2: %v %v", l2, err)
		}
		term, err := protocol.ParseStrictJSON([]byte(lines[2]), protocol.MaxControl)
		if err != nil || term["ok"] != true {
			t.Fatalf("bad terminal: %v %v", term, err)
		}
	})

	t.Run("mcp rejects --json and invokes RunMCP", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		exit := Run(context.Background(), []string{"mcp", "--json"}, Options{Stdout: &stdout, Stderr: &stderr})
		if exit != 2 || stdout.Len() != 0 {
			t.Fatalf("mcp --json must fail with exit 2 and empty stdout, got exit=%d stdout=%q", exit, stdout.String())
		}
		called := false
		exit = Run(context.Background(), []string{"mcp"}, Options{
			Stdout: &stdout,
			Stderr: &stderr,
			RunMCP: func(context.Context) error {
				called = true
				return nil
			},
		})
		if exit != 0 || !called {
			t.Fatalf("exit=%d called=%v", exit, called)
		}
	})
}

func TestLocalAdminCommands(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantVerb   string
		wantAction string
		wantArgs   protocol.Object
	}{
		{"identity", []string{"identity", "--json"}, "identity", "", protocol.Object{}},
		{"inspect", []string{"inspect", "--json"}, "inspect", "", protocol.Object{}},
		{"pending", []string{"pending", "--json"}, "pending", "", protocol.Object{}},
		{"peers inbound", []string{"peers", "--direction", "inbound", "--json"}, "peers", "", protocol.Object{"direction": "inbound"}},
		{"peers outbound", []string{"peers", "--direction", "outbound", "--json"}, "peers", "", protocol.Object{"direction": "outbound"}},
		{"serve listen", []string{"serve", "--listen", "10.20.0.8:7680", "--json"}, "serve", "", protocol.Object{"listen": "10.20.0.8:7680"}},
		{"serve listen ipv6", []string{"serve", "--listen", "[::1]:7680", "--json"}, "serve", "", protocol.Object{"listen": "[::1]:7680"}},
		{"serve off", []string{"serve", "--off", "--json"}, "serve", "", protocol.Object{"off": true}},
		{"approve", []string{"approve", "--id", "req-1", "--fp", testFP, "--json"}, "approve", "", protocol.Object{"id": "req-1", "fp": testFP}},
		{"reject", []string{"reject", "--id", "req-1", "--json"}, "reject", "", protocol.Object{"id": "req-1"}},
		{"grant", []string{"grant", "--fp", testFP, "--generation", "3", "--scopes", "readonly,sync,readonly", "--json"}, "grant", "", protocol.Object{"fp": testFP, "generation": uint64(3), "scopes": []string{"readonly", "sync"}}},
		{"revoke", []string{"revoke", "--fp", testFP, "--json"}, "revoke", "", protocol.Object{"fp": testFP}},
		{"forget", []string{"forget", "--name", "bench-b", "--json"}, "forget", "", protocol.Object{"name": "bench-b"}},
		{"policy check", []string{"policy", "check", "--json"}, "policy", "check", protocol.Object{}},
		{"policy apply", []string{"policy", "apply", "--json"}, "policy", "apply", protocol.Object{}},
		{"resume", []string{"resume", "--json"}, "resume", "", protocol.Object{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got AdminRequest
			var stdout, stderr bytes.Buffer
			b := &fakeBackend{
				adminFn: func(_ context.Context, req AdminRequest) (AdminResponse, error) {
					got = req
					return AdminResponse{Result: protocol.Object{"ok": true}}, nil
				},
			}
			exit := Run(context.Background(), tc.args, Options{Backend: b, Stdout: &stdout, Stderr: &stderr, Now: fixedNow})
			if exit != 0 || stderr.Len() != 0 {
				t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
			}
			if got.Verb != tc.wantVerb || got.Action != tc.wantAction || !protocol.ValidUUIDv7(got.RequestID) {
				t.Fatalf("unexpected admin req: %+v", got)
			}
			if !reflect.DeepEqual(got.Args, tc.wantArgs) {
				t.Fatalf("got args %#v, want %#v", got.Args, tc.wantArgs)
			}
			if _, hasJSON := got.Args["json"]; hasJSON {
				t.Fatal("--json must not be forwarded to admin args")
			}
		})
	}

	t.Run("pause uses dedicated stop channel", func(t *testing.T) {
		adminCalled := false
		pauseCalled := false
		var corrID string
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			adminFn: func(context.Context, AdminRequest) (AdminResponse, error) {
				adminCalled = true
				return AdminResponse{}, nil
			},
			pauseFn: func(_ context.Context, req PauseRequest) (AdminResponse, error) {
				pauseCalled = true
				corrID = req.CorrelationID
				return AdminResponse{Result: protocol.Object{"paused": true}}, nil
			},
		}
		exit := Run(context.Background(), []string{"pause", "--json"}, Options{Backend: b, Stdout: &stdout, Stderr: &stderr, Now: fixedNow})
		if exit != 0 || adminCalled || !pauseCalled || !protocol.ValidUUIDv7(corrID) {
			t.Fatalf("exit=%d admin=%v pause=%v corr=%q", exit, adminCalled, pauseCalled, corrID)
		}
	})

	t.Run("all admin commands reject --target", func(t *testing.T) {
		adminCmds := [][]string{
			{"identity", "--target", "local"},
			{"inspect", "--target", "bench-b"},
			{"pending", "--target", "bench-b"},
			{"peers", "--direction", "inbound", "--target", "bench-b"},
			{"serve", "--off", "--target", "bench-b"},
			{"invite", "--target", "bench-b"},
			{"pair", "--name", "bench-b", "--stdin", "--target", "bench-b"},
			{"approve", "--id", "1", "--fp", testFP, "--target", "bench-b"},
			{"reject", "--id", "1", "--target", "bench-b"},
			{"grant", "--fp", testFP, "--generation", "1", "--scopes", "readonly", "--target", "bench-b"},
			{"revoke", "--fp", testFP, "--target", "bench-b"},
			{"forget", "--name", "bench-b", "--target", "bench-b"},
			{"policy", "check", "--target", "bench-b"},
			{"policy", "apply", "--target", "bench-b"},
			{"pause", "--target", "bench-b"},
			{"resume", "--target", "bench-b"},
		}
		for _, args := range adminCmds {
			if _, err := Parse(args, nil); err == nil {
				t.Errorf("admin command accepted --target: %v", args)
			}
		}
	})
}

func TestInviteSecretTTYAndZeroing(t *testing.T) {
	t.Run("invite rejected without exclusive TTY even with --json", func(t *testing.T) {
		backendCalled := false
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			adminFn: func(context.Context, AdminRequest) (AdminResponse, error) {
				backendCalled = true
				return AdminResponse{}, nil
			},
		}
		exit := Run(context.Background(), []string{"invite", "--grant", "readonly", "--json"}, Options{
			Backend: b,
			TTY:     &fakeTTY{exclusive: false},
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if exit != 30 || backendCalled {
			t.Fatalf("expected exit 30 and no backend call, got exit=%d called=%v", exit, backendCalled)
		}
	})

	t.Run("invite displays only on SecretTTY, zeros buffer, never leaks to stdout/stderr", func(t *testing.T) {
		tty := &fakeTTY{exclusive: true}
		var stdout, stderr bytes.Buffer
		var wireURI []byte
		shown := 0
		b := &fakeBackend{
			adminFn: func(ctx context.Context, req AdminRequest) (AdminResponse, error) {
				wireURI = []byte(testURI)
				if err := req.OnReveal(ctx, RevealEvent{RequestID: req.RequestID, URI: wireURI, Shown: func(ctx context.Context, id string) error {
					deadline, ok := ctx.Deadline()
					if !ok || time.Until(deadline) > 5*time.Second || id != req.RequestID {
						t.Fatal("unbound shown")
					}
					shown++
					return nil
				}}); err != nil {
					return AdminResponse{}, err
				}
				// Duplicate reveal for same request_id must fail.
				if err := req.OnReveal(ctx, RevealEvent{RequestID: req.RequestID, URI: []byte(testURI)}); err == nil {
					t.Error("expected duplicate reveal to be rejected")
				}
				return AdminResponse{Result: protocol.Object{"expires_at": int64(1735000000000), "scopes": []string{"readonly"}}}, nil
			},
		}
		exit := Run(context.Background(), []string{"invite", "--grant", "readonly,readonly", "--json"}, Options{
			Backend: b,
			TTY:     tty,
			Stdout:  &stdout,
			Stderr:  &stderr,
			Now:     fixedNow,
		})
		if exit != 0 {
			t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
		}
		if shown != 1 || tty.revealedCopy != testURI {
			t.Fatalf("SecretTTY did not receive URI: %q", tty.revealedCopy)
		}
		if strings.Contains(stdout.String(), "octact://pair?") || strings.Contains(stderr.String(), "octact://pair?") {
			t.Fatalf("secret leaked to stdout/stderr: out=%q err=%q", stdout.String(), stderr.String())
		}
		for i, ch := range wireURI {
			if ch != 0 {
				t.Fatalf("wire URI buffer not zeroed at %d", i)
			}
		}
		for i, ch := range tty.seenSecretRef {
			if ch != 0 {
				t.Fatalf("tty secret buffer not zeroed at %d", i)
			}
		}
	})

	t.Run("invite reveal timeout voids invite", func(t *testing.T) {
		tty := &fakeTTY{
			exclusive: true,
			revealFn: func(ctx context.Context, _ []byte) error {
				<-ctx.Done()
				return ctx.Err()
			},
		}
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			adminFn: func(ctx context.Context, req AdminRequest) (AdminResponse, error) {
				if err := req.OnReveal(ctx, RevealEvent{RequestID: req.RequestID, URI: []byte(testURI), Shown: func(context.Context, string) error { t.Fatal("late ack"); return nil }}); err != nil {
					return AdminResponse{}, err
				}
				return AdminResponse{Result: protocol.Object{"ok": true}}, nil
			},
		}
		exit := Run(context.Background(), []string{"invite", "--json"}, Options{
			Backend:       b,
			TTY:           tty,
			Stdout:        &stdout,
			Stderr:        &stderr,
			RevealTimeout: 30 * time.Millisecond,
		})
		if exit != 40 {
			t.Fatalf("expected timeout exit 40, got %d (%s)", exit, stdout.String())
		}
	})
}

func TestPairSecretTTYAndValidation(t *testing.T) {
	t.Run("pair reads from exclusive TTY, omits stdin in args, zeros buffer", func(t *testing.T) {
		tty := &fakeTTY{exclusive: true, readBuf: []byte(testURI + "\r\n")}
		var got AdminRequest
		var stdout, stderr bytes.Buffer
		b := &fakeBackend{
			adminFn: func(_ context.Context, req AdminRequest) (AdminResponse, error) {
				got = req
				got.Args = maps.Clone(req.Args)
				return AdminResponse{Result: protocol.Object{"node_id": testFP, "scopes": []string{"readonly"}}}, nil
			},
		}
		exit := Run(context.Background(), []string{"pair", "--name", "bench-b", "--stdin", "--json"}, Options{
			Backend: b,
			TTY:     tty,
			Stdout:  &stdout,
			Stderr:  &stderr,
			Now:     fixedNow,
		})
		if exit != 0 {
			t.Fatalf("exit=%d out=%s", exit, stdout.String())
		}
		if got.Args["name"] != "bench-b" || got.Args["uri"] != testURI {
			t.Fatalf("unexpected pair args: %v", got.Args)
		}
		if _, hasStdin := got.Args["stdin"]; hasStdin {
			t.Fatal("pair args must omit stdin")
		}
		for i, ch := range tty.seenSecretRef {
			if ch != 0 {
				t.Fatalf("pair URI buffer not zeroed at %d", i)
			}
		}
	})

	t.Run("pair rejects non-interactive pipe, argv URI, and reserved local alias", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		exit := Run(context.Background(), []string{"pair", "--name", "bench-b", "--stdin", "--json"}, Options{
			Backend: &fakeBackend{},
			TTY:     &fakeTTY{exclusive: false},
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if exit != 30 {
			t.Fatalf("expected exit 30 on non-interactive TTY, got %d", exit)
		}
		for _, bad := range [][]string{
			{"pair", "--name", "bench-b", "--uri", testURI},
			{"pair", "--name", "bench-b", testURI},
			{"pair", "--name", "bench-b"},
			{"pair", "--name", "local", "--stdin"},
		} {
			if _, err := Parse(bad, nil); err == nil {
				t.Errorf("accepted invalid pair args: %v", bad)
			}
		}
	})
}

func TestStrictParsingRejections(t *testing.T) {
	badCases := [][]string{
		{},
		{"unknown-cmd"},
		{"status", "--unknown", "1"},
		{"status", "--target", "local", "--target", "local"},
		{"status", "--json", "--json"},
		{"status", "--target", "BAD_ALIAS"},
		{"status", "--timeout-ms", "0"},
		{"status", "--timeout-ms", "300001"},
		{"status", "--request-id", testUUID},
		{"status", "--params", `{}`, "--params-stdin"},
		{"status", "--params", `{"extra":1}`},
		{"exec"},
		{"exec", "--"},
		{"exec", "--", ""},
		{"exec", "--params", `{"argv":["ls"]}`, "--", "ls"},
		{"exec", "--params-stdin", "--", "ls"},
		{"exec", "--request-id", "not-a-uuid", "--", "ls"},
		{"sync"},
		{"sync", "unknown"},
		{"sync", "apply", "--source", "relative/path", "--root", "/opt/app"},
		{"sync", "apply", "--source", "/opt/../etc", "--root", "/opt/app"},
		{"sync", "apply", "--source", "/opt/src", "--root", "/opt/app", "--params", `{}`},
		{"sync", "apply", "--source", "/opt/src", "--root", "/opt/app", "--stream", testFP},
		{"sync", "apply", "--source", "/opt/src", "--root", "/opt/app", "--changes", "[]"},
		{"sync", "apply", "--source", "/opt/src", "--root", "/opt/app", "--sha256", strings.Repeat("a", 64)},
		{"log"},
		{"log", "head"},
		{"log", "tail", "--params", `{"path":"/var/log/a","lines":10,"stream":"` + testFP + `"}`},
		{"mcp", "--json"},
		{"mcp", "--target", "local"},
		{"serve"},
		{"serve", "--listen", "127.0.0.1:7680", "--off"},
		{"serve", "--listen", "8.8.8.8:7680"},
		{"serve", "--listen", "localhost:7680"},
		{"serve", "--listen", "[127.0.0.1]:7680"},
		{"peers"},
		{"peers", "--direction", "both"},
		{"invite", "--grant", ""},
		{"invite", "--grant", "exec"},
		{"invite", "--grant", "readonly,gui.input"},
		{"grant", "--fp", "short", "--generation", "1", "--scopes", "readonly"},
		{"grant", "--fp", testFP, "--generation", "0", "--scopes", "readonly"},
		{"policy"},
		{"policy", "check", "--file", "/etc/policy.yaml"},
		{"forget", "--name", "local"},
	}
	for _, args := range badCases {
		if _, err := Parse(args, strings.NewReader(`{}`)); err == nil {
			t.Errorf("accepted invalid args: %v", args)
		}
	}

	// Secret redaction check on stderr.
	var stdout, stderr bytes.Buffer
	b := &fakeBackend{
		callFn: func(context.Context, CallRequest) (CallResponse, error) {
			return CallResponse{Error: wireError(protocol.ErrParams, "leaked "+testURI)}, nil
		},
	}
	exit := Run(context.Background(), []string{"status"}, Options{Backend: b, Stdout: &stdout, Stderr: &stderr})
	if exit != 2 {
		t.Fatalf("expected exit 2, got %d", exit)
	}
	if strings.Contains(stderr.String(), "BBBBBB") {
		t.Fatalf("secret not redacted from stderr: %q", stderr.String())
	}
}

func TestAdditionalRoutesAndStrictOutput(t *testing.T) {
	cases := []struct {
		args          []string
		stdin, method string
		result        protocol.Object
		exit          int
	}{
		{[]string{"doctor", "--params", `{"endpoint":{"ip":"10.0.0.1","port":80}}`}, "", "node.doctor", protocol.Object{"disk_free_mib": 1, "private_interfaces": 1, "process_count": 2, "proxy_set": false, "tcp": "unreachable"}, 0},
		{[]string{"sync", "manifest", "--params", `{"root":"/opt/app"}`}, "", "sync.manifest", protocol.Object{"revision": strings.Repeat("0", 64), "items": []any{}, "skipped": 0}, 0},
		{[]string{"log", "tail", "--params", `{"path":"/a","lines":1}`}, "", "log.tail", protocol.Object{"lines": []any{"中文🙂"}, "truncated": false}, 0},
		{[]string{"exec", "--params-stdin"}, `{"argv":["a","--password","synthetic"]}`, "exec.run", protocol.Object{"exit_code": 0, "stdout": "ok", "stderr": "", "truncated": false}, 0},
		{[]string{"exec", "--params", `{"shell":"sh","script":"true"}`}, "", "exec.run", protocol.Object{"exit_code": 0, "stdout": string([]byte{0xff}), "stderr": "", "truncated": false}, 50},
		{[]string{"exec", "--params", `{"argv":["a"]}`}, "", "exec.run", protocol.Object{}, 2},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		b := &fakeBackend{callFn: func(_ context.Context, r CallRequest) (CallResponse, error) {
			if r.Method != tc.method || r.Payload["stream"] != nil {
				t.Error(r)
			}
			return CallResponse{Result: tc.result}, nil
		}}
		exit := Run(t.Context(), append(tc.args, "--json"), Options{Backend: b, Stdout: &out, Stdin: strings.NewReader(tc.stdin)})
		env := decodeSingleJSONLine(t, out.Bytes())
		if exit != tc.exit || env["ok"] != (exit == 0) {
			t.Errorf("%s exit=%d %v", tc.method, exit, env)
		}
		if tc.method == "exec.run" && !protocol.ValidUUIDv7(env["request_id"].(string)) {
			t.Fatal(env)
		}
	}
}

func TestNoSecretArgsOrFakeSuccess(t *testing.T) {
	for _, args := range [][]string{
		{"exec", "--", "tool", "--token", "synthetic"},
		{"exec", "--", "tool", "--api-key=synthetic"},
		{"exec", "--params", `{"argv":["a","--pass\u0077ord","synthetic"]}`},
		{"reject", "--id", testURI},
		{"reject", "--id", "--json"},
		{"sync apply", "--source", "/src", "--root", "/dst"},
		{"status", "--params", `{"a":1,"a":2}`},
		{"status", "--timeout-ms", "1", "--timeout-ms=2"},
	} {
		if _, err := Parse(args, nil); err == nil {
			t.Error("accepted unsafe arguments")
		}
	}
	for _, line := range []string{"", strings.Repeat("x", protocol.MaxLine+1), string([]byte{0xff})} {
		b := &fakeBackend{logFollowFn: func(_ context.Context, _ LogFollowRequest, emit func(string) error) (CallResponse, error) {
			if line != "" {
				_ = emit(line)
			}
			return CallResponse{}, nil
		}}
		var out bytes.Buffer
		exit := Run(t.Context(), []string{"log", "tail", "--follow", "--json", "--params", `{"path":"/app","lines":1}`}, Options{Backend: b, Stdout: &out})
		if exit != 50 || decodeSingleJSONLine(t, out.Bytes())["ok"] != false {
			t.Fatal(out.String())
		}
	}
}

func TestInviteFailsClosed(t *testing.T) {
	for _, mode := range []string{"missing", "wrong-id", "failed-ack", "leak", "control"} {
		t.Run(mode, func(t *testing.T) {
			tty := &fakeTTY{exclusive: true}
			var out bytes.Buffer
			b := &fakeBackend{adminFn: func(ctx context.Context, req AdminRequest) (AdminResponse, error) {
				ev := RevealEvent{RequestID: req.RequestID, URI: []byte(testURI), Shown: func(context.Context, string) error {
					if mode == "failed-ack" {
						return ErrIO
					}
					return nil
				}}
				result := protocol.Object{"expires_at": 123, "scopes": []string{"readonly"}}
				switch mode {
				case "wrong-id":
					ev.RequestID = "x"
				case "control":
					ev.URI = append(ev.URI, 27)
				case "leak":
					result["uri"] = testURI
				}
				if mode != "missing" {
					_ = req.OnReveal(ctx, ev)
				}
				return AdminResponse{Result: result}, nil
			}}
			exit := Run(t.Context(), []string{"invite", "--json"}, Options{Backend: b, TTY: tty, Stdout: &out})
			if exit == 0 || strings.Contains(out.String(), "BBBBB") {
				t.Fatal("unsafe invite")
			}
			if (mode == "control" || mode == "wrong-id") && tty.revealedCopy != "" {
				t.Fatal("invalid reveal displayed")
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	f.Add("exec", `{"argv":["whoami"]}`)
	f.Add("status", "{}")
	f.Fuzz(func(_ *testing.T, name, params string) {
		_, _ = Parse([]string{name, "--params", params}, nil)
	})
}

func TestManagedAndLocalFlags(t *testing.T) {
	id := "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
	args := []string{"pty", "write", "--target", "lab", "--timeout-ms", "42", "--request-id", id, "--params-stdin", "--json"}
	c, e := Parse(args, strings.NewReader(`{"pty_id":"a","text":"中文"}`))
	if e != nil || c.Call.RequestID != id || c.Call.Method != "pty.write" || c.Call.TimeoutMS != 42 || !c.JSON || !c.Write {
		t.Fatal(c, e)
	}
	for _, line := range []string{"process list --request-id " + id, "process kill --params {}", "tunnel close --params {}", "audit search --from x --to y --target lab", "integrate --target codex --preview --apply", "integrate --target codex --preview --preview"} {
		if _, e := Parse(strings.Fields(line), nil); e == nil {
			t.Fatal(line)
		}
	}
}
