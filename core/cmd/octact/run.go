// Package octact implements the platform-independent command.
package octact

import (
	"fmt"
	"io"

	"octact/core/internal/protocol"
)

type Build struct {
	Version, OS, Architecture, Go, Revision string
	Modified                                string
}

func Run(b Build, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || (args[0] != "version" && args[0] != "--version") {
		if _, err := fmt.Fprintln(stderr, "usage: octact version"); err != nil {
			return 50
		}
		return 2
	}
	_, err := fmt.Fprintf(stdout, "Octact %s %s/%s %s revision=%s modified=%s protocol=%s methods=%v\n",
		b.Version, b.OS, b.Architecture, b.Go, b.Revision, b.Modified, protocol.Version, protocol.Capabilities())
	if err != nil {
		return 50
	}
	return 0
}
