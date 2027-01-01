# BeePlayer

BeePlayer is an in-progress cross-platform Go and MyGo rewrite of IINA, using libmpv for playback and moejs for the native BeePlayer plugin runtime. The project separates preferences, mpv, rendering, player state, plugins, IPC, platform support and native UI controllers under `internal/`.

Application integration is still in progress: the desktop lifecycle and basic playback wiring exist, but plugin UI hosts and some application actions are not yet integrated. The current build is not a complete IINA replacement.

BeePlayer's ten native source adapters are available as soon as the app opens, including for sources saved in older versions. The Sources page also shows source plugins available to install. Choosing one installs or enables it on demand and continues to its configuration or saved source. The plugin store also offers downloadable extensions such as the yt-dlp resolver and HDR scopes.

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
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-cli --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-plugin --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go test ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go vet ./...
```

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
