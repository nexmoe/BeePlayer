# 专用 HDR 内核的独立验证

仅在需要评估 Apple 和 Android 扩展时运行。默认构建不会调用这个脚本。它只在临时目录解包、套用补丁和运行主机测试，不替换 BeePlayer 的 `deps`、不安装 SDK，也不生成发行包。

## 运行

在 macOS 或 Linux 的项目根目录执行。主机需要 Python 3.9+、Git、curl、tar、Bash、make 和 C 工具链。

```sh
python3 scripts/verify-mpv-hdr.py
```

已有离线归档时，把三个文件命名为 `mpv-build.tar.gz`、`mpv.tar.gz`、`ffmpeg.tar.gz` 放入同一目录，再执行以下命令。

```sh
python3 scripts/verify-mpv-hdr.py --archives /path/to/archives
```

[固定清单](hdr-verification.json)记录了 [mpv-build 提交](https://github.com/edde746/mpv-build/tree/6dbda06021b128b7adc30161bf7870977e575135)、[mpv v0.41.0](https://github.com/mpv-player/mpv/tree/41f6a645068483470267271e1d09966ca3b9f413) 和 [FFmpeg n8.0.1](https://github.com/FFmpeg/FFmpeg/tree/894da5ca7d742e4429ffb2af534fcda0103ef593) 的仓库、完整提交和 GitHub codeload tar.gz 的 SHA-256。任一归档不匹配时，程序在解包前退出。升级时先复核上游 `versions.json` 和补丁差异，独立复核归档后更新清单。不要根据失败提示自动改写预期值。

上游[根许可证](https://github.com/edde746/mpv-build/blob/6dbda06021b128b7adc30161bf7870977e575135/LICENSE)为 GPLv3。这里仅保存来源、校验值和验证入口。不要将上游补丁或二进制直接放入默认 LGPL 构建。发布前需单独审查补丁、依赖和随包声明。

## 验收范围

1. 按上游 `series.common` 再按平台系列逐项应用，检查最终源码中的属性、转换路径和输出接口。当前 Apple 为 52 个 mpv 和 28 个 FFmpeg 补丁，Android 为 58 个 mpv 和 28 个 FFmpeg 补丁。
2. 编译并运行上游 AVFoundation P5 RPU 选择、着色目标、MediaCodec 混合元数据过滤和静态 HDR 信息测试。这些测试抽取补丁内的 C 代码，部分依赖由上游测试替身提供，包括 libdovi，不能证明真实 RPU 转换质量。
3. 在主机编译精简 FFmpeg，用 14 个 H.264、HEVC 样本比对解码前后的 Profile。任一步失败，脚本返回非零。
4. 实际设备仍需验证视频平面、字幕、P5 颜色、P7 MEL/FEL 降级、8.1/8.4 兼容回退以及接收端 HDMI 信号。脚本通过只代表源码和主机用例通过。

## 已核实的扩展接口

| 场景 | 仅适用于已核实的专用构建 |
| --- | --- |
| 启动前选轨 | 在 `on_preloaded` 读取 `pending-vid`。多轨未能确定时等待实际选择。 |
| Apple 视频输出 | 给 `wid` 传入有效的 `AVSampleBufferDisplayLayer` 指针，使用 `vo=avfoundation`、`hwdec=videotoolbox` 和 `avfoundation-presentation=host` 或 `media`。必须先核对输出层类型。 |
| Apple P7 | 启动独立进程前设 `PLEZY_DV_CONVERSION_MODE`。默认 `auto` 或 `dv81` 走 P8.1 转换，改写 RPU 并丢弃增强层。`hevc_strip` 去掉 P7 RPU 和 EL，`disabled` 关闭转换。它对整个进程生效，不可按并发会话改写。VideoToolbox 仍可能回落到普通 HEVC。 |
| Apple 混合流 | [FFmpeg Apple 系列](https://github.com/edde746/mpv-build/blob/6dbda06021b128b7adc30161bf7870977e575135/patches/ffmpeg/series.apple) 在普通 HEVC 路径保留前缀 SEI。DV 会话使用 RPU。 |
| Android 视频输出 | `vo=mediacodec` 和 `hwdec=mediacodec` 需要有效的视频 Surface。独立字幕 Surface 用 `vo-mediacodec-osd-surface`，画面矩形用 `vo-mediacodec-video-rect`。 |
| Android P7 与混合流 | [MediaCodec FFmpeg 补丁](https://github.com/edde746/mpv-build/blob/6dbda06021b128b7adc30161bf7870977e575135/patches/ffmpeg/pool/0101-mediacodec-dolby-vision.patch) 通过 `vd-lavc-o=dolby_vision=1,dv_p7_mode=auto` 选择路径。另有 `native`、`convert`、`strip`。实际选择 DV 解码器后自动滤除冲突的 HDR10+ SEI。P5 不能直接降级到普通 HEVC。 |

`current-vo` 与 `hwdec-current` 只证明正在使用的输出和硬解后端。选项存在、设置成功和主机测试通过都不能证明转换已经执行、FEL 残差已被使用或电视已收到 Dolby Vision。
