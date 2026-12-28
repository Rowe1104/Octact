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
