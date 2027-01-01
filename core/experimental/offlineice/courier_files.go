//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"octact/core/ports"
)

const maxFile = 16384
const courierScope = "octact/p3-courier-2/read-status"

// Public identities, opaque HPKE messages and signatures only. The chain
// detects mix-ups. The field protocol authenticates the actual cards.
type packet struct {
	Scope             string
	Step              int
	Plan, Previous    string
	Until             int64
	Identity, Payload []byte
}

var names = [...]string{"", "01-Reader.p3", "02-Offer.p3", "03-Answer.p3", "04-Accepted.p3", "05-Receipt.p3"}

type exchange struct {
	sys            ports.CourierPlatform
	path           string
	root           *os.Root
	dir            os.FileInfo
	owned          map[string]record
	next           int
	plan, previous string
	until          int64
}

type record struct {
	fi  os.FileInfo
	sum string
}

func createExchange(sys ports.CourierPlatform, plan string) (*exchange, error) {
	path, err := sys.NewExchange()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	x := &exchange{sys: sys, path: path, root: root, owned: make(map[string]record), next: 1, plan: plan}
	x.dir, err = root.Lstat(".")
	if err != nil || !x.intact() {
		root.Close()
		return nil, errDenied
	}
	return x, nil
}

func (x *exchange) intact() bool {
	// Use handle-based IDs. Windows may otherwise need an exclusive open
	// for a lazy Lstat ID while the directory is already held by os.Root.
	if x.sys.Private(x.path, true) != nil {
		return false
	}
	f, err := os.Open(x.path)
	if err != nil {
		return false
	}
	fi, err := f.Stat()
	return f.Close() == nil && err == nil && fi.IsDir() && os.SameFile(fi, x.dir) && x.sys.Private(x.path, true) == nil
}

func (x *exchange) private(name string, want os.FileInfo) bool {
	fi, err := x.root.Lstat(name)
	return err == nil && fi.Mode().IsRegular() && os.SameFile(fi, want) &&
		x.intact() && x.sys.Private(filepath.Join(x.path, name), false) == nil
}

// Freeze the file ID before opening, then validate the open file and the
// directory entry again. Never read through an unverified handle.
func (x *exchange) contents(name string, fi os.FileInfo) ([]byte, error) {
	if fi.Size() > maxFile || !x.private(name, fi) {
		return nil, errDenied
	}
	f, err := x.sys.OpenIncoming(x.root, name)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) || !opened.Mode().IsRegular() {
		f.Close()
		return nil, errDenied
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err = errors.Join(err, f.Close()); err != nil || len(data) > maxFile || !x.private(name, fi) {
		return nil, errDenied
	}
	return data, nil
}

func (x *exchange) close() error {
	err := x.cleanFiles()
	if err = errors.Join(err, x.root.Close()); err != nil {
		return err
	}
	return os.Remove(x.path)
}

func (x *exchange) cleanFiles() error {
	if !x.intact() {
		return errDenied
	}
	for name, entry := range x.owned {
		data, err := x.contents(name, entry.fi)
		if err != nil || digest(data) != entry.sum {
			continue
		}
		if err = x.root.Remove(name); err != nil {
			return err
		}
	}
	// Never recurse into this directory. Replacements and unknown files
	// remain for inspection and make the final removal fail.
	if !x.intact() {
		return errDenied
	}
	return nil
}

func (x *exchange) advance(data []byte) {
	x.previous = digest(data)
	x.next++
}

func (x *exchange) publish(ctx context.Context, step int, id, body []byte) error {
	if !x.intact() || x.next != step || ctx.Err() != nil {
		return errDenied
	}
	p := packet{courierScope, step, x.plan, x.previous, x.until, id, body}
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > maxFile-4 {
		return errDenied
	}
	data := binary.BigEndian.AppendUint32(nil, uint32(len(raw)))
	data = append(data, raw...)
	// Publish only a complete file. Linking cannot replace an existing entry.
	temp := ".writing-" + rand.Text()
	tmp, err := x.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	fi, err := tmp.Stat()
	if err == nil {
		var n int
		n, err = tmp.Write(data)
		x.owned[temp] = record{fi, digest(data[:n])}
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	entry := x.owned[temp]
	if !x.private(temp, fi) || ctx.Err() != nil {
		return errDenied
	}
	name := names[step]
	if err = x.root.Link(temp, name); err != nil {
		return err
	}
	x.owned[name] = entry
	for _, file := range []string{temp, name} {
		linked, err := x.root.Lstat(file)
		if err != nil || !os.SameFile(fi, linked) {
			return errDenied
		}
	}
	if err = x.root.Remove(temp); err != nil {
		return err
	}
	delete(x.owned, temp)
	if !x.private(name, fi) || ctx.Err() != nil {
		return errDenied
	}
	x.advance(data)
	return nil
}

func (x *exchange) load(step int) (packet, bool, error) {
	var p packet
	if !x.intact() || step != x.next {
		return p, false, errDenied
	}
	name := names[step]
	fi, err := x.root.Lstat(name)
	if os.IsNotExist(err) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	data, err := x.contents(name, fi)
	if err != nil {
		return p, false, err
	}
	// Incomplete transfers are never parsed, even when the prefix is valid JSON.
	if len(data) < 4 {
		return p, false, nil
	}
	n := int(binary.BigEndian.Uint32(data))
	if n < 1 || n > maxFile-4 || len(data) > n+4 {
		return p, false, errDenied
	}
	if len(data) < n+4 {
		return p, false, nil
	}
	if !exact(data[4:], &p) || p.Scope != courierScope || p.Step != step || p.Plan != x.plan ||
		p.Previous != x.previous || (step <= 2) != (len(p.Identity) > 0) || (step != 1) != (len(p.Payload) > 0) ||
		len(p.Identity) > maxControl || len(p.Payload) > maxControl {
		return packet{}, false, errDenied
	}
	if step == 2 {
		now := time.Now()
		if p.Until <= now.Unix() || p.Until > now.Add(time.Minute).Unix() {
			return packet{}, false, errDenied
		}
		x.until = p.Until
	} else if p.Until != x.until {
		return packet{}, false, errDenied
	}
	x.owned[name] = record{fi, digest(data)}
	x.advance(data)
	return p, true, nil
}

func (x *exchange) wait(ctx context.Context, step int) (packet, error) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return packet{}, ctx.Err()
		case <-tick.C:
			if ctx.Err() != nil {
				return packet{}, ctx.Err()
			}
			p, ready, err := x.load(step)
			if err != nil {
				return packet{}, err
			}
			if ready && ctx.Err() == nil {
				return p, nil
			}
		}
	}
}
