//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"octact/platform/p3field"
)

func TestCourierIndependentEndpoints(t *testing.T) {
	for _, p := range []struct{ a, b string }{
		{"10.1.2.3:4000 11.2.3.4:6000 12.3.4.5:7000", "192.168.4.5:5000 12.3.4.5:7000 11.2.3.4:6000"},
		{"[2600:4::1]:1234 [2600:5::1]:5678", "[2600:5::1]:5678 [2600:4::1]:1234"},
	} {
		a, err := parsePlan("read", "routed", p.a)
		b, other := parsePlan("issue", "routed", p.b)
		if err != nil || other != nil || a.hash() != b.hash() {
			t.Fatal("opposite grants did not match")
		}
		b.peer = b.local
		if a.hash() == b.hash() {
			t.Fatal("wrong peer accepted")
		}
	}
	for _, s := range []string{"", "127.0.0.1:1 127.0.0.1:2", "[::1]:1 [::1]:2",
		"10.0.0.3:1 [fd10::1]:2", "10.0.0.1:1 host.invalid:2", "10.0.0.3:1 0.0.0.0:2",
		"10.0.0.1:1 10.0.0.1:2", "10.0.0.2:1 10.0.0.1:2 10.0.0.1:3",
		"10.0.0.1:1 100.64.0.1:2", "10.0.0.1:1 10.0.0.2:0", "10.0.0.1:1 10.0.0.2:2 127.0.0.1:3",
		"[::ffff:10.0.0.1]:1 [::ffff:10.0.0.2]:2",
	} {
		if _, err := parsePlan("read", "routed", s); err == nil {
			t.Fatal("accepted unapproved endpoint")
		}
	}
	if _, err := parsePlan("issue", "loopback", "10.0.0.1:2 10.0.0.2:1"); err == nil {
		t.Fatal("loopback crossed boundary")
	}
}

func testExchange(t *testing.T) *exchange {
	t.Helper()
	x, err := createExchange(p3field.Host{}, digest([]byte("synthetic")))
	if err != nil {
		t.Fatal("private test directory")
	}
	t.Cleanup(func() {
		// A negative cleanup test intentionally leaves a synthetic input.
		x.root.Close()
		if x.intact() {
			for _, name := range names[1:3] {
				if err := os.Remove(filepath.Join(x.path, name)); err != nil && !os.IsNotExist(err) {
					t.Error("fixture cleanup")
				}
			}
			if os.Remove(x.path) != nil {
				t.Error("fixture directory cleanup")
			}
		}
	})
	return x
}

func TestCourierEnvelope(t *testing.T) {
	for _, mode := range []string{"good", "partial", "expired", "long", "wrong_plan", "wrong_chain", "wrong_step", "duplicate", "oversize", "changed"} {
		t.Run(mode, func(t *testing.T) {
			x := testExchange(t)
			x.next = 2
			x.previous = digest([]byte("first"))
			p := packet{courierScope, 2, x.plan, x.previous, time.Now().Add(45 * time.Second).Unix(), []byte("public"), []byte("opaque")}
			switch mode {
			case "expired":
				p.Until = time.Now().Unix()
			case "long":
				p.Until = time.Now().Add(2 * time.Minute).Unix()
			case "wrong_plan":
				p.Plan = digest(nil)
			case "wrong_chain":
				p.Previous = ""
			case "wrong_step":
				p.Step = 4
			}
			raw, _ := json.Marshal(p)
			if mode == "duplicate" {
				raw = append([]byte(`{"Step":2,`), raw[1:]...)
			}
			data := append(binary.BigEndian.AppendUint32(nil, uint32(len(raw))), raw...)
			if mode == "partial" {
				data = data[:len(data)-1]
			}
			if mode == "oversize" {
				data = make([]byte, maxFile+1)
			}
			file := filepath.Join(x.path, names[2])
			if os.WriteFile(file, data, 0600) != nil {
				t.Fatal("write")
			}
			_, ok, err := x.load(2)
			switch mode {
			case "partial":
				if ok || err != nil {
					t.Fatal("read partial")
				}
			case "good", "changed":
				if !ok || err != nil || x.until != p.Until {
					t.Fatal("valid handoff")
				}
				if _, _, err = x.load(2); err == nil {
					t.Fatal("reused input")
				}
				if mode == "changed" && os.WriteFile(file, []byte("changed"), 0600) != nil {
					t.Fatal("change fixture")
				}
			default:
				if ok || err == nil {
					t.Fatal("accepted invalid envelope")
				}
			}
			err = x.close()
			if (err == nil) != (mode == "good") {
				t.Fatal("unexpected cleanup decision")
			}
			if mode != "good" {
				if _, err := os.Stat(file); err != nil {
					t.Fatal("unowned file removed")
				}
			}
		})
	}
}

func TestCourierNoClobber(t *testing.T) {
	x := testExchange(t)
	path := filepath.Join(x.path, names[1])
	if os.WriteFile(path, []byte("unrelated"), 0600) != nil || x.publish(t.Context(), 1, []byte("reader"), nil) == nil {
		t.Fatal("overwrote existing file")
	}
	if x.close() == nil {
		t.Fatal("ignored residue")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "unrelated" {
		t.Fatal("removed unrelated file")
	}
	y := testExchange(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := y.wait(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("did not cancel")
	}
	if y.close() != nil {
		t.Fatal("cancel cleanup")
	}
}

func TestCourierRefusesLinksAndPublicFiles(t *testing.T) {
	for _, mode := range []string{"symlink", "hardlink", "public", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			if runtime.GOOS == "windows" && (mode == "symlink" || mode == "public") {
				t.Skip("Unix file permissions")
			}
			x := testExchange(t)
			file, alias := filepath.Join(x.path, names[1]), filepath.Join(x.path, names[2])
			need(t, x.publish(t.Context(), 1, []byte("fixture"), nil))
			data, err := os.ReadFile(file)
			need(t, err)
			switch mode {
			case "symlink":
				need(t, os.Rename(file, alias))
				need(t, os.Symlink(alias, file))
			case "hardlink":
				need(t, os.Link(file, alias))
			case "public":
				need(t, os.Chmod(file, 0644))
			case "replaced":
				need(t, os.Rename(file, alias))
				need(t, os.WriteFile(file, data, 0600))
			}
			if mode != "replaced" {
				x.next, x.previous = 1, ""
				if _, ok, err := x.load(1); ok || err == nil {
					t.Fatal("accepted unsafe input")
				}
			}
			if x.close() == nil {
				t.Fatal("claimed cleanup")
			}
			if _, err := os.Lstat(file); err != nil {
				t.Fatal("deleted untrusted file")
			}
		})
	}
}

type courierProcess struct {
	*fieldProcess
	pin, folder string
}

func (p *courierProcess) expect(t *testing.T, prefix string) string {
	t.Helper()
	for range 6 {
		line, err := p.out.ReadString('\n')
		if err != nil || len(line) > 512 {
			t.Fatal("missing courier prompt", prefix)
		}
		for _, unsafe := range []string{"octact://", "PRIVATE KEY", "identity ", "offer+ ", "node_id", "token=", "Octact 只读实验", "\ufffd"} {
			if strings.Contains(line, unsafe) {
				t.Fatal("unexpected terminal material")
			}
		}
		if s, ok := strings.CutPrefix(line, prefix); ok {
			return strings.TrimSpace(s)
		}
	}
	t.Fatal("unexpected prompt sequence")
	return ""
}

func startCourier(t *testing.T, ctx context.Context, role string, local, peer addr) *courierProcess {
	t.Helper()
	p := &courierProcess{fieldProcess: launchField(t, ctx, role, "courier", local, addr{})}
	p.expect(t, "Enter approved")
	p.send(t, local.String()+" "+peer.String())
	p.pin = p.expect(t, "My SHA256 ")
	folder := p.expect(t, "Exchange folder ")
	if !strings.HasPrefix(folder, "P3-Exchange-") || filepath.Base(folder) != folder {
		t.Fatal("unsafe folder")
	}
	p.folder = filepath.Join(filepath.Dir(p.cmd.Path), folder)
	if (p3field.Host{}).Private(p.folder, true) != nil {
		t.Fatal("private folder")
	}
	return p
}

func handoff(t *testing.T, from, to *courierProcess, step int, corrupt bool) {
	t.Helper()
	if from.expect(t, "Send ") != names[step] {
		t.Fatal("wrong file")
	}
	path := filepath.Join(from.folder, names[step])
	if (p3field.Host{}).Private(path, false) != nil {
		t.Fatal("private file")
	}
	data, err := os.ReadFile(path)
	need(t, err)
	for _, secret := range []string{"octact://", "PRIVATE KEY", `"Password"`, `"Ufrag"`, "127.0.0.1", "::1", "token=", "node_id"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("unexpected file material")
		}
	}
	if corrupt {
		var p packet
		if !exact(data[4:], &p) {
			t.Fatal("invalid fixture")
		}
		p.Payload[0] ^= 1
		raw, err := json.Marshal(p)
		need(t, err)
		data = append(data[:4], raw...)
	}
	f, err := os.OpenFile(filepath.Join(to.folder, names[step]), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	need(t, err)
	_, err = f.Write(data)
	need(t, err)
	need(t, f.Close())
}

func TestCourierProcesses(t *testing.T) {
	for _, ip := range []netip.Addr{loop, netip.IPv6Loopback()} {
		for _, mode := range []string{"ok", "bad-receipt"} {
			t.Run(family(ip)+"/"+mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				one, two := labSocket(t, ip), labSocket(t, ip)
				x, y := endpoint(one.LocalAddr()), endpoint(two.LocalAddr())
				need(t, one.Close())
				need(t, two.Close())
				t.Cleanup(func() { checkReleased(t, x); checkReleased(t, y) })
				a, b := startCourier(t, ctx, "read", x, y), startCourier(t, ctx, "issue", y, x)
				handoff(t, a, b, 1, false)
				b.expect(t, "Type TRUST")
				b.send(t, "TRUST "+a.pin)
				handoff(t, b, a, 2, false)
				a.expect(t, "Type TRUST")
				a.send(t, "TRUST "+b.pin)
				handoff(t, a, b, 3, false)
				handoff(t, b, a, 4, false)
				a.expect(t, "When BOTH")
				b.expect(t, "When BOTH")
				b.send(t, "GO")
				a.send(t, "GO")
				ok := mode == "ok"
				b.expect(t, "Receive 05-Receipt.p3")
				handoff(t, a, b, 5, !ok)
				if ok {
					b.expect(t, "Verified signed receipt")
				}
				b.finish(t, ok)
				a.expect(t, "After the issuer")
				if ok {
					a.send(t, "DONE")
				} else {
					a.send(t, "STOP")
				}
				a.finish(t, ok)
				if !strings.Contains(b.log.String(), "op=invite_revoke step=done") || strings.Contains(b.log.String(), "op=handoff step=receipt_verified") != ok || strings.Count(a.log.String(), "op=invite_redeem step=local_begin") != 1 {
					t.Fatal("incorrect receipt handling")
				}
				for _, p := range []*courierProcess{a, b} {
					if _, err := os.Lstat(p.folder); !os.IsNotExist(err) || !strings.Contains(p.log.String(), "exchange_cleanup=removed") {
						t.Fatal("exchange residue")
					}
				}
			})
		}
	}
}
