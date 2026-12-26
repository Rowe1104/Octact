package syncprov

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"octact/core/internal/pathguard"
	"octact/core/ports"
)

var transactionName = regexp.MustCompile("^tx-[A-Z2-7]{26,}$")
var privateObject = regexp.MustCompile("^(intent|committed|isolated)([.]tmp)?$|^(new|old|undo)-[0-9]{1,4}$|^retired$")

// Publish one immutable, checksummed ordered intent before the first
// target mutation. No torn suffix can masquerade as a shorter transaction.
func (tx *transaction) prepare() error {
	b, err := json.Marshal(tx.journal)
	if err != nil {
		return IO
	}
	sum := sha256.Sum256(b)
	return tx.record("intent", append(sum[:], b...), recoveryCheck)
}

func (tx *transaction) mark(name string) error { return tx.record(name, []byte(name), recoveryCheck) }
func (tx *transaction) record(name string, b []byte, gate check) error {
	tmp := name + ".tmp"
	f, err := tx.fs.Create(absent(tx.dir, tmp), ports.CreateOptions{Private: true})
	if err != nil {
		return IO
	}
	n, err := f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || n != len(b) {
		return IO
	}
	id, err := identity(tx.dir, tmp)
	if fail := gate(); fail != nil {
		return fail
	}
	if err != nil || tx.fs.Publish(entry(tx.dir, tmp, id), absent(tx.dir, name), "") != nil {
		return IO
	}
	return nil
}

func (tx *transaction) isolate() {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	key := rootKey(tx.Base)
	for _, q := range tx.isolated {
		if q.base == key && slices.Equal(q.chain, tx.Chain) {
			return
		}
	}
	tx.isolated = append(tx.isolated, isolation{key, tx.Chain})
}

func (tx *transaction) quarantine() error {
	// Even if the extra marker cannot be flushed the intent must remain.
	tx.isolate()
	if tx.mark("isolated") != nil {
		// An uncertain quarantine decision blocks the entire engine until recovery.
		tx.mu.Lock()
		tx.fenced = true
		tx.mu.Unlock()
	}
	return Rollback
}

func recoveryCheck() error { return nil }

// Undo ignores caller cancellation. It never unlinks a live target. Move
// unchanged new objects back into private storage with no replacement.
func (tx *transaction) undo() bool {
	root, err := tx.guard.Root(tx.Base, pathguard.Sync)
	if err != nil {
		return false
	}
	defer root.Close()
	if !slices.Equal(root.Chain(), tx.Chain) {
		return false
	}
	ok := true
	for j := len(tx.Ops) - 1; j >= 0; j-- {
		if !tx.restore(j, tx.Ops[j]) {
			ok = false
		}
	}
	return ok
}

func (tx *transaction) restore(j int, op operation) bool {
	original := op.Original != (ports.Identity{})
	src, srcErr := identity(tx.dir, staged(j))
	// A fresh staged inode plus no backup means publication never
	// started. Do not touch a locked or subsequently edited original.
	if srcErr == nil && src == op.Fresh {
		if _, err := identity(tx.dir, backup(j)); errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	if !original {
		if id, err := identity(tx.dir, discarded(j)); err == nil && id == op.Fresh {
			return true
		}
	}
	p, err := tx.parentPin(op)
	if err != nil {
		return false
	}
	defer p.Close()
	dir := p.Target()
	name := path.Base(op.Change.Path)
	id, err := identity(dir, name)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return false
	}
	dest := entry(dir, name, id)
	if original && id == op.Original {
		return tx.verify(dest, op.Previous, op.OldSecurity, recoveryCheck) == nil
	}
	if !missing {
		if id != op.Fresh || tx.verify(dest, op.Change, op.NewSecurity, recoveryCheck) != nil {
			return false
		}
		if id.Directory {
			h, err := dir.Child(name)
			if err != nil {
				return false
			}
			names, err := h.Names()
			h.Close()
			if err != nil || len(names) != 0 {
				return false
			}
		}
	}
	if p.Recheck() != nil {
		return false
	}
	if !original {
		if missing {
			return false
		}
		if tx.fs.Publish(dest, absent(tx.dir, discarded(j)), "") != nil {
			return false
		}
		// Recheck what was actually moved before allowing cleanup.
		return tx.verify(entry(tx.dir, discarded(j), op.Fresh), op.Change, op.NewSecurity, recoveryCheck) == nil
	}
	// A Unix exchange may still hold the backup at the staged name.
	old := entry(tx.dir, backup(j), op.Original)
	if srcErr == nil && src == op.Original {
		old.Name = staged(j)
	}
	if tx.verify(old, op.Previous, op.OldSecurity, recoveryCheck) != nil {
		return false
	}
	// ReplaceFileW can leave the old file at backup with no destination.
	if tx.fs.Publish(old, dest, discarded(j)) != nil {
		return false
	}
	if !missing && tx.verify(entry(tx.dir, discarded(j), op.Fresh), op.Change, op.NewSecurity, recoveryCheck) != nil {
		return false
	}
	dest.Expected = op.Original
	return tx.verify(dest, op.Previous, op.OldSecurity, recoveryCheck) == nil
}

func (tx *transaction) readRecord(name string) ([]byte, error) {
	id, err := identity(tx.dir, name)
	if err != nil || id.Directory {
		return nil, IO
	}
	f, _, err := tx.fs.Read(entry(tx.dir, name, id), false)
	if err != nil {
		return nil, IO
	}
	b, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if f.Close() != nil || err != nil || len(b) >= 8<<20 {
		return nil, IO
	}
	return b, nil
}

// Recover runs under the exclusive instance lock before Open returns.
// An unreadable log blocks opening. Known isolated roots stay fenced
// across restarts until local administration repairs the retained evidence.
func (e *Engine) Recover() (result error) {
	e.mu.Lock()
	if len(e.active) != 0 || e.recovering {
		e.mu.Unlock()
		return Busy
	}
	e.recovering = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.recovering = false
		if result != nil {
			e.fenced = true
		}
		e.mu.Unlock()
	}()
	stage := e.guard.Staging()
	names, err := stage.Names()
	if err != nil {
		return IO
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "tx-") {
			continue
		}
		if !transactionName.MatchString(name) {
			return Rollback
		}
		h, err := stage.Child(name)
		if err != nil || !h.ID().Directory {
			if h != nil {
				h.Close()
			}
			return Rollback
		}
		tx := &transaction{Engine: e, dir: h, name: name}
		err = tx.recover()
		tx.closeDir()
		if err != nil {
			return err
		}
	}
	return nil
}

func (tx *transaction) recover() error {
	names, err := tx.dir.Names()
	if err != nil {
		return Rollback
	}
	if !slices.Contains(names, "intent") {
		// Only pre-publication files may exist without a decision or a
		// retired journal. Never discard orphan backups or isolation markers.
		if !slices.Contains(names, "retired") {
			for _, name := range names {
				if name != "intent.tmp" && !strings.HasPrefix(name, "new-") {
					return Rollback
				}
			}
		}
		return tx.cleanup()
	}
	b, err := tx.readRecord("intent")
	if err != nil || len(b) <= 32 {
		return Rollback
	}
	sum := sha256.Sum256(b[32:])
	if !bytes.Equal(sum[:], b[:32]) || json.Unmarshal(b[32:], &tx.journal) != nil || len(tx.Chain) == 0 || len(tx.Ops) > maxItems {
		return Rollback
	}
	for _, op := range tx.Ops {
		if pathguard.ValidateRelative(op.Change.Path) != nil {
			return Rollback
		}
	}
	if slices.Contains(names, "isolated") || slices.Contains(names, "isolated.tmp") {
		tx.isolate()
		return nil
	}
	if slices.Contains(names, "committed") {
		v, err := tx.readRecord("committed")
		if err != nil || string(v) != "committed" {
			return Rollback
		}
	} else if !tx.undo() {
		tx.quarantine()
		return nil
	}
	return tx.cleanup()
}

func (tx *transaction) closeDir() error {
	if tx.dir == nil {
		return nil
	}
	err := tx.dir.Close()
	tx.dir = nil
	return err
}

// Durably retire the intent before dropping backups or the decision.
// Delete the retired journal last, so cleanup can resume after any crash.
func (tx *transaction) cleanup() error {
	names, err := tx.dir.Names()
	if err != nil {
		return IO
	}
	for _, name := range names {
		if !privateObject.MatchString(name) {
			return Rollback
		}
	}
	if i := slices.Index(names, "intent"); i >= 0 {
		id, err := identity(tx.dir, "intent")
		if err != nil || tx.fs.Publish(entry(tx.dir, "intent", id), absent(tx.dir, "retired"), "") != nil {
			return IO
		}
		names[i] = "retired"
	}
	if i := slices.Index(names, "retired"); i >= 0 {
		last := len(names) - 1
		names[i], names[last] = names[last], names[i]
	}
	for _, name := range names {
		id, err := identity(tx.dir, name)
		if err != nil || tx.fs.Remove(entry(tx.dir, name, id)) != nil {
			return IO
		}
	}
	id := tx.dir.ID()
	if tx.closeDir() != nil || tx.fs.Remove(entry(tx.guard.Staging(), tx.name, id)) != nil {
		return IO
	}
	return nil
}
