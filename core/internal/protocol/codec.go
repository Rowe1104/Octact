package protocol

import (
	"encoding/base64"
	"slices"
)

// Kind selects a top-level wire shape. A success always requires a bound call.
type Kind string

const (
	Request Kind = "request"
	Hello   Kind = "hello"
	Attach  Kind = "attach"
	Cancel  Kind = "cancel"
	Failure Kind = "failure"
)

func Encode(kind Kind, obj Object) ([]byte, error) {
	return encode(obj, func(raw []byte) (Object, error) { return Decode(kind, raw) })
}

func Decode(kind Kind, raw []byte) (Object, error) {
	limit := MaxControl
	if kind == Attach {
		limit = MaxAttach
	}
	obj, err := parse(raw, limit)
	if err != nil {
		return nil, err
	}
	c, err := loadContract()
	if err != nil {
		return nil, ErrInternal
	}
	switch kind {
	case Hello, Attach:
		if version, ok := obj["protocol_version"].(string); ok && version != Version {
			return nil, ErrVersion
		}
	case Cancel, Failure:
	case Request:
		method, ok := obj["method"].(string)
		if !ok || method == "" || obj["jsonrpc"] != "2.0" || !validID(obj["id"]) {
			return nil, ErrRequest
		}
		if _, hasParams := obj["params"]; !hasParams || len(obj) != 4 {
			return nil, ErrRequest
		}
		base, ok := c.methods[method]
		if !ok {
			return nil, ErrMethod
		}
		if c.defs[base+"Request"].Validate(obj) != nil {
			return nil, ErrParams
		}
		if err := checkPayload(method, obj["params"].(Object)["payload"].(Object)); err != nil {
			return nil, err
		}
		return obj, nil
	default:
		return nil, ErrRequest
	}
	if c.defs[string(kind)].Validate(obj) != nil {
		return nil, ErrRequest
	}
	if kind == Hello && !validToken(obj["node_id"]) || kind == Attach && !validToken(obj["stream"]) {
		return nil, ErrParams
	}
	return obj, nil
}

func validID(value any) bool {
	s, ok := value.(string)
	if !ok || len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

func validToken(value any) bool {
	s, ok := value.(string)
	if !ok || len(s) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// Call keeps a private snapshot of the request for validation of later replies.
// Connection ownership, timeout and deduplication belong to the session.
type Call struct {
	id, method string
	params     Object
	response   string
}

func Bind(raw []byte) (Call, error) {
	req, err := Decode(Request, raw)
	if err != nil {
		return Call{}, err
	}
	c, _ := loadContract()
	method := req["method"].(string)
	return Call{req["id"].(string), method, req["params"].(Object), c.methods[method] + "Response"}, nil
}

func (call Call) EncodeResponse(obj Object) ([]byte, error) {
	return encode(obj, call.DecodeResponse)
}

func (call Call) DecodeResponse(raw []byte) (Object, error) {
	if call.id == "" {
		return nil, ErrRequest
	}
	obj, err := parse(raw, MaxControl)
	if err != nil {
		return nil, err
	}
	if obj["id"] != call.id {
		return nil, ErrRequest
	}
	c, _ := loadContract()
	if _, failed := obj["error"]; failed {
		if c.defs["failure"].Validate(obj) != nil {
			return nil, ErrRequest
		}
		if !matchesError(obj["error"].(Object), call.params["request_id"]) {
			return nil, ErrRequest
		}
		return obj, nil
	}
	if c.defs[call.response].Validate(obj) != nil {
		return nil, ErrRequest
	}
	if err := checkResult(call.method, call.params["payload"].(Object), obj["result"].(Object)); err != nil {
		return nil, err
	}
	return obj, nil
}

func matchesError(failure Object, requestID any) bool {
	id, present := failure["data"].(Object)["request_id"]
	return !present || id == requestID
}

// CheckAttach compares fields only. A tunnel ID must come from a verified open
// result. The session must still enforce fresh stream tokens and lease ownership.
func (call Call) CheckAttach(raw []byte, tunnelID string) error {
	obj, err := Decode(Attach, raw)
	if err != nil {
		return err
	}
	if call.id == "" || obj["id"] != call.id {
		return ErrStream
	}
	if call.method == "tunnel.open" {
		if obj["kind"] != "tunnel" || obj["tunnel_id"] != tunnelID {
			return ErrStream
		}
		return nil
	}
	kind := map[string]string{"sync.apply": "sync", "gui.capture": "capture", "log.tail": "log"}[call.method]
	if tunnelID != "" || obj["kind"] != kind || obj["stream"] != call.params["payload"].(Object)["stream"] {
		return ErrStream
	}
	return nil
}

// Negotiate checks the supplied verified identity and intersects advertised
// methods. It never enables pairing on a normal session.
func Negotiate(raw []byte, peerID string, local []string) ([]string, error) {
	hello, err := Decode(Hello, raw)
	if err != nil {
		return nil, err
	}
	if hello["node_id"] != peerID {
		return nil, Code("ERR_AUTH_FAILED")
	}
	common := []string{}
	for _, v := range hello["methods"].([]any) {
		method := v.(string)
		if method != "pair.complete" && slices.Contains(local, method) {
			common = append(common, method)
		}
	}
	return common, nil
}

// CorrelationID extracts only a structurally safe ID for routing a response
// or reporting a malformed request. It never authenticates a message.
func CorrelationID(raw []byte) any {
	obj, err := parse(raw, MaxControl)
	if err != nil || !validID(obj["id"]) {
		return nil
	}
	return obj["id"]
}
