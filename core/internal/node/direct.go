package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"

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
	e.dialer = transport.DefaultPeerDialer(nil)
	cfg := store.Settings()
	meshes := map[string]*transport.Mesh{}
	var mu sync.Mutex
	if cfg.EasyTierEnabled {
		e.dialer.MeshDial = func(ctx context.Context, h config.Host) (net.Conn, error) {
			dialCtx, stop := context.WithCancel(ctx)
			defer stop()
			detach := context.AfterFunc(session, stop)
			defer detach()
			ctx = dialCtx
			key := h.NodeID
			mu.Lock()
			mesh := meshes[key]
			mu.Unlock()
			if mesh == nil {
				opened, err := transport.OpenMesh(ctx, transport.MeshConfig{Hostname: cfg.Name, MeshName: h.MeshName, MeshSecret: h.MeshSecret, IPv4: config.DeterministicMeshIP(cfg.NodeID, h.MeshIP), RelayPeers: cfg.RelayPeers})
				if err != nil {
					return nil, err
				}
				mu.Lock()
				if session.Err() != nil {
					mu.Unlock()
					_ = opened.Close()
					return nil, session.Err()
				}
				mesh = meshes[key]
				if mesh == nil {
					mesh = opened
					meshes[key] = mesh
				}
				mu.Unlock()
				if mesh != opened {
					_ = opened.Close()
				}
			}
			return mesh.Dial(ctx, h.MeshIP, transport.VirtualPort)
		}
	}
	err = mcp.Serve(session, in, out, e.version, func(ctx context.Context, source, name string, args json.RawMessage) (json.RawMessage, error) {
		v, err := e.dispatch(ctx, source, name, args)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	cancel()
	e.closeAllResources()
	for _, peer := range e.cache {
		peer.tr.CloseIdleConnections()
	}
	mu.Lock()
	defer mu.Unlock()
	for _, mesh := range meshes {
		err = errors.Join(err, mesh.Close())
	}
	return err
}
