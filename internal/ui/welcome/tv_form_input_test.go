// Surface: TV keyboard, source credentials and embedded settings search.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVFormInput(t *testing.T) {
	const (
		up       = gamepad.ActionUp
		down     = gamepad.ActionDown
		right    = gamepad.ActionRight
		ok       = gamepad.ActionConfirm
		back     = gamepad.ActionBack
		keyboard = "TV Keyboard Input"
	)
	start := func(t *testing.T, w *WelcomeWindow, device gamepad.InputDeviceKind, width float32) (*ui.Tester, func(gamepad.Action, string)) {
		t.Helper()
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), width, width*9/16)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		pad := gamepad.NewManager()
		t.Cleanup(pad.Subscribe(func(ev gamepad.Event) { w.HandleGamepadAction(ev) }))
		press := func(a gamepad.Action, want string) {
			t.Helper()
			pad.InjectEvent(gamepad.Event{Device: device, Action: a, Pressed: true})
			pad.InjectEvent(gamepad.Event{Device: device, Action: a})
			tt.Advance(time.Second)
			if want == keyboard {
				if input, found := tt.AccessNamed(keyboard); !found || input.Offscreen {
					t.Fatal("the keyboard editor should be visible")
				}
			} else if !tt.Focused(want) {
				t.Fatalf("expected focus on %q after %v, got %q", want, a, w.tvFocused(w.tvScope()).key)
			}
		}
		press(back, "Home")
		press(down, "Library")
		press(down, "Sources")
		return tt, press
	}
	t.Run("user saves a WebDAV source with a 720p remote and physical keyboard", func(t *testing.T) {
		// Given an empty source list and the WebDAV form opened from Home.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, lib, _, _ := makeFullFixture(t)
		sources := &stubSources{}
		w := New(WelcomeDeps{Config: cfg, Library: lib, Sources: sources, BuiltinSourceKinds: func() []SourceKind { return []SourceKind{SourceWebDAV} }})
		tt, press := start(t, w, gamepad.DeviceRemote, 1280)
		press(ok, "Add Source")
		press(ok, "Quick Connect "+string(SourceWebDAV))
		press(ok, "Display Name")
		// When a draft is discarded, the form and its original name survive.
		tt.Type("Films")
		press(ok, keyboard)
		requireTVEpisodeFocus(t, tt, "TV Key q")
		press(down, keyboard)
		press(down, keyboard)
		requireTVEpisodeFocus(t, tt, "TV Key Shift")
		press(ok, keyboard)
		press(up, keyboard)
		press(up, keyboard)
		press(ok, keyboard)
		requireTVSearchValue(t, tt, keyboard, "FilmsQ")
		press(back, "Display Name")
		press(down, "Server URL")
		tt.Type("https://media.invalid/dav")
		press(down, "Username")
		tt.Type("viewer")
		press(down, "Password")
		press(ok, keyboard)
		press(ok, keyboard)
		press(right, keyboard)
		press(ok, keyboard)
		if input, found := tt.AccessNamed(keyboard); !found || !input.Password || input.Value == "qw" || tt.HasExactText("qw") {
			t.Fatal("password must stay masked in the keyboard")
		}
		for range 3 {
			press(down, keyboard)
		}
		for range 6 {
			press(right, keyboard)
		}
		press(ok, "Password")
		// Then Done returns to Password and only Save persists the entered values.
		if len(sources.ListSources()) != 0 {
			t.Fatal("Done submitted the source form")
		}
		press(down, "Cancel")
		press(right, "Save Source")
		press(ok, "Dune: Part Two")
		if got := w.CurrentNav(); got != NavAllMedia {
			t.Fatalf("navigation after creating a source = %q, want %q", got, NavAllMedia)
		}
		items := sources.ListSources()
		if len(items) != 1 || items[0].Name != "Films" || items[0].Config.URL != "https://media.invalid/dav" || items[0].Config.Username != "viewer" || items[0].Config.Password != "qw" {
			t.Fatal("saved WebDAV source did not preserve the name and credentials")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user edits subtitle matching rules inline with a TV controller", func(t *testing.T) {
		// Given the subtitle page entered from the Settings categories.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w, _, _ := newEmbeddedSettingsFixture(t)
		tt, press := start(t, w, gamepad.DeviceXbox, 1920)
		for _, label := range []string{"Me", "Exit Big Screen", "Settings…"} {
			press(down, label)
		}
		press(ok, "General")
		for _, label := range []string{"Library", "Playback", "Video", "Audio", "Subtitles"} {
			press(down, label)
		}
		press(right, "Auto-load local subtitles")
		press(down, "Preferred filename keywords")
		// When a draft is committed in the first field but canceled in the second.
		press(ok, keyboard)
		press(ok, keyboard)
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		if !tt.Focused("Preferred filename keywords") || w.deps.Config.String(config.KeySubAutoLoadPriorityString) != "q" {
			t.Fatal("keyword was not saved and refocused")
		}
		press(down, "Subtitle search paths")
		press(ok, keyboard)
		press(ok, keyboard)
		press(back, "Subtitle search paths")
		// Then Back keeps the default path, and physical editing still saves to the right setting.
		if w.deps.Config.String(config.KeySubAutoLoadSearchPath) != "./*" {
			t.Fatal("canceled draft changed the search path")
		}
		tt.Key(0, ui.KeyEnd)
		tt.Type(":./subs")
		press(up, "Preferred filename keywords")
		if w.deps.Config.String(config.KeySubAutoLoadSearchPath) != "./*:./subs" {
			t.Fatal("physical keyboard edits did not reach the subtitle path")
		}
		press(back, "Subtitles")
		assertReactiveClean(t, tt)
	})
	t.Run("user cancels a settings search and jumps to a live result using Switch and keyboard at 4K", func(t *testing.T) {
		// Given the search field above the Settings categories.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w, _, _ := newEmbeddedSettingsFixture(t)
		tt, press := start(t, w, gamepad.DeviceSwitch, 3840)
		press(down, "Me")
		press(down, "Exit Big Screen")
		press(down, "Settings…")
		press(ok, "General")
		press(up, "Search Settings")
		// When Escape discards the draft, the controller can immediately reopen the keyboard.
		press(ok, keyboard)
		press(ok, keyboard)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if search, found := tt.AccessByRole(ui.RoleTextField, "Search Settings"); !found || !search.Focused || search.Value != "" {
			t.Fatal("Escape did not restore the empty search field")
		}
		press(ok, keyboard)
		tt.Type("Brightness")
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		// Then Enter focuses the live match, and only OK leaves search for the setting.
		requireTVEpisodeFocus(t, tt, "TV Setting Brightness — Video")
		requireTVSearchValue(t, tt, keyboard, "Brightness")
		press(ok, "Brightness")
		assertReactiveClean(t, tt)
	})
	t.Run("user edits advanced subtitle rules in the original desktop dialog", func(t *testing.T) {
		// Given embedded settings outside TV mode.
		resetBigScreenPlatform(t)
		w, _, _ := newEmbeddedSettingsFixture(t)
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 840)
		t.Cleanup(tt.Close)
		// When opening the advanced rules with the mouse.
		for _, label := range []string{"Settings…", "Subtitles", "Advanced auto-load rules"} {
			if err := tt.Click(label); err != nil {
				t.Fatalf("open %s: %v", label, err)
			}
			tt.Advance(time.Second)
		}
		field, found := tt.AccessByRole(ui.RoleTextField, "Preferred filename keywords")
		if !found || field.Offscreen {
			t.Fatal("subtitle keyword field missing from the dialog")
		}
		r := field.Bounds
		tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Type("en")
		// Then the live preference is saved without mounting a TV keyboard.
		if _, open := tt.Find("Advanced auto-load rules Dialog"); !open || w.deps.Config.String(config.KeySubAutoLoadPriorityString) != "en" {
			t.Fatalf("desktop dialog open=%t, keyword=%q", open, w.deps.Config.String(config.KeySubAutoLoadPriorityString))
		}
		if _, open := tt.Find(keyboard); open {
			t.Fatal("desktop input opened the TV keyboard")
		}
	})
}
