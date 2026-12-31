package ports

import (
	"context"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TransferLeaf allows a single visible filename, never a path or stream.
func TransferLeaf(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\:") &&
		utf8.ValidString(name) && !strings.ContainsRune(name, utf8.RuneError) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// TransferDirectory holds a private, pinned directory for a LAN controller.
// Receive publishes only a complete file and never replaces a directory entry.
type TransferDirectory interface {
	io.Closer
	OpenSource(name string) (*os.File, error)
	Receive(ctx context.Context, name string, write func(io.Writer) error) error
}

type LANFileHost interface {
	LANOnly
	OpenTransferDirectory(path, instance string) (TransferDirectory, error)
}
