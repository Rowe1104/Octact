//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStandard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("four-role fixture requires POSIX private mode bits and hard links")
	}
	for _, family := range []string{"udp4", "udp6"} {
		for _, mode := range standardCases {
			t.Run(family+"/"+mode, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "private")
				if os.Mkdir(dir, 0700) != nil || os.Mkdir(filepath.Join(dir, "service"), 0700) != nil {
					t.Fatal("private medium")
				}
				m := openMedium(t, dir)
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
				defer cancel()
				roles := []string{"binding", "gateway", "a", "b"}
				type completion struct {
					role  string
					ok    bool
					stage string
				}
				done := make(chan completion, len(roles))
				for _, role := range roles {
					go func() {
						mediumDir := dir
						if role == "binding" {
							mediumDir = filepath.Join(dir, "service")
						}
						cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStandardRole$")
						cmd.Env = append(os.Environ(), "OCTACT_STUN_ROLE="+role, "OCTACT_STUN_FAMILY="+family,
							"OCTACT_STUN_CASE="+mode, "OCTACT_STUN_DIR="+mediumDir, "QUIC_GO_DISABLE_RECEIVE_BUFFER_WARNING=true")
						var stdout, stderr bytes.Buffer
						cmd.Stdout, cmd.Stderr = &stdout, &stderr
						err := cmd.Run()
						// Only disclose the source location, never raw diagnostics.
						stage := ""
						for _, line := range bytes.Split(stdout.Bytes(), []byte("\n")) {
							if file, _, ok := bytes.Cut(bytes.TrimSpace(line), []byte(": ")); ok && bytes.Contains(file, []byte("_test.go:")) {
								stage = string(file)
								break
							}
						}
						done <- completion{role, err == nil && stdout.String() == "PASS\n" && stderr.Len() == 0, stage}
					}()
				}
				for range roles {
					r := <-done
					if !r.ok {
						cancel()
						t.Error("role failed", r.role, r.stage)
					}
				}
				if t.Failed() {
					return
				}
				var a, b result
				var shifted int64
				m.get("a-done", &a)
				m.get("b-done", &b)
				m.get("shift-count", &shifted)
				for _, name := range []string{"offer", "answer", "a-invite", "b-invite"} {
					if _, err := m.root.Lstat(name); !os.IsNotExist(err) {
						t.Fatal("private card retained")
					}
				}
				t.Logf("model=std_%s_%s probes=%d sent=%d received_ice=%d received_data=%d filtered=%d shifted=%d closed=2 overlaps=0 unauthorized=0",
					family, mode, a.Probes+b.Probes, a.Sent+b.Sent, a.Checks+b.Checks, a.Data+b.Data, a.Filtered+b.Filtered, shifted)
			})
		}
	}
}
