package ports

import (
	"io"
	"os"
	"path/filepath"
)

// StateFS operates in an instance-private directory with exclusive locking
// and atomic file replacement.
type StateFS interface {
	Lock(path string) (io.Closer, error)
	Replace(temp, target string) error
}

// SaveState stages an entire private snapshot. No reader sees partial data.
func SaveState(fs StateFS, path string, data []byte) error {
	return WriteState(fs, path, func(w io.Writer) error { _, err := w.Write(data); return err })
}

func WriteState(fs StateFS, path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".octact-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return fs.Replace(f.Name(), path)
}
