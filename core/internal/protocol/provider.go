package protocol

import (
	"context"
	"encoding/json"
	"time"
)

// ProviderParams validates the original wire request, including the UUID
// for writes. It accepts the same integer forms as the v1 codec.
func ProviderParams(raw []byte, method string) (Object, time.Duration, string, error) {
	req, err := Decode(Request, raw)
	if err != nil {
		return nil, 0, "", err
	}
	if req["method"] != method {
		return nil, 0, "", ErrMethod
	}
	p := req["params"].(Object)
	id, _ := p["request_id"].(string)
	return p["payload"].(Object), time.Duration(number(p["timeout_ms"])) * time.Millisecond, id, nil
}

func Integer(value json.Number) int { return int(number(value)) }

func ContextError(err error) error {
	if err == nil {
		return nil
	}
	if err == context.DeadlineExceeded {
		return Code("ERR_TIMEOUT")
	}
	return Code("ERR_CANCELLED")
}
