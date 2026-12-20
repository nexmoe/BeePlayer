package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

// surface: macOS CLI, Unix socket, URL dispatch and live libmpv.
func TestCLIURLAndInspectorE2E(t *testing.T) {
	t.Run("user opens a file and streamed audio from the CLI and opens both URL schemes", func(t *testing.T) {
		// Given an isolated app, a real Unix socket, the compiled CLI and libmpv.
		if runtime.GOOS != "darwin" {
			t.Skip("requires macOS")
		}
		const media = "/tmp/beeplayer-demo.mp4"
		if _, err := os.Stat(media); err != nil {
			t.Skipf("missing E2E media: %v", err)
		}
		useBundledLibMPV(t)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cli := buildE2ECLI(t, ctx)
		socketDir, err := os.MkdirTemp("/tmp", "bee-cli-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
		t.Setenv("XDG_RUNTIME_DIR", socketDir)
		app, err := NewApplication(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.Shutdown() })
		watchLater := t.TempDir()
		if err := app.Config.Set(config.KeyEnableAdvancedSettings, true); err != nil {
			t.Fatal(err)
		}
		if err := app.Config.Set(config.KeyUserOptions, [][]string{
			{"config", "no"}, {"vo", "null"}, {"ao", "null"}, {"watch-later-dir", watchLater},
		}); err != nil {
			t.Fatal(err)
		}
		app.IPC, err = ipc.Listen("", func(ctx context.Context, req ipc.OpenRequest, input io.Reader) (ipc.Session, error) {
			if !req.Stdin {
				return app.openRequest(req)
			}
			stream, err := newInputStream(input)
			if err != nil {
				return ipc.Session{}, err
			}
			req.Stdin = false
			req.Files = replaceStdin(req.Files, stream.url)
			session, err := app.openRequest(req)
			if err != nil || session.Done == nil {
				stream.Close()
				return session, err
			}
			go func() {
				select {
				case <-session.Done:
				case <-ctx.Done():
				}
				stream.Close()
			}()
			return session, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		run := func(stdin io.Reader, args ...string) {
			t.Helper()
			cmd := exec.CommandContext(ctx, cli, args...)
			cmd.Stdin = stdin
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("CLI %v: %v\n%s", args, err, output)
			}
		}

		// When the user opens the demo with mute and inspects the playing file.
		run(nil, media, "--mpv-mute=yes")
		core := app.Players.Active()
		waitForPlayback(t, core, func(s player.Snapshot) bool {
			rate, _ := core.MPV.GetInt("video-bitrate")
			return s.Position > 0.2 && rate > 0
		})
		// Then the requested option is live, media telemetry is populated, and
		// the Inspector finds the exact watch-later file written by mpv.
		if muted, err := core.MPV.GetFlag("mute"); err != nil || !muted {
			t.Fatalf("mute = %t, %v", muted, err)
		}
		if err := core.MPV.WriteWatchLaterConfig(); err != nil {
			t.Fatal(err)
		}
		stats := core.ReadInspector()
		info, err := os.Stat(media)
		if err != nil {
			t.Fatal(err)
		}
		if stats.CurrentURL != media || stats.VideoWidth <= 0 || stats.FileSize != info.Size() ||
			stats.VideoDecoder == "" || stats.AudioDecoder == "" || stats.PixelFormat == "" || stats.FPS <= 0 ||
			stats.VideoBitrate <= 0 || stats.AudioBitrate <= 0 || stats.SampleRate <= 0 || stats.Channels == "" {
			t.Fatalf("live inspector for %s: %dx%d, %d bytes, %s / %s, format %s, %.2f fps, bit rates %d/%d, audio %d Hz %s",
				stats.CurrentURL, stats.VideoWidth, stats.VideoHeight, stats.FileSize, stats.VideoDecoder, stats.AudioDecoder,
				stats.PixelFormat, stats.FPS, stats.VideoBitrate, stats.AudioBitrate, stats.SampleRate, stats.Channels)
		}
		data, err := os.ReadFile(filepath.Join(watchLater, stats.WatchLaterHash))
		if err != nil || !strings.Contains(string(data), "start=") || stats.WatchLaterContents != string(data) {
			t.Fatalf("watch later (%s): %q (%v), inspector %q", stats.WatchLaterHash, data, err, stats.WatchLaterContents)
		}

		// When an online subtitle is selected, the save action can identify it
		// from the actual track list and recover its original filename.
		downloadDir, err := os.MkdirTemp("", "beeplayer-subtitles-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(downloadDir) })
		subtitlePath := filepath.Join(downloadDir, "demo.srt")
		if err := os.WriteFile(subtitlePath, []byte("1\n00:00:00,000 --> 00:00:04,000\nDemo subtitle\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := core.LoadExternalSubtitle(subtitlePath); err != nil {
			t.Fatal(err)
		}
		waitForPlayback(t, core, func(s player.Snapshot) bool {
			for _, track := range s.SubTracks {
				if track.ID == s.SID && track.ExternalFilename == subtitlePath {
					return true
				}
			}
			return false
		})
		if path, err := core.DownloadedSubtitlePath(); err != nil || path != subtitlePath {
			t.Fatalf("selected downloaded subtitle = %q (%v)", path, err)
		}

		// When browser-style URLs reach the CLI they dispatch through the same app.
		for _, link := range []struct {
			raw   string
			speed float64
		}{
			{"beeplayer://weblink?mpv_speed=1.5&url=" + url.QueryEscape(media), 1.5},
			{"iina://open?new_window=1&url=" + url.QueryEscape(media), 1},
		} {
			run(nil, link.raw)
			core = app.Players.Active()
			waitForPlayback(t, core, func(s player.Snapshot) bool { return s.Position > 0 })
			if speed, err := core.MPV.GetDouble("speed"); err != nil || speed != link.speed || core.Info.Snapshot().CurrentURL != media {
				t.Fatalf("deep link %s: speed %.2f (%v), media %q", link.raw, speed, err, core.Info.Snapshot().CurrentURL)
			}
		}

		// A permanent-delete binding removes only the current disposable file.
		disposable := filepath.Join(t.TempDir(), "delete-me.mp4")
		contents, err := os.ReadFile(media)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(disposable, contents, 0600); err != nil {
			t.Fatal(err)
		}
		run(nil, disposable, "--mpv-mute=yes")
		core = app.Players.Active()
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.Position > 0 })
		if !app.handleCommand(core, "delete-current-file-hard") {
			t.Fatal("permanent-delete binding was not handled")
		}
		if _, err := os.Stat(disposable); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("temporary media still exists: %v", err)
		}
		if count, err := core.MPV.GetInt("playlist-count"); err != nil || count != 0 {
			t.Fatalf("playlist after deletion = %d (%v)", count, err)
		}

		// When the user pipes WAV data, the CLI stays connected through EOF.
		const sampleRate, seconds = 8000, 2
		pcm := make([]byte, sampleRate*seconds*2)
		var wav bytes.Buffer
		wav.WriteString("RIFF")
		_ = binary.Write(&wav, binary.LittleEndian, uint32(36+len(pcm)))
		wav.WriteString("WAVEfmt ")
		_ = binary.Write(&wav, binary.LittleEndian, []uint32{16, 1<<16 | 1, sampleRate, sampleRate * 2, 16<<16 | 2})
		wav.WriteString("data")
		_ = binary.Write(&wav, binary.LittleEndian, uint32(len(pcm)))
		wav.Write(pcm)
		played := make(chan struct{}, 1)
		off := app.Players.OnCoreCreated(func(c *player.Core) {
			c.Info.OnChange(func() {
				if sn := c.Info.Snapshot(); sn.Position > 1 {
					select {
					case played <- struct{}{}:
					default:
					}
				}
			})
		})
		defer off()
		run(&wav, "--stdin", "--mpv-keep-open=no")
		// Then libmpv decoded streamed samples into the second half of the file.
		select {
		case <-played:
		default:
			t.Fatal("libmpv did not play the streamed WAV")
		}
	})
}

func useBundledLibMPV(t *testing.T) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "deps", "darwin-"+runtime.GOARCH, "libmpv.2.dylib"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skipf("BeePlayer's bundled libmpv is unavailable: %s", path)
	} else if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BEEPLAYER_MPV_LIB", path)
}

func buildE2ECLI(t *testing.T, ctx context.Context) string {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "beeplayer-cli")
	args := []string{"build", "-o", cli, "./cmd/beeplayer-cli"}
	bundleMode := os.Getenv("BEEPLAYER_E2E_MACOS_BUNDLE") == "1"
	bundle := filepath.Join(dir, "BeePlayer.app")
	if bundleMode {
		args = []string{"run", "./scripts/build_macos_app.go", "-out", bundle}
		cli = filepath.Join(bundle, "Contents", "MacOS", "beeplayer-cli")
	}
	build := exec.CommandContext(ctx, "go", args...)
	build.Dir = filepath.Join("..", "..")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build E2E CLI: %v\n%s", err, output)
	}
	if bundleMode {
		plist := filepath.Join(bundle, "Contents", "Info.plist")
		output, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleURLTypes", "json", "-o", "-", plist).Output()
		var types []struct {
			Schemes []string `json:"CFBundleURLSchemes"`
		}
		if err != nil || json.Unmarshal(output, &types) != nil {
			t.Fatalf("read bundle URL scheme registration: %v (%s)", err, output)
		}
		var schemes []string
		for _, kind := range types {
			schemes = append(schemes, kind.Schemes...)
		}
		if !slices.Contains(schemes, "beeplayer") || !slices.Contains(schemes, "iina") {
			t.Fatalf("bundle URL scheme declarations = %v", schemes)
		}
		t.Log("using the temporary BeePlayer.app's packaged CLI")
	}
	return cli
}

func waitForPlayback(t *testing.T, core *player.Core, ready func(player.Snapshot) bool) {
	t.Helper()
	if core == nil {
		t.Fatal("no active player")
	}
	changed := make(chan struct{}, 1)
	defer core.Info.OnChange(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for !ready(core.Info.Snapshot()) {
		select {
		case <-changed:
		case <-timeout.C:
			sn := core.Info.Snapshot()
			t.Fatalf("playback did not reach expected state: %s at %.2fs, file %q", sn.State, sn.Position, sn.CurrentURL)
		}
	}
}

// surface: actual extension scripts and Safari's native URL builder.
func TestBrowserExtensionURLContract(t *testing.T) {
	const source = "https://example.org/video?a=plus+sign&b=%E9%9B%AA#part"
	const encodedFile = "file:///tmp/clip%20%2B%20one.mp4"
	root, err := filepath.Abs(filepath.Join("..", "..", "browser"))
	if err != nil {
		t.Fatal(err)
	}
	for _, browser := range []string{"chrome", "firefox", "safari"} {
		t.Run("user sends media and playback options from "+browser, func(t *testing.T) {
			// Given the extension packaged with BeePlayer and URLs with query delimiters.
			dir := filepath.Join(root, browser)
			var manifest struct {
				Background struct {
					Worker  string   `json:"service_worker"`
					Scripts []string `json:"scripts"`
				} `json:"background"`
				Permissions []string `json:"permissions"`
			}
			data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			// When the real builders produce links for the selected browser.
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
			defer cancel()
			if browser == "safari" {
				if !slices.Contains(manifest.Permissions, "nativeMessaging") ||
					!slices.Contains(manifest.Background.Scripts, "background.js") {
					t.Fatal("Safari manifest does not load the native-message sender")
				}
				if runtime.GOOS != "darwin" {
					t.Skip("Safari handler requires macOS")
				}
				swift, err := exec.LookPath("swiftc")
				if err != nil {
					t.Skip("Swift compiler unavailable")
				}
				temp := t.TempDir()
				main := filepath.Join(temp, "main.swift")
				executable := filepath.Join(temp, "safari-url")
				if err := os.WriteFile(main, []byte(`for source in CommandLine.arguments.dropFirst() {
    print(beePlayerURL(source)?.absoluteString ?? "rejected")
}
`), 0600); err != nil {
					t.Fatal(err)
				}
				compile := exec.CommandContext(ctx, swift, filepath.Join(dir, "SafariExtensionHandler.swift"), main, "-o", executable)
				if output, err := compile.CombinedOutput(); err != nil {
					t.Fatalf("compile Safari extension URL builder: %v\n%s", err, output)
				}
				lines := readExtensionLinks(t, exec.CommandContext(ctx, executable, source, encodedFile, "javascript:alert(1)"))
				// Then the app receives the original address and unsupported schemes are rejected.
				if len(lines) != 3 || lines[2] != "rejected" {
					t.Fatalf("Safari output = %q", lines)
				}
				assertExtensionLink(t, lines[0], "beeplayer", source, false)
				assertExtensionLink(t, lines[1], "beeplayer", encodedFile, false)
				return
			}
			builder := filepath.Join(dir, "common.js")
			if browser == "chrome" {
				if manifest.Background.Worker == "" {
					t.Fatal("Chrome manifest has no service worker")
				}
				background, err := os.ReadFile(filepath.Join(dir, manifest.Background.Worker))
				if err != nil || !bytes.Contains(background, []byte(`importScripts("common.js")`)) {
					t.Fatalf("Chrome service worker does not load common.js: %v", err)
				}
			} else if !slices.Equal(manifest.Background.Scripts, []string{"common.js", "background.js"}) {
				t.Fatalf("Firefox background scripts = %v", manifest.Background.Scripts)
			}
			node, err := exec.LookPath("node")
			if err != nil {
				t.Skip("Node.js required to execute the extension scripts")
			}
			const script = `
const fs = require('node:fs')
const vm = require('node:vm')
const [file, source, fileURL] = process.argv.slice(1)
const context = vm.createContext({ URL, URLSearchParams })
vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file })
const build = vm.runInContext("playerURL", context)
const defaults = vm.runInContext("defaults", context)
const options = { new_window: true, full_screen: true, pip: true, enqueue: true }
const values = [
  build(source, { ...options, scheme: "iina" }),
  build(source, { ...options, scheme: "beeplayer" }),
  build(fileURL, defaults),
]
try { values.push(build("javascript:alert(1)", defaults)) }
catch { values.push("rejected") }
console.log(values.join('\n'))
`
			lines := readExtensionLinks(t, exec.CommandContext(ctx, node, "-e", script, builder, source, encodedFile))
			// Then both scheme variants decode the complete URL and all four flags.
			if len(lines) != 4 || lines[3] != "rejected" {
				t.Fatalf("extension output = %q", lines)
			}
			assertExtensionLink(t, lines[0], "iina", source, true)
			assertExtensionLink(t, lines[1], "beeplayer", source, true)
			assertExtensionLink(t, lines[2], "beeplayer", encodedFile, false)
		})
	}
}

func readExtensionLinks(t *testing.T, cmd *exec.Cmd) []string {
	t.Helper()
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("execute URL builder: %v\n%s", err, data)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func assertExtensionLink(t *testing.T, raw, scheme, source string, flags bool) {
	t.Helper()
	link, err := ParseDeepLink(raw)
	if err != nil || !strings.HasPrefix(raw, scheme+"://") || link.URL != source ||
		link.NewWindow != flags || link.Enqueue != flags || link.FullScreen != flags || link.PIP != flags ||
		len(link.MPVOptions) != 0 {
		t.Fatalf("%q -> %+v (%v)", raw, link, err)
	}
}

func TestUserIINAApplicationBindings(t *testing.T) {
	// Given an app session with its production command handler.
	app, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Shutdown() })
	var openedSettingsPages []string
	app.Actions.OpenSettingsWindow = func(page string) {
		openedSettingsPages = append(openedSettingsPages, page)
	}
	c := player.NewCore(1, player.CoreDeps{})
	defer c.Shutdown()
	session := app.session(c)
	app.Actions.ToggleSidebar = func(_ *player.Core, tab beeui.SidebarTab) { session.Sidebar.Toggle(tab) }
	for _, step := range []struct {
		command string
		tab     beeui.SidebarTab
	}{
		{"playlist-panel", beeui.SidebarPlaylist},
		{"plugin-panel", beeui.SidebarPlugins},
	} {
		t.Run("user toggles "+step.command, func(t *testing.T) {
			// When the user invokes the binding twice, then the sidebar opens and closes.
			if !c.HandleIINACommand(step.command) || !session.Sidebar.IsShowing(step.tab) {
				t.Fatalf("%s did not open", step.command)
			}
			if !c.HandleIINACommand(step.command) || session.Sidebar.IsShowing(step.tab) {
				t.Fatalf("%s did not close", step.command)
			}
		})
	}
	t.Run("video-panel delegates to Settings Video page", func(t *testing.T) {
		before := len(openedSettingsPages)
		if !c.HandleIINACommand("video-panel") {
			t.Fatal("video-panel command was not handled")
		}
		if session.Sidebar.IsAnyShowing() {
			t.Fatal("video-panel should not open a sidebar tab")
		}
		if len(openedSettingsPages) != before+1 || openedSettingsPages[before] != "video" {
			t.Fatalf("expected OpenSettingsWindow(%q), got %v", "video", openedSettingsPages)
		}
	})
	for _, retired := range []string{"audio-panel", "sub-panel", "chapter-panel"} {
		t.Run("retired "+retired+" delegates without opening sidebar", func(t *testing.T) {
			if !c.HandleIINACommand(retired) {
				t.Fatalf("%s command was not handled", retired)
			}
			if session.Sidebar.IsAnyShowing() {
				t.Fatalf("%s should not open a sidebar tab", retired)
			}
		})
	}
	t.Run("user can toggle Live Text and route all window and dialog commands", func(t *testing.T) {
		// When the user invokes Live Text, then the preference used by the player changes.
		previous := app.Config.Bool(config.KeyEnableLiveText)
		if !c.HandleIINACommand("live-text") || app.Config.Bool(config.KeyEnableLiveText) == previous {
			t.Fatal("Live Text did not toggle")
		}
		// The dialog/window routes can be recognized with no native window loop.
		for _, command := range []string{
			"open-file", "open-url", "toggle-pip", "toggle-music-mode", "toggle-fullscreen",
			"find-online-subs", "save-downloaded-sub", "save-playlist", "show-current-file-in-finder",
			"delete-current-file", "delete-current-file-hard", "fit-to-screen", "bigger-window", "smaller-window",
			"toggle-ontop", "interactive-crop", "open-settings", "show-inspector", "show-history", "show-log",
		} {
			if !c.HandleIINACommand(command) {
				t.Errorf("no route for %s", command)
			}
		}
		if c.HandleIINACommand("invalid") {
			t.Fatal("invalid command recognized")
		}
	})
}
