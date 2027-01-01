//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"octact/core/ports"
	"octact/platform/p3field"
)

// Fail both the online removal and the stopped issuer's exact-epoch
// retirement after issue and redemption have successfully committed.
type failRetirement struct {
	ports.FieldPlatform
	writes int
}

func (f *failRetirement) Replace(tmp, path string) error {
	if filepath.Base(path) == "pairings-v3.json" {
		f.writes++
		if f.writes >= 3 {
			return os.ErrPermission
		}
	}
	return f.FieldPlatform.Replace(tmp, path)
}

func TestFieldRetireFailure(t *testing.T) {
	a, b := timingPeers(t, loop, "revoke-failure")
	b.send(t, a.take(t, "receipt"))
	a.finish(t, true)
	got := b.finish(t, false)
	if b.cmd.ProcessState.ExitCode() != 3 || got["retirement"] != "unconfirmed" || got["result"] != "ERR_OUTCOME_UNKNOWN" || got["retired"] != "" || !strings.Contains(b.log.String(), "op=invite_revoke step=unconfirmed") {
		t.Fatal("unconfirmed retirement reported as success")
	}
}

func fillFieldPipe(t *testing.T, w *os.File) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer cancel()
	var block [512]byte
	for {
		_, err := (p3field.Host{}).WriteOutput(ctx, w, block[:])
		if err == context.DeadlineExceeded {
			return
		}
		if err != nil {
			t.Fatal("cannot fill pipe", err)
		}
	}
}

func TestFieldFullPipe(t *testing.T) {
	for _, target := range []string{"stdout", "stderr", "final"} {
		for _, mode := range []string{"interrupt", "short-deadline"} {
			t.Run(target+"/"+mode, func(t *testing.T) {
				if mode == "interrupt" && runtime.GOOS == "windows" {
					t.Skip("os.Interrupt cannot be sent to Windows child processes")
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				s := labSocket(t, loop)
				bound := endpoint(s.LocalAddr())
				need(t, s.Close())
				cmd, dir := fieldCommand(t, ctx, "issue", mode, bound, addr{})
				in, err := cmd.StdinPipe()
				need(t, err)
				defer in.Close()
				r, w, err := os.Pipe()
				need(t, err)
				defer r.Close()
				defer w.Close()
				if target == "stdout" {
					cmd.Stdout = w
				} else {
					cmd.Stderr = w
				}
				if target != "final" {
					fillFieldPipe(t, w)
				}
				need(t, cmd.Start())
				defer func() {
					if cmd.ProcessState == nil {
						cancel()
						cmd.Wait()
					}
				}()
				if target == "final" {
					// Wait until the last interactive diagnostic has arrived. The final
					// summary and cleanup marker must contend with an already full pipe.
					stop := context.AfterFunc(ctx, func() { r.Close() })
					defer stop()
					line, err := bufio.NewReader(r).ReadString('\n')
					need(t, err)
					if line != "input=pin\n" {
						t.Fatal("prompt")
					}
					fillFieldPipe(t, w)
				}
				for {
					matches, _ := filepath.Glob(filepath.Join(dir, "octact-p3-*", "config.json"))
					if len(matches) == 1 {
						break
					}
					if ctx.Err() != nil {
						t.Fatal("instance was not established")
					}
					time.Sleep(5 * time.Millisecond)
				}
				time.Sleep(50 * time.Millisecond)
				start := time.Now()
				if mode == "interrupt" {
					need(t, cmd.Process.Signal(os.Interrupt))
				}
				err = cmd.Wait()
				elapsed := time.Since(start)
				want := 3
				if target == "stdout" {
					want = 1
					if mode == "interrupt" {
						want = 130
					}
				}
				if err == nil || cmd.ProcessState.ExitCode() != want || elapsed > 2*time.Second || ctx.Err() != nil {
					t.Fatal("unexpected exit", cmd.ProcessState, elapsed)
				}
				checkReleased(t, bound)
				checkFieldDirectory(t, dir)
				t.Logf("pipe=open exit=%d elapsed_ms=%d rebound=1 residual=0", want, elapsed.Milliseconds())
			})
		}
	}
}
