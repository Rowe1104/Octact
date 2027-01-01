//go:build octact_native

package fileresume

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Fixed-size control frames on stdout and a bounded body on stdin. No
// shared descriptors, network, goroutine queues or bulk buffering.
type processFrame struct {
	Kind            byte
	Ack             Durable
	Reused, Missing int64
}

type pipeSender struct{ o Offer }

func frame(m processFrame) error { return binary.Write(os.Stdout, binary.BigEndian, m) }

func (s pipeSender) Query(ctx context.Context, b Binding, id [16]byte) (PlanStatus, error) {
	if s.o.Binding != b || s.o.ID != id {
		return PlanStatus{}, ErrBinding
	}
	if err := frame(processFrame{Kind: 'q'}); err != nil {
		return PlanStatus{}, err
	}
	var ok [1]byte
	if _, err := io.ReadFull(os.Stdin, ok[:]); err != nil || ok[0] != 1 {
		return PlanStatus{}, ErrSource
	}
	return PlanStatus{Phase: Planned, Offer: s.o}, ctx.Err()
}

func (s pipeSender) Send(ctx context.Context, b Binding, o Offer, c Credit, w io.Writer) error {
	if s.o != o || o.Binding != b {
		return ErrBinding
	}
	size, err := c.size(o)
	if err != nil {
		return err
	}
	if err = frame(processFrame{Kind: 's', Ack: Durable{Credit: c}}); err != nil {
		return err
	}
	_, err = io.CopyN(w, os.Stdin, size)
	return errors.Join(err, ctx.Err())
}

type receiverRun struct {
	Store PlanStore
	Offer Offer
	Stop  int64
}

func TestSync2ReceiverChild(t *testing.T) {
	raw := os.Getenv("OCTACT_SYNC2_RUN")
	if raw == "" {
		t.Skip("receiver subprocess only")
	}
	var run receiverRun
	must(t, json.Unmarshal([]byte(raw), &run))
	run.Store.Disk = testDisk()
	ctx := t.Context()
	r := Receiver{PlanStore: run.Store}
	o := run.Offer
	a := pipeSender{o}
	if run.Stop == 0 {
		st, err := r.Resume(ctx, o.Binding, o, a, nil)
		must(t, err)
		must(t, frame(processFrame{Kind: 'r', Reused: st.ReusedBytes, Missing: st.MissingBytes}))
	}
	err := r.Transfer(ctx, o.Binding, o, a, func(_ context.Context, d Durable) error {
		if d.First+d.Count == run.Stop {
			os.Exit(23)
		} // kill before handing back this ACK
		return frame(processFrame{Kind: 'a', Ack: d})
	})
	must(t, err)
	must(t, r.Prepare(ctx, o.Binding, o, a))
	must(t, frame(processFrame{Kind: 'p'}))
	os.Exit(0)
}

func breakAfter(o Offer) int64 {
	if o.Version.Size > 8<<30 {
		return 8192 + window
	}
	return window
}

func processTransfer(t *testing.T, a PlanStore, run receiverRun) {
	t.Helper()
	start := time.Now()
	raw, err := json.Marshal(run)
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	args := []string{exe, "-test.run=^TestSync2ReceiverChild$"}
	if runtime.GOOS == "darwin" && run.Offer.Version.Size > 8<<30 {
		args = append([]string{"/usr/bin/time", "-l"}, args...)
	}
	cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "OCTACT_SYNC2_RUN="+string(raw))
	in, err := cmd.StdinPipe()
	must(t, err)
	out, err := cmd.StdoutPipe()
	must(t, err)
	var diag bytes.Buffer
	cmd.Stderr = &diag
	must(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			in.Close()
			out.Close()
			cmd.Process.Kill()
			cmd.Wait()
		}
		t.Logf("receiver stderr %s", diag.String())
	}()
	o := run.Offer
	ctx := t.Context()
	var sent, confirmed int64
	var pending Credit
	var prepared, queried, contended bool
	for {
		var m processFrame
		err = binary.Read(out, binary.BigEndian, &m)
		if err == io.EOF {
			break
		}
		must(t, err)
		switch m.Kind {
		case 'q':
			must(t, checkSender(ctx, o.Binding, o, a))
			_, err = in.Write([]byte{1})
			must(t, err)
		case 'r':
			want := (breakAfter(o) - 1) * BlockSize
			if m.Reused != want || m.Missing != o.Version.Size-want {
				t.Fatal(m, want)
			}
			queried = true
			t.Logf("restart reuse=%d missing=%d elapsed=%s", m.Reused, m.Missing, time.Since(start))
		case 's':
			if pending != (Credit{}) {
				t.Fatal("more than one outstanding credit")
			}
			pending = m.Ack.Credit
			n, err := pending.size(o)
			must(t, err)
			if !contended {
				s := Receiver{PlanStore: run.Store}
				if err := s.Cancel(ctx, o.Binding, o); !errors.Is(err, ErrBusy) {
					t.Fatal("cross-process lock", err)
				}
				contended = true
			}
			if run.Stop == 0 {
				if !queried || sent == 0 && pending.BlockRange != (BlockRange{1, 1}) ||
					sent >= BlockSize && pending.First != breakAfter(o)+sent/BlockSize-1 {
					t.Fatal("replayed intact data", pending)
				}
			}
			must(t, a.Send(ctx, o.Binding, o, pending, in))
			sent += n
		case 'a':
			must(t, pending.Accept(ctx, o.Binding, o, m.Ack))
			confirmed += m.Ack.Bytes
		case 'p':
			prepared = true
		default:
			in.Close()
			detail, _ := io.ReadAll(io.LimitReader(out, 4096))
			t.Fatalf("unexpected receiver output %q %s", m.Kind, detail)
		}
	}
	in.Close()
	err = cmd.Wait()
	t.Logf("receiver stop=%d sent=%d acked=%d prepared=%t elapsed=%s", run.Stop, sent, confirmed, prepared, time.Since(start))
	if run.Stop > 0 {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 23 || prepared || sent != run.Stop*BlockSize || confirmed != sent-window*BlockSize {
			t.Fatal("interruption", err)
		}
	} else if err != nil || !prepared || sent != o.Version.Size-(breakAfter(o)-1)*BlockSize || confirmed != sent {
		t.Fatal("recovery", err)
	}
}

func TestSync2BodyProcesses(t *testing.T) {
	size := int64(16<<20) + 1
	if os.Getenv("OCTACT_SYNC2_BODY_LARGE") == "1" {
		size = (9 << 30) + (8 << 20) + 1
	}
	start := time.Now()
	a, b, files := stores(t)
	src := filepath.Join(a.Root, files.Source)
	f, err := os.OpenFile(src, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	must(t, err)
	h := sha256.New()
	_, err = io.CopyN(io.MultiWriter(f, h), rand.NewChaCha8([32]byte{42}), size)
	must(t, err)
	must(t, finish(f, nil))
	t.Logf("generation size=%d sha256=%x elapsed=%s", size, h.Sum(nil), time.Since(start))
	planStart := time.Now()
	p, err := a.Plan(t.Context(), testBinding(), files)
	must(t, err)
	o := p.Offer
	if o.Version.SHA256 != [32]byte(h.Sum(nil)) {
		t.Fatal("prehash mismatch")
	}
	t.Logf("prehash=%s Plan=%s", p.Prehash, time.Since(planStart))
	_, err = receiverFor(b).Open(t.Context(), o.Binding, o, pagesFor(a, o))
	must(t, err)
	processTransfer(t, a, receiverRun{b, o, breakAfter(o)})
	// Physically corrupt one previously durable block. The last credit
	// was never delivered, but all its other intact blocks must be reused.
	path := privateFile(t, b, 0, "data")
	f, err = os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	var one [1]byte
	_, err = f.ReadAt(one[:], BlockSize+17)
	must(t, err)
	one[0] ^= 0xff
	_, err = f.WriteAt(one[:], BlockSize+17)
	must(t, err)
	must(t, finish(f, nil))
	processTransfer(t, a, receiverRun{b, o, 0})
	r := Receiver{PlanStore: b}
	st, err := r.Resume(t.Context(), o.Binding, o, a, nil)
	must(t, err)
	if st.Phase != Prepared || st.ReusedBytes != size || st.MissingBytes != 0 {
		t.Fatal(st)
	}
	if _, err = os.Lstat(filepath.Join(b.Root, o.Target)); !os.IsNotExist(err) {
		t.Fatal("published target")
	}
	t.Logf("restart verified Prepared bytes=%d sha256=%x retransmitted=%d new_tail=%d elapsed=%s", size, o.Version.SHA256, BlockSize, size-breakAfter(o)*BlockSize, time.Since(start))
	crashCommit(t, a, r, o, "after rename")
	recovery := time.Now()
	receipt := queryReceipt(t, r, o, BlockSize)
	t.Logf("Query recovered blocks=%d repaired=%d elapsed=%s", receipt.Blocks, receipt.RepairedBytes, time.Since(recovery))
	must(t, os.Remove(src))
	if again := queryReceipt(t, r, o, BlockSize); again != receipt {
		t.Fatal("receipt changed after source removal")
	}
	r.Now = func() time.Time { return time.Now().Add(2 * receiptLifetime) }
	must(t, r.CollectSynthetic(t.Context(), o.Binding, o))
	assertExpired(t, receiverFor(b), o)
	t.Log("expired receipt after recovery, queries returned no receipt and replay was refused")
	dst := filepath.Join(b.Root, o.Target)
	f, err = os.Open(dst)
	must(t, err)
	v, err := fingerprint(t.Context(), f, nil)
	must(t, errors.Join(err, f.Close()))
	if v != receipt.Target || v.SHA256 != [32]byte(h.Sum(nil)) {
		t.Fatal("target version or digest mismatch")
	}
	t.Logf("independent target verification bytes=%d sha256=%x total=%s", v.Size, v.SHA256, time.Since(start))
	must(t, os.Remove(dst))
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("payload cleanup", err)
	}
}
