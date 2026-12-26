package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: file open, libmpv, history.json, welcome, history and application menu.
func TestRecentPlayback(t *testing.T) {
	t.Run("user sees and reopens recently played media after restarting", func(t *testing.T) {
		// Given a fresh data directory and real libmpv with null audio/video outputs.
		lib, err := mpv.LoadLibrary()
		if err != nil {
			t.Skipf("libmpv unavailable: %v", err)
		}
		dir := t.TempDir()
		historyPath := filepath.Join(dir, "history.json")
		const name = "Recent playback.wav"
		const nextName = "Playlist next.wav"
		mediaDir := t.TempDir()
		media, next := filepath.Join(mediaDir, name), filepath.Join(mediaDir, nextName)
		for _, file := range []string{media, next} {
			checkPluginE2E(t, os.WriteFile(file, pluginE2EWave(), 0600))
		}
		openApp := func() *Application {
			a, err := NewApplication(dir)
			checkPluginE2E(t, err)
			a.Secrets = config.NewMemorySecretsStore()
			t.Cleanup(func() { checkPluginE2E(t, a.Shutdown()) })
			a.Players.Deps.NewMPV = func() *mpv.Controller { return mpv.NewNativeController(lib) }
			a.Players.Deps.Hardware = nil
			checkPluginE2E(t, a.Config.Set(config.KeyEnableAdvancedSettings, true))
			checkPluginE2E(t, a.Config.Set(config.KeyUserOptions, [][]string{
				{"config", "no"}, {"vo", "null"}, {"ao", "null"},
			}))
			return a
		}
		createViews := func(a *Application) (*ui.Tester, *ui.Tester, *menu.MenuController) {
			a.initializeHistoryWindows("dev")
			a.WelcomeWindow.SelectNav(welcome.NavRecents)
			welcomeView := ui.NewTester(a.WelcomeWindow.View(), 1000, 600)
			t.Cleanup(welcomeView.Close)
			historyView := ui.NewTester(a.HistoryWindow.View, 620, 480)
			t.Cleanup(historyView.Close)
			mc := menu.New(menu.MenuDeps{
				Config: a.Config, History: a.History, Manager: a.Players, OpenRecent: a.openRecent,
			})
			t.Cleanup(mc.BindLifecycle())
			return welcomeView, historyView, mc
		}
		assertVisible := func(welcome, history *ui.Tester, mc *menu.MenuController, name string) {
			t.Helper()
			welcome.Frame()
			history.Frame()
			if !welcome.HasText(name) || !history.HasText(name) {
				t.Fatalf("recent file missing: welcome %v, history %v", welcome.Texts(), history.Texts())
			}
			if item := mc.CurrentMenu().ItemByID("file.openRecent.0"); item == nil || item.Label != name {
				t.Fatalf("Open Recent first entry = %+v, want %q", item, name)
			}
		}
		a := openApp()
		welcome, history, mc := createViews(a)

		// When the file loads, the recent entry is on disk before playback advances.
		_, err = a.openRequest(ipc.OpenRequest{Files: []string{media}, MPVOptions: map[string]string{"pause": "yes"}})
		checkPluginE2E(t, err)
		core := a.Players.Active()
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.State == model.StatePaused })
		if _, err := os.Stat(historyPath); err != nil {
			t.Fatalf("loaded %q without writing history.json: %v", media, err)
		}
		assertVisible(welcome, history, mc, name)

		// Then playback progress survives pausing, shutdown, and reloading from disk.
		checkPluginE2E(t, core.Resume())
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.Position >= 0.25 })
		checkPluginE2E(t, core.Pause())
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.State == model.StatePaused })
		before := a.History.Entries()
		if len(before) != 1 || before[0].URL != media || before[0].Duration != 2*time.Second || before[0].Progress < 250*time.Millisecond {
			t.Fatalf("history after pause = %+v", before)
		}
		// When the user advances the playlist, the second file gets its own entry.
		checkPluginE2E(t, core.AppendToPlaylist(next))
		checkPluginE2E(t, core.PlaylistNext())
		waitForPlayback(t, core, func(s player.Snapshot) bool {
			return s.CurrentURL == next && s.State == model.StatePaused
		})
		assertVisible(welcome, history, mc, nextName)
		checkPluginE2E(t, core.Resume())
		waitForPlayback(t, core, func(s player.Snapshot) bool {
			return s.State == model.StatePlaying && s.Position >= 0.25
		})
		checkPluginE2E(t, a.Shutdown())
		restarted := openApp()
		after := restarted.History.Entries()
		if len(after) != 2 || after[0].URL != next || after[0].Progress < 250*time.Millisecond ||
			!after[1].Date.Equal(before[0].Date) ||
			after[1].URL != before[0].URL || after[1].Name != before[0].Name ||
			after[1].Duration != before[0].Duration || after[1].Progress != before[0].Progress {
			t.Fatalf("history after restart = %+v, want %+v", after, before)
		}
		welcome, history, mc = createViews(restarted)
		assertVisible(welcome, history, mc, nextName)
		checkPluginE2E(t, restarted.Config.Set(config.KeyRecordRecentFiles, false))
		if item := mc.CurrentMenu().ItemByID("file.openRecent.0"); item != nil || !history.HasText(name) {
			t.Fatalf("disabling Open Recent left menu entry %+v or hid playback history", item)
		}
		checkPluginE2E(t, restarted.Config.Set(config.KeyRecordRecentFiles, true))

		// When the user clicks the welcome row, that exact file starts playing.
		checkPluginE2E(t, welcome.Click(name))
		waitForPlayback(t, restarted.Players.Active(), func(s player.Snapshot) bool {
			return s.CurrentURL == media && s.State == model.StatePlaying && s.Position > 0
		})

		// Then replay moves the entry to the top. Both playback actions open their target.
		assertVisible(welcome, history, mc, name)
		if entries := restarted.History.Entries(); len(entries) != 2 || entries[0].URL != media ||
			!entries[0].Date.After(after[1].Date) {
			t.Fatalf("history after replay = %+v", entries)
		}
		item := mc.CurrentMenu().ItemByID("file.openRecent.1")
		if item == nil || item.Label != nextName {
			t.Fatalf("Open Recent second entry = %+v, want %q", item, nextName)
		}
		item.Click(item, nil)
		waitForPlayback(t, restarted.Players.Active(), func(s player.Snapshot) bool {
			return s.CurrentURL == next && s.State == model.StatePlaying && s.Position > 0
		})
		checkPluginE2E(t, history.Click("Play "+name))
		waitForPlayback(t, restarted.Players.Active(), func(s player.Snapshot) bool {
			return s.CurrentURL == media && s.State == model.StatePlaying && s.Position > 0
		})

		// When the user deletes the playing item and clears history, every surface
		// updates and the deleted entries stay gone after the players close.
		checkPluginE2E(t, history.Click("Delete "+name))
		assertVisible(welcome, history, mc, nextName)
		if welcome.HasText(name) || history.HasText(name) || mc.CurrentMenu().ItemByID("file.openRecent.1") != nil {
			t.Fatalf("deleted item still visible: welcome %v, history %v", welcome.Texts(), history.Texts())
		}
		checkPluginE2E(t, history.Click("Clear All"))
		checkPluginE2E(t, restarted.Shutdown())
		empty, err := config.OpenHistoryStore(historyPath)
		checkPluginE2E(t, err)
		if entries := empty.Entries(); len(entries) != 0 {
			t.Fatalf("history after clear and shutdown = %+v", entries)
		}
	})
}
