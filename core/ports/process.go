package ports

// ProcessRequest describes a managed process started via process_start.
type ProcessRequest struct {
	Foreground bool              `json:"foreground,omitempty"`
	Visible    bool              `json:"visible,omitempty"`
	Command    string            `json:"command,omitempty"`
	Argv       []string          `json:"argv,omitempty"`
	Cwd        string            `json:"cwd,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
}

// OSProcess describes an operating system process returned by process_list.
type OSProcess struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// ManagedProcess owns a running background process tree (JobObject / ProcessGroup).
type ManagedProcess interface {
	PID() int
	Running() bool
	ExitCode() (int, bool)
	Output() []byte
	Kill(force bool) error
	Done() <-chan struct{}
}

type ProcessManager interface {
	StartProcess(req ProcessRequest) (ManagedProcess, error)
	ListOSProcesses(filter string) ([]OSProcess, error)
	KillOSProcess(pid int, force bool) error
}
