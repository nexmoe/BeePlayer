// Surface: native file and transfer drops on the home, settings and player views (headless MyGo).
package app

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func newDropTestApp(t *testing.T) (*Application, *ui.Tester) {
	t.Helper()
	a := v2App(t, t.TempDir())
	a.SettingsWindow = a.newSettingsWindow("test", "", &UpdateController{config: a.Config})
	a.initializeHistoryWindows("test")
	home := ui.NewTester(a.WelcomeWindow.View(), 1080, 720)
	t.Cleanup(func() { home.SetLocale(""); home.Close() })
	home.SetLocale("en")
	home.Frame()
	return a, home
}

func TestBeePluginDrop(t *testing.T) {
	const id = "org.beeplayer.test.drop"
	center := ui.Point{X: 540, Y: 360}
	checkPreview := func(t *testing.T, a *Application, home *ui.Tester) {
		t.Helper()
		home.Frame()
		home.Advance(400 * time.Millisecond)
		if _, ok := home.Find("Install Drop Demo"); !ok || !home.HasText(id) {
			t.Fatalf("expected a visible installation prompt for Drop Demo, got %v", home.Texts())
		}
		if a.Plugins.Plugin(id) != nil {
			t.Fatal("plugin installed without confirmation")
		}
	}

	t.Run("user can cancel a drop on Home and confirm installation after dropping again in Settings", func(t *testing.T) {
		// Given a local plugin that has never been installed.
		a, home := newDropTestApp(t)
		pkg := packTestBeePlugin(t, id, "Drop Demo", "1.0.0", "")
		// When the user drops it on Home, cancels and drops it on the resulting Settings page.
		if !home.DropFiles(center, pkg) {
			t.Fatal("home rejected the plugin file")
		}
		checkPreview(t, a, home)
		checkPluginE2E(t, home.Click("Cancel"))
		home.Advance(400 * time.Millisecond)
		if a.SettingsWindow.IsPluginDialogOpen() || a.Plugins.Plugin(id) != nil {
			t.Fatal("cancel did not dismiss the prompt without installing")
		}
		data, err := transfer.FileData(pkg)
		checkPluginE2E(t, err)
		if home.DropData(center, data, transfer.Copy) == transfer.None {
			t.Fatal("settings rejected the plugin file")
		}
		checkPreview(t, a, home)
		checkPluginE2E(t, home.Click("Install Drop Demo"))
		// Then the confirmed version is enabled without ever creating a player.
		waitForPlugin(t, "Drop Demo to be installed and enabled", func() bool {
			home.Frame()
			p := a.Plugins.Plugin(id)
			return p != nil && p.Available() && p.Manifest.Version == "1.0.0" && a.SettingsWindow.PendingLocalPluginArchive() == ""
		})
		if len(a.Players.All()) != 0 {
			t.Fatal("opening a package started a player")
		}
	})

	t.Run("user can review a plugin in the player without replacing the current track", func(t *testing.T) {
		// Given a paused local track and a package with spaces and a mixed-case extension.
		a, home := newDropTestApp(t)
		configureV2Player(t, a)
		clip := filepath.Join(t.TempDir(), "playing.wav")
		checkPluginE2E(t, os.WriteFile(clip, pluginE2EWave(), 0600))
		core := a.Players.NewPlayerCore()
		view := ui.NewTester(a.session(core).Main.View, 1080, 720)
		t.Cleanup(view.Close)
		view.Frame()
		core.OpenURLString(clip)
		waitForPlayback(t, core, func(s player.Snapshot) bool {
			return s.State == model.StatePlaying && len(s.Playlist) == 1 && s.Duration > 0
		})
		// Mount the video surface before pausing, since the initial attachment starts playback.
		view.Frame()
		checkPluginE2E(t, core.Pause())
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.State == model.StatePaused })
		view.Frame()
		pkg := filepath.Join(t.TempDir(), "Drop Demo.BeePlugin")
		checkPluginE2E(t, os.Rename(packTestBeePlugin(t, id, "Drop Demo", "1.0.0", ""), pkg))
		// When the player receives a file URL through the system drag-and-drop API.
		data, err := transfer.URLData((&url.URL{Scheme: "file", Path: filepath.ToSlash(pkg)}).String())
		checkPluginE2E(t, err)
		if view.DropData(center, data, transfer.Copy) == transfer.None {
			t.Fatal("player rejected the plugin file URL")
		}
		// Then the package is offered for review and the original track stays paused.
		checkPreview(t, a, home)
		if s := core.Info.Snapshot(); s.State != model.StatePaused || s.CurrentURL != clip || len(s.Playlist) != 1 || s.Playlist[0].Filename != clip {
			t.Fatalf("drop changed playback: %s %s %+v", s.State, s.CurrentURL, s.Playlist)
		}
	})

	t.Run("user can drop media and a plugin together without adding the plugin to the playlist", func(t *testing.T) {
		// Given an open player, a real audio file and a plugin.
		a, home := newDropTestApp(t)
		configureV2Player(t, a)
		checkPluginE2E(t, a.Config.Set(config.KeyPlaylistAutoAdd, false))
		checkPluginE2E(t, a.Config.Set(config.KeyPauseWhenOpen, true))
		core := a.Players.NewPlayerCore()
		view := ui.NewTester(a.session(core).Main.View, 1080, 720)
		t.Cleanup(view.Close)
		view.Frame()
		clip := filepath.Join(t.TempDir(), "music.wav")
		checkPluginE2E(t, os.WriteFile(clip, pluginE2EWave(), 0600))
		pkg := packTestBeePlugin(t, id, "Drop Demo", "1.0.0", "")
		// When both files are dropped on the player.
		if !view.DropFiles(center, pkg, clip) {
			t.Fatal("player rejected a mixed drop")
		}
		// Then the plugin awaits confirmation and only the audio file plays in this player.
		checkPreview(t, a, home)
		waitForPlayback(t, core, func(s player.Snapshot) bool {
			return s.CurrentURL == clip && len(s.Playlist) == 1 && s.Playlist[0].Filename == clip
		})
	})

	t.Run("user sees the plugin prompt above an embedded player and can return to playback", func(t *testing.T) {
		// Given a player covering the single application window.
		t.Cleanup(platform.SetSingleWindowOverride(1))
		a, home := newDropTestApp(t)
		core := a.Players.NewPlayerCore()
		a.presentPlayer(a.session(core))
		home.Frame()
		home.Advance(time.Second)
		pkg := packTestBeePlugin(t, id, "Drop Demo", "1.0.0", "")
		// When the user drops a package onto the player.
		if !home.DropFiles(center, pkg) {
			t.Fatal("embedded player rejected the file")
		}
		// Then the dialog is usable, with the player still available after dismissal.
		checkPreview(t, a, home)
		checkPluginE2E(t, home.Click("Cancel"))
		if !a.WelcomeWindow.HasActivePlayer() || a.Players.Active() != core {
			t.Fatal("reviewing a plugin closed the player")
		}
	})

	t.Run("user sees an error for a damaged package dropped on the mini player", func(t *testing.T) {
		// Given an open mini player and a damaged package.
		a, home := newDropTestApp(t)
		core := a.Players.NewPlayerCore()
		mini := ui.NewTester(a.session(core).Mini.View, 360, 240)
		t.Cleanup(mini.Close)
		mini.Frame()
		bad := filepath.Join(t.TempDir(), "broken.beeplugin")
		checkPluginE2E(t, os.WriteFile(bad, []byte("broken"), 0600))
		// When the damaged file is dropped.
		if !mini.DropFiles(ui.Point{X: 180, Y: 120}, bad) {
			t.Fatal("mini player rejected the file")
		}
		// Then validation reports the problem without offering installation or starting playback.
		home.Frame()
		home.Advance(400 * time.Millisecond)
		if !home.HasText("Could not verify this package.") || a.SettingsWindow.IsPluginDialogOpen() || core.Info.Snapshot().CurrentURL != "" {
			t.Fatal("expected an invalid archive error without an installation dialog or playback")
		}
	})
}

func TestDropVideoAndAudio(t *testing.T) {
	video := reviewMovie(t, t.TempDir(), "Sample Clip.mov", "01:00:00:00")
	audio := filepath.Join(t.TempDir(), "Audio Track.wav")
	checkPluginE2E(t, os.WriteFile(audio, pluginE2EWave(), 0600))
	for _, surface := range []string{"Home", "Settings", "player", "embedded player", "mini player"} {
		t.Run("user plays a dropped video and then an audio file on "+surface, func(t *testing.T) {
			// Given a window with playback configured to reuse the current player.
			if surface == "embedded player" {
				t.Cleanup(platform.SetSingleWindowOverride(1))
			}
			a, home := newDropTestApp(t)
			configureV2Player(t, a)
			checkPluginE2E(t, a.Config.Set(config.KeyAlwaysOpenInNewWindow, false))
			checkPluginE2E(t, a.Config.Set(config.KeyPlaylistAutoAdd, false))
			view, point := home, ui.Point{X: 540, Y: 360}
			switch surface {
			case "Settings":
				a.WelcomeWindow.OpenSettings(settings.PagePlugin)
			case "player":
				view = ui.NewTester(a.session(a.Players.NewPlayerCore()).Main.View, 1080, 720)
				t.Cleanup(view.Close)
			case "embedded player":
				a.presentPlayer(a.session(a.Players.NewPlayerCore()))
			case "mini player":
				view = ui.NewTester(a.session(a.Players.NewPlayerCore()).Mini.View, 360, 240)
				t.Cleanup(view.Close)
				point = ui.Point{X: 180, Y: 120}
			}
			view.Frame()
			view.Advance(time.Second)

			// When a video is dropped directly and the user then drops an audio file via the system transfer API.
			if !view.DropFiles(point, video) {
				t.Fatal("video drop was rejected")
			}
			core := a.Players.Active()
			if core == nil || core.Info.Snapshot().CurrentURL != video {
				t.Fatal("the dropped video did not open")
			}
			waitForPlayback(t, core, func(s player.Snapshot) bool {
				return s.State == model.StatePlaying && s.CurrentURL == video && s.IsAudioOnly == model.MediaNotAudio && s.VideoCodec != ""
			})
			data, err := transfer.FileData(audio)
			checkPluginE2E(t, err)
			if view.DropData(point, data, transfer.Copy) == transfer.None {
				t.Fatal("audio drop was rejected")
			}

			// Then the same player decodes the audio and the plugin installer stays closed.
			waitForPlayback(t, core, func(s player.Snapshot) bool {
				return s.State == model.StatePlaying && s.CurrentURL == audio && s.IsAudioOnly == model.MediaIsAudio && s.AudioCodec != ""
			})
			if len(a.Players.All()) != 1 || a.Players.Active() != core || a.SettingsWindow.IsPluginDialogOpen() {
				t.Fatal("media drop opened an extra player or installation dialog")
			}
		})
	}
}

// MyGo's headless view driver only sends element drops. Exercise the native
// window callback directly for files dropped outside those elements.
func TestAuxiliaryWindowFileDrop(t *testing.T) {
	t.Run("user opens media from a utility window and reviews a plugin without a second player", func(t *testing.T) {
		// Given an app with no playback window.
		a, home := newDropTestApp(t)
		configureV2Player(t, a)
		track := filepath.Join(t.TempDir(), "Track.wav")
		checkPluginE2E(t, os.WriteFile(track, pluginE2EWave(), 0600))
		pkg := packTestBeePlugin(t, "org.beeplayer.test.aux", "Aux Drop", "1.0.0", "")
		// When a window receives a drop that no individual control has handled.
		a.handleWindowFileDrop(&mygo.FileDropEvent{Paths: []string{track, pkg}})
		home.Frame()
		home.Advance(400 * time.Millisecond)
		// Then only the track plays and the package waits for confirmation.
		waitForPlayback(t, a.Players.Active(), func(s player.Snapshot) bool {
			return s.CurrentURL == track && s.State == model.StatePlaying && len(s.Playlist) == 1
		})
		if _, found := home.Find("Install Aux Drop"); !found || len(a.Players.All()) != 1 || a.Plugins.Plugin("org.beeplayer.test.aux") != nil {
			t.Fatal("expected one playback window and an installation prompt")
		}
	})
}
