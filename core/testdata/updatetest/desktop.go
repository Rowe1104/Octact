package updatetest

import (
	"testing"

	"octact/core/internal/config"
)

// DesktopInstance keeps the integration test off the LAN and out of the mesh.
func DesktopInstance(t *testing.T, fs config.Files, dir string) {
	t.Helper()
	store, err := config.Open(fs, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Update(func(s *config.Settings) {
		s.ListenAddr = "127.0.0.1:0"
		s.EasyTierEnabled = false
	}); err != nil {
		t.Fatal(err)
	}
}
