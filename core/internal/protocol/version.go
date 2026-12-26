// Package protocol implements the offline Octact v1 wire contract.
package protocol

const Version = "1.0"

// Capabilities lists implemented session RPCs. Schema support alone grants none.
func Capabilities() []string { return []string{} }

// RuntimeMethods is advertised only by an assembled node.
func RuntimeMethods() []string {
	return []string{"node.status", "node.doctor", "node.request_status", "exec.run", "sync.manifest", "sync.apply", "log.tail", "gui.windows", "gui.snapshot", "gui.capture", "gui.ocr", "gui.wait", "gui.act"}
}
