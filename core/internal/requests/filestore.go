package requests

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/gob"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// FileStore holds the instance lock from before recovery until Close. The
// snapshot key must be instance-specific and independent of the reply key.
type FileStore struct {
	mu     sync.Mutex
	path   string
	fs     ports.StateFS
	lock   io.Closer
	now    func() time.Time
	box    cipher.AEAD
	failed bool
}

var _ Store = (*FileStore)(nil)

// OpenFileStore never creates a missing database unless explicitly invoked
// by the installer with create=true. Do not retry recovery in create mode.
func OpenFileStore(fs ports.StateFS, path string, key []byte, now func() time.Time, create bool) (*FileStore, error) {
	if fs == nil || !filepath.IsAbs(path) || len(key) != 32 || now == nil {
		return nil, unavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, unavailable
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, unavailable
	}
	lock, err := fs.Lock(path + ".lock")
	if err != nil {
		return nil, unavailable
	}
	s := &FileStore{fs: fs, path: path, lock: lock, now: now, box: box}
	if create {
		if _, err = os.Lstat(path); !os.IsNotExist(err) {
			s.Close()
			return nil, ioFailure
		}
		err = s.save(nil)
	} else {
		_, err = s.load()
	}
	if err != nil {
		s.Close()
		return nil, ioFailure
	}
	return s, nil
}

func (s *FileStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	s.box = nil
	if err != nil {
		return ioFailure
	}
	return nil
}

func (s *FileStore) Update(ctx context.Context, edit func(map[Key]Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil || edit == nil {
		return unavailable
	}
	if s.failed {
		return ioFailure
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	rows, err := s.load()
	if err != nil {
		s.failed = true
		return ioFailure
	}
	if err = edit(rows); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	now := s.now()
	for k, r := range rows {
		if r.State != "running" && !r.Expires.IsZero() && !now.Before(r.Expires) {
			delete(rows, k)
		}
	}
	if len(rows) > capacity {
		return busy
	}
	if s.save(rows) != nil {
		s.failed = true
		return ioFailure
	}
	return nil
}

// Each frame binds a fresh snapshot ID and its index. An authenticated
// empty frame commits the length, even for an empty table. This avoids a
// second table-sized buffer and preserves arbitrary binary reply ciphertext.
type diskRow struct {
	Key    Key
	Record Record
}

const maxFrame = protocol.MaxControl + 4096

func (s *FileStore) save(rows map[Key]Record) error {
	return ports.WriteState(s.fs, s.path, func(w io.Writer) error {
		var id [16]byte
		rand.Read(id[:])
		if _, err := w.Write(id[:]); err != nil {
			return err
		}
		index := uint32(0)
		frame := func(data []byte) error {
			aad := binary.BigEndian.AppendUint32(id[:], index)
			index++
			sealed := s.box.Seal(nil, nil, data, aad)
			if len(sealed) > maxFrame {
				return ioFailure
			}
			if err := binary.Write(w, binary.BigEndian, uint32(len(sealed))); err != nil {
				return err
			}
			_, err := w.Write(sealed)
			return err
		}
		for k, r := range rows {
			var b bytes.Buffer
			if err := gob.NewEncoder(&b).Encode(diskRow{k, r}); err != nil {
				return err
			}
			if err := frame(b.Bytes()); err != nil {
				return err
			}
		}
		return frame(nil)
	})
}

func (s *FileStore) load() (map[Key]Record, error) {
	info, err := os.Lstat(s.path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ioFailure
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil, ioFailure
	}
	defer f.Close()
	var id [16]byte
	if _, err = io.ReadFull(f, id[:]); err != nil {
		return nil, ioFailure
	}
	rows := make(map[Key]Record)
	for index := uint32(0); index <= capacity; index++ {
		var size uint32
		if binary.Read(f, binary.BigEndian, &size) != nil || size > maxFrame || size < uint32(s.box.Overhead()) {
			return nil, ioFailure
		}
		data := make([]byte, size)
		if _, err = io.ReadFull(f, data); err != nil {
			return nil, ioFailure
		}
		aad := binary.BigEndian.AppendUint32(id[:], index)
		plain, err := s.box.Open(data[:0], nil, data, aad)
		if err != nil {
			return nil, ioFailure
		}
		if len(plain) == 0 {
			if _, err = f.Read(data[:1]); err != io.EOF {
				return nil, ioFailure
			}
			return rows, nil
		}
		var row diskRow
		if gob.NewDecoder(bytes.NewReader(plain)).Decode(&row) != nil {
			return nil, ioFailure
		}
		if _, dup := rows[row.Key]; dup {
			return nil, ioFailure
		}
		rows[row.Key] = row.Record
	}
	return nil, ioFailure
}
