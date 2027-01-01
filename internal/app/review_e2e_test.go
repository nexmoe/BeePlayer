// Surface: native player, welcome workbench and settings (headless MyGo).
package app

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func reviewApp(t *testing.T) *Application {
	t.Helper()
	a, err := NewApplication(t.TempDir())
	reviewOK(t, err)
	t.Cleanup(func() { reviewOK(t, a.Shutdown()) })
	_, err = sourceplugin.Store().InstallBundled(t.Context(), plugin.StudioID, a.Plugins)
	reviewOK(t, err)
	return a
}

func TestBuiltinStudioLifecycle(t *testing.T) {
	profile := t.TempDir()
	a := v2App(t, profile)
	if a.Plugins.Plugin(plugin.StudioID) != nil || !slices.ContainsFunc(sourceplugin.Store().StoreCatalog(), func(e plugin.StoreEntry) bool { return e.ID == plugin.StudioID }) {
		t.Fatal("Studio should be available to install from Store on a fresh profile")
	}
	reviewOK(t, a.Config.Set(config.KeyReviewMode, string(review.ModeStudio)))
	a.WelcomeWindow = a.newWelcomeWindow("test")
	a.SettingsWindow = a.newSettingsWindow("test", "", &UpdateController{config: a.Config})
	a.SettingsWindow.SelectPage(settings.PagePlugin)
	settingsView := ui.NewTester(a.SettingsWindow.View(), 1180, 760)
	installLabel := "Store Install " + plugin.StudioID
	waitForPlugin(t, "Studio store card ready", func() bool {
		settingsView.Frame()
		_, found := settingsView.Find(installLabel)
		return found
	})
	settingsView.Close()
	deps := a.withReviewMenu(menu.MenuDeps{Manager: a.Players, Config: a.Config})
	a.Menu = menu.New(deps)
	core := a.Players.NewPlayerCore()
	session := a.session(core)
	core.Info.Update(func(p *player.Snapshot) { p.CurrentURL, p.VideoCodec = "A001_C002.mov", "prores" })
	welcomeView := ui.NewTester(a.WelcomeWindow.View(), 1180, 760)
	defer welcomeView.Close()
	checkDisabled := func() {
		t.Helper()
		a.WelcomeWindow.SetWorkspaceMode(review.ModeStudio)
		deps.OnToggleStudioMode(core)
		welcomeView.Frame()
		if _, found := welcomeView.Find("Switch to Studio Mode"); found {
			t.Fatal("uninstalled Studio still has a workspace entry")
		}
		if session.Review != nil || a.reviewHost != nil || a.WelcomeWindow.WorkspaceMode() != review.ModeCinema ||
			a.Menu.BuildContextMenu(core).ItemByID("ctx.review") != nil ||
			len(a.SettingsWindow.Search("reviewSidecarAutoSave")) != 0 {
			t.Fatal("uninstalled Studio exposed its player, workbench, menu or settings")
		}
	}
	checkDisabled()
	if a.Review != nil {
		t.Fatal("uninstalled Studio allocated its service")
	}

	_, err := sourceplugin.Store().InstallBundled(t.Context(), plugin.StudioID, a.Plugins)

	reviewOK(t, err)
	a.pluginsChanged()
	welcomeView.Frame()
	if _, found := welcomeView.Find("Switch to Studio Mode"); !found {
		t.Fatal("installed Studio has no workspace entry")
	}
	if session.Review == nil || session.Review.HUD.Peek().WorkspaceMode != review.ModeStudio ||
		a.Menu.BuildContextMenu(core).ItemByID("ctx.review") == nil ||
		len(a.SettingsWindow.Search("reviewSidecarAutoSave")) != 1 {
		t.Fatal("installed Studio did not attach to the current player, menu or settings")
	}
	a.WelcomeWindow.SetWorkspaceMode(review.ModeStudio)
	if a.WelcomeWindow.WorkspaceMode() != review.ModeStudio {
		t.Fatal("installed Studio did not enter the workbench")
	}
	reopened := v2App(t, profile)
	if !reopened.Plugins.Active(plugin.StudioID) {
		t.Fatal("Studio installation did not persist")
	}
	reviewOK(t, reopened.Shutdown())

	reviewOK(t, a.Plugins.Uninstall(plugin.StudioID))
	a.pluginsChanged()
	checkDisabled()
	if a.Config.ReviewMode() != review.ModeStudio {
		t.Fatal("uninstalling the plugin overwrote the saved workspace preference")
	}
	reviewOK(t, a.Shutdown())
	if v2App(t, profile).Plugins.Active(plugin.StudioID) {
		t.Fatal("Studio removal did not persist")
	}

	// Legacy profiles with Studio enabled in .builtins.json migrate to the Store package once.
	legacyProfile := t.TempDir()
	reviewOK(t, os.MkdirAll(filepath.Join(legacyProfile, "plugins"), 0700))
	reviewOK(t, os.WriteFile(filepath.Join(legacyProfile, "plugins", ".builtins.json"),
		[]byte(`{"io.beeplayer.studio":{"installed":true}}`), 0600))
	migrated := v2App(t, legacyProfile)
	if p := migrated.Plugins.Plugin(plugin.StudioID); p == nil || p.Builtin || !migrated.Plugins.Active(plugin.StudioID) {
		t.Fatalf("legacy Studio installation did not migrate to Store plugin: %+v", p)
	}
	reviewOK(t, migrated.Plugins.Uninstall(plugin.StudioID))
	reviewOK(t, migrated.Shutdown())
	if v2App(t, legacyProfile).Plugins.Plugin(plugin.StudioID) != nil {
		t.Fatal("uninstalled migrated Studio was reinstalled on restart")
	}
}

func TestReviewCinema(t *testing.T) {
	t.Run("user sees camera suggestions without starting the review or movie library", func(t *testing.T) {
		// Given a cold start and an ordinary Cinema window.
		a := reviewApp(t)
		if a.Review != nil {
			t.Fatal("review service created during cold start")
		}
		core := a.Players.NewPlayerCore()
		s := a.session(core)
		a.initializeHistoryWindows("test")
		tt := ui.NewTester(s.Main.View, 1200, 740)
		defer tt.Close()
		// When the player loads each supported family of camera footage.
		for _, tc := range []struct {
			name, codec string
			suggest     bool
		}{
			{"Movie.mov", "h264", false}, {"take.mov", "prores", true},
			{"take_SLog3.mov", "h264", true}, {"A001_C002.mov", "hevc", true},
		} {
			core.Info.Update(func(p *player.Snapshot) {
				p.CurrentURL, p.VideoCodec, p.State = tc.name, tc.codec, model.StatePaused
				p.PlaybackGeneration++
			})
			tt.Frame()
			// Then only pro footage prompts, and declining keeps Cinema clean.
			if _, ok := tt.Find("Studio Suggest Banner"); ok != tc.suggest {
				t.Fatalf("%s suggestion = %t", tc.name, ok)
			}
			if tc.suggest {
				reviewOK(t, tt.Click("Dismiss Studio Suggestion"))
			}
		}
		reviewOK(t, a.Config.Set(config.KeyReviewAutoSuggestStudio, false))
		core.Info.Update(func(p *player.Snapshot) { p.VideoCodec = "prores" })
		tt.Frame()
		if _, ok := tt.Find("Studio Suggest Banner"); ok {
			t.Fatal("disabled suggestions still visible")
		}
		if _, ok := tt.Find("Studio Pro HUD"); ok {
			t.Fatal("Cinema mounted Studio controls")
		}
		for _, name := range []string{"review.db", "library.db", "library.sqlite"} {
			if _, err := os.Stat(filepath.Join(a.dataDir, name)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected %s: %v", name, err)
			}
		}
	})
	t.Run("user can find Studio defaults in application settings", func(t *testing.T) {
		// Given a profile with Studio enabled.
		a := reviewApp(t)
		// When searching settings for a Studio preference.
		w := a.newSettingsWindow("test", "", &UpdateController{config: a.Config})
		for _, hit := range w.Search("reviewSidecarAutoSave") {
			// Then settings can navigate directly to the review page.
			if hit.PrefKey == config.KeyReviewSidecarAutoSave && hit.PageID == "review" {
				return
			}
		}
		t.Fatal("missing Studio settings page")
	})
}

// Extend the headless mpv property backend to run the full Core.Start path,
// including preference observers and the ordered shader stack. Frame movement
// is clocked at the fixture's 25 fps. FFmpeg reads the actual source files.
type reviewDecoder struct{ reviewPlayback }

func newReviewDecoder() *mpv.Controller {
	b := &reviewDecoder{}
	b.wake = make(chan struct{})
	b.Store("options/glsl-shader-opts", map[string]any{})
	b.Store("options/external-files", []any{})
	b.Store("pause", true)
	b.Store("playlist-pos", int64(-1))
	b.Store("container-fps", float64(25))
	b.Store("audio-params/channel-count", int64(4))
	return mpv.NewController(b)
}

func (b *reviewDecoder) SetPreInitOptions(opts map[string]string) error {
	for k, v := range opts {
		b.Store("options/"+k, v)
	}
	return nil
}
func (b *reviewDecoder) Observe(id uint64, prop string, f mpv.Format) error {
	b.Store("observe/"+prop, f)
	return nil
}
func (b *reviewDecoder) AddHook(id uint64, name string, priority int) error {
	b.Store("hook/"+name, id)
	return nil
}
func (b *reviewDecoder) Command(args []string, id uint64, async bool) error {
	switch args[0] {
	case "loadfile":
		b.Store("path", args[1])
		b.Store("playlist-pos", int64(0))
		b.Store("time-pos", float64(0))
	case "frame-step", "frame-back-step":
		pos, _ := b.Load("time-pos")
		delta := 1.0 / 25
		if args[0] == "frame-back-step" {
			delta = -delta
		}
		b.Store("time-pos", max(0., pos.(float64)+delta))
		b.Store("pause", true)
	default:
		return b.reviewPlayback.Command(args, id, async)
	}
	return nil
}

func reviewMovie(t *testing.T, dir, name, tc string) string {
	t.Helper()
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("timecoded media fixture needs %s", bin)
		}
	}
	path := filepath.Join(dir, name)
	out, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=blue:s=160x90:r=25:d=6", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=quad:d=6", "-c:v", "prores_ks", "-threads:v", "1", "-pix_fmt", "yuv422p10le", "-c:a", "pcm_s16le", "-timecode", tc, path).CombinedOutput()
	if err != nil {
		t.Fatalf("create camera fixture: %v: %s", err, out)
	}
	return path
}

func reviewCube(t *testing.T, dir, name string) string {
	return reviewFile(t, dir, name, "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n")
}

func reviewLoad(t *testing.T, core *player.Core, path string) {
	t.Helper()
	if core.OpenURLs([]string{path}) != 1 {
		t.Fatal("could not load", path)
	}
	reviewLoaded(core)
}

func reviewLoaded(core *player.Core) {
	core.Info.Update(func(p *player.Snapshot) {
		p.PlaybackGeneration++
		p.State, p.VideoCodec, p.FPS, p.Duration = model.StatePaused, "prores", 25, 6
		p.VideoWidth, p.VideoHeight, p.Position = 160, 90, 0
	})
}

func reviewClickMenu(t *testing.T, a *Application, id string) {
	t.Helper()
	if top := a.Menu.BuildAppMenu().ItemByID("menu.review"); top != nil {
		t.Fatalf("app menu must not expose top-level menu.review")
	}
	core := a.Players.Active()
	item := a.Menu.BuildContextMenu(core).ItemByID("ctx.review." + id)
	if item == nil || item.Disabled || item.Click == nil {
		t.Fatalf("unavailable Studio context menu item %s", id)
	}
	item.Click(item, nil)
	if core != nil {
		if msg := a.session(core).Review.LastError.Peek(); msg != "" {
			t.Fatalf("%s: %s", id, msg)
		}
	}
}

func reviewPlayer(t *testing.T) (*Application, *PlayerSession) {
	t.Helper()
	a := reviewApp(t)
	a.Players.Deps.NewMPV = newReviewDecoder
	core := a.Players.NewPlayerCore()
	s := a.session(core)
	reviewOK(t, core.Start())
	a.Menu = menu.New(a.withReviewMenu(menu.MenuDeps{Manager: a.Players, Config: a.Config}))
	return a, s
}

func TestReviewMenu(t *testing.T) {
	t.Run("user can recover from an unavailable picker and a missing source", func(t *testing.T) {
		// Given a headless player with no active file or native picker.
		a, s := reviewPlayer(t)
		d := a.withReviewMenu(menu.MenuDeps{})
		d.OnLoadReviewLUT(s.Core)
		if s.Review.LastError.Peek() == "" || s.Review.HUD.Peek().WorkspaceMode != review.ModeCinema {
			t.Fatal("picker failure was not reported in Cinema")
		}
		d.OnExportReviewNLE(s.Core, "json-report")
		if !strings.Contains(s.Review.LastError.Peek(), "no active review clip") {
			t.Fatal("expected a missing clip error", s.Review.LastError.Peek())
		}
		// When opening a missing take, then the user can still choose another one.
		d.OnOpenStudioWorkbench()
		if a.WelcomeWindow == nil || a.WelcomeWindow.WorkspaceMode() != review.ModeStudio {
			t.Fatal("menu did not create a Studio workbench")
		}
		dir := t.TempDir()
		a.openInStudio("local", filepath.Join(dir, "missing.mov"))
		if s.Core.Info.Snapshot().CurrentURL != "" {
			t.Fatal("missing source replaced the active player")
		}
		a.Review.ff = nil
		reviewLoad(t, s.Core, reviewFile(t, dir, "take.mov", "camera"))
		if s.Review.LastError.Peek() != "" || s.Review.Clip.Peek() == nil {
			t.Fatal("failed to recover", s.Review.LastError.Peek())
		}
	})
	t.Run("user closes a player while its Studio menu is still visible", func(t *testing.T) {
		// Given callbacks captured before closing the player window.
		a, s := reviewPlayer(t)
		d := a.withReviewMenu(menu.MenuDeps{})
		s.Review.ChooseLUTPath = func() (string, error) { t.Fatal("opened stale picker"); return "", nil }
		s.Review.ChooseComparePath = s.Review.ChooseLUTPath
		s.Core.Shutdown()
		// When stale actions arrive, then they must not reopen the database or change preferences.
		d.OnToggleStudioMode(s.Core)
		d.OnLoadReviewLUT(s.Core)
		d.OnSetReviewColorPreset(s.Core, string(color.PresetDisplayP3))
		d.OnToggleReviewLUTBypass(s.Core)
		d.OnSetReviewGuide(s.Core, "9:16")
		d.OnToggleReviewScopes(s.Core)
		d.OnToggleReviewAudioMeters(s.Core)
		d.OnOpenCompareFile(s.Core)
		d.OnExportReviewNLE(s.Core, "fcpxml")
		reviewOK(t, a.Shutdown())
		d.OnOpenStudioWorkbench()
		d.OnToggleStudioMode(s.Core)
		a.openInStudio("local", "stale.mov")
		if a.WelcomeWindow != nil || a.Config.ReviewMode() != review.ModeCinema || a.Config.ReviewGuides().Aspect != "none" {
			t.Fatal("stale callbacks changed the workspace")
		}
		if _, err := os.Stat(filepath.Join(a.dataDir, "review.db")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("stale menu created a review database", err)
		}
	})
}

func TestReviewStudio(t *testing.T) {
	t.Run("user scrubs a timecoded take and sees its range, marker edits and saved notes", func(t *testing.T) {
		// Given a 25 fps take with a nonzero source clock and a saved marker.
		ctx := t.Context()
		a, s := reviewPlayer(t)
		path := reviewMovie(t, t.TempDir(), "shot.mov", "01:14:24:00")
		clip, _, err := a.Review.ProbeClip(ctx, "local", path)
		reviewOK(t, err)
		db, err := a.Review.Store()
		reviewOK(t, err)
		m, err := db.CreateMarker(ctx, store.Marker{ClipID: clip.ID, FrameNum: 7, TimeSec: .28, ColorLabel: "red", Category: "focus", Body: "Soft"})
		reviewOK(t, err)
		reviewOK(t, a.Config.Set(config.KeyReviewSidecarAutoSave, true))
		reviewLoad(t, s.Core, path)
		r := s.Review
		actions, pane := r.HUDActions(), r.MarkersPaneActions()
		actions.OnSwitchMode(review.ModeStudio)
		initial := r.HUD.Peek()
		want := uireview.TimelineMarkerTick{ID: m.ID, FrameNum: 7, TimeSec: .28, ColorLabel: "red", Category: "focus", Body: "Soft"}
		if initial.ClipTitle != "shot.mov" || initial.ClipTitle != initial.ClipName || !strings.HasPrefix(initial.ClipCodec, "ProRes 422") ||
			initial.ClipWidth != 160 || initial.ClipHeight != 90 || !slices.Equal(initial.TimelineMarkers, []uireview.TimelineMarkerTick{want}) {
			t.Fatal(initial, r.LastError.Peek())
		}
		// When the user scrubs to two exact frames, sets both marks and records a note.
		actions.OnSeekSeconds(1.48)
		actions.OnMarkIn()
		if h := r.HUD.Peek(); h.Timecode != "01:14:25:12" || h.FrameNum != 37 || h.InSec != 1.48 || !h.HasIn || h.HasOut || h.OutSec != 0 {
			t.Fatal(h, r.LastError.Peek())
		}
		actions.OnSeekSeconds(2.24)
		actions.OnMarkOut()
		actions.OnQuickMarker()
		m.ColorLabel, m.Body = "green", "Fixed"
		reviewOK(t, db.UpdateMarker(ctx, m))
		pane.OnToggleResolved(m.ID, true)
		actions.OnUpdateClipNotes("Use take two")
		// Then the Out boundary includes frame 56 and both marker pins reflect the latest edit.
		h := r.HUD.Peek()
		if h.InSec != 1.48 || h.OutSec != 2.28 || h.OutFrame != 57 || !h.HasOut || h.MarkerCount != 2 || len(h.TimelineMarkers) != 2 ||
			h.TimelineMarkers[0].Body != "Fixed" || h.TimelineMarkers[0].ColorLabel != "green" || h.TimelineMarkers[1].TimeSec != 2.24 ||
			h.TimelineMarkers[1].FrameNum != 56 || initial.TimelineMarkers[0] != want {
			t.Fatal(h, r.LastError.Peek())
		}
		saved, err := store.ReadSidecar(path)
		reviewOK(t, err)
		if saved.Clip.Notes != "Use take two" || r.Clip.Peek().Notes != saved.Clip.Notes {
			t.Fatal(saved.Clip, r.Clip.Peek())
		}
		pane.OnDeleteMarker(m.ID)
		actions.OnClearInOut()
		actions.OnUpdateClipNotes("")
		h = r.HUD.Peek()
		if h.HasIn || h.HasOut || h.InSec != 0 || h.OutSec != 0 || len(h.TimelineMarkers) != 1 || h.TimelineMarkers[0].FrameNum != 56 ||
			r.Clip.Peek().Notes != "" || r.LastError.Peek() != "" {
			t.Fatal(h, r.LastError.Peek())
		}
	})

	t.Run("user cancels pickers and then drops a LUT before the first frame arrives", func(t *testing.T) {
		// Given a player loading its first clip with no external probe available.
		a, s := reviewPlayer(t)
		a.Review.ff = nil
		dir := t.TempDir()
		path := reviewFile(t, dir, "A.mov", "camera")
		if s.Core.OpenURLs([]string{path}) != 1 {
			t.Fatal("could not start playback")
		}
		r := s.Review
		r.ChooseLUTPath = func() (string, error) { return "", nil }
		r.ChooseComparePath = r.ChooseLUTPath
		// Cinema mode: app menu has no menu.review and context menu hides ctx.review.
		if a.Menu.BuildAppMenu().ItemByID("menu.review") != nil {
			t.Fatal("app menu exposed top-level menu.review in Cinema mode")
		}
		if a.Menu.BuildContextMenu(s.Core).ItemByID("ctx.review") != nil {
			t.Fatal("Cinema context menu exposed ctx.review")
		}
		d := a.withReviewMenu(menu.MenuDeps{})
		d.OnLoadReviewLUT(s.Core)
		d.OnOpenCompareFile(s.Core)
		if _, err := os.Stat(filepath.Join(a.dataDir, "review.db")); !errors.Is(err, fs.ErrNotExist) || r.HUD.Peek().WorkspaceMode != review.ModeCinema {
			t.Fatal("cancelled selection entered Studio", err)
		}
		// When a look is dropped during loading, then it is applied to this clip.
		table := reviewCube(t, dir, "look.cube")
		s.Main.HandleDroppedPathsWithMods([]string{table}, false)
		reviewLoaded(s.Core)
		if c := r.Clip.Peek(); c == nil || c.AssignedLUT != table || r.HUD.Peek().TechLUTPath != table {
			t.Fatal("lost LUT on first frame", c, r.LastError.Peek())
		}
		r.HUDActions().OnToggleMarkersPane()
		reviewClickMenu(t, a, "toggleStudioMode")
		if r.HUD.Peek().WorkspaceMode != review.ModeCinema || r.HUD.Peek().MarkersPaneOpen {
			t.Fatal("workspace did not return to Cinema")
		}
		if a.Menu.BuildContextMenu(s.Core).ItemByID("ctx.review") != nil {
			t.Fatal("ctx.review lingered after returning to Cinema")
		}
		reviewOK(t, a.Shutdown())
		if !errors.Is(r.SetRating(5), fs.ErrClosed) {
			t.Fatal("application shutdown left an active Studio session")
		}
	})
	t.Run("user accepts Studio, shuttles to a source frame and monitors camera channels", func(t *testing.T) {
		// Given a timecoded four-channel ProRes take and a matching technical LUT.
		a, s := reviewPlayer(t)
		dir := t.TempDir()
		path := reviewMovie(t, dir, "take_SLog3.mov", "01:14:24:00")
		table := reviewCube(t, dir, "Sony.cube")
		reviewOK(t, a.Config.Set(config.KeyReviewAutoMatchRules, map[lut.LogProfile]string{lut.SLog3: table}))
		reviewLoad(t, s.Core, path)
		tt := ui.NewTester(s.Main.View, 1480, 820)
		defer tt.Close()
		tt.Frame()
		// When accepting the Cinema suggestion.
		reviewOK(t, tt.Click("Switch to Studio"))
		tt.Frame()
		r := s.Review
		hud := r.HUD.Peek()
		// Then the HUD and playback options agree on the reference transform and source clock.
		if _, ok := tt.Find("Studio Pro HUD"); !ok || hud.WorkspaceMode != review.ModeStudio || hud.ColorPreset != color.PresetRec709Gamma24 || hud.TechLUTPath != table || hud.Timecode != "01:14:24:00" {
			t.Fatal(hud, r.LastError.Peek())
		}
		for k, want := range map[string]string{"target-trc": "gamma2.4", "target-prim": "bt.709", "image-lut": table} {
			got, err := s.Core.MPV.GetString("options/" + k)
			if err != nil || got != want {
				t.Fatalf("%s=%q, want %q (%v)", k, got, want, err)
			}
		}
		reviewOK(t, tt.Focus("BeePlayer Main Window"))
		tt.Key(ui.Shift, ui.KeyL)
		if !r.HUD.Peek().LUTBypass {
			t.Fatal("Shift+L did not bypass LUT")
		}
		reviewClickMenu(t, a, "bypassLUT")
		for _, step := range []struct {
			key   ui.Key
			speed float64
		}{{ui.KeyJ, -1}, {ui.KeyK, 0}, {ui.KeyL, 1}, {ui.KeyL, 2}, {ui.KeyK, 0}} {
			tt.Key(0, step.key)
			if h := r.HUD.Peek(); h.ShuttleSpeed != step.speed || h.LUTBypass {
				t.Fatalf("shuttle %v: %v, %s", step.key, h.ShuttleSpeed, r.LastError.Peek())
			}
		}
		for _, step := range []struct {
			key ui.Key
			sec float64
		}{{ui.KeyPeriod, .04}, {ui.KeyComma, 0}} {
			tt.Key(0, step.key)
			pos, err := s.Core.MPV.GetDouble("time-pos")
			if err != nil || pos != step.sec {
				t.Fatal(pos, err)
			}
		}
		tt.Key(0, ui.KeyG)
		tt.Frame()
		reviewOK(t, tt.Click("Timecode Jump Input"))
		tt.Type("01142512")
		reviewOK(t, tt.Click("Timecode Jump Go"))
		tt.Frame()
		if h := r.HUD.Peek(); h.FrameNum != 37 || h.Timecode != "01:14:25:12" {
			t.Fatal(h.FrameNum, h.Timecode, r.LastError.Peek())
		}
		reviewClickMenu(t, a, "guide.9:16")
		actions := r.HUDActions()
		actions.OnSetZoom(4)
		actions.OnSetPan(.1, -.2)
		if h := r.HUD.Peek(); h.Guides.Aspect != uireview.GuideAspect916 || h.ZoomLevel != 4 || h.PanY != -.2 {
			t.Fatal(h)
		}
		actions.OnResetZoom()
		reviewClickMenu(t, a, "guide.none")
		reviewClickMenu(t, a, "toggleAudioMeters")
		s.Core.Review().UpdateAudioMeter(map[string]any{"lavfi.astats.4.Peak_level": "-9", "lavfi.r128.M": "-20"}, nil)
		actions.OnToggleChannelSolo(3)
		actions.OnToggleChannelMute(1)
		tt.Frame()
		h := r.HUD.Peek()
		meter := r.AudioMeter.Peek()
		if _, ok := tt.Find("Studio Audio Meters"); !ok || h.ZoomLevel != 0 || h.PanY != 0 || h.Guides.Aspect != uireview.GuideAspectNone || !h.AudioMeterEnabled || len(meter.Channels) != 4 || meter.Channels[3].PeakDBFS != -9 || meter.MomentaryLUFS != -20 || h.AudioSoloMask != 8 || h.AudioMuteMask != 2 {
			t.Fatal(h, meter, r.LastError.Peek())
		}
	})

	t.Run("user compares aligned takes and closes Studio without leaving filters or database handles", func(t *testing.T) {
		// Given two camera clips starting five frames apart.
		a, s := reviewPlayer(t)
		dir := t.TempDir()
		fileA := reviewMovie(t, dir, "A.mov", "01:14:24:00")
		fileB := reviewMovie(t, dir, "B.mov", "01:14:23:20")
		reviewLoad(t, s.Core, fileA)
		if a.Menu.BuildContextMenu(s.Core).ItemByID("ctx.review") != nil {
			t.Fatal("Cinema context menu must hide ctx.review before entering Studio")
		}
		a.withReviewMenu(menu.MenuDeps{}).OnToggleStudioMode(s.Core)
		r := s.Review
		table := reviewCube(t, dir, "look.cube")
		r.ChooseLUTPath = func() (string, error) { return table, nil }
		r.ChooseComparePath = func() (string, error) { return fileB, nil }
		// When loading the chosen look and B take, then compare aligns the source clocks.
		reviewClickMenu(t, a, "loadLUT")
		reviewClickMenu(t, a, "colorPreset."+string(color.PresetDisplayP3))
		reviewClickMenu(t, a, "compareFile")
		h := r.HUD.Peek()
		if !h.CompareActive || h.CompareNameB != "B.mov" || h.CompareSession.Alignment != compare.AlignTimecode || h.CompareSession.FrameOffset != 5 || h.CompareSession.Mode != compare.ModeWipe || h.ColorPreset != color.PresetDisplayP3 || h.TechLUTPath != table || r.Clip.Peek().AssignedLUT != table {
			t.Fatal(h, r.LastError.Peek())
		}
		actions := r.HUDActions()
		next := h.CompareSession
		next.FrameOffset++
		next.SplitPos = .35
		for _, mode := range []compare.Mode{compare.ModeWipe, compare.ModeSideBySide, compare.ModeDifference, compare.ModeToggle} {
			next.Mode = mode
			actions.OnUpdateCompare(next)
			if got := r.HUD.Peek().CompareSession; got.Mode != mode || got.FrameOffset != 6 || got.SplitPos != .35 {
				t.Fatal(got, r.LastError.Peek())
			}
		}
		actions.OnCloseCompare()
		s.Main.HandleDroppedPathsWithMods([]string{fileB}, true)
		if !r.HUD.Peek().CompareActive || r.HUD.Peek().CompareSession.FrameOffset != 5 {
			t.Fatal("compare drop", r.LastError.Peek())
		}
		modes := []extman.HDRScopeMode{extman.HDRScopeWaveform, extman.HDRScopeVectorscope, extman.HDRScopeFalseColor}
		_, err := sourceplugin.Store().InstallBundled(t.Context(), extman.HDRScopes, a.Plugins)
		reviewOK(t, err)
		actions.OnUpdateScopes(extman.HDRScopesOptions{Tap: extman.ScopeTapPostLUT, FalseColorScale: extman.FalseColorIRE, Layout: extman.ScopeLayoutFullCanvas}, modes)
		reviewClickMenu(t, a, "toggleScopes")
		h = r.HUD.Peek()
		if !h.ScopesActive || h.ScopesOptions.FalseColorScale != extman.FalseColorIRE || !slices.Equal(h.ScopesModes, modes) {
			t.Fatal(h.ScopesOptions)
		}
		paths, err := s.Core.MPV.ShaderStack()
		reviewOK(t, err)
		if len(paths) < 2 {
			t.Fatal("missing compare and scopes hooks", paths)
		}
		var scopes bool
		for _, path := range paths {
			data, err := os.ReadFile(path)
			reviewOK(t, err)
			if strings.Contains(path, "hdr-scopes") {
				expected, err := extman.HDRScopesShader(h.ScopesOptions)
				reviewOK(t, err)
				scopes = extman.HDRScopesABI == 2 && string(data) == string(expected)
			}
		}
		if !scopes {
			t.Fatal("wrong composite scopes shader", paths)
		}
		// When the player closes, then shaders disappear and later changes no longer reach the HUD.
		s.Core.Shutdown()
		reviewOK(t, a.Config.Set(config.KeyReviewGuideAspect, "9:16"))
		if r.HUD.Peek().Guides.Aspect != h.Guides.Aspect || !errors.Is(r.SetRating(3), fs.ErrClosed) {
			t.Fatal("session still active")
		}
		for _, path := range paths {
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(path, err)
			}
		}
		svc := a.Review
		reviewOK(t, a.Shutdown())
		if _, err := svc.Store(); !errors.Is(err, fs.ErrClosed) {
			t.Fatal("database still open", err)
		}
	})
}

// Serve the original bytes and their DAV properties through the production
// WebDAV client and the player's independent loopback streaming gateway.
func reviewDAV(t *testing.T, file string) *vfs.WebDAV {
	t.Helper()
	info, err := os.Stat(file)
	reviewOK(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/take.mov" {
			http.NotFound(w, r)
			return
		}
		if r.Method == "PROPFIND" {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprintf(w, `<multistatus xmlns="DAV:"><response><href>/take.mov</href><propstat><prop><getcontentlength>%d</getcontentlength><getlastmodified>%s</getlastmodified></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`, info.Size(), info.ModTime().UTC().Format(http.TimeFormat))
			return
		}
		http.ServeFile(w, r, file)
	}))
	t.Cleanup(srv.Close)
	dav, err := vfs.NewWebDAV(vfs.WebDAVConfig{ID: "dailies", URL: srv.URL + "/", Client: srv.Client()})
	reviewOK(t, err)
	return dav
}

func TestReviewWorkbench(t *testing.T) {
	t.Run("user revisits a local take and sees a cached frame until the file changes", func(t *testing.T) {
		// Given a real timecoded clip whose metadata is already known before browsing.
		ctx := t.Context()
		dir := t.TempDir()
		path := reviewMovie(t, dir, "take.mov", "01:14:24:00")
		a := reviewApp(t)
		cache, err := ffmpeg.NewThumbnailCache(t.TempDir(), 10)
		reviewOK(t, err)
		a.ThumbnailCache = cache
		h := a.reviewCullHost()
		_, _, err = a.Review.ProbeClip(ctx, "local", path)
		reviewOK(t, err)
		changed := make(chan [2]string, 4)
		var notifier uireview.CullChangeNotifier = h
		off := notifier.SubscribeChanges(func(id, path string) { changed <- [2]string{id, path} })
		defer off()
		// When opening the folder, the first immutable snapshot needs no frame decode.
		list := func() uireview.CullEntry {
			t.Helper()
			rows, err := h.ListDirectory(ctx, "local", dir)
			reviewOK(t, err)
			if len(rows) != 1 || rows[0].Clip.StartTC != "01:14:24:00" || rows[0].Clip.TechMeta.BitDepth != 10 {
				t.Fatal(rows)
			}
			return rows[0]
		}
		first := list()
		select {
		case event := <-changed:
			if event != [2]string{"local", dir} {
				t.Fatal(event)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no refresh after extracting the poster for an already probed clip")
		}
		// Then the returned frame is 16:9, persisted for other windows, and reused on return.
		fresh := list()
		if fresh.Thumbnail == nil || first.Thumbnail != nil {
			t.Fatal("missing frame or mutated original directory snapshot")
		}
		if w, height := fresh.Thumbnail.Size(); w <= 0 || 9*w != 16*height {
			t.Fatal(w, height)
		}
		key, err := ffmpeg.NewCacheKey(path, 360)
		reviewOK(t, err)
		frame, hit, err := cache.LookupFrame(ctx, key, 0)
		reviewOK(t, err)
		if !hit || frame.Width != 160 || frame.Height != 90 || frame.RGBA[2] < 180 {
			t.Fatal("the shared cache did not contain the blue source frame")
		}
		_, err = h.ListDirectory(ctx, "local", t.TempDir())
		reviewOK(t, err)
		if again := list(); again.Thumbnail != fresh.Thumbnail {
			t.Fatal("lost the cached poster on return")
		}
		changedAt := first.Entry.ModTime.Add(time.Minute)
		reviewOK(t, os.Chtimes(path, changedAt, changedAt))
		if replaced := list(); replaced.Thumbnail != nil || replaced.Clip.ID != first.Clip.ID {
			t.Fatal("used a stale poster or discarded the clip identity")
		}
	})

	t.Run("user sees every registered file source without movie server libraries", func(t *testing.T) {
		// Given local fixtures for each remote provider kind.
		a := reviewApp(t)
		w := a.newWelcomeWindow("test")
		kinds := map[string]vfs.SourceKind{"smb": vfs.SourceSMB, "nfs": vfs.SourceNFS, "webdav": vfs.SourceWebDAV, "r2": vfs.SourceS3, "s3": vfs.SourceS3, "sftp": vfs.SourceSFTP, "ftp": vfs.SourceFTP}
		for id, kind := range kinds {
			reviewRemote(t, a.Review, t.TempDir(), id, kind)
		}
		reviewRemote(t, a.Review, t.TempDir(), "movies", vfs.SourcePlex)
		// When opening Studio, then all file providers have their own badge.
		w.SetWorkspaceMode(review.ModeStudio)
		sources, err := a.reviewCullHost().ListSources(t.Context())
		reviewOK(t, err)
		for _, source := range sources {
			if source.ID == "movies" {
				t.Fatal("movie server included in culling")
			}
			if kind, ok := kinds[source.ID]; ok && source.Kind == kind && source.Badge == strings.ToUpper(source.ID) {
				delete(kinds, source.ID)
			}
		}
		if len(kinds) != 0 {
			t.Fatal("missing file providers", kinds)
		}
	})
	t.Run("user culls a local and WebDAV take independently and opens the remote selection in Studio", func(t *testing.T) {
		// Given a separate movie library and identical filenames on a card and WebDAV.
		ctx := t.Context()
		a, s := reviewPlayer(t)
		reviewOK(t, a.Config.Set(config.KeyAlwaysOpenInNewWindow, false))
		reviewOK(t, a.Config.Set(config.KeyDownloadDir, t.TempDir()))
		a.initializeHistoryWindows("test")
		reviewOK(t, a.ensureMediaPlatform())
		reviewOK(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: "film", Kind: "movie", Title: "Untouched", Rating: 8}))
		dir := t.TempDir()
		file := reviewMovie(t, dir, "take.mov", "01:14:24:00")
		reviewOK(t, a.VFSRegistry.Register(reviewDAV(t, file)))
		h := a.reviewCullHost()
		// When switching the real Welcome window to the workbench.
		w := a.WelcomeWindow
		if w.WorkspaceMode() != review.ModeCinema {
			t.Fatal("expected Cinema welcome")
		}
		a.withReviewMenu(menu.MenuDeps{}).OnOpenStudioWorkbench()
		tt := ui.NewTester(w.View(), 1440, 860)
		defer tt.Close()
		tt.Frame()
		if _, ok := tt.Find("Studio Culling Workbench"); !ok || w.WorkspaceMode() != review.ModeStudio {
			t.Fatal("missing workbench")
		}
		for _, label := range []string{"Welcome Navigation", "Welcome Page Title", "Section Title Continue Watching"} {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("%q leaked into Studio", label)
			}
		}
		local, err := h.ListDirectory(ctx, "local", dir)
		reviewOK(t, err)
		if len(local) != 1 || local[0].Clip.Path != file {
			t.Fatal(local)
		}
		reviewOK(t, tt.Click("Cull Source dailies"))
		tt.Frame()
		clip, _, err := a.Review.ProbeClip(ctx, "dailies", "take.mov")
		reviewOK(t, err)
		if _, ok := tt.Find("Cull Clip Card " + clip.ID); !ok || clip.ID == local[0].Clip.ID {
			t.Fatal("missing independent DAV card", clip)
		}
		chips := uireview.FormatClipSpecChips(*clip)
		for _, want := range []string{"90p 25p", "10-bit 4:2:2", "4ch"} {
			if !slices.Contains(chips, want) {
				t.Fatalf("missing %s badge in %v", want, chips)
			}
		}
		db, err := a.Review.Store()
		reviewOK(t, err)
		reviewOK(t, tt.Focus("Studio Culling Workbench"))
		tt.Key(0, ui.KeyRight)
		for n := 1; n <= 5; n++ {
			tt.Key(0, ui.Key1+ui.Key(n-1))
			got, err := db.GetClip(ctx, clip.ID)
			if err != nil || got.Rating != n {
				t.Fatal("rating", n, got, err)
			}
		}
		tt.Key(ui.Shift, ui.Key3)
		tt.Key(0, ui.KeyX)
		table := reviewCube(t, dir, "Shared.cube")
		reviewOK(t, h.AssignLUT(ctx, []string{local[0].Clip.ID, clip.ID}, table))
		got, err := db.GetClip(ctx, clip.ID)
		reviewOK(t, err)
		card, err := db.GetClip(ctx, local[0].Clip.ID)
		reviewOK(t, err)
		if got.ColorLabel != "green" || !got.Rejected || got.AssignedLUT != table || card.AssignedLUT != table || card.Rating != 0 || card.Rejected {
			t.Fatal(got, card)
		}
		// Then local opens use disk paths and remote playback keeps the source ID and edits.
		h.OpenInStudio(card)
		reviewLoaded(s.Core)
		if c := s.Review.Clip.Peek(); c == nil || c.ID != card.ID || s.Core.Info.Snapshot().CurrentURL != file {
			t.Fatal(c, s.Review.LastError.Peek())
		}
		reviewOK(t, h.ToggleRejected(ctx, got.ID))
		reviewOK(t, tt.Click("Cull Source dailies"))
		tt.Frame()
		reviewOK(t, tt.Click("Open Clip In Studio "+got.ID))
		reviewLoaded(s.Core)
		input := s.Core.Info.Snapshot().CurrentURL
		if c := s.Review.Clip.Peek(); c == nil || c.ID != got.ID || c.Path != "take.mov" || c.SourceID != "dailies" || c.Rating != 5 || s.Review.HUD.Peek().WorkspaceMode != review.ModeStudio || s.Review.HUD.Peek().TechLUTPath != table || !strings.HasPrefix(input, "http://127.0.0.1:") {
			t.Fatal(c, input, s.Review.LastError.Peek())
		}
		// Comparing the disk copy reloads A. The VFS identity and token must survive.
		s.Main.HandleDroppedPathsWithMods([]string{file}, true)
		reviewLoaded(s.Core)
		if c := s.Review.Clip.Peek(); c == nil || c.ID != got.ID || !s.Review.HUD.Peek().CompareActive {
			t.Fatal("lost remote A during comparison", c, s.Review.LastError.Peek())
		}
		res, err := http.Get(input)
		reviewOK(t, err)
		streamed, err := io.ReadAll(res.Body)
		res.Body.Close()
		reviewOK(t, err)
		original, err := os.ReadFile(file)
		reviewOK(t, err)
		if !bytes.Equal(streamed, original) {
			t.Fatal("incorrect gateway bytes")
		}
		// Workbench exports must retain the two identities without embedding the playback token.
		dest := filepath.Join(dir, "selection.json")
		h.ChooseExportPath = func(uireview.ExportFormat, string) (string, error) { return dest, nil }
		reviewOK(t, h.ExportBundle(ctx, "json-report", export.ExportBundle{
			Title: "Dailies", Clips: []export.ClipBundle{{Clip: card}, {Clip: got}},
		}))
		data, err := os.ReadFile(dest)
		reviewOK(t, err)
		var report struct{ Clips []struct{ Clip store.Clip } }
		reviewOK(t, json.Unmarshal(data, &report))
		if len(report.Clips) != 2 || report.Clips[0].Clip.ID != card.ID || report.Clips[1].Clip.ID != got.ID || report.Clips[1].Clip.Rating != 5 || report.Clips[1].Clip.Rejected || bytes.Contains(data, []byte("127.0.0.1")) {
			t.Fatal("invalid workbench selection", report)
		}
		s.Core.Shutdown()
		res, err = http.Get(input)
		reviewOK(t, err)
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatal("stream still reachable", res.StatusCode)
		}
		films, err := a.LibraryDB.ListMediaItems(ctx)
		reviewOK(t, err)
		if len(films) != 1 || films[0].Title != "Untouched" || films[0].Rating != 8 {
			t.Fatal(films)
		}
	})
}

func TestReviewHandoff(t *testing.T) {
	t.Run("user turns transcript cues and a drawn frame into portable review notes and eight exports", func(t *testing.T) {
		// Given an unmodified camera original and two adjacent interview cues.
		a, s := reviewPlayer(t)
		dir := t.TempDir()
		file := reviewMovie(t, dir, "Interview.mov", "01:14:24:00")
		before, err := os.Stat(file)
		reviewOK(t, err)
		original, err := os.ReadFile(file)
		reviewOK(t, err)
		caption := reviewFile(t, dir, "Interview.srt", "1\n00:00:03,000 --> 00:00:03,900\nFirst line\n\n2\n00:00:04,000 --> 00:00:05,000\nSecond line\n")
		reviewOK(t, a.Config.Set(config.KeyReviewSidecarAutoSave, true))
		reviewLoad(t, s.Core, file)
		s.Core.Info.Update(func(p *player.Snapshot) {
			p.SID = 1
			p.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub, Codec: "subrip", External: true, ExternalFilename: caption, Selected: true}}
		})
		if a.Menu.BuildContextMenu(s.Core).ItemByID("ctx.review") != nil {
			t.Fatal("Cinema context menu must hide ctx.review")
		}
		a.withReviewMenu(menu.MenuDeps{}).OnToggleStudioMode(s.Core)
		tt := ui.NewTester(s.Main.View, 1500, 940)
		defer tt.Close()
		tt.Frame()
		reviewOK(t, tt.Focus("BeePlayer Main Window"))
		// When marking a one-second range, annotating frame 37 and creating a second range from captions.
		position := func(frame int) { s.Core.Info.Update(func(p *player.Snapshot) { p.Position = float64(frame) / 25 }) }
		position(25)
		tt.Key(0, ui.KeyI)
		position(49)
		tt.Key(0, ui.KeyO)
		tt.Key(ui.Shift, ui.KeyA)
		position(37)
		tt.Key(0, ui.Key5)
		tt.Key(ui.Shift, ui.Key3)
		tt.Key(0, ui.KeyX)
		tt.Key(0, ui.KeyD)
		r := s.Review
		r.Draw.State.Update(func(d uireview.DrawState) uireview.DrawState {
			d.Commit(store.VectorDrawing{Shape: store.ShapeArrow, Color: "#ff0000", StrokeWidth: .004, Points: []store.Point{{X: .1, Y: .2}, {X: .6, Y: .8}}})
			return d
		})
		tt.Key(0, ui.KeyM)
		tt.Key(0, ui.KeyEscape)
		reviewOK(t, tt.Click("Toggle Markers Pane"))
		tt.Frame()
		if _, ok := tt.Find("Review Markers Sidebar Pane"); !ok || r.HUD.Peek().MarkerCount != 1 {
			t.Fatal("marker pane missing", r.LastError.Peek())
		}
		s.Sidebar.Show(beeui.SidebarTranscript)
		tt.Advance(500 * time.Millisecond)
		cues, err := sidebar.LoadExternalTranscript(t.Context(), caption, "auto")
		reviewOK(t, err)
		if len(cues) != 2 {
			t.Fatal(cues)
		}
		deadline := time.Now().Add(5 * time.Second)
		for _, cue := range cues {
			label := "Select cue " + cue.ID
			for {
				tt.Frame()
				if _, ok := tt.Find(label); ok {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("transcript did not load", label)
				}
			}
			reviewOK(t, tt.Click(label))
		}
		reviewOK(t, tt.Click(i18n.T("review.subclips.fromTranscript")))
		// Then the database and sidecar agree on the source frames, cue text and normalized drawing.
		saved, err := store.ReadSidecar(file)
		reviewOK(t, err)
		if len(saved.Subclips) != 2 || saved.Subclips[0].InFrame != 25 || saved.Subclips[0].OutFrame != 50 || saved.Subclips[1].InFrame != 75 || saved.Subclips[1].OutFrame != 125 || saved.Subclips[1].Notes != "First line\nSecond line" || len(saved.Markers) != 1 || saved.Markers[0].FrameNum != 37 || saved.Clip.Rating != 5 || saved.Clip.ColorLabel != "green" || !saved.Clip.Rejected {
			t.Fatal(saved, r.LastError.Peek())
		}
		drawings, err := saved.Markers[0].Drawings()
		reviewOK(t, err)
		if len(drawings) != 1 || drawings[0].Shape != store.ShapeArrow || len(drawings[0].Points) != 2 || drawings[0].Points[1] != (store.Point{X: .6, Y: .8}) {
			t.Fatal(drawings)
		}
		d := a.withReviewMenu(menu.MenuDeps{})
		for _, format := range []string{"fcpxml", "premiere-xml", "edl", "resolve-csv", "otio", "html-report", "md-report", "json-report"} {
			dest := filepath.Join(dir, format)
			r.ChooseExportPath = func(f uireview.ExportFormat, title string) (string, error) {
				if strings.ReplaceAll(string(f), "_", "-") != format || title != "Interview.mov" {
					return "", fmt.Errorf("unexpected export %q %q", f, title)
				}
				return dest, nil
			}
			if format == "fcpxml" {
				reviewClickMenu(t, a, "export.fcpxml")
			} else {
				d.OnExportReviewNLE(s.Core, format)
			}
			data, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("%s: %v (%s)", format, err, r.LastError.Peek())
			}
			checkReviewExport(t, format, data)
		}
		reviewOK(t, a.Shutdown())
		db, err := store.Open(filepath.Join(a.dataDir, "review.db"))
		reviewOK(t, err)
		defer db.Close()
		subs, err := db.ListSubclips(t.Context(), saved.Clip.ID)
		reviewOK(t, err)
		notes, err := db.ListMarkers(t.Context(), saved.Clip.ID)
		reviewOK(t, err)
		if len(subs) != 2 || subs[1].Notes != saved.Subclips[1].Notes || len(notes) != 1 || notes[0].DrawingJSON != saved.Markers[0].DrawingJSON {
			t.Fatal(subs, notes)
		}
		after, err := os.Stat(file)
		reviewOK(t, err)
		data, err := os.ReadFile(file)
		reviewOK(t, err)
		if !bytes.Equal(data, original) || !before.ModTime().Equal(after.ModTime()) {
			t.Fatal("review modified source media")
		}
	})
}

func checkReviewExport(t *testing.T, format string, data []byte) {
	t.Helper()
	has := func(tokens ...string) {
		t.Helper()
		for _, token := range tokens {
			if !bytes.Contains(data, []byte(token)) {
				t.Fatalf("%s missing %q: %.1200s", format, token, data)
			}
		}
	}
	switch format {
	case "fcpxml":
		var doc struct {
			XMLName xml.Name `xml:"fcpxml"`
			Version string   `xml:"version,attr"`
			Clips   []struct {
				Start  string `xml:"start,attr"`
				Marker struct {
					Start string `xml:"start,attr"`
				} `xml:"marker"`
				Note string `xml:"note"`
			} `xml:"library>event>project>sequence>spine>asset-clip"`
		}
		reviewOK(t, xml.Unmarshal(data, &doc))
		if doc.Version != "1.10" || len(doc.Clips) != 2 || doc.Clips[0].Start != "4465s" || doc.Clips[0].Marker.Start != "111637/25s" || doc.Clips[1].Note != "First line\nSecond line" {
			t.Fatal(doc)
		}
		has("Interview.mov")
	case "premiere-xml":
		var doc struct {
			XMLName xml.Name `xml:"xmeml"`
			Version string   `xml:"version,attr"`
			Clips   []struct {
				In     int    `xml:"in"`
				Out    int    `xml:"out"`
				Marker int    `xml:"marker>in"`
				TC     string `xml:"file>timecode>string"`
			} `xml:"sequence>media>video>track>clipitem"`
		}
		reviewOK(t, xml.Unmarshal(data, &doc))
		if doc.Version != "5" || len(doc.Clips) != 2 || doc.Clips[0].In != 25 || doc.Clips[0].Out != 50 || doc.Clips[0].Marker != 37 || doc.Clips[0].TC != "01:14:24:00" || doc.Clips[1].In != 75 {
			t.Fatal(doc)
		}
		has("Interview.mov", "Second line")
	case "edl":
		var cuts [][]string
		for line := range strings.SplitSeq(string(data), "\n") {
			if len(line) > 0 && line[0] >= '0' && line[0] <= '9' {
				cuts = append(cuts, strings.Fields(line))
			}
		}
		if len(cuts) != 2 || len(cuts[0]) != 8 || len(cuts[1]) != 8 || cuts[0][4] != "01:14:25:00" || cuts[0][5] != "01:14:26:00" || cuts[1][4] != "01:14:27:00" {
			t.Fatal(cuts)
		}
		has("FCM: NON-DROP FRAME", "Interview.mov", "First line Second line", "* COMMENT: 00:00:00:12")
	case "resolve-csv":
		rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
		reviewOK(t, err)
		if len(rows) != 2 || len(rows[0]) != 9 || rows[0][1] != "Record In" || rows[1][1] != "00:00:00:12" || rows[1][2] != "00:00:00:13" || rows[1][4] != "note" {
			t.Fatal(rows)
		}
	case "otio":
		var doc struct {
			Schema string `json:"OTIO_SCHEMA"`
			Tracks struct {
				Children []struct {
					Children []struct {
						Markers []struct {
							Range struct {
								Start struct{ Value int } `json:"start_time"`
							} `json:"marked_range"`
						}
					}
				}
			}
		}
		reviewOK(t, json.Unmarshal(data, &doc))
		tracks := doc.Tracks.Children
		if doc.Schema != "Timeline.1" || len(tracks) < 1 || len(tracks[0].Children) != 2 || len(tracks[0].Children[0].Markers) != 1 || tracks[0].Children[0].Markers[0].Range.Start.Value != 111637 {
			t.Fatal(doc)
		}
		has("Interview.mov", "Second line", "Marker.2")
	case "html-report":
		dec := xml.NewDecoder(bytes.NewReader(data))
		dec.Strict = false
		dec.AutoClose = xml.HTMLAutoClose
		dec.Entity = xml.HTMLEntity
		var doc struct {
			XMLName xml.Name `xml:"html"`
			Title   string   `xml:"head>title"`
		}
		reviewOK(t, dec.Decode(&doc))
		if doc.Title != "Interview.mov" {
			t.Fatal(doc)
		}
		has("data:image/jpeg;base64,", "<svg", "</svg>", "#ff0000", "First line", "01:14:25:12", "01:14:27:00")
	case "md-report":
		lines := strings.Split(string(data), "\n")
		var items int
		for _, line := range lines {
			if strings.HasPrefix(line, "- **") {
				items++
			}
		}
		if items != 3 || lines[0] != "# Interview\\.mov" {
			t.Fatal(lines)
		}
		has("### Subclips", "### Markers", "01\\:14\\:25\\:12", "First line Second line")
	case "json-report":
		var doc struct {
			Clips []struct {
				Clip     store.Clip
				Subclips []struct{ Subclip store.Subclip }
				Markers  []struct {
					Timecode string
					Marker   store.Marker
				}
			}
		}
		reviewOK(t, json.Unmarshal(data, &doc))
		if len(doc.Clips) != 1 || filepath.Base(doc.Clips[0].Clip.Path) != "Interview.mov" || len(doc.Clips[0].Subclips) != 2 || doc.Clips[0].Subclips[1].Subclip.InFrame != 75 || len(doc.Clips[0].Markers) != 1 || doc.Clips[0].Markers[0].Timecode != "01:14:25:12" || doc.Clips[0].Markers[0].Marker.DrawingJSON == "" {
			t.Fatal(doc)
		}
	default:
		t.Fatal("unverified format", format)
	}
}
