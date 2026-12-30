package localapi

import (
	"encoding/json"
	"strings"
	"testing"

	"octact/core/ports"
)

func TestGUIReasonWire(t *testing.T) {
	const code = "ERR_ELEMENT_STALE"
	const input = `{"action":"type_text","text":"PRIVATE","window":"42"}`
	for _, reason := range []string{"focus_ambiguous", "focus_missing", "focus_changed", "not_writable", "window_disabled", "input_check_failed"} {
		body := ErrorResponse(ports.WithGUIReason(ports.GUIError(code), reason))
		data, err := json.Marshal(body)
		var legacy struct {
			Code string `json:"error_code"`
		}
		if err != nil || json.Unmarshal(data, &legacy) != nil || legacy.Code != code || body.InputStatus != "not_sent" || body.GUIReason != reason || !strings.Contains(body.Guidance, "未发送按键") {
			t.Fatal(string(data))
		}
		body.Guidance = "PRIVATE — injected"
		got := ErrorResponse(body.RequestError("gui_act", []byte(input)))
		if got.GUIReason != reason || strings.Contains(got.Guidance, "PRIVATE") {
			t.Fatal(got)
		}
	}
	for _, body := range []ActionError{
		{Code: code, GUIReason: "ref_stale", InputStatus: "not_sent"},
		{Code: code, GUIReason: "PRIVATE", InputStatus: "not_sent"},
		{Code: code, GUIReason: "focus_missing", InputStatus: "unknown"},
		{Code: "ERR_OUTCOME_UNKNOWN", GUIReason: "focus_ambiguous", InputStatus: "not_sent"},
		{Code: "ERR_TIMEOUT", GUIReason: "wait_pid_timeout"},
		{Code: code, Guidance: "PRIVATE"},
	} {
		if got := ErrorResponse(body.RequestError("gui_act", []byte(input))); got.GUIReason != "" || got.InputStatus != "" || got.Guidance != "" {
			t.Fatal(got)
		}
	}
	for _, code := range []string{"ERR_OUTCOME_UNKNOWN", "ERR_TIMEOUT", "ERR_NODE_UNREACHABLE", "ERR_LOCAL_API", "ERR_CANCELLED", "ERR_ELEMENT_STALE"} {
		got := ErrorResponse(InputOutcome(ports.GUIError(code), "gui_act", []byte(input)))
		if got.Code != code || got.InputStatus != "unknown" || strings.Contains(got.Guidance, "未发送按键") {
			t.Fatal(got)
		}
	}
	wait := ActionError{Code: "ERR_TIMEOUT", GUIReason: "wait_pid_timeout"}
	for _, q := range []string{`{"window_title":"Edge"}`, `{"pid":810,"foreground_check":"check"}`} {
		if got := ErrorResponse(wait.RequestError("gui_wait", []byte(q))); got.GUIReason != "" {
			t.Fatal(got)
		}
	}
}
