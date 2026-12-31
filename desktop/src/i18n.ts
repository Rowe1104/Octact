import { feedbackEnUS, feedbackZhCN } from "./feedback-i18n.ts";

export type LocalePreference = "system" | "zh-CN" | "en-US";
export type Locale = "zh-CN" | "en-US";

export const LOCALE_STORAGE_KEY = "octact.locale";
export const LOCALE_PREFERENCES = ["system", "zh-CN", "en-US"] as const;

export type NavigatorLike = {
  languages?: readonly string[];
  language?: string;
};

export type StorageLike = {
  getItem: (key: string) => string | null;
  setItem: (key: string, value: string) => void;
};

const zhCN = {
  "page.hosts": "主机",
  "page.mcp": "连接 AI",
  "connect.assist": "让 AI 帮我配置",
  "connect.assistHint": "将提示词粘贴到 AI 对话中，确认后发送。",
  "connect.preview": "预览",
  "connect.previewTitle": "提示词预览",
  "connect.copy": "复制提示词",
  "connect.copyHint":
    "包含本机路径。复制后请检查内容，发送给可信的 AI 客户端。",
  "connect.manual": "在 Octact 中配置",
  "connect.manualHint": "选择客户端，配置 MCP 和内置 Skills。",
  "connect.batch": "批量配置 ({count})",
  "connect.refreshing": "正在检测客户端…",
  "connect.working": "正在处理 {name} ({index}/{count})…",
  "connect.configured": "已配置",
  "connect.missing": "未配置",
  "connect.issue": "配置异常",
  "connect.absent": "未检测到",
  "connect.skillsMissing": "Skills 未完整安装",
  "connect.manage": "管理",
  "connect.apply": "一键配置",
  "connect.add": "补装 Skills",
  "connect.update": "更新 Skills",
  "connect.reconfigure": "重新配置",
  "connect.remove": "移除配置",
  "connect.repair": "尝试修复",
  "connect.others": "其他客户端 ({count})",
  "connect.advanced": "高级配置",
  "connect.shortAdvanced": "高级配置",
  "connect.merge": "将 {name} 的 {format} 片段合并到",
  "connect.fixFirst": "请先解决 {name} 的配置问题，再将 {format} 片段合并到",
  "connect.advancedHint":
    "保留其他服务和自定义设置。手动保存后重载客户端，再刷新核对。复制不会修改配置。",
  "connect.localOnly": "仅显示本机配置，重载后生效。未检查客户端是否在线。",
  "connect.service": "MCP 服务",
  "connect.installed": "已安装 ({count} 项)",
  "connect.notComplete": "未完整安装",
  "connect.check": "{name} 配置检查",
  "connect.safe": "无法自动修复，已保留原文件",
  "connect.details": "技术详情",
  "connect.code": "错误码",
  "connect.line": "解析位置",
  "connect.atLine": "第 {line} 行",
  "connect.diagnosis": "检测结果",
  "connect.source": "配置文件未改动。共享技能目录未改动。",
  "connect.checking": "已提交，等待读回",
  "connect.recheck": "重新检查",
  "connect.previewLink": "预览提示词",
  "connect.badConfig":
    "检查文件格式、重复键和 MCP 字段。请先备份并手动修正，再重新检查。",
  "connect.conflict":
    "已有同名条目与当前实例不匹配。请核对命令、参数及启用状态，保留其他服务。",
  "connect.unreadable": "检查文件权限、路径和大小，然后重新检查。",
  "connect.verified": "未发现原配置问题。请核对下方最新状态。",
  "connect.removeHint":
    "仅移除本实例的 Octact 条目和未修改的内置 Skills，保留其他 MCP 服务和自定义文件。",
  "connect.done": "{name} · 已配置",
  "connect.uncertain": "未能确认结果，请刷新核对后再操作。",
  "connect.failedWrite": "请检查路径、写入权限及同名 Skills 的本地修改。",
  "connect.stopped": "结果不明，已停止后续操作。刷新后核对配置。",
  "connect.old": "读取失败，下方为上次检测结果。",
  "page.audit": "审计日志",
  "page.settings": "设置",

  "nav.inboundBadge": "被连接",
  "nav.inboundLabelOne": "已被 {count} 台设备连接",
  "nav.inboundLabelMany": "已被 {count} 台设备连接",
  "nav.updateAvailable": "发现新版本",
  "nav.switchDark": "切换深色",
  "nav.switchLight": "切换浅色",

  "window.minimize": "最小化",
  "window.maximize": "最大化",
  "window.restore": "还原",
  "window.close": "关闭窗口",

  "common.refresh": "刷新",
  "common.close": "关闭",
  "common.dismiss": "关闭提示",
  "common.cancel": "取消",
  "common.save": "保存更改",
  "common.copy": "复制",
  "common.copying": "复制中",
  "common.copied": "已复制",
  "common.clipboardManualTitle": "剪贴板不可用，请手动复制",
  "common.local": "本机",
  "common.unknown": "未知",

  "error.ERR_AUTH": "访问密钥无效",
  "error.ERR_INVALID_PARAMS": "请检查输入",
  "error.ERR_INVALID_CONFIG": "配置无效或名称重复",
  "error.ERR_NODE_UNREACHABLE": "无法连接主机",
  "error.ERR_TIMEOUT": "请求超时，请刷新确认结果",
  "error.ERR_UNAVAILABLE": "服务不可用",
  "error.ERR_AUTOSTART": "无法更改开机自启动，请检查系统权限",
  "error.ERR_PREFERENCES": "无法保存桌面偏好设置",
  "error.ERR_UPDATE_OPEN": "无法打开系统浏览器或文件管理器",

  "transport.lan": "LAN",
  "transport.quic": "QUIC 直连",
  "transport.easytier": "EasyTier",
  "transport.easytier-p2p": "EasyTier P2P",
  "transport.easytier-relay": "EasyTier 中继",

  "action.host_status": "状态探测",
  "action.exec": "执行命令",
  "action.fs_transfer": "文件传输",
  "action.tunnel_open": "建立隧道",
  "action.direct": "协商直连",
  "action.fs_list": "列出目录",
  "action.fs_read": "读取文件",
  "action.fs_write": "写入文件",
  "action.log_tail": "读取日志",
  "action.process_list": "查看进程",
  "action.process_start": "启动进程",
  "action.process_kill": "结束进程",
  "action.pty_open": "打开终端",
  "action.pty_io": "终端交互",
  "action.pty_close": "关闭终端",
  "action.gui_windows": "查看窗口",
  "action.gui_capture": "截取屏幕",
  "action.gui_snapshot": "桌面快照",
  "action.gui_act": "桌面操作",
  "action.other": "其他请求",

  "duration.hoursMinutes": "{hours} 小时 {minutes} 分",
  "duration.minutesSeconds": "{minutes} 分 {seconds} 秒",
  "duration.seconds": "{seconds} 秒",

  "hosts.inboundTitle": "当前入站连接",
  "hosts.unknownPeer": "未知设备",
  "hosts.activeTunnels": "隧道 {count}",
  "hosts.activeTransfers": "传输 {count}",
  "hosts.connectedFor": "已连 {duration}",
  "hosts.viewInboundLog": "查看入站日志",
  "hosts.refreshProbe": "刷新探测",
  "hosts.addHost": "添加主机",
  "hosts.restartRequired": "监听地址已更新，重启 Octact 后生效",
  "hosts.localRunning": "本机服务运行中",
  "hosts.localUnavailable": "本机服务不可用",
  "hosts.localConnecting": "正在连接本机",
  "hosts.inboundNone": "暂无设备连入",
  "hosts.meshOff": "已关闭",
  "hosts.meshOnline": "在线",
  "hosts.meshReconnecting": "重连中",
  "hosts.copyConnectionCode": "复制本机连接码",
  "hosts.resetKey": "重置连接密钥",
  "hosts.remoteHeading": "远程主机",
  "hosts.probing": "正在探测…",
  "hosts.updatedAt": "更新于 {time} · 每 30 秒刷新",
  "hosts.searchLabel": "搜索主机",
  "hosts.searchPlaceholder": "搜索主机别名",
  "hosts.statusLabel": "状态",
  "hosts.statusAll": "全部状态",
  "hosts.statusOnline": "在线",
  "hosts.statusOffline": "离线",
  "hosts.unverified": "待核实",
  "hosts.previousProbe": "上次请求结束后可重新测速",
  "hosts.localBusy": "本机繁忙，请重试 · ERR_BUSY",
  "hosts.listObservation": "显示列表结果，本次测速未完成",
  "hosts.localFailure": "本机接口异常，请重试 · ERR_LOCAL_API",
  "hosts.platformLabel": "平台",
  "hosts.platformAll": "全部平台",
  "hosts.emptyFiltered": "没有匹配的主机",
  "hosts.emptyProbing": "正在探测主机…",
  "hosts.emptyNoData": "暂无主机数据",
  "hosts.emptyTitle": "连接第一台远程主机",
  "hosts.emptyStep1": "① 在另一台设备打开 Octact，复制本机连接码",
  "hosts.emptyStep2": "② 点击「添加主机」，粘贴连接码并确认",
  "hosts.addFirstHost": "添加第一台主机",
  "hosts.configureMesh": "设置同密钥组网",
  "hosts.reasonAuth": "密钥失效",
  "hosts.reasonUnreachable": "不可达",
  "hosts.reasonTimeout": "超时",
  "hosts.reasonFailed": "连接失败",
  "hosts.cardAria": "主机详情 {alias}",
  "hosts.osUnknown": "系统未知",
  "hosts.headless": "无头",
  "hosts.desktop": "桌面",
  "hosts.detailVersion": "主机版本",
  "hosts.detailLocalVersion": " · 本机 {version}",
  "hosts.detailPlatform": "系统架构",
  "hosts.detailShell": "默认 Shell",
  "hosts.detailDisplay": "图形会话",
  "hosts.detailCpu": "处理器",
  "hosts.detailCpuCores": "{count} 核",
  "hosts.detailLanAddr": "LAN 地址",
  "hosts.detailMeshIp": "Mesh IP",
  "hosts.detailFingerprint": "节点指纹",
  "hosts.memory": "内存",
  "hosts.disk": "磁盘",
  "hosts.testConnection": "测试连通",
  "hosts.testSuccess": "测试成功 · {ms} ms",
  "hosts.rename": "修改别名",
  "hosts.updateCode": "更新连接码",
  "hosts.removeHost": "移除主机",
  "hosts.aliasUpdated": "已更新别名",
  "hosts.codeUpdated": "已更新连接码",
  "hosts.aliasLabel": "主机别名",
  "hosts.aliasOptional": "可选",
  "hosts.aliasPlaceholder": "留空自动使用远端名称",
  "hosts.codeInvalid": "连接码格式有误，请粘贴完整的 v2 连接码",
  "hosts.codeMismatch": "指纹不匹配，请核对目标主机",
  "hosts.codeLabel": "连接码",
  "hosts.codePaste": "从剪贴板粘贴",
  "hosts.codeClipboardError": "无法读取剪贴板，请手动粘贴",
  "hosts.codePreviewMesh": "含跨网配置",
  "hosts.codePreviewLan": "仅局域网",
  "hosts.dialogAddTitle": "添加主机",
  "hosts.dialogResetTitle": "重置连接密钥",
  "hosts.dialogDeleteTitle": "删除主机",
  "hosts.hostAdded": "已添加 {alias}",
  "hosts.keyResetDone": "已重置密钥，请重新复制连接码",
  "hosts.hostDeleted": "已删除 {alias}",
  "hosts.tabCode": "粘贴连接码",
  "hosts.tabManual": "手动地址",
  "hosts.addressLabel": "地址",
  "hosts.tokenLabel": "访问密钥",
  "hosts.showToken": "显示访问密钥",
  "hosts.hideToken": "隐藏访问密钥",
  "hosts.resetConfirmBody": "现有连接将断开，旧连接码和密钥将失效。",
  "hosts.deleteConfirmBody":
    "从主机列表中移除 {alias}？仅清除本机保存的记录，不影响目标主机运行。",
  "hosts.confirmAdd": "添加",
  "hosts.confirmReset": "确认重置",
  "hosts.confirmDelete": "确认删除",
  "hosts.scopeLan": "LAN",
  "hosts.scopeWan": "WAN",
  "hosts.scopeUnknown": "未知",
  "hosts.scopeTitle": "网络范围：{value}",
  "hosts.protocolQuic": "QUIC",
  "hosts.protocolTcp": "TCP",
  "hosts.protocolTitle": "传输协议：{value}",
  "hosts.routeTitle": "连接路径：{value}",
  "hosts.latencyTitle": "往返延迟：{ms} ms",
  "hosts.latencyUnavailable": "延迟暂缺",
  "hosts.quickTest": "快捷测速",
  "hosts.quickTestRetry": "重试测速",
  "hosts.quickTestAria": "快捷测速 {alias}",
  "hosts.quickTestRetryAria": "重试测速 {alias}",
  "hosts.quickTestBusyAria": "正在测速 {alias}",
  "hosts.testing": "测速中…",
  "hosts.testSuccessNoLatency": "测试成功 · 延迟暂缺",

  "integration.redetect": "重新检测",
  "integration.mcpOptionalNote":
    "一键配置默认包含 MCP 和 Skills。仅使用标准 stdio MCP 时，在「高级配置」复制适合客户端的 JSON 或 TOML 配置。Skills 是控制端的可选指南。",
  "integration.skillsOptional": "Skills 可选",
  "integration.skillsWrittenOne": "{name} · 写入 {count} 个技能",
  "integration.skillsWrittenMany": "{name} · 写入 {count} 个技能",
  "integration.removed": "{name} · 已移除",
  "integration.backup": " · 备份 {path}",
  "integration.failed": "{name} · 失败 {error}",
  "integration.reloadHint": "请重载客户端使已写入的配置生效。",
  "integration.noClients": "当前版本未提供客户端检测信息",
  "integration.copyPaths": "复制路径",
  "integration.sharedSkillsDir": "共享技能目录",
  "integration.actionAddSkills": "选装 Skills",
  "integration.notDetectedHint": "未检测到客户端，可手动配置。",
  "integration.configPath": "配置路径",
  "integration.copyConfigPath": "复制配置路径",
  "integration.copySkillsDir": "复制技能目录",
  "integration.removeModalTitle": "移除接入",
  "integration.removeModalBody": "移除 {name} 中的 Octact MCP 配置与 Skills？",
  "integration.removeModalShared":
    "共享技能目录受保护。若另一客户端仍接入 Octact MCP，将保留其中的技能。",
  "integration.confirmRemove": "确认移除",
  "integration.quickStdio": "标准输入输出 · stdio",
  "integration.tabJson": "MCP JSON",
  "integration.tabToml": "MCP TOML",
  "integration.copySnippet": "复制 {label}",
  "integration.loadingPrompt": "正在读取安装提示词…",
  "integration.snippetUnavailable": "当前版本未提供此配置",
  "integration.tabTools": "MCP Tools · {count}",
  "integration.tabResourcesPrompts": "Resources & Prompts",
  "integration.tabSkills": "内置 Skills",
  "integration.probeHosts": "试调 hosts_list",
  "integration.noDescription": "暂无说明",
  "integration.copyToolName": "复制工具名",
  "integration.copyUri": "复制 URI",
  "integration.noSkills": "暂无内置 Skills",
  "integration.noResources": "暂无资源或提示词",
  "integration.previewOverview": "概览",
  "integration.previewRawJson": "原始 JSON",
  "integration.copyJson": "复制 JSON",
  "integration.copyMarkdown": "复制原文",

  "tools.hosts": "主机",
  "tools.command": "命令",
  "tools.files": "文件",
  "tools.logs": "日志",
  "tools.process": "进程",
  "tools.terminal": "终端",
  "tools.tunnels": "转发",
  "tools.desktop": "桌面",
  "tools.audit": "审计",
  "tools.other": "其他",

  "audit.dirLocal": "本机",
  "audit.dirInbound": "入站",
  "audit.dirOutbound": "出站",
  "audit.periodFilter": "时间范围",
  "audit.period1h": "1 小时",
  "audit.period24h": "24 小时",
  "audit.period7d": "7 天",
  "audit.periodAll": "全部",
  "audit.onlyFailures": "仅看失败",
  "audit.hideProbes": "隐藏探测",
  "audit.querying": "查询中",
  "audit.matchCountOne": "匹配 {count} 条",
  "audit.matchCountMany": "匹配 {count} 条",
  "audit.hostFilter": "主机",
  "audit.allHosts": "全部主机",
  "audit.directionFilter": "方向",
  "audit.allDirections": "全部方向",
  "audit.keywordFilter": "关键词",
  "audit.keywordPlaceholder": "搜索动作、摘要或错误码",
  "audit.refresh": "刷新日志",
  "audit.export": "导出 {format}",
  "audit.savedTo": "已保存至 {path}",
  "audit.copyPath": "复制文件路径",
  "audit.colTime": "本地时间",
  "audit.colDirection": "方向",
  "audit.colRoute": "来源 → 目标",
  "audit.colAction": "动作",
  "audit.colSummary": "摘要",
  "audit.colDuration": "耗时",
  "audit.colStatus": "状态",
  "audit.removedHost": "已移除 · {id}",
  "audit.statusOk": "成功",
  "audit.statusFailed": "失败",
  "audit.loadingEmpty": "正在查询…",
  "audit.noRecords": "暂无记录",
  "audit.limitNotice": "仅显示和导出最近 2,000 条记录",
  "audit.viewSummary": "查看摘要",
  "audit.viewRawJson": "查看原始 JSON",
  "audit.detailTime": "本地时间",
  "audit.detailDuration": "耗时",
  "audit.detailRoute": "来源与目标",
  "audit.detailFingerprint": "节点指纹",
  "audit.detailAction": "操作",
  "audit.detailResult": "结果",

  "settings.generalHeading": "常规与外观",
  "settings.themeLabel": "外观主题",
  "settings.themeSystem": "跟随系统",
  "settings.themeDark": "深色",
  "settings.themeLight": "浅色",
  "settings.languageLabel": "语言",
  "settings.languageSystem": "跟随系统",
  "settings.languageZhCN": "简体中文",
  "settings.languageEnUS": "English",
  "settings.closeLabel": "关闭窗口行为",
  "settings.closeTray": "最小化到系统托盘",
  "settings.closeExit": "直接退出 Octact",
  "settings.startup": "开机自启动",
  "settings.startupHint": "登录后启动。已选择托盘且托盘可用时在后台运行。",
  "settings.autoCheck": "自动检查更新",
  "settings.autoCheckHint": "每天检查一次正式版。下载和安装前会征求你的同意。",
  "settings.readFailed": "无法确认设置，请重新读取。",
  "settings.preferencesWriteFailed":
    "偏好保存失败，已暂停自动检查和提示。请检查写入权限和磁盘空间后重新读取。",
  "settings.preferencesDamaged":
    "无法读取桌面偏好，已暂停自动检查和提示。修复文件后请重新读取。",
  "settings.saveFailed": "未能确认更改，请核对当前设置。",
  "settings.unsupported": "当前环境不支持开机自启动。",
  "settings.denied": "没有更改开机自启动的权限。",
  "settings.unknown": "无法确认系统自启动状态。",
  "settings.about": "关于 Octact",
  "settings.starInvite":
    "如果 Octact 帮到了你，欢迎在 GitHub 上点亮一颗 Star。",
  "settings.star": "Star on GitHub",
  "settings.visitGitHub": "前往 GitHub",
  "settings.neverRemind": "不再提醒",
  "settings.copyLink": "复制链接",
  "settings.optIn": "开启自动检查更新？",
  "settings.enable": "开启",
  "settings.keepManual": "保持手动检查",
  "settings.noTrayNote": "当前桌面环境未检测到系统托盘，关闭窗口将直接退出",
  "settings.localAlias": "本机别名",
  "settings.listenAddr": "监听地址与端口",
  "settings.restartTag": "重启生效",
  "settings.meshHeading": "跨网组网（EasyTier）",
  "settings.meshSwitchAria": "EasyTier 跨网",
  "settings.virtualIp": "虚拟 IP",
  "settings.saveToEnable": "保存后启用",
  "settings.saveToDisable": "保存后关闭",
  "settings.networkName": "网络名称",
  "settings.networkSecret": "同网密钥",
  "settings.secretPlaceholder": "已设置，留空保留原密钥",
  "settings.showSecret": "显示同网密钥",
  "settings.hideSecret": "隐藏同网密钥",
  "settings.generateKey": "生成新随机密钥",
  "settings.copyCredentials": "复制组网凭据",
  "settings.copyCredentialsDraft": "复制当前草稿，保存后生效",
  "settings.copyCredentialsTrusted": "请仅通过可信渠道分享",
  "settings.credentialsText": "网络名称 {network}\n同网密钥 {secret}",
  "settings.customRelays": "自定义中继",
  "settings.relaysPlaceholder":
    "例如 tcp://host:11010，支持 tcp/udp/wss/wg，每行一个",
  "settings.restoreRelays": "恢复默认公共节点",
  "settings.invalidAlias": "本机别名无效",
  "settings.invalidListen": "监听地址须为 IP:端口，如 0.0.0.0:7680",
  "settings.invalidNetwork": "网络名称无效",
  "settings.invalidSecret": "同网密钥无效",
  "settings.dirty": "有未保存的更改",
  "settings.synced": "设置已同步",
  "settings.preferencesUnsaved": "桌面偏好尚未保存",
  "settings.discard": "撤销更改",
  "settings.save": "保存设置",

  "validation.relayLineInvalid":
    "第 {line} 行中继地址无效，请使用 协议://主机:端口",
  "validation.relayTooMany": "最多填写 32 个中继地址",

  "update.heading": "版本与在线更新",
  "update.stateIdle": "仅检查正式版",
  "update.now": "立即更新",
  "update.later": "稍后再说",
  "update.snooze": "24 小时后再提醒",
  "update.summaryFallback": "查看发布说明，了解本次更新的内容。",
  "update.notes": "发布说明",
  "update.restartLater": "稍后重启",
  "update.deferred": "准备好后，可随时在这里安装并重启 Octact。",
  "update.confirmBody": "安装更新会关闭并重新启动 Octact。现在继续吗？",
  "update.tasksBusy":
    "有任务正在进行。确认后将等待空闲再安装并重启，等待期间可以取消。",
  "update.tasksUnknown": "暂时无法确认任务状态，已暂停安装。",
  "update.stateChecking": "正在检查更新…",
  "update.stateUpToDate": "已是最新版本",
  "update.stateAhead": "当前版本高于最新正式版 {latest}",
  "update.stateAvailable": "发现新版本 {latest}",
  "update.stateDownloading": "正在下载 {latest}",
  "update.stateReady": "安装包已就绪并通过 SHA-256 校验",
  "update.stateReadyDeb": ".deb 安装包已就绪并通过 SHA-256 校验",
  "update.stateWaiting": "正在等待任务结束或隧道关闭，空闲后会自动安装。",
  "update.cancelWait": "取消等待",
  "update.err.ERR_UPDATE_PEERS": "有新的入站设备，请重新确认后安装。",
  "update.stateInstalling": "正在启动安装程序并重启 Octact…",
  "update.check": "检查更新",
  "update.retry": "重试",
  "update.recheck": "重新检查",
  "update.sizePending": "下载时获取大小",
  "update.releaseNotes": "更新日志",
  "update.immutablePrefixReady": "已通过 SHA-256 校验；",
  "update.immutablePrefixAvailable": "下载完成后将校验 SHA-256。",
  "update.immutableWarning":
    "因 GitHub 接口限流，本次未能复核发布不可变（immutable）标志",
  "update.resetTime": "预计重置时间 · {time}",
  "update.progressAria": "下载进度",
  "update.unknownTotal": "总量未知",
  "update.aptHint": "在安装包所在目录运行以下命令",
  "update.download": "下载更新",
  "update.openRelease": "查看发布页",
  "update.cancelDownload": "取消下载",
  "update.copyCommand": "复制安装命令",
  "update.installRestart": "立即安装并重启",
  "update.openDir": "打开所在目录",
  "update.confirmTitle": "确认安装更新",
  "update.confirmBodyOne":
    "当前有 {count} 台设备连接本机。升级将暂时断开连接，安装完成后自动重启 Octact。",
  "update.confirmBodyMany":
    "当前有 {count} 台设备连接本机。升级将暂时断开连接，安装完成后自动重启 Octact。",
  "update.confirmInstall": "确认安装并重启",
  "update.err.ERR_LIMIT": "GitHub 请求已达限额，请稍后重试。",
  "update.err.ERR_UPDATE_PROXY": "无法连接代理。请检查系统代理或 VPN 设置。",
  "update.err.ERR_UNAVAILABLE": "无法连接 GitHub，请检查网络或代理设置。",
  "update.err.ERR_TIMEOUT": "访问 GitHub 超时，请稍后重试。",
  "update.err.ERR_UPDATE_HASH":
    "安装包大小或 SHA-256 校验失败。请勿安装此文件。",
  "update.err.ERR_UPDATE_INVALID": "发布来源、版本或校验清单无效，已停止更新。",
  "update.err.ERR_UPDATE_DISK": "无法读写安装包，请检查磁盘空间和目录权限。",
  "update.err.ERR_UPDATE_LAUNCH": "安装程序未启动，Octact 将继续运行。",
  "update.err.ERR_UPDATE_NOT_FOUND": "未找到可用的正式版或对应的安装包。",
  "update.err.ERR_CANCELLED": "已取消下载。",
  "update.err.ERR_UPDATE_OPEN": "无法打开系统文件管理器或浏览器。",
  "update.err.fallback": "更新失败 · {code}",
  "update.err.unknown": "未知错误",
  ...feedbackZhCN,
} as const;

export type MessageKey = keyof typeof zhCN;

const enUS: Record<MessageKey, string> = {
  "page.hosts": "Hosts",
  "page.mcp": "Connect AI",
  "connect.assist": "Let AI configure it",
  "connect.assistHint": "Copy the prompt and paste it into your AI chat.",
  "connect.preview": "Preview",
  "connect.previewTitle": "Prompt preview",
  "connect.copy": "Copy prompt",
  "connect.copyHint":
    "Includes local paths. Review before sending to a trusted AI client.",
  "connect.manual": "Configure in Octact",
  "connect.manualHint": "Choose a client to set up MCP and built-in Skills.",
  "connect.batch": "Batch setup ({count})",
  "connect.refreshing": "Checking clients…",
  "connect.working": "Processing {name} ({index}/{count})…",
  "connect.configured": "Configured",
  "connect.missing": "Not configured",
  "connect.issue": "Config issue",
  "connect.absent": "Not detected",
  "connect.skillsMissing": "Skills incomplete",
  "connect.manage": "Manage",
  "connect.apply": "Configure",
  "connect.add": "Add Skills",
  "connect.update": "Update Skills",
  "connect.reconfigure": "Reconfigure",
  "connect.remove": "Remove setup",
  "connect.repair": "Try repair",
  "connect.others": "Other clients ({count})",
  "connect.advanced": "Advanced configuration",
  "connect.shortAdvanced": "Advanced",
  "connect.merge": "Merge the {format} snippet for {name} into",
  "connect.fixFirst":
    "Resolve the {name} issue before merging the {format} snippet into",
  "connect.advancedHint":
    "Keep other servers and custom settings. After saving, reload the client and refresh to verify. Copying makes no changes.",
  "connect.localOnly":
    "Local configuration only. Reload to apply. Client connectivity has not been checked.",
  "connect.service": "MCP server",
  "connect.installed": "Installed ({count})",
  "connect.notComplete": "Incomplete",
  "connect.check": "Check {name} setup",
  "connect.safe": "Automatic repair unavailable. Original file preserved.",
  "connect.details": "Technical details",
  "connect.code": "Error code",
  "connect.line": "Location",
  "connect.atLine": "Line {line}",
  "connect.diagnosis": "Diagnostic",
  "connect.source": "Configuration and shared guides unchanged.",
  "connect.checking": "Submitted, awaiting verification",
  "connect.recheck": "Check again",
  "connect.previewLink": "Preview prompt",
  "connect.badConfig":
    "Check syntax, duplicate keys and MCP fields. Back up the file and correct it before checking again.",
  "connect.conflict":
    "An existing octact entry conflicts with this instance. Check the command, arguments and enabled state. Keep other services intact.",
  "connect.unreadable":
    "Check file permissions, paths and size, then check again.",
  "connect.verified":
    "The previous issue was not detected. Review the current status below.",
  "connect.removeHint":
    "Only this instance’s Octact entry and unmodified built-in Skills are removed. Other servers and custom files are kept.",
  "connect.done": "{name} · Configured",
  "connect.uncertain":
    "Result unconfirmed. Refresh and verify before trying again.",
  "connect.failedWrite":
    "Check paths, write permissions and local edits to Skills.",
  "connect.stopped":
    "Result unknown. Further changes stopped. Refresh and verify the configuration.",
  "connect.old": "Read failed. Showing previous results.",
  "page.audit": "Audit",
  "page.settings": "Settings",

  "nav.inboundBadge": "Live",
  "nav.inboundLabelOne": "{count} peer connected",
  "nav.inboundLabelMany": "{count} peers connected",
  "nav.updateAvailable": "Update available",
  "nav.switchDark": "Switch to dark theme",
  "nav.switchLight": "Switch to light theme",

  "window.minimize": "Minimize",
  "window.maximize": "Maximize",
  "window.restore": "Restore",
  "window.close": "Close window",

  "common.refresh": "Refresh",
  "common.close": "Close",
  "common.dismiss": "Dismiss",
  "common.cancel": "Cancel",
  "common.save": "Save",
  "common.copy": "Copy",
  "common.copying": "Copying",
  "common.copied": "Copied",
  "common.clipboardManualTitle": "Clipboard unavailable — copy manually",
  "common.local": "Local",
  "common.unknown": "Unknown",

  "error.ERR_AUTH": "Invalid access key",
  "error.ERR_INVALID_PARAMS": "Check your input",
  "error.ERR_INVALID_CONFIG": "Invalid configuration or duplicate name",
  "error.ERR_NODE_UNREACHABLE": "Host unreachable",
  "error.ERR_TIMEOUT": "Request timed out; refresh to verify",
  "error.ERR_UNAVAILABLE": "Service unavailable",
  "error.ERR_AUTOSTART":
    "Could not change startup settings. Check system permissions",
  "error.ERR_PREFERENCES": "Could not save desktop preferences",
  "error.ERR_UPDATE_OPEN": "Could not open the system browser or file manager",

  "transport.lan": "LAN",
  "transport.quic": "QUIC Direct",
  "transport.easytier": "EasyTier",
  "transport.easytier-p2p": "EasyTier P2P",
  "transport.easytier-relay": "EasyTier Relay",

  "action.host_status": "Status probe",
  "action.exec": "Run command",
  "action.fs_transfer": "File transfer",
  "action.tunnel_open": "Open tunnel",
  "action.direct": "Direct negotiate",
  "action.fs_list": "List directory",
  "action.fs_read": "Read file",
  "action.fs_write": "Write file",
  "action.log_tail": "Tail log",
  "action.process_list": "List processes",
  "action.process_start": "Start process",
  "action.process_kill": "Stop process",
  "action.pty_open": "Open terminal",
  "action.pty_io": "Terminal I/O",
  "action.pty_close": "Close terminal",
  "action.gui_windows": "List windows",
  "action.gui_capture": "Capture screen",
  "action.gui_snapshot": "Desktop snapshot",
  "action.gui_act": "Desktop action",
  "action.other": "Other request",

  "duration.hoursMinutes": "{hours}h {minutes}m",
  "duration.minutesSeconds": "{minutes}m {seconds}s",
  "duration.seconds": "{seconds}s",

  "hosts.inboundTitle": "Inbound Connections",
  "hosts.unknownPeer": "Unknown peer",
  "hosts.activeTunnels": "Tunnels {count}",
  "hosts.activeTransfers": "Transfers {count}",
  "hosts.connectedFor": "Connected {duration}",
  "hosts.viewInboundLog": "Inbound log",
  "hosts.refreshProbe": "Refresh status",
  "hosts.addHost": "Add host",
  "hosts.restartRequired": "Listen address updated. Restart Octact to apply.",
  "hosts.localRunning": "Local service running",
  "hosts.localUnavailable": "Local service unavailable",
  "hosts.localConnecting": "Connecting to local node",
  "hosts.inboundNone": "No inbound peers",
  "hosts.meshOff": "Off",
  "hosts.meshOnline": "Online",
  "hosts.meshReconnecting": "Reconnecting",
  "hosts.copyConnectionCode": "Copy connection code",
  "hosts.resetKey": "Reset access key",
  "hosts.remoteHeading": "Remote Hosts",
  "hosts.probing": "Probing…",
  "hosts.updatedAt": "Updated {time} · refreshes every 30s",
  "hosts.searchLabel": "Search hosts",
  "hosts.searchPlaceholder": "Filter by alias",
  "hosts.statusLabel": "Status",
  "hosts.statusAll": "All statuses",
  "hosts.statusOnline": "Online",
  "hosts.statusOffline": "Offline",
  "hosts.unverified": "Unverified",
  "hosts.previousProbe": "Test again when the previous request finishes",
  "hosts.localBusy": "Local service busy. Retry the test · ERR_BUSY",
  "hosts.listObservation": "Showing list results. Test incomplete",
  "hosts.localFailure": "Local API error. Retry the test · ERR_LOCAL_API",
  "hosts.platformLabel": "Platform",
  "hosts.platformAll": "All platforms",
  "hosts.emptyFiltered": "No matching hosts",
  "hosts.emptyProbing": "Probing hosts…",
  "hosts.emptyNoData": "No host data",
  "hosts.emptyTitle": "Connect your first remote host",
  "hosts.emptyStep1":
    "1. Open Octact on another machine and copy its connection code",
  "hosts.emptyStep2": "2. Click Add host, paste the code, and confirm",
  "hosts.addFirstHost": "Add first host",
  "hosts.configureMesh": "Configure mesh",
  "hosts.reasonAuth": "Auth failed",
  "hosts.reasonUnreachable": "Unreachable",
  "hosts.reasonTimeout": "Timed out",
  "hosts.reasonFailed": "Connection failed",
  "hosts.cardAria": "Host details {alias}",
  "hosts.osUnknown": "Unknown OS",
  "hosts.headless": "Headless",
  "hosts.desktop": "Desktop",
  "hosts.detailVersion": "Version",
  "hosts.detailLocalVersion": " · local {version}",
  "hosts.detailPlatform": "Platform",
  "hosts.detailShell": "Default shell",
  "hosts.detailDisplay": "Display",
  "hosts.detailCpu": "CPU",
  "hosts.detailCpuCores": "{count} cores",
  "hosts.detailLanAddr": "LAN address",
  "hosts.detailMeshIp": "Mesh IP",
  "hosts.detailFingerprint": "Fingerprint",
  "hosts.memory": "Memory",
  "hosts.disk": "Disk",
  "hosts.testConnection": "Test",
  "hosts.testSuccess": "Reachable · {ms} ms",
  "hosts.rename": "Rename",
  "hosts.updateCode": "Update code",
  "hosts.removeHost": "Remove",
  "hosts.aliasUpdated": "Alias updated",
  "hosts.codeUpdated": "Connection code updated",
  "hosts.aliasLabel": "Host alias",
  "hosts.aliasOptional": "Optional",
  "hosts.aliasPlaceholder": "Leave blank to use remote name",
  "hosts.codeInvalid": "Invalid connection code. Paste a full v2 code.",
  "hosts.codeMismatch": "Fingerprint mismatch. Check the target host.",
  "hosts.codeLabel": "Connection code",
  "hosts.codePaste": "Paste",
  "hosts.codeClipboardError": "Cannot read clipboard. Paste manually.",
  "hosts.codePreviewMesh": "Includes mesh",
  "hosts.codePreviewLan": "LAN only",
  "hosts.dialogAddTitle": "Add Host",
  "hosts.dialogResetTitle": "Reset Access Key",
  "hosts.dialogDeleteTitle": "Remove Host",
  "hosts.hostAdded": "Added {alias}",
  "hosts.keyResetDone": "Access key reset. Copy the new connection code.",
  "hosts.hostDeleted": "Removed {alias}",
  "hosts.tabCode": "Connection code",
  "hosts.tabManual": "Manual address",
  "hosts.addressLabel": "Address",
  "hosts.tokenLabel": "Access key",
  "hosts.showToken": "Show access key",
  "hosts.hideToken": "Hide access key",
  "hosts.resetConfirmBody":
    "Active connections will drop, and previous codes and keys will stop working.",
  "hosts.deleteConfirmBody":
    "Remove {alias} from this list? Only local records are removed; the remote host keeps running.",
  "hosts.confirmAdd": "Add",
  "hosts.confirmReset": "Reset key",
  "hosts.confirmDelete": "Remove",
  "hosts.scopeLan": "LAN",
  "hosts.scopeWan": "WAN",
  "hosts.scopeUnknown": "Unknown",
  "hosts.scopeTitle": "Network scope: {value}",
  "hosts.protocolQuic": "QUIC",
  "hosts.protocolTcp": "TCP",
  "hosts.protocolTitle": "Transport protocol: {value}",
  "hosts.routeTitle": "Connection path: {value}",
  "hosts.latencyTitle": "Latency: {ms} ms",
  "hosts.latencyUnavailable": "Latency unavailable",
  "hosts.quickTest": "Quick connectivity test",
  "hosts.quickTestRetry": "Retry connectivity test",
  "hosts.quickTestAria": "Test connectivity for {alias}",
  "hosts.quickTestRetryAria": "Retry connectivity test for {alias}",
  "hosts.quickTestBusyAria": "Testing connectivity for {alias}",
  "hosts.testing": "Testing…",
  "hosts.testSuccessNoLatency": "Reachable · Latency unavailable",

  "integration.redetect": "Re-detect",
  "integration.mcpOptionalNote":
    "One-click setup includes both MCP and Skills. For standard stdio MCP only, copy the JSON or TOML snippet under Advanced configuration. Skills are optional controller guides.",
  "integration.skillsOptional": "Skills optional",
  "integration.skillsWrittenOne": "{name} · {count} skill written",
  "integration.skillsWrittenMany": "{name} · {count} skills written",
  "integration.removed": "{name} · Removed",
  "integration.backup": " · Backup {path}",
  "integration.failed": "{name} · Failed: {error}",
  "integration.reloadHint":
    "Reload your client to apply the updated configuration.",
  "integration.noClients": "Client detection is unavailable in this version",
  "integration.copyPaths": "Copy paths",
  "integration.sharedSkillsDir": "Shared skills dir",
  "integration.actionAddSkills": "Add Skills",
  "integration.notDetectedHint": "Client not detected. Configure manually.",
  "integration.configPath": "Config path",
  "integration.copyConfigPath": "Copy config path",
  "integration.copySkillsDir": "Copy skills dir",
  "integration.removeModalTitle": "Remove Integration",
  "integration.removeModalBody":
    "Remove Octact MCP config and Skills from {name}?",
  "integration.removeModalShared":
    "Shared skills directory is protected. Skills are kept if another client still uses Octact MCP.",
  "integration.confirmRemove": "Remove",
  "integration.quickStdio": "Standard I/O · stdio",
  "integration.tabJson": "MCP JSON",
  "integration.tabToml": "MCP TOML",
  "integration.copySnippet": "Copy {label}",
  "integration.loadingPrompt": "Loading install prompt…",
  "integration.snippetUnavailable": "Not available in this version",
  "integration.tabTools": "MCP Tools · {count}",
  "integration.tabResourcesPrompts": "Resources & Prompts",
  "integration.tabSkills": "Built-in Skills",
  "integration.probeHosts": "Test hosts_list",
  "integration.noDescription": "No description",
  "integration.copyToolName": "Copy tool name",
  "integration.copyUri": "Copy URI",
  "integration.noSkills": "No built-in skills",
  "integration.noResources": "No resources or prompts",
  "integration.previewOverview": "Overview",
  "integration.previewRawJson": "Raw JSON",
  "integration.copyJson": "Copy JSON",
  "integration.copyMarkdown": "Copy source",

  "tools.hosts": "Hosts",
  "tools.command": "Command",
  "tools.files": "Files",
  "tools.logs": "Logs",
  "tools.process": "Process",
  "tools.terminal": "Terminal",
  "tools.tunnels": "Tunnels",
  "tools.desktop": "Desktop",
  "tools.audit": "Audit",
  "tools.other": "Other",

  "audit.dirLocal": "Local",
  "audit.dirInbound": "Inbound",
  "audit.dirOutbound": "Outbound",
  "audit.periodFilter": "Time range",
  "audit.period1h": "1h",
  "audit.period24h": "24h",
  "audit.period7d": "7d",
  "audit.periodAll": "All",
  "audit.onlyFailures": "Failures only",
  "audit.hideProbes": "Hide probes",
  "audit.querying": "Loading",
  "audit.matchCountOne": "{count} entry",
  "audit.matchCountMany": "{count} entries",
  "audit.hostFilter": "Host",
  "audit.allHosts": "All hosts",
  "audit.directionFilter": "Direction",
  "audit.allDirections": "All directions",
  "audit.keywordFilter": "Keyword",
  "audit.keywordPlaceholder": "Search action, summary, or error code",
  "audit.refresh": "Refresh log",
  "audit.export": "Export {format}",
  "audit.savedTo": "Saved to {path}",
  "audit.copyPath": "Copy file path",
  "audit.colTime": "Local Time",
  "audit.colDirection": "Direction",
  "audit.colRoute": "Source → Target",
  "audit.colAction": "Action",
  "audit.colSummary": "Summary",
  "audit.colDuration": "Duration",
  "audit.colStatus": "Status",
  "audit.removedHost": "Removed · {id}",
  "audit.statusOk": "OK",
  "audit.statusFailed": "Failed",
  "audit.loadingEmpty": "Loading…",
  "audit.noRecords": "No records",
  "audit.limitNotice": "Showing and exporting up to the latest 2,000 entries",
  "audit.viewSummary": "View summary",
  "audit.viewRawJson": "View raw JSON",
  "audit.detailTime": "Local time",
  "audit.detailDuration": "Duration",
  "audit.detailRoute": "Route",
  "audit.detailFingerprint": "Fingerprint",
  "audit.detailAction": "Action",
  "audit.detailResult": "Result",

  "settings.generalHeading": "General & Appearance",
  "settings.themeLabel": "Theme",
  "settings.themeSystem": "System",
  "settings.themeDark": "Dark",
  "settings.themeLight": "Light",
  "settings.languageLabel": "Language",
  "settings.languageSystem": "System",
  "settings.languageZhCN": "简体中文",
  "settings.languageEnUS": "English",
  "settings.closeLabel": "On window close",
  "settings.closeTray": "Minimize to tray",
  "settings.closeExit": "Quit Octact",
  "settings.startup": "Start at sign-in",
  "settings.startupHint":
    "Start in the background when the tray is selected and available.",
  "settings.autoCheck": "Automatically check for updates",
  "settings.autoCheckHint":
    "Check for stable releases daily. Octact asks before downloading or installing.",
  "settings.readFailed": "Could not verify this setting. Read it again.",
  "settings.preferencesWriteFailed":
    "Could not save desktop preferences. Automatic checks and prompts are paused. Check write access and disk space, then reload.",
  "settings.preferencesDamaged":
    "Desktop preferences could not be read. Automatic checks and prompts are paused. Repair the file and reload settings.",
  "settings.saveFailed":
    "Could not confirm the change. Check the current setting.",
  "settings.unsupported": "Starting at sign-in is unavailable on this system.",
  "settings.denied": "You don’t have permission to change startup settings.",
  "settings.unknown": "Could not determine the startup setting.",
  "settings.about": "About Octact",
  "settings.starInvite":
    "If Octact has helped you, consider giving it a star on GitHub.",
  "settings.star": "Star on GitHub",
  "settings.visitGitHub": "Go to GitHub",
  "settings.neverRemind": "Don’t remind me again",
  "settings.copyLink": "Copy link",
  "settings.optIn": "Automatically check for updates?",
  "settings.enable": "Enable",
  "settings.keepManual": "Keep checking manually",
  "settings.noTrayNote":
    "No system tray detected in this desktop environment. Closing the window will quit Octact.",
  "settings.localAlias": "Local alias",
  "settings.listenAddr": "Listen address",
  "settings.restartTag": "Restart required",
  "settings.meshHeading": "Mesh Network (EasyTier)",
  "settings.meshSwitchAria": "Enable EasyTier mesh",
  "settings.virtualIp": "Virtual IP",
  "settings.saveToEnable": "Enabled after save",
  "settings.saveToDisable": "Disabled after save",
  "settings.networkName": "Network name",
  "settings.networkSecret": "Network secret",
  "settings.secretPlaceholder": "Set (leave blank to keep current)",
  "settings.showSecret": "Show secret",
  "settings.hideSecret": "Hide secret",
  "settings.generateKey": "Generate key",
  "settings.copyCredentials": "Copy credentials",
  "settings.copyCredentialsDraft": "Copies draft values; save to apply",
  "settings.copyCredentialsTrusted": "Share only via trusted channels",
  "settings.credentialsText": "Network {network}\nSecret {secret}",
  "settings.customRelays": "Custom relays",
  "settings.relaysPlaceholder":
    "e.g. tcp://host:11010 (tcp/udp/wss/wg, one per line)",
  "settings.restoreRelays": "Restore default relays",
  "settings.invalidAlias": "Invalid local alias",
  "settings.invalidListen": "Listen address must be IP:port, e.g. 0.0.0.0:7680",
  "settings.invalidNetwork": "Invalid network name",
  "settings.invalidSecret": "Invalid network secret",
  "settings.dirty": "Unsaved changes",
  "settings.synced": "All changes saved",
  "settings.preferencesUnsaved": "Desktop preferences not saved",
  "settings.discard": "Discard",
  "settings.save": "Save settings",

  "validation.relayLineInvalid":
    "Line {line} has an invalid relay address. Use protocol://host:port",
  "validation.relayTooMany": "Up to 32 relay addresses are allowed",

  "update.heading": "Version & Updates",
  "update.stateIdle": "Stable releases only",
  "update.now": "Update now",
  "update.later": "Remind me later",
  "update.snooze": "Remind me in 24 hours",
  "update.summaryFallback": "See the release notes for what’s new.",
  "update.notes": "Release notes",
  "update.restartLater": "Restart later",
  "update.deferred":
    "Return here to install and restart Octact when you’re ready.",
  "update.confirmBody":
    "Installing the update will close and restart Octact. Continue now?",
  "update.tasksBusy":
    "Tasks are in progress. Confirm to install and restart when idle. You can cancel the wait.",
  "update.tasksUnknown": "Installation paused until task status is available.",
  "update.stateChecking": "Checking for updates…",
  "update.stateUpToDate": "Up to date",
  "update.stateAhead": "Current version is ahead of latest release {latest}",
  "update.stateAvailable": "Update available: {latest}",
  "update.stateDownloading": "Downloading {latest}",
  "update.stateReady": "Installer ready and SHA-256 verified",
  "update.stateReadyDeb": ".deb package ready and SHA-256 verified",
  "update.stateWaiting":
    "Waiting for tasks to finish and tunnels to close. Installation will start automatically.",
  "update.cancelWait": "Cancel wait",
  "update.err.ERR_UPDATE_PEERS":
    "A new device connected. Confirm again to install.",
  "update.stateInstalling": "Launching installer and restarting Octact…",
  "update.check": "Check for updates",
  "update.retry": "Retry",
  "update.recheck": "Check again",
  "update.sizePending": "Size determined during download",
  "update.releaseNotes": "Release notes",
  "update.immutablePrefixReady": "SHA-256 verified; ",
  "update.immutablePrefixAvailable":
    "SHA-256 will be verified after download. ",
  "update.immutableWarning":
    "release immutability could not be verified due to GitHub API rate limits",
  "update.resetTime": "Estimated reset · {time}",
  "update.progressAria": "Download progress",
  "update.unknownTotal": "Unknown size",
  "update.aptHint": "Run this command in the download directory",
  "update.download": "Download update",
  "update.openRelease": "View release",
  "update.cancelDownload": "Cancel download",
  "update.copyCommand": "Copy install command",
  "update.installRestart": "Install & restart",
  "update.openDir": "Open folder",
  "update.confirmTitle": "Confirm Update",
  "update.confirmBodyOne":
    "{count} peer is currently connected. Updating will disconnect active sessions and restart Octact automatically.",
  "update.confirmBodyMany":
    "{count} peers are currently connected. Updating will disconnect active sessions and restart Octact automatically.",
  "update.confirmInstall": "Install & restart",
  "update.err.ERR_LIMIT": "GitHub API rate limit reached. Try again later.",
  "update.err.ERR_UPDATE_PROXY":
    "Cannot reach proxy. Check system proxy or VPN settings.",
  "update.err.ERR_UNAVAILABLE":
    "Cannot reach GitHub. Check network or proxy settings.",
  "update.err.ERR_TIMEOUT": "GitHub request timed out. Try again later.",
  "update.err.ERR_UPDATE_HASH":
    "Package size or SHA-256 verification failed. Do not install this file.",
  "update.err.ERR_UPDATE_INVALID":
    "Invalid release source, version, or manifest. Update stopped.",
  "update.err.ERR_UPDATE_DISK":
    "Cannot read or write installer. Check disk space and directory permissions.",
  "update.err.ERR_UPDATE_LAUNCH":
    "Installer did not launch. Octact will keep running.",
  "update.err.ERR_UPDATE_NOT_FOUND":
    "No stable release or matching installer found.",
  "update.err.ERR_CANCELLED": "Download cancelled.",
  "update.err.ERR_UPDATE_OPEN": "Cannot open file manager or browser.",
  "update.err.fallback": "Update failed · {code}",
  "update.err.unknown": "Unknown error",
  ...feedbackEnUS,
};

export const messages: Record<Locale, Record<MessageKey, string>> = {
  "zh-CN": zhCN,
  "en-US": enUS,
};

export function isLocalePreference(value: unknown): value is LocalePreference {
  return value === "system" || value === "zh-CN" || value === "en-US";
}

export function resolveLocale(
  preference: LocalePreference,
  nav?: NavigatorLike,
): Locale {
  if (preference === "zh-CN" || preference === "en-US") return preference;
  const source =
    nav ?? (typeof navigator !== "undefined" ? navigator : undefined);
  const candidates = [
    ...(Array.isArray(source?.languages) ? source.languages : []),
    source?.language,
  ];
  const primary = candidates.find(
    (entry): entry is string =>
      typeof entry === "string" && entry.trim().length > 0,
  );
  if (primary && /^zh(?:$|[-_])/i.test(primary.trim())) return "zh-CN";
  return "en-US";
}

function defaultStorage(): StorageLike | null {
  try {
    return typeof localStorage !== "undefined" ? localStorage : null;
  } catch {
    return null;
  }
}

export function readLocalePreference(
  storage: StorageLike | null = defaultStorage(),
): LocalePreference {
  try {
    const raw = storage?.getItem(LOCALE_STORAGE_KEY);
    return isLocalePreference(raw) ? raw : "system";
  } catch {
    return "system";
  }
}

export function writeLocalePreference(
  preference: LocalePreference,
  storage: StorageLike | null = defaultStorage(),
): boolean {
  try {
    if (!storage) return false;
    storage.setItem(LOCALE_STORAGE_KEY, preference);
    return true;
  } catch {
    return false;
  }
}

export function formatMessage(
  locale: Locale,
  key: MessageKey,
  params?: Record<string, string | number>,
): string {
  const template = messages[locale][key];
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    Object.hasOwn(params, name) ? String(params[name]) : match,
  );
}

const errorKeys: Record<string, MessageKey> = {
  ERR_AUTH: "error.ERR_AUTH",
  ERR_BUSY: "error.ERR_BUSY",
  ERR_CANCELLED: "error.ERR_CANCELLED",
  ERR_INVALID_PARAMS: "error.ERR_INVALID_PARAMS",
  ERR_INVALID_CONFIG: "error.ERR_INVALID_CONFIG",
  ERR_NODE_UNREACHABLE: "error.ERR_NODE_UNREACHABLE",
  ERR_TIMEOUT: "error.ERR_TIMEOUT",
  ERR_UNAVAILABLE: "error.ERR_UNAVAILABLE",
  ERR_AUTOSTART: "error.ERR_AUTOSTART",
  ERR_PREFERENCES: "error.ERR_PREFERENCES",
  ERR_UPDATE_OPEN: "error.ERR_UPDATE_OPEN",
};

export function describeError(err: unknown, locale: Locale = getLocale()) {
  const code = err instanceof Error ? err.message : "ERR_LOCAL_API";
  const key = errorKeys[code];
  return key ? formatMessage(locale, key) + " · " + code : code;
}

const updateErrorKeys: Record<string, MessageKey> = {
  ERR_UPDATE_PEERS: "update.err.ERR_UPDATE_PEERS",
  ERR_LIMIT: "update.err.ERR_LIMIT",
  ERR_UPDATE_PROXY: "update.err.ERR_UPDATE_PROXY",
  ERR_UNAVAILABLE: "update.err.ERR_UNAVAILABLE",
  ERR_TIMEOUT: "update.err.ERR_TIMEOUT",
  ERR_UPDATE_HASH: "update.err.ERR_UPDATE_HASH",
  ERR_UPDATE_INVALID: "update.err.ERR_UPDATE_INVALID",
  ERR_UPDATE_DISK: "update.err.ERR_UPDATE_DISK",
  ERR_UPDATE_LAUNCH: "update.err.ERR_UPDATE_LAUNCH",
  ERR_UPDATE_NOT_FOUND: "update.err.ERR_UPDATE_NOT_FOUND",
  ERR_CANCELLED: "update.err.ERR_CANCELLED",
  ERR_UPDATE_OPEN: "update.err.ERR_UPDATE_OPEN",
};

export function describeUpdateError(
  code?: string,
  locale: Locale = getLocale(),
) {
  const key = updateErrorKeys[code ?? ""];
  if (key) return formatMessage(locale, key);
  return formatMessage(locale, "update.err.fallback", {
    code: code || formatMessage(locale, "update.err.unknown"),
  });
}

const toolCategoryKeys: Record<string, MessageKey> = {
  hosts: "tools.hosts",
  command: "tools.command",
  files: "tools.files",
  logs: "tools.logs",
  process: "tools.process",
  terminal: "tools.terminal",
  tunnels: "tools.tunnels",
  desktop: "tools.desktop",
  audit: "tools.audit",
};

export function toolCategoryLabel(category: string, locale: Locale = "zh-CN") {
  return formatMessage(locale, toolCategoryKeys[category] ?? "tools.other");
}

export function applyDocumentLocale(
  locale: Locale,
  pageTitle?: string,
  doc?: { documentElement: { lang: string }; title: string },
) {
  const target =
    doc ?? (typeof document !== "undefined" ? document : undefined);
  if (!target) return;
  target.documentElement.lang = locale;
  target.title = pageTitle ? "Octact · " + pageTitle : "Octact";
}

type LocaleSnapshot = {
  preference: LocalePreference;
  locale: Locale;
};

const listeners = new Set<() => void>();
let snapshot: LocaleSnapshot = (() => {
  const preference = readLocalePreference();
  return { preference, locale: resolveLocale(preference) };
})();

function emit(nextPreference: LocalePreference) {
  const nextLocale = resolveLocale(nextPreference);
  if (snapshot.preference === nextPreference && snapshot.locale === nextLocale)
    return;
  snapshot = { preference: nextPreference, locale: nextLocale };
  for (const listener of listeners) listener();
}

export function getLocaleSnapshot(): LocaleSnapshot {
  return snapshot;
}

export function getLocalePreference(): LocalePreference {
  return snapshot.preference;
}

export function getLocale(): Locale {
  return snapshot.locale;
}

export function setLocalePreference(preference: LocalePreference) {
  writeLocalePreference(preference);
  emit(preference);
}

export function syncLocaleFromEnvironment() {
  emit(readLocalePreference());
}

export function subscribeLocale(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

if (
  typeof window !== "undefined" &&
  typeof window.addEventListener === "function"
) {
  window.addEventListener("languagechange", () => {
    if (snapshot.preference === "system") emit("system");
  });
  window.addEventListener("storage", (event) => {
    if (event.key === null || event.key === LOCALE_STORAGE_KEY)
      syncLocaleFromEnvironment();
  });
}
