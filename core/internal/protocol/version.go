// Package protocol implements the offline Octact v1 wire contract.
package protocol

const Version = "1.0"

// Capabilities lists implemented session RPCs. Schema support alone grants none.
func Capabilities() []string { return []string{} }
