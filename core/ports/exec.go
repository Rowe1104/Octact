package ports

import "context"

type ExecRequest struct {
	Command string            `json:"command,omitempty"`
	Argv    []string          `json:"argv,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	MaxOut  int               `json:"-"`
}

type ExecResult struct {
	ExitCode  int
	Stdout    []byte
	Stderr    []byte
	TimedOut  bool
	Truncated bool
}

// Executor runs a command with process-tree cleanup (Windows JobObject / Linux ProcessGroup).
type Executor interface {
	Exec(ctx context.Context, req ExecRequest) (ExecResult, error)
}
