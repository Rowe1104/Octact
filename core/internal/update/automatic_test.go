package update

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAutomaticCheckOwnership(t *testing.T) {
	for _, adopt := range []bool{false, true} {
		events := make(chan Status, 6)
		m := NewManager(&testHost{system: "windows"}, "v1.0.0", t.TempDir(), func(s Status) { events <- s })
		entered := make(chan context.Context, 1)
		finish := make(chan struct{})
		m.lookup.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			entered <- r.Context()
			<-finish
			return latestRedirect("v1.0.0"), nil
		})
		if err := m.Automatic(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
		ctx := <-entered
		before := <-events
		if !before.AutoChecking || before.State != "checking" {
			t.Fatal(before)
		}
		if m.Automatic(t.Context(), 0) != errBusy {
			t.Fatal("duplicate automatic")
		}
		if adopt {
			if err := m.Check(t.Context()); err != nil {
				t.Fatal(err)
			}
			next := <-events
			if next.AutoChecking || next.State != "checking" || next.Revision <= before.Revision || next != m.Status() {
				t.Fatal(next)
			}
		}
		m.DisableAutomatic()
		if (ctx.Err() == nil) != adopt {
			t.Fatal("wrong request cancelled")
		}
		close(finish)
		select {
		case <-m.done:
		case <-time.After(5 * time.Second):
			t.Fatal("stalled")
		}
		if len(entered) != 0 {
			t.Fatal("duplicate network request")
		}
		if adopt {
			if m.Status().State != "up_to_date" || m.LastCheck().Revision == 0 || m.Automatic(t.Context(), 0) != errBusy {
				t.Fatal(m.Status())
			}
		} else if m.Status().State != "idle" || m.LastCheck().Revision != 0 {
			t.Fatal("late response published")
		}
	}
}

func TestAutomaticReadyAndInstallGate(t *testing.T) {
	h := &testHost{system: "windows"}
	m := NewManager(h, "dev", t.TempDir(), nil)
	name := desktopName("v1.2.3", "windows", "amd64")
	m.status = Status{State: "ready", Latest: "v1.2.3", AssetName: name, Path: filepath.Join(m.dir, name), TotalBytes: 4, SHA256: digest([]byte("good"))}
	if err := os.WriteFile(m.status.Path, []byte("evil"), 0600); err != nil {
		t.Fatal(err)
	}
	m.SetInstallGate(func() (func(), bool) { return nil, false })
	if m.Automatic(t.Context(), 0) != errBusy || m.Install(t.Context()) != errBusy || m.Status().State != "ready" {
		t.Fatal("lost ready package")
	}
	released := false
	m.SetInstallGate(func() (func(), bool) { return func() { released = true }, true })
	if err := m.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-m.done
	if !released || h.launched != 0 || m.Status().State != "error" {
		t.Fatal("gate not released on verification failure")
	}
}
