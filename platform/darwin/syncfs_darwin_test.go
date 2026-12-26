package main

import (
	"os"
	"testing"

	"octact/core/testdata/synctest"
)

func TestSync(t *testing.T) { synctest.Run(t, platform{}) }
func TestSyncSymlink(t *testing.T) {
	synctest.RejectLink(t, platform{}, func(target, name string) error {
		err := os.Symlink(target, name)

		return err
	})
}
