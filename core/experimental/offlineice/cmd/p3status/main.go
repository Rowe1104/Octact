//go:build octact_native && octact_ice_lab

// Command p3status runs one endpoint. It never starts a controller or a service.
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
	signal.Ignore(syscall.SIGPIPE) // a disconnected courier must still allow cleanup
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := offlineice.FieldStatus(ctx, p3field.Host{}, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
