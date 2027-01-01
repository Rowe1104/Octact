package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"octact/core/internal/protocol"
)

// Run dispatches a v2 CLI action against the local node API. Passing "-" as the
// second argument reads JSON from stdin so secrets need not appear on argv.
func Run(ctx context.Context, args []string, in io.Reader, out io.Writer, call func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)) error {
	invalid := errors.New("ERR_INVALID_PARAMS")
	if len(args) < 1 || len(args) > 2 {
		return invalid
	}
	limit := int64(16 << 20)
	native := len(protocol.InviteMethods()) != 0
	invite := native && strings.HasPrefix(args[0], "invite_")
	if native {
		// No encoded action aliases or inline card JSON, including the
		// compatibility form without the leading "v2".
		if strings.ContainsAny(args[0], "/%?#") {
			return invalid
		}
		if invite {
			if len(args) != 2 || args[1] != "-" {
				return invalid
			}
			limit = 2048
		}
	}
	b := []byte("{}")
	if len(args) == 2 {
		if args[1] == "-" {
			var err error
			b, err = io.ReadAll(io.LimitReader(in, limit+1))
			if err != nil {
				return invalid
			}
		} else {
			b = []byte(args[1])
		}
	}
	if int64(len(b)) > limit || !json.Valid(b) {
		return invalid
	}
	data, err := call(ctx, "cli", args[0], b)
	if err != nil {
		return err
	}
	err = json.NewEncoder(out).Encode(data)
	if err != nil && invite && args[0] != "invite_status" {
		return protocol.ErrOutcomeUnknown
	}
	return err
}
