export const feedbackZhCN = {
  "error.ERR_BUSY": "系统繁忙，请稍后重试",
  "error.ERR_CANCELLED": "操作已取消",

  "common.retry": "重试",
  "common.saving": "保存中…",
  "common.refreshing": "刷新中…",
  "common.opening": "打开中…",
  "common.pasting": "读取中…",

  "hosts.adding": "添加中…",
  "hosts.addingVerify": "正在连接并验证主机…",
  "hosts.resetting": "重置中…",
  "hosts.deleting": "删除中…",

  "integration.loading": "正在检测客户端与接入状态…",
  "integration.redetecting": "正在重新检测…",
  "integration.installing": "安装中…",
  "integration.updating": "更新中…",
  "integration.removing": "移除中…",
  "integration.installProgress": "安装中 {current}/{total} · {name}",
  "integration.probingHosts": "试调中…",

  "audit.refreshing": "正在刷新日志…",
  "audit.exporting": "导出中…",

  "settings.networkChanged":
    "网络名称已更改，请清空密钥或明确填写目标网络名称。",
  "settings.verifying": "正在核对设置…",
  "settings.unverified": "设置尚未核对",
  "settings.retryRead": "重新读取设置",
  "settings.savingStatus": "正在保存设置…",
  "settings.savingMeshStatus": "正在保存并应用组网设置…",
  "settings.readingSecret": "读取中…",
  "settings.applyingTheme": "切换主题中…",

  "update.cancelling": "取消中…",
  "update.starting": "启动中…",
  "update.startingDownload": "准备下载…",
} as const;

export type FeedbackMessageKey = keyof typeof feedbackZhCN;

export const feedbackEnUS: Record<FeedbackMessageKey, string> = {
  "error.ERR_BUSY": "Busy; try again shortly",
  "error.ERR_CANCELLED": "Operation cancelled",

  "common.retry": "Retry",
  "common.saving": "Saving…",
  "common.refreshing": "Refreshing…",
  "common.opening": "Opening…",
  "common.pasting": "Reading…",

  "hosts.adding": "Adding…",
  "hosts.addingVerify": "Connecting and verifying host…",
  "hosts.resetting": "Resetting…",
  "hosts.deleting": "Removing…",

  "integration.loading": "Detecting clients and integrations…",
  "integration.redetecting": "Re-detecting…",
  "integration.installing": "Installing…",
  "integration.updating": "Updating…",
  "integration.removing": "Removing…",
  "integration.installProgress": "Installing {current}/{total} · {name}",
  "integration.probingHosts": "Testing…",

  "audit.refreshing": "Refreshing log…",
  "audit.exporting": "Exporting…",

  "settings.networkChanged":
    "The network changed. Clear the secret or enter the intended network name.",
  "settings.verifying": "Verifying settings…",
  "settings.unverified": "Settings not verified",
  "settings.retryRead": "Reload settings",
  "settings.savingStatus": "Saving settings…",
  "settings.savingMeshStatus": "Saving and applying mesh settings…",
  "settings.readingSecret": "Loading…",
  "settings.applyingTheme": "Applying theme…",

  "update.cancelling": "Cancelling…",
  "update.starting": "Starting…",
  "update.startingDownload": "Starting download…",
};
