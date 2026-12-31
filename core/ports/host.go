package ports

// Host supplies the native OS adapter boundary for a v2 Octact node.
type Host interface {
	Platform
	StateFS
	Executor
	ProcessManager
	PTYManager
	Secure(dir string) error
	CheckFile(path string) error
	Desktop() string
	Overview(dir string) (memory, available, disk, free uint64, err error)
}

// StatusOnly restricts both dispatch and advertised operations. This is
// independent of the transport so a host can gain operations incrementally.
func StatusOnly(host any) bool {
	h, ok := host.(interface{ StatusOnly() bool })
	return ok && h.StatusOnly()
}
