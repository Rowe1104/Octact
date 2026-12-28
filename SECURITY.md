# 安全报告 · Security policy

**[通过 GitHub 私密报告漏洞 / Report a vulnerability privately](https://github.com/Rowe1104/Octact/security/advisories/new)**

请登录 GitHub，使用上面的私密入口。涉及连接码、密钥、越权、本机接口、客户端配置、更新完整性或远程操作的问题，切勿通过公开 Issue、PR 或评论披露。若入口不可用，先保留材料，仅公开请求联系方法。

Sign in to GitHub and use the private link above. Keep vulnerabilities, exploit details and sensitive evidence out of public issues, PRs and comments. If access fails, request a contact method without disclosing the issue.

## 报告内容 · What to include

- 版本或完整提交、系统与架构、影响范围和必要权限。Version or commit, OS, architecture, impact and required privileges.
- 隔离环境的最小脱敏复现、预期与实际结果、机器错误码和可行缓解措施。Minimal sanitized steps, expected and actual behavior, error codes and possible mitigations.
- 不附真实配置、日志、密钥、证书、连接码、身份、内网地址或客户数据。Never include live configuration, logs, keys, certificates, connection codes, identities, private addresses or customer data.

## 处置与范围 · Response and scope

若怀疑凭据泄露，先隔离受影响节点，重置访问密钥并轮换泄露的组网密钥。退出受影响进程可停止服务并使当次运行令牌失效。删除本机保存的主机不会撤销已发出的连接码。按[运行指南](docs/development/runtime.md)核查审计和实例数据。

If credentials may have leaked, isolate affected nodes, reset access tokens and rotate exposed mesh secrets. Stop affected processes to invalidate local runtime tokens. Removing a saved host does not revoke its connection code.

维护者 [@Rowe1104](https://github.com/Rowe1104) 私下评估影响、复现并协调修复与披露。请报告主线或已发布版本的问题，并标明受影响版本。项目处于早期阶段，未规定长期支持分支、修复时限或生产可用性保证。详见[运行限制](docs/development/runtime.md)。

Report issues in the main branch or a published version. The maintainer assesses impact privately and coordinates fixes and disclosure. This early-stage project has no defined long-term support branches or response deadlines.
