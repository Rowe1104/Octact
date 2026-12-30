# 离线文字识别 Helper

标准桌面包自带增强识别。节点验证随包资源后按需启动。单独的 C++17 程序只使用 CPU，不依赖 Python 或 OpenCV。Go 节点与 Linux 无头包不链接推理库。Windows 和 Linux 的 amd64、arm64 分别用目标架构工具链构建。Windows 使用静态 CRT，标准桌面包内置[同版静态 CRT 的 ORT CPU DLL](../../docs/development/build.md#桌面内置离线-ocr)，不依赖独立 VC++ 运行库安装。Windows 可用 VS 2022 开发命令行，Linux 可用 GCC 10 以上。

从仓库根执行，传入 [ONNX Runtime 1.23.2](https://github.com/microsoft/onnxruntime/tree/v1.23.2/include/onnxruntime/core/session) 的完整头文件目录。Windows 临时路径与构建目录应在非系统盘。构建不下载模型或依赖。

```sh
cmake -S platform/ocr -B out/ocr -DORT_INCLUDE_DIR=/path/to/ort/include -DCMAKE_BUILD_TYPE=Release -DOCTACT_OCR_TESTS=ON
cmake --build out/ocr --config Release
ctest --test-dir out/ocr -C Release --output-on-failure
```

交付 `out/ocr/bin/octact-ocr-helper`（Windows 加 .exe），同级放 onnxruntime.dll 或 libonnxruntime.so.1。目录内还需 models/det.onnx、models/rec.onnx 和 models/keys.txt。采用官方 [PP-OCRv6 Small 检测](https://huggingface.co/PaddlePaddle/PP-OCRv6_small_det_onnx/tree/28fe5895c24fd108c19eb3e8479f4ab385fbfc62)及[识别](https://huggingface.co/PaddlePaddle/PP-OCRv6_small_rec_onnx/tree/b8f84f0b80c529de40b4fbb3544b84fa7233a513)双模型。识别字典来自对应 inference.yml 的 character_dict，按原序写 18708 个 UTF-8 字符，每行一个，LF 结尾，无 BOM。程序在内存前置 blank 并追加空格。分发时一并保留模型 Apache-2.0、ORT MIT 及第三方许可。Windows 文件位于程序旁的 resources/ocr，Linux 位于 /usr/lib/octact-desktop/ocr。节点按编入程序的文件集合摘要复核目录完整性。

## 协议和边界

- 固定可执行文件及工作目录，启动时复核工作目录即程序目录。无文件名参数、网络端口或命令解释器。模型会话就绪后向 stdout 写 ASCII OCR1。启动失败不发送图像。专用匿名管道只承载一次一个请求，整数均为小端 uint32。
- 请求为宽、高、连续 Gray8 字节。每轴 1 到 4096，总像素最多 8 × 2²⁰。回复首字为状态，0 表示成功，1 为引擎不可用，2 为超限，3 为字典缺失或格式错误，4 为 OCR1 就绪后的推理异常。初始化失败映射 ERR_UNAVAILABLE，推理异常或已就绪的管道意外关闭映射 ERR_IO。非零时结束会话。成功再发段数，每段为 x、y、宽、高、CTC 均分乘一百万取整、字节长度和 UTF-8 数据。Go 端限制 64 KiB 并验证每个框。协议错、进程崩溃或超时直接失败，不自动重试。
- 检测输入长边最多 960，按 32 对齐。DB 阈值 0.2，连通域凸包最小外接矩形均值至少 0.45，按面积与周长比扩张 1.4 倍。按几何顺序输出，分栏可能读错顺序。灰度图按矩形方向双线性采样，识别高 48，最小填充宽度 160，ORT 算子内 4 线程。最多 3000 个候选连通域、512 段，每批至多 6 段且填充后宽度总和不超过 3200，每帧总宽预算 131072。超限应缩小授权选区。
- 输出是完整文本段。空段及全为 ASCII 空白或 U+3000 的段不计入输出数量和字节预算。CTC 贪心去重并去 blank 后的均分至少 0.5。不能依此推断段内词框或操作授权。调用模式和进程回收见[图形会话说明](../../docs/architecture/gui-helper.md)，参数和坐标见 [gui_ocr](../../docs/architecture/protocol-and-mcp.md#gui_ocr)。
