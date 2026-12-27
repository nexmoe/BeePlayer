package mainwin

import (
	"fmt"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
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

func TestPlanSidebarToggleFrame(t *testing.T) {
	const ratio = 16.0 / 9
	for _, tc := range []struct {
		name                      string
		before, work, opened      mygo.Rectangle
		edited, closed, closeWork mygo.Rectangle
		sidebar, frameW, frameH   int
		ratio                     float64
		fullscreen                bool
	}{
		{
			name:    "user opens the sidebar with room to grow right",
			before:  mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450},
			work:    mygo.Rectangle{Width: 1440, Height: 900},
			opened:  mygo.Rectangle{X: 120, Y: 100, Width: 1160, Height: 450},
			sidebar: 360, ratio: ratio,
		},
		{
			name:    "user opens the sidebar against the right edge of a secondary display",
			before:  mygo.Rectangle{X: -830, Y: 120, Width: 816, Height: 486},
			work:    mygo.Rectangle{X: -1440, Y: 50, Width: 1440, Height: 850},
			opened:  mygo.Rectangle{X: -1176, Y: 120, Width: 1176, Height: 486},
			sidebar: 360, ratio: ratio, frameW: 16, frameH: 36,
		},
		{
			name:    "user opens the sidebar on a narrow monitor and keeps the video aspect",
			before:  mygo.Rectangle{X: 1600, Y: 10, Width: 960, Height: 540},
			work:    mygo.Rectangle{X: 1600, Y: -400, Width: 1000, Height: 800},
			opened:  mygo.Rectangle{X: 1600, Y: -180, Width: 1000, Height: 360},
			sidebar: 360, ratio: ratio,
		},
		{
			name:    "user opens the sidebar on a narrow monitor with aspect lock disabled",
			before:  mygo.Rectangle{X: 20, Y: 80, Width: 960, Height: 540},
			work:    mygo.Rectangle{Width: 1000, Height: 800},
			opened:  mygo.Rectangle{Y: 80, Width: 1000, Height: 540},
			sidebar: 360,
		},
		{
			name:    "user opens the sidebar on a narrow monitor with an ultrawide video",
			before:  mygo.Rectangle{X: 20, Y: 80, Width: 900, Height: 225},
			work:    mygo.Rectangle{Width: 960, Height: 700},
			opened:  mygo.Rectangle{Y: 250, Width: 960, Height: 200},
			sidebar: 360, ratio: 4,
		},
		{
			name:    "user keeps the shorter height when opening a sidebar on a narrow monitor",
			before:  mygo.Rectangle{X: 20, Y: 80, Width: 960, Height: 300},
			work:    mygo.Rectangle{Width: 1000, Height: 800},
			opened:  mygo.Rectangle{Y: 80, Width: 1000, Height: 300},
			sidebar: 360, ratio: ratio,
		},
		{
			name:    "user closes the sidebar after moving and resizing the window",
			before:  mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450},
			work:    mygo.Rectangle{Width: 1600, Height: 900},
			opened:  mygo.Rectangle{X: 120, Y: 100, Width: 1160, Height: 450},
			edited:  mygo.Rectangle{X: 230, Y: 180, Width: 1320, Height: 500},
			closed:  mygo.Rectangle{X: 230, Y: 180, Width: 960, Height: 540},
			sidebar: 360, ratio: ratio,
		},
		{
			name:      "user closes the sidebar after moving it to the bottom of a shorter monitor",
			before:    mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450},
			work:      mygo.Rectangle{Width: 1600, Height: 900},
			opened:    mygo.Rectangle{X: 120, Y: 100, Width: 1160, Height: 450},
			edited:    mygo.Rectangle{X: -970, Y: 100, Width: 1320, Height: 500},
			closeWork: mygo.Rectangle{X: -1000, Y: -200, Width: 1000, Height: 450},
			closed:    mygo.Rectangle{X: -970, Y: -200, Width: 800, Height: 450},
			sidebar:   360, ratio: ratio,
		},
		{
			name:    "user closes a moved sidebar window at the minimum size",
			before:  mygo.Rectangle{Width: 320, Height: 200},
			work:    mygo.Rectangle{Width: 1440, Height: 900},
			opened:  mygo.Rectangle{Width: 680, Height: 200},
			edited:  mygo.Rectangle{X: 40, Width: 600, Height: 220},
			closed:  mygo.Rectangle{X: 40, Width: 320, Height: 220},
			sidebar: 360,
		},
		{
			name:    "user opens and closes the sidebar in fullscreen",
			before:  mygo.Rectangle{X: -1440, Y: -200, Width: 1440, Height: 900},
			work:    mygo.Rectangle{X: -1440, Y: -170, Width: 1440, Height: 870},
			opened:  mygo.Rectangle{X: -1440, Y: -200, Width: 1440, Height: 900},
			sidebar: 360, ratio: ratio, fullscreen: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the window, display work area, and video aspect preference.
			// When the user opens the sidebar.
			opened, saved := PlanSidebarToggleFrame(tc.before, tc.work, tc.frameW, tc.frameH, 0, tc.sidebar, tc.ratio, tc.fullscreen, SidebarToggleState{})
			// Then the frame gives the video the available space at the requested aspect.
			if opened != tc.opened {
				t.Fatalf("opened frame = %+v, want %+v", opened, tc.opened)
			}
			// When the user closes the sidebar, optionally after editing the frame.
			current, wantClosed := opened, tc.before
			if tc.edited.Width > 0 {
				current, wantClosed = tc.edited, tc.closed
			}
			work := tc.work
			if tc.closeWork.Width > 0 {
				work = tc.closeWork
			}
			closed, _ := PlanSidebarToggleFrame(current, work, tc.frameW, tc.frameH, tc.sidebar, 0, tc.ratio, tc.fullscreen, saved)
			// Then the original frame returns or the edited video gets a fitted window.
			if closed != wantClosed {
				t.Fatalf("closed frame = %+v, want %+v", closed, wantClosed)
			}
		})
	}
}

func TestSidebarResizeKeepsVideoAspect(t *testing.T) {
	const ratio = 16.0 / 9
	for _, tc := range []struct {
		name               string
		before, drag, want mygo.Rectangle
		preferred          float32
	}{
		{
			name:   "user releases the edge within two pixels of the aspect lock",
			before: mygo.Rectangle{X: 100, Y: 100, Width: 1176, Height: 486},
			drag:   mygo.Rectangle{X: 100, Y: 100, Width: 1336, Height: 578},
			want:   mygo.Rectangle{X: 100, Y: 100, Width: 1336, Height: 578},
		},
		{
			name:   "user drags the right edge and gets a proportional video height",
			before: mygo.Rectangle{X: 100, Y: 100, Width: 1176, Height: 486},
			drag:   mygo.Rectangle{X: 100, Y: 100, Width: 1336, Height: 486},
			want:   mygo.Rectangle{X: 100, Y: 100, Width: 1336, Height: 576},
		},
		{
			name:   "user drags the bottom edge and gets a proportional video width",
			before: mygo.Rectangle{X: 100, Y: 100, Width: 1176, Height: 486},
			drag:   mygo.Rectangle{X: 100, Y: 100, Width: 1176, Height: 576},
			want:   mygo.Rectangle{X: 100, Y: 100, Width: 1336, Height: 576},
		},
		{
			name:   "user drags the top left corner and the opposite edges stay anchored",
			before: mygo.Rectangle{X: 100, Y: 100, Width: 1176, Height: 486},
			drag:   mygo.Rectangle{X: 20, Y: -10, Width: 1256, Height: 596},
			want:   mygo.Rectangle{X: -96, Y: -10, Width: 1372, Height: 596},
		},
		{
			name:      "user narrows the window until the sidebar reaches its layout cap",
			before:    mygo.Rectangle{X: 100, Y: 100, Width: 1256, Height: 306},
			drag:      mygo.Rectangle{X: 100, Y: 100, Width: 1016, Height: 306},
			want:      mygo.Rectangle{X: 100, Y: 100, Width: 1016, Height: 194},
			preferred: 760,
		},
		{
			name:      "user drags the bottom edge while the sidebar is capped by the window width",
			before:    mygo.Rectangle{X: 100, Y: 100, Width: 1016, Height: 194},
			drag:      mygo.Rectangle{X: 100, Y: 100, Width: 1016, Height: 306},
			want:      mygo.Rectangle{X: 100, Y: 100, Width: 1256, Height: 306},
			preferred: 760,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a docked sidebar and a window with 16 by 36 DIPs of frame insets.
			// When the user drags an edge or corner of the window.
			got := fitSidebarResize(tc.before, tc.drag, 16, 36, 360, tc.preferred, 480, 190, ratio)
			// Then the stage fits the video and the resize settles at that frame.
			if got != tc.want {
				t.Fatalf("resized frame = %+v, want %+v", got, tc.want)
			}
			if settled := fitSidebarResize(tc.drag, got, 16, 36, 360, tc.preferred, 480, 190, ratio); settled != got {
				t.Fatalf("resized frame %+v shifted again to %+v", got, settled)
			}
		})
	}
}

func TestOpeningSidebarLayoutWidth(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		preferred                        float32
		videoWidth, workWidth, wantWidth int
	}{
		{name: "user opens at the preferred width", preferred: 420, videoWidth: 800, workWidth: 1440, wantWidth: 420},
		{name: "user opens a wide sidebar next to a small video", preferred: 960, videoWidth: 320, workWidth: 1440, wantWidth: 823},
		{name: "user opens on a display that caps the sidebar width", preferred: 800, videoWidth: 800, workWidth: 1000, wantWidth: 720},
		{name: "user opens on a display barely wide enough for the video stage", preferred: 420, videoWidth: 320, workWidth: 440, wantWidth: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a preferred sidebar width and an available display.
			// When the user opens the sidebar.
			width := openingSidebarWidth(tc.preferred, tc.videoWidth, tc.workWidth)
			// Then the reserved width matches the sidebar's final layout width.
			if width != tc.wantWidth {
				t.Fatalf("reserved width = %d, want %d", width, tc.wantWidth)
			}
			windowWidth := min(tc.videoWidth+width, tc.workWidth)
			if rendered := dockedSidebarWidth(tc.preferred, windowWidth); rendered != width {
				t.Fatalf("rendered width = %d, reserved %d", rendered, width)
			}
		})
	}
}

type fakeAspectWindow struct {
	bounds               mygo.Rectangle
	restoredBounds       mygo.Rectangle
	workArea             mygo.Rectangle
	frameW               int
	frameH               int
	fullscreen           bool
	minimized            bool
	maximized            bool
	destroyed            bool
	live                 bool
	liveKnown            bool
	minW, minH           int
	currentAspect        float64
	aspectHints          []float64
	aspectAtLastMaximize float64
	maximizeCalls        int
	unmaximizeCalls      int
	applyCalls           []mygo.Rectangle
	onApply              func(r mygo.Rectangle)
	onMaximize           func()
	onUnmaximize         func()
	asyncResize          bool
	frameDuration        time.Duration
	pending              *mygo.Rectangle
}

func (f *fakeAspectWindow) Bounds() mygo.Rectangle { return f.bounds }
func (f *fakeAspectWindow) Size() (int, int)       { return f.bounds.Width, f.bounds.Height }
func (f *fakeAspectWindow) ContentSize() (int, int) {
	return max(0, f.bounds.Width-f.frameW), max(0, f.bounds.Height-f.frameH)
}
func (f *fakeAspectWindow) IsDestroyed() bool       { return f.destroyed }
func (f *fakeAspectWindow) IsFullScreen() bool      { return f.fullscreen }
func (f *fakeAspectWindow) IsMinimized() bool       { return f.minimized }
func (f *fakeAspectWindow) IsMaximized() bool       { return f.maximized }
func (f *fakeAspectWindow) SetMinimumSize(w, h int) { f.minW, f.minH = w, h }
func (f *fakeAspectWindow) SetAspectRatio(ratio float64) {
	f.currentAspect = ratio
	f.aspectHints = append(f.aspectHints, ratio)
	// Model macOS AppKit: installing a non-zero contentAspectRatio on a non-matching
	// maximized window invalidates NSWindow.isZoomed.
	if f.maximized && ratio > 0 {
		w, h := f.ContentSize()
		if h > 0 && math.Abs(float64(w)/float64(h)-ratio) > 0.02 {
			f.maximized = false
		}
	}
}
func (f *fakeAspectWindow) Maximize() {
	f.maximizeCalls++
	f.aspectAtLastMaximize = f.currentAspect
	if f.maximized {
		return
	}
	f.restoredBounds = f.bounds
	f.maximized = true
	if f.workArea.Width > 0 && f.workArea.Height > 0 {
		if f.currentAspect > 0 {
			// Model AppKit zoom: respecting contentAspectRatio if caller forgot to clear it.
			f.bounds = fitVideoBounds(f.workArea, f.workArea, f.frameW, f.frameH, 0, f.currentAspect, false)
		} else {
			f.bounds = f.workArea
		}
	}
	if f.onMaximize != nil {
		f.onMaximize()
	}
}
func (f *fakeAspectWindow) Unmaximize() {
	f.unmaximizeCalls++
	if !f.maximized {
		return
	}
	f.maximized = false
	if f.restoredBounds.Width > 0 && f.restoredBounds.Height > 0 {
		f.bounds = f.restoredBounds
	}
	if f.onUnmaximize != nil {
		f.onUnmaximize()
	}
}
func (f *fakeAspectWindow) LiveResize() (bool, bool)               { return f.live, f.liveKnown }
func (f *fakeAspectWindow) WorkArea(mygo.Rectangle) mygo.Rectangle { return f.workArea }
func (f *fakeAspectWindow) ApplyBounds(r mygo.Rectangle) {
	f.applyCalls = append(f.applyCalls, r)
	if f.asyncResize {
		cp := r
		f.pending = &cp
		return
	}
	f.bounds = r
	if f.onApply != nil {
		f.onApply(r)
	}
}

func (f *fakeAspectWindow) AnimateBounds(r mygo.Rectangle, duration time.Duration) {
	f.frameDuration = duration
	f.ApplyBounds(r)
}

func TestWindowResizeWithNativeAspectLock(t *testing.T) {
	t.Run("user drags the locked window through 50 Retina-rounded frames", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given a 16:9 video with the sidebar closed and a native aspect hint.
			mw, fw, snap := newAspectResizeTestWindow(t)
			mw.syncAspectLock()
			if len(fw.aspectHints) != 1 || fw.aspectHints[0] != 16.0/9 {
				t.Fatalf("native aspect hints = %v, want one 16:9 hint", fw.aspectHints)
			}
			fw.applyCalls = nil
			fw.live = true
			// When the OS reports rounded sizes and playback keeps publishing updates.
			for i := range 50 {
				fw.bounds.Width = 800 + 16*i
				fw.bounds.Height = 450 + 9*i + i%5 - 2
				mw.handleWindowResize(fw)
				snap = withDisplaySize(snap, 160001+i, 90000+i*9/16, 0)
				mw.snapSig.Set(snap)
				mw.syncAspectLock()
			}
			fw.live = false
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
			// Then BeePlayer never writes a frame or reinstalls the equivalent hint.
			if len(fw.applyCalls) != 0 || len(fw.aspectHints) != 1 {
				t.Fatalf("resize wrote %d frames and %d hints, want zero frames and one initial hint",
					len(fw.applyCalls), len(fw.aspectHints))
			}
		})
	})
}

func TestWindowResizeWithOpenSidebar(t *testing.T) {
	for _, tc := range []struct {
		name  string
		known bool
		noise int
		want  int
	}{
		{"user pauses mid-drag and gets one snap after releasing the window", true, 50, 1},
		{"user releases a window already within two pixels of the final fit", true, 2, 0},
		{"user on a compositor without live-resize state gets one snap after the resize stream goes idle", false, 50, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Given a playing window with a 360 DIP sidebar and an 800x450 video stage.
				mw, fw, _ := newAspectResizeTestWindow(t)
				mw.syncAspectLock()
				mw.PrepareSidebarOpen(360)
				mw.FinishSidebarTransition(true, true, 360)
				fw.applyCalls = nil
				fw.live, fw.liveKnown = true, tc.known
				fw.onApply = func(mygo.Rectangle) { mw.handleWindowResize(fw) }

				// When the user drags and the OS emits 50 frames before release.
				for i := range 50 {
					fw.bounds.Width = 1160 + 16*i
					fw.bounds.Height = 450 + 9*i - tc.noise
					mw.handleWindowResize(fw)
					time.Sleep(8 * time.Millisecond)
					synctest.Wait()
				}
				if tc.known {
					// Advance the virtual clock while the mouse is held still.
					time.Sleep(3 * resizeSettleDelay)
					synctest.Wait()
				}
				mw.aspect.mu.Lock()
				liveApplyCount := len(fw.applyCalls)
				fw.live = false
				mw.aspect.mu.Unlock()
				if liveApplyCount != 0 {
					t.Fatalf("live drag wrote %d corrective frames", liveApplyCount)
				}
				time.Sleep(2 * resizeSettleDelay)
				synctest.Wait()
				mw.aspect.mu.Lock()
				mw.aspect.mu.Unlock()
				// Then release settles once at the video aspect, or leaves rounding alone.
				wantH := 891
				if tc.want == 0 {
					wantH -= tc.noise
				}
				if len(fw.applyCalls) != tc.want || fw.bounds.Width != 1944 || fw.bounds.Height != wantH {
					t.Fatalf("settled to %+v with %d writes, want 1944x%d with %d writes",
						fw.bounds, len(fw.applyCalls), wantH, tc.want)
				}
				mw.handleWindowResize(fw)
				time.Sleep(2 * resizeSettleDelay)
				synctest.Wait()
				if len(fw.applyCalls) != tc.want {
					t.Fatal("a delayed resize notification applied another correction")
				}
			})
		})
	}
}

func TestWindowAspectChangesDuringPlayback(t *testing.T) {
	t.Run("user starts playback, changes aspect during a drag, then crops, opens and closes the sidebar", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given a playing clip inside a window with an arbitrary starting frame.
			mw, fw, snap := newAspectResizeTestWindow(t)
			fw.bounds.Height = 525
			mw.syncAspectLock()
			assertAspect := func(sidebarW int, ratio float64) {
				t.Helper()
				width, height := fw.ContentSize()
				if math.Abs(float64(width-sidebarW)-float64(height)*ratio) > max(1, ratio) {
					t.Fatalf("video stage = %dx%d, want aspect %v", width-sidebarW, height, ratio)
				}
			}
			assertAspect(0, 16.0/9)
			fw.applyCalls = nil
			if err := mw.cfg.Set(config.KeyResizeWindowTiming, config.ResizeWindowTimingAlways); err != nil {
				t.Fatal(err)
			}
			// When the display rotates before the user releases the resize edge.
			fw.live = true
			mw.snapSig.Set(withDisplaySize(snap, 1920, 1080, 90))
			mw.syncAspectLock()
			time.Sleep(3 * resizeSettleDelay)
			synctest.Wait()
			mw.aspect.mu.Lock()
			dragApplyCount := len(fw.applyCalls)
			dragHintCount := len(fw.aspectHints)
			fw.live = false
			mw.aspect.mu.Unlock()
			if dragApplyCount != 0 || dragHintCount != 1 {
				t.Fatal("rotation changed the window while the user held the resize edge")
			}
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
			mw.aspect.mu.Lock()
			mw.aspect.mu.Unlock()

			// Then the rotated and cropped output aspects fit and the sidebar preserves the video stage.
			assertAspect(0, 9.0/16)
			if len(fw.applyCalls) != 1 || len(fw.aspectHints) != 2 || fw.aspectHints[1] != 9.0/16 {
				t.Fatalf("rotation wrote %d frames and hints %v", len(fw.applyCalls), fw.aspectHints)
			}
			mw.snapSig.Set(withDisplaySize(snap, 1440, 1080, 0))
			mw.syncAspectLock()
			assertAspect(0, 4.0/3)
			mw.snapSig.Set(withDisplaySize(snap, 1080, 1080, 0))
			mw.syncAspectLock()
			assertAspect(0, 1)
			closed := fw.bounds
			fw.applyCalls = nil
			mw.PrepareSidebarOpen(360)
			mw.FinishSidebarTransition(true, false, 360)
			if fw.bounds != closed || len(fw.applyCalls) != 0 {
				t.Fatalf("opening sidebar resized window to %+v (writes=%v), want stationary %+v", fw.bounds, fw.applyCalls, closed)
			}
			mw.PrepareSidebarClose()
			mw.FinishSidebarTransition(false, false, 360)
			assertAspect(0, 1)
			if fw.bounds != closed || len(fw.applyCalls) != 0 || len(fw.aspectHints) != 6 || fw.aspectHints[4] != 0 || fw.aspectHints[5] != 1 {
				t.Fatalf("sidebar cycle changed frame %+v (writes=%v) or hints %v, want stationary %+v with square lock restored",
					fw.bounds, fw.applyCalls, fw.aspectHints, closed)
			}

			mw.PrepareSidebarOpen(360)
			mw.FinishSidebarTransition(true, false, 360)
			fw.live = true
			fw.applyCalls = nil
			fw.bounds.Width += 100
			mw.handleWindowResize(fw)
			mw.snapSig.Set(withDisplaySize(snap, 1920, 1080, 90))
			mw.syncAspectLock()
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
			mw.aspect.mu.Lock()
			expDragApplyCount := len(fw.applyCalls)
			fw.live = false
			mw.aspect.mu.Unlock()
			if expDragApplyCount != 0 {
				t.Fatal("rotation snapped the expanded window before release")
			}
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
			mw.aspect.mu.Lock()
			mw.aspect.mu.Unlock()
			assertAspect(360, 9.0/16)
			if len(fw.applyCalls) != 1 || fw.bounds.Height > fw.workArea.Height {
				t.Fatalf("expanded rotation ended at %+v with %d writes, want one frame within the display",
					fw.bounds, len(fw.applyCalls))
			}
		})
	})
}

func newAspectResizeTestWindow(t *testing.T) (*MainWindow, *fakeAspectWindow, player.Snapshot) {
	t.Helper()
	t.Setenv("GDK_BACKEND", "x11")
	mw, _, cfg, _ := newTestMainWindow(t)
	if err := cfg.Set(config.KeyResizeWindowTiming, config.ResizeWindowTimingNever); err != nil {
		t.Fatal(err)
	}
	mw.sidebars = nil // A fixed-width dock isolates the OS resize and its aspect correction.
	fw := &fakeAspectWindow{
		bounds:    mygo.Rectangle{Width: 800, Height: 450},
		workArea:  mygo.Rectangle{Width: 2400, Height: 1400},
		liveKnown: true,
	}
	mw.aspect.hostWin = fw
	snap := player.Snapshot{State: model.StatePlaying, VideoWidth: 1920, VideoHeight: 1080}
	mw.snapSig.Set(snap)
	return mw, fw, snap
}
func (f *fakeAspectWindow) FlushPendingResize() {
	if f.pending == nil {
		return
	}
	r := *f.pending
	f.pending = nil
	f.bounds = r
	if f.onApply != nil {
		f.onApply(r)
	}
}

func TestMainWindowTransitionCoordinatorCaseAAndCaseB(t *testing.T) {
	t.Run("user opens and closes a drawer inward without resizing the window", func(t *testing.T) {
		// Given a window with frame insets and plenty of room on the display.
		mw, _, _, _ := newTestMainWindow(t)
		original := mygo.Rectangle{X: 520, Y: 100, Width: 810, Height: 488}
		fw := &fakeAspectWindow{
			bounds:   original,
			workArea: mygo.Rectangle{Width: 1440, Height: 900},
			frameW:   10, frameH: 38,
		}
		mw.aspect.hostWin = fw

		// When the user opens the drawer, then it expands inward and never moves/resizes the OS window.
		open := mw.PrepareSidebarOpen(300)
		if open.PinnedVideoWidth != 0 || open.TargetSidebarWidth != 300 ||
			fw.bounds != original || len(fw.applyCalls) != 0 || fw.frameDuration != 0 {
			t.Fatalf("open frame=%+v plan=%+v writes=%v duration=%v", fw.bounds, open, fw.applyCalls, fw.frameDuration)
		}

		// When the user closes the drawer, then the OS window stays completely stationary.
		close := mw.PrepareSidebarClose()
		mw.FinishSidebarTransition(false, false, 300)
		if close.PinnedVideoWidth != 0 || fw.bounds != original || len(fw.applyCalls) != 0 || fw.frameDuration != 0 {
			t.Fatalf("close frame=%+v plan=%+v writes=%v duration=%v", fw.bounds, close, fw.applyCalls, fw.frameDuration)
		}
	})

	for _, fullscreen := range []bool{false, true} {
		t.Run(fmt.Sprintf("user toggles the drawer with 240 DIPs of extra display space (fullscreen=%t)", fullscreen), func(t *testing.T) {
			// Given a display with too little space to grow by the full panel width.
			mw, _, _, _ := newTestMainWindow(t)
			original := mygo.Rectangle{Y: 80, Width: 1000, Height: 540}
			fw := &fakeAspectWindow{
				bounds:     original,
				workArea:   mygo.Rectangle{Width: 1240, Height: 800},
				fullscreen: fullscreen,
			}
			mw.aspect.hostWin = fw

			// When the user opens and closes the drawer, then the window frame stays fixed.
			open := mw.PrepareSidebarOpen(300)
			close := mw.PrepareSidebarClose()
			mw.FinishSidebarTransition(false, false, 300)
			if open.PinnedVideoWidth != 0 || open.TargetSidebarWidth != 300 ||
				close.PinnedVideoWidth != 0 || fw.bounds != original || len(fw.applyCalls) != 0 {
				t.Fatalf("frame changed in split view: open=%+v close=%+v frame=%+v writes=%v", open, close, fw.bounds, fw.applyCalls)
			}
		})
	}
}

func TestPlaybackWindowCentersAndResizesOncePerVideo(t *testing.T) {
	w, frame, snap := newAspectResizeTestWindow(t)
	for key, value := range map[config.Key]any{
		config.KeyResizeWindowTiming:      config.ResizeWindowTimingAlways,
		config.KeyCenterWindowOnStart:     true,
		config.KeyResizeWindowOnceOnVideo: true,
	} {
		if err := w.cfg.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	snap.PlaybackGeneration = 1
	w.snapSig.Set(snap)
	w.syncAspectLock()
	first := frame.Bounds()
	if first.Width != 1800 || first.Height != 1013 ||
		first != centerPlaybackBounds(first, frame.workArea) {
		t.Fatalf("first video frame = %+v", first)
	}
	snap = withDisplaySize(snap, 1200, 960, 0)
	w.snapSig.Set(snap)
	w.syncAspectLock()
	if got := frame.Bounds(); got != first {
		t.Fatalf("size changed during the same video: %+v", got)
	}
	snap.PlaybackGeneration++
	w.snapSig.Set(snap)
	w.syncAspectLock()
	next := frame.Bounds()
	if next.Width != 1200 || next.Height != 960 || next != centerPlaybackBounds(next, frame.workArea) {
		t.Fatalf("next video frame = %+v", next)
	}
}

func TestHeaderDoubleClickMaximizesWithoutVideoAspectAndSidebarCloseNeverResizes(t *testing.T) {
	t.Run("double-clicking header maximizes to full work area and sidebar open/close never resizes", func(t *testing.T) {
		mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		_ = cfg.Set(config.KeyLockViewportToVideoSize, true)
		_ = cfg.Set(config.KeyResizeWindowTiming, config.ResizeWindowTimingOnlyWhenOpen)

		// 16:10 MacBook display (1728x1079) playing a 16:9 video in an 800x450 window.
		workArea := mygo.Rectangle{X: 0, Y: 25, Width: 1728, Height: 1079}
		initial := mygo.Rectangle{X: 200, Y: 180, Width: 800, Height: 450}
		fw := &fakeAspectWindow{
			bounds:    initial,
			workArea:  workArea,
			liveKnown: true,
		}
		fw.onMaximize = mw.onWindowMaximized
		fw.onUnmaximize = mw.onWindowUnmaximized
		mw.aspect.hostWin = fw
		mw.syncAspectLock()
		if fw.currentAspect != 16.0/9 {
			t.Fatalf("initial aspect lock = %v, want 16/9", fw.currentAspect)
		}
		preMaximized := fw.bounds
		fw.applyCalls = nil

		tt := ui.NewTester(mw.View, 800, 450)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78})

		headerBox, ok := tt.Find("Window Titlebar")
		if !ok {
			t.Fatal("Window Titlebar not found")
		}
		// Double-click empty header area -> clears video aspect lock BEFORE maximizing to full 1728x1079 work area.
		doubleClickPt := ui.Point{X: headerBox.X + headerBox.W/2, Y: headerBox.Y + headerBox.H/2}
		tt.ClickCount(doubleClickPt, 2)
		if fw.maximizeCalls != 1 || !fw.maximized {
			t.Fatalf("expected header double-click to maximize: calls=%d maximized=%v", fw.maximizeCalls, fw.maximized)
		}
		if fw.aspectAtLastMaximize != 0 {
			t.Fatalf("expected native aspect lock cleared before Maximize(), got %v", fw.aspectAtLastMaximize)
		}
		if fw.bounds != workArea {
			t.Fatalf("maximized bounds = %+v, want full workArea %+v (not video-aspect box)", fw.bounds, workArea)
		}
		tt.Resize(float32(workArea.Width), float32(workArea.Height))
		tt.Frame()

		// Subsequent playback ticks and video aspect changes (e.g. 9:16 portrait) must NOT resize or unmaximize.
		mw.syncAspectLock()
		mw.snapSig.Set(withDisplaySize(mw.snapSig.Peek(), 1080, 1920, 0))
		mw.syncAspectLock()
		if !fw.maximized || fw.bounds != workArea || fw.currentAspect != 0 || len(fw.applyCalls) != 0 {
			t.Fatalf("maximized window altered on playback sync: max=%v bounds=%+v aspect=%v writes=%v",
				fw.maximized, fw.bounds, fw.currentAspect, fw.applyCalls)
		}

		// Open and close sidebar while maximized: window MUST stay maximized at 1728x1079 with zero resizes,
		// and subsequent syncAspectLock ticks MUST NOT shrink it back to video aspect ratio.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Advance(450 * time.Millisecond)
		mw.syncAspectLock()
		if !fw.maximized || fw.bounds != workArea || fw.currentAspect != 0 || len(fw.applyCalls) != 0 {
			t.Fatalf("opening sidebar while maximized altered window: max=%v bounds=%+v aspect=%v writes=%v",
				fw.maximized, fw.bounds, fw.currentAspect, fw.applyCalls)
		}
		ctrl.HideAll()
		tt.Advance(450 * time.Millisecond)
		mw.syncAspectLock()
		mw.syncAspectLock()
		if !fw.maximized || fw.bounds != workArea || fw.currentAspect != 0 || len(fw.applyCalls) != 0 {
			t.Fatalf("closing sidebar while maximized altered window: max=%v bounds=%+v aspect=%v writes=%v",
				fw.maximized, fw.bounds, fw.currentAspect, fw.applyCalls)
		}

		// Double-clicking header again unmaximizes back to exact pre-maximized bounds without extra resizes.
		headerBox, _ = tt.Find("Window Titlebar")
		tt.ClickCount(ui.Point{X: headerBox.X + headerBox.W/2, Y: headerBox.Y + headerBox.H/2}, 2)
		if fw.unmaximizeCalls != 1 || fw.maximized || fw.bounds != preMaximized || len(fw.applyCalls) != 0 {
			t.Fatalf("second header double-click did not cleanly restore: unmax=%d max=%v bounds=%+v want=%+v writes=%v",
				fw.unmaximizeCalls, fw.maximized, fw.bounds, preMaximized, fw.applyCalls)
		}
		if fw.currentAspect == 0 {
			t.Fatal("expected native aspect hint restored for future manual drags after unmaximizing")
		}
	})

	t.Run("closing sidebar on a non-16:9 windowed frame or with pending settle timer never resizes window", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			mw, fw, snap := newAspectResizeTestWindow(t)
			// Window is 1280x600 (not 16:9) with sidebar open before video started (resizedForVideo=false).
			custom := mygo.Rectangle{X: 100, Y: 100, Width: 1280, Height: 600}
			fw.bounds = custom
			mw.PrepareSidebarOpen(460)
			mw.FinishSidebarTransition(true, false, 460)
			mw.snapSig.Set(snap)
			mw.syncAspectLock()
			fw.bounds = custom
			fw.applyCalls = nil

			// Simulate a pending drag settle timer when user closes the sidebar.
			mw.aspect.resizePending = true
			mw.queueResizeSettle(fw)
			mw.PrepareSidebarClose()
			mw.FinishSidebarTransition(false, false, 460)
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
			mw.syncAspectLock()

			if fw.bounds != custom || len(fw.applyCalls) != 0 {
				t.Fatalf("closing sidebar resized window: bounds=%+v want=%+v writes=%v", fw.bounds, custom, fw.applyCalls)
			}
		})
	})
}

func TestPrepareSidebarOpenWidensNarrowWindowToMinimumWidth(t *testing.T) {
	t.Run("narrow portrait window widens just enough for SidebarMinWidth + minVideoStageWidth", func(t *testing.T) {
		mw, fw, snap := newAspectResizeTestWindow(t)
		mw.snapSig.Set(withDisplaySize(snap, 1080, 1920, 0))
		fw.bounds = mygo.Rectangle{X: 400, Y: 100, Width: 414, Height: 736}
		fw.workArea = mygo.Rectangle{X: 0, Y: 25, Width: 1512, Height: 957}
		mw.syncAspectLock()
		fw.applyCalls = nil

		plan := mw.PrepareSidebarOpen(sidebar.SidebarDefaultWidth)
		wantWidth := int(sidebar.SidebarMinWidth) + minVideoStageWidth
		if plan.TargetSidebarWidth != sidebar.SidebarMinWidth {
			t.Fatalf("TargetSidebarWidth = %v, want %v", plan.TargetSidebarWidth, sidebar.SidebarMinWidth)
		}
		if fw.bounds.Width != wantWidth || fw.bounds.Height != 736 || fw.bounds.X != 400 || fw.bounds.Y != 100 {
			t.Fatalf("widened bounds = %+v, want X=400 Y=100 W=%d H=736", fw.bounds, wantWidth)
		}
		if len(fw.applyCalls) != 1 {
			t.Fatalf("expected exactly 1 bounds write, got %d (%+v)", len(fw.applyCalls), fw.applyCalls)
		}
		if fw.currentAspect != 0 {
			t.Fatalf("expected native aspect lock cleared when sidebar open, got %v", fw.currentAspect)
		}
		if fw.minW != wantWidth {
			t.Fatalf("minW = %d, want %d", fw.minW, wantWidth)
		}
	})

	t.Run("narrow window near right screen edge shifts left to stay inside work area", func(t *testing.T) {
		mw, _, _, _ := newTestMainWindow(t)
		fw := &fakeAspectWindow{
			bounds:    mygo.Rectangle{X: 1000, Y: 120, Width: 500, Height: 420},
			workArea:  mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875},
			liveKnown: true,
		}
		mw.aspect.hostWin = fw

		plan := mw.PrepareSidebarOpen(sidebar.SidebarDefaultWidth)
		wantWidth := int(sidebar.SidebarMinWidth) + minVideoStageWidth
		wantX := 1440 - wantWidth
		if plan.TargetSidebarWidth != sidebar.SidebarMinWidth {
			t.Fatalf("TargetSidebarWidth = %v, want %v", plan.TargetSidebarWidth, sidebar.SidebarMinWidth)
		}
		if fw.bounds.X != wantX || fw.bounds.Width != wantWidth {
			t.Fatalf("clamped bounds = %+v, want X=%d W=%d", fw.bounds, wantX, wantWidth)
		}
	})

	t.Run("narrow window with frame insets accounts for frameW", func(t *testing.T) {
		mw, _, _, _ := newTestMainWindow(t)
		fw := &fakeAspectWindow{
			bounds:    mygo.Rectangle{X: 100, Y: 80, Width: 600, Height: 450},
			workArea:  mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
			frameW:    16,
			frameH:    38,
			liveKnown: true,
		}
		mw.aspect.hostWin = fw

		plan := mw.PrepareSidebarOpen(sidebar.SidebarDefaultWidth)
		wantFrameW := int(sidebar.SidebarMinWidth) + minVideoStageWidth + 16
		if plan.TargetSidebarWidth != sidebar.SidebarMinWidth || fw.bounds.Width != wantFrameW {
			t.Fatalf("plan=%+v bounds=%+v, want target=%v width=%d", plan, fw.bounds, sidebar.SidebarMinWidth, wantFrameW)
		}
	})

	t.Run("ultra-narrow display clamps to workArea without overflowing", func(t *testing.T) {
		mw, _, _, _ := newTestMainWindow(t)
		fw := &fakeAspectWindow{
			bounds:    mygo.Rectangle{X: 40, Y: 40, Width: 400, Height: 400},
			workArea:  mygo.Rectangle{X: 0, Y: 0, Width: 540, Height: 600},
			liveKnown: true,
		}
		mw.aspect.hostWin = fw

		plan := mw.PrepareSidebarOpen(sidebar.SidebarDefaultWidth)
		if fw.bounds.X != 0 || fw.bounds.Width != 540 {
			t.Fatalf("bounds = %+v, want X=0 W=540", fw.bounds)
		}
		if plan.TargetSidebarWidth != 300 {
			t.Fatalf("TargetSidebarWidth = %v, want 300 (540-240)", plan.TargetSidebarWidth)
		}
	})

	t.Run("fullscreen or maximized narrow window degrades gracefully without resizing", func(t *testing.T) {
		for _, maximized := range []bool{false, true} {
			mw, _, _, _ := newTestMainWindow(t)
			orig := mygo.Rectangle{X: 0, Y: 0, Width: 500, Height: 400}
			fw := &fakeAspectWindow{
				bounds:     orig,
				workArea:   mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
				fullscreen: !maximized,
				maximized:  maximized,
				liveKnown:  true,
			}
			mw.aspect.hostWin = fw

			plan := mw.PrepareSidebarOpen(sidebar.SidebarDefaultWidth)
			if plan.TargetSidebarWidth != 260 || fw.bounds != orig || len(fw.applyCalls) != 0 {
				t.Fatalf("maximized=%v: plan=%+v bounds=%+v writes=%v", maximized, plan, fw.bounds, fw.applyCalls)
			}
		}
	})
}
