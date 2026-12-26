package ports

import "context"

// Host supplies the native user-mode installation boundary. It never
// accepts a role, an account or a registration asserted by a wire peer.
type Host interface {
	Platform
	SyncFS
	IPC(dir string) LocalIPC
	Secure(dir string) error
	CheckFile(path string) error
	MasterKey(dir string, create bool) ([32]byte, error)
	Desktop() string
	Processes() (int, error)
	Review(ctx context.Context, action, detail string) bool
	ReadSecretLine(context.Context, string) ([]byte, error)
	RevealSecret(context.Context, []byte) error
	IsExclusiveTTY() bool
	// A nil executor indicates that no separate execution identity is provisioned.
	Isolated() (Executor, string, map[string]string)
}

// IndicatorLauncher starts a separate native emergency control. The launch
// nonce is delivered by an inherited handle, never by command line.
type IndicatorLauncher interface {
	StartIndicator(context.Context, string) (IndicatorCreds, NativeIndicatorVerifier, <-chan struct{}, error)
}

// KeyLocation protects separately provisioned secrets even under broad
// read-root grants. Platform vaults living in the instance need no override.
type KeyLocation interface{ KeyDirectory() string }
