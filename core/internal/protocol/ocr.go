package protocol

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// GUIOCR pins a single window for MCP, the local API and inbound peer RPCs.
// Regions are physical offsets in the unscaled full-window capture.
type GUIOCR struct {
	Mode      string `json:"mode"`
	Host      string `json:"host"`
	Window    string `json:"window"`
	PID       int    `json:"pid"`
	Region    []int  `json:"region"`
	MaxEdge   int    `json:"max_edge"`
	Language  string `json:"language"`
	TimeoutMS int    `json:"timeout_ms"`
}

func ParseGUIOCR(data []byte) (GUIOCR, bool) {
	a := GUIOCR{Mode: "auto", Language: "zh-CN", TimeoutMS: 10000}
	obj, err := ParseObject(data)
	if err != nil || json.Unmarshal(data, &a) != nil || !slices.Contains([]string{"auto", "basic", "enhanced"}, a.Mode) || strings.TrimSpace(a.Window) == "" || utf8.RuneCountInString(a.Window) > 512 || utf8.RuneCountInString(a.Host) > 128 || a.PID <= 0 || a.PID > 4294967295 ||
		a.TimeoutMS < 1 || a.TimeoutMS > 30000 || a.Language != "zh-CN" && a.Language != "en-US" {
		return a, false
	}
	for k, v := range obj {
		if v == nil || !slices.Contains([]string{"mode", "host", "window", "pid", "language", "region", "max_edge", "timeout_ms"}, k) {
			return a, false
		}
	}
	if obj["max_edge"] != nil && (a.MaxEdge < 1 || a.MaxEdge > 4096) || obj["host"] != nil && strings.TrimSpace(a.Host) == "" {
		return a, false
	}
	if a.Region != nil {
		if len(a.Region) != 4 || a.Region[2] == 0 || a.Region[3] == 0 {
			return a, false
		}
		for i, v := range a.Region {
			if v < 0 || v > 24<<20 || obj["region"].([]any)[i] == nil {
				return a, false
			}
		}
	}
	return a, true
}
