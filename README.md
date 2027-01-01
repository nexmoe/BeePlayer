# BeePlayer

BeePlayer is a cross-platform media player built with Go and MyGo, using libmpv for playback and moejs for the native BeePlayer plugin runtime. The project separates preferences, mpv, rendering, player state, plugins, IPC, platform support and native UI controllers under `internal/`.

Application integration is still in progress: the desktop lifecycle and basic playback wiring exist, but plugin UI hosts and some application actions are not yet integrated.

Drop videos or audio files onto a BeePlayer window to play them. Drop a local `.beeplugin` package to review its details and permissions, then choose **Install** or **Update**. Dropping a plugin alone keeps the current playlist intact.

On desktop, click the BeePlayer logo in the window header or the BeePlayer icon in the system tray (menu bar on macOS) and choose **Enter Big Screen Mode**. Choose **Exit Big Screen Mode** from the same menu to return to the desktop. Both menus also show the installed version and update status. Choose **Check for Updates…** to check now.

New installations include seven sources by default. You can add local folders, S3-compatible storage (including R2), SMB, WebDAV, NFS, SFTP and FTP directly from **Sources**. Upgrading preserves existing connections.

To add a brand, open **Settings → Plugins → Plugin Store** and install its plugin. Alongside Emby, Jellyfin, Plex and fnOS Media, the store offers nine NAS connectors, eight WebDAV cloud storage connectors and three streaming indexes. The streaming indexes open titles on Netflix, Apple TV or Disney+ for playback.

Three optional tools are available under **Plugin Store → Playback**. After installation, open a video and use the **Plugins** menu.

- **[Cast](internal/sourceplugin/bundles/cast/README.md)** plays local files and direct HTTP(S) media links on DLNA, Chromecast and classic AirPlay receivers. Open Cast from the playback controls. On macOS, it also opens the system AirPlay 2 picker for device pairing and playback. Media format support depends on the selected receiver and playback route.
- **[Danmaku](internal/sourceplugin/bundles/danmaku/README.md)** searches Bilibili by title, URL or video ID. Choose a part to load its comments, or paste an exported XML track offline. Adjust timing, opacity and blocked words in the sidebar.
- **[Skip Intro](internal/sourceplugin/bundles/skip-intro/README.md)** lets you mark where an intro ends or credits begin and reuse the timing across episodes. Existing server and chapter markers take priority. Use **Settings → Playback** to choose between a skip button and automatic skipping.

The **Plugin Store** also offers yt-dlp Resolver and HDR Analysis Scopes. Open **Installed** and select the gear on **yt-dlp Resolver** to check the executable version, download an update, specify a custom path or edit playback options. The plugin uses mpv’s ytdl hook when available. On builds without the hook, it can resolve web pages to a single playable stream after a direct open fails.

Home and detail pages can show movie and series title artwork. With TMDB configured, BeePlayer looks for a logo in your app language, then English, then an untagged logo. To use your own artwork, put `clearlogo.png` in the movie or series folder, or place `City-clearlogo.png` beside `City.mkv`, and rescan. Local artwork takes priority. WebP also works.

**Home Charts** is built in and enabled by default. You can turn it off in **Settings → Plugins**. Choose charts from Apple, Douban and Bangumi in **Plugin Settings → Home Charts**. The initial lineup follows your interface language. Opening a title looks for a match in your library and enabled sources.

Developers can package a plugin with `beeplayer-plugin pack`. Use a BeePlayer API manifest, `beeplayer` in scripts, and `window.beeplayer` in WebViews. Declare locale catalogs for translated manifest, settings, and source labels. See the [plugin development guide](skills/beeplayer-plugin-dev/SKILL.md).

Studio is a built-in plugin and starts disabled. Enable it under **Settings → Plugins → Installed** to use the Studio workbench and player review controls.

## Development

Install Go 1.27.4 (as specified in `go.mod`) and the native libraries for your platform.
On Apple Silicon, build the shared libraries in `deps/darwin-arm64` using the
prerequisites in [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md).

```sh
scripts/build_lgpl_macos.sh
```

On Windows or Linux, `go run ./scripts/download_libs.go --help` describes the
development downloads. The downloader writes to `deps/<os>-<arch>`. Use
`LD_LIBRARY_PATH` on Linux or the DLL search path on Windows for an unpackaged
binary. See [the release and store instructions](THIRD_PARTY_LICENSES.md#release-and-store-distribution)
for verified release libraries.

```sh
# MyGo dev, rebuild after 4 seconds without further edits
python3 scripts/dev.py
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-cli --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-plugin --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go test ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go vet ./...
```

MyGo launches **BeePlayer Dev** with its own settings, library, plugins, cache, and IPC endpoint so it can run alongside the installed app. To point `beeplayer-cli` or `beeplayer-plugin` at the running development app, set `MYGO_ENV=development` for that command.

For desktop automation, run `sh scripts/test-desktop.sh` (append `--tv` for big screen). It builds **BeePlayer Test** once outside the checkout, with separate persistent data and IPC. Set `BEEPLAYER_DESKTOP_TEST=1` for CLIs targeting it. On macOS the test window starts at the screen edge unless you set `BEEPLAYER_DEV_WINDOW=normal`. Use a separate worktree for edits that must not trigger Dev reloads.

`beeplayer-cli` sends media and mpv options to the running app over its per-user IPC endpoint, starting a sibling BeePlayer executable when necessary. BeePlayer's desktop MCP server uses Streamable HTTP and is enabled by default. Copy its connection configuration in Settings → AI Assistant → MCP. The plugin CLI checks, tests, loads and watches development directories.

### Localization

Run the same translation checks as CI and release packaging from the repository root.

```sh
CGO_ENABLED=0 go test -count=1 ./internal/i18n/...
```

- Add messages to all four catalogs in `internal/i18n/locales` (`en`, `zh-Hans`, `ja`, `ko`). Use `i18n.T` for UI text, `i18n.Tf` for named ICU arguments and `i18n.In` for an explicit locale. After changing `cli.*` keys, run `go generate ./internal/i18n/cli`.
- Keep bundled plugin translations in each plugin's `locales` directory. Use `$t:key` in the manifest and `beeplayer.i18n.t("key")` in JavaScript. Run `beeplayer-plugin test <dir>` and `beeplayer-plugin pack <dir> -o <file.beeplugin>` before replacing a store archive. The lint also reads archives in `internal/sourceplugin/store` that have no matching source directory in this repository.
- Localize system permission prompts for macOS, iOS and tvOS in `assets/apple/*.lproj/InfoPlist.strings`.

The checks catch missing literal keys, inconsistent placeholders and common hardcoded UI strings. Add a language-switching test for dynamically selected keys. Keep protocol identifiers, persisted values and automation IDs stable.

## Building

For a macOS release bundle, build the pinned libraries first and run
`go run ./scripts/build_macos_app.go -arch arm64 -require-lgpl`. Its signing
step uses an ad hoc signature for local packaging. Store submission uses the
appropriate Apple distribution signing and sandbox configuration.

MyGo reads `mygo.config.ts` and builds the `cmd/beeplayer` package. Use a compatible MyGo CLI to package the application with `mygo build`; platform SDKs, native libraries and signing tools may be required. For Go cross-compilation checks:

```sh
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
```

To put the application and companion CLIs beside one another, build `./cmd/beeplayer`, `./cmd/beeplayer-cli` and `./cmd/beeplayer-plugin` to the same output directory. Use `-ldflags '-X main.Version=... -X main.Commit=... -X main.BuildDate=...'` to set desktop build information.

## License

This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. You can obtain a copy in [LICENSE](LICENSE). See
[THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md) for dependency notices.
