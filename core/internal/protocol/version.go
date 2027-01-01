// Package protocol defines the Octact v2 error codes, strict JSON parsing,
// and lossless UTF-8 text decoding shared across core packages.
package protocol

const (
	Version    = "2.0"
	MaxControl = 1 << 20
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	ErrParams         Code = "ERR_INVALID_PARAMS"
	ErrEncoding       Code = "ERR_ENCODING"
	ErrLimit          Code = "ERR_LIMIT"
	ErrParse          Code = "ERR_PARSE"
	ErrRequest        Code = "ERR_INVALID_REQUEST"
	ErrInternal       Code = "ERR_INTERNAL"
	ErrUnavailable    Code = "ERR_UNAVAILABLE"
	ErrHeadless       Code = "ERR_HEADLESS_DISPLAY"
	ErrTimeout        Code = "ERR_TIMEOUT"
	ErrCancelled      Code = "ERR_CANCELLED"
	ErrAuth           Code = "ERR_AUTH"
	ErrUnreachable    Code = "ERR_NODE_UNREACHABLE"
	ErrNotFound       Code = "ERR_NOT_FOUND"
	ErrIO             Code = "ERR_IO"
	ErrOutcomeUnknown Code = "ERR_OUTCOME_UNKNOWN"
	ErrBusy           Code = "ERR_BUSY"
)

func Capabilities() []string { return []string{} }

// StatusMethods is the local management surface of a status-only node.
// Only host_status is also available to authenticated peers.
func StatusMethods() []string {
	return []string{
		"hosts_list", "host_status", "hosts_add", "hosts_delete",
		"connection_code", "reset_token", "settings", "shutdown",
		"audit_query", "audit_export",
	}
}

func RuntimeMethods() []string {
	return append([]string{
		"hosts_list", "host_status", "hosts_add", "hosts_delete",
		"connection_code", "reset_token", "settings", "settings_update",
		"integration_status", "setup_apply", "setup_remove", "mcp", "shutdown",
		"exec",
		"fs_list", "fs_read", "fs_write", "fs_transfer",
		"log_tail",
		"process_list", "process_start", "process_kill",
		"pty_open", "pty_io", "pty_close",
		"tunnel_open", "tunnel_list", "tunnel_close",
		"gui_windows", "gui_snapshot", "gui_capture", "gui_ocr", "gui_act", "gui_wait",
		"audit_query", "audit_export",
	}, InviteMethods()...)
}
