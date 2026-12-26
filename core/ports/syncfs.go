package ports

import (
	"errors"
	"io"
)

// ErrLocked distinguishes sharing conflicts from a denied path.
var ErrLocked = errors.New("file is in use")

// Entry always denotes a single component relative to a held directory.
// Expected is zero only when the object must be absent.
type Entry struct {
	Dir      Handle
	Name     string
	Expected Identity
}

// Security is an opaque, comparable snapshot for fail-closed replacement.
// Native implementations reject unsupported extended metadata before mutation.
type Security struct {
	Owner, Group           uint32
	Mode                   uint32
	Descriptor, Principals string
}

type StagedFile interface {
	io.WriteCloser
	Sync() error
}

type CreateOptions struct {
	Directory, Private, Executable bool
	Preserve                       *Security
}

// SyncFS is provided by the local launcher. The installer provisions a
// dedicated private staging root per instance. All namespace changes must
// stay on its volume. A failed Publish may already have changed the tree.
type SyncFS interface {
	FileSystem
	StateFS
	Available(Handle) (uint64, error)
	// Read opens the exact object. Strict mode requires security metadata
	// and permits directory handles only for inspection and Close.
	Read(Entry, bool) (io.ReadCloser, Security, error)
	// Create is exclusive. Directories return no writer.
	Create(Entry, CreateOptions) (StagedFile, error)
	// Publish never overwrites an unexpected object. For replacements it
	// retains the original at backup in the source directory, or at the
	// source name if interrupted between atomic exchange and backup rename.
	Publish(from, to Entry, backup string) error
	// Remove is for private staging objects only. Never recurse.
	Remove(Entry) error
}
