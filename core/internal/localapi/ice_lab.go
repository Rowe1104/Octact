//go:build octact_native && octact_ice_lab

package localapi

// CloseIdleICELabConnections retires the disposable peer's local client before
// its HTTP listener shuts down. Keep TCP TIME_WAIT on the client side so the
// lab can verify immediate listener port reuse without enabling address reuse.
func CloseIdleICELabConnections() {
	loopback.CloseIdleConnections()
}
