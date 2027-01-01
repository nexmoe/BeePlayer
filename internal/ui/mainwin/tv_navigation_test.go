// Surface: MyGo TV playback, keyboard and six-button remote.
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

func TestTVRemotePlayback(t *testing.T) {
	for _, screen := range []struct {
		name          string
		width, height float32
		device        gamepad.InputDeviceKind
		button        string
	}{
		{"Switch 720p", 1280, 720, gamepad.DeviceSwitch, "A"},
		{"TV 1080p", 1920, 1080, gamepad.DeviceRemote, "OK"},
		{"43-inch TV 4K", 3840, 2160, gamepad.DevicePlayStation, "×"},
	} {
		t.Run("user navigates audio settings with six buttons on "+screen.name, func(t *testing.T) {
			// Given a playing movie with a selected audio track.
			enableBigScreenForTest(t)
			w, core, _, _ := newRealSidebarTestMainWindow(t)
			core.Info.Update(func(s *player.Snapshot) {
				s.AudioTracks = []model.Track{{ID: 1, Title: "Commentary"}, {ID: 2, Title: "Original"}}
				s.AID = 2
			})
			tt := ui.NewTester(w.View, screen.width, screen.height)
			defer tt.Close()
			tap := func(a gamepad.Action) {
				t.Helper()
				e := gamepad.Event{Action: a, Device: screen.device, Pressed: true}
				if !w.HandleGamepadAction(e) {
					t.Fatalf("unhandled action %v", a)
				}
				e.Pressed = false
				w.HandleGamepadAction(e)
				tt.Frame()
			}
			// When revealing the controls, each button and its hints fit the safe area.
			tap(gamepad.ActionDown)
			if !tt.Focused(i18n.T("osc.playOrPause")) || tt.Focused("BeePlayer Main Window") {
				t.Fatal("Play did not take focus")
			}
			for _, key := range []string{i18n.T("osc.playOrPause"), i18n.T("osc.quickSettings"), "Glyph Button " + screen.button} {
				r, ok := tt.Find(key)
				minH := screen.height * .043
				if key == "Glyph Button "+screen.button {
					minH = screen.height * .034
				}
				if !ok || r.H < minH || r.H > screen.height*.105 || r.X < screen.width*.04 || r.X+r.W > screen.width*.96 || r.Y+r.H > screen.height*.96 {
					t.Errorf("%s outside safe area or unreadable at %.0fx%.0f: %+v", key, screen.width, screen.height, r)
				}
			}
			// A second row of buttons at the top must be reachable and legible.
			tap(gamepad.ActionUp)
			shot := i18n.T("enum.toolBarButton.screenshot")
			for i := 0; i < 3 && !tt.Focused(shot); i++ {
				tap(gamepad.ActionRight)
			}
			tt.Advance(300 * time.Millisecond)
			if item, ok := tt.AccessByRole(ui.RoleButton, shot); !ok || item.Bounds.H < screen.height*.05 || item.Bounds.Y < screen.height*.025 || !item.Focused {
				t.Fatalf("cannot reach a TV-sized screenshot button: %+v", item.Bounds)
			}
			tap(gamepad.ActionDown)
			if !tt.Focused(i18n.T("osc.playOrPause")) {
				t.Fatal("Down did not return to the transport")
			}
			for range 10 {
				if tt.Focused(i18n.T("osc.quickSettings")) {
					break
				}
				tap(gamepad.ActionRight)
			}
			if !tt.Focused(i18n.T("osc.quickSettings")) {
				t.Fatal("cannot reach Quick Settings")
			}
			tap(gamepad.ActionConfirm)
			if !tt.Focused(i18n.T("osc.quick.primarySub")) {
				t.Fatalf("first setting not focused: %v", tt.Texts())
			}
			for range 3 {
				tap(gamepad.ActionDown)
			}
			if !tt.Focused(i18n.T("osc.quick.audioTrack")) {
				t.Fatal("cannot reach audio tracks")
			}
			tap(gamepad.ActionConfirm)
			if !tt.Focused("Original") {
				t.Fatalf("selected audio track was not focused: %v", tt.Texts())
			}
			tap(gamepad.ActionUp)
			if !tt.Focused("Commentary") {
				t.Fatal("missed adjacent track")
			}
			// Then each Back restores its opener, before hiding controls and offering to exit.
			tap(gamepad.ActionBack)
			if !tt.Focused(i18n.T("osc.quick.audioTrack")) {
				t.Fatalf("lost the audio row on Back: %v", tt.Texts())
			}
			tap(gamepad.ActionBack)
			if !tt.Focused(i18n.T("osc.quickSettings")) {
				t.Fatal("lost Quick Settings on Back")
			}
			tap(gamepad.ActionBack)
			if !tt.Focused("BeePlayer Main Window") || w.BackGuardToast() != "" {
				t.Fatal("Back should first return to clean playback")
			}
			tap(gamepad.ActionBack)
			if !tt.HasText(i18n.T("tv.backAgain")) {
				t.Fatal("Back did not show exit confirmation")
			}
		})
	}

	t.Run("user visits every subtitle track and can immediately reopen the picker", func(t *testing.T) {
		// Given a movie with more tracks than fit in the visible menu.
		enableBigScreenForTest(t)
		w, core, _, _ := newRealSidebarTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			for i := 1; i <= 10; i++ {
				s.SubTracks = append(s.SubTracks, model.Track{ID: i, Title: fmt.Sprintf("Sub %d", i)})
			}
		})
		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		// When moving through the entire list with the keyboard, each row takes focus in order.
		tt.Key(0, ui.KeyS)
		if !tt.Focused(i18n.T("common.off")) {
			t.Fatalf("missing selected Off row: %v", tt.Texts())
		}
		for i := 1; i <= 10; i++ {
			tt.Key(0, ui.KeyDown)
			if !tt.Focused(fmt.Sprintf("Sub %d", i)) {
				t.Fatalf("skipped subtitle %d", i)
			}
		}
		// Then Back dismisses the direct picker once and S can open it again immediately.
		tt.KeyPress(0, ui.KeyEscape)
		tt.KeyRepeat(0, ui.KeyEscape)
		tt.KeyRelease(0, ui.KeyEscape)
		if _, ok := tt.Find("Quick Settings Popover"); ok || w.BackGuardToast() != "" {
			t.Fatal("held Escape did not dismiss only the picker")
		}
		tt.Key(0, ui.KeyS)
		if !tt.Focused(i18n.T("common.off")) {
			t.Fatal("lost focus on immediately reopening subtitles")
		}
	})

	t.Run("user can seek with the keyboard before entering the controls", func(t *testing.T) {
		// Given visible controls without a selected button.
		enableBigScreenForTest(t)
		w, _, _, _ := newRealSidebarTestMainWindow(t)
		tt := ui.NewTester(w.View, 1920, 1080)
		defer tt.Close()
		// When tapping Right once, even before the controls fade.
		tt.Key(0, ui.KeyRight)
		// Then the immediate seek preview advances by ten seconds and can be cancelled.
		if p, ok := w.ProgressiveSeekPreview(); !ok || p.DeltaSec != 10 {
			t.Fatalf("expected a ten-second preview, got %+v", p)
		}
		tt.Key(0, ui.KeyEscape)
		if _, ok := w.ProgressiveSeekPreview(); ok {
			t.Fatal("Escape did not cancel seeking")
		}
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyRight)
		if !tt.Focused(i18n.T("osc.toggleMute")) {
			t.Fatal("Right should now focus the speaker")
		}
		if _, ok := w.ProgressiveSeekPreview(); ok {
			t.Fatal("moving focus also sought the video")
		}
	})

	t.Run("user can return from a disappearing playlist action to the playback buttons", func(t *testing.T) {
		// Given the first video in a two-item playlist.
		enableBigScreenForTest(t)
		w, core, _, _ := newRealSidebarTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.Playlist = []model.PlaylistItem{{Filename: "ep1", IsCurrent: true}, {Filename: "ep2"}}
			s.CurrentPlaylistIndex = 0
		})
		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyDown)
		if !tt.Focused(i18n.T("osc.playOrPause")) || tt.Focused("BeePlayer Main Window") {
			t.Fatal("cannot focus Play after restoring the controls")
		}
		tt.Key(0, ui.KeyLeft)
		if !tt.Focused(i18n.T("osc.playOrPause")) || tt.Focused("BeePlayer Main Window") {
			t.Fatal("disabled Previous took focus")
		}
		tt.Key(0, ui.KeyRight)
		if !tt.Focused(i18n.T("osc.nextItem")) {
			t.Fatalf("did not focus Next: %v", tt.Texts())
		}
		// When playback reaches the last video and Next becomes unavailable.
		core.Info.Update(func(s *player.Snapshot) {
			s.Playlist = []model.PlaylistItem{{Filename: "ep1"}, {Filename: "ep2", IsCurrent: true}}
			s.CurrentPlaylistIndex = 1
		})
		tt.Frame()
		// Then the user has a visible button to resume navigation from.
		if !tt.Focused(i18n.T("osc.playOrPause")) || tt.Focused("BeePlayer Main Window") {
			t.Fatal("focus stranded on unavailable Next")
		}
	})
	t.Run("user sees only the current confirm action above playback controls", func(t *testing.T) {
		// Given a skippable outro during a next-episode countdown.
		enableBigScreenForTest(t)
		w, core, _, _ := newRealSidebarTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) {
			s.Playlist = []model.PlaylistItem{{Filename: "ep1", IsCurrent: true}, {Filename: "ep2"}}
			s.CurrentPlaylistIndex = 0
			s.Position = s.Duration - 15
			s.ActiveSegment = &model.MediaSegment{Kind: model.SegmentOutro, Start: s.Position, End: s.Duration}
		})
		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		tt.Frame()
		// When the user can skip the outro, the pill clears the scrubber.
		pill, visible := tt.Find("Skip Segment Pill")
		bar, hasBar := tt.Find("TV Progress Bar")
		if !visible || !hasBar || pill.Y+pill.H > bar.Y {
			t.Errorf("skip overlaps scrubber, pill=%v bar=%v", pill, bar)
		}
		if _, ok := tt.Find("Next Episode Countdown Pill"); ok {
			t.Error("two different OK actions shown")
		}
		tt.Key(0, ui.KeyDown)
		// Then moving onto a button removes any conflicting prompt.
		if _, ok := tt.Find("Skip Segment Pill"); ok {
			t.Fatal("Skip is still advertised while Play is focused")
		}
	})

	t.Run("user toggles the time display once despite a held confirm key", func(t *testing.T) {
		// Given a movie thirty seconds into two minutes of playback.
		enableBigScreenForTest(t)
		w, _, _, _ := newRealSidebarTestMainWindow(t)
		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyRight)
		tt.Key(0, ui.KeyRight)
		if !tt.Focused(i18n.T("osc.toggleRemainingTime")) {
			t.Fatal("cannot reach the time display")
		}
		// When Confirm emits a repeat before the key is released.
		tt.KeyPress(0, ui.KeyEnter)
		tt.KeyRepeat(0, ui.KeyEnter)
		tt.KeyRelease(0, ui.KeyEnter)
		// Then the new remaining-time readout stays visible and speed settings are next.
		if !tt.HasExactText("-1:30") {
			t.Fatalf("expected remaining time, got %v", tt.Texts())
		}
		tt.Key(0, ui.KeyRight)
		tt.Key(0, ui.KeyEnter)
		if _, ok := tt.Find("Speed Menu"); !ok {
			t.Fatalf("did not reach playback speed: %v", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		if !tt.Focused(i18n.T("osc.playbackSpeed")) {
			t.Fatal("lost playback speed after dismissing its menu")
		}
		if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
			t.Fatalf("untracked reads=%v owned writes=%v", tt.Untracked(), tt.OwnedWrites())
		}
	})
	t.Run("user cannot accidentally start a seek preview on a live stream", func(t *testing.T) {
		// Given live playback without a scrubber.
		enableBigScreenForTest(t)
		w, core, _, _ := newRealSidebarTestMainWindow(t)
		core.Info.Update(func(s *player.Snapshot) { s.IsNetworkResource = true; s.Live = true; s.Duration = 0 })
		tt := ui.NewTester(w.View, 1920, 1080)
		defer tt.Close()
		// When pressing a direction key while watching live.
		tt.Key(0, ui.KeyRight)
		// Then there is neither a seek promise nor a misleading preview.
		if _, ok := tt.Find("Progressive Seek Preview HUD"); ok || tt.HasText(i18n.T("tv.seek")) {
			t.Fatal("advertised seek for a live stream")
		}
	})
	t.Run("player keyboard shortcuts adapt to macOS and Windows", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			goos   string
			ev     ui.KeyEvent
			want   gamepad.Action
			wantOK bool
		}{
			{"macOS Ctrl+Return menu", "darwin", ui.KeyEvent{Mods: ui.Ctrl, Key: ui.KeyEnter}, gamepad.ActionMenu, true},
			{"macOS Cmd+Shift+[ prev", "darwin", ui.KeyEvent{Mods: ui.Cmd | ui.Shift, Key: ui.KeyBracketLeft}, gamepad.ActionPrevTab, true},
			{"macOS Cmd+Shift+] next", "darwin", ui.KeyEvent{Mods: ui.Cmd | ui.Shift, Key: ui.KeyBracketRight}, gamepad.ActionNextTab, true},
			{"windows Shift+F10 menu", "windows", ui.KeyEvent{Mods: ui.Shift, Key: ui.KeyF10}, gamepad.ActionMenu, true},
			{"windows Alt+Left back", "windows", ui.KeyEvent{Mods: ui.Alt, Key: ui.KeyLeft}, gamepad.ActionBack, true},
			{"windows Ctrl+PgDn next", "windows", ui.KeyEvent{Mods: ui.Ctrl, Key: ui.KeyPageDown}, gamepad.ActionNextTab, true},
			{"bare M stays unbound for mpv mute", "darwin", ui.KeyEvent{Key: ui.KeyM}, 0, false},
		} {
			got, ok := tvPlayerKeyActionForOS(tc.goos, tc.ev)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.name, got, ok, tc.want, tc.wantOK)
			}
		}
	})
}
