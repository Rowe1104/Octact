//go:build linux

package uds

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"octact/core/ports"
)

func TestSurfaceChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "view" {
		return
	}
	mode := os.Args[len(os.Args)-2]
	reader := bufio.NewReader(os.Stdin)
	// Mirror workbench.py: two base64 startup lines, then raw close
	// notifications from the helper and base64 commands from the parent.
	read := func() string {
		line, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(2)
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(line, "\n"))
		if err != nil {
			os.Exit(3)
		}
		return string(b)
	}
	var frame map[string]any
	if json.Unmarshal([]byte(read()), &frame) != nil || len(frame) != 3 {
		os.Exit(4)
	}
	width, height, maximized := 960.0, 640.0, true
	if mode == "default" {
		width, height, maximized = 1200, 820, false
	}
	if frame["Width"] != width || frame["Height"] != height || frame["Maximized"] != maximized || read() != "fixture" {
		os.Exit(5)
	}
	if mode == "tray" {
		fmt.Println("tray:on")
		if read() != "window:tray:on" {
			os.Exit(10)
		}
		fmt.Println("closing")
		if read() != "window:hide" {
			os.Exit(11)
		}
		fmt.Println("exit")
	} else {
		fmt.Println("closing")
	}
	if mode == "active" {
		if read() != "window:confirm" {
			os.Exit(6)
		}
		// Cancel the prompt and close again after the session ends.
		fmt.Println("closing")
	}
	if read() != "window:quit" {
		os.Exit(7)
	}
	if mode == "invalid" {
		fmt.Println("closed:{}")
	} else {
		fmt.Println("closed:{\"Width\": 1024, \"Height\": 700, \"Maximized\": false}")
	}
	if mode == "crash" {
		os.Exit(8)
	}
	os.Exit(0)
}

func TestSurfaceRequiresSuccessfulExit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"default", "normal", "tray", "active", "crash", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			s := Surface{Exe: exe, Args: []string{"-test.run=^TestSurfaceChild$", "--", mode}}
			frame := &ports.WindowState{Width: 960, Height: 640, Maximized: true, Theme: "dark"}
			frame.CloseToTray = func() bool { return true }
			calls := 0
			if mode == "active" {
				frame.Active = func() int {
					calls++
					if calls == 1 {
						return 1
					}
					return 0
				}
			}
			if mode != "default" {
				s.Configure(frame)
			}
			err := s.Run(ctx, []byte("fixture"), func(string) { t.Error("unexpected message") })
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			if mode == "crash" || mode == "invalid" {
				if err == nil || !strings.Contains(err.Error(), "ERR_UNAVAILABLE") {
					t.Fatalf("expected helper failure, got %v", err)
				}
				if mode == "crash" && !strings.Contains(err.Error(), "shutdown") {
					t.Fatalf("expected nonzero exit after closed frame, got %v", err)
				}
				if frame.Width != 960 || frame.Height != 640 || !frame.Maximized {
					t.Fatal("failed helper changed placement")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "default" {
				frame = s.frame
			}
			if frame == nil || frame.Width != 1024 || frame.Height != 700 || frame.Maximized {
				t.Fatalf("unexpected placement: %+v", frame)
			}
			if mode == "active" && (calls != 2 || frame.Active == nil || frame.Theme != "dark") {
				t.Fatalf("active checks: %d, state: %+v", calls, frame)
			}
		})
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

func TestSurfaceConcurrentDeliverPreservesFrames(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s := &Surface{stdin: w}
	const workers = 16
	const perWorker = 4
	payload := strings.Repeat("A", 6144) // Exceeds POSIX PIPE_BUF (4096).
	done := make(chan int, 1)
	errCh := make(chan error, 1)
	go func() {
		scan := bufio.NewScanner(r)
		scan.Buffer(nil, 256<<10)
		count := 0
		for scan.Scan() {
			raw, e := base64.StdEncoding.DecodeString(scan.Text())
			if e != nil {
				errCh <- e
				return
			}
			if !strings.HasSuffix(string(raw), payload) {
				errCh <- fmt.Errorf("corrupted frame %d", count)
				return
			}
			count++
		}
		if e := scan.Err(); e != nil {
			errCh <- e
			return
		}
		done <- count
	}()
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			for j := range perWorker {
				s.Deliver(fmt.Sprintf("%d-%d:%s", i, j, payload))
			}
		})
	}
	wg.Wait()
	_ = w.Close()
	select {
	case e := <-errCh:
		t.Fatal(e)
	case count := <-done:
		if count != workers*perWorker {
			t.Fatalf("got %d frames, want %d", count, workers*perWorker)
		}
	}
}
