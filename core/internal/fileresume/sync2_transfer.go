//go:build octact_native

package fileresume

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"path/filepath"
)

// Credit is issued for one synchronous send only. Transport adapters must
// match the entire outstanding credit (including the fresh token) on ACK.
type Credit struct {
	BlockRange
	Token [16]byte
	Plan  [32]byte
}

type Durable struct {
	Credit
	Bytes int64
}

func planHash(o Offer) ([32]byte, error) {
	data, err := json.Marshal(o)
	return sha256.Sum256(data), err
}

func (c Credit) size(o Offer) (int64, error) {
	plan, err := planHash(o)
	if err != nil || c.Plan != plan || c.Token == [16]byte{} || c.Count < 1 || c.Count > window || c.First < 0 || c.First > o.Blocks()-c.Count {
		return 0, ErrBinding
	}
	return min(c.Count*BlockSize, o.Version.Size-c.First*BlockSize), nil
}

// Accept consumes a single outstanding credit. Discard it on disconnect.
// A stale or duplicate reply never advances the sender.
func (c *Credit) Accept(ctx context.Context, b Binding, o Offer, a Durable) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	size, err := c.size(o)
	if err != nil || !o.valid() || b != o.Binding || a.Credit != *c || a.Bytes != size {
		return ErrBinding
	}
	*c = Credit{}
	return nil
}

// Source implements one authenticated sender session. Send must finish all
// writes before returning and obey cancellation, including on blocked I/O.
type Source interface {
	Query(context.Context, Binding, [16]byte) (PlanStatus, error)
	Send(context.Context, Binding, Offer, Credit, io.Writer) error
}

func checkSender(ctx context.Context, b Binding, o Offer, source Source) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if source == nil || b != o.Binding || !o.valid() {
		return ErrBinding
	}
	st, err := source.Query(ctx, b, o.ID)
	if err != nil {
		return err
	}
	if st.Phase != Planned || st.Offer != o {
		return ErrBinding
	}
	return ctx.Err()
}

// Send verifies each block before exposing any bytes of it, and never sends
// more than one credit. The writer may block to apply backpressure.
func (s PlanStore) Send(ctx context.Context, b Binding, o Offer, c Credit, dst io.Writer) error {
	if _, err := c.size(o); err != nil || b != o.Binding || !o.valid() || dst == nil {
		return ErrBinding
	}
	root, err := s.root(false)
	if err != nil {
		return err
	}
	defer root.Close()
	r, err := s.scanRecords(ctx, root, b, o.ID, nil)
	if err != nil {
		return err
	}
	if r.Phase != Planned || r.Offer != o {
		return ErrBinding
	}
	t := task{req: Request{Source: filepath.Join(s.Root, filepath.FromSlash(o.Source))}}
	t.Source = o.Version
	f, err := t.source()
	if err != nil {
		return err
	}
	defer f.Close()
	if err = r.pinnedSource(root, f); err != nil {
		return err
	}
	m, err := r.pages(root)
	if err != nil {
		return err
	}
	defer m.Close()
	buf := make([]byte, BlockSize)
	pageBuf := make([]byte, pageBytes+sha256.Size)
	var page []byte
	for i := c.First; i < c.First+c.Count; i++ {
		if err := t.checkSource(f); err != nil {
			return err
		}
		if page == nil || i%PageBlocks == 0 {
			page, err = o.readPage(m, i/PageBlocks, pageBuf)
			if err != nil {
				return err
			}
		}
		off, n, _ := o.Block(i)
		body := buf[:n]
		for pos := 0; pos < len(body); pos += sliceSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := f.ReadAt(body[pos:min(pos+sliceSize, len(body))], off+int64(pos)); err != nil {
				return errors.Join(ErrSource, err)
			}
		}
		if sha256.Sum256(body) != [32]byte(page[i%PageBlocks*sha256.Size:]) {
			return ErrSource
		}
		for len(body) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := body[:min(len(body), sliceSize)]
			n, err := dst.Write(p)
			if err != nil {
				return err
			}
			if n != len(p) {
				return io.ErrShortWrite
			}
			body = body[n:]
		}
	}
	if err = t.checkSource(f); err != nil {
		return err
	}
	return r.pinnedSource(root, f)
}

func (t *receiveTask) digest(i int64) ([32]byte, error) {
	if t.pageIndex != i/PageBlocks {
		p, err := t.Offer.readPage(t.pages, i/PageBlocks, make([]byte, pageBytes+sha256.Size))
		if err != nil {
			return [32]byte{}, err
		}
		t.page, t.pageIndex = p, i/PageBlocks
	}
	return [32]byte(t.page[i%PageBlocks*sha256.Size:]), nil
}

type sink struct {
	ctx          context.Context
	task         *receiveTask
	block        hash.Hash
	offset, left int64
	err          error
}

func (w *sink) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if int64(len(p)) > w.left {
		w.err = ErrIntegrity
		return 0, w.err
	}
	n := 0
	for len(p) > 0 {
		if w.err = w.ctx.Err(); w.err != nil {
			return n, w.err
		}
		i := w.offset / BlockSize
		b := p[:min(int64(len(p)), sliceSize, BlockSize-w.offset%BlockSize)]
		if w.err = w.task.io.write(w.task.data, b, w.offset); w.err != nil {
			return n, w.err
		}
		w.block.Write(b)
		w.offset += int64(len(b))
		w.left -= int64(len(b))
		n += len(b)
		p = p[len(b):]
		if w.offset%BlockSize == 0 || w.left == 0 {
			var want [32]byte
			want, w.err = w.task.digest(i)
			if w.err == nil && [32]byte(w.block.Sum(nil)) != want {
				w.err = ErrIntegrity
			}
			if w.err != nil {
				return n, w.err
			}
			w.block.Reset()
		}
	}
	return n, nil
}

type Acknowledge func(context.Context, Durable) error

func (t *receiveTask) receive(ctx context.Context, source Source, ack Acknowledge, r BlockRange) error {
	o := t.Offer
	plan, err := planHash(o)
	if err != nil {
		return err
	}
	c := Credit{Plan: plan, BlockRange: r}
	rand.Read(c.Token[:])
	n, err := c.size(o)
	if err != nil {
		return err
	}
	if err = t.check(ctx); err != nil {
		return err
	}
	if r.First < t.p.Through {
		if ^uint64(0)-t.p.RepairedBytes < uint64(n) {
			return ErrIntegrity
		}
		t.p.Phase = Receiving
		t.p.Staged = FileVersion{}
		t.p.Repair = r
		if err = t.persist(ctx); err != nil {
			return err
		}
	}
	// A durable repair range also reserves copy-on-write space. Include
	// that reservation in the volume check before issuing a credit.
	if err = t.space(ctx); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	w := sink{ctx: ctx, task: t, block: sha256.New(), offset: r.First * BlockSize, left: n}
	err = source.Send(ctx, o.Binding, o, c, &w)
	if err != nil || w.err != nil {
		return errors.Join(err, w.err)
	}
	if w.left != 0 {
		return io.ErrUnexpectedEOF
	}
	if err = t.check(ctx); err != nil {
		return err
	}
	if err = t.io.flush(t.data); err != nil {
		return err
	}
	if r.First < t.p.Through {
		t.p.RepairedBytes += uint64(n)
	}
	t.p.Through = max(t.p.Through, r.First+r.Count)
	t.p.Repair = BlockRange{}
	if err = t.persist(ctx); err != nil {
		return err
	}
	if err = t.check(ctx); err != nil {
		return err
	}
	if ack != nil {
		return ack(ctx, Durable{Credit: c, Bytes: n})
	}
	return nil
}

// Transfer revalidates old data, repairs holes, then issues at most one
// eight-block credit at a time. Any error ends the attempt. Query and Resume
// before reconnecting. Only the callback carries durable acknowledgements.
func (s Receiver) Transfer(ctx context.Context, b Binding, o Offer, source Source, ack Acknowledge) error {
	return s.run(ctx, b, o, func(t *receiveTask) error {
		if !t.p.active() {
			return ErrState
		}
		if err := checkSender(ctx, b, o, source); err != nil {
			return err
		}
		if err := t.start(ctx, true); err != nil {
			return err
		}
		if t.p.Repair.Count > 0 {
			if err := t.receive(ctx, source, ack, t.p.Repair); err != nil {
				return err
			}
		}
		_, err := t.scan(ctx, false, func(r BlockRange) error { return t.receive(ctx, source, ack, r) })
		if err != nil {
			return err
		}
		if err := checkSender(ctx, b, o, source); err != nil {
			return err
		}
		return t.check(ctx)
	})
}
