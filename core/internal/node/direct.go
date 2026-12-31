package node

import (
	"context"
	"encoding/json"
	"io"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/mcp"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
	"octact/core/ports"
)

// ServeMCP selects one backend for the lifetime of a stdio session. Direct
// sessions never start LAN, an API listener, or an inbound mesh instance.
func (e *Engine) ServeMCP(ctx context.Context, in io.ReadCloser, out io.Writer) error {
	limited := ports.StatusOnly(e.native)
	// Neither restriction may be used without the other. In particular, a
	// missing LAN adapter must not select the unrestricted dialer.
	if limited != (e.lan != nil) {
		return protocol.ErrUnavailable
	}
	serve := mcp.Serve
	if limited {
		serve = mcp.ServeStatus
	}
	_, running, err := localapi.Running(ctx, e.native, e.dir)
	if err != nil {
		return err
	}
	if running {
		// A desktop restart rotates the endpoint and token. Resolve before each
		// request, never retry a possibly completed operation.
		return serve(ctx, in, out, e.version, func(ctx context.Context, source, name string, args json.RawMessage) (json.RawMessage, error) {
			rt, err := localapi.Client(e.native, e.dir)
			if err != nil {
				return nil, protocol.Code("ERR_NODE_UNREACHABLE")
			}
			return rt.Call(ctx, source, name, args)
		})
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
	defer cancel()
	e.ctx = session
	cfg := store.Settings()
	if limited {
		e.addr, err = e.lan.LANSource(cfg.ListenAddr)
		if err != nil || e.addr == "" {
			return config.ErrInvalid
		}
		e.dialer = e.lanDialer()
	} else {
		e.mesh = transport.NewMeshSupervisor(session, cfg.NodeID, nil, e.networkPort())
		if cfg.EasyTierEnabled {
			e.mesh.StartClient(transport.MeshConfig{Hostname: cfg.Name, RelayPeers: cfg.RelayPeers})
		}
		e.dialer = transport.DefaultPeerDialer(e.mesh)
		e.watchNetwork(session)
	}
	err = serve(session, in, out, e.version, func(ctx context.Context, source, name string, args json.RawMessage) (json.RawMessage, error) {
		v, err := e.dispatch(ctx, source, name, args)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	cancel()
	e.closeAllResources()
	e.clearPeerPools()
	if e.mesh != nil {
		e.mesh.Close()
	}
	return err
}
