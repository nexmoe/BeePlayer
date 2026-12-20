package mainwin

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestPlaybackAspectLock(t *testing.T) {
	snap := player.Snapshot{State: model.StatePlaying, VideoWidth: 1920, VideoHeight: 1080}
	for _, tc := range []struct {
		name           string
		snapshot       player.Snapshot
		disabled, full bool
		want           float64
	}{
		{name: "user plays a video with defaults", snapshot: snap, want: 16.0 / 9},
		{name: "user rotates the video 90 degrees", snapshot: withDisplaySize(snap, 1920, 1080, 90), want: 9.0 / 16},
		{name: "user rotates the video 270 degrees", snapshot: withDisplaySize(snap, 1920, 1080, 270), want: 9.0 / 16},
		{name: "user overrides the aspect to four by three", snapshot: withDisplaySize(snap, 1440, 1080, 0), want: 4.0 / 3},
		{name: "user crops the video to a square", snapshot: withDisplaySize(snap, 1080, 1080, 0), want: 1},
		{name: "user resizes freely in fullscreen", snapshot: snap, full: true},
		{name: "user disables the preference", snapshot: snap, disabled: true},
		{name: "user stops playback and can freely resize", snapshot: player.Snapshot{State: model.StateIdle, VideoWidth: 1920, VideoHeight: 1080}},
		{name: "user plays music with cover art", snapshot: player.Snapshot{State: model.StatePlaying, IsAudioOnly: model.MediaIsAudio, VideoWidth: 800, VideoHeight: 800}},
		{name: "user opens media with no video", snapshot: player.Snapshot{State: model.StatePlaying}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the user's playback and fullscreen state.
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			if tc.disabled {
				if err := cfg.Set(config.KeyLockViewportToVideoSize, false); err != nil {
					t.Fatal(err)
				}
			}
			// When the window chooses a resize constraint.
			got := playbackAspect(tc.snapshot, cfg.Bool(config.KeyLockViewportToVideoSize), tc.full)
			// Then dragging is constrained only when there is windowed video and the preference is on.
			if got != tc.want {
				t.Fatalf("ratio = %v, want %v", got, tc.want)
			}
			if tc.full {
				// Leaving fullscreen restores the video's aspect.
				if got := playbackAspect(tc.snapshot, true, false); got != 16.0/9 {
					t.Fatalf("restored ratio = %v, want %v", got, 16.0/9)
				}
			}
		})
	}
}

func withDisplaySize(s player.Snapshot, width, height, rotation int) player.Snapshot {
	s.DisplayWidth, s.DisplayHeight, s.DisplayRotation = width, height, rotation
	return s
}

func TestAspectLockedWindowBounds(t *testing.T) {
	t.Run("user fits a wide video and a docked bar on screen", func(t *testing.T) {
		// Given a display and a window with system borders and a 48 DIP bottom bar.
		work := mygo.Rectangle{X: 100, Y: 50, Width: 1000, Height: 700}
		// When the user opens a wide video with Fit Screen.
		r := fitVideoBounds(work, work, 16, 36, 48, 16.0/9, true)
		// Then the video inside the bar and borders remains 16:9 and the frame fits the display.
		if r != (mygo.Rectangle{X: 100, Y: 81, Width: 1000, Height: 638}) {
			t.Fatalf("fitted frame = %+v", r)
		}
	})
	t.Run("user opens a tall clip on a short display", func(t *testing.T) {
		// Given a display too short for the usual minimum width at a 1:4 aspect.
		work := mygo.Rectangle{X: -640, Y: 30, Width: 640, Height: 480}
		// When video starts and the window snaps to its portrait aspect.
		r := fitVideoBounds(mygo.Rectangle{X: -250, Y: 60, Width: 520}, work, 0, 0, 0, 0.25, false)
		// Then the entire window is on screen and has the same aspect as the video.
		if r != (mygo.Rectangle{X: -250, Y: 30, Width: 120, Height: 480}) {
			t.Fatalf("fitted portrait frame = %+v", r)
		}
	})
}

func TestEffectiveWindowAspectLockWithDockedSidebar(t *testing.T) {
	snap := player.Snapshot{State: model.StatePlaying, VideoWidth: 1920, VideoHeight: 1080}

	// Sidebar closed -> locks to 16:9 with standard minWindowWidth
	ratio, minW := effectiveWindowAspectLock(snap, true, false, 0)
	if ratio != 16.0/9 || minW != minWindowWidth {
		t.Fatalf("sidebar closed: got ratio=%v minW=%d, want 16/9 and %d", ratio, minW, minWindowWidth)
	}

	// Sidebar open (360px) -> suspends native aspect ratio lock and reserves sidebar + minVideoStageWidth
	ratio, minW = effectiveWindowAspectLock(snap, true, false, 360)
	if ratio != 0 || minW != 360+minVideoStageWidth {
		t.Fatalf("sidebar open: got ratio=%v minW=%d, want 0 and %d", ratio, minW, 360+minVideoStageWidth)
	}

	// Sidebar closed again -> restores 16:9 lock
	ratio, minW = effectiveWindowAspectLock(snap, true, false, 0)
	if ratio != 16.0/9 || minW != minWindowWidth {
		t.Fatalf("sidebar re-closed: got ratio=%v minW=%d, want 16/9 and %d", ratio, minW, minWindowWidth)
	}
}
