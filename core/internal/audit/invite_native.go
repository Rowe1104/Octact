//go:build octact_native

package audit

func init() {
	summaries["invite_transport"] = "只读邀请传输异常"
	summaries["invite_issue"] = "签发只读状态邀请"
	summaries["invite_redeem"] = "兑换只读状态邀请"
	summaries["invite_recover"] = "回查只读状态授权"
	summaries["invite_status"] = "经邀请授权读取状态"
	summaries["invite_revoke"] = "撤销签发的只读状态授权"
	summaries["invite_forget"] = "移除本机只读状态记录"
}
