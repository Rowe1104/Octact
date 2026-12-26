package ports

import "context"

// The host owns image pins, user presence, supervision and residual cleanup.
// No session, identity, approval flag or binary digest comes from a peer.
type InteractiveHost interface {
	Inspect(context.Context) (Seat, GUIError)
	ApprovedImage(context.Context, []string, string) (string, GUIError)
	Confirm(context.Context, Seat, string, []string, string) bool
	StartManaged(context.Context, Seat, string, []string, string, string) (ManagedGUI, GUIError)
}
type Seat struct {
	Account, Generation             string
	Active, Locked, Admin, Isolated bool
}
type ProcessBinding struct {
	PID                            int
	ID, Account, Generation, Image string
}
type ManagedGUI interface {
	Binding() ProcessBinding
	VisibleOwner(context.Context) (ProcessBinding, GUIError)
	TerminateAndVerify(context.Context) bool
}
