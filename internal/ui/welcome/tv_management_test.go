// Surface: Home to Me and Downloads with an in-memory TV controller.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// The embedded player must take focus so Back exercises restoration even
// when the original card stays mounted behind the fullscreen route.
type tvDownloadPlayer struct{ stubPlayerRouteHost }

func (p *tvDownloadPlayer) EmbeddedView() func() {
	return func() {
		ui.Button("Pause download playback").AutoFocus(ui.FocusOptions{FocusVisible: true}).OnClick(p.TogglePlayPause)
	}
}

func TestTVManagement(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	for _, tc := range []struct {
		name   string
		width  float32
		device gamepad.InputDeviceKind
	}{
		{"Switch", 1280, gamepad.DeviceSwitch}, {"Switch", 3840, gamepad.DeviceSwitch},
		{"remote", 1280, gamepad.DeviceRemote}, {"remote", 3840, gamepad.DeviceRemote},
		{"keyboard", 1280, gamepad.DeviceKeyboard}, {"keyboard", 3840, gamepad.DeviceKeyboard},
	} {
		width := tc.width
		suffix := fmt.Sprintf(" using %s at %.0fp", tc.name, width*9/16)
		fixture := func(t *testing.T, actions WelcomeActions) (*WelcomeWindow, *ui.Tester, *stubDownloads, func(gamepad.Action, string)) {
			t.Helper()
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, h, lib, src, dl := makeFullFixture(t)
			w := New(WelcomeDeps{Config: cfg, History: h, Library: lib, Sources: src, Downloads: dl, Actions: actions})
			t.Cleanup(w.Close)
			pad := gamepad.NewManager()
			t.Cleanup(pad.Subscribe(func(ev gamepad.Event) { w.HandleGamepadAction(ev) }))
			tt := ui.NewTester(w.View(), width, width*9/16)
			t.Cleanup(tt.Close)
			tt.Advance(time.Second)
			press := func(a gamepad.Action, want string) {
				t.Helper()
				if tc.device == gamepad.DeviceKeyboard {
					tt.Key(0, tvDetailKeys[a])
				} else {
					pad.InjectEvent(gamepad.Event{Device: tc.device, Action: a, Pressed: true})
					pad.InjectEvent(gamepad.Event{Device: tc.device, Action: a})
				}
				tt.Advance(500 * time.Millisecond)
				for _, e := range tt.AccessAll() {
					if e.Focused {
						if e.Name != want || e.Offscreen || e.Bounds.W <= 0 || e.Bounds.H <= 0 || e.Bounds.W+1 < e.UnclippedBounds.W || e.Bounds.H+1 < e.UnclippedBounds.H {
							t.Fatalf("expected %q, focused %q at %+v of %+v", want, e.Name, e.Bounds, e.UnclippedBounds)
						}
						if hints, ok := tt.Find("Input Glyph Legend Bar"); ok && !e.Bounds.Intersect(hints).Empty() {
							t.Fatalf("%q at %v is behind the controller hints at %v", want, e.Bounds, hints)
						}
						return
					}
				}
				t.Fatalf("expected %q, focus lost", want)
			}
			if !tt.Focused("Continue Severance") {
				t.Fatal("home did not start on Continue Watching")
			}
			press(back, "Home")
			press(down, "Library")
			press(down, "Sources")
			press(down, "Me")
			press(ok, "LocalClip.mp4")
			press(up, "Recents")
			press(right, "Favorites")
			press(right, "Downloads")
			press(ok, "Downloads")
			return w, tt, dl, press
		}
		t.Run("user returns to the original download after watching it"+suffix, func(t *testing.T) {
			// Given Home and a completed download beneath an active task.
			w, tt, dl, press := fixture(t, WelcomeActions{})
			player := &tvDownloadPlayer{}
			w.OnOpenFiles = func(paths []string) {
				if len(paths) != 1 || paths[0] != dl.ListTasks()[1].LocalPath {
					t.Fatalf("unexpected playback selection %v", paths)
				}
				w.OpenPlayer(player)
			}
			// When opening that download, the embedded player receives focus.
			press(down, "Dune: Part Two")
			press(down, "Play Severance S01E01")
			press(ok, "Pause download playback")
			if _, shown := tt.Find("Welcome Player Route"); !shown {
				t.Fatal("no fullscreen player")
			}
			// Then one Back restores the fully visible card and its adjacent actions.
			press(back, "Play Severance S01E01")
			if _, shown := tt.Find("Welcome Player Route"); shown || w.HasActivePlayer() {
				t.Fatal("Back left the player open")
			}
			press(right, "More Actions Severance S01E01")
			assertReactiveClean(t, tt)
		})
		t.Run("user manages local downloads from Home"+suffix, func(t *testing.T) {
			// Given Home, a running download, a local file and one failed task.
			var played []string
			var revealed string
			_, tt, dl, press := fixture(t, WelcomeActions{PlayFiles: func(p []string) { played = p }, RevealFile: func(p string) { revealed = p }})
			press(right, "Downloads Storage Summary")
			press(ok, "Downloads Storage Summary")
			if revealed != dl.ListTasks()[1].LocalPath {
				t.Fatal("storage shortcut did not reveal the completed file")
			}
			revealed = ""
			press(left, "Downloads")
			// When a task is paused and resumed, both changes persist on the same task.
			press(down, "Dune: Part Two")
			press(right, "More Actions Dune: Part Two")
			press(ok, "Pause")
			press(ok, "More Actions Dune: Part Two")
			if dl.ListTasks()[0].State != DownloadPaused {
				t.Fatal("did not pause Dune")
			}
			press(ok, "Resume")
			press(ok, "More Actions Dune: Part Two")
			if dl.ListTasks()[0].State != DownloadActive {
				t.Fatal("did not resume Dune")
			}
			// Then local playback and reveal use the completed file without touching disk.
			press(left, "Dune: Part Two")
			press(down, "Play Severance S01E01")
			press(ok, "Play Severance S01E01")
			press(right, "More Actions Severance S01E01")
			press(ok, "Reveal")
			press(ok, "More Actions Severance S01E01")
			if len(played) != 1 || played[0] != dl.ListTasks()[1].LocalPath || revealed != played[0] {
				t.Fatalf("played %v, revealed %q", played, revealed)
			}
			press(left, "Play Severance S01E01")
			press(down, "Broken Stream")
			press(right, "More Actions Broken Stream")
			press(ok, "Retry")
			press(ok, "More Actions Broken Stream")
			if dl.ListTasks()[2].State != DownloadActive {
				t.Fatal("retry did not restart the failed task")
			}
			press(ok, "Pause")
			press(down, "Cancel")
			press(ok, "Broken Stream")
			if dl.ListTasks()[2].State != DownloadCancelled {
				t.Fatal("cancel did not stop the retried task")
			}
			// A cancelled task offers a safe default before permanent deletion.
			press(right, "More Actions Broken Stream")
			press(ok, "Cancel")
			press(ok, "More Actions Broken Stream")
			if len(dl.ListTasks()) != 3 {
				t.Fatal("default action removed the task")
			}
			press(ok, "Cancel")
			press(down, "Delete")
			press(ok, "Dune: Part Two")
			if tasks := dl.ListTasks(); len(tasks) != 2 || tasks[0].ID != "dl-1" || tasks[1].ID != "dl-2" || tt.HasExactText("Broken Stream") {
				t.Fatalf("wrong downloads left after deletion: %v", tasks)
			}
			press(back, "Me")
			assertReactiveClean(t, tt)
		})
	}
}
