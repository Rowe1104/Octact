package protocol

import (
	"encoding/json"
	"slices"
)

const InteractiveLaunch = "gui.interactive_launch"

// Interactive is a capability of a single authenticated v1.1 control
// connection. Its zero value is deliberately unusable. Never pass v1.1
// frames through Decode(Request) without first checking the extension.
type Interactive struct{ peer string }

func NegotiateInteractive(local, remote []byte, localID, peerID string) (Interactive, error) {
	for i, raw := range [][]byte{local, remote} {
		h, err := ParseObject(raw)
		if err != nil {
			return Interactive{}, err
		}
		if h["protocol_version"] != "1.1" {
			return Interactive{}, ErrVersion
		}
		caps, ok := h["capabilities"].([]any)
		if !ok || len(caps) != 1 || caps[0] != InteractiveLaunch {
			return Interactive{}, ErrVersion
		}
		delete(h, "capabilities")
		h["protocol_version"] = Version
		if _, err := Encode(Hello, h); err != nil {
			return Interactive{}, err
		}
		if h["node_id"] != []string{localID, peerID}[i] || localID == peerID {
			return Interactive{}, Code("ERR_AUTH_FAILED")
		}
		if !slices.Contains(h["methods"].([]any), "process.launch") {
			return Interactive{}, ErrVersion
		}
	}
	return Interactive{peerID}, nil
}
func (n Interactive) LaunchParams(raw []byte, peer string) (Object, error) {
	if n.peer == "" || peer != n.peer {
		return nil, ErrVersion
	}
	req, e := ParseObject(raw)
	if e != nil {
		return nil, e
	}
	params, _ := req["params"].(Object)
	payload, _ := params["payload"].(Object)
	if req["method"] != "process.launch" || payload["interactive"] != true {
		return nil, ErrParams
	}
	delete(payload, "interactive")
	// Reuse the closed v1 envelope, UUID, argv and timeout constraints.
	normalized, e := json.Marshal(req)
	if e != nil {
		return nil, ErrParams
	}
	if _, e = Decode(Request, normalized); e != nil {
		return nil, e
	}
	if !AbsolutePath(payload["argv"].([]any)[0].(string)) {
		return nil, ErrParams
	}
	if cwd, ok := payload["cwd"].(string); ok && !AbsolutePath(cwd) {
		return nil, ErrParams
	}
	payload["interactive"] = true
	return params, nil
}
