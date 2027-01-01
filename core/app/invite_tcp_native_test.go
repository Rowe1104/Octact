//go:build octact_native

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
)

// Start the actual foreground CLI with a synthetic platform. No invitations
// or access keys cross the child bootstrap channel or appear in diagnostics.
func TestInviteTCPProcesses(t *testing.T)  { inviteProcesses(t, "--invite-tcp") }
func TestInviteQUICProcesses(t *testing.T) { inviteProcesses(t, "--invite-quic") }

func inviteProcesses(t *testing.T, flag string) {
	testName := t.Name()
	h := new(browserHost)
	if os.Getenv("OCTACT_TEST_INVITE_CHILD") == "child" {
		var args [3]string
		if json.NewDecoder(os.Stdin).Decode(&args) != nil || !config.InviteEndpoint(args[0]) || !config.InviteEndpoint(args[1]) {
			t.Fatal("invalid loopback fixture")
		}
		var diag bytes.Buffer
		if Execute(t.Context(), h, append([]string{"serve", flag}, args[:]...), nil, io.Discard, &diag) != 0 || diag.Len() != 0 {
			t.Fatal("foreground CLI failed")
		}
		return
	}
	for _, family := range []string{"4", "6"} {
		t.Run("IPv"+family, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			run := func(dir, action, input, want string) string {
				t.Helper()
				t.Setenv("OCTACT_HOME", dir)
				args := []string{"v2", action, "-"}
				if action == "invite-id" {
					args = []string{action}
				}
				var out, diag bytes.Buffer
				rc := Execute(ctx, h, args, io.NopCloser(strings.NewReader(input)), &out, &diag)
				if want != "" {
					if rc == 0 || diag.String() != want+"\n" || out.Len() != 0 {
						t.Fatalf("expected %s from %s", want, action)
					}
				} else if rc != 0 || diag.Len() != 0 {
					t.Fatalf("unexpected %s error", action)
				}
				return strings.TrimSpace(out.String())
			}

			addr := "127.0.0.1:0"
			if family == "6" {
				addr = "[::1]:0"
			}
			reserve := func() (string, func(), func() error) {
				if flag == "--invite-quic" {
					c, err := net.ListenPacket("udp"+family, addr)
					if err != nil {
						t.Fatal("UDP loopback unavailable")
					}
					closeSocket := func() { c.Close() }
					t.Cleanup(closeSocket)
					return c.LocalAddr().String(), closeSocket, func() error {
						if err := c.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
							return err
						}
						_, _, err := c.ReadFrom(make([]byte, 1500))
						return err
					}
				}
				t.Helper()
				ln, err := net.Listen("tcp"+family, addr)
				if err != nil {
					t.Fatal("loopback unavailable")
				}
				closeSocket := func() { ln.Close() }
				t.Cleanup(closeSocket)
				return ln.Addr().String(), closeSocket, func() error {
					if err := ln.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
						return err
					}
					c, err := ln.Accept()
					if err == nil {
						c.Close()
					}
					return err
				}
			}
			a, b := t.TempDir(), t.TempDir()
			aid, bid := run(a, "invite-id", "", ""), run(b, "invite-id", "", "")
			if aid == bid || !config.ValidFingerprint(aid) || !config.ValidFingerprint(bid) {
				t.Fatal("invalid identity bootstrap")
			}
			for _, dir := range []string{a, b} {
				for _, file := range []string{"runtime.json", "pairings-v1.json", "pairings-v2.json", "pairings-v3.json"} {
					if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
						t.Fatal("unexpected bootstrap side effect")
					}
				}
			}
			localA, closeA, probeA := reserve()
			localB, closeB, _ := reserve()
			start := func(dir, local, other, peer string) func() {
				t.Helper()
				t.Setenv("OCTACT_HOME", dir)
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+testName+"$")
				cmd.Env = append(os.Environ(), "OCTACT_TEST_INVITE_CHILD=child")
				args, _ := json.Marshal([3]string{local, other, peer})
				cmd.Stdin = bytes.NewReader(args)
				var diag bytes.Buffer
				cmd.Stderr = &diag
				if cmd.Start() != nil {
					t.Fatal("child start")
				}
				stopped := false
				t.Cleanup(func() {
					if !stopped {
						cmd.Process.Kill()
						cmd.Wait()
					}
				})
				end := time.Now().Add(5 * time.Second)
				for {
					if _, err := localapi.Client(h, dir); err == nil {
						break
					}
					if time.Now().After(end) {
						t.Fatal("child not ready")
					}
					time.Sleep(10 * time.Millisecond)
				}
				return func() {
					t.Helper()
					run(dir, "shutdown", "{}", "")
					err := cmd.Wait()
					stopped = true
					if err != nil || diag.Len() != 0 {
						t.Fatal("unclean child shutdown or unexpected diagnostics")
					}
				}
			}
			startA := func() func() { return start(a, localA, localB, bid) }
			startB := func() func() { return start(b, localB, localA, aid) }
			toA, toB := `{"peer":"`+aid+`"}`, `{"peer":"`+bid+`"}`
			closeB()
			stopB := startB()
			card := run(b, "invite_issue", toA, "") // A is offline.
			stopB()
			if err := probeA(); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal("offline issuance contacted peer or invalid fixture")
			}
			closeA()
			stopA := startA()
			run(a, "invite_redeem", card, "ERR_NODE_UNREACHABLE")
			run(a, "invite_status", toB, "ERR_NOT_FOUND")
			stopB = startB()
			run(a, "invite_redeem", card, "")
			run(a, "invite_redeem", card, "ERR_AUTH")
			run(b, "invite_status", toA, "ERR_NOT_FOUND")
			status := func(dir, input, id string) {
				t.Helper()
				var st protocol.PeerStatus
				if json.Unmarshal([]byte(run(dir, "invite_status", input, "")), &st) != nil || st.NodeID != id || st.CPUs < 1 || st.Memory != 1 || st.EasyTierEnabled || st.MeshIP != "" {
					t.Fatal("missing status or wrong peer")
				}
			}
			status(a, toB, bid)
			run(b, "invite_redeem", run(a, "invite_issue", toB, ""), "")
			stopA()
			stopB()
			stopA, stopB = startA(), startB()
			run(a, "invite_redeem", card, "ERR_AUTH")
			status(a, toB, bid)
			status(b, toA, aid)
			run(b, "invite_revoke", toA, "")
			stopB()
			run(a, "invite_status", toB, "ERR_NODE_UNREACHABLE")
			stopB = startB()
			run(a, "invite_status", toB, "ERR_AUTH")
			run(a, "invite_recover", card, "ERR_AUTH")
			status(b, toA, aid)
			stopA()
			stopB()
			t.Log("offline issuance, unreachable without fallback, pending and spent cards across restarts, independent reverse status and persisted revocation")
		})
	}
}
