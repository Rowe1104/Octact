package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

// Inventory accepts JSON on stdin with "-" so connection codes need not
// appear in shell history or the command line.
func Inventory(ctx context.Context, args []string, in io.Reader, out io.Writer, call func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)) error {
	invalid := errors.New("ERR_INVALID_PARAMS")
	if len(args) < 1 || len(args) > 2 {
		return invalid
	}
	b := []byte("{}")
	if len(args) == 2 {
		if args[1] == "-" {
			var err error
			b, err = io.ReadAll(io.LimitReader(in, (64<<10)+1))
			if err != nil {
				return invalid
			}
		} else if args[0] == "hosts_add" {
			return invalid
		} else {
			b = []byte(args[1])
		}
	}
	if len(b) > 64<<10 || !json.Valid(b) {
		return invalid
	}
	data, err := call(ctx, "cli", args[0], b)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(data)
}
