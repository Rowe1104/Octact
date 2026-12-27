package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	p "octact/core/internal/protocol"
)

func needsIndicator(op string, a object) bool {
	switch op {
	case "requestServe":
		return a["enabled"] == true
	case "requestInvite", "requestGrant", "requestApprove", "requestResume":
		return true
	case "requestPolicy":
		return a["action"] == "apply"
	}
	return false
}
func (w *Workbench) managePanel(ctx context.Context, op string, a object) (any, error) {
	if needsIndicator(op, a) {
		if w.OutboundOnly {
			return nil, unavailable
		}
		r, e := w.admin(ctx, "workbench", object{})
		if e != nil {
			return nil, e
		}
		s := r["status"].(object)
		if r["mode"] != "desktop" || op != "requestResume" && s["indicator_ready"] != true {
			return nil, unavailable
		}
	}
	closed, cancelled := object{"panel": "closed"}, object{"panel": "cancelled"}
	confirm := func(body string) bool { _, ok := w.Prompt(ctx, "confirm", body); return ok && ctx.Err() == nil }
	input := func(body string) (string, bool) {
		s, ok := w.Prompt(ctx, "input", body)
		return strings.TrimSpace(s), ok && ctx.Err() == nil
	}
	args := object{}
	var verb, review string
	switch op {
	case "requestFingerprint":
		r, e := w.admin(ctx, "identity", object{})
		if e != nil {
			return nil, e
		}
		if _, ok := w.Prompt(ctx, "info", "本机身份 · "+text(r, "name")+"\n"+text(r, "fp")); !ok {
			return cancelled, nil
		}
		return closed, nil
	case "requestUpdate":
		e := w.Update(ctx)
		if e == p.Code("ERR_CANCELLED") {
			return cancelled, nil
		}
		return closed, e
	case "requestResume":
		verb = "resume"
		r, e := w.admin(ctx, "inspect", object{})
		if e != nil {
			return nil, e
		}
		review = fmt.Sprintf("恢复本机服务？不会续接旧会话。\n入站 %v · %s\n策略有效 %v · 审计可写 %v · 残留 %v", r["enabled"], r["listen"], r["policy_valid"], r["audit_ready"], r["residual_count"])
	case "requestServe":
		verb = "serve"
		if a["enabled"] == true {
			addr, ok := input("仅允许私网或回环地址。输入本机监听端点，例如 127.0.0.1:7680")
			if !ok {
				return cancelled, nil
			}
			if !p.ValidPrivateHostPort(addr) {
				return nil, p.ErrParams
			}
			args["listen"] = addr
			review = "允许已授权设备连接本机？\n" + addr
		} else {
			args["off"] = true
			review = "关闭入站并断开连接？"
		}
	case "requestCancelConnect":
		verb = "cancelconnect"
	case "requestInvite":
		verb = "invite"
		if mode := text(a, "mode"); mode != "" {
			args["mode"] = mode
			review = "分享本机 · 局域网\n仅在本机私网地址监听。"
			if mode == "cross" {
				review = "分享本机 · 跨网\n" + crossWarning
			}
			review += "\n邀请限用一次，5 分钟内有效。批准后仅本轮只读。新邀请会结束旧分享。"
			break
		}
		review = "签发一次性入站邀请？有效期 5 分钟，仅授予 readonly。请在私人环境中查看。"
		args["grant"] = []string{"readonly"}
	case "requestPair":
		verb = "pair"
		uri, ok := w.Prompt(ctx, "secret", "输入对端的一次性邀请。请在下一步核对完整指纹。")
		if !ok {
			return cancelled, nil
		}
		uri = strings.TrimSpace(uri)
		t, e := readTicket(uri, time.Now())
		if e != nil {
			return nil, e
		}
		name := "visit-" + opaque(t.pin)[:12]
		if t.mode == "manual" {
			if a["temporary"] == true {
				w.Prompt(ctx, "info", "这是手动配对邀请。请在“我的主机”中连接，配对后需另行放行。")
				return cancelled, nil
			}
			name, ok = input("为出站设备设置别名（小写字母开头，可含数字或短横线）")
			if !ok {
				return cancelled, nil
			}
			if !p.ValidAlias(name) || name == "local" {
				return nil, p.ErrParams
			}
		}
		args = object{"name": name, "uri": uri}
	case "requestApprove", "requestReject", "requestGrant", "requestRevoke", "requestForget", "requestRoute":
		query, filter := "peers", object{"direction": "inbound"}
		switch op {
		case "requestApprove", "requestReject":
			query, filter = "pending", object{}
		case "requestForget", "requestRoute":
			filter["direction"] = "outbound"
		}
		r, e := w.admin(ctx, query, filter)
		if e != nil {
			return nil, e
		}
		for _, n := range rows(r, "items") {
			fp, name := text(n, "fp"), text(n, "name")
			switch op {
			case "requestApprove", "requestReject":
				if n["id"] != a["id"] {
					continue
				}
				verb, args["id"] = "reject", a["id"]
				if op == "requestApprove" {
					verb, args["fp"] = "approve", fp
				}
			case "requestGrant", "requestRevoke":
				if opaque(fp) != a["id"] || n["generation"] != a["generation"] {
					continue
				}
				verb, args["fp"], args["generation"] = "revoke", fp, a["generation"]
				if op == "requestGrant" {
					verb, args["generation"], args["scopes"] = "grant", a["generation"], a["scopes"]
				}
			case "requestForget", "requestRoute":
				if a["target"] != name {
					continue
				}
				verb, args["name"], args["fp"] = "forget", name, fp
				if op == "requestRoute" {
					verb, args["fp"], args["enabled"] = "route", fp, a["enabled"]
				}
			}
			label := map[string]string{"forget": "忘记出站设备", "route": "修改出站放行", "approve": "批准入站", "reject": "拒绝入站", "grant": "修改入站权限", "revoke": "撤销全部入站权限"}[verb]
			review = fmt.Sprintf("%s？\n%s\n%s\n当前范围 %v", label, name, fp, n["scopes"])
			if query == "pending" {
				review += "\n有效期至 " + text(n, "expires_at")
				if verb == "approve" {
					me, err := w.admin(ctx, "identity", object{})
					if err != nil {
						return nil, err
					}
					review += "\n本机 " + text(me, "fp") + "\n请通过独立渠道核对双方完整指纹，确认一致后再批准。"
				}
			}
			if verb == "grant" {
				review += fmt.Sprintf("\n变更为 %v", a["scopes"])
			}
			if verb == "route" {
				review += fmt.Sprintf("\n允许连接 %v", a["enabled"])
			}
			break
		}
		if verb == "" {
			return nil, conflict
		}
	case "requestPolicy":
		verb, args = "policy", a
		review = "检查本机策略文件？\n" + w.path("policy.yaml")
		if a["action"] == "apply" {
			review = "重新读取策略并断开当前连接？无效配置会闭锁。\n" + w.path("policy.yaml")
		}
	case "readAudit":
		path, ok := input("将脱敏审计导出到允许写入目录。输入新文件的绝对路径。")
		if !ok {
			return cancelled, nil
		}
		verb, args = "audit", a
		args["action"], args["export"] = "search", path
		review = fmt.Sprintf("导出脱敏审计？\n%s — %s\n%s", a["from"], a["to"], path)
	default:
		return nil, p.ErrMethod
	}
	if op == "requestRoute" && a["enabled"] == true {
		review = ""
	} // daemon performs the native outbound review
	if review != "" && !confirm(review) {
		if op == "requestApprove" && ctx.Err() == nil {
			if _, err := w.admin(ctx, "reject", object{"id": args["id"]}); err != nil {
				return nil, err
			}
		}
		return cancelled, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	_, e := w.admin(ctx, verb, args)
	if e == nil && verb == "policy" {
		w.Prompt(ctx, "info", "策略校验通过 · "+text(a, "action"))
	}
	if e == nil && verb == "pair" {
		closed["target"] = args["name"]
	}
	return closed, e
}
