# BeePlayer

BeePlayer is an in-progress cross-platform Go and MyGo rewrite of IINA, using libmpv for playback and moejs for the IINA-compatible plugin runtime. The project separates preferences, mpv, rendering, player state, plugins, IPC, platform support and native UI controllers under `internal/`.

Application integration is still in progress: the desktop lifecycle and basic playback wiring exist, but plugin UI hosts and some application actions are not yet integrated. The current build is not a complete IINA replacement.

## Development

Install Go 1.27.4 (as specified in `go.mod`) and the native libraries needed for the target platform. For example, on Apple Silicon macOS, copy the libraries from an installed IINA:

```sh
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run scripts/download_libs.go --os=darwin --arch=arm64 --from-iina
```

To download libraries instead, omit `--from-iina` and choose `--os=darwin`, `--os=windows` or `--os=linux` and the target `--arch`. Run the script with `--help` for options and platform prerequisites. It writes to `deps/<os>-<arch>` by default. Make the libraries available to the platform loader when running an unpackaged binary; the Linux loader can use `LD_LIBRARY_PATH`. The app also searches `deps/lib`, its executable directory and platform defaults.

```sh
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-cli --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./cmd/beeplayer-plugin --help
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go test ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go vet ./...
```

`beeplayer-cli` sends media and mpv options to the running app over its per-user IPC endpoint, starting a sibling BeePlayer executable when necessary. The plugin CLI creates, packs, links and unlinks IINA-style plugin projects.

## Building

MyGo reads `mygo.config.ts` and builds the `cmd/beeplayer` package. Use a compatible MyGo CLI to package the application with `mygo build`; platform SDKs, native libraries and signing tools may be required. For Go cross-compilation checks:

```sh
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
```

To put the application and companion CLIs beside one another, build `./cmd/beeplayer`, `./cmd/beeplayer-cli` and `./cmd/beeplayer-plugin` to the same output directory. Use `-ldflags '-X main.Version=... -X main.Commit=... -X main.BuildDate=...'` to set desktop build information.
