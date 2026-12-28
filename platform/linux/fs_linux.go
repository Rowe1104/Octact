package main

import (
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.StateFS = platform{}

func (platform) Lock(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (platform) Replace(temp, target string) error {
	dir, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = os.Rename(temp, target); err != nil {
		return err
	}
	return dir.Sync()
}
