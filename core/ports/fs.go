package ports

import (
	"io"
	"os"
	"path/filepath"
)

// StateFS operates only in an instance-private directory provisioned by the
// installer. Keep the independent lock file in place across atomic replaces.
// Replace must publish in the same directory and flush the namespace change.
// Any failure (including uncertain durability) fences the caller until reopen.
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

// Identity is stable for the lifetime of the pinned handle.
type Identity struct {
	Volume, File uint64
	Directory    bool
}

// Handle never follows a link. Child accepts a single validated component.
// Implementations reject special nodes, multiple file links and mount changes.
// Names must enumerate this handle, never its original path.
type Handle interface {
	io.Closer
	ID() Identity
	Names() ([]string, error)
	Child(name string) (Handle, error)
}

// ReadParent opens regular children for reading relative to this handle.
// Unlike mutation pins these handles may allow log rotation.
type ReadParent interface {
	ReadChild(name string) (Handle, error)
}
type ReadFile interface {
	Handle
	io.ReaderAt
	// Revalidate the live handle, link count and original access metadata.
	ReadSize() (int64, error)
}

// FileSystem anchors walks on a local volume ("/" or "X:/").
type FileSystem interface {
	Volume(root string) (Handle, error)
}
