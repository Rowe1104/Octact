package ports

// ManagedCommand has no environment or shell escape. Dir must be the exact trusted
// working directory provisioned for a dedicated low-privilege execution host.
// Check is repeated after pinning, immediately before native launch.
type ManagedCommand struct {
	Argv  []string
	Dir   string
	Check func() error
}

type Birth struct {
	PID     int
	Started uint64
}

// Process is a unique owned kernel process/tree handle. It is never reopened
// by PID. Stop must verify birth, terminate descendants and confirm exit even
// when the leader has already exited. Done reports leader exit.
type Process interface {
	Birth() Birth
	Done() <-chan struct{}
	Stop(Birth) error
}

type Processes interface {
	Start(ManagedCommand) (Process, error)
}
