//go:build octact_native

package protocol

// InviteMethods are authenticated local management operations. These are
// never MCP, status-only CLI or peer RPC methods.
func InviteMethods() []string {
	return []string{"invite_issue", "invite_redeem", "invite_recover", "invite_status", "invite_revoke", "invite_forget"}
}
