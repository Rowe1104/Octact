//go:build octact_native

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/node"
)

type lostInviteOutput struct{}

func (lostInviteOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// Each child owns a fresh instance. Only its temporary directory crosses
// the readiness pipe. The parent uses the regular CLI and local API.
func TestInviteProcesses(t *testing.T) {
	if family := os.Getenv("OCTACT_TEST_INVITE_FAMILY"); family == "4" || family == "6" {
		h := new(browserHost)
		dir := t.TempDir()
		s, err := config.Open(h, dir)
		if err != nil {
			t.Fatal(err)
		}
		err = s.Update(func(v *config.Settings) {
			v.Name = "临时端 🐙"
			v.ListenAddr = "127.0.0.1:0"
			if family == "6" {
				v.ListenAddr = "[::1]:0"
			}
			v.EasyTierEnabled = false
			v.RelayPeers = nil
		})
		if err != nil || s.Close() != nil {
			t.Fatal("isolated settings")
		}
		e := node.New(h, dir, "native-test")
		if err := e.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, dir)
		_, _ = io.Copy(io.Discard, os.Stdin)
		if err := e.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, family := range []string{"4", "6"} {
		t.Run("IPv"+family, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			start := func() (string, func()) {
				t.Helper()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInviteProcesses$")
				cmd.Env = append(os.Environ(), "OCTACT_TEST_INVITE_FAMILY="+family)
				hold, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				pipe, err := cmd.StdoutPipe()
				if err != nil || cmd.Start() != nil {
					t.Fatal("child start")
				}
				dir, err := bufio.NewReader(pipe).ReadString('\n')
				dir = strings.TrimSpace(dir)
				if err != nil || !filepath.IsAbs(dir) {
					hold.Close()
					cmd.Wait()
					t.Fatal("child not ready")
				}
				return dir, func() {
					hold.Close()
					if cmd.Wait() != nil {
						t.Error("child shutdown")
					}
					if _, err := os.Stat(dir); !os.IsNotExist(err) {
						t.Error("child state left behind")
					}
				}
			}
			a, closeA := start()
			defer closeA()
			b, closeB := start()
			defer closeB()
			h := new(browserHost)
			run := func(dir, action, input, wantErr string) string {
				t.Helper()
				t.Setenv("OCTACT_HOME", dir)
				var out, diag bytes.Buffer
				rc := Execute(ctx, h, []string{"v2", action, "-"}, io.NopCloser(strings.NewReader(input)), &out, &diag)
				if wantErr != "" {
					if rc == 0 || strings.TrimSpace(diag.String()) != wantErr || out.Len() != 0 {
						t.Fatalf("%s expected %s", action, wantErr)
					}
				} else if rc != 0 || diag.Len() != 0 || !json.Valid(out.Bytes()) {
					t.Fatalf("%s failed", action)
				}
				return out.String()
			}
			identity := func(dir string) string {
				var status struct {
					ID string `json:"node_id"`
				}
				if json.Unmarshal([]byte(run(dir, "host_status", "{}", "")), &status) != nil || !config.ValidFingerprint(status.ID) {
					t.Fatal("missing identity")
				}
				return status.ID
			}
			aid, bid := identity(a), identity(b)
			if a == b || aid == bid {
				t.Fatal("shared endpoint")
			}
			toA, toB := `{"peer":"`+aid+`"}`, `{"peer":"`+bid+`"}`
			// Simulate transferring stdout into trusted stdin. No card in
			// process arguments, environment, diagnostics or a staging file.
			for _, input := range []string{`{"card":"\ufffd"}`, "{\"card\":\"\xff\"}", `{"card":"","card":""}`, strings.Repeat(" ", 2048) + "{}"} {
				run(a, "invite_redeem", input, "ERR_INVALID_PARAMS")
			}
			t.Setenv("OCTACT_HOME", b)
			var diag bytes.Buffer
			if Execute(ctx, h, []string{"v2", "invite_issue", "-"}, io.NopCloser(strings.NewReader(toA)), lostInviteOutput{}, &diag) == 0 ||
				diag.String() != "ERR_OUTCOME_UNKNOWN\n" {
				t.Fatal("lost CLI output misreported")
			}
			run(b, "invite_revoke", toA, "")
			card := run(b, "invite_issue", toA, "")
			run(a, "invite_redeem", card, "")
			run(a, "invite_redeem", card, "ERR_AUTH")
			run(b, "invite_status", toA, "ERR_NOT_FOUND")
			var st struct {
				Name string
				ID   string `json:"node_id"`
			}
			if json.Unmarshal([]byte(run(a, "invite_status", toB, "")), &st) != nil || st.ID != bid || st.Name != "临时端 🐙" {
				t.Fatal("status mismatch")
			}
			run(b, "invite_revoke", toA, "")
			run(a, "invite_status", toB, "ERR_AUTH")
			for _, args := range [][]string{{"v2", "invite_redeem", "{}"}, {"invite_recover", "{}"}, {"v2", "invite%5fredeem", "{}"}} {
				var diag bytes.Buffer
				if Execute(ctx, h, args, nil, io.Discard, &diag) == 0 || diag.String() != "ERR_INVALID_PARAMS\n" {
					t.Fatal("inline invitation JSON accepted")
				}
			}
			t.Log("two isolated processes, CLI stdin, one-way exchange, read-only status, replay rejection and revocation")
		})
	}
}
