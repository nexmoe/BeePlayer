// Surface: Native application menu shortcuts when entering and leaving TV mode.
package menu

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func TestTVMenuShortcuts(t *testing.T) {
	t.Run("user keeps navigation keys after closing playback and restores desktop shortcuts", func(t *testing.T) {
		// Given a playing movie and a saved filter assigned to a bare arrow.
		previous := platform.IsBigScreen()
		t.Cleanup(func() { platform.SetBigScreenMode(previous) })
		platform.SetBigScreenMode(false)
		detected := platform.IsTVOrBigScreen()
		t.Cleanup(func() { platform.SetTVDeviceDetected(detected) })
		platform.SetTVDeviceDetected(false)
		deps, core, _ := setupTestMenuDeps(t)
		core.MPV = mpv.NewController(&recordingMenuBackend{})
		if err := core.MPV.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(core.Shutdown)
		if err := deps.Filters.Set(config.AudioFilters, []model.SavedFilter{
			{Name: "Normalize", FilterString: "lavfi=[dynaudnorm]", ShortcutKey: "Left"},
		}); err != nil {
			t.Fatal(err)
		}
		deps.Actions.ToggleBigScreenMode = func() { platform.SetBigScreenMode(!platform.IsBigScreen()) }
		deps.PluginUI = pluginui.NewSlotRegistry()
		if err := deps.PluginUI.RegisterMutation(pluginui.SlotMutation{
			ID: "skip", PluginID: "org.example", SlotID: "menu.app.playback", Kind: pluginui.MutationInsert,
			Surface: pluginui.SurfaceSpec{Title: "Skip intro", Action: "skip", Meta: map[string]any{"accelerator": "Escape"}},
		}); err != nil {
			t.Fatal(err)
		}
		mc := New(deps)
		t.Cleanup(mc.BindLifecycle())
		check := func(tv bool) {
			t.Helper()
			for id, key := range map[string]string{
				"playback.togglePause": "Space", "audio.volumeUp": "Up", "audio.volumeDown": "Down",
				"audio.mute": "M", "playback.prevFrame": ",", "playback.nextFrame": ".",
				"audio.savedFilters.0":                        "Left",
				"pluginui.menu.app.playback.org.example.skip": "Escape",
			} {
				if tv {
					key = ""
				}
				item := mc.CurrentMenu().ItemByID(id)
				if item == nil {
					t.Fatalf("missing menu item %s", id)
				}
				if item.Accelerator != key {
					t.Errorf("TV=%v: expected %s shortcut %q, got %q", tv, id, key, item.Accelerator)
				}
			}
		}
		click := func(id, shortcut string) {
			t.Helper()
			item := mc.CurrentMenu().ItemByID(id)
			if item == nil || item.Disabled || item.Click == nil || item.Accelerator != shortcut {
				t.Fatalf("expected clickable %s with shortcut %q, got %+v", id, shortcut, item)
			}
			item.Click(item, nil)
		}
		check(false)

		// When entering TV, volume remains clickable without claiming Up.
		click("view.bigScreenMode", "CmdOrCtrl+Shift+T")
		check(true)
		var message model.OSDMessage
		t.Cleanup(core.Info.OnOSD(func(m model.OSDMessage) { message = m }))
		click("audio.volumeUp", "")
		if message.Type != model.OSDVolume || message.Text != "85" {
			t.Fatalf("expected volume 85 after clicking Volume Up, got %+v", message)
		}

		// Then even a retained last player cannot claim the browser's keys.
		deps.Manager.SetActive(nil)
		core.Shutdown()
		check(true)
		click("view.bigScreenMode", "CmdOrCtrl+Shift+T")
		check(false)
		platform.SetTVDeviceDetected(true)
		check(true)
		platform.SetTVDeviceDetected(false)
		check(false)
	})
}
