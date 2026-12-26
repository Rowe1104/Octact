package mcp

import (
	"encoding/base64"
	"maps"
)

func withoutOp(args object) object { out := maps.Clone(args); delete(out, "op"); return out }
func withImage(result object, data []byte) object {
	if len(data) > 0 && result["isError"] == false {
		result["content"] = append(result["content"].([]object), object{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(data)})
	}
	return result
}
