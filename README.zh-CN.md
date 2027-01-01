<div align="center">
  <a href="https://github.com/nexmoe/BeePlayer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="assets/brand/wordmark-dark.png">
      <source media="(prefers-color-scheme: light)" srcset="assets/brand/wordmark.png">
      <img src="assets/brand/wordmark.png" alt="BeePlayer" height="56">
    </picture>
  </a>

  <p>
    <strong>带来 YouTube、Apple TV 般顶级且符合直觉的用户体验，融合 PotPlayer 与 IINA 级功能完整度，以及 Infuse 般强大的多源刮削能力。</strong>
  </p>

  <p>
    <a href="https://github.com/nexmoe/BeePlayer/releases"><img src="https://img.shields.io/github/v/release/nexmoe/BeePlayer?color=f5b400&labelColor=151515&logo=github&label=Release" alt="Latest Release" /></a>
    <a href="https://github.com/nexmoe/BeePlayer/stargazers"><img src="https://img.shields.io/github/stars/nexmoe/BeePlayer?color=f5b400&labelColor=151515&logo=github&label=Stars" alt="GitHub Stars" /></a>
    <a href="https://github.com/nexmoe/BeePlayer/releases"><img src="https://img.shields.io/github/downloads/nexmoe/BeePlayer/total?color=369eff&labelColor=151515&logo=github&label=Downloads" alt="Downloads" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MPL--2.0-369eff?labelColor=151515" alt="MPL-2.0 License" /></a>
    <img src="https://img.shields.io/badge/Platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android%20%7C%20TV-222222?labelColor=151515" alt="Supported Platforms" />
  </p>

  <p>
    <a href="README.md">English</a> · <strong>简体中文</strong>
  </p>

  <p>
    <a href="#-核心特性与产品优势">特性优势</a> ·
    <a href="#-快速开始">快速开始</a> ·
    <a href="#-插件生态与开发者工具">插件生态</a> ·
    <a href="#-cli-与-mcp-自动化">CLI 与 MCP</a> ·
    <a href="#-本地开发与构建">开发构建</a> ·
    <a href="#-性能基准与优化">性能基准</a> ·
    <a href="#-鸣谢">鸣谢</a>
  </p>

  <br />
  <img src="assets/screenshots/home.webp" alt="BeePlayer 影院首页：Hero Spotlight 与继续观看" width="94%" />
  <br />
  <sub><em>BeePlayer 影院首页 — 纯原生 GPU UI 渲染的 Hero Spotlight、继续观看与多片源媒体库（界面展示为虚构示例数据）。</em></sub>
</div>

---

**BeePlayer** 是一款高性能、全平台的开源媒体播放器，采用纯原生 GPU UI 与硬件加速渲染，原生覆盖 **macOS、Windows、Linux、iOS、Android 与 TV 端**。

它致力于带来 **YouTube 与 Apple TV** 般顶级、符合直觉的交互体验，兼具 **PotPlayer 与 IINA** 级别的播控与格式完整度，以及媲美 **Infuse** 的多源智能刮削与影院海报墙能力；同时将本地秒开播放、NAS / 网盘 / 对象存储 / 媒体服务器直连、**视频原生 AI 助手**、**10 英尺大屏模式**、**插件商店**与 **Studio 专业审片工作台**融为一体——轻快流畅，告别套壳臃肿。

---

## ⚡ 快速开始

### 1. 下载安装

前往 [**GitHub Releases**](https://github.com/nexmoe/BeePlayer/releases) 获取对应平台的最新版本：

| 平台 | 安装包 | 核心体验 |
| --- | --- | --- |
| **macOS** | `.dmg`（Apple Silicon / Intel） | 原生 Metal / EDR HDR、Liquid Glass 图标、系统 AirPlay 2 选单、iCloud 同步 |
| **Windows** | 安装器 / 便携版（`amd64` / `arm64`） | Direct3D 11 / Vulkan 原生 HDR、硬件解码、系统托盘 |
| **Linux** | AppImage / `.deb` / `.rpm` | Wayland & X11 GPU 渲染，无缝衔接系统 `libmpv2` 与 `ffmpeg` |
| **移动端与 TV** | iOS / iPadOS / Android / Android TV / Apple TV | 单窗口自适应影院 UI、空间焦点导航、手柄与遥控器操控 |

> [!TIP]
> 欢迎点亮右上角 **Star**，第一时间收到版本更新、HDR 画质优化与官方插件发布通知。

### 2. 秒开播放与拖拽安装

- **拖拽即播**：将任意本地视频或音频文件拖入 BeePlayer 窗口即可立即播放；播放窗与后台媒体库扫描完全解耦，双击文件无需等待扫库。
- **拖拽装插件**：将 `.beeplugin` 插件包拖入窗口，核对清单信息与权限后即可一键 **安装** 或 **更新**，不会打断当前播放列表。
- **命令行打开**：使用配套 CLI 将媒体或在线流直接发送至运行中的 BeePlayer：

```sh
beeplayer-cli ~/Movies/sample.mkv
beeplayer-cli --big-screen https://example.com/stream.m3u8
```

### 3. 连接你的片源与媒体库

全新安装默认内置 **7 种通用协议片源**，可在侧栏 **片源（Sources）** 中直接添加：

- **本地文件夹**、**S3 / Cloudflare R2**、**SMB（SMB2/3）**、**WebDAV**、**NFS（NFSv3）**、**SFTP**、**FTP / FTPS**

如需接入媒体服务器、品牌 NAS、网盘或播放增强工具，打开 **设置 → 插件 → 插件商店** 即可一键安装（Emby、Jellyfin、Plex、飞牛影视、群晖、威联通、绿联、极空间、弹幕、投屏、跳过片头、yt-dlp 解析、HDR 示波器等）。

### 4. 一键进入大屏模式（Big Screen Mode）

在桌面端点击窗口顶栏的 **BeePlayer Logo**，或点击系统托盘（macOS 菜单栏）中的 **BeePlayer 图标**，选择 **进入大屏模式（Enter Big Screen Mode）**，即可切换到专为客厅电视与手柄/遥控器打造的 10 英尺界面；通过同一菜单可随时切回桌面模式。

---

## ✨ 核心特性与产品优势

### 1. 纯原生 GPU 渲染，告别 Electron 臃肿

不同于基于 Chromium/WebView 封装的套壳播放器，BeePlayer 的首页、海报墙、详情页、影院播控栏、AI 侧栏与设置页全部通过 **MyGo 原生 GPU 引擎**直接绘制（macOS/iOS 使用 Metal，Windows 使用 Direct3D 11，Linux/Android 使用 OpenGL/Vulkan），业务核心保持纯 Go（`CGO_ENABLED=0`）。

- **冷启动极速响应**：播放窗与媒体库彻底解耦，双击本地文件直达画面，不唤醒刮削队列。
- **严格 LGPL 合规媒体底座**：`libmpv`、`FFmpeg`、`libplacebo`、`libass`、`dav1d` 均采用可替换动态库分发，并内置自动化 LGPL 校验脚本。
- **可量化性能基线**：亚毫秒级应用冷初始化、零内存分配帧率步进器（`0 allocs/op`），数千部片库毫秒级检索。

### 2. 三端原生 HDR10+ 与杜比视界（Dolby Vision）全链路

以 `libmpv`（`vo=gpu-next`）与 `libplacebo` 为画质底座，覆盖桌面与移动设备的高动态范围与宽色域显示。

- **杜比视界与 HDR10+**：纯 Go 实现 HEVC NAL 62 RPU 嗅探（支持 Profile 4 / 5 / 7 / 8），配合各平台原生硬解（VideoToolbox / D3D11VA / VA-API / MediaCodec）与高质量色调映射。
- **全格式通吃与高质感字幕**：覆盖 ProRes、HEVC、AV1、TrueHD Atmos、DTS-HD MA、FLAC、DSD 等主流及专业封装，支持 CJK / ASS / SSA / PGS 字幕渲染、Retina 进度条缩略图预览及在线字幕搜索（OpenSubtitles / 射手 / 伪射手）。

### 3. 统一海报墙、免挂载 VFS 与多源智能刮削

把分散在本地硬盘、NAS、Cloudflare R2 / S3 对象存储、网盘与媒体服务器里的影音资源，汇集为一座流畅统一的私人影院，且绝不污染原始目录。

<div align="center">
  <img src="assets/screenshots/library.webp" alt="BeePlayer 海报墙媒体库：4K、杜比视界、HDR10+ 与 HLG 徽标及多维筛选" width="48%" />
  <img src="assets/screenshots/detail.webp" alt="BeePlayer 剧集详情页：全幅剧照、分集列表与手动匹配锁定" width="48%" />
</div>

- **免挂载统一 VFS + 本地 HTTP Range 网关**：无需在操作系统层挂载网络盘，通过分块 LRU 预读缓存与断线自动重连实现 SMB / WebDAV / NFS / SFTP / FTP / S3·R2 的丝滑拖放与秒播。
- **多源刮削 + 本地素材优先**：内置 TMDB、OMDb、豆瓣、Bangumi 刮削能力并只读兼容本地 `.nfo`；在影片目录放入 `clearlogo.png`（或 `影片名-clearlogo.png` / `.webp`）即可优先展示自定义标题 Logo，绝不回写破坏 PT 保种目录。
- **全局极速搜索**：基于 SQLite FTS5，支持原文、拼音全拼、首字母、容错纠偏、年份与 `SxxExx` 集数直达搜索。
- **多协议离线下载与本地优先命中**：支持断点续传、限速与字幕随下；播放已离线剧集时自动命中本地副本，同时准确同步观看进度。
- **内置首页榜单（Home Charts）**：默认集成 Apple、豆瓣、Bangumi 热门片单（可在 **设置 → 插件 → 首页榜单** 自由配置或关闭），点击条目自动匹配你媒体库与已启用片源中的可播资源。

### 4. 视频原生 AI 助手侧栏与完整 Agent 生态

看片、看公开课、看访谈时无需切换浏览器或上传大文件——在播放器右侧直接与懂画面、懂字幕的 AI 助手对话。

<div align="center">
  <img src="assets/screenshots/player-ai.webp" alt="BeePlayer 杜比视界播放界面与 AI 助手侧栏：带可点击跳转时间戳的分析表格" width="94%" />
</div>

- **深度联动视频时间轴**：支持一键生成 **视频概览（Overview）**、**FAQ**、**思维导图**、翻译与多轮自由问答；回复中的时间戳胶囊（如 `38:12`、`42:18`）点击即可精准跳转对应画面。
- **原生媒体工具链**：AI 助手可按需读取字幕文稿、获取媒体元信息、截取指定关键帧画面、调用外部 MCP 工具，并以折叠活动时间轴清晰展示推理与工具调用过程。
- **多后端自由切换**：
  - **BYOK 与本地模型**：原生支持 OpenAI、Anthropic、Google、DeepSeek、OpenRouter、Azure、自定义 OpenAI 兼容网关，以及本机 **Ollama / LM Studio**（密钥安全保存在系统钥匙串）。
  - **自动发现本机 Coding CLI**：通过 ACP 协议直接复用电脑上已安装的 Claude Code、Codex CLI、Gemini CLI 等工具，无需重复配置 API Key。
  - **MCP 与 Skills 扩展**：支持接入外部 Stdio / SSE / Streamable HTTP MCP 服务器，并支持导入 `SKILL.md` 自定义视频分析技能。

### 5. 10 英尺大屏模式与无感跨端同步（Sync v2）

一套自适应影院架构，自然覆盖桌面窗口、手机/平板与客厅电视，配好一次即可跨设备无缝接力观影。

<div align="center">
  <img src="assets/screenshots/bigscreen.webp" alt="BeePlayer 10 英尺大屏模式：空间焦点、大字号卡片与手柄/键盘提示栏" width="94%" />
</div>

- **真正的客厅 10 英尺体验**：内置空间焦点导航、防裁切安全边距、大字号影院卡片、渐进式连按快进，完整兼容键盘、电视遥控器以及 Xbox / PlayStation / Switch 游戏手柄。
- **Sync v2 端到端加密同步（Local-First）**：
  - **iCloud CloudKit 自动同步**：macOS / iOS / iPadOS / tvOS 零配置全自动同步。
  - **免费加密备份包（`.beebackup`）**：Windows / Linux / Android 一键导出与迁移，同样采用端到端加密信封。
  - **一台刮削，全端秒出海报墙**：自动同步观看进度、收藏、片源配置、已刮削媒体库索引、通用设置、插件清单与加密凭证，绝不上传任何视频或图片二进制文件。

### 6. 沙箱化插件平台与官方插件商店

内置纯 Go ES2023 运行时 **moejs**（无 JIT、无需 Node.js、天然符合 App Store 规范），支持安装前权限审查、按需懒激活，以及原生 SDUI 控件 + 桥接 WebView + 高帧率舞台叠层三层扩展能力。

<div align="center">
  <img src="assets/screenshots/plugins.webp" alt="BeePlayer 官方插件商店：Emby、Jellyfin、Plex、飞牛影视及品牌 NAS 插件" width="94%" />
</div>

<details>
<summary><strong>展开查看官方插件商店内置清单（30+ 官方插件）</strong></summary>

- **媒体服务器**：Emby、Jellyfin、Plex、飞牛影视（fnOS Media）
- **品牌 NAS 适配器（9 款）**：群晖（Synology）、威联通（QNAP）、绿联影视（UGREEN）、极空间（ZSpace）、铁威马（TerraMaster）、海康私有云（HIKSEMI）、小米智能存储、华为家庭存储、联想个人云
- **WebDAV 网盘适配器（8 款）**：123 云盘、PikPak、坚果云、Nextcloud、pCloud、Koofr、InfiniCLOUD、Yandex Disk
- **流媒体索引与片单**：Netflix、Apple TV、Disney+、哔哩哔哩番剧（Bilibili PGC）、豆瓣观影记录、首页榜单（Home Charts）
- **播放增强插件**：
  - **[Cast 投屏](internal/sourceplugin/bundles/cast/README.md)** — 将本地文件与 HTTP(S) 直链投屏至 DLNA、Chromecast、经典 AirPlay 及 macOS 系统 AirPlay 2 设备。
  - **[Danmaku 弹幕](internal/sourceplugin/bundles/danmaku/README.md)** — 按标题、链接或 BV/AV 号搜索 B 站弹幕，或离线导入 XML 弹幕轨，支持偏移调节、透明度与关键词屏蔽。
  - **[Skip Intro 跳过片头](internal/sourceplugin/bundles/skip-intro/README.md)** — 标记片头/片尾位置并跨集复用，支持按钮提示或自动跳过，优先尊重服务端与章节标记。
  - **yt-dlp 在线解析** — 通过 mpv ytdl hook 或回退解析器直接播放网页视频，支持版本检查、在线更新与自定义路径。
  - **HDR 分析示波器** — 实时 GPU 亮度、波形与色域分析工具。

</details>

### 7. Studio 专业看片与挑片工作台（永久开源免费）

在 **设置 → 插件 → 已安装** 中启用内置 **Studio** 插件，即可解锁面向剪辑师、调色师与创作者的独立专业审片模式——数据与观影海报墙完全隔离，核心单机能力基于 MPL-2.0 永久开源免费，无水印、不限文件数、不强制登录。

<div align="center">
  <img src="assets/screenshots/studio.webp" alt="BeePlayer Studio 专业审片模式：ProRes 422 HQ、Sony S-Log3 LUT 链路、实时示波器、LUFS 音频表与 A/B 卷帘对比" width="94%" />
</div>

- **准确色彩监看与实时 LUT 管线**：原生加载 `.cube` / `.3dl` 技术还原与风格 LUT（Rec.709、Sony S-Log3、Canon C-Log、Apple Log 等），顶栏透明呈现完整色彩转换链路。
- **专业播控与审片工具**：SMPTE 时间码、J/K/L 变速穿梭与真逐帧步进、画幅裁切与安全框（`2.39:1`、`9:16` 等）、像素放大镜与吸管、A/B 卷帘/分屏/差值对比以及帧级矢量批注。
- **GPU 实时示波器与响度表**：提供 **亮度波形图、RGB 分量图、矢量示波器、直方图、HDR 伪色、CIE 1931 色域图**，以及支持 Solo/Mute 的多声道 **EBU R128 LUFS / dBFS 音频电平表**。
- **非破坏性挑片与 NLE 无损导出**：支持星级评分、颜色标签、I/O 入出点子剪辑，一键导出 **FCPXML**、**Premiere XML**、**CMX 3600 EDL**、**DaVinci Resolve CSV**、**OTIO JSON** 或独立 HTML 审片报告，绝不修改原始摄影机素材。

### 适用场景一览

| 使用场景 | BeePlayer 带来的优势 |
| --- | --- |
| **日常本地与 HDR 观影** | 零 Electron 负担、秒开播放，原生杜比视界 / HDR10+ 色调映射与高质感 CJK/ASS 字幕。 |
| **NAS 与网盘影音玩家** | 免挂载直连 SMB / WebDAV / S3·R2 / Emby / Jellyfin / Plex，一台刮削、Sync v2 全端同步。 |
| **客厅大屏与手柄党** | 一键进入 10 英尺 Big Screen 模式，空间焦点流畅导航，支持游戏手柄、电视遥控与 AirPlay 2 / DLNA 投屏。 |
| **学习、研究与播客视频** | AI 侧栏一键生成时间轴概览、思维导图与问答，点击时间戳直达原片段，支持本机模型与 MCP 工具。 |
| **影视后期与创作者** | 启用内置 Studio 模式秒看 ProRes / Log 素材，实时挂 `.cube` LUT、查示波器与响度并无损导出 NLE 工程。 |

---

## 🧩 插件生态与开发者工具

开发者可使用 BeePlayer v2 插件 API（脚本侧 `beeplayer`、WebView 侧 `window.beeplayer`、`$t:key` 多语言目录与原生 SDUI 槽位）快速开发并打包 `.beeplugin` 插件：

```sh
beeplayer-plugin new my-plugin
beeplayer-plugin check ./my-plugin
beeplayer-plugin test ./my-plugin
beeplayer-plugin pack ./my-plugin -o my-plugin.beeplugin
```

详细接口与规范请参阅 [插件开发指南](skills/beeplayer-plugin-dev/SKILL.md)。

---

## 🤖 CLI 与 MCP 自动化

- **`beeplayer-cli`**：通过每用户独立 IPC 通道向运行中的 BeePlayer 发送媒体、播放列表、大屏模式及 mpv 参数（未启动时按需拉起同目录主程序）。
- **内置桌面 MCP 服务器**：默认启用 **Streamable HTTP** MCP 服务，完整开放播放器控制、媒体库检索、片源管理、插件与设置工具。在 **设置 → AI 助手 → MCP** 中即可一键复制客户端连接配置，让 Claude、Codex、Cursor 或自定义 Agent 直接操控 BeePlayer。

---

## 🛠️ 本地开发与构建

<details>
<summary><strong>展开查看环境准备、热更新开发、测试、多语言校验与打包命令</strong></summary>

### 环境准备

安装 [`go.mod`](go.mod) 中指定的 **Go 1.27.4** 与对应平台的原生媒体动态库：

- **Apple Silicon（macOS）**：参考 [`THIRD_PARTY_LICENSES.md`](THIRD_PARTY_LICENSES.md) 安装构建前置工具后，编译 LGPL 动态库至 `deps/darwin-arm64`：

  ```sh
  scripts/build_lgpl_macos.sh
  ```

- **Windows 与 Linux**：查看开发依赖下载说明：

  ```sh
  go run ./scripts/download_libs.go --help
  ```

  下载结果保存在 `deps/<os>-<arch>`。未打包运行时需设置 `LD_LIBRARY_PATH`（Linux）或 DLL 搜索路径（Windows）。发布与商店合规要求请参阅 [发布与分发说明](THIRD_PARTY_LICENSES.md#release-and-store-distribution)。

### 运行与测试

```sh
# 通过 MyGo 启动 BeePlayer Dev（独立配置、媒体库与 IPC，支持热更新）
python3 scripts/dev.py

# 查看配套 CLI 帮助
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-cli --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-plugin --help

# 运行单元测试与静态检查
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go test ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go vet ./...
```

- 将 `beeplayer-cli` 或 `beeplayer-plugin` 指向正在运行的 **BeePlayer Dev** 时，请设置 `MYGO_ENV=development`。
- 桌面自动化与大屏测试请运行 `sh scripts/test-desktop.sh`（大屏模式加 `--tv`），CLI 指向测试实例时设置 `BEEPLAYER_DESKTOP_TEST=1`。

### 多语言校验（i18n）

BeePlayer 在 `internal/i18n/locales` 中维护 4 种界面语言（`en`、`zh-Hans`、`ja`、`ko`）。本地运行与 CI 一致的翻译检查：

```sh
CGO_ENABLED=0 go test -count=1 ./internal/i18n/...
```

- 界面文案使用 `i18n.T` / `i18n.Tf` / `i18n.In`；修改 `cli.*` 键后请执行 `go generate ./internal/i18n/cli`。
- 内置插件翻译放在各自插件的 `locales/` 目录，清单中使用 `$t:key`，脚本中使用 `beeplayer.i18n.t("key")`。
- Apple 系统权限提示文案维护在 `assets/apple/*.lproj/InfoPlist.strings`。

### 构建与交叉编译

```sh
# 构建 macOS LGPL 发布应用包
go run ./scripts/build_macos_app.go -arch arm64 -require-lgpl

# 三端纯 Go 交叉编译验证（CGO_ENABLED=0）
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
```

MyGo 通过 [`mygo.config.ts`](mygo.config.ts) 与 `mygo build` 打包 `./cmd/beeplayer`。将 `./cmd/beeplayer`、`./cmd/beeplayer-cli` 与 `./cmd/beeplayer-plugin` 输出至同一目录，可通过 `-ldflags '-X main.Version=... -X main.Commit=... -X main.BuildDate=...'` 注入构建版本信息。

</details>

---

## 📊 性能基准与优化

BeePlayer 将启动延迟、帧率稳定度、热路径内存分配与安装包体积作为核心工程指标，并在 CI 中持续通过自动化预算门禁守卫。

### 核心性能优化策略

- **零内存分配热路径（CI 硬性不变量）**：渲染帧步进记录（`FramePacerRecord`）、媒体库记忆化查询（`WelcomeLibraryMemoizedQuery`）、快速拖放 Seek 合并（`SeekCoalesceStorm`）、VFS 分块缓存读取、UTF-8 字幕编码识别与诊断环形日志均保持 **`0 B/op · 0 allocs/op`**。
- **零拷贝 GPU 视频出图**：macOS 采用 `IOSurface` / `CAMetalLayer`，Windows 采用 DXGI SharedTexture / DirectComposition，Linux 采用 Wayland Subsurface，全程避免播放帧回读至 CPU 内存。
- **懒加载与播放解耦**：双击本地视频或通过 CLI 唤起播放时，直接进入播放窗口，不初始化 SQLite 媒体库、VFS 网关、刮削器与按需激活插件（`activationEvents`）。
- **SQLite WAL + FTS5 极速检索**：热读取直走单次 WAL 查询，大剧集片库采用分集懒加载，预构建拼音与分词索引，并配合海报/缩略图内存与磁盘二级 LRU 缓存。
- **自动化回归与体积门禁**：通过 `scripts/bench.go -check-budgets` 自动对比基准线，耗时/分配/吞吐退化超过 25%、零分配不变量被破坏或体积超限时自动拦截。

### Apple Silicon 实测基准

测试环境：**Apple M5 Pro**（18 逻辑核心，macOS 27.3，`darwin/arm64`）、**Go 1.27.4**、**libmpv v0.41.0** 与 **FFmpeg 9.0.2**（开启 `hwdec=videotoolbox` 与 CGL/IOSurface，渲染尺寸 `1920×1080@2× = 3840×2160`）。

#### 真实 `libmpv` 端到端播控延迟与 4K60 稳帧表现

| 片源（60 fps） | 热重启首帧 TTFF | 冷核心首帧 TTFF | 关键帧 Seek | 精确逐帧 Seek |
| --- | ---: | ---: | ---: | ---: |
| **1080p60 H.264** | 47.7 ms | 49.7 ms | 16.2 ms | 72.0 ms |
| **4K60 HEVC** | 64.9 ms | 64.5 ms | 20.5 ms | 127.4 ms |

> **4K60 持续稳帧实测**：稳定输出 **60.00 fps**（`estimated-vf-fps`），**0 丢帧**、**0 解码器丢帧**、**0 VO 延迟**、**0 卡顿帧**；GPU 帧交接耗时 **0.29 µs**（p50）/ **0.71 µs**（p99）。

#### 核心子系统与吞吐基准

| 子系统 / 基准项 | 延迟 / 吞吐 | 内存分配 | Alloc 次数 |
| --- | ---: | ---: | ---: |
| **应用冷初始化**（`NewApplicationCold`） | 0.33 ms | 17.7 KB | 150 |
| **帧步进记录**（`FramePacerRecord`） | 2.02 ns/op | 0 B | **0** |
| **Seek 风暴合并**（`SeekCoalesceStorm`） | 9.35 ns/op | 0 B | **0** |
| **GPU 帧交接**（`FrameHandoff`） | 48.08 ns/op | 0 B | **0** |
| **媒体库记忆化查询**（`WelcomeLibraryMemoizedQuery`） | 48.71 ns/op | 0 B | **0** |
| **5,000 部片库 FTS5 检索**（精确 / 拼音 / `S02E03`） | 48.8 µs / 44.9 µs / 86.6 µs | 5.5–7.8 KB | 71–98 |
| **增量扫描媒体库**（500 文件） | 1.01 ms | 811 KB | 8,604 |
| **VFS 分块缓存读取**（32 KiB 顺序 / 随机） | 56.5 GB/s · 55.6 GB/s | 0 B | **0** |
| **本机 IPC 并发打开往返** | 34,110 opens/s（`29.3 µs`） | 3.4 KB | 56 |

#### 原生体积预算（`macOS arm64`）

| 产物 | 实测体积 | 预算上限 |
| --- | ---: | ---: |
| 精简 `BeePlayer` 主二进制 | 58.5 MiB | ≤ 64 MiB |
| 独立 `beeplayer-cli` | 4.76 MiB | ≤ 6 MiB |
| 安装后 `.app` 包（含 LGPL 媒体动态库） | 89.5 MiB | ≤ 100 MiB |
| 压缩 `.dmg` 安装包 | 50.7 MiB | ≤ 55 MiB |

<details>
<summary><strong>在本地复现基准测试</strong></summary>

```sh
# 运行全套核心基准并统计精简二进制体积
go run ./scripts/bench.go -count=3 -benchtime=200ms -size

# 运行真实 libmpv 端到端 1080p60 & 4K60 播放基准（macOS）
go run ./scripts/bench.go -e2e-video -count=1 -benchtime=3x

# 保存基线并启用 CI 预算门禁进行版本对比
go run ./scripts/bench.go -count=6 -benchtime=250ms -size -check-budgets -save baseline.json
go run ./scripts/bench.go -count=6 -benchtime=250ms -size -check-budgets -compare baseline.json
```

</details>

---

## 📄 开源协议

BeePlayer 自身源码采用 **Mozilla Public License 2.0（MPL-2.0）** 协议开源，完整条款见 [`LICENSE`](LICENSE)。

动态链接的媒体库（`libmpv`、`FFmpeg`、`libplacebo`、`libass`、`dav1d` 等）及第三方 Go 依赖各自保留其上游许可协议，详细版本清单、源码归档与 LGPL 重建指引见 [`THIRD_PARTY_LICENSES.md`](THIRD_PARTY_LICENSES.md)。

---

## 🙏 鸣谢

BeePlayer 的诞生离不开众多优秀开源项目、维护者与社区伙伴的鼎力支持，在此致以诚挚谢意：

### 核心框架与运行时
- **[MyGo](https://mygo.run/)**（`github.com/egoist/mygo`）— 跨平台原生 GPU UI 框架、SQLite 与 Glass 视觉插件
- **[moejs](https://github.com/MoeForge/moejs)** — 纯 Go 实现的 ES2023 JavaScript 运行时，驱动 BeePlayer 沙箱化插件平台
- **[purego](https://github.com/ebitengine/purego)** — 支持在 `CGO_ENABLED=0` 下动态调用原生 C 共享库
- **[go-text/typesetting](https://github.com/go-text/typesetting)** 与 **[kubai-icons](https://github.com/kubai087/kubai-icons)** — 高品质文本排版塑形与精美界面图标

### 媒体引擎与色彩管线
- **[mpv / libmpv](https://mpv.io/)** — 高精度、高画质的跨平台核心播放引擎
- **[FFmpeg](https://ffmpeg.org/)** — 强大的音视频解码、媒体探测与 HDR / 杜比视界帧处理框架
- **[libplacebo](https://code.videolan.org/videolan/libplacebo)** — GPU 视频渲染、HDR 色调映射与着色器管线底座
- **[libass](https://github.com/libass/libass)**、**[HarfBuzz](https://harfbuzz.github.io/)**、**[FreeType](https://freetype.org/)** 与 **[FriBidi](https://github.com/fribidi/fribidi)** — 高保真 ASS/SSA 与中日韩多语种字幕渲染
- **[dav1d](https://code.videolan.org/videolan/dav1d)** — 高性能开源 AV1 解码器
- **[mediacommon](https://github.com/bluenviron/mediacommon)** — 纯 Go 媒体协议与码流处理工具库

### 网络存储、AI 与社区生态
- **[Alma](https://github.com/yetone/alma)** — 上游纯 Go Agent Harness 架构与优雅的助手回复正文渲染设计灵感
- **[go-smb2](https://github.com/hirochachacha/go-smb2)** 与 **[pkg/sftp](https://github.com/pkg/sftp)** — 纯 Go SMB2/3 与 SFTP 网络存储客户端支持
- **[yt-dlp](https://github.com/yt-dlp/yt-dlp)** — 通过官方 yt-dlp 插件提供强大的在线视频解析能力
- **[TMDB](https://www.themoviedb.org/)**、**[OMDb](https://www.omdbapi.com/)**、**[豆瓣（Douban）](https://movie.douban.com/)** 与 **[Bangumi](https://bgm.tv/)** — 丰富的影视元数据、海报图库与榜单生态
- **Bee 产品家族与所有社区贡献者** — 感谢每一位提交 Issue、参与 HDR / NAS / 大屏测试、完善翻译并提出宝贵建议的朋友。
