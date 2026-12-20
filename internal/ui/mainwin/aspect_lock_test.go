package mainwin

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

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
			before:    mygo.Rectangle{X: 100, Y: 100, Width: 696, Height: 216},
			drag:      mygo.Rectangle{X: 100, Y: 100, Width: 656, Height: 216},
			want:      mygo.Rectangle{X: 100, Y: 100, Width: 656, Height: 198},
			preferred: 360,
		},
		{
			name:      "user drags the bottom edge while the sidebar is capped by the window width",
			before:    mygo.Rectangle{X: 100, Y: 100, Width: 656, Height: 198},
			drag:      mygo.Rectangle{X: 100, Y: 100, Width: 656, Height: 216},
			want:      mygo.Rectangle{X: 100, Y: 100, Width: 696, Height: 216},
			preferred: 360,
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
		{name: "user opens at the preferred width", preferred: 360, videoWidth: 800, workWidth: 1440, wantWidth: 360},
		{name: "user opens a wide sidebar next to a small video", preferred: 560, videoWidth: 320, workWidth: 1440, wantWidth: 391},
		{name: "user opens on a display that caps the sidebar width", preferred: 560, videoWidth: 800, workWidth: 1000, wantWidth: 550},
		{name: "user opens on a display barely wide enough for the video stage", preferred: 360, videoWidth: 320, workWidth: 440, wantWidth: 200},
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
	bounds      mygo.Rectangle
	workArea    mygo.Rectangle
	frameW      int
	frameH      int
	fullscreen  bool
	minimized   bool
	maximized   bool
	destroyed   bool
	live        bool
	liveKnown   bool
	minW, minH  int
	aspectHints []float64
	applyCalls  []mygo.Rectangle
	onApply     func(r mygo.Rectangle)
	asyncResize bool
	pending     *mygo.Rectangle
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
	f.aspectHints = append(f.aspectHints, ratio)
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
				if len(fw.applyCalls) != 0 {
					t.Fatalf("live drag wrote %d corrective frames", len(fw.applyCalls))
				}
				fw.live = false
				time.Sleep(2 * resizeSettleDelay)
				synctest.Wait()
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
			if len(fw.applyCalls) != 0 || len(fw.aspectHints) != 1 {
				t.Fatal("rotation changed the window while the user held the resize edge")
			}
			fw.live = false
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()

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
			mw.PrepareSidebarOpen(360)
			assertAspect(360, 1)
			mw.FinishSidebarClose()
			assertAspect(0, 1)
			if fw.bounds != closed || len(fw.aspectHints) != 6 || fw.aspectHints[4] != 0 || fw.aspectHints[5] != 1 {
				t.Fatalf("sidebar cycle restored frame %+v and hints %v, want %+v with the square lock restored",
					fw.bounds, fw.aspectHints, closed)
			}

			mw.PrepareSidebarOpen(360)
			fw.live = true
			fw.applyCalls = nil
			fw.bounds.Width += 100
			mw.handleWindowResize(fw)
			mw.snapSig.Set(withDisplaySize(snap, 1920, 1080, 90))
			mw.syncAspectLock()
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
			if len(fw.applyCalls) != 0 {
				t.Fatal("rotation snapped the expanded window before release")
			}
			fw.live = false
			time.Sleep(2 * resizeSettleDelay)
			synctest.Wait()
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
	t.Run("Case A expands before open and shrinks only on FinishSidebarClose", func(t *testing.T) {
		mw, _, _, _ := newTestMainWindow(t)
		fw := &fakeAspectWindow{
			bounds:   mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450},
			workArea: mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
		}
		mw.aspect.hostWin = fw

		plan := mw.PrepareSidebarOpen(360)
		if !plan.WindowExpanded || plan.TargetSidebarWidth != 360 || plan.PreOpenVideoWidth != 800 {
			t.Fatalf("PrepareSidebarOpen plan = %+v, want WindowExpanded=true Target=360 PreOpenVideo=800", plan)
		}
		if fw.bounds != (mygo.Rectangle{X: 120, Y: 100, Width: 1160, Height: 450}) {
			t.Fatalf("expanded bounds = %+v, want 1160x450 at (120,100)", fw.bounds)
		}

		// PrepareSidebarClose reports shrink needed WITHOUT shrinking window prematurely.
		if !mw.PrepareSidebarClose() {
			t.Fatal("expected PrepareSidebarClose to report true for Case A expanded window")
		}
		if fw.bounds.Width != 1160 {
			t.Fatalf("PrepareSidebarClose must NOT shrink window early: got width=%d", fw.bounds.Width)
		}

		// FinishSidebarClose restores original bounds after close animation completes.
		mw.FinishSidebarClose()
		if fw.bounds != (mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450}) {
			t.Fatalf("restored bounds = %+v, want 800x450 at (120,100)", fw.bounds)
		}
	})

	t.Run("Case B in fullscreen keeps window bounds untouched", func(t *testing.T) {
		mw, _, _, _ := newTestMainWindow(t)
		fw := &fakeAspectWindow{
			bounds:     mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
			workArea:   mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
			fullscreen: true,
		}
		mw.aspect.hostWin = fw

		plan := mw.PrepareSidebarOpen(360)
		if plan.WindowExpanded || plan.TargetSidebarWidth != 360 {
			t.Fatalf("fullscreen PrepareSidebarOpen plan = %+v, want WindowExpanded=false Target=360", plan)
		}
		if len(fw.applyCalls) != 0 {
			t.Fatalf("expected no window bounds change in fullscreen, got %+v", fw.applyCalls)
		}
		if mw.PrepareSidebarClose() {
			t.Fatal("expected PrepareSidebarClose=false in fullscreen")
		}
		mw.FinishSidebarClose()
		if len(fw.applyCalls) != 0 {
			t.Fatalf("expected no window bounds change on fullscreen close, got %+v", fw.applyCalls)
		}
	})

	t.Run("Case B on narrow display cannot preserve full pre-open width", func(t *testing.T) {
		mw, _, cfg, _ := newTestMainWindow(t)
		_ = cfg.Set(config.KeyLockViewportToVideoSize, false)
		fw := &fakeAspectWindow{
			bounds:   mygo.Rectangle{X: 0, Y: 80, Width: 1000, Height: 540},
			workArea: mygo.Rectangle{X: 0, Y: 0, Width: 1000, Height: 800},
		}
		mw.aspect.hostWin = fw

		plan := mw.PrepareSidebarOpen(360)
		if plan.WindowExpanded {
			t.Fatalf("expected WindowExpanded=false on full-width narrow display, got %+v", plan)
		}
		if mw.PrepareSidebarClose() {
			t.Fatal("expected PrepareSidebarClose=false when window bounds did not change")
		}
	})
}
