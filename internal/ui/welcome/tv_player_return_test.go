// Surface: TV keyboard and controller navigation across the embedded player route.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

// Supply only the route adapter. The player controls and key handlers come from MainWindow.
type tvReturnPlayer struct{ *mainwin.MainWindow }

func (p *tvReturnPlayer) PlayerSnapshot() PlayerRouteSnapshot {
	s := p.CurrentSnapshot()
	return PlayerRouteSnapshot{Title: s.Title, Playing: s.State == model.StatePlaying, Position: s.Position, Duration: s.Duration}
}

func (p *tvReturnPlayer) ClosePlayerRoute() { p.PrepareExitTransition() }

func openTVReturnPlayer(t *testing.T, w *WelcomeWindow, cfg *config.Store, id int, path string) *tvReturnPlayer {
	t.Helper()
	core := player.NewCore(id, player.CoreDeps{Config: cfg})
	t.Cleanup(core.Shutdown)
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Title = "Example movie"
		s.CurrentURL = path
		s.Position = 60
		s.Duration = 3600
		s.VideoWidth = 1920
		s.VideoHeight = 1080
	})
	ctrl := sidebar.New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	host := &tvReturnPlayer{mainwin.New(core, cfg, ctrl, beeui.AppActions{})}

	host.SetEmbeddedHost(w.Window, func() { w.DetachPlayer(host) }, w.MinimizePlayer)
	w.OpenPlayer(host)
	return host
}

func TestTVPlayerReturn(t *testing.T) {
	const (
		up      = gamepad.ActionUp
		down    = gamepad.ActionDown
		left    = gamepad.ActionLeft
		right   = gamepad.ActionRight
		back    = gamepad.ActionBack
		confirm = gamepad.ActionConfirm
	)
	for _, screen := range []struct {
		name   string
		width  float32
		device gamepad.InputDeviceKind
	}{
		{"720p Switch", 1280, gamepad.DeviceSwitch},
		{"1080p keyboard", 1920, gamepad.DeviceKeyboard},
		{"4K remote", 3840, gamepad.DeviceRemote},
	} {
		for _, entry := range []struct {
			route, opener, neighbor string
			path                    []gamepad.Action
		}{
			{"Home", "continue:hist:/Users/demo/Movies/LocalClip.mp4", "Continue Demo Live Stream", []gamepad.Action{right}},
			{"Home Hero", "hero:play", "Learn More", []gamepad.Action{up, left}},
			{"Library detail", "play-cta", "Version", []gamepad.Action{back, down, confirm, confirm}},
			{"Downloads", "media:download:dl-2", "More Actions Severance S01E01", []gamepad.Action{back, down, down, down, confirm, up, right, right, confirm, down, down}},
		} {
			t.Run("user leaves the player and immediately moves on "+entry.route+" with "+screen.name, func(t *testing.T) {
				// Given the real embedded player without a media backend, driven by the same UI as Home.
				resetBigScreenPlatform(t)
				platform.SetBigScreenMode(true)
				cfg, history, lib, sources, downloads := makeFullFixture(t)
				w := New(WelcomeDeps{Config: cfg, History: history, Library: lib, Sources: sources, Downloads: downloads})
				t.Cleanup(w.Close)
				var active *tvReturnPlayer
				var requests []string
				open := func(path string) {
					requests = append(requests, path)
					active = openTVReturnPlayer(t, w, cfg, len(requests), path)
				}
				w.OnOpenURL = open
				w.OnOpenFiles = func(paths []string) { open(paths[0]) }
				tt := ui.NewTester(w.View(), screen.width, screen.width*9/16)
				t.Cleanup(tt.Close)
				tt.Advance(time.Second)
				pad := gamepad.NewManager()
				t.Cleanup(pad.Subscribe(func(ev gamepad.Event) {
					if w.IsPlayerFullScreen() {
						active.HandleGamepadAction(ev)
					} else {
						w.HandleGamepadAction(ev)
					}
				}))
				press := func(a gamepad.Action) {
					t.Helper()
					if screen.device == gamepad.DeviceKeyboard {
						tt.Key(0, tvDetailKeys[a])
					} else {
						pad.InjectEvent(gamepad.Event{Device: screen.device, Action: a, Pressed: true})
						pad.InjectEvent(gamepad.Event{Device: screen.device, Action: a})
					}
					// Exercise the very next frame, before the player exit animation has finished.
					if a == back && !w.HasActivePlayer() {
						tt.Advance(16 * time.Millisecond)
					} else {
						tt.Advance(350 * time.Millisecond)
					}
				}
				checkTVHomeFocus(t, w, tt, "continue:c-1")
				for _, a := range entry.path {
					press(a)
				}
				checkTVHomeFocus(t, w, tt, entry.opener)
				launch := func() {
					t.Helper()
					press(confirm)
					if _, ok := tt.Find("Welcome Player Route"); !ok || !w.IsPlayerFullScreen() || !tt.Focused("BeePlayer Main Window") {
						t.Fatalf("failed to open player: %v %q", requests, w.tvFocused(w.tvScope()).key)
					}
					press(down)
					if !tt.Focused(i18n.T("osc.playOrPause")) {
						t.Fatal("player did not take focus")
					}
				}
				exit := func() {
					t.Helper()
					for i := 0; i < 3 && w.HasActivePlayer(); i++ {
						press(back)
					}
					if w.HasActivePlayer() {
						t.Fatal("could not leave playback")
					}
					checkTVHomeFocus(t, w, tt, entry.opener)
				}
				// When the library posts a refresh while the player controls have focus.
				launch()
				refresh := func() {
					t.Helper()
					before := w.dataRev.Peek()
					lib.notify()
					tt.Advance(16 * time.Millisecond)
					if w.dataRev.Peek() == before {
						t.Fatal("library refresh was not delivered")
					}
				}
				refresh()
				if !tt.Focused(i18n.T("osc.playOrPause")) {
					t.Error("refresh stole player focus")
				}
				exit()
				// Then the first direction moves to the neighboring control without waking the UI.
				press(right)
				if !tt.Focused(entry.neighbor) {
					t.Fatalf("first Right wanted %q got %q", entry.neighbor, w.tvFocused(w.tvScope()).key)
				}
				refresh()
				if !tt.Focused(entry.neighbor) {
					t.Fatal("late refresh stole the new focus")
				}
				press(left)
				checkTVHomeFocus(t, w, tt, entry.opener)
				launch()
				exit()
				refresh()
				launch()
				exit()
				tt.Advance(time.Second)
				checkTVHomeFocus(t, w, tt, entry.opener)
				if _, ok := tt.Find("Welcome Player Route"); ok {
					t.Fatal("player remained mounted after exit")
				}
				if len(requests) != 3 || requests[0] != requests[1] || requests[1] != requests[2] {
					t.Fatalf("unexpected playback requests %v", requests)
				}
				assertReactiveClean(t, tt)
			})
		}
	}
}

func TestTVPlaybackHistory(t *testing.T) {
	for _, when := range []string{"during playback", "at route dismissal", "after returning"} {
		t.Run("user navigates when a finished item leaves Continue Watching "+when, func(t *testing.T) {
			// Given playback launched from the first of three real history entries.
			w, tt := tvHistoryWindow(t)
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			var active *tvReturnPlayer
			var opened []string
			w.OnOpenURL = func(url string) {
				opened = append(opened, url)
				active = openTVReturnPlayer(t, w, cfg, len(opened), url)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Advance(time.Second)
			if len(opened) != 1 || opened[0] != "/Orbit.mp4" || !tt.Focused("BeePlayer Main Window") {
				t.Fatalf("player did not open from the first resume card: %v", opened)
			}
			finish := func() {
				t.Helper()
				entry := w.deps.History.Search("Orbit")[0]
				entry.Progress = entry.Duration
				if err := w.deps.History.UpdateProgress(entry); err != nil {
					t.Fatal(err)
				}
				w.Refresh()
			}
			// When the playback position is saved around the time the route closes.
			if when != "after returning" {
				finish()
			}
			if when == "during playback" {
				tt.Advance(time.Second)
			}
			active.Close()
			if when == "after returning" {
				tt.Advance(time.Second)
				finish()
			}
			tt.Advance(16 * time.Millisecond)
			if _, ok := tt.Find("Continue Orbit"); ok {
				t.Fatal("completed item still on the resume shelf")
			}
			// Then the next card is focused and the first Right and Enter both work.
			if !tt.Focused("Continue Harbor") {
				t.Fatalf("no usable replacement for the completed movie, focused %q", w.tvFocused(w.tvScope()).key)
			}
			tt.Key(0, ui.KeyRight)
			tt.Advance(time.Second)
			if !tt.Focused("Continue Summit") {
				t.Fatal("Right did not reach the next movie")
			}
			tt.Key(0, ui.KeyEnter)
			tt.Advance(time.Second)
			if len(opened) != 2 || opened[1] != "/Summit.mp4" {
				t.Fatalf("expected Enter to play Summit once, got %v", opened)
			}
			active.Close()
			tt.Advance(time.Second)
			assertReactiveClean(t, tt)
		})
	}
}
