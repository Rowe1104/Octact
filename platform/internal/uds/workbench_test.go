//go:build linux

package uds

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"

	"octact/core/ports"
)

func TestSurfaceChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "view" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	if _, e := reader.ReadString('\n'); e != nil {
		os.Exit(3)
	}
	fmt.Println("closed")
	if os.Args[len(os.Args)-2] == "crash" {
		os.Exit(7)
	}
	os.Exit(0)
}

func TestSurfaceRequiresSuccessfulExit(t *testing.T) {
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"normal", "crash"} {
		s := Surface{Exe: exe, Args: []string{"-test.run=^TestSurfaceChild$", "--", mode}}
		e := s.Run(t.Context(), []byte("fixture"), func(string) { t.Fatal("unexpected message") })
		if mode == "normal" && e != nil || mode == "crash" && (e == nil || !strings.Contains(e.Error(), "ERR_UNAVAILABLE")) {
			t.Fatalf("%s: %v", mode, e)
		}
	}
}

func TestHelperActSendsExplicitBlockMSZero(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		if err := syscall.SetNonblock(fd, true); err != nil {
			_ = syscall.Close(fds[0])
			_ = syscall.Close(fds[1])
			t.Fatal(err)
		}
	}
	clientConn := os.NewFile(uintptr(fds[0]), "client")
	serverConn := os.NewFile(uintptr(fds[1]), "server")
	defer clientConn.Close()
	defer serverConn.Close()

	h := &helper{life: t.Context(), conn: clientConn}
	peer := &helper{life: t.Context(), conn: serverConn}

	errCh := make(chan error, 1)
	go func() {
		var req struct {
			Op         string         `json:"op"`
			Generation int            `json:"generation"`
			Method     string         `json:"method"`
			Payload    map[string]any `json:"payload"`
		}
		if !peer.receive(1, 1, &req) {
			errCh <- fmt.Errorf("failed to receive gui.act request")
			return
		}
		if req.Method != "gui.act" {
			errCh <- fmt.Errorf("unexpected method %q", req.Method)
			return
		}
		blockMS, ok := req.Payload["block_ms"].(float64)
		if !ok || blockMS != 0 {
			errCh <- fmt.Errorf("expected explicit block_ms=0, got %#v (present=%v)", req.Payload["block_ms"], ok)
			return
		}
		if !peer.send(1, object{"result": true}) {
			errCh <- fmt.Errorf("failed to send response")
			return
		}
		errCh <- nil
	}()

	win := ports.Window{ID: "w1", Session: "s1", PID: 123}
	act := ports.Action{Action: "click", Point: ports.Point{X: 0.5, Y: 0.5}}
	if err := h.Act(t.Context(), win, act); err != nil {
		t.Fatalf("Act failed: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}
