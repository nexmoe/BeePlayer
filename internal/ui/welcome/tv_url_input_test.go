// Surface: MyGo's headless Welcome view, with no playback backend or network.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVURLInput(t *testing.T) {
	const (
		field  = "Open URL Input"
		editor = "TV Keyboard Input"
		play   = "Play URL"
		cancel = "Cancel Open URL"
		home   = "Continue Severance"
		ok     = gamepad.ActionConfirm
		back   = gamepad.ActionBack
		down   = gamepad.ActionDown
		left   = gamepad.ActionLeft
		right  = gamepad.ActionRight
		up     = gamepad.ActionUp
	)
	for _, device := range []struct {
		name  string
		width float32
		input gamepad.InputDeviceKind
	}{
		{"720p Switch", 1280, gamepad.DeviceSwitch},
		{"4K remote", 3840, gamepad.DeviceRemote},
	} {
		t.Run("user edits a URL, cancels a draft and plays only after confirming on "+device.name, func(t *testing.T) {
			// Given a URL sheet opened over a focused Home card.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, h, lib, src, dls := makeFullFixture(t)
			w := New(WelcomeDeps{Config: cfg, History: h, Library: lib, Sources: src, Downloads: dls})
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), device.width, device.width*9/16)
			t.Cleanup(tt.Close)
			focus := func(want string) string {
				t.Helper()
				tt.Advance(time.Second)
				if want == editor {
					input, found := tt.AccessByRole(ui.RoleTextField, editor)
					if !found || input.Offscreen || input.Bounds.Empty() {
						t.Fatal("screen keyboard editor is missing")
					}
					return input.Value
				}
				for _, item := range tt.AccessAll() {
					if !item.Focused {
						continue
					}
					if item.Name != want {
						t.Fatalf("expected focus on %q, got %q", want, item.Name)
					}
					r, full := item.Bounds, item.UnclippedBounds
					if item.Offscreen || r.Empty() || r.W+.5 < full.W || r.H+.5 < full.H {
						t.Fatalf("%s clipped to %+v from %+v", want, r, full)
					}
					return item.Value
				}
				t.Fatalf("lost focus, expected %q", want)
				return ""
			}
			press := func(a gamepad.Action, want string) string {
				t.Helper()
				ev := gamepad.Event{Device: device.input, Action: a, Pressed: true}
				if !w.HandleGamepadAction(ev) {
					t.Fatalf("unhandled action %v toward %s", a, want)
				}
				ev.Pressed = false
				w.HandleGamepadAction(ev)
				return focus(want)
			}
			var opened []string
			open := func() {
				t.Helper()
				w.OpenInlineURLDialog(func(raw string, enqueue bool) {
					if enqueue {
						t.Error("Play unexpectedly enqueued the URL")
					}
					opened = append(opened, raw)
				})
				if got := focus(field); got != "" {
					t.Fatalf("new sheet retained %q", got)
				}
			}
			focus(home)
			open()
			// When a remote enters a draft, Back discards it without dismissing the sheet.
			press(ok, editor)
			press(ok, editor)
			press(right, editor)
			if got := press(ok, editor); got != "qw" {
				t.Fatalf("draft %q, want qw", got)
			}
			if got := press(back, field); got != "" {
				t.Fatalf("cancel committed %q", got)
			}
			press(down, play)
			press(ok, play)
			press(left, cancel)
			press(up, field)
			press(down, play)
			press(left, cancel)
			press(ok, home)
			// Then a finished edit returns to the field, and a separate Play submits exactly once.
			open()
			press(ok, editor)
			press(ok, editor)
			for range 3 {
				press(down, editor)
			}
			for range 6 {
				press(right, editor)
			}
			if got := press(ok, field); got != "q" || len(opened) != 0 {
				t.Fatalf("field %q, playback requests %v", got, opened)
			}
			press(down, play)
			press(ok, home)
			if len(opened) != 1 || opened[0] != "q" {
				t.Fatalf("six-key playback requests %v", opened)
			}
			opened = nil
			// A physical keyboard can take over the draft without activating Play.
			open()
			tt.Type("q")
			press(ok, editor)
			tt.Type("discard")
			tt.Key(0, ui.KeyEscape)
			if got := focus(field); got != "q" {
				t.Fatalf("Escape replaced the previous URL with %q", got)
			}
			press(ok, editor)
			const link = "https://example.invalid/q"
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type(link)
			tt.Key(0, ui.KeyEnter)
			if got := focus(field); got != link || len(opened) != 0 {
				t.Fatalf("completing the draft left %q and requests %v", got, opened)
			}
			press(down, play)
			press(ok, home)
			if len(opened) != 1 || opened[0] != link {
				t.Fatalf("playback requests %v", opened)
			}
			open()
			press(back, home)
			press(back, "Home")
			open()
			press(back, "Home")
			press(right, home)
			assertReactiveClean(t, tt)
		})
	}
	t.Run("user pastes and submits a URL with a physical keyboard on TV", func(t *testing.T) {
		// Given a TV URL sheet and the isolated MyGo clipboard.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, h, lib, src, dls := makeFullFixture(t)
		var opened []string
		var w *WelcomeWindow
		w = New(WelcomeDeps{Config: cfg, History: h, Library: lib, Sources: src, Downloads: dls,
			Actions: WelcomeActions{OpenURLWindow: func(bool) {
				w.OpenInlineURLDialog(func(s string, _ bool) { opened = append(opened, s) })
			}},
		})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1920, 1080)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		open := func() {
			t.Helper()
			tt.Key(ui.Cmd|ui.Shift, ui.KeyO)
			tt.Advance(time.Second)
			if !tt.Focused(field) {
				t.Fatal("Open URL shortcut did not focus the field")
			}
		}
		open()
		const url = "https://example.invalid/demo.m3u8?part=1"
		// When cancelling the first edit and submitting a pasted link from the second.
		tt.Type("discard")
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if !tt.Focused(home) || len(opened) != 0 {
			t.Fatal("Escape did not cancel and restore Home")
		}
		open()
		tt.SetClipboard("  " + url + "  ")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		if !tt.Focused(play) {
			t.Fatal("Down did not reach Play")
		}
		tt.Key(0, ui.KeyUp)
		tt.Advance(time.Second)
		if !tt.Focused(field) {
			t.Fatal("Up did not return to the URL field")
		}
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		// Then Enter plays the trimmed URL once and restores focus to the originating card.
		if len(opened) != 1 || opened[0] != url || !tt.Focused(home) {
			t.Fatalf("playback requests %v, focus restored %v", opened, tt.Focused(home))
		}
		// The same shortcut over an existing movie must not send arrows or Cancel to the player.
		w.OpenPlayer(&stubPlayerRouteHost{})
		tt.Advance(time.Second)
		open()
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		tt.Key(0, ui.KeyLeft)
		tt.Advance(time.Second)
		if !tt.Focused(cancel) {
			t.Fatal("URL dialog navigation escaped into the player")
		}
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		if _, visible := tt.Find("Inline Open URL Dialog"); visible || !w.IsPlayerFullScreen() || len(opened) != 1 {
			t.Fatal("Cancel did not return to the existing player")
		}
		assertReactiveClean(t, tt)
	})
}
