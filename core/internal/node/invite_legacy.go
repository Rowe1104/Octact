//go:build !octact_native

package node

func (*Engine) openInvites() (inviteHandler, error) { return nil, nil }
