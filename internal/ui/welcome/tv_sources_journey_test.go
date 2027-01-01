// Surface: TV Sources from the Home sidebar in the headless MyGo Welcome view.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVSourcesJourney(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
		more  = "More Actions "
	)
	keys := map[gamepad.Action]ui.Key{
		up: ui.KeyUp, down: ui.KeyDown, left: ui.KeyLeft, right: ui.KeyRight,
		ok: ui.KeyEnter, back: ui.KeyEscape, gamepad.ActionMenu: ui.KeyContextMenu,
	}
	for _, tc := range []struct {
		label    string
		width    float32
		keyboard bool
	}{
		{"720p Switch", 1280, false}, {"720p keyboard", 1280, true},
		{"4K Switch", 3840, false}, {"4K keyboard", 3840, true},
	} {
		start := func(t *testing.T) (*WelcomeWindow, *ui.Tester, func(gamepad.Action, string), func(string)) {
			t.Helper()
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, h, lib, srcs, downloads := makeFullFixture(t)
			for i := 1; i <= 12; i++ {
				_, err := srcs.AddSource(SourceConfig{Kind: SourceSMB, Name: fmt.Sprintf("Archive %02d", i), Host: "files.local"})
				if err != nil {
					t.Fatal(err)
				}
			}
			w := New(WelcomeDeps{Config: cfg, History: h, Library: lib, Sources: srcs, Downloads: downloads,
				BuiltinSourceKinds: func() []SourceKind {
					return []SourceKind{SourceLocal, SourceSMB, SourceWebDAV, SourceNFS, SourceSFTP, SourceFTP}
				}})
			tt := ui.NewTester(w.View(), tc.width, tc.width*9/16)
			t.Cleanup(tt.Close)
			t.Cleanup(w.Close)
			focus := func(want string) {
				t.Helper()
				tt.Advance(time.Second)
				for _, node := range tt.AccessAll() {
					if !node.Focused {
						continue
					}
					r, full := node.Bounds, node.UnclippedBounds
					if node.Name != want {
						t.Fatalf("on %s wanted %q, focused %q", w.CurrentNav(), want, node.Name)
					}
					if node.Offscreen || r.W <= 0 || r.H <= 0 || r.W+.5 < full.W || r.H+.5 < full.H {
						t.Fatalf("%q clipped at %+v, expected %+v", want, r, full)
					}
					if hints, found := tt.Find("Input Glyph Legend Bar"); found && !r.Intersect(hints).Empty() {
						t.Fatalf("%q at %+v overlaps controller hints at %+v", want, r, hints)
					}
					return
				}
				t.Fatalf("on %s lost focus, wanted %q", w.CurrentNav(), want)
			}
			press := func(a gamepad.Action, want string) {
				t.Helper()
				if tc.keyboard {
					tt.Key(0, keys[a])
				} else if !w.HandleGamepadAction(gamepad.Event{Action: a, Device: gamepad.DeviceSwitch, Pressed: true}) {
					t.Fatalf("unhandled action %v toward %q", a, want)
				}
				focus(want)
			}
			focus("Continue Severance")
			press(back, "Home")
			press(down, "Library")
			press(down, "Sources")
			press(ok, "Cloudflare R2")
			return w, tt, press, focus
		}

		t.Run("user opens and dismisses actions for the chosen source on "+tc.label, func(t *testing.T) {
			// Given an online source above one already scanning.
			w, tt, press, focus := start(t)
			// When moving along the actions column, the menu belongs to that row.
			press(right, more+"Cloudflare R2")
			press(down, more+"Home NAS")
			press(ok, "Edit")
			press(down, "Remove")
			press(back, more+"Home NAS")
			press(up, more+"Cloudflare R2")
			press(ok, "Refresh Scan")
			press(down, "Edit")
			press(down, "Remove")
			press(back, more+"Cloudflare R2")
			press(left, "Cloudflare R2")
			// Then direct menu shortcuts work too, without opening Settings or deleting a source.
			press(gamepad.ActionMenu, "Refresh Scan")
			press(back, more+"Cloudflare R2")
			press(back, "Cloudflare R2")
			if !tc.keyboard {
				for _, ev := range []gamepad.Event{{Action: gamepad.ActionSubtitle}, {Action: ok, LongPress: true}} {
					ev.Device, ev.Pressed = gamepad.DeviceSwitch, true
					if !w.HandleGamepadAction(ev) {
						t.Fatalf("source shortcut not handled: %+v", ev)
					}
					focus("Refresh Scan")
					press(back, more+"Cloudflare R2")
					press(left, "Cloudflare R2")
				}
			}
			press(ok, "Cinema")
			press(back, "Cloudflare R2")
			if w.CurrentNav() != NavSources || !tt.HasExactText("Home NAS") {
				t.Fatal("did not return to both enabled sources")
			}
			assertReactiveClean(t, tt)
		})

		t.Run("user searches sources and clears empty results on "+tc.label, func(t *testing.T) {
			// Given cloud and network sources on the same page.
			w, tt, press, focus := start(t)
			// When moving to the header search field and filtering for a single matching device.
			press(up, "Search Sources")
			tt.Type("Archive 03")
			focus("Search Sources")
			press(ok, "Archive 03")
			if tc.keyboard {
				tt.KeyPress(ui.Cmd, ui.KeyK)
				focus("Search Sources")
			} else {
				press(gamepad.ActionAudio, "Search Sources")
			}
			press(back, "Search Sources")
			if !tt.HasExactText("Home NAS") {
				t.Fatal("Back did not clear the source query")
			}
			press(back, "Cloudflare R2")
			// Then clearing an empty result restores all sources at the first source.
			press(up, "Search Sources")
			tt.Type("Missing device")
			press(down, "Clear Source Filters")
			press(ok, "Cloudflare R2")
			press(up, "Search Sources")
			if w.CurrentNav() != NavSources || !tt.HasExactText("Home NAS") {
				t.Fatal("source filters were not reset")
			}
			assertReactiveClean(t, tt)
		})

		t.Run("user keeps a scrolled source through refresh and reentry and reaches quick connect on "+tc.label, func(t *testing.T) {
			// Given a list taller than the screen and a shorter second row of connectors.
			w, tt, press, focus := start(t)
			press(down, "Home NAS")
			for i := 1; i <= 8; i++ {
				press(down, fmt.Sprintf("Archive %02d", i))
			}
			// When the selected source is renamed and the user visits Library.
			src := w.deps.Sources.(*stubSources)
			archive := src.ListSources()[9] // Two original sources, then Archive 01–12.
			archive.Config.Name = "Renamed NAS"
			if _, err := src.UpdateSource(archive.ID, archive.Config); err != nil {
				t.Fatal(err)
			}
			w.Refresh()
			focus("Renamed NAS")
			press(back, "Sources")
			press(up, "Library")
			press(ok, "Dune: Part Two")
			press(back, "Library")
			press(down, "Sources")
			press(ok, "Renamed NAS")
			// Then removal leaves focus on the next source, and the user can continue to Quick Connect.
			if err := src.RemoveSource(archive.ID); err != nil {
				t.Fatal(err)
			}
			w.Refresh()
			focus("Archive 09")
			for i := 10; i <= 12; i++ {
				press(down, fmt.Sprintf("Archive %02d", i))
			}
			press(down, "Quick Connect local")
			press(right, "Quick Connect smb")
			press(right, "Quick Connect webdav")
			press(down, "Quick Connect ftp")
			press(left, "Quick Connect sftp")
			press(down, "Manage Plugins")
			press(right, "Dev Guide")
			press(left, "Manage Plugins")
			press(up, "Quick Connect sftp")
			press(up, "Quick Connect local")
			press(up, "Archive 12")
			assertReactiveClean(t, tt)
		})
	}
}
