---
name: octact-file-transfer
description: 使用 Octact 分片读写文本，流式传输本机与远端或两台远端间的文件和目录。
---

# 跨机文件传输

1. 用 `fs_list {"host":"a","path":"/artifacts","recursive":true,"max_depth":2}` 检查来源、大小和目标同名文件。先确认覆盖范围与可用空间。
2. 查看文本用 `fs_read {"host":"a","path":"/tmp/job.log","offset":0,"limit":65536}`。若 truncated 为真，按请求字节数推进 offset。定位行时改用 start_line 和 end_line，从 1 开始。多字节边界和二进制内容以流式传输为准。
3. 小段 UTF-8 文本先用 `fs_write {"host":"b","path":"/tmp/note","content":"first\n","mode":"overwrite","mkdir":true}`，随后顺序用 `fs_write {"host":"b","path":"/tmp/note","content":"next\n","mode":"append"}`。响应中断后先回读，防止重复追加。
4. 文件或目录用 `fs_transfer {"from_host":"a","from_path":"/artifacts/app","to_host":"b","to_path":"/tmp/app.new"}`。上传将 from_host 设为 local，下载将 to_host 设为 local。两端是远端时由当前节点中转。用 from_connection 和 to_connection 确认本次路径，检查 files 和 bytes，再用 `exec {"host":"b","argv":["sha256sum","/tmp/app.new"]}` 与来源散列比对，Windows 可使用 Get-FileHash。
5. 查看 transfer_protocol。sync-1 下核对 transferred_bytes + reused_bytes = bytes，resumed_bytes 是复用量中的断点部分，payload_bytes 是编码数据体量。目录按内容合并，保留无关文件，不跟随链接。legacy 不承诺跨调用恢复。
6. 中断时先读目标状态，确认未完成后才用相同身份、相同源和目标重新调用。清单变化会隔离旧进度。主动取消可能清除断点。不要在结果不明时盲重发。
7. 为接收端预留缓存与完整暂存空间。文件逐个替换，目录内多个文件的切换可能先后可见。遇到 ERR_OUTCOME_UNKNOWN 或中断后先查落盘内容与哈希，再决定是否重新传输。
