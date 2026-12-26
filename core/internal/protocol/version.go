// Package protocol implements the offline Octact v1 wire contract.
package protocol

const Version = "1.0"

// Capabilities lists implemented session RPCs. Schema support alone grants none.
func Capabilities() []string { return []string{} }

// RuntimeMethods is advertised only by an assembled node.
func RuntimeMethods() []string {
	return []string{"node.status", "node.doctor", "node.request_status", "exec.run", "sync.manifest", "sync.apply", "log.tail", "process.list", "process.launch", "process.kill", "pty.open", "pty.write", "pty.read", "pty.resize", "pty.close", "tunnel.open", "tunnel.list", "tunnel.close", "gui.windows", "gui.snapshot", "gui.capture", "gui.ocr", "gui.wait", "gui.act"}
}
