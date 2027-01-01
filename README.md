# BeePlayer

BeePlayer is a cross-platform media player built with Go and MyGo, using libmpv for playback and moejs for the native BeePlayer plugin runtime. The project separates preferences, mpv, rendering, player state, plugins, IPC, platform support and native UI controllers under `internal/`.

Application integration is still in progress: the desktop lifecycle and basic playback wiring exist, but plugin UI hosts and some application actions are not yet integrated.

Local folders and standard network sources are available out of the box. Install media server connectors, the yt-dlp Resolver, and HDR Analysis Scopes under **Settings → Plugins**. Open **Installed** and select the gear on **yt-dlp Resolver** to check the executable version, download an update, specify a custom path or edit playback options. The plugin uses mpv’s ytdl hook when available. On builds without the hook, it can resolve web pages to a single playable stream after a direct open fails.

Home and detail pages can show movie and series title artwork. With TMDB configured, BeePlayer looks for a logo in your app language, then English, then an untagged logo. To use your own artwork, put `clearlogo.png` in the movie or series folder, or place `City-clearlogo.png` beside `City.mkv`, and rescan. Local artwork takes priority. WebP also works.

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
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 dev
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-cli --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-plugin --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go test ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go vet ./...
```

MyGo launches **BeePlayer Dev** with its own settings, library, plugins, cache, and IPC endpoint so it can run alongside the installed app. To point `beeplayer-cli` or `beeplayer-plugin` at the running development app, set `MYGO_ENV=development` for that command.

`beeplayer-cli` sends media and mpv options to the running app over its per-user IPC endpoint, starting a sibling BeePlayer executable when necessary. BeePlayer's desktop MCP server uses Streamable HTTP and is enabled by default. Copy its connection configuration in Settings → AI Assistant → MCP. The plugin CLI checks, tests, loads and watches development directories.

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
