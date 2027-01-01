// Surface: MyGo TV transport with a recording, in-memory mpv backend.
package mainwin

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	appui "github.com/nexmoe/BeePlayer/internal/ui"
)

// Exercise both the native key handlers and the gamepad/remote dispatch path.
var tvPlayerInputs = []struct {
	width  float32
	device gamepad.InputDeviceKind
	name   string
}{
	{1280, gamepad.DeviceSwitch, "Switch"},
	{1920, gamepad.DeviceKeyboard, "keyboard"},
	{3840, gamepad.DeviceRemote, "remote"},
}

func tapTVPlayerControl(t *testing.T, w *MainWindow, tt *ui.Tester, device gamepad.InputDeviceKind, action gamepad.Action) {
	t.Helper()
	if device == gamepad.DeviceKeyboard {
		keys := map[gamepad.Action]ui.Key{
			gamepad.ActionRight: ui.KeyRight, gamepad.ActionLeft: ui.KeyLeft,
			gamepad.ActionDown: ui.KeyDown, gamepad.ActionUp: ui.KeyUp,
			gamepad.ActionConfirm: ui.KeyEnter, gamepad.ActionBack: ui.KeyEscape,
		}
		tt.Key(0, keys[action])
	} else {
		ev := gamepad.Event{Device: device, Action: action, Pressed: true}
		if !w.HandleGamepadAction(ev) {
			t.Fatalf("unhandled player action %v", action)
		}
		ev.Pressed = false
		w.HandleGamepadAction(ev)
	}
	tt.Advance(350 * time.Millisecond)
}

func TestTVChoices(t *testing.T) {
	for _, tc := range tvPlayerInputs {
		width := tc.width
		suffix := fmt.Sprintf(" using %s at %.0fp", tc.name, width*9/16)
		setup := func(t *testing.T, episodes bool) (*MainWindow, *ui.Tester, func(gamepad.Action, string), func(string, any)) {
			t.Helper()
			enableBigScreenForTest(t)
			w, core, _, _ := newRealSidebarTestMainWindow(t)
			b := newRecordingMPVBackend()
			core.MPV = mpv.NewController(b)
			if err := core.MPV.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(core.MPV.Shutdown)
			core.Info.Update(func(s *player.Snapshot) {
				s.SubTracks = []model.Track{{ID: 7, Title: "English"}, {ID: 9, Title: "French"}}
				s.AudioTracks = []model.Track{{ID: 2, Title: "Original"}, {ID: 5, Title: "Commentary"}}
				s.AID = 2
				s.HWDec = "no"
				if episodes {
					for i := 1; i <= 120; i++ {
						title := fmt.Sprintf("Episode %02d", i)
						s.Playlist = append(s.Playlist, model.PlaylistItem{Title: title, Filename: title + ".mkv", IsCurrent: i == 88})
					}
					s.CurrentPlaylistIndex = 87
				}
			})
			tt := ui.NewTester(w.View, width, width*9/16)
			t.Cleanup(tt.Close)
			t.Cleanup(func() {
				if len(tt.Untracked())+len(tt.OwnedWrites()) != 0 {
					t.Fatalf("reactive errors %v %v", tt.Untracked(), tt.OwnedWrites())
				}
			})
			tap := func(a gamepad.Action, want string) {
				t.Helper()
				tapTVPlayerControl(t, w, tt, tc.device, a)
				if want == "" {
					return
				}
				for _, item := range tt.AccessAll() {
					if !item.Focused {
						continue
					}
					r, full := item.Bounds, item.UnclippedBounds
					if item.Name != want || item.Offscreen || r.H+.5 < full.H || r.W+.5 < full.W {
						t.Fatalf("wanted %q after %d, focused %q at %v (%v)", want, a, item.Name, r, full)
					}
					return
				}
				t.Fatalf("wanted %q after %d, no focus", want, a)
			}
			tap(gamepad.ActionDown, i18n.T("osc.playOrPause"))
			return w, tt, tap, func(prop string, want any) {
				t.Helper()
				got, _ := b.Get(prop, 0)
				if got != want {
					t.Fatalf("backend %s=%v, want %v", prop, got, want)
				}
			}
		}
		t.Run("user opens settings and track dialogs from the controls"+suffix, func(t *testing.T) {
			// Given simulated dialog handlers that record requests without creating system windows.
			w, tt, tap, _ := setup(t, false)
			var opened []string
			record := func(name string) { opened = append(opened, name) }
			w.actions.OpenSettingsWindow = func(page string) { record("settings/" + page) }
			w.actions.LoadExternalSubDialog = func(*player.Core) { record("external subtitles") }
			w.actions.ShowOnlineSubChooser = func(*player.Core) { record("online subtitles") }
			w.actions.LoadExternalAudDialog = func(*player.Core) { record("external audio") }
			settings := i18n.T("osc.quickSettings")
			for i := 0; i < 10 && !tt.Focused(settings); i++ {
				tap(gamepad.ActionRight, "")
			}
			// When entering each command via its parent, the previous opener is restored.
			for _, path := range []struct{ root, child, request string }{
				{"primarySub", "loadExternalSub", "external subtitles"},
				{"primarySub", "searchOnlineSub", "online subtitles"},
				{"audioTrack", "loadExternalAudio", "external audio"},
				{"videoSettings", "", "settings/video"},
				{"preferences", "", "settings/"},
			} {
				tap(gamepad.ActionConfirm, i18n.T("osc.quick.primarySub"))
				move := func(key string) {
					t.Helper()
					want := i18n.T("osc.quick." + key)
					for i := 0; i < 9 && !tt.Focused(want); i++ {
						tap(gamepad.ActionDown, "")
					}
					if !tt.Focused(want) {
						t.Fatalf("cannot reach %q", want)
					}
				}
				move(path.root)
				if path.child != "" {
					tap(gamepad.ActionConfirm, "")
					move(path.child)
				}
				tap(gamepad.ActionConfirm, settings)
				// Then only the chosen handler runs, once, and the local panel is gone.
				if len(opened) != 1 || opened[0] != path.request || w.anyOSCPopoverOpenPeek() {
					t.Fatalf("wanted %q, got %v, popup open %v", path.request, opened, w.anyOSCPopoverOpenPeek())
				}
				opened = nil
			}
		})
		t.Run("user picks an episode and returns to the playlist button"+suffix, func(t *testing.T) {
			// Given a long playlist starting on episode 88, outside the initial viewport.
			w, tt, tap, check := setup(t, true)
			list := i18n.T("osc.playlist")
			for range 10 {
				if tt.Focused(list) {
					break
				}
				tap(gamepad.ActionRight, "")
			}
			if !tt.Focused(list) {
				t.Fatal("cannot reach playlist")
			}
			// When opening, dismissing, then scrolling to the end of the playlist.
			tap(gamepad.ActionConfirm, "Episode 88")
			tap(gamepad.ActionBack, list)
			tap(gamepad.ActionConfirm, "Episode 88")
			for i := 89; i <= 120; i++ {
				tap(gamepad.ActionDown, fmt.Sprintf("Episode %02d", i))
			}
			tap(gamepad.ActionDown, "Episode 120")
			tap(gamepad.ActionUp, "Episode 119")
			tap(gamepad.ActionConfirm, list)
			// Then the sidebar closes and mpv receives the corresponding zero-based index.
			check("playlist-pos", int64(118))
			if w.isSidebarShowing(appui.SidebarPlaylist) {
				t.Fatal("playlist still open")
			}
		})
		t.Run("user changes speed, tracks and playback switches"+suffix, func(t *testing.T) {
			// Given distinct language tracks and a recording decoder.
			_, tt, tap, check := setup(t, false)
			speed := i18n.T("osc.playbackSpeed")
			for range 8 {
				if tt.Focused(speed) {
					break
				}
				tap(gamepad.ActionRight, "")
			}
			// When changing speed, selecting both subtitle slots and switching the audio track.
			tap(gamepad.ActionConfirm, "")
			tap(gamepad.ActionRight, "")
			check("speed", 1.25)
			tap(gamepad.ActionConfirm, speed)
			settings := i18n.T("osc.quickSettings")
			for range 8 {
				if tt.Focused(settings) {
					break
				}
				tap(gamepad.ActionRight, "")
			}
			primary, secondary, audio := i18n.T("osc.quick.primarySub"), i18n.T("osc.quick.secondarySub"), i18n.T("osc.quick.audioTrack")
			tap(gamepad.ActionConfirm, primary)
			tap(gamepad.ActionConfirm, i18n.T("common.off"))
			tap(gamepad.ActionDown, "English")
			tap(gamepad.ActionConfirm, "English")
			check("sid", "7")
			check("sub-visibility", true)
			tap(gamepad.ActionBack, primary)
			tap(gamepad.ActionDown, secondary)
			tap(gamepad.ActionConfirm, i18n.T("common.off"))
			tap(gamepad.ActionDown, "English")
			tap(gamepad.ActionDown, "French")
			tap(gamepad.ActionConfirm, "French")
			check("secondary-sid", "9")
			check("secondary-sub-visibility", true)
			tap(gamepad.ActionBack, secondary)
			tap(gamepad.ActionDown, i18n.T("osc.quick.videoSettings"))
			tap(gamepad.ActionDown, audio)
			tap(gamepad.ActionConfirm, "Original")
			tap(gamepad.ActionDown, "Commentary")
			tap(gamepad.ActionConfirm, "Commentary")
			check("aid", "5")
			tap(gamepad.ActionBack, audio)
			// Then both switches write through to the backend without losing focus.
			for _, item := range []struct{ label, prop, value string }{{"loopFile", "loop-file", "inf"}, {"hwdec", "hwdec", "auto"}} {
				label := i18n.T("osc.quick." + item.label)
				tap(gamepad.ActionDown, label)
				tap(gamepad.ActionConfirm, label)
				check(item.prop, item.value)
			}
			tap(gamepad.ActionBack, settings)
		})
	}
}
