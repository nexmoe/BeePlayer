<div align="center">
  <a href="https://github.com/nexmoe/BeePlayer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="assets/brand/wordmark-dark.png">
      <source media="(prefers-color-scheme: light)" srcset="assets/brand/wordmark.png">
      <img src="assets/brand/wordmark.png" alt="BeePlayer" height="56">
    </picture>
  </a>

  <p>
    <strong>YouTube &amp; Apple TV–grade intuitive UX, PotPlayer &amp; IINA–level feature completeness, and Infuse-class scraping — all in one pure-native GPU media player.</strong>
  </p>

  <p>
    <a href="https://github.com/nexmoe/BeePlayer/releases"><img src="https://img.shields.io/github/v/release/nexmoe/BeePlayer?color=f5b400&labelColor=151515&logo=github&label=Release" alt="Latest Release" /></a>
    <a href="https://github.com/nexmoe/BeePlayer/stargazers"><img src="https://img.shields.io/github/stars/nexmoe/BeePlayer?color=f5b400&labelColor=151515&logo=github&label=Stars" alt="GitHub Stars" /></a>
    <a href="https://github.com/nexmoe/BeePlayer/releases"><img src="https://img.shields.io/github/downloads/nexmoe/BeePlayer/total?color=369eff&labelColor=151515&logo=github&label=Downloads" alt="Downloads" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MPL--2.0-369eff?labelColor=151515" alt="MPL-2.0 License" /></a>
    <img src="https://img.shields.io/badge/Platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android%20%7C%20TV-222222?labelColor=151515" alt="Supported Platforms" />
  </p>

  <p>
    <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
  </p>

  <p>
    <a href="#-features--why-beeplayer">Features</a> ·
    <a href="#-quick-start">Quick Start</a> ·
    <a href="#-plugin-ecosystem">Plugins</a> ·
    <a href="#-cli--mcp-automation">CLI &amp; MCP</a> ·
    <a href="#-development--building">Development</a> ·
    <a href="#-benchmarks--performance">Benchmarks</a> ·
    <a href="#-acknowledgments">Acknowledgments</a>
  </p>

  <br />
  <img src="assets/screenshots/home.webp" alt="BeePlayer Home screen with Hero Spotlight and Continue Watching" width="94%" />
  <br />
  <sub><em>BeePlayer Cinema Home — Hero Spotlight, Continue Watching, and multi-source library rendered with a pure-native GPU UI (shown with sample demo media).</em></sub>
</div>

---

**BeePlayer** is a high-performance, cross-platform open-source media player powered by a pure-native GPU UI and hardware-accelerated rendering — built for **macOS, Windows, Linux, iOS, Android, and TV**.

Designed to deliver the effortless, intuitive experience of **YouTube and Apple TV**, the power-user depth and format completeness of **PotPlayer and IINA**, and the multi-source scraping and poster wall curation of **Infuse**, BeePlayer unites instant local playback, NAS / cloud / media-server streaming, an interactive **AI Video Assistant**, a **10-foot Big Screen Mode**, a **Plugin Store**, and an optional **Studio Pro Review** workbench — fast, lightweight, and free of web-wrapper bloat.

---

## ⚡ Quick Start

### 1. Install BeePlayer

Download the latest signed build for your platform from [**GitHub Releases**](https://github.com/nexmoe/BeePlayer/releases):

| Platform | Package | Highlights |
| --- | --- | --- |
| **macOS** | `.dmg` (Apple Silicon & Intel) | Native Metal/EDR HDR, Liquid Glass icon, AirPlay 2 picker, iCloud Sync |
| **Windows** | Installer / Portable (`amd64` / `arm64`) | Direct3D 11 / Vulkan HDR, hardware decoding, system tray |
| **Linux** | AppImage / `.deb` / `.rpm` | Wayland & X11 GPU rendering, system `libmpv2` / `ffmpeg` integration |
| **Mobile & TV** | iOS / iPadOS / Android / Android TV / Apple TV | Single-window adaptive Cinema UI, spatial focus & gamepad/remote support |

> [!TIP]
> **Star this repository** to stay notified on new releases, HDR pipeline updates, and official plugins.

### 2. Play Instantly

- **Drag & drop** any video or audio file directly onto a BeePlayer window to play right away — the player window stays completely decoupled from background library scanning for instant startup.
- **Drop a `.beeplugin` package** onto BeePlayer to inspect its manifest and requested permissions, then click **Install** or **Update** without interrupting your current playlist.
- **Open from terminal** using the companion CLI:

```sh
beeplayer-cli ~/Movies/sample.mkv
beeplayer-cli --big-screen https://example.com/stream.m3u8
```

### 3. Connect Your Media Library

New installations ship with **7 built-in protocols** ready to use under **Sources**:

- **Local Folders**, **S3 / Cloudflare R2**, **SMB (SMB2/3)**, **WebDAV**, **NFS (NFSv3)**, **SFTP**, and **FTP / FTPS**

To connect a media server, NAS brand, cloud drive, or playback add-on, open **Settings → Plugins → Plugin Store** and install with one click (Emby, Jellyfin, Plex, fnOS Media, Synology, QNAP, UGREEN, ZSpace, Danmaku, Cast, Skip Intro, yt-dlp Resolver, HDR Analysis Scopes, and more).

### 4. Switch to Big Screen Mode

On desktop, click the **BeePlayer logo** in the window header or the **tray / menu bar icon**, then choose **Enter Big Screen Mode** for a 10-foot living-room UI with keyboard, TV remote, and gamepad controls. Choose **Exit Big Screen Mode** from the same menu to return.

---

## ✨ Features & Why BeePlayer

### 1. Pure Native GPU Performance — Zero Electron Overhead

Unlike web-wrapped players, BeePlayer renders its entire interface — Home Spotlight, poster wall, detail pages, cinema player controls, AI sidebar, and settings — directly on the GPU via **MyGo** (Metal on macOS/iOS, Direct3D 11 on Windows, OpenGL/Vulkan on Linux/Android) with **`CGO_ENABLED=0`** pure Go core services.

- **Decoupled instant playback**: Opening a local file from Finder, Explorer, or CLI launches directly into playback without waking library scanners or scrapers.
- **LGPL-compliant media stack**: Powered by dynamically linked, user-replaceable `libmpv`, `FFmpeg`, `libplacebo`, `libass`, and `dav1d`, verified with automated LGPL audits.
- **Benchmarked efficiency**: Sub-millisecond cold application init, zero-allocation frame pacing, and instant FTS5 library queries across thousands of items.

### 2. True Cross-Platform HDR10+ & Dolby Vision Pipeline

Built around `libmpv` (`vo=gpu-next`) and `libplacebo`, BeePlayer delivers accurate color management and native high-dynamic-range output across desktop and mobile displays.

- **Dolby Vision & HDR10+**: Pure-Go HEVC NAL 62 RPU sniffing (Profiles 4/5/7/8), hardware decoding (VideoToolbox, D3D11VA/DXVA2, VA-API/NVDEC, MediaCodec), and HDR-aware tone mapping.
- **Rich format & subtitle mastery**: Supports virtually every container and lossless audio track (ProRes, HEVC, AV1, TrueHD Atmos, DTS-HD MA, FLAC, DSD), CJK/ASS/SSA/PGS subtitles, Retina seek thumbnail previews, and online subtitle search (OpenSubtitles, Assrt, Shooter).

### 3. Unified Poster Wall, Mount-Free VFS & Smart Scraping

Turn scattered local drives, NAS shares, S3/R2 buckets, and media servers into one cohesive personal cinema without cluttering your storage folders.

<div align="center">
  <img src="assets/screenshots/library.webp" alt="BeePlayer Media Library Poster Wall with 4K, Dolby Vision, HDR10+, and HLG badges" width="48%" />
  <img src="assets/screenshots/detail.webp" alt="BeePlayer Series Detail Page with full-bleed backdrop, episode list, and match lock" width="48%" />
</div>

- **Mount-free VFS + local HTTP Range gateway**: Stream smoothly over SMB, WebDAV, NFS, SFTP, FTP, and S3/R2 with block-level LRU read-ahead caching and automatic reconnects.
- **Multi-source metadata & local artwork priority**: Built-in scrapers (TMDB, OMDb, Douban, Bangumi) plus read-only NFO support. Place `clearlogo.png` (or `<Title>-clearlogo.png` / `.webp`) beside your media to override artwork locally without touching seed folders.
- **Instant global search**: SQLite FTS5 index supporting exact match, Pinyin, initials, typo tolerance, year, and `SxxExx` episode lookups.
- **Offline downloads with automatic local hit**: Download remote episodes/movies with concurrent resumable transfers and sidecar subtitles; playback automatically uses the local copy while syncing progress back.
- **Built-in Home Charts**: Curated rankings from Apple, Douban, and Bangumi (configurable under **Settings → Plugins → Home Charts**) that match titles directly against your library and enabled sources.

### 4. Built-in AI Video Assistant & Native Media Tools

Chat directly alongside playback with a video-aware AI sidebar built for learning, research, and deep film analysis — no uploading files to third-party web tools.

<div align="center">
  <img src="assets/screenshots/player-ai.webp" alt="BeePlayer Dolby Vision playback with Cinema OSC and AI Assistant sidebar with clickable timestamps" width="94%" />
</div>

- **Video-native workflows**: One-click **Video Overview**, **FAQ**, **Mind Map**, translation, and multi-turn Q&A with clickable timestamp pills (`beeplayer://seek?t=...`) that jump playback to the exact moment.
- **Native media tools**: The assistant can inspect video metadata, search and read transcripts, capture key frames, and interact with playback and library tools with transparent activity timelines.
- **Flexible model & CLI backends**:
  - **BYOK & local models**: Connect OpenAI, Anthropic, Google, DeepSeek, OpenRouter, Azure, OpenAI-compatible gateways, or local **Ollama / LM Studio** endpoints (credentials stored in OS keychain).
  - **Local Coding CLI auto-discovery**: Reuse existing local CLIs (Claude Code, Codex CLI, Gemini CLI, etc.) via ACP without extra API keys.
  - **MCP & Skills**: Connect external Stdio/SSE/Streamable HTTP MCP servers and drop in `SKILL.md` skills for custom workflows.

### 5. 10-Foot Big Screen Mode & Seamless Cross-Device Sync

One interface that adapts effortlessly from a desktop window to an iPhone/iPad, Android device, or living-room TV.

<div align="center">
  <img src="assets/screenshots/bigscreen.webp" alt="BeePlayer 10-Foot Big Screen Mode with spatial focus and keyboard/gamepad legend" width="94%" />
</div>

- **True 10-foot living-room UX**: Spatial focus navigation, enlarged TV typography and overscan-safe controls, progressive tap/shuttle seeking, and full support for keyboards, TV remotes, and Xbox/PlayStation/Switch gamepads.
- **Sync v2 (Local-First & End-to-End Encrypted)**:
  - **iCloud CloudKit** zero-config automatic sync across macOS, iOS, iPadOS, and tvOS.
  - **Encrypted `.beebackup` archives** for free, private cross-platform migration on Windows, Linux, and Android.
  - **Scrape once, instant poster wall everywhere**: Syncs watch progress, favorites, sources, scraped library indexes, portable settings, plugin lists, and E2EE credentials without ever uploading video or image binaries.

### 6. Sandboxed Plugin Platform & Official Plugin Store

Extend BeePlayer safely with a pure-Go ES2023 JavaScript runtime (**moejs** — no JIT, no Node.js runtime required) featuring permission review before installation, lazy activation events, and native SDUI + bridged WebView UI slots.

<div align="center">
  <img src="assets/screenshots/plugins.webp" alt="BeePlayer Official Plugin Store with Emby, Jellyfin, Plex, fnOS Media, and NAS connectors" width="94%" />
</div>

<details>
<summary><strong>Browse the Official Plugin Store Catalog (30+ bundled plugins)</strong></summary>

- **Media Servers**: Emby, Jellyfin, Plex, fnOS Media
- **NAS Connectors (9)**: Synology, QNAP, UGREEN Theater, ZSpace Video, TerraMaster, HIKSEMI NAS, Xiaomi Smart Storage, HUAWEI Home Storage, Lenovo Home Storage
- **WebDAV Cloud Drives (8)**: 123Pan, PikPak, Jianguoyun, Nextcloud, pCloud, Koofr, InfiniCLOUD, Yandex Disk
- **Streaming Indexes & Catalogs**: Netflix, Apple TV, Disney+, Bilibili PGC, Douban Watch History, Home Charts
- **Playback Enhancements**:
  - **[Cast](internal/sourceplugin/bundles/cast/README.md)** — Cast local files and HTTP(S) streams to DLNA, Chromecast, classic AirPlay, and macOS AirPlay 2.
  - **[Danmaku](internal/sourceplugin/bundles/danmaku/README.md)** — Search Bilibili comments by title/URL/ID or import XML tracks offline with timing, opacity, and keyword filters.
  - **[Skip Intro](internal/sourceplugin/bundles/skip-intro/README.md)** — Mark intro/outro timestamps and reuse them across episodes (auto-skip or button prompt), respecting server and chapter markers.
  - **yt-dlp Resolver** — Resolve web video URLs via mpv's ytdl hook or fallback resolver, with built-in version check and custom binary path support.
  - **HDR Analysis Scopes** — Real-time GPU luminance, waveform, and gamut diagnostics.

</details>

### 7. Studio Pro Review & Color Grading Workbench (Free & Open Source)

Enable the built-in **Studio** plugin under **Settings → Plugins → Installed** to unlock a dedicated professional review and local culling suite — completely isolated from your movie library and permanently free under MPL-2.0.

<div align="center">
  <img src="assets/screenshots/studio.webp" alt="BeePlayer Studio Pro Review HUD with ProRes 422 HQ, Sony S-Log3 LUT pipeline, Video Scopes, LUFS Audio Meters, and A/B Wipe comparison" width="94%" />
</div>

- **Color-accurate monitoring & real-time LUTs**: Load `.cube` and `.3dl` technical/creative LUTs (Rec.709, Sony S-Log3, Canon C-Log, Apple Log, etc.) with transparent color pipeline readouts.
- **Professional review tools**: SMPTE timecode, J/K/L shuttle & true frame-by-frame stepping, aspect-ratio & action-safe guides (`2.39:1`, `9:16`, etc.), pixel zoom & loupe, A/B wipe / side-by-side / difference comparison, and frame-level vector annotations.
- **Real-time scopes & metering**: GPU **Video Scopes** (Luma Waveform, RGB Parade, Vectorscope, RGB Histogram, False Color, CIE 1931 xy Gamut, HDR Nits) and multi-channel **EBU R128 LUFS / dBFS Audio Meters** with Solo/Mute.
- **Non-destructive culling & NLE export**: Rate clips, mark In/Out subclips, and export directly to **FCPXML**, **Premiere XML**, **CMX 3600 EDL**, **DaVinci Resolve CSV**, **OTIO JSON**, or standalone HTML review reports without modifying original camera footage.

### Built for Every Workflow

| Scenario | How BeePlayer Helps |
| --- | --- |
| **Daily Cinema & HDR** | Instant local playback with native Dolby Vision / HDR10+ tone mapping, CJK/ASS subtitles, and zero Electron memory footprint. |
| **NAS & Cloud Collectors** | Connect SMB, WebDAV, S3/R2, Jellyfin, Emby, or Plex in one unified poster wall with offline caching and Sync v2. |
| **Living Room & TV** | Switch to 10-foot Big Screen Mode with spatial focus, gamepad/remote controls, and Cast/AirPlay 2 output. |
| **Learning & Research** | Ask the AI sidebar to summarize lectures, extract timestamped takeaways, inspect frames, or query connected MCP tools. |
| **Filmmakers & Colorists** | Review ProRes/Log camera cards with `.cube` LUTs, GPU scopes, LUFS meters, A/B wipe, and lossless NLE exports. |

---

## 🧩 Plugin Ecosystem & Developer Tooling

Developers can build and distribute `.beeplugin` packages using the BeePlayer v2 API (`beeplayer` in scripts, `window.beeplayer` in WebViews, `$t:key` i18n catalogs, and declarative SDUI slots):

```sh
beeplayer-plugin new my-plugin
beeplayer-plugin check ./my-plugin
beeplayer-plugin test ./my-plugin
beeplayer-plugin pack ./my-plugin -o my-plugin.beeplugin
```

Read the complete [Plugin Development Guide](skills/beeplayer-plugin-dev/SKILL.md) to get started.

---

## 🤖 CLI & MCP Automation

- **`beeplayer-cli`**: Controls the running BeePlayer instance (or launches it on demand) over a per-user IPC endpoint, passing media paths, playlist items, Big Screen mode, and mpv options.
- **Built-in Desktop MCP Server**: Exposes BeePlayer's player, library, sources, plugins, and settings over **Streamable HTTP** (enabled by default). Copy the ready-to-paste client configuration from **Settings → AI Assistant → MCP** to let Claude, Codex, Cursor, or your own agents control playback and search your library.

---

## 🛠️ Development & Building

<details>
<summary><strong>Prerequisites, Local Dev, Testing, Localization & Packaging</strong></summary>

### Prerequisites

Install **Go 1.27.4** (as specified in [`go.mod`](go.mod)) and the native media libraries for your platform.

- **Apple Silicon (macOS)**: Build the pinned LGPL shared libraries into `deps/darwin-arm64` (see [`THIRD_PARTY_LICENSES.md`](THIRD_PARTY_LICENSES.md) for prerequisites):

  ```sh
  scripts/build_lgpl_macos.sh
  ```

- **Windows & Linux**: Inspect development download options via:

  ```sh
  go run ./scripts/download_libs.go --help
  ```

  Libraries are written to `deps/<os>-<arch>`. Set `LD_LIBRARY_PATH` (Linux) or the DLL search path (Windows) when running unpackaged binaries. See [release and store distribution instructions](THIRD_PARTY_LICENSES.md#release-and-store-distribution) for verified LGPL release builds.

### Running & Testing Locally

```sh
# Launch BeePlayer Dev via MyGo with hot reload (isolated profile, library, and IPC)
python3 scripts/dev.py

# Inspect companion CLIs
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-cli --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-plugin --help

# Run Go test suite and vet
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go test ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go vet ./...
```

- Set `MYGO_ENV=development` when targeting the running **BeePlayer Dev** instance from `beeplayer-cli` or `beeplayer-plugin`.
- For isolated desktop automation and Big Screen tests, run `sh scripts/test-desktop.sh` (append `--tv` for Big Screen) and set `BEEPLAYER_DESKTOP_TEST=1` for CLI commands targeting **BeePlayer Test**.

### Localization

BeePlayer ships in 4 languages (`en`, `zh-Hans`, `ja`, `ko`) under `internal/i18n/locales`. Run the CI translation checks locally:

```sh
CGO_ENABLED=0 go test -count=1 ./internal/i18n/...
```

- Use `i18n.T`, `i18n.Tf`, and `i18n.In` for UI strings. After editing `cli.*` keys, run `go generate ./internal/i18n/cli`.
- Keep bundled plugin translations in each plugin's `locales/` directory using `$t:key` and `beeplayer.i18n.t("key")`.
- Localize Apple system permission prompts in `assets/apple/*.lproj/InfoPlist.strings`.

### Building & Cross-Compilation

```sh
# macOS LGPL release bundle
go run ./scripts/build_macos_app.go -arch arm64 -require-lgpl

# Cross-compilation checks (CGO_ENABLED=0)
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
```

MyGo reads [`mygo.config.ts`](mygo.config.ts) to package `./cmd/beeplayer` via `mygo build`. Place `./cmd/beeplayer`, `./cmd/beeplayer-cli`, and `./cmd/beeplayer-plugin` in the same output directory, optionally injecting build metadata with `-ldflags '-X main.Version=... -X main.Commit=... -X main.BuildDate=...'`.

</details>

---

## 📊 Benchmarks & Performance

BeePlayer treats latency, frame pacing, memory allocations, and binary size as first-class engineering budgets guarded by CI.

### Key Performance Optimizations

- **Zero-allocation hot paths (CI-enforced)**: Render frame pacing (`FramePacerRecord`), library memoized queries (`WelcomeLibraryMemoizedQuery`), seek storm coalescing (`SeekCoalesceStorm`), VFS block cache reads, UTF-8 subtitle encoding detection, and the diagnostic ring buffer all run at **`0 B/op · 0 allocs/op`**.
- **Zero-copy GPU presentation**: Native `IOSurface` / `CAMetalLayer` (macOS), DXGI SharedTexture / DirectComposition (Windows), and Wayland subsurface (Linux) paths keep decoded frames on the GPU without CPU readback.
- **Lazy, decoupled startup**: Double-clicking a local video opens playback directly without waking the SQLite library, VFS HTTP gateway, scrapers, or lazy plugins (`activationEvents`).
- **Fast SQLite WAL + FTS5 catalog**: Single-query WAL reads, lazy episode loading for large series catalogs, pre-indexed Pinyin/trigram search, and two-tier memory/disk LRU caches for artwork and seek thumbnails.
- **Automated regression & size gates**: `scripts/bench.go -check-budgets` enforces a strict 25% regression ceiling across timing, allocations, throughput, and stripped binary sizes (plus strict `0 allocs/op` invariants).

### Apple Silicon Baseline Measurements

Measured on **Apple M5 Pro** (18 logical CPUs, macOS 27.3, `darwin/arm64`), **Go 1.27.4**, **libmpv v0.41.0**, and **FFmpeg 9.0.2** (`hwdec=videotoolbox`, CGL/IOSurface at 1920×1080@2× = 3840×2160).

#### End-to-End `libmpv` Playback Latency & 4K60 Pacing

| Source (60 fps) | Warm Reopen TTFF | Cold Core TTFF | Keyframe Seek | Exact Frame Seek |
| --- | ---: | ---: | ---: | ---: |
| **1080p60 H.264** | 47.7 ms | 49.7 ms | 16.2 ms | 72.0 ms |
| **4K60 HEVC** | 64.9 ms | 64.5 ms | 20.5 ms | 127.4 ms |

> **4K60 Steady-State Pacing**: **60.00 fps** (`estimated-vf-fps`) with **0** dropped frames, **0** decoder drops, **0** VO delays, and **0** janky frame calls — GPU frame handoff latency **0.29 µs** (p50) / **0.71 µs** (p99).

#### Core Subsystems & Throughput

| Subsystem / Benchmark | Latency / Throughput | Memory | Allocs |
| --- | ---: | ---: | ---: |
| **Cold app init** (`NewApplicationCold`) | 0.33 ms | 17.7 KB | 150 |
| **Frame pacing record** (`FramePacerRecord`) | 2.02 ns/op | 0 B | **0** |
| **Seek storm coalescing** (`SeekCoalesceStorm`) | 9.35 ns/op | 0 B | **0** |
| **GPU frame handoff** (`FrameHandoff`) | 48.08 ns/op | 0 B | **0** |
| **Memoized library query** (`WelcomeLibraryMemoizedQuery`) | 48.71 ns/op | 0 B | **0** |
| **FTS5 search · 5,000 items** (Exact / Pinyin / `S02E03`) | 48.8 µs / 44.9 µs / 86.6 µs | 5.5–7.8 KB | 71–98 |
| **Incremental library scan** (500 files) | 1.01 ms | 811 KB | 8,604 |
| **VFS block cache** (32 KiB warm sequential / random) | 56.5 GB/s · 55.6 GB/s | 0 B | **0** |
| **Local IPC open roundtrip** (parallel) | 34,110 opens/s (`29.3 µs`) | 3.4 KB | 56 |

#### Native Package Size Budgets (`macOS arm64`)

| Artifact | Measured | Budget Ceiling |
| --- | ---: | ---: |
| Stripped `BeePlayer` binary | 58.5 MiB | ≤ 64 MiB |
| Stripped `beeplayer-cli` | 4.76 MiB | ≤ 6 MiB |
| Installed `.app` bundle (with LGPL media dylibs) | 89.5 MiB | ≤ 100 MiB |
| Compressed `.dmg` installer | 50.7 MiB | ≤ 55 MiB |

<details>
<summary><strong>Reproduce benchmarks locally</strong></summary>

```sh
# Full suite + stripped native binary size check
go run ./scripts/bench.go -count=3 -benchtime=200ms -size

# Real libmpv end-to-end 1080p60 & 4K60 video playback benchmark (macOS)
go run ./scripts/bench.go -e2e-video -count=1 -benchtime=3x

# Compare candidate revision against saved baseline with CI budget enforcement
go run ./scripts/bench.go -count=6 -benchtime=250ms -size -check-budgets -save baseline.json
go run ./scripts/bench.go -count=6 -benchtime=250ms -size -check-budgets -compare baseline.json
```

</details>

---

## 📄 License

BeePlayer's own source code is licensed under the **Mozilla Public License 2.0 (MPL-2.0)**. See [`LICENSE`](LICENSE) for full terms.

Dynamically linked media libraries (`libmpv`, `FFmpeg`, `libplacebo`, `libass`, `dav1d`, etc.) and third-party Go modules retain their respective upstream licenses. See [`THIRD_PARTY_LICENSES.md`](THIRD_PARTY_LICENSES.md) for complete notices, source archives, and LGPL rebuild instructions.

---

## 🙏 Acknowledgments

BeePlayer stands on the shoulders of extraordinary open-source projects, maintainers, and communities. Sincere thanks to:

### Core Runtime & UI
- **[MyGo](https://mygo.run/)** (`github.com/egoist/mygo`) — Native GPU-accelerated cross-platform UI framework, SQLite, and Glass plugins
- **[moejs](https://github.com/MoeForge/moejs)** — Pure Go ES2023 JavaScript runtime powering BeePlayer's sandboxed plugin platform
- **[purego](https://github.com/ebitengine/purego)** — Dynamic C library bindings enabling `CGO_ENABLED=0` cross-platform builds
- **[go-text/typesetting](https://github.com/go-text/typesetting)** & **[kubai-icons](https://github.com/kubai087/kubai-icons)** — Crisp text shaping and UI iconography

### Media Engine & Color Pipeline
- **[mpv / libmpv](https://mpv.io/)** — High-precision cross-platform media playback engine
- **[FFmpeg](https://ffmpeg.org/)** — Multimedia decoding, container probing, and HDR/Dolby Vision frame processing
- **[libplacebo](https://code.videolan.org/videolan/libplacebo)** — GPU video rendering, HDR tone mapping, and custom shader pipeline
- **[libass](https://github.com/libass/libass)**, **[HarfBuzz](https://harfbuzz.github.io/)**, **[FreeType](https://freetype.org/)**, and **[FriBidi](https://github.com/fribidi/fribidi)** — Accurate ASS/SSA and CJK subtitle rendering
- **[dav1d](https://code.videolan.org/videolan/dav1d)** — Fast, open-source AV1 decoding
- **[mediacommon](https://github.com/bluenviron/mediacommon)** — Pure Go media protocol and bitstream utilities

### Networking, AI & Ecosystem
- **[Alma](https://github.com/yetone/alma)** — Upstream Go Agent Harness architecture and calm-article assistant prose design
- **[go-smb2](https://github.com/hirochachacha/go-smb2)** & **[pkg/sftp](https://github.com/pkg/sftp)** — Pure Go SMB2/3 and SFTP network storage support
- **[yt-dlp](https://github.com/yt-dlp/yt-dlp)** — Optional online video resolution through the official yt-dlp plugin
- **[TMDB](https://www.themoviedb.org/)**, **[OMDb](https://www.omdbapi.com/)**, **[Douban](https://movie.douban.com/)**, and **[Bangumi](https://bgm.tv/)** — Media metadata, artwork, and chart ecosystems
- **The Bee Family & Community** — Everyone who filed bug reports, tested HDR/NAS/TV builds, translated strings, and shared feedback to shape BeePlayer 2.0.
