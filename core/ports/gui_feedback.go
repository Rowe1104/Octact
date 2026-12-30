package ports

// Keep Error() equal to the original audit/CLI code. Only fixed observations
// cross the RPC boundary. Reconstruct the instructions at each end.
type guiFailure struct {
	error
	reason, status, guidance string
}

func (e guiFailure) Unwrap() error { return e.error }
func (e guiFailure) GUIFeedback() (reason, status, guidance string) {
	return e.reason, e.status, e.guidance
}

// WithGUIReason accepts only reasons compatible with the observed error.
// In particular, no unknown outcome can acquire a "not_sent" assurance.
func WithGUIReason(err error, reason string) error {
	if err == nil || reason == "" {
		return err
	}
	e := guiFailure{error: err, reason: reason}
	code := err.Error()
	switch reason {
	case "wait_pid_timeout", "wait_timeout":
		if code != "ERR_TIMEOUT" {
			return err
		}
		if reason == "wait_pid_timeout" {
			e.guidance = "等待超时，仅表示未匹配指定 PID 和条件。浏览器等应用可能复用已有进程。先用 gui_windows 跨 PID 比较启动前后的窗口和标题变化，核实实际窗口、标题和地址。归属不明请停止，勿盲目重启。"
		} else {
			e.guidance = "等待超时，未匹配指定条件。请用 gui_windows 或 gui_snapshot 核对当前状态，勿盲目重复操作。"
		}
		return e
	case "input_unknown":
		switch code {
		case "ERR_ELEMENT_STALE":
			e.status = "unknown"
			e.guidance = "未收到具体输入检查原因。停止输入，先用 gui_snapshot 核对结果及可编辑控件 ref，勿盲目重试。"
			return e
		case "ERR_OUTCOME_UNKNOWN", "ERR_TIMEOUT", "ERR_CANCELLED", "ERR_LOCAL_API", "ERR_NODE_UNREACHABLE":
			e.status = "unknown"
			e.guidance = "按键发送结果不明，可能已部分生效。停止输入，先用 gui_snapshot 核对结果，勿盲目重试。"
			return e
		}
		return err
	case "input_check_failed":
		switch code {
		case "ERR_ELEMENT_STALE", "ERR_UNAVAILABLE", "ERR_LIMIT", "ERR_ENCODING", "ERR_OS_PERMISSION_REQUIRED", "ERR_UIPI_BLOCKED", "ERR_SESSION_UNAVAILABLE", "ERR_DESKTOP_LOCKED", "ERR_HEADLESS_DISPLAY":
			e.guidance = "无法读取或复核输入目标。"
		case "ERR_WINDOW_NOT_FOUND", "ERR_WINDOW_AMBIGUOUS", "ERR_WINDOW_NOT_FOCUSED":
			e.guidance = "无法确认目标窗口或其前台状态。"
		case "ERR_BUSY", "ERR_CANCELLED":
			e.guidance = "输入检查被中止。"
		default:
			return err
		}
	case "input_rejected":
		if code != "ERR_INPUT_FAILED" {
			return err
		}
		e.guidance = "系统未接受按键。"
	default:
		if code != "ERR_ELEMENT_STALE" {
			return err
		}
		switch reason {
		case "focus_ambiguous":
			e.guidance = "检测到多个元素报告聚焦，无法唯一确认输入目标。"
		case "focus_missing":
			e.guidance = "没有元素报告聚焦，无法确认输入目标。"
		case "focus_changed":
			e.guidance = "输入目标已变化或不再聚焦。"
		case "not_writable":
			e.guidance = "控件未启用、只读或不支持可写值。"
		case "ref_stale":
			e.guidance = "指定的 ref 已失效或匹配多个元素。"
		case "window_disabled":
			e.guidance = "窗口已最小化或被禁用。"
		default:
			return err
		}
	}
	e.status = "not_sent"
	e.guidance += "未发送按键。"
	if reason == "focus_ambiguous" || reason == "ref_stale" || reason == "not_writable" || reason == "focus_missing" || reason == "focus_changed" {
		e.guidance += "请用 gui_snapshot 重新获取可编辑控件 ref 并指定它。覆盖可用 set_value 后回读。"
	} else {
		e.guidance += "请停止输入，用 gui_windows 和 gui_snapshot 核对窗口、权限和焦点。"
	}
	return e
}
