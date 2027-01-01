//go:build octact_native && octact_ice_lab

// Command p3courier guides one explicitly confirmed file exchange.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"octact/core/experimental/offlineice"
	"octact/platform/p3field"
)

func main() {
	signal.Ignore(syscall.SIGPIPE) // a disconnected terminal must still allow cleanup
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := offlineice.Courier(ctx, p3field.Host{}, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
