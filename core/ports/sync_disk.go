//go:build octact_native

package ports

import "os"

// SyncDisk supplies host filesystem operations for the sync-2 experiment.
type SyncDisk interface {
	// Private verifies owner-only access on the opened object. A scratch
	// root must have a protected DACL on Windows.
	Private(f *os.File, root bool) error
	// TryLock holds an exclusive process-crash-safe lock until f.Close.
	TryLock(f *os.File) (bool, error)
	// TryReadLock allows concurrent manifest readers but excludes cleanup.
	TryReadLock(f *os.File) (bool, error)
	// Allocated returns allocated bytes, independent of logical file length.
	Allocated(f *os.File) (uint64, error)
	Links(f *os.File) (uint64, error)
	Space(dir string) (available, total uint64, err error)
	// Identity returns a volume and file number for a pinned file or directory.
	Identity(f *os.File) ([2]uint64, error)
	// Publish moves a sibling without replacing any existing entry.
	Publish(dir *os.File, from, to string) error
	// Checkpoint replaces only private metadata. SyncDir flushes directory
	// updates where available. Windows requests write-through on both moves.
	Checkpoint(dir *os.File, from, to string) error
	SyncDir(dir *os.File) error
}
