package protocol

import (
	"context"
	"time"
)

// Operation is a fresh, schema-checked projection for provider dispatch.
// Runtime admission, audit and durable request_id reservation precede dispatch.
type Operation struct {
	ID, Method, RequestID string
	Payload               Object
	Timeout               time.Duration
}

func ParseOperation(raw []byte) (Operation, error) {
	req, err := Decode(Request, raw)
	if err != nil {
		return Operation{}, err
	}
	params := req["params"].(Object)
	id, _ := params["request_id"].(string)
	return Operation{ID: req["id"].(string), Method: req["method"].(string), RequestID: id, Payload: params["payload"].(Object), Timeout: time.Duration(number(params["timeout_ms"])) * time.Millisecond}, nil
}

func (o Operation) Int(k string) int { return int(number(o.Payload[k])) }

func (o Operation) Argv() []string {
	var args []string
	for _, v := range o.Payload["argv"].([]any) {
		args = append(args, v.(string))
	}
	return args
}

func ContextError(ctx context.Context) error {
	if ctx.Err() == context.DeadlineExceeded {
		return Code("ERR_TIMEOUT")
	}
	if ctx.Err() != nil {
		return Code("ERR_CANCELLED")
	}
	return nil
}
