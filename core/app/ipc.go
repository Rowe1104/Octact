package app

import (
	"context"

	"octact/core/internal/ipc"
	"octact/core/ports"
)

// Local IPC is opt-in. Run never creates a listener or starts a helper.
type LocalConfig = ipc.Config
type LocalLink = ipc.Mux
type LocalRole = ipc.Role
type Registration = ipc.Registration
type Indicator = ipc.Gate

func ConnectLocal(ctx context.Context, conn ports.IPCConn, c LocalConfig) (*LocalLink, error) {
	return ipc.Open(ctx, conn, c)
}
func RegisterIndicator(r Registration) (*Indicator, error) { return ipc.NewGate(r) }
func LocalOwner(ctx context.Context, l ports.LocalIPC, id string, ready func(context.Context) bool) (ports.InstanceLock, error) {
	return ipc.StartOrWait(ctx, l, id, ready)
}

func ProbeStop(ctx context.Context, local ports.LocalIPC, c LocalConfig) error {
	return ipc.ProbeStop(ctx, local, c)
}
