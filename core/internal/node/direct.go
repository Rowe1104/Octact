package node

import (
	"context"
	"encoding/json"
	"io"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/mcp"
	"octact/core/internal/transport"
)

// ServeMCP selects one backend for the lifetime of a stdio session. Direct
// sessions never start LAN, an API listener, or an inbound mesh instance.
func (e *Engine) ServeMCP(ctx context.Context, in io.ReadCloser, out io.Writer) error {
	rt, running, err := localapi.Running(ctx, e.native, e.dir)
	if err != nil {
		return err
	}
	if running {
		return mcp.Serve(ctx, in, out, e.version, rt.Call)
	}
	store, err := config.Open(e.native, e.dir)
	if err != nil {
		return err
	}
	// The MCP allowlist contains no store mutations. Release the writer lock so
	// the desktop can start while the client is still using this snapshot.
	if err = store.Close(); err != nil {
		return err
	}
	e.store = store
	session, cancel := context.WithCancel(ctx)
	e.ctx = session
	cfg := store.Settings()
	e.mesh = transport.NewMeshSupervisor(session, cfg.NodeID, nil, e.networkPort())
	if cfg.EasyTierEnabled {
		e.mesh.StartClient(transport.MeshConfig{Hostname: cfg.Name, RelayPeers: cfg.RelayPeers})
	}
	e.dialer = transport.DefaultPeerDialer(e.mesh)
	e.watchNetwork(session)
	err = mcp.Serve(session, in, out, e.version, func(ctx context.Context, source, name string, args json.RawMessage) (json.RawMessage, error) {
		v, err := e.dispatch(ctx, source, name, args)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	cancel()
	e.closeAllResources()
	e.clearPeerPools()
	e.mesh.Close()
	return err
}
