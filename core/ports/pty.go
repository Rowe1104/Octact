package ports

import "io"

type PTYSize struct {
	Rows int `json:"rows"`
	Cols int `json:"cols"`
}

type PTYRequest struct {
	Command string   `json:"command,omitempty"`
	Argv    []string `json:"argv,omitempty"`
	Cwd     string   `json:"cwd,omitempty"`
	Rows    int      `json:"rows,omitempty"`
	Cols    int      `json:"cols,omitempty"`
}

type PTYSession interface {
	PID() int
	io.ReadWriteCloser
	Resize(PTYSize) error
	Done() <-chan struct{}
}

type PTYManager interface {
	OpenPTY(req PTYRequest) (PTYSession, error)
}
