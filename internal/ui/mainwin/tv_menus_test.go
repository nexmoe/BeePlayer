// Surface: Big Screen player controls and their nested menus.
package mainwin

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestTVPlayerMenus(t *testing.T) {
	for _, width := range []float32{1280, 3840} {
		for _, device := range []gamepad.InputDeviceKind{gamepad.DeviceKeyboard, gamepad.DeviceRemote, gamepad.DeviceXbox} {
			input := "remote"
			if device == gamepad.DeviceKeyboard {
				input = "keyboard"
			} else if device == gamepad.DeviceXbox {
				input = "controller"
			}
			suffix := fmt.Sprintf(" using %s at %.0fp", input, width*9/16)
			setup := func(t *testing.T, chapters bool) (*ui.Tester, *gamepad.Manager, func(...gamepad.Action)) {
				t.Helper()
				enableBigScreenForTest(t)
				w, core, _, _ := newRealSidebarTestMainWindow(t)
				core.Info.Update(func(s *player.Snapshot) {
					s.SubTracks = []model.Track{{ID: 1, Title: "English"}, {ID: 2, Title: "French"}}
					s.AudioTracks = []model.Track{{ID: 3, Title: "Original"}, {ID: 4, Title: "Commentary"}}
					s.AID = 3
					if chapters {
						for i := range 10 {
							s.Chapters = append(s.Chapters, model.Chapter{Index: i, Time: float64(i * 10), Title: fmt.Sprintf("Scene %d", i+1)})
						}
					}
				})
				tt := ui.NewTester(w.View, width, width*9/16)
				t.Cleanup(tt.Close)
				t.Cleanup(func() {
					if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
						t.Fatalf("untracked reads=%v owned writes=%v", tt.Untracked(), tt.OwnedWrites())
					}
				})
				pad := gamepad.NewManager()
				t.Cleanup(pad.Subscribe(func(ev gamepad.Event) { w.HandleGamepadAction(ev) }))
				keys := map[gamepad.Action]ui.Key{
					gamepad.ActionLeft: ui.KeyLeft, gamepad.ActionRight: ui.KeyRight,
					gamepad.ActionUp: ui.KeyUp, gamepad.ActionDown: ui.KeyDown,
					gamepad.ActionConfirm: ui.KeyEnter, gamepad.ActionBack: ui.KeyEscape,
				}
				return tt, pad, func(actions ...gamepad.Action) {
					for _, a := range actions {
						if device == gamepad.DeviceKeyboard {
							tt.Key(0, keys[a])
						} else {
							pad.InjectEvent(gamepad.Event{Device: device, Action: a, Pressed: true})
							pad.InjectEvent(gamepad.Event{Device: device, Action: a})
						}
						tt.Advance(200 * time.Millisecond)
					}
				}
			}
			t.Run("user navigates a long chapter list and restores focus"+suffix, func(t *testing.T) {
				// Given the user is in scene four of a ten-chapter movie.
				tt, _, press := setup(t, true)
				press(gamepad.ActionDown)
				for i := 0; i < 8 && !tt.Focused("Current Chapter"); i++ {
					press(gamepad.ActionRight)
				}
				if !tt.Focused("Current Chapter") {
					t.Fatal("chapter button unreachable")
				}
				// When opening the chapter list and scrolling to the final scene.
				press(gamepad.ActionConfirm)
				for i := 4; i <= 10; i++ {
					name := fmt.Sprintf("Scene %d", i)
					entry, visible := tt.AccessByRole(ui.RoleButton, name)
					if !visible || !entry.Focused || entry.Bounds.H < width*.025 {
						t.Fatalf("missing or clipped focused chapter %s: %v", name, entry.Bounds)
					}
					press(gamepad.ActionDown)
				}
				if !tt.Focused("Scene 10") {
					t.Fatal("chapter list wrapped at its lower boundary")
				}
				// Then Back restores the opener. Reopening focuses the playing chapter.
				press(gamepad.ActionBack)
				if !tt.Focused("Current Chapter") {
					t.Fatal("chapter opener lost focus on Back")
				}
				press(gamepad.ActionConfirm, gamepad.ActionUp)
				if !tt.Focused("Scene 3") {
					t.Fatal("chapter list lost the current playback position")
				}
				press(gamepad.ActionConfirm)
				if !tt.Focused("Current Chapter") {
					t.Fatal("chapter selection did not dismiss its menu")
				}
			})
			t.Run("user leaves speed and both subtitle and audio pickers one layer at a time"+suffix, func(t *testing.T) {
				// Given a movie with a subtitle list and multiple audio tracks.
				tt, pad, press := setup(t, false)
				press(gamepad.ActionDown, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionConfirm)
				if _, ok := tt.Find("Speed Menu"); !ok {
					t.Fatal("speed picker did not open")
				}
				press(gamepad.ActionBack)
				if !tt.Focused(i18n.T("osc.playbackSpeed")) {
					t.Fatal("speed picker did not restore focus")
				}
				// When visiting the track pickers from Quick Settings.
				for i := 0; i < 8 && !tt.Focused(i18n.T("osc.quickSettings")); i++ {
					press(gamepad.ActionRight)
				}
				press(gamepad.ActionConfirm)
				for _, picker := range []struct {
					key, target string
					steps       int
				}{
					{"osc.quick.primarySub", "English", 0}, {"osc.quick.secondarySub", "English", 1}, {"osc.quick.audioTrack", "Commentary", 2},
				} {
					for range picker.steps {
						press(gamepad.ActionDown)
					}
					label := i18n.T(picker.key)
					if !tt.Focused(label) {
						t.Fatalf("cannot reach %s", label)
					}
					press(gamepad.ActionConfirm, gamepad.ActionDown)
					if !tt.Focused(picker.target) {
						t.Fatalf("missing %s in %s", picker.target, label)
					}
					press(gamepad.ActionBack)
					if !tt.Focused(label) {
						t.Fatalf("Back lost %s", label)
					}
				}
				// Then two more Back presses dismiss the panel and controls, without exiting.
				press(gamepad.ActionBack)
				if !tt.Focused(i18n.T("osc.quickSettings")) {
					t.Fatal("lost the settings opener")
				}
				press(gamepad.ActionBack)
				if !tt.Focused("BeePlayer Main Window") || tt.HasText(i18n.T("tv.backAgain")) {
					t.Fatal("did not return to playback")
				}
				if device != gamepad.DeviceKeyboard {
					ev := gamepad.Event{Device: device, Action: gamepad.ActionConfirm, Pressed: true, LongPress: true}
					pad.InjectEvent(ev)
					tt.Frame()
					if !tt.HasText("2x >>") {
						t.Fatal("holding OK did not engage temporary speed")
					}
					ev.Pressed = false
					pad.InjectEvent(ev)
					tt.Frame()
					if tt.HasText("2x >>") {
						t.Fatal("temporary speed remained after release")
					}
				}
			})
		}
	}
}
