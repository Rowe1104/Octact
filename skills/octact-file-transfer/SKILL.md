---
name: octact-file-transfer
description: 使用 Octact 分片读写文本，流式传输本机与远端或两台远端间的文件和目录。
---

# 跨机文件传输

1. 用 `fs_list {"host":"a","path":"/artifacts","recursive":true,"max_depth":2}` 检查来源、大小和目标同名文件。先确认覆盖范围与可用空间。
2. 查看文本用 `fs_read {"host":"a","path":"/tmp/job.log","offset":0,"limit":65536}`。若 truncated 为真，按请求字节数推进 offset。定位行时改用 start_line 和 end_line，从 1 开始。多字节边界和二进制内容以流式传输为准。
3. 小段 UTF-8 文本先用 `fs_write {"host":"b","path":"/tmp/note","content":"first\n","mode":"overwrite","mkdir":true}`，随后顺序用 `fs_write {"host":"b","path":"/tmp/note","content":"next\n","mode":"append"}`。响应中断后先回读，防止重复追加。
4. 文件或目录用 `fs_transfer {"from_host":"a","from_path":"/artifacts/app","to_host":"b","to_path":"/tmp/app.new"}`。上传将 from_host 设为 local，下载将 to_host 设为 local。两端是远端时由当前节点中转。用 from_connection 和 to_connection 确认本次路径，检查 files 和 bytes，再用 `exec {"host":"b","argv":["sha256sum","/tmp/app.new"]}` 与来源散列比对，Windows 可使用 Get-FileHash。
5. 为接收端预留完整暂存空间。文件逐个替换，目录内多个文件的切换可能先后可见。遇到 ERR_OUTCOME_UNKNOWN 或中断后先查落盘内容与哈希，再决定是否重新传输。
