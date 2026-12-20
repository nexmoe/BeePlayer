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
	minW, minH  int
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
func (f *fakeAspectWindow) IsDestroyed() bool              { return f.destroyed }
func (f *fakeAspectWindow) IsFullScreen() bool             { return f.fullscreen }
func (f *fakeAspectWindow) IsMinimized() bool              { return f.minimized }
func (f *fakeAspectWindow) IsMaximized() bool              { return f.maximized }
func (f *fakeAspectWindow) SetMinimumSize(w, h int)        { f.minW, f.minH = w, h }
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
