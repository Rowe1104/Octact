// Package octact implements the platform-independent command.
package octact

import (
	"encoding/json"
	"fmt"
	"io"

	"octact/core/internal/protocol"
)

type Build struct {
	Version, OS, Architecture, Go, Revision string
	Modified                                string
	Methods                                 []string
}

func Run(b Build, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || (args[0] != "version" && args[0] != "--version") {
		name := "octact"
		if b.OS == "windows" {
			name = "octact-cli.exe"
		}
		if _, err := fmt.Fprintln(stderr, "usage: "+name+" version"); err != nil {
			return 50
		}
		return 2
	}
	if b.Methods == nil {
		b.Methods = protocol.Capabilities()
	}
	methods, _ := json.Marshal(b.Methods)
	_, err := fmt.Fprintf(stdout, "Octact %s %s/%s %s revision=%s modified=%s protocol=%s methods=%s\n",
		b.Version, b.OS, b.Architecture, b.Go, b.Revision, b.Modified, protocol.Version, methods)
	if err != nil {
		return 50
	}
	return 0
}
