package ports

import "io"

type Size struct{ Rows, Cols int }
type Terminal interface {
	Process
	io.ReadWriteCloser
	Resize(Size) error
}
type Terminals interface {
	OpenTerminal(ManagedCommand, Size) (Terminal, error)
}
