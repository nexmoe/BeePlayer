package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/diagnostics"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func TestCompatURLSchemes(t *testing.T) {
	for _, tc := range []struct{ action, target string }{
		{"open", "file:///tmp/夏日 🎬 #1 + 50%.mkv"},
		{"weblink", "https://media.example/流媒体/index.m3u8?lang=zh-Hans&part=one%20two"},
		{"open", "rtsp://camera.example:8554/live"},
	} {
		t.Run("user opens beeplayer "+tc.action+" "+strings.Split(tc.target, ":")[0], func(t *testing.T) {
			// Given a nested media URL with delimiters belonging to the inner query.
			raw := "beeplayer://" + tc.action + "?url=" + url.QueryEscape(tc.target) + "&new_window=1&enqueue=1&mpv_start=42"
			// When the URL handler parses the link.
			got, err := ParseDeepLink(raw)
			// Then URL escaping is reversed once and options remain separate.
			want := DeepLinkRequest{URL: tc.target, NewWindow: true, Enqueue: true, MPVOptions: map[string]string{"start": "42"}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%q parsed as %+v: %v", raw, got, err)
			}
		})
	}
	for _, raw := range []string{"rtsp://camera.example/live", "https://media.example/live.m3u8?channel=2", "http://127.0.0.1/stream/sample/clip.ts"} {
		t.Run("user opens direct "+strings.Split(raw, ":")[0]+" stream", func(t *testing.T) {
			got, err := ParseDeepLink(raw)
			if err != nil || !reflect.DeepEqual(got, DeepLinkRequest{URL: raw}) {
				t.Fatalf("direct %q became %+v: %v", raw, got, err)
			}
		})
	}
	for _, tc := range []struct{ name, raw string }{
		{"javascript", "javascript:alert(1)"}, {"data", "data:text/html,hello"}, {"unknown", "shell://open"},
		{"legacy open", compat.LegacyNamespace + "://open?url=https%3A%2F%2Fexample.org"},
		{"legacy weblink", compat.LegacyNamespace + "://weblink?url=https%3A%2F%2Fexample.org"},
		{"missing host", "rtsp:///clip"}, {"invalid escape", "beeplayer://open?url=%Q0"},
		{"empty URL", "beeplayer://weblink?url="}, {"duplicate URL", "beeplayer://open?url=a&url=b"},
		{"duplicate option", "beeplayer://open?url=x&mpv_start=1&mpv_start=2"},
		{"userinfo", "beeplayer://user@open?url=x"}, {"extra path", "beeplayer://open/../open?url=x"},
		{"malformed query", "beeplayer://weblink?url=a;b"}, {"plugin traversal", "beeplayer://plugin/org.test/../callback"},
		{"encoded separator", "beeplayer://plugin/org.test/route%2Fcallback"},
		{"invalid action", "beeplayer://stream?url=rtsp%3A%2F%2Fcamera.example"},
	} {
		t.Run("user receives a clean rejection for "+tc.name, func(t *testing.T) {
			// Given an invalid link, when parsed, then no partial request can be dispatched.
			got, err := ParseDeepLink(tc.raw)
			if err == nil || !reflect.DeepEqual(got, DeepLinkRequest{}) {
				t.Fatalf("accepted %q as %+v: %v", tc.raw, got, err)
			}
		})
	}
}

// Surface: built multi-call executable, direct and chained symlinks, OS exit status.
func TestCompatMultiCallBinary(t *testing.T) {
	// Given a single executable with known release markers in a path containing spaces.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	bin := filepath.Join(t.TempDir(), "BeePlayer Tools")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	main := filepath.Join(bin, "BeePlayer"+ext)
	build := exec.CommandContext(ctx, "go", "build", "-ldflags", "-X main.Version=9.8.7-qa -X main.Commit=abc123 -X main.BuildDate=2026-01-01", "-o", main, "./cmd/beeplayer")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build multi-call binary: %v\n%s", err, out)
	}
	cli := filepath.Join(bin, "beeplayer-cli"+ext)
	tool := filepath.Join(bin, "beeplayer-plugin"+ext)
	external := filepath.Join(t.TempDir(), filepath.Base(cli))
	for _, link := range []struct{ target, path string }{{filepath.Base(main), cli}, {filepath.Base(main), tool}, {cli, external}} {
		if err := os.Symlink(link.target, link.path); err != nil {
			t.Fatal(err)
		}
	}
	const cliUsage = "Usage: beeplayer-cli [arguments] [files] [-- mpv_option [...]]"
	const pluginUsage = "Usage: beeplayer-plugin <command> [arguments]"
	for _, tc := range []struct {
		name, path, arg, firstLine string
		exit                       int
	}{
		{"desktop version", main, "--version", "BeePlayer 9.8.7-qa (abc123, 2026-01-01)", 0},
		{"desktop help", main, "--help", "Usage: beeplayer [--safe-mode] [--tv | --big-screen] [--mpv-OPTION[=VALUE]] [--separate-windows] [--music-mode] [--pip] [files...]", 0},
		{"CLI version", cli, "--version", "beeplayer-cli 9.8.7-qa", 0},
		{"CLI help", cli, "--help", cliUsage, 0},
		{"plugin help", tool, "--help", pluginUsage, 0},
		// The plugin authoring tool implements help but no version flag.
		// A desktop version here would indicate accidental symlink resolution.
		{"unsupported plugin version", tool, "--version", pluginUsage, 64},
		{"external CLI version", external, "--version", "beeplayer-cli 9.8.7-qa", 0},
		{"external CLI help", external, "--help", cliUsage, 0},
	} {
		t.Run("user invokes "+tc.name, func(t *testing.T) {
			// When invoked from outside the bundle, capture the two streams separately.
			runCtx, stop := context.WithTimeout(ctx, 15*time.Second)
			defer stop()
			cmd := exec.CommandContext(runCtx, tc.path, tc.arg)
			cmd.Dir = t.TempDir()
			cmd.Env = append(cmd.Environ(), "LC_ALL=C", "LANGUAGE=en", "LANG=C")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			// Then the invoked name determines the command, output stream and exact status.
			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				t.Fatal(err)
			}
			output, other := stdout.String(), stderr.String()
			if tc.exit != 0 {
				output, other = other, output
			}
			line, _, _ := strings.Cut(output, "\n")
			if cmd.ProcessState.ExitCode() != tc.exit || line != tc.firstLine || other != "" || (tc.arg == "--version" && tc.exit == 0 && output != tc.firstLine+"\n") {
				t.Fatalf("exit=%d stdout=%q stderr=%q", cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
			}
		})
	}
}

func TestCompatPluginRecovery(t *testing.T) {
	t.Setenv("BEEPLAYER_SAFE_MODE", "0")
	const id = "org.example.recovery"
	t.Run("user starts in safe mode then repairs a damaged plugin", func(t *testing.T) {
		// Given an installation that prevents normal manifest discovery.
		dir := t.TempDir()
		root := installV2(t, dir, id, false, map[string]any{}, "globalThis.status='repaired'")
		path := filepath.Join(root, "Info.json")
		manifest, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		// When safe mode opens an empty plugin registry.
		a, err := newApplication(dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if !a.SafeMode || !a.Plugins.SafeMode || a.Plugins.GlobalInstance(id) != nil || len(a.PluginSlots.Snapshot().Mutations) != 0 {
			t.Error("unsafe recovery launch")
		}
		if err = a.Shutdown(); err != nil {
			t.Fatal(err)
		}
		// Then the original installation is intact and can be repaired in place.
		if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
			t.Fatalf("safe mode modified installation: %q %v", data, err)
		}
		if err = os.WriteFile(path, manifest, 0600); err != nil {
			t.Fatal(err)
		}
		restored := v2App(t, dir, id)
		inst := restored.Plugins.GlobalInstance(id)
		if inst == nil {
			t.Fatal("repaired plugin unavailable")
		}
		if v, err := inst.Eval("status"); err != nil || v != "repaired" {
			t.Fatalf("repaired plugin: %v %v", v, err)
		}
	})
	t.Run("user repeatedly restarts a healthy plugin after another plugin throws", func(t *testing.T) {
		// Given a throwing entry and a second real JS runtime.
		dir := t.TempDir()
		const broken = "org.example.throwing"
		installV2(t, dir, broken, false, map[string]any{}, "throw new Error('fixture fault')")
		archive := packTestBeePlugin(t, id, "Healthy plugin", "1.0.0", "globalThis.status='ready'")
		a := v2App(t, dir)
		// When activation fails, the host marks only that plugin as faulted.
		if err := a.Plugins.PrepareInstalled(broken); err == nil || !strings.Contains(err.Error(), "fixture fault") || a.Plugins.State(broken) != plugin.StateFaulted || a.Plugins.GlobalInstance(broken) != nil {
			t.Fatalf("fault isolation: state=%s err=%v", a.Plugins.State(broken), err)
		}
		// Then each generation starts cleanly, and every retired runtime refuses work.
		for i := range 25 {
			if _, err := a.Plugins.InstallPackage(archive); err != nil {
				t.Fatal(err)
			}
			inst := a.Plugins.GlobalInstance(id)
			if inst == nil || a.Plugins.State(id) != plugin.StateActive {
				t.Fatalf("cycle %d failed to start", i)
			}
			if v, err := inst.Eval("status"); err != nil || v != "ready" {
				t.Fatalf("cycle %d: %v, %v", i, v, err)
			}
			if i == 0 {
				if _, err := inst.Eval("throw new Error('runtime fault')"); err == nil || !strings.Contains(err.Error(), "runtime fault") {
					t.Fatalf("runtime error: %v", err)
				}
				if v, err := inst.Eval("status"); err != nil || v != "ready" {
					t.Fatalf("runtime did not recover: %v, %v", v, err)
				}
			}
			if err := a.Plugins.Uninstall(id); err != nil {
				t.Fatal(err)
			}
			if a.Plugins.GlobalInstance(id) != nil || a.Plugins.StateHub(id) != nil || a.Plugins.Plugin(id) != nil {
				t.Fatalf("cycle %d retained an instance", i)
			}
			if _, err := inst.Eval("status"); err == nil || !strings.Contains(err.Error(), "closed") {
				t.Fatalf("cycle %d retired JS loop still usable: %v", i, err)
			}
		}
	})
}

func TestCompatDiagnosticReport(t *testing.T) {
	t.Run("user exports playback diagnostics without credentials", func(t *testing.T) {
		// Given an active player, health sample and a raw log message with synthetic secrets.
		a := &Application{dataDir: t.TempDir(), Players: player.NewManager(player.ManagerDeps{NewMPV: func() *mpv.Controller { return mpv.NewController(nil) }})}
		core := a.Players.NewPlayerCore()
		defer core.Shutdown()
		const resource = "https://qa-user:qa-pass@media.example/movie.mkv?token=qa-token&part=2"
		core.Info.Update(func(s *player.Snapshot) { s.State = model.StatePlaying; s.CurrentURL = resource })
		tracker := diagnostics.NewPlaybackHealthTracker(core.ID)
		off := diagnostics.TrackPlayback(core, tracker)
		defer off()
		tracker.Observe(time.Now(), diagnostics.PlaybackSample{VideoCodec: "h264", Resolution: "1920x1080", DroppedFrames: 3, HWDec: "hw password=qa-hw"})
		log := logger.Default()
		defer log.SetEnabled(log.Enabled())
		defer log.SetLevel(log.Level())
		log.SetEnabled(true)
		log.SetLevel(logger.LevelError)
		log.Log(logger.General, logger.LevelError, "compat-report "+resource+" password=qa-password Authorization: Bearer qa-bearer")
		// When the application assembles a report from cached state.
		r := a.DiagnosticReport()
		if r.Version == "" || r.Version != buildVersion() || r.Commit != Commit || r.Time.IsZero() || r.OS != runtime.GOOS || r.Arch != runtime.GOARCH || r.CPUs != runtime.NumCPU() || r.Runtime.Goroutines < 1 || r.Runtime.HeapAlloc == 0 || len(r.Players) != 1 {
			t.Fatalf("invalid report: %s", r.Summary())
		}
		p := r.Players[0]
		if p.ID != core.ID || !p.Active || p.State != model.StatePlaying.String() || p.Playback.VideoCodec != "h264" || p.Playback.Resolution != "1920x1080" || p.Playback.DroppedFrames != 3 || p.Playback.HWDec != "hw password=[REDACTED]" {
			t.Fatalf("player snapshot: %+v", p)
		}
		// Then useful context survives in the export and no synthetic secret remains.
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte("compat-report https://media.example/movie.mkv?token=[REDACTED]")) {
			t.Fatal("missing sanitized playback log")
		}
		for _, secret := range []string{"qa-user", "qa-pass", "qa-token", "qa-password", "qa-bearer", "qa-hw"} {
			if bytes.Contains(raw, []byte(secret)) || strings.Contains(r.Summary(), secret) {
				t.Errorf("diagnostic export exposed %q", secret)
			}
		}
	})
}

// Surface: headless MyGo host, real playback notifications and window teardown.
func TestCompatReviewPlaybackDispatch(t *testing.T) {
	t.Run("user sees new playback time on the next review frame", func(t *testing.T) {
		// Given two player windows with no desktop loop, one mounted for review.
		a, s := reviewPlayer(t)
		a.session(a.Players.NewPlayerCore())
		view := ui.NewTester(s.Main.View, 1000, 640)
		defer view.Close()
		view.Frame()
		before := s.Review.HUD.Peek().ElapsedSec
		// When the playback goroutine publishes a new clock and duration between frames.
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.Core.Info.Update(func(s *player.Snapshot) { s.Position = 12; s.Duration = 42 })
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("playback blocked on render")
		}
		// Then neither the clock nor ancillary data may mutate the reactive graph
		// on the playback goroutine. The next frame must reflect both.
		if h := s.Review.HUD.Peek(); h.ElapsedSec != before || h.DurationSec == 42 {
			t.Fatalf("playback wrote directly to HUD: time=%g duration=%g", h.ElapsedSec, h.DurationSec)
		}
		view.Frame()
		if h := s.Review.HUD.Peek(); h.ElapsedSec != 12 || h.DurationSec != 42 {
			t.Fatalf("frame lost update: time=%g duration=%g", h.ElapsedSec, h.DurationSec)
		}
	})
}
