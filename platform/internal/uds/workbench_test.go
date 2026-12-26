//go:build linux || darwin

package uds

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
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
