//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"octact/core/ports"
	"octact/platform/p3field"
)

// Child processes have disjoint working, temp and configuration directories.
// Only the test copies the same lines as a human operator. No process shares
// a credential file, socket or node identity with its parent.
func TestFieldChild(t *testing.T) {
	args := strings.Fields(os.Getenv("OCTACT_LOOPBACK_CHILD"))
	if len(args) == 0 {
		t.Skip("only as a loopback subprocess")
	}
	f, err := parseField(args)
	if err != nil || !f.loopback {
		t.Fatal("loopback only")
	}
	ctx, stopSignals := signal.NotifyContext(t.Context(), os.Interrupt)
	defer stopSignals()
	if os.Getenv("OCTACT_BLOCK_TEST") == "1" {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 1200*time.Millisecond)
		defer stop()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mode := os.Getenv("OCTACT_TIMING_CASE")
	if mode == "courier" {
		os.Exit(Courier(ctx, p3field.Host{}, args[:2], os.Stdin, os.Stdout, os.Stderr))
	}
	if mode == "short-deadline" {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 350*time.Millisecond)
		defer stop()
	}
	var sys ports.FieldPlatform = p3field.Host{}
	if mode == "revoke-failure" && f.issuer {
		sys = &failRetirement{FieldPlatform: sys}
	}
	os.Exit(fieldStatus(ctx, sys, args, os.Stdin, os.Stdout, os.Stderr, nil, func(run *fieldRun) {
		parent, err := os.Stat(filepath.Dir(run.dir))
		wd, wdErr := os.Stat(".")
		if err != nil || wdErr != nil || !os.SameFile(parent, wd) {
			t.Fatal("wrong scratch parent")
		}
		timingFixture(mode, cancel)(run)
	}))
}

type fieldProcess struct {
	cmd *exec.Cmd
	out *bufio.Reader
	in  io.WriteCloser
	log bytes.Buffer
	dir string
}

func fieldCommand(t *testing.T, ctx context.Context, role, mode string, bound, front addr) (*exec.Cmd, string) {
	t.Helper()
	dir := t.TempDir()
	args := role + " loopback " + bound.String()
	if front.IsValid() {
		args += " --binding " + front.String()
	}
	exe := os.Args[0]
	if runtime.GOOS == "windows" {
		// Windows creates scratch next to the executable, independent of TMP.
		src, err := os.Open(exe)
		need(t, err)
		defer src.Close()
		exe = filepath.Join(dir, "field.test.exe")
		dst, err := os.OpenFile(exe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		need(t, err)
		_, err = io.Copy(dst, src)
		need(t, err)
		need(t, dst.Close())
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestFieldChild$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OCTACT_LOOPBACK_CHILD="+args, "TMPDIR="+dir, "TEMP="+dir, "TMP="+dir, "OCTACT_BLOCK_TEST=0", "OCTACT_HOME="+filepath.Join(dir, "never-used"), "OCTACT_TIMING_CASE="+mode)
	if mode == "block" || mode == "dependent" {
		cmd.Env = append(cmd.Env, "OCTACT_BLOCK_TEST=1")
	}
	return cmd, dir
}

func checkFieldDirectory(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	need(t, err)
	if runtime.GOOS == "windows" && len(files) == 1 && files[0].Name() == "field.test.exe" {
		return
	}
	if len(files) != 0 {
		t.Fatal("residual private state")
	}
}

func launchField(t *testing.T, ctx context.Context, role, mode string, bound, front addr) *fieldProcess {
	t.Helper()
	cmd, dir := fieldCommand(t, ctx, role, mode, bound, front)
	in, err := cmd.StdinPipe()
	need(t, err)
	out, err := cmd.StdoutPipe()
	need(t, err)
	proc := &fieldProcess{cmd: cmd, in: in, out: bufio.NewReader(out), dir: dir}
	cmd.Stderr = &proc.log
	need(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			in.Close()
			cmd.Wait()
		}
	})
	return proc
}

func (p *fieldProcess) send(t *testing.T, line string) {
	t.Helper()
	_, err := io.WriteString(p.in, line+"\r\n")
	need(t, err)
}

func (p *fieldProcess) take(t *testing.T, kind string) string {
	t.Helper()
	var parts []string
	for range 10 {
		line, err := p.out.ReadString('\n')
		if err != nil || len(line) > 700 || strings.Contains(line, "octact://") {
			t.Fatal("missing or invalid field output", kind)
		}
		parts = append(parts, strings.TrimSuffix(line, "\n"))
		if strings.HasPrefix(line, kind+" ") {
			return strings.Join(parts, "\r\n")
		}
		if !strings.HasPrefix(line, kind+"+ ") {
			t.Fatal("unexpected field output", kind)
		}
	}
	t.Fatal("oversize output")
	return ""
}

func (p *fieldProcess) finish(t *testing.T, success bool) map[string]string {
	t.Helper()
	p.in.Close()
	if extra, err := io.ReadAll(p.out); err != nil || len(extra) != 0 {
		t.Error("unexpected stdout")
	}
	err := p.cmd.Wait()
	diag := p.log.String()
	checkFieldDirectory(t, p.dir)
	if success != (err == nil) || !strings.Contains(diag, "cleanup=removed") {
		t.Fatal("unexpected exit or residual state", p.cmd.ProcessState)
	}
	for _, leak := range []string{"octact://", "127.0.0.1", "::1", "PRIVATE KEY", "identity ", "pin ", "offer ", "answer ", "receipt ", "observed ", "\ufffd", "Octact 只读实验"} {
		if strings.Contains("\n"+diag, "\n"+leak) || (!strings.HasSuffix(leak, " ") && strings.Contains(diag, leak)) {
			t.Fatal("unexpected diagnostic material")
		}
	}
	m := map[string]string{}
	for _, word := range strings.Fields(diag) {
		if k, v, ok := strings.Cut(word, "="); ok {
			m[k] = v
		}
	}
	if m["closed"] != "true" || m["overlaps"] != "0" || m["rejected"] != "0" || len(m["peer"]) > 12 ||
		success && (m["result"] != "ok" || m["stage"] != "complete" || (m["redeem"] != "1" && m["recover"] != "1") || m["attempts"] != "1" || m["status"] != "1" || m["retired"] != "1" || m["tls"] != "1.3") {
		t.Fatal("incomplete audit")
	}
	return m
}

func corruptField(line string) string {
	i := strings.IndexByte(line, ' ') + 1
	b := byte('A')
	if line[i] == b {
		b = 'B'
	}
	return line[:i] + string(b) + line[i+1:]
}

// Return a standard Binding response for the fixture's independent mapping.
// The actual peer traffic must pass through that same simulated gateway.
func fieldService(t *testing.T, g *gateway, ends [2]addr, mode string) {
	t.Helper()
	g.wg.Go(func() {
		var buf [29]byte
		var seen [2]bool
		for {
			n, from, err := g.front.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			i := 0
			if from == ends[1] {
				i = 1
			}
			if ends[i] != from || seen[i] || n != 28 {
				g.bad.Add(1)
				continue
			}
			seen[i] = true
			g.arrivals.Add(1)
			raw := bindingReply(buf[:n], g.public[i])
			if raw == nil {
				g.bad.Add(1)
				continue
			}
			g.bindings.Add(1)
			if mode != "timeout" {
				if _, err = g.front.WriteToUDPAddrPort(raw, from); err != nil {
					g.bad.Add(1)
				}
			}
		}
	})
}

type failAccepted struct{ io.Writer }

func (w failAccepted) Write(b []byte) (int, error) {
	if bytes.HasPrefix(b, []byte("accepted ")) {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(b)
}

func TestFieldProcesses(t *testing.T) {
	for _, ip := range []netip.Addr{loop, netip.IPv6Loopback()} {
		for _, mode := range []string{"direct", "mapped", "write-accepted", "no-allow", "no-start", "wrongpin", "timeout", "mismatch", "redirect", "offer", "answer", "accepted", "block", "dependent", "receipt"} {
			t.Run(family(ip)+"/"+mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				reserved := [2]*net.UDPConn{labSocket(t, ip), labSocket(t, ip)}
				ends := [2]addr{endpoint(reserved[0].LocalAddr()), endpoint(reserved[1].LocalAddr())}
				public := ends
				var front addr
				var g *gateway
				probes := "0"
				if mode != "direct" && mode != "no-allow" && mode != "no-start" {
					g = mappedIP(t, mode, [2]addr{}, ip, false)
					g.front = labSocket(t, ip)
					front = endpoint(g.front.LocalAddr())
					public = g.public
					g.forward([2]*child{{bound: ends[0]}, {bound: ends[1]}})
					fieldService(t, g, ends, mode)
					if mode != "wrongpin" {
						probes = "1"
					}
				}
				for _, sock := range reserved {
					need(t, sock.Close())
				}
				b := launchField(t, ctx, "issue", mode, ends[0], front)
				a := launchField(t, ctx, "read", mode, ends[1], front)
				for _, pair := range [][2]*fieldProcess{{b, a}, {a, b}} {
					pin := pair[0].take(t, "pin")
					identity := pair[0].take(t, "identity")
					if mode == "wrongpin" {
						pin = "pin " + digest([]byte("different"))
					}
					pair[1].send(t, pin+"\r\n"+identity)
				}
				if front.IsValid() && mode != "wrongpin" {
					for i, r := range []*fieldProcess{b, a} {
						r.send(t, "observe")
						if mode != "timeout" && r.take(t, "observed") != "observed "+public[i].String() {
							t.Fatal("incorrect observation")
						}
					}
				}
				success := mode == "direct" || mode == "mapped"
				checks := success || mode == "block" || mode == "dependent" || mode == "receipt"
				if mode != "wrongpin" && mode != "timeout" && mode != "no-allow" {
					approved := public
					if mode == "mismatch" {
						approved = ends
					}
					remote := approved[0]
					if mode == "redirect" {
						remote = ends[0]
					}
					a.send(t, fmt.Sprint("allow ", approved[1], " ", remote))
					b.send(t, fmt.Sprint("allow ", approved[0], " ", approved[1]))
					if mode != "mismatch" {
						for _, step := range []struct {
							src, dst *fieldProcess
							kind     string
						}{{b, a, "offer"}, {a, b, "answer"}, {b, a, "accepted"}} {
							line := step.src.take(t, step.kind)
							if mode == step.kind {
								line = corruptField(line)
							}
							step.dst.send(t, line)
							if mode == step.kind || mode == "redirect" || mode == "write-accepted" && step.kind == "answer" {
								break
							}
						}
					}
				}
				if checks {
					b.send(t, "start")
					a.send(t, "start")
					if success || mode == "receipt" {
						line := a.take(t, "receipt")
						if mode == "receipt" {
							line = corruptField(line)
						}
						b.send(t, line)
					}
				}
				left, right := a.finish(t, success || mode == "receipt"), b.finish(t, success)
				if mode == "no-allow" && (left["stage"] != "approval" || right["stage"] != "approval") || mode == "no-start" && (left["stage"] != "ice" || right["stage"] != "ice") {
					t.Fatal("exchange advanced without explicit input")
				}
				if mode == "write-accepted" && (right["stage"] != "cards" || right["result"] != "ERR_IO") {
					t.Fatal("issuer ignored acceptance write failure")
				}
				for _, m := range []map[string]string{left, right} {
					if m["probes"] != probes || (m["sent"] != "0") != checks || (m["data"] != "0") != (success || mode == "receipt") {
						t.Fatal("unexpected traffic")
					}
				}
				if success && (right["reverse"] != "ERR_NOT_FOUND" || left["direction"] != "outbound" || right["direction"] != "inbound") {
					t.Fatal("unverified grant direction")
				}
				if mode == "dependent" && (left["filtered"] == "0" || right["filtered"] == "0") {
					t.Fatal("missing drift filter")
				}
				if g != nil {
					g.close()
					n, _ := strconv.Atoi(probes)
					g.verifyObservation(t, int64(2*n))
					if (g.checks.Load() > 0) != checks || (g.data.Load() > 0) != (success || mode == "receipt") {
						t.Fatal("gateway disagrees")
					}
				}
				for _, a := range ends {
					checkReleased(t, a)
				}
				t.Logf("probes_each=%s data=%t reader=%s issuer=%s rebound=2 cleanup=2", probes, success || mode == "receipt", left["result"], right["result"])
			})
		}
	}
}
