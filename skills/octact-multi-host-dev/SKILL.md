---
name: octact-multi-host-dev
description: 使用 Octact 在 Windows 与 Linux 主机并行构建、测试和转发端口。
---

# 多主机协同开发

1. 通过 `hosts_list {"ping":true}` 选择在线节点。分别执行 `host_status {"host":"win"}` 和 `host_status {"host":"linux"}`，核对架构、工具链与工作目录。先比较各自的 Git 提交和未提交改动。
2. 对不同主机并发发送 `exec {"host":"win","cwd":"D:\\src\\app","argv":["go","build","./..."],"timeout_sec":600}` 和 `exec {"host":"linux","cwd":"/src/app","argv":["go","build","./..."],"timeout_sec":600}`。各自构建成功后在相同 cwd 执行 `exec {"host":"linux","cwd":"/src/app","argv":["go","test","-count=1","./..."],"timeout_sec":600}`，Windows 使用对应别名和目录。按主机汇总退出码与失败用例。
3. 对已启动的测试服务调用 `tunnel_open {"host":"linux","remote_addr":"127.0.0.1:8080","local_port":0}`。使用返回的 local_addr 从本机验证服务响应。`tunnel_list {}` 可查活动连接，完成后替换示例 ID 并调用 `tunnel_close {"tunnel_id":"tun_1"}`。
