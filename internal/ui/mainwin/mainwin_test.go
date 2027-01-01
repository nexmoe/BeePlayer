package mainwin

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

type stubSidebarHost struct {
	shown map[appuib.SidebarTab]bool
	rev   *ui.Signal[int]
	width *ui.Signal[float32]
}

func newStubSidebarHost() *stubSidebarHost {
	return &stubSidebarHost{
		shown: map[appuib.SidebarTab]bool{},
		rev:   ui.NewSignal(0),
		width: ui.NewSignal(float32(300)),
	}
}

func (h *stubSidebarHost) Show(tab appuib.SidebarTab) {
	h.shown[tab] = true
	h.rev.Set(h.rev.Peek() + 1)
}

func (h *stubSidebarHost) Toggle(tab appuib.SidebarTab) {
	h.shown[tab] = !h.shown[tab]
	h.rev.Set(h.rev.Peek() + 1)
}

func (h *stubSidebarHost) HideAll() {
	clear(h.shown)
	h.rev.Set(h.rev.Peek() + 1)
}

func (h *stubSidebarHost) IsShowing(tab appuib.SidebarTab) bool {
	return h.shown[tab]
}

func (h *stubSidebarHost) IsShowingTracked(tab appuib.SidebarTab) bool {
	_ = h.rev.Get()
	return h.IsShowing(tab)
}

func (h *stubSidebarHost) IsAnyShowing() bool {
	for _, v := range h.shown {
		if v {
			return true
		}
	}
	return false
}

func (h *stubSidebarHost) IsAnyShowingTracked() bool {
	_ = h.rev.Get()
	return h.IsAnyShowing()
}

func (h *stubSidebarHost) TrailingWidth() float32 {
	return h.width.Get()
}

func (h *stubSidebarHost) RenderLeading() {
	ui.Show(func() bool {
		_ = h.rev.Get()
		return h.IsShowing(appuib.SidebarPlaylist)
	}, func() {
		ui.Box().Label("Leading Sidebar").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(200), s.Height(s.Fill))
	})
}

func (h *stubSidebarHost) RenderTrailing() {
	ui.Show(func() bool {
		_ = h.rev.Get()
		return h.IsAnyShowing()
	}, func() {
		ui.Row().
			Label("Trailing Sidebar").
			Style(s.Dynamic(func() s.Attr {
				return s.Of(s.Width(h.width.Get()), s.Height(s.Fill), s.Shrink(0))
			})).
			Children(func() {
				var dragging bool
				var startX float32
				var startW float32
				ui.Box().
					Label("Resize Trailing Sidebar").
					Style(s.Of(s.Width(6), s.Height(s.Fill), s.Cursor(s.CursorResizeEW))).
					OnPointer(func(ev ui.PointerEvent) {
						switch ev.Kind {
						case ui.PointerPress:
							if ev.Button == 0 {
								dragging = true
								startX = ev.Window.X
								startW = h.width.Peek()
							}
						case ui.PointerMove:
							if dragging {
								next := max(float32(220), min(float32(520), startW-(ev.Window.X-startX)))
								h.width.Set(next)
							}
						case ui.PointerRelease, ui.PointerCancel:
							dragging = false
						}
					})
				ui.Box().
					Label("Sidebar Body").
					Style(s.Of(s.Grow(1), s.Height(s.Fill), s.Overflow(s.Scroll))).
					Children(func() {
						ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
							ui.Box().Label("Sidebar Top Item").Style(s.Of(s.Width(s.Fill), s.Height(40)))
							ui.Box().Style(s.Of(s.Width(s.Fill), s.Height(1200)))
						})
					})
			})
	})
}

func newTestMainWindow(t *testing.T) (*MainWindow, *player.Core, *config.Store, *stubSidebarHost) {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.Title = "DemoClip.mp4"
		snap.MediaTitle = "Demo Clip"
		snap.Position = 30
		snap.Duration = 120
		snap.Volume = 80
		snap.Speed = 1.0
		snap.VideoWidth = 1920
		snap.VideoHeight = 1080
	})
	sidebars := newStubSidebarHost()
	mw := New(core, cfg, sidebars, appuib.AppActions{})
	t.Cleanup(mw.Close)
	return mw, core, cfg, sidebars
}

func TestRemainingTimeToggleAndUnifiedCinemaOSC(t *testing.T) {
	mw, _, cfg, _ := newTestMainWindow(t)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// Always renders BeePlayer's single signature cinema bottom-scrim control bar
	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatalf("expected Bottom Playback Controls, texts=%v", tt.Texts())
	}
	if !tt.HasText("0:30") || !tt.HasText("2:00") {
		t.Fatalf("expected compact M:SS elapsed 0:30 and total 2:00, texts=%v", tt.Texts())
	}

	// Click right time label -> toggles remaining time (-1:30) and persists preference
	if err := tt.Click("Toggle Remaining Time"); err != nil {
		t.Fatalf("click remaining time: %v", err)
	}
	if !tt.HasText("-1:30") {
		t.Fatalf("expected remaining time -1:30, texts=%v", tt.Texts())
	}
	if !cfg.Bool(config.KeyShowRemainingTime) {
		t.Error("expected KeyShowRemainingTime persisted as true")
	}

	// Legacy oscPosition/compact/docked preferences do not switch away from our single cinema UI
	_ = cfg.Set(config.KeyOscPosition, config.OSCPositionTop)
	_ = cfg.Set(config.KeyCompactUI, true)
	_ = cfg.Set(config.KeyEdgeToEdgeVideo, false)
	tt.Frame()
	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatal("expected Bottom Playback Controls to remain active regardless of legacy layout prefs")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSeekPreviewIgnoresLegacySettings(t *testing.T) {
	mw, core, cfg, _ := newTestMainWindow(t)
	for key, value := range map[config.Key]any{
		config.KeyEnableThumbnailPreview:    false,
		config.KeyThumbnailShowChapterTitle: false,
		config.KeyThumbnailShowTimestamp:    false,
		config.KeyThumbnailWidth:            120,
		config.KeyShowChapterPos:            false,
		config.KeySliderShowHoverTime:       false,
	} {
		if err := cfg.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	core.Info.Update(func(snap *player.Snapshot) {
		snap.Position = 100
		snap.Chapters = []model.Chapter{
			{Title: "Opening", Time: 0},
			{Index: 1, Title: "Chapter two", Time: 60},
		}
	})
	thumb := model.Thumbnail{RealTime: 90, Width: 640, Height: 360, RGBA: make([]byte, 640*360*4)}
	core.Info.SetThumbnails([]model.Thumbnail{thumb}, 1)
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	slider, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("missing seek bar")
	}
	img := tt.Image()
	markerX := int(slider.X + slider.W/2)
	trackY := int(slider.Y + slider.H/2)
	if img.RGBAAt(markerX, trackY).R >= img.RGBAAt(markerX-6, trackY).R {
		t.Fatal("played portion of the seek bar did not show the chapter boundary")
	}
	tt.MoveTo(ui.Point{X: slider.X + slider.W*0.75, Y: slider.Y + slider.H/2})
	tt.Advance(250 * time.Millisecond)
	if state := mw.peekStateSig.Peek(); state.Thumbnail == nil || state.Thumbnail.Width != 640 {
		t.Fatal("seek bar did not select the Retina preview")
	}
	chapter, hasChapter := tt.Find("Chapter Preview Pill")
	frame, hasFrame := tt.Find("Thumbnail Preview Frame")
	timestamp, hasTimestamp := tt.Find("Time Preview Pill")
	if !hasChapter || !hasFrame || !hasTimestamp || !tt.HasText("Chapter two") || !tt.HasText("01:30") {
		t.Fatalf("incomplete seek preview: chapter=%t frame=%t time=%t, texts=%q",
			hasChapter, hasFrame, hasTimestamp, tt.Texts())
	}
	if frame.W != 320 || chapter.Y+chapter.H > frame.Y || frame.Y+frame.H > timestamp.Y {
		t.Fatalf("preview layout: chapter=%+v frame=%+v time=%+v", chapter, frame, timestamp)
	}
}

func TestSeekPreviewUpdatesWithStationaryPointer(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	core.Info.Update(func(snap *player.Snapshot) {
		snap.VideoWidth, snap.VideoHeight = 1080, 1920
	})
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	slider, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("missing seek bar")
	}
	tt.MoveTo(ui.Point{X: slider.X + slider.W/2, Y: slider.Y + slider.H/2})
	tt.Advance(250 * time.Millisecond)
	loading, ok := tt.Find("Thumbnail Preview Frame")
	if !ok || !tt.HasText("Loading preview…") || loading.W >= loading.H {
		t.Fatalf("expected a portrait loading preview, frame=%+v texts=%q", loading, tt.Texts())
	}

	core.Info.SetThumbnails(nil, 1)
	tt.Frame()
	if !tt.HasText("Preview unavailable") || !tt.HasText("01:00") {
		t.Fatalf("expected a terminal preview status and timestamp, texts=%q", tt.Texts())
	}

	core.Info.SetThumbnails([]model.Thumbnail{{RealTime: 60, Width: 9, Height: 16, RGBA: make([]byte, 9*16*4)}}, 1)
	tt.Frame()
	ready, ok := tt.Find("Thumbnail Preview Frame")
	if !ok || ready != loading || tt.HasText("Preview unavailable") || mw.peekStateSig.Peek().Thumbnail == nil {
		t.Fatalf("expected a frame update in place, loading=%+v ready=%+v texts=%q", loading, ready, tt.Texts())
	}

	core.Info.Update(func(snap *player.Snapshot) { snap.PlaybackGeneration++ })
	tt.Frame()
	if mw.peekStateSig.Peek().Visible {
		t.Fatal("expected changing the media generation to dismiss the preview")
	}
}

func TestCinemaBottomOSCVisualLayoutPopoversAndAutoHide(t *testing.T) {
	// Smart compact time formatting helpers (M:SS under 1h, H:MM:SS at 1h+)
	if got := FormatCinemaTime(4); got != "0:04" {
		t.Fatalf("FormatCinemaTime(4) = %q, want 0:04", got)
	}
	if got := FormatCinemaTime(3900); got != "1:05:00" {
		t.Fatalf("FormatCinemaTime(3900) = %q, want 1:05:00", got)
	}
	if got := FormatCinemaRightTime(4, 446, 1.0, false, false); got != "7:26" {
		t.Fatalf("FormatCinemaRightTime(dur) = %q, want 7:26", got)
	}
	if got := FormatCinemaRightTime(4, 446, 1.0, true, false); got != "-7:22" {
		t.Fatalf("FormatCinemaRightTime(rem) = %q, want -7:22", got)
	}
	if p, tot := FormatCinemaTimeDisplay(11, 44, 1.0, false, false); p != "0:11" || tot != "0:44" {
		t.Fatalf("FormatCinemaTimeDisplay(11, 44) = (%q, %q), want (0:11, 0:44)", p, tot)
	}
	if p, tot := FormatCinemaTimeDisplay(11, 44, 1.0, true, false); p != "-0:33" || tot != "0:44" {
		t.Fatalf("FormatCinemaTimeDisplay(11, 44, rem) = (%q, %q), want (-0:33, 0:44)", p, tot)
	}
	if p, tot := FormatCinemaTimeDisplay(3900, 7800, 1.0, false, false); p != "1:05:00" || tot != "2:10:00" {
		t.Fatalf("FormatCinemaTimeDisplay(3900, 7800) = (%q, %q), want (1:05:00, 2:10:00)", p, tot)
	}
	if p, tot := FormatCinemaTimeDisplay(65, 7800, 1.0, false, false); p != "0:01:05" || tot != "2:10:00" {
		t.Fatalf("FormatCinemaTimeDisplay(65, 7800) = (%q, %q), want (0:01:05, 2:10:00)", p, tot)
	}
	if got := FormatCinemaSpeed(1.0); got != "1.0x" {
		t.Fatalf("FormatCinemaSpeed(1.0) = %q, want 1.0x", got)
	}
	if got := FormatCinemaSpeed(1.25); got != "1.25x" {
		t.Fatalf("FormatCinemaSpeed(1.25) = %q, want 1.25x", got)
	}

	mw, core, cfg, sidebars := newTestMainWindow(t)
	_ = cfg.Set(config.KeyControlBarAutoHideTimeout, 0.4)
	core.Info.Update(func(snap *player.Snapshot) {
		snap.Position = 4
		snap.Duration = 446
		snap.Speed = 1.0
		snap.Aspect = ""
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Flush bottom scrim container spanning full width at window bottom
	barBox, ok := tt.Find("Bottom Playback Controls")
	if !ok {
		t.Fatal("Bottom Playback Controls not found")
	}
	if math.Abs(float64(barBox.X)) > 0.5 || math.Abs(float64(barBox.W-960)) > 1 || math.Abs(float64((barBox.Y+barBox.H)-540)) > 1 {
		t.Fatalf("expected flush full-width bottom scrim bar, got %+v", barBox)
	}

	// Row 2 playback time matches smart compact M:SS / M:SS format for <1h media
	if !tt.HasText("0:04") || !tt.HasText("7:26") {
		t.Fatalf("expected 0:04 and 7:26, texts=%v", tt.Texts())
	}
	if !tt.HasText("1.0x") {
		t.Fatalf("expected 1.0x in right group, texts=%v", tt.Texts())
	}
	if tt.HasText("画面比例") {
		t.Fatalf("expected no 画面比例 button in cinema bottom bar, texts=%v", tt.Texts())
	}

	// 2. Row 2 layout geometry: exact left-to-right ordering:
	//    Left:  Play/Pause -> Speaker -> Playback Time -> (Optional Chapter)
	//    Right: 1.0x Speed -> Subtitles (CC) -> Settings Gear -> Fullscreen -> Right Sidebar Toggle
	//    Top-right header: Screenshot -> Picture in Picture
	playBox, okP := tt.Find("Play or Pause")
	muteBox, okM := tt.Find("Toggle Mute")
	timeBox, okT := tt.Find("Toggle Remaining Time")
	speedBox, okS := tt.Find("Playback Speed")
	_, okA := tt.Find("Aspect Ratio")
	subBox, okSu := tt.Find("Subtitles")
	gearBox, okG := tt.Find("Quick Settings")
	shotBox, okShot := tt.Find("Screenshot")
	pipBox, okPiP := tt.Find("Picture in Picture")
	fsBox, okFS := tt.Find("Full Screen")
	sbToggleBox, okSB := tt.Find("Toggle Sidebar")
	if !okP || !okM || !okT || !okS || !okSu || !okG || !okShot || !okPiP || !okFS || !okSB {
		t.Fatalf("missing controls: play=%v mute=%v time=%v speed=%v sub=%v gear=%v shot=%v pip=%v fs=%v sidebar=%v",
			okP, okM, okT, okS, okSu, okG, okShot, okPiP, okFS, okSB)
	}
	if okA {
		t.Fatal("expected Aspect Ratio button removed from cinema bottom playback bar")
	}
	if shotBox.Y > 36 || pipBox.Y > 36 || shotBox.X >= pipBox.X {
		t.Fatalf("expected Screenshot -> Picture in Picture in top-right header, got shot=%+v pip=%+v", shotBox, pipBox)
	}
	if !(playBox.X < muteBox.X && muteBox.X < timeBox.X && timeBox.X < speedBox.X &&
		speedBox.X < subBox.X && subBox.X < gearBox.X && gearBox.X < fsBox.X && fsBox.X < sbToggleBox.X) {
		t.Fatalf("unexpected horizontal ordering in Row 2: play=%.1f mute=%.1f time=%.1f speed=%.1f sub=%.1f gear=%.1f fs=%.1f sb=%.1f",
			playBox.X, muteBox.X, timeBox.X, speedBox.X, subBox.X, gearBox.X, fsBox.X, sbToggleBox.X)
	}

	// Optional chapter pill hidden when there are no chapters, appears once chapters are populated.
	if _, found := tt.Find("Current Chapter"); found {
		t.Fatal("did not expect Current Chapter pill when media has no chapters")
	}
	core.Info.Update(func(snap *player.Snapshot) {
		snap.Chapters = []model.Chapter{
			{Index: 0, Title: "The trust ladder with agents", Time: 0},
			{Index: 1, Title: "Wrap up", Time: 300},
		}
		snap.CurrentChapterIndex = 0
	})
	tt.Frame()
	chBox, okCh := tt.Find("Current Chapter")
	if !okCh || !tt.HasText("The trust ladder with agents") {
		t.Fatalf("expected Current Chapter pill with title, ok=%v texts=%v", okCh, tt.Texts())
	}
	if !(timeBox.X < chBox.X && chBox.X < speedBox.X) {
		t.Fatalf("expected Current Chapter pill between time (%.1f) and speed (%.1f), got %.1f", timeBox.X, speedBox.X, chBox.X)
	}
	if err := tt.Click("Current Chapter"); err != nil {
		t.Fatalf("click Current Chapter: %v", err)
	}
	if !mw.chaptersPopoverOpen.Peek() || sidebars.IsShowing(appuib.SidebarChapters) {
		t.Fatalf("expected clicking Current Chapter to open Chapters Popover (not sidebar): pop=%v sb=%v",
			mw.chaptersPopoverOpen.Peek(), sidebars.IsShowing(appuib.SidebarChapters))
	}
	mw.chaptersPopoverOpen.Set(false)
	tt.Frame()

	// 3. Hover speaker opens volume popover with Volume slider
	tt.MoveTo(ui.Point{X: muteBox.X + muteBox.W/2, Y: muteBox.Y + muteBox.H/2})
	if !mw.volumePopoverOpen.Peek() {
		t.Fatal("expected volume popover open when hovering speaker icon")
	}
	if _, ok := tt.Find("Volume"); !ok {
		t.Fatal("expected Volume slider inside volume popover")
	}

	// 4. Speed popover shows header, tick scrubber, 9 presets, pauses auto-hide while open, and toggles closed
	if err := tt.Click("Playback Speed"); err != nil {
		t.Fatalf("click Playback Speed: %v", err)
	}
	if !mw.speedPopoverOpen.Peek() || mw.volumePopoverOpen.Peek() {
		t.Fatalf("expected speed popover open and volume popover closed, speed=%v vol=%v",
			mw.speedPopoverOpen.Peek(), mw.volumePopoverOpen.Peek())
	}
	if !tt.HasText("Speed") || !tt.HasText("0.5x – 3x") {
		t.Fatalf("expected speed popover header texts, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Playback Speed Scrubber"); !ok {
		t.Fatal("expected Playback Speed Scrubber inside speed popover")
	}
	for _, want := range []string{"0.5x", "0.75x", "1x", "1.25x", "1.5x", "1.75x", "2x", "2.5x", "3x"} {
		if !tt.HasText(want) {
			t.Fatalf("expected speed preset %q in popover, texts=%v", want, tt.Texts())
		}
	}
	// Move pointer to middle of video (off titlebar & bottom bar) and advance past auto-hide timeout -> must remain visible while popover is open
	tt.MoveTo(ui.Point{X: 480, Y: 200})
	tt.Advance(700 * time.Millisecond)
	if !mw.shouldShowFadeableControls() || !mw.controlsVisible.Peek() {
		t.Fatal("expected OSC to stay visible while speed popover is open")
	}
	if err := tt.Click("1.5x"); err != nil {
		t.Fatalf("click 1.5x preset: %v", err)
	}
	// Toggle speed popover closed via the Playback Speed anchor button
	if err := tt.Click("Playback Speed"); err != nil {
		t.Fatalf("toggle Playback Speed closed: %v", err)
	}
	if mw.speedPopoverOpen.Peek() {
		t.Fatal("expected speed popover closed after clicking Playback Speed toggle")
	}

	// 5. Right-group icons open Primary Subtitle popover submenu, Right Sidebar, and Fullscreen
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("click Subtitles: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePrimarySub {
		t.Fatalf("expected CC button to open Primary Subtitle submenu, open=%v page=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek())
	}
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("click Subtitles second time to close: %v", err)
	}
	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected second CC click to close subtitle popover")
	}

	if err := tt.Click("Toggle Sidebar"); err != nil {
		t.Fatalf("click Toggle Sidebar: %v", err)
	}
	if !sidebars.IsAnyShowing() {
		t.Fatal("expected Toggle Sidebar to open right sidebar")
	}
	if err := tt.Click("Toggle Sidebar"); err != nil {
		t.Fatalf("click Toggle Sidebar closed: %v", err)
	}
	if sidebars.IsAnyShowing() {
		t.Fatal("expected Toggle Sidebar second click to close right sidebar")
	}

	if err := tt.Click("Full Screen"); err != nil {
		t.Fatalf("click Full Screen: %v", err)
	}
	if !mw.isFullScreenSig.Peek() {
		t.Fatal("expected fullscreen toggled on")
	}
	mw.SetFullScreen(false)
	tt.Frame()

	// 7. Mouse idle over video area cleanly fades out controls once no popover/sidebar is open
	tt.MoveTo(ui.Point{X: 480, Y: 200})
	tt.Advance(700 * time.Millisecond)
	if mw.controlsVisible.Peek() {
		t.Fatal("expected controls to auto-hide after mouse idle")
	}

	if img := tt.Image(); img == nil {
		t.Fatal("expected non-nil rendered frame")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTitlebarAdaptsToPlatformAndFullscreen(t *testing.T) {
	macLayout := ComputeTitlebarLayout(ui.TitleBar{Height: 38, Left: 78, Right: 0, Bottom: 28}, false, "darwin")
	if macLayout.ShowMenuBtn || macLayout.PadLeft < 78 {
		t.Fatalf("macOS titlebar layout wrong: %+v", macLayout)
	}
	winLayout := ComputeTitlebarLayout(ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 32}, false, "windows")
	if !winLayout.ShowMenuBtn || winLayout.PadRight < 138 {
		t.Fatalf("Windows titlebar layout wrong: %+v", winLayout)
	}
	fsLayout := ComputeTitlebarLayout(ui.TitleBar{}, true, "darwin")
	if fsLayout.ShowTitle {
		t.Fatalf("expected ShowTitle=false in fullscreen: %+v", fsLayout)
	}

	// Test Windows/Linux menu button invokes actions.ShowAppContextMenu
	menuOpened := false
	mw, _, _, _ := newTestMainWindow(t)
	mw.goos = "linux"
	mw.actions.ShowAppContextMenu = func(*mygo.Window) { menuOpened = true }

	tt := ui.NewTester(mw.View, 800, 480)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 34, Right: 100, Bottom: 34})

	if err := tt.Click("App Menu"); err != nil {
		t.Fatalf("click App Menu on linux: %v", err)
	}
	if !menuOpened {
		t.Fatal("expected ShowAppContextMenu called on Linux")
	}

	// Pin button toggles always-on-top
	mw.SetOnTop(true)
	tt.Frame()
	if !mw.isOnTopSig.Peek() {
		t.Fatal("expected isOnTop=true")
	}
	if err := tt.Click("Float on Top"); err != nil {
		t.Fatalf("click Float on Top: %v", err)
	}
	if mw.isOnTopSig.Peek() {
		t.Fatal("expected isOnTop toggled back to false")
	}
}

func TestInteractiveCropPresetsDragAndExit(t *testing.T) {
	cs := defaultCropState(1920, 1080)
	if got := cs.MPVCropString(); got != "" {
		t.Fatalf("full frame should produce empty crop string, got %q", got)
	}

	cs43 := ApplyCropPreset(cs, "4:3")
	x, y, w, h := cs43.PixelRect()
	if h != 1080 || w != 1440 || x != 240 || y != 0 {
		t.Fatalf("4:3 on 1920x1080 expected 1440x1080+240+0, got %dx%d+%d+%d", w, h, x, y)
	}
	if got := cs43.MPVCropString(); got != "1440x1080+240+0" {
		t.Fatalf("unexpected MPVCropString: %q", got)
	}

	csScope := ApplyCropPreset(cs, "2.35:1")
	_, _, sw, sh := csScope.PixelRect()
	if sw != 1920 || sh >= 1080 || sh < 800 {
		t.Fatalf("2.35:1 on 1920x1080 expected ~1920x817, got %dx%d", sw, sh)
	}

	// Handle hit-testing & dragging
	box := ui.Rect{X: 100, Y: 100, W: 200, H: 100}
	if h := HitTestCropHandle(100, 100, box, 10); h != CropHandleTopLeft {
		t.Errorf("expected CropHandleTopLeft, got %v", h)
	}
	if h := HitTestCropHandle(200, 150, box, 10); h != CropHandleMove {
		t.Errorf("expected CropHandleMove, got %v", h)
	}
	dragged := DragCropState(cs43, CropHandleLeft, 0.1, 0)
	if dragged.X <= cs43.X || dragged.W >= cs43.W {
		t.Errorf("expected left drag to shrink width & increase X: %+v", dragged)
	}

	// Full UI flow through MainWindow
	mw, _, _, _ := newTestMainWindow(t)
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	mw.EnterInteractiveCrop()
	tt.Frame()
	if !mw.cropActiveSig.Peek() {
		t.Fatal("expected crop active")
	}
	if err := tt.Click("Crop 4:3"); err != nil {
		t.Fatalf("click Crop 4:3: %v", err)
	}
	if got := mw.cropStateSig.Peek().MPVCropString(); got != "1440x1080+240+0" {
		t.Fatalf("expected 4:3 crop string after preset click, got %q", got)
	}
	if err := tt.Click("Cancel Crop"); err != nil {
		t.Fatalf("click Cancel Crop: %v", err)
	}
	if mw.cropActiveSig.Peek() {
		t.Fatal("expected crop exited after Cancel")
	}
}

func TestControlsAutoFadeAndOSDAutoFade(t *testing.T) {
	mw, _, cfg, _ := newTestMainWindow(t)
	_ = cfg.Set(config.KeyControlBarAutoHideTimeout, 0.5)
	_ = cfg.Set(config.KeyOsdAutoHideTimeout, 0.4)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	mw.FadeInControls()
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected controls visible after FadeInControls")
	}

	// Advance past 0.5s auto-hide timeout
	tt.Advance(700 * time.Millisecond)
	if mw.controlsVisible.Peek() {
		t.Fatal("expected controls auto-hidden after timeout")
	}

	// Show OSD and verify auto-fade after 0.4s
	mw.ShowOSD(model.OSDMessage{Type: model.OSDSpeed, Text: "1.5"})
	tt.Frame()
	if !mw.osdVisibleSig.Peek() || !tt.HasText("Speed: 1.5x") {
		t.Fatalf("expected OSD visible with Speed: 1.5x, texts=%v", tt.Texts())
	}
	tt.Advance(600 * time.Millisecond)
	if mw.osdVisibleSig.Peek() {
		t.Fatal("expected OSD auto-hidden after timeout")
	}
}

func TestBlackoutDisplayTargetsMultiMonitor(t *testing.T) {
	displays := []mygo.Display{
		{ID: 1, Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1440}, Primary: true},
		{ID: 2, Bounds: mygo.Rectangle{X: 2560, Y: 0, Width: 1920, Height: 1080}},
		{ID: 3, Bounds: mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1080}},
	}
	targets := BlackoutDisplayTargets(displays, 1)
	if len(targets) != 2 || targets[0].ID != 2 || targets[1].ID != 3 {
		t.Fatalf("expected displays 2 & 3 blacked out, got %+v", targets)
	}
	if none := BlackoutDisplayTargets(displays[:1], 1); len(none) != 0 {
		t.Fatalf("single display should return no blackout targets, got %+v", none)
	}
}

func TestInputNormalizationScrollSensitivityAndDragDropSplit(t *testing.T) {
	// KeyEvent -> normalized mpv key strings
	cases := []struct {
		ev   ui.KeyEvent
		want string
	}{
		{ui.KeyEvent{Key: ui.KeySpace}, "SPACE"},
		{ui.KeyEvent{Key: ui.KeyRight}, "RIGHT"},
		{ui.KeyEvent{Key: ui.KeyF, Mods: ui.Super}, "Meta+f"},
		{ui.KeyEvent{Key: ui.KeyA, Mods: ui.Ctrl | ui.Shift}, "Ctrl+A"},
		{ui.KeyEvent{Key: ui.KeyEscape}, "ESC"},
	}
	for _, tc := range cases {
		if got := KeyEventToMPVKey(tc.ev); got != tc.want {
			t.Errorf("KeyEventToMPVKey(%+v): got %q, want %q", tc.ev, got, tc.want)
		}
	}

	// 4-level scroll sensitivity scaling
	d1 := ComputeScrollDelta(config.ScrollActionVolume, 40, 1)
	d2 := ComputeScrollDelta(config.ScrollActionVolume, 40, 2)
	d3 := ComputeScrollDelta(config.ScrollActionVolume, 40, 3)
	d4 := ComputeScrollDelta(config.ScrollActionVolume, 40, 4)
	if !(d1 < d2 && d2 < d3 && d3 < d4) || math.Abs(d3-5.0) > 0.001 {
		t.Fatalf("unexpected 4-level scroll sensitivity scaling: %v, %v, %v, %v", d1, d2, d3, d4)
	}

	// Subtitle vs media drag-and-drop split
	subs, media := SplitDroppedPaths([]string{
		"/movies/clip.mkv",
		"/movies/en.srt",
		"/movies/jp.ASS",
		"/movies/extra.vtt",
		"/movies/sub.sup",
		"https://example.com/stream.m3u8",
	})
	if len(subs) != 4 || len(media) != 2 {
		t.Fatalf("expected 4 subtitles and 2 media paths, got subs=%v media=%v", subs, media)
	}

	// Verify keyboard forwarding + double-click fullscreen + pinch handler via Tester
	mw, core, cfg, _ := newTestMainWindow(t)
	_ = cfg.Set(config.KeyDoubleClickAction, config.MouseClickActionFullscreen)
	_ = cfg.Set(config.KeyPinchAction, config.PinchActionWindowSize)

	var seenKey string
	core.Input.PluginKey = func(k string) bool {
		seenKey = k
		return true
	}
	var pinchedScale float64
	core.Input.WindowScale = func(sc float64) { pinchedScale = sc }

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// Focus root and press Space
	tt.ClickAt(ui.Point{X: 100, Y: 100})
	tt.Key(0, ui.KeySpace)
	if seenKey != "SPACE" {
		t.Fatalf("expected SPACE forwarded to core.HandleKeyEvent, got %q", seenKey)
	}

	// Double-click empty video area -> toggles fullscreen
	tt.ClickCount(ui.Point{X: 100, Y: 100}, 2)
	if !mw.isFullScreenSig.Peek() {
		t.Fatal("expected double-click to enter fullscreen")
	}

	// Escape exits fullscreen
	tt.Key(0, ui.KeyEscape)
	if mw.isFullScreenSig.Peek() {
		t.Fatal("expected Escape to exit fullscreen")
	}

	// Pinch gesture forwards scale
	tt.Pinch(ui.Point{X: 300, Y: 200}, 1.25)
	if math.Abs(pinchedScale-1.25) > 0.01 {
		t.Fatalf("expected pinch scale 1.25, got %v", pinchedScale)
	}
}

func TestPluginOverlayHookAndRightSidebarToggles(t *testing.T) {
	mw, _, _, sidebars := newTestMainWindow(t)
	overlayRendered := false
	mw.actions.RenderPluginOverlay = func(_ *player.Core, _ *ui.Context) {
		overlayRendered = true
		ui.Text("Plugin HUD").Style(s.Position(s.Absolute), s.Top(60), s.Left(20))
	}

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	if !overlayRendered || !tt.HasText("Plugin HUD") {
		t.Fatal("expected RenderPluginOverlay hook rendered in Layer 2")
	}

	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("click Subtitles button: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePrimarySub {
		t.Fatalf("expected CC button to open Primary Subtitle popover submenu, open=%v page=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek())
	}
	if sidebars.IsAnyShowing() {
		t.Fatal("did not expect Subtitles button to open retired sidebar tab")
	}
	if err := tt.Click("Toggle Sidebar"); err != nil {
		t.Fatalf("click Toggle Sidebar button: %v", err)
	}
	if !sidebars.IsAnyShowing() {
		t.Fatal("expected Toggle Sidebar to open right sidebar")
	}
	if err := tt.Click("Toggle Sidebar"); err != nil {
		t.Fatalf("click Toggle Sidebar second click: %v", err)
	}
	if sidebars.IsAnyShowing() {
		t.Fatal("expected Toggle Sidebar to hide active sidebar")
	}
}

func TestInitialVideoBoundsTitlebarAndCinemaOSCLayout(t *testing.T) {
	// 1. ComputeInitialVideoBounds: clamps large 1080p video to <=75% of WorkArea, preserves 16:9, centers cleanly
	workArea := mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}
	rect, ok := ComputeInitialVideoBounds(1920, 1080, workArea, config.ResizeWindowOptionVideoSize10)
	if !ok {
		t.Fatal("expected valid initial video bounds")
	}
	if rect.Width > int(float64(workArea.Width)*0.75)+1 || rect.Height > int(float64(workArea.Height)*0.75)+1 {
		t.Fatalf("expected video bounds clamped to <=75%% of workArea, got %+v", rect)
	}
	aspect := float64(rect.Width) / float64(rect.Height)
	if math.Abs(aspect-(16.0/9.0)) > 0.02 {
		t.Fatalf("expected 16:9 aspect ratio preserved, got %.3f (%+v)", aspect, rect)
	}
	if rect.X != workArea.X+(workArea.Width-rect.Width)/2 || rect.Y != workArea.Y+(workArea.Height-rect.Height)/2 {
		t.Fatalf("expected bounds centered in workArea, got %+v", rect)
	}

	// 4:3 video preserves 4:3 ratio
	rect43, ok := ComputeInitialVideoBounds(800, 600, workArea, config.ResizeWindowOptionVideoSize10)
	if !ok || math.Abs(float64(rect43.Width)/float64(rect43.Height)-(4.0/3.0)) > 0.02 {
		t.Fatalf("expected 4:3 preserved, got %+v ok=%v", rect43, ok)
	}

	// 2. Titlebar metrics & middle truncation (clean dark-gradient left-aligned-title header)
	macTB := ComputeTitlebarLayout(ui.TitleBar{Height: 28, Left: 72}, false, "darwin")
	if macTB.Height != 36 || macTB.PadLeft < 84 {
		t.Fatalf("expected 36px macOS titlebar with >=84px left padding, got %+v", macTB)
	}
	if got := TruncateMiddle("very-long-demonstration-movie-file-name-2026.mkv", 24); !math.IsNaN(0) {
		if len([]rune(got)) != 24 || got[len(got)-4:] != ".mkv" {
			t.Fatalf("unexpected middle truncation: %q", got)
		}
	}

	mw, _, _, _ := newTestMainWindow(t)
	mw.goos = "darwin"
	tt := ui.NewTester(mw.View, 800, 450)
	t.Cleanup(tt.Close)

	// Pin button should be hidden when not pinned, not alwaysShowOnTopIcon, and titlebar not hovered
	if _, ok := tt.Find("Float on Top"); ok {
		t.Fatal("expected Float on Top icon hidden when not pinned and not hovered")
	}

	oscBox, ok := tt.Find("Bottom Playback Controls")
	if !ok {
		t.Fatal("Bottom Playback Controls not found")
	}
	if math.Abs(float64(oscBox.W-800)) > 1 {
		t.Fatalf("expected full-width Bottom Playback Controls width 800, got %.1f", oscBox.W)
	}

	for _, label := range []string{"Screenshot", "Picture in Picture"} {
		r, found := tt.Find(label)
		if !found {
			t.Fatalf("expected %q inside top-right window header", label)
		}
		if r.Y > 36 {
			t.Fatalf("expected %q in top titlebar, got %+v", label, r)
		}
	}

	for _, label := range []string{"Play or Pause", "Toggle Mute", "Toggle Remaining Time", "Playback Speed", "Subtitles", "Quick Settings", "Full Screen", "Toggle Sidebar"} {
		if _, found := tt.Find(label); !found {
			t.Fatalf("expected %q inside cinema bottom OSC", label)
		}
	}
	if _, found := tt.Find("Aspect Ratio"); found {
		t.Fatal("expected Aspect Ratio not present inside cinema bottom OSC")
	}
}

func TestUnifiedRightSidebarOnlyAndRightEdgeMediaDragOpensPlaylist(t *testing.T) {
	mw, _, _, sidebars := newTestMainWindow(t)
	tt := ui.NewTester(mw.View, 800, 450)
	t.Cleanup(tt.Close)

	// Show playlist tab: only Trailing Sidebar should ever render (never Leading Sidebar).
	sidebars.Show(appuib.SidebarPlaylist)
	tt.Frame()
	if _, ok := tt.Find("Leading Sidebar"); ok {
		t.Fatal("expected Leading Sidebar NOT to be rendered in unified right-sidebar layout")
	}
	if _, ok := tt.Find("Trailing Sidebar"); !ok {
		t.Fatal("expected Trailing Sidebar rendered when Playlist tab is active")
	}

	// Hide sidebar, then drag media files across the window toward the right edge -> opens right playlist panel.
	sidebars.HideAll()
	tt.Frame()
	if sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected playlist hidden before drag")
	}

	// First drag over left/center activates fileDragOverSig without prematurely opening playlist.
	tt.DragFiles(ui.Point{X: 200, Y: 220})
	tt.Frame()
	if sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected dragging over center video NOT to open right playlist prematurely")
	}

	// Dragging toward the right edge reveals the unified right-side playlist panel cleanly.
	tt.DragFiles(ui.Point{X: 760, Y: 220})
	tt.Frame()
	if !sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected dragging media files toward right edge to open right-side playlist panel")
	}
	if _, ok := tt.Find("Leading Sidebar"); ok {
		t.Fatal("expected no Leading Sidebar after right-edge drag reveal")
	}
	if _, ok := tt.Find("Trailing Sidebar"); !ok {
		t.Fatal("expected Trailing Sidebar visible after right-edge drag reveal")
	}
	tt.DragFilesOut()

	// Pure subtitle paths in offer.Files should NOT force-open playlist, whereas media paths do.
	sidebars.HideAll()
	tt.Frame()
	mw.openRightPlaylistForDrag([]string{"/movies/sub.srt", "/movies/jp.ass"})
	if sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected pure subtitle drag paths not to open playlist panel")
	}

	// Media data drag toward right edge opens the right-side playlist panel cleanly.
	mediaData, err := transfer.FileData("/movies/next_episode.mkv")
	if err != nil {
		t.Fatal(err)
	}
	tt.DragData(ui.Point{X: 200, Y: 220}, mediaData, transfer.Copy)
	tt.Frame()
	if sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected data drag over center video not to open right playlist prematurely")
	}
	tt.DragData(ui.Point{X: 760, Y: 220}, mediaData, transfer.Copy)
	tt.Frame()
	if !sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected media data drag toward right edge to open right-side playlist panel")
	}
	tt.DragDataOut()
}

func TestSideBySideSplitLayoutAndLiveSidebarDragResize(t *testing.T) {
	mw, _, cfg, sidebars := newTestMainWindow(t)
	_ = cfg.Set(config.KeyDoubleClickAction, config.MouseClickActionFullscreen)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Sidebar closed: Video Stage & Cinema Bottom OSC span full 960px width
	stageBox, ok := tt.Find("Video Stage")
	if !ok {
		t.Fatal("Video Stage not found")
	}
	if math.Abs(float64(stageBox.X)) > 0.5 || math.Abs(float64(stageBox.W-960)) > 1 {
		t.Fatalf("expected Video Stage full width 960 when sidebar closed, got %+v", stageBox)
	}
	oscBox, ok := tt.Find("Bottom Playback Controls")
	if !ok || math.Abs(float64(oscBox.W-960)) > 1 {
		t.Fatalf("expected Bottom Playback Controls width 960 when sidebar closed, got %+v ok=%v", oscBox, ok)
	}

	// 2. Open right sidebar (300px): Video Stage shrinks to 660px side-by-side with zero overlap
	sidebars.Show(appuib.SidebarPlaylist)
	tt.Frame()

	stageBox, ok = tt.Find("Video Stage")
	sideBox, okS := tt.Find("Trailing Sidebar")
	oscBox, okO := tt.Find("Bottom Playback Controls")
	playBox, okP := tt.Find("Play or Pause")
	if !ok || !okS || !okO || !okP {
		t.Fatalf("missing split layout nodes: stage=%v side=%v osc=%v play=%v", ok, okS, okO, okP)
	}
	if math.Abs(float64(stageBox.W-660)) > 1 || math.Abs(float64(sideBox.X-660)) > 1 || math.Abs(float64(sideBox.W-300)) > 1 {
		t.Fatalf("expected side-by-side 660 | 300 split, got stage=%+v side=%+v", stageBox, sideBox)
	}
	if oscBox.X+oscBox.W > sideBox.X+0.5 || math.Abs(float64(oscBox.W-660)) > 1 {
		t.Fatalf("expected Bottom Playback Controls scoped inside Video Stage (660px), got osc=%+v side=%+v", oscBox, sideBox)
	}
	sbToggleBox, okSBT := tt.Find("Toggle Sidebar")
	if !okSBT || sbToggleBox.X+sbToggleBox.W > sideBox.X+0.5 {
		t.Fatalf("expected right-most Toggle Sidebar button inside reduced 660px stage, got %+v ok=%v side=%+v", sbToggleBox, okSBT, sideBox)
	}
	if playBox.X < oscBox.X || playBox.X > oscBox.X+80 {
		t.Fatalf("expected Play/Pause anchored on left edge of OSC, got play=%+v osc=%+v", playBox, oscBox)
	}

	// 3. Dragging sidebar's left resize border smoothly widens sidebar to 400px & shrinks Video Stage to 560px
	handleBox, okH := tt.Find("Resize Trailing Sidebar")
	if !okH {
		t.Fatal("Resize Trailing Sidebar handle not found")
	}
	startPt := ui.Point{X: handleBox.X + handleBox.W/2, Y: 220}
	endPt := ui.Point{X: startPt.X - 100, Y: 220}
	tt.Drag(startPt, endPt)
	tt.Frame()

	stageBox, _ = tt.Find("Video Stage")
	sideBox, _ = tt.Find("Trailing Sidebar")
	oscBox, _ = tt.Find("Bottom Playback Controls")
	sbToggleBox, _ = tt.Find("Toggle Sidebar")
	if math.Abs(float64(sideBox.W-400)) > 2 || math.Abs(float64(stageBox.W-560)) > 2 {
		t.Fatalf("expected live drag-resize to 560 | 400 split, got stage=%+v side=%+v", stageBox, sideBox)
	}
	if math.Abs(float64(oscBox.W-560)) > 2 || sbToggleBox.X+sbToggleBox.W > sideBox.X+1 {
		t.Fatalf("expected OSC & right controls reflowed to 560px stage, got osc=%+v sbToggle=%+v", oscBox, sbToggleBox)
	}

	// 4. Double-clicking inside the docked right sidebar must NOT trigger video fullscreen
	bodyBox, okB := tt.Find("Sidebar Body")
	if !okB {
		t.Fatal("Sidebar Body not found")
	}
	tt.ClickCount(ui.Point{X: bodyBox.X + bodyBox.W/2, Y: bodyBox.Y + 120}, 2)
	if mw.isFullScreenSig.Peek() {
		t.Fatal("expected double-clicking inside right sidebar NOT to trigger video fullscreen")
	}

	// 5. Closing sidebar restores Video Stage & OSC back to full 960px width
	sidebars.HideAll()
	tt.Frame()
	stageBox, _ = tt.Find("Video Stage")
	oscBox, _ = tt.Find("Bottom Playback Controls")
	if math.Abs(float64(stageBox.W-960)) > 1 || math.Abs(float64(oscBox.W-960)) > 1 {
		t.Fatalf("expected full 960px restored after closing sidebar, got stage=%+v osc=%+v", stageBox, oscBox)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSidebarMouseWheelAndTrackpadScrollNotSwallowedByMainWindow(t *testing.T) {
	mw, _, cfg, sidebars := newTestMainWindow(t)
	_ = cfg.Set(config.KeyVerticalScrollAction, config.ScrollActionVolume)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	sidebars.Show(appuib.SidebarPlaylist)
	tt.Frame()

	bodyBox, ok := tt.Find("Sidebar Body")
	if !ok {
		t.Fatal("Sidebar Body not found")
	}
	topBefore, ok := tt.Find("Sidebar Top Item")
	if !ok {
		t.Fatal("Sidebar Top Item not found")
	}

	// 1. Trackpad scroll over the docked right sidebar must scroll the sidebar container directly
	sidebarPt := ui.Point{X: bodyBox.X + bodyBox.W/2, Y: bodyBox.Y + 120}
	tt.Wheel(sidebarPt, 0, 120, true, 0)
	tt.Frame()

	topAfterTrackpad, _ := tt.Find("Sidebar Top Item")
	if topAfterTrackpad.Y >= topBefore.Y-10 {
		t.Fatalf("expected trackpad scroll over sidebar to scroll content upward, beforeY=%.1f afterY=%.1f",
			topBefore.Y, topAfterTrackpad.Y)
	}

	// 2. Mouse wheel scroll (non-precise notch) over the docked right sidebar must also scroll smoothly
	tt.Wheel(sidebarPt, 0, 120, false, 0)
	tt.Advance(250 * time.Millisecond)

	topAfterWheel, _ := tt.Find("Sidebar Top Item")
	if topAfterWheel.Y >= topAfterTrackpad.Y-10 {
		t.Fatalf("expected mouse wheel scroll over sidebar to continue scrolling, prevY=%.1f afterY=%.1f",
			topAfterTrackpad.Y, topAfterWheel.Y)
	}

	// 3. Scrolling over the left Video Stage still works via stage.OnScroll without scrolling the sidebar
	stageBox, ok := tt.Find("Video Stage")
	if !ok {
		t.Fatal("Video Stage not found")
	}
	stagePt := ui.Point{X: stageBox.X + stageBox.W/2, Y: stageBox.Y + stageBox.H/2}
	tt.Wheel(stagePt, 0, 120, true, 0)
	tt.Frame()

	topAfterVideoScroll, _ := tt.Find("Sidebar Top Item")
	if math.Abs(float64(topAfterVideoScroll.Y-topAfterWheel.Y)) > 0.5 {
		t.Fatalf("expected scroll over Video Stage not to move sidebar scroll position, before=%.1f after=%.1f",
			topAfterWheel.Y, topAfterVideoScroll.Y)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

type stubSpeedMPVBackend struct {
	speeds []float64
	onSet  func(prop string, val any)
	closed chan struct{}
}

func (b *stubSpeedMPVBackend) Start() error                             { return nil }
func (b *stubSpeedMPVBackend) Get(string, mpv.Format) (any, error)      { return nil, nil }
func (b *stubSpeedMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *stubSpeedMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *stubSpeedMPVBackend) Command([]string, uint64, bool) error     { return nil }
func (b *stubSpeedMPVBackend) CommandString(string) error               { return nil }
func (b *stubSpeedMPVBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}
func (b *stubSpeedMPVBackend) Wake()                             {}
func (b *stubSpeedMPVBackend) AddHook(uint64, string, int) error { return nil }
func (b *stubSpeedMPVBackend) ContinueHook(uint64) error         { return nil }
func (b *stubSpeedMPVBackend) Close() {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
}
func (b *stubSpeedMPVBackend) Set(prop string, _ mpv.Format, val any) error {
	if prop == "speed" {
		if v, ok := val.(float64); ok {
			b.speeds = append(b.speeds, v)
		}
	}
	if b.onSet != nil {
		b.onSet(prop, val)
	}
	return nil
}

func TestCinemaPopoversMutualExclusionAndSpeedWheelScroll(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	_ = cfg.Set(config.KeyVerticalScrollAction, config.ScrollActionVolume)

	var core *player.Core
	backend := &stubSpeedMPVBackend{closed: make(chan struct{})}
	backend.onSet = func(prop string, val any) {
		if core == nil {
			return
		}
		switch prop {
		case "speed":
			if v, ok := val.(float64); ok {
				core.Info.Update(func(s *player.Snapshot) { s.Speed = v })
			}
		case "volume":
			if v, ok := val.(float64); ok {
				core.Info.Update(func(s *player.Snapshot) { s.Volume = v })
			}
		}
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core = player.NewCore(1, player.CoreDeps{Config: cfg, MPV: mpvCtrl})
	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.Title = "DemoClip.mp4"
		snap.Position = 30
		snap.Duration = 120
		snap.Volume = 80
		snap.Speed = 1.0
		snap.VideoWidth = 1920
		snap.VideoHeight = 1080
	})

	sidebars := newStubSidebarHost()
	mw := New(core, cfg, sidebars, appuib.AppActions{})
	t.Cleanup(mw.Close)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	assertOpenPopovers := func(wantVol, wantSpeed bool, step string) {
		t.Helper()
		gotVol := mw.volumePopoverOpen.Peek()
		gotSpeed := mw.speedPopoverOpen.Peek()
		if gotVol != wantVol || gotSpeed != wantSpeed {
			t.Fatalf("%s: popovers (vol=%v, speed=%v), want (%v, %v)",
				step, gotVol, gotSpeed, wantVol, wantSpeed)
		}
	}

	muteBox, okM := tt.Find("Toggle Mute")
	speedBox, okS := tt.Find("Playback Speed")
	if !okM || !okS {
		t.Fatalf("missing OSC controls: mute=%v speed=%v", okM, okS)
	}
	if _, okA := tt.Find("Aspect Ratio"); okA {
		t.Fatal("expected no Aspect Ratio button in cinema OSC bar")
	}

	// 1. Mutual exclusion between Volume and Speed popovers.
	tt.MoveTo(ui.Point{X: muteBox.X + muteBox.W/2, Y: muteBox.Y + muteBox.H/2})
	assertOpenPopovers(true, false, "hover speaker")

	if err := tt.Click("Playback Speed"); err != nil {
		t.Fatalf("click Playback Speed: %v", err)
	}
	assertOpenPopovers(false, true, "click speed closes volume")

	// Moving cursor across speaker while speed popover is open must not open volume popover.
	tt.MoveTo(ui.Point{X: muteBox.X + muteBox.W/2, Y: muteBox.Y + muteBox.H/2})
	assertOpenPopovers(false, true, "hover speaker while speed open")

	// 2. Scrolling over the open Speed Popover + click-to-reset 1x works end-to-end.
	menuRect, ok := tt.Find("Speed Menu")
	if !ok {
		t.Fatal("Speed Menu not found")
	}
	tt.Wheel(ui.Point{X: menuRect.X + 24, Y: menuRect.Y + 24}, 0, -40, false, 0)
	tt.Frame()
	if math.Abs(core.Info.Snapshot().Speed-1.05) > 1e-6 {
		t.Fatalf("expected wheel over Speed Menu to nudge speed to 1.05, got %v", core.Info.Snapshot().Speed)
	}
	if err := tt.Click("Reset Speed to 1x"); err != nil {
		t.Fatalf("click Reset Speed to 1x: %v", err)
	}
	tt.Frame()
	if math.Abs(core.Info.Snapshot().Speed-1.0) > 1e-6 {
		t.Fatalf("expected Reset Speed to 1x to restore 1.0, got %v", core.Info.Snapshot().Speed)
	}

	// Close Speed Popover and confirm zero idle animation ticks once settled.
	if err := tt.Click("Playback Speed"); err != nil {
		t.Fatalf("close Playback Speed: %v", err)
	}
	assertOpenPopovers(false, false, "toggle speed closed")
	tt.Advance(500 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after speed popover closes")
	}

	// 3. Trackpad/mouse-wheel scrolling directly over the 1.0x trigger button nudges speed cleanly
	// without leaking to video-stage volume scrolling.
	speedPt := ui.Point{X: speedBox.X + speedBox.W/2, Y: speedBox.Y + speedBox.H/2}
	volBefore := core.Info.Snapshot().Volume
	tt.Wheel(speedPt, 0, -10, true, 0)
	tt.Wheel(speedPt, 0, -10, true, 0)
	if math.Abs(core.Info.Snapshot().Speed-1.0) > 1e-6 {
		t.Fatalf("expected sub-threshold trackpad scroll over 1.0x button not to step yet, got %v", core.Info.Snapshot().Speed)
	}
	tt.Wheel(speedPt, 0, -10, true, 0)
	tt.Frame()
	if math.Abs(core.Info.Snapshot().Speed-1.05) > 1e-6 {
		t.Fatalf("expected accumulated trackpad scroll over 1.0x button to reach 1.05, got %v", core.Info.Snapshot().Speed)
	}
	tt.Wheel(speedPt, 0, 40, false, 0)
	tt.Frame()
	if math.Abs(core.Info.Snapshot().Speed-1.0) > 1e-6 {
		t.Fatalf("expected discrete wheel down over 1.0x button to return to 1.0, got %v", core.Info.Snapshot().Speed)
	}
	if math.Abs(core.Info.Snapshot().Volume-volBefore) > 1e-6 {
		t.Fatalf("expected scrolling over 1.0x button not to alter volume: before=%v after=%v",
			volBefore, core.Info.Snapshot().Volume)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	for _, ow := range tt.OwnedWrites() {
		if !strings.Contains(ow, "livetext_overlay.go") {
			t.Errorf("unexpected owned write: %s", ow)
		}
	}
}

func TestTitlebarTitleLeftAlignedWithPlatformWindowControlsAndSidebar(t *testing.T) {
	t.Run("macOS_left_traffic_lights_and_full_width_header_above_sidebar", func(t *testing.T) {
		mw, core, _, sidebars := newTestMainWindow(t)
		mw.goos = "darwin"
		core.Info.Update(func(snap *player.Snapshot) {
			snap.MediaTitle = "Interstellar.2014.4K.HDR.mkv"
		})

		tt := ui.NewTester(mw.View, 960, 540)
		t.Cleanup(tt.Close)
		// macOS traffic lights occupy x=[20, 78] on the left; right inset is 0.
		tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, Right: 0, Bottom: 26, ControlsLeft: 20})

		assertMacHeader := func(label string, sidebarOpen bool) {
			t.Helper()
			headerBox, okH := tt.Find("Window Titlebar")
			titleBox, okT := tt.Find("Window Title")
			stageBox, okS := tt.Find("Video Stage")
			if !okH || !okT || !okS {
				t.Fatalf("%s: missing header=%v title=%v stage=%v", label, okH, okT, okS)
			}
			// Header ALWAYS spans the full 960px window width even when sidebar is expanded.
			if math.Abs(float64(headerBox.X)) > 0.5 || math.Abs(float64(headerBox.Y)) > 0.5 || math.Abs(float64(headerBox.W-960)) > 1.0 {
				t.Fatalf("%s: expected full-width header (0,0,960), got %+v", label, headerBox)
			}
			if _, hasMenu := tt.Find("App Menu"); hasMenu {
				t.Fatalf("%s: did not expect App Menu button on macOS", label)
			}
			wantX := headerBox.X + 78 + titlebarEdgePad
			if math.Abs(float64(titleBox.X-wantX)) > 0.5 {
				t.Fatalf("%s: title not left-aligned past traffic lights: titleX=%.2f want=%.2f (header=%+v title=%+v)",
					label, titleBox.X, wantX, headerBox, titleBox)
			}
			maxTitleRight := headerBox.X + headerBox.W - titlebarEdgePad - titlebarTrailingWidth - titlebarItemGap + 0.5
			if titleBox.X+titleBox.W > maxTitleRight {
				t.Fatalf("%s: title intrudes into right action cluster: titleRight=%.2f maxRight=%.2f",
					label, titleBox.X+titleBox.W, maxTitleRight)
			}
			pipBox, okPIP := tt.Find("Picture in Picture")
			shotBox, okShot := tt.Find("Screenshot")
			if !okPIP || !okShot {
				t.Fatalf("%s: expected top-right Screenshot and Picture in Picture buttons: shot=%v pip=%v", label, okShot, okPIP)
			}
			// Top-right cluster stays anchored flush against the far top-right edge (960-12=948).
			if math.Abs(float64((pipBox.X+pipBox.W)-(960-titlebarEdgePad))) > 0.5 {
				t.Fatalf("%s: PiP button did not stay at far top-right: pip=%+v header=%+v", label, pipBox, headerBox)
			}
			if math.Abs(float64((shotBox.X+shotBox.W)-(pipBox.X-titlebarActionGap))) > 0.5 {
				t.Fatalf("%s: Screenshot button not directly left of PiP: shot=%+v pip=%+v", label, shotBox, pipBox)
			}
			if titleBox.X+titleBox.W > shotBox.X-titlebarItemGap+0.5 {
				t.Fatalf("%s: title overlaps Screenshot button: titleRight=%.2f shotX=%.2f", label, titleBox.X+titleBox.W, shotBox.X)
			}
			if pinBox, okPin := tt.Find("Float on Top"); okPin {
				if titleBox.X+titleBox.W > pinBox.X-titlebarItemGap+0.5 {
					t.Fatalf("%s: title overlaps pin button: titleRight=%.2f pinX=%.2f",
						label, titleBox.X+titleBox.W, pinBox.X)
				}
				if math.Abs(float64((pinBox.X+pinBox.W)-(shotBox.X-titlebarActionGap))) > 0.5 {
					t.Fatalf("%s: pin button not positioned left of Screenshot in trailing cluster: pin=%+v shot=%+v", label, pinBox, shotBox)
				}
			}
			if sidebarOpen {
				sideBox, okSide := tt.Find("Trailing Sidebar")
				if !okSide {
					t.Fatalf("%s: expected Trailing Sidebar visible", label)
				}
				if math.Abs(float64(stageBox.Y-headerBox.H)) > 0.5 || math.Abs(float64(sideBox.Y-headerBox.H)) > 0.5 {
					t.Fatalf("%s: expected Video Stage & Sidebar below docked header (y=%.1f), got stage=%+v side=%+v",
						label, headerBox.H, stageBox, sideBox)
				}
				if math.Abs(float64(stageBox.W-660)) > 1.0 || math.Abs(float64(sideBox.X-660)) > 1.0 {
					t.Fatalf("%s: expected 660|300 split below header, got stage=%+v side=%+v", label, stageBox, sideBox)
				}
			} else if math.Abs(float64(stageBox.Y)) > 0.5 || math.Abs(float64(stageBox.H-540)) > 1.0 {
				t.Fatalf("%s: expected edge-to-edge full-height Video Stage when sidebar closed, got %+v", label, stageBox)
			}
		}

		// 1. Sidebar closed, pin hidden -> left-aligned at x=90; title area stays window-draggable.
		assertMacHeader("macOS sidebar closed pin hidden", false)
		titleBeforePin, _ := tt.Find("Window Title")
		if !tt.DragRegionAt(ui.Point{X: titleBeforePin.X + 10, Y: titleBeforePin.Y + titleBeforePin.H/2}) {
			t.Fatal("expected left-aligned title text to remain part of the window drag region")
		}

		// 2. Toggling pin visible must not shift the title horizontally.
		mw.SetOnTop(true)
		tt.Frame()
		assertMacHeader("macOS sidebar closed pin visible", false)
		titleAfterPin, _ := tt.Find("Window Title")
		if math.Abs(float64(titleAfterPin.X-titleBeforePin.X)) > 0.5 || math.Abs(float64(titleAfterPin.W-titleBeforePin.W)) > 0.5 {
			t.Fatalf("toggling pin shifted title: before=%+v after=%+v", titleBeforePin, titleAfterPin)
		}

		// 3. Very long Latin and CJK filenames truncate cleanly without overlapping pin or traffic lights.
		for _, longTitle := range []string{
			"Very.Long.Cinematic.Demonstration.Movie.Title.2026.Remastered.2160p.HEVC.10bit.HDR10Plus.Atmos.mkv",
			"星际穿越.2014.4K.HDR.中英双字.蓝光原盘典藏完整版.导演剪辑版.杜比全景声.mkv",
		} {
			core.Info.Update(func(snap *player.Snapshot) { snap.MediaTitle = longTitle })
			tt.Frame()
			assertMacHeader("macOS long title", false)
		}

		// 4. Right sidebar open (300px): header spans full 960px ABOVE both panes, pin stays at far top-right (948),
		//    and docked header remains interactive even if bottom fadeable controls auto-hide.
		sidebars.Show(appuib.SidebarPlaylist)
		tt.Frame()
		assertMacHeader("macOS right sidebar open", true)

		mw.FadeOutControls()
		tt.Advance(300 * time.Millisecond)
		if err := tt.Click("Float on Top"); err != nil {
			t.Fatalf("expected docked header pin button to remain interactive while sidebar is open: %v", err)
		}
		if mw.isOnTopSig.Peek() {
			t.Fatal("expected clicking docked header pin button to toggle on-top off")
		}
		mw.SetOnTop(true)
		tt.Frame()

		// 5. Closing sidebar returns Video Stage back to full edge-to-edge height (Y=0, H=540).
		sidebars.HideAll()
		tt.Frame()
		assertMacHeader("macOS sidebar re-closed", false)

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned writes: %v", ow)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Errorf("static effects: %v", se)
		}
	})

	t.Run("Windows_right_caption_buttons_full_width_header_and_narrow", func(t *testing.T) {
		mw, core, _, sidebars := newTestMainWindow(t)
		mw.goos = "windows"
		mw.SetOnTop(true)
		core.Info.Update(func(snap *player.Snapshot) {
			snap.MediaTitle = "Very.Long.Windows.Playback.Window.Title.2026.4K.Remastered.HDR10.Atmos.Director.Cut.mkv"
		})

		tt := ui.NewTester(mw.View, 960, 540)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 0, Right: 138, Bottom: 38})

		assertWinGeometry := func(label string, winW float32, sidebarOpen bool) {
			t.Helper()
			headerBox, okH := tt.Find("Window Titlebar")
			menuBox, okM := tt.Find("App Menu")
			titleBox, okT := tt.Find("Window Title")
			pinBox, okP := tt.Find("Float on Top")
			shotBox, okS := tt.Find("Screenshot")
			pipBox, okPIP := tt.Find("Picture in Picture")
			if !okH || !okM || !okT || !okP || !okS || !okPIP {
				t.Fatalf("%s: missing nodes header=%v menu=%v title=%v pin=%v shot=%v pip=%v", label, okH, okM, okT, okP, okS, okPIP)
			}
			// Full-width header always spans [0, winW], keeping trailing cluster next to Windows caption buttons.
			if math.Abs(float64(headerBox.W-winW)) > 1.0 {
				t.Fatalf("%s: header width=%.1f want %.1f", label, headerBox.W, winW)
			}
			wantMenuX := headerBox.X + titlebarEdgePad
			if math.Abs(float64(menuBox.X-wantMenuX)) > 0.5 {
				t.Fatalf("%s: App Menu X=%.2f want %.2f", label, menuBox.X, wantMenuX)
			}
			wantTitleX := menuBox.X + menuBox.W + titlebarItemGap
			if math.Abs(float64(titleBox.X-wantTitleX)) > 0.5 {
				t.Fatalf("%s: title not left-aligned after App Menu: titleX=%.2f want %.2f", label, titleBox.X, wantTitleX)
			}
			wantClusterRight := winW - 138 - titlebarEdgePad
			if math.Abs(float64((pipBox.X+pipBox.W)-wantClusterRight)) > 0.5 {
				t.Fatalf("%s: PiP right=%.2f want %.2f (header=%+v pip=%+v)", label, pipBox.X+pipBox.W, wantClusterRight, headerBox, pipBox)
			}
			if shotBox.X+shotBox.W > pipBox.X+0.5 || pinBox.X+pinBox.W > shotBox.X+0.5 {
				t.Fatalf("%s: trailing cluster overlap: pin=%+v shot=%+v pip=%+v", label, pinBox, shotBox, pipBox)
			}
			if titleBox.X+titleBox.W > pinBox.X-titlebarItemGap+0.5 {
				t.Fatalf("%s: title overlaps pin button: titleRight=%.2f pinX=%.2f", label, titleBox.X+titleBox.W, pinBox.X)
			}
			if sidebarOpen {
				sideBox, okSide := tt.Find("Trailing Sidebar")
				if !okSide || math.Abs(float64(sideBox.Y-headerBox.H)) > 0.5 {
					t.Fatalf("%s: expected Trailing Sidebar below full-width header (y=%.1f), got ok=%v side=%+v",
						label, headerBox.H, okSide, sideBox)
				}
			}
		}

		// 1. Sidebar closed: title starts right after App Menu (x=48), pin & title clear 138px right buttons.
		assertWinGeometry("Windows sidebar closed", 960, false)

		// 2. Sidebar open (300px): header stays full 960px wide above sidebar, pin stays at far top-right (810).
		sidebars.Show(appuib.SidebarPlaylist)
		tt.Frame()
		assertWinGeometry("Windows right sidebar open", 960, true)

		// 3. Narrow minimum window (320px, sidebar closed): zero overlap between menu, title, pin, and caption buttons.
		sidebars.HideAll()
		tt.Resize(320, 480)
		tt.Frame()
		tt.Frame()
		assertWinGeometry("Windows narrow 320px", 320, false)

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned writes: %v", ow)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Errorf("static effects: %v", se)
		}
	})

	t.Run("Real_sidebar_below_full_width_header_during_transition_and_fullscreen", func(t *testing.T) {
		mw, core, cfg, ctrl := newRealSidebarTestMainWindow(t)
		_ = cfg.Set(config.KeyLockViewportToVideoSize, false)
		mw.goos = "windows"
		mw.SetOnTop(true)
		ctrl.SetTrailingWidth(sidebar.SidebarMinWidth)
		core.Info.Update(func(snap *player.Snapshot) {
			snap.MediaTitle = "Very.Long.Windows.Transition.Video.Title.2026.4K.HDR10.Atmos.mkv"
		})

		fw := &fakeAspectWindow{
			bounds:   mygo.Rectangle{Width: 960, Height: 540},
			workArea: mygo.Rectangle{Width: 960, Height: 540},
		}
		mw.aspect.hostWin = fw

		tt := ui.NewTester(mw.View, 960, 540)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 0, Right: 138, Bottom: 38})

		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()

		// Step through the sidebar open animation and assert on every single frame that
		// the header spans all 960px, pin stays fixed at far top-right (810), and the sidebar
		// tab bar sits cleanly below the header (y=38) without redundant right inset padding.
		for step := 0; step < 20; step++ {
			tt.Advance(16 * time.Millisecond)
			headerBox, okH := tt.Find("Window Titlebar")
			titleBox, okT := tt.Find("Window Title")
			pinBox, okP := tt.Find("Float on Top")
			pipBox, okPIP := tt.Find("Picture in Picture")
			if !okH || !okT || !okP || !okPIP {
				t.Fatalf("step %d: missing header=%v title=%v pin=%v pip=%v", step, okH, okT, okP, okPIP)
			}
			if math.Abs(float64(headerBox.W-960)) > 1.0 {
				t.Fatalf("step %d: header width=%.1f want full 960", step, headerBox.W)
			}
			if math.Abs(float64((pipBox.X+pipBox.W)-(960-138-titlebarEdgePad))) > 0.5 {
				t.Fatalf("step %d: trailing cluster drifted from far top-right: pip=%+v header=%+v", step, pipBox, headerBox)
			}
			if titleBox.X+titleBox.W > pinBox.X-titlebarItemGap+0.5 {
				t.Fatalf("step %d: title overlapped pin: title=%+v pin=%+v", step, titleBox, pinBox)
			}
			if tabBar, okTab := tt.Find("Sidebar Tab Bar"); okTab {
				if math.Abs(float64(tabBar.Y-headerBox.H)) > 0.5 {
					t.Fatalf("step %d: Sidebar Tab Bar Y=%.1f want %.1f below header", step, tabBar.Y, headerBox.H)
				}
			}
		}

		// Settled open: Sidebar Tab Bar sits directly below header (y=38, h=42) and spans full sidebar width.
		tabBar, okTab := tt.Find("Sidebar Tab Bar")
		stageBox, okStage := tt.Find("Video Stage")
		if !okTab || !okStage {
			t.Fatalf("missing settled tabBar=%v stage=%v", okTab, okStage)
		}
		if math.Abs(float64(tabBar.Y-38)) > 0.5 || math.Abs(float64(tabBar.H-42)) > 0.5 || math.Abs(float64(tabBar.W-(sidebar.SidebarMinWidth-1))) > 2.0 {
			t.Fatalf("settled Sidebar Tab Bar geometry wrong: %+v", tabBar)
		}
		if math.Abs(float64(stageBox.Y-38)) > 0.5 || math.Abs(float64(stageBox.H-502)) > 1.0 {
			t.Fatalf("settled Video Stage geometry below docked header wrong: %+v", stageBox)
		}

		// Entering fullscreen hides the header and reclaims full height (y=0, h=540) for both panes.
		mw.SetFullScreen(true)
		tt.Frame()
		stageFS, _ := tt.Find("Video Stage")
		tabFS, _ := tt.Find("Sidebar Tab Bar")
		if math.Abs(float64(stageFS.Y)) > 0.5 || math.Abs(float64(stageFS.H-540)) > 1.0 || math.Abs(float64(tabFS.Y)) > 0.5 {
			t.Fatalf("fullscreen with sidebar open did not reclaim top bar height: stage=%+v tabBar=%+v", stageFS, tabFS)
		}
		mw.SetFullScreen(false)
		tt.Frame()

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned writes: %v", ow)
		}
	})

	t.Run("Linux_left_right_split_and_tiling_wm_controls", func(t *testing.T) {
		cases := []struct {
			name  string
			tb    ui.TitleBar
			wantH float32
		}{
			{
				name:  "right_controls",
				tb:    ui.TitleBar{Height: 38, Left: 0, Right: 100, Bottom: 38},
				wantH: 38,
			},
			{
				name:  "left_controls_macos_style",
				tb:    ui.TitleBar{Height: 38, Left: 84, Right: 0, Bottom: 38},
				wantH: 38,
			},
			{
				name:  "split_controls_elementary_style",
				tb:    ui.TitleBar{Height: 38, Left: 36, Right: 72, Bottom: 38},
				wantH: 38,
			},
			{
				name:  "tiling_wm_no_buttons",
				tb:    ui.TitleBar{Height: 0, Left: 0, Right: 0, Bottom: 0},
				wantH: 36,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mw, core, _, sidebars := newTestMainWindow(t)
				mw.goos = "linux"
				mw.SetOnTop(true)
				core.Info.Update(func(snap *player.Snapshot) {
					snap.MediaTitle = "Long.Linux.Desktop.Episode.Title.S01E01.1080p.WEB-DL.x265.mkv"
				})

				tt := ui.NewTester(mw.View, 800, 480)
				t.Cleanup(tt.Close)
				tt.SetTitleBar(tc.tb)

				verifyLinux := func(tag string, sidebarOpen bool) {
					t.Helper()
					headerBox, okH := tt.Find("Window Titlebar")
					menuBox, okM := tt.Find("App Menu")
					titleBox, okT := tt.Find("Window Title")
					pinBox, okP := tt.Find("Float on Top")
					pipBox, okPIP := tt.Find("Picture in Picture")
					if !okH || !okM || !okT || !okP || !okPIP {
						t.Fatalf("%s: missing nodes header=%v menu=%v title=%v pin=%v pip=%v", tag, okH, okM, okT, okP, okPIP)
					}
					if math.Abs(float64(headerBox.W-800)) > 1.0 || math.Abs(float64(headerBox.H-tc.wantH)) > 0.5 {
						t.Fatalf("%s: header size=%.1fx%.1f want 800x%.1f", tag, headerBox.W, headerBox.H, tc.wantH)
					}
					wantMenuX := tc.tb.Left + titlebarEdgePad
					if math.Abs(float64(menuBox.X-wantMenuX)) > 0.5 {
						t.Fatalf("%s: App Menu X=%.2f want %.2f (must clear left buttons %.0f)", tag, menuBox.X, wantMenuX, tc.tb.Left)
					}
					wantTitleX := menuBox.X + menuBox.W + titlebarItemGap
					if math.Abs(float64(titleBox.X-wantTitleX)) > 0.5 {
						t.Fatalf("%s: Window Title X=%.2f want %.2f", tag, titleBox.X, wantTitleX)
					}
					wantClusterRight := 800 - tc.tb.Right - titlebarEdgePad
					if math.Abs(float64((pipBox.X+pipBox.W)-wantClusterRight)) > 0.5 {
						t.Fatalf("%s: PiP right=%.2f want %.2f (must clear right buttons %.0f)", tag, pipBox.X+pipBox.W, wantClusterRight, tc.tb.Right)
					}
					if titleBox.X+titleBox.W > pinBox.X-titlebarItemGap+0.5 {
						t.Fatalf("%s: Title overlaps Pin: titleRight=%.2f pinX=%.2f", tag, titleBox.X+titleBox.W, pinBox.X)
					}
					if sidebarOpen {
						if sideBox, okSide := tt.Find("Trailing Sidebar"); !okSide || math.Abs(float64(sideBox.Y-headerBox.H)) > 0.5 {
							t.Fatalf("%s: sidebar not below header: ok=%v side=%+v header=%+v", tag, okSide, sideBox, headerBox)
						}
					}
				}

				verifyLinux("sidebar closed", false)
				sidebars.Show(appuib.SidebarPlaylist)
				tt.Frame()
				verifyLinux("sidebar open", true)

				if u := tt.Untracked(); len(u) > 0 {
					t.Errorf("untracked reads: %v", u)
				}
				if ow := tt.OwnedWrites(); len(ow) > 0 {
					t.Errorf("owned writes: %v", ow)
				}
			})
		}
	})
}

func newRealSidebarTestMainWindow(t *testing.T) (*MainWindow, *player.Core, *config.Store, *sidebar.Controller) {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.Title = "DemoClip.mp4"
		snap.MediaTitle = "Demo Clip"
		snap.Position = 30
		snap.Duration = 120
		snap.Volume = 80
		snap.Speed = 1.0
		snap.VideoWidth = 1920
		snap.VideoHeight = 1080
	})
	ctrl := sidebar.New(core, cfg, nil, appuib.AppActions{})
	t.Cleanup(ctrl.Close)
	mw := New(core, cfg, ctrl, appuib.AppActions{})
	t.Cleanup(mw.Close)
	return mw, core, cfg, ctrl
}

func TestSidebarCaseAWindowExpandZeroVideoShrinkAndSmoothOpenClose(t *testing.T) {
	t.Run("user opens, closes, and reverses the drawer inward without resizing the OS window", func(t *testing.T) {
		// Given an 800 DIP window with plenty of room on the display and a 460 DIP drawer.
		mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		if err := cfg.Set(config.KeyEnableControlBarAutoHide, false); err != nil {
			t.Fatal(err)
		}
		const drawerW = sidebar.SidebarMinWidth
		ctrl.SetTrailingWidth(drawerW)
		original := mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450}
		fw := &fakeAspectWindow{
			bounds:    original,
			workArea:  mygo.Rectangle{Width: 1440, Height: 900},
			liveKnown: true,
		}
		mw.aspect.hostWin = fw
		tt := ui.NewTester(mw.View, 800, 450)
		t.Cleanup(tt.Close)

		checkContiguous := func(step string) (ui.Rect, ui.Rect) {
			t.Helper()
			stage, okStage := tt.Find("Video Stage")
			slot, okSlot := tt.Find("Sidebar Slot")
			if !okStage || !okSlot {
				t.Fatalf("%s: missing Video Stage (%v) or Sidebar Slot (%v)", step, okStage, okSlot)
			}
			if math.Abs(float64(stage.W+slot.W-800)) > 0.01 || math.Abs(float64(slot.X-(stage.X+stage.W))) > 0.01 {
				t.Fatalf("%s: split seam mismatch stage=%+v slot=%+v", step, stage, slot)
			}
			if slot.W > 0 {
				surface, ok := tt.Find("Trailing Sidebar Surface")
				snap := ctrl.TransitionSnapshot()
				if !ok || math.Abs(float64(surface.X-slot.X)) > 0.01 || surface.W != drawerW || snap.Opacity != 1 {
					t.Fatalf("%s: surface=%+v slot=%+v transition=%+v", step, surface, slot, snap)
				}
			}
			return stage, slot
		}

		// When the user opens the drawer, then it slides inward monotonically with zero OS window resize.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		prevSlotW := float32(0)
		var seenMidOpen bool
		for i := 0; i < 30; i++ {
			tt.Advance(16 * time.Millisecond)
			_, slot := checkContiguous("open")
			if slot.W < prevSlotW-0.5 {
				t.Fatalf("open step %d reversed slot width from %.2f to %.2f", i, prevSlotW, slot.W)
			}
			if slot.W > 10 && slot.W < drawerW-10 {
				seenMidOpen = true
			}
			prevSlotW = slot.W
		}
		if !seenMidOpen || math.Abs(float64(prevSlotW-drawerW)) > 0.5 || !ctrl.TransitionSnapshot().Settled {
			t.Fatalf("open did not glide smoothly to %.0f: mid=%v slotW=%.2f snap=%+v", drawerW, seenMidOpen, prevSlotW, ctrl.TransitionSnapshot())
		}
		if fw.bounds != original || len(fw.applyCalls) != 0 {
			t.Fatalf("open resized OS window: bounds=%+v writes=%v", fw.bounds, fw.applyCalls)
		}

		// When the user closes it, then it slides shut smoothly inside the stationary window and unmounts cleanly.
		ctrl.HideAll()
		tt.Frame()
		var seenMidClose bool
		for i := 0; i < 30; i++ {
			tt.Advance(16 * time.Millisecond)
			_, slot := checkContiguous("close")
			if slot.W > prevSlotW+0.5 {
				t.Fatalf("close step %d reversed slot width from %.2f to %.2f", i, prevSlotW, slot.W)
			}
			if slot.W > 10 && slot.W < drawerW-10 {
				seenMidClose = true
			}
			prevSlotW = slot.W
		}
		if !seenMidClose || prevSlotW != 0 {
			t.Fatalf("close did not glide smoothly to 0: mid=%v slotW=%.2f", seenMidClose, prevSlotW)
		}
		if _, mounted := tt.Find("Trailing Sidebar"); mounted {
			t.Fatal("closed sidebar is still mounted")
		}
		if fw.bounds != original || len(fw.applyCalls) != 0 || !ctrl.TransitionSnapshot().Settled || tt.Timers() != 0 {
			t.Fatalf("closed drawer did not go idle cleanly: bounds=%+v writes=%v timers=%d", fw.bounds, fw.applyCalls, tt.Timers())
		}

		// When the user reverses direction mid-close, then the spring redirects seamlessly back to drawerW without jumping.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Advance(400 * time.Millisecond)
		ctrl.HideAll()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		_, midClose := checkContiguous("mid-close")
		if midClose.W <= 0 || midClose.W >= drawerW {
			t.Fatalf("expected mid-close slot width in (0, %.0f), got %.2f", drawerW, midClose.W)
		}
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		_, afterReverse := checkContiguous("reverse")
		if math.Abs(float64(afterReverse.W-midClose.W)) > 25 {
			t.Fatalf("mid-close reversal jumped abruptly from %.2f to %.2f", midClose.W, afterReverse.W)
		}
		tt.Advance(450 * time.Millisecond)
		stage, slot := checkContiguous("reopened")
		if stage.W != 800-drawerW || slot.W != drawerW || !ctrl.TransitionSnapshot().Settled || tt.Timers() != 0 {
			t.Fatalf("reopened drawer did not settle cleanly: stage=%+v slot=%+v timers=%d", stage, slot, tt.Timers())
		}
		if tt.Animating() {
			t.Fatal("drawer left animation ticks after settling")
		}
		if fw.bounds != original || len(fw.applyCalls) != 0 {
			t.Fatalf("expected zero OS window resizes across full toggle cycle, got writes=%v", fw.applyCalls)
		}
		if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
			t.Fatalf("reactive layout: untracked=%v owned writes=%v", u, ow)
		}
	})
}

func TestSidebarFallsBackWhenWindowManagerDeclinesFrame(t *testing.T) {
	t.Run("drawer starts gliding immediately on frame 1 without waiting for a native window resize", func(t *testing.T) {
		// Given a tiled window manager that keeps the window fixed at 800x450.
		mw, _, _, ctrl := newRealSidebarTestMainWindow(t)
		const drawerW = sidebar.SidebarMinWidth
		ctrl.SetTrailingWidth(drawerW)
		fw := &fakeAspectWindow{
			bounds:      mygo.Rectangle{Width: 800, Height: 450},
			workArea:    mygo.Rectangle{Width: 1440, Height: 900},
			asyncResize: true,
		}
		mw.aspect.hostWin = fw
		tt := ui.NewTester(mw.View, 800, 450)
		t.Cleanup(tt.Close)

		// When the user opens the sidebar, it immediately animates inward with zero 450ms stall.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		tt.Advance(32 * time.Millisecond)
		mid, _ := tt.Find("Video Stage")
		if mid.W >= 800 || mid.W <= 800-drawerW {
			t.Fatalf("expected immediate inward animation after 32ms, got stage.W=%g", mid.W)
		}
		tt.Advance(400 * time.Millisecond)

		// Then the split settles at 340 | 460 and closes cleanly back to 800.
		stage, _ := tt.Find("Video Stage")
		slot, _ := tt.Find("Sidebar Slot")
		if stage.W != 800-drawerW || slot.X != stage.X+stage.W || slot.W != drawerW || !ctrl.TransitionSnapshot().Settled {
			t.Fatalf("settled split = %+v | %+v", stage, slot)
		}
		ctrl.HideAll()
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		stage, _ = tt.Find("Video Stage")
		if stage.W != 800 || fw.bounds.Width != 800 || len(fw.applyCalls) != 0 || !ctrl.TransitionSnapshot().Settled {
			t.Fatalf("close: stage=%+v bounds=%+v writes=%v", stage, fw.bounds, fw.applyCalls)
		}
	})
}

func TestSidebarCaseBNarrowAndFullscreenSmoothWidthTransition(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fullscreen bool
		winW, winH int
	}{
		{name: "user moves the divider in fullscreen", fullscreen: true, winW: 1440, winH: 900},
		{name: "user moves the divider when the display cannot fit the drawer", fullscreen: false, winW: 1000, winH: 540},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
			_ = cfg.Set(config.KeyLockViewportToVideoSize, false)
			fw := &fakeAspectWindow{
				bounds:     mygo.Rectangle{X: 0, Y: 0, Width: tc.winW, Height: tc.winH},
				workArea:   mygo.Rectangle{X: 0, Y: 0, Width: tc.winW, Height: tc.winH},
				fullscreen: tc.fullscreen,
			}
			mw.aspect.hostWin = fw

			tt := ui.NewTester(mw.View, float32(tc.winW), float32(tc.winH))
			t.Cleanup(tt.Close)

			const drawerW = sidebar.SidebarDefaultWidth
			// OPEN: Video Stage glides monotonically narrower from winW -> winW-drawerW with zero jump/reversal.
			ctrl.Show(appuib.SidebarPlaylist)
			tt.Frame()
			prevStageW := float32(tc.winW)
			var seenMidOpen bool
			for step := 0; step < 30; step++ {
				tt.Advance(16 * time.Millisecond)
				stage, ok := tt.Find("Video Stage")
				if !ok {
					t.Fatalf("open step %d: Video Stage missing", step)
				}
				if stage.W > prevStageW+0.5 {
					t.Fatalf("open step %d: Video Stage reversed/grew from %.2f to %.2f", step, prevStageW, stage.W)
				}
				prevStageW = stage.W
				snap := ctrl.TransitionSnapshot()
				slot, _ := tt.Find("Sidebar Slot")
				if math.Abs(float64(stage.W+slot.W-float32(tc.winW))) > 0.01 || slot.X != stage.X+stage.W {
					t.Fatalf("split has a gap: stage=%+v slot=%+v", stage, slot)
				}
				if snap.SlotWidth > 10 && snap.SlotWidth < drawerW-10 {
					surface, ok := tt.Find("Trailing Sidebar Surface")
					if !ok || surface.X != slot.X || surface.W != drawerW {
						t.Fatalf("drawer moved relative to the divider: slot=%+v surface=%+v", slot, surface)
					}
					seenMidOpen = true
				}
			}
			if !seenMidOpen {
				t.Fatalf("expected smooth mid-open width transition in Case B, snap=%+v", ctrl.TransitionSnapshot())
			}
			if math.Abs(float64(prevStageW-(float32(tc.winW)-drawerW))) > 1 {
				t.Fatalf("final open Video Stage width = %.2f, want %.0f", prevStageW, float32(tc.winW)-drawerW)
			}
			if tt.Animating() {
				t.Fatal("expected zero animation ticks after Case B open settled")
			}

			// CLOSE: Video Stage glides monotonically wider from winW-drawerW -> winW with zero jump/reversal.
			ctrl.HideAll()
			tt.Frame()
			var seenMidClose bool
			for step := 0; step < 26; step++ {
				tt.Advance(16 * time.Millisecond)
				stage, ok := tt.Find("Video Stage")
				if !ok {
					t.Fatalf("close step %d: Video Stage missing", step)
				}
				if stage.W < prevStageW-0.5 {
					t.Fatalf("close step %d: Video Stage reversed/shrank from %.2f to %.2f", step, prevStageW, stage.W)
				}
				prevStageW = stage.W
				snap := ctrl.TransitionSnapshot()
				slot, _ := tt.Find("Sidebar Slot")
				if math.Abs(float64(stage.W+slot.W-float32(tc.winW))) > 0.01 || slot.X != stage.X+stage.W {
					t.Fatalf("split has a gap: stage=%+v slot=%+v", stage, slot)
				}
				if snap.SlotWidth > 10 && snap.SlotWidth < drawerW-10 {
					surface, ok := tt.Find("Trailing Sidebar Surface")
					if !ok || surface.X != slot.X || surface.W != drawerW {
						t.Fatalf("drawer moved relative to the divider: slot=%+v surface=%+v", slot, surface)
					}
					seenMidClose = true
				}
			}
			if !seenMidClose {
				t.Fatalf("expected smooth mid-close width+opacity transition in Case B, snap=%+v", ctrl.TransitionSnapshot())
			}
			if math.Abs(float64(prevStageW-float32(tc.winW))) > 1 {
				t.Fatalf("final closed Video Stage width = %.2f, want %d", prevStageW, tc.winW)
			}
			if _, stillOpen := tt.Find("Trailing Sidebar"); stillOpen {
				t.Fatal("expected Trailing Sidebar unmounted after Case B close settled")
			}
			if tt.Animating() {
				t.Fatal("expected zero animation ticks after Case B close settled")
			}
			if len(fw.applyCalls) != 0 {
				t.Fatalf("expected no window bounds changes in %s, got %+v", tc.name, fw.applyCalls)
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("owned writes: %v", ow)
			}
		})
	}
}

func TestVideoElementNeverRemountsAcrossSidebarToggles(t *testing.T) {
	mw, core, _, ctrl := newRealSidebarTestMainWindow(t)
	vp := core.VideoPlayer()
	if vp == nil {
		t.Fatal("expected non-nil VideoPlayer from core")
	}

	var tt *ui.Tester
	fw := &fakeAspectWindow{
		bounds:   mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450},
		workArea: mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
		onApply: func(r mygo.Rectangle) {
			if tt != nil {
				tt.Resize(float32(r.Width), float32(r.Height))
			}
		},
	}
	mw.aspect.hostWin = fw

	tt = ui.NewTester(mw.View, 800, 450)
	t.Cleanup(tt.Close)

	initialStage := mw.videoStage
	if initialStage == (ui.Element{}) {
		t.Fatal("expected Video Stage element mounted")
	}

	// Verify Sidebar Slot is permanently mounted even when sidebar is closed.
	slotClosed, okSlot := tt.Find("Sidebar Slot")
	if !okSlot || slotClosed.W != 0 {
		t.Fatalf("expected permanently mounted Sidebar Slot with W=0 when closed, got %+v ok=%v", slotClosed, okSlot)
	}

	// Open -> close -> reopen: Video Stage & ui.Video keep identical tree identity (never remounted)
	// while the OS window stays completely stationary.
	ctrl.Show(appuib.SidebarPlaylist)
	tt.Advance(450 * time.Millisecond)
	ctrl.HideAll()
	tt.Advance(450 * time.Millisecond)
	ctrl.Show(appuib.SidebarPlaylist)
	tt.Advance(450 * time.Millisecond)

	if mw.videoStage != initialStage {
		t.Fatal("expected Video Stage element identity preserved across sidebar toggles (never remounted)")
	}
	if core.VideoPlayer() != vp {
		t.Fatal("expected VideoPlayer instance unchanged across sidebar toggles")
	}
	if _, ok := tt.Find("Sidebar Slot"); !ok {
		t.Fatal("expected Sidebar Slot permanently mounted after toggles")
	}
	if stage, ok := tt.Find("Video Stage"); !ok || math.Abs(float64(stage.W-(800-sidebar.SidebarDefaultWidth))) > 0.5 {
		t.Fatalf("expected Video Stage stably at %.0fpx (800-%.0f inward split) after toggles, got %+v ok=%v",
			800-sidebar.SidebarDefaultWidth, sidebar.SidebarDefaultWidth, stage, ok)
	}
	if len(fw.applyCalls) != 0 {
		t.Fatalf("expected zero OS window resizes across sidebar toggles, got %v", fw.applyCalls)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSidebarOpenOnNarrowWindowAndRecoveryWhenWidened(t *testing.T) {
	t.Run("opening sidebar on a narrow window widens to fit full SidebarMinWidth", func(t *testing.T) {
		mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		_ = cfg.Set(config.KeyLockViewportToVideoSize, true)

		var tt *ui.Tester
		fw := &fakeAspectWindow{
			bounds:    mygo.Rectangle{X: 200, Y: 80, Width: 414, Height: 736},
			workArea:  mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875},
			liveKnown: true,
			onApply: func(r mygo.Rectangle) {
				if tt != nil {
					tt.Resize(float32(r.Width), float32(r.Height))
				}
			},
		}
		mw.aspect.hostWin = fw

		tt = ui.NewTester(mw.View, 414, 736)
		t.Cleanup(tt.Close)

		ctrl.Show(appuib.SidebarTranscript)
		tt.Frame()
		tt.Advance(450 * time.Millisecond)

		wantWinW := int(sidebar.SidebarMinWidth) + minVideoStageWidth
		if fw.bounds.Width != wantWinW {
			t.Fatalf("window width = %d, want %d", fw.bounds.Width, wantWinW)
		}
		stage, okStage := tt.Find("Video Stage")
		slot, okSlot := tt.Find("Sidebar Slot")
		surface, okSurf := tt.Find("Trailing Sidebar Surface")
		if !okStage || !okSlot || !okSurf {
			t.Fatalf("missing layout elements: stage=%v slot=%v surface=%v", okStage, okSlot, okSurf)
		}
		if math.Abs(float64(slot.W-sidebar.SidebarMinWidth)) > 0.5 || math.Abs(float64(surface.W-sidebar.SidebarMinWidth)) > 0.5 {
			t.Fatalf("expected sidebar at full min width %.0f, got slot=%+v surface=%+v", sidebar.SidebarMinWidth, slot, surface)
		}
		if math.Abs(float64(stage.W-minVideoStageWidth)) > 0.5 {
			t.Fatalf("expected Video Stage width %d, got %+v", minVideoStageWidth, stage)
		}
		if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
			t.Fatalf("reactive hygiene: untracked=%v owned=%v", u, ow)
		}
	})

	t.Run("constrained sidebar on ultra-narrow display recovers to SidebarMinWidth when window widens", func(t *testing.T) {
		mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		_ = cfg.Set(config.KeyLockViewportToVideoSize, false)

		fw := &fakeAspectWindow{
			bounds:    mygo.Rectangle{X: 0, Y: 0, Width: 500, Height: 450},
			workArea:  mygo.Rectangle{X: 0, Y: 0, Width: 500, Height: 450},
			liveKnown: true,
		}
		mw.aspect.hostWin = fw

		tt := ui.NewTester(mw.View, 500, 450)
		t.Cleanup(tt.Close)

		// Open on 500px display -> degrades cleanly to 260px (500 - 240).
		ctrl.Show(appuib.SidebarTranscript)
		tt.Frame()
		tt.Advance(450 * time.Millisecond)

		slot, _ := tt.Find("Sidebar Slot")
		surface, _ := tt.Find("Trailing Sidebar Surface")
		if math.Abs(float64(slot.W-260)) > 0.5 || math.Abs(float64(surface.W-260)) > 0.5 {
			t.Fatalf("expected constrained sidebar at 260px, got slot=%+v surface=%+v", slot, surface)
		}
		if ctrl.TrailingWidth() != sidebar.SidebarMinWidth {
			t.Fatalf("expected stored preference preserved at %v, got %v", sidebar.SidebarMinWidth, ctrl.TrailingWidth())
		}

		// Window moves to a larger display and widens to 900px -> sidebar must immediately recover to 420px (not stay stuck at 260px).
		fw.workArea = mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
		fw.bounds.Width = 900
		tt.Resize(900, 450)
		tt.Frame()

		stage, _ := tt.Find("Video Stage")
		slot, _ = tt.Find("Sidebar Slot")
		surface, _ = tt.Find("Trailing Sidebar Surface")
		if math.Abs(float64(slot.W-sidebar.SidebarMinWidth)) > 0.5 || math.Abs(float64(surface.W-sidebar.SidebarMinWidth)) > 0.5 {
			t.Fatalf("sidebar stayed stuck narrow after widening window: slot=%+v surface=%+v", slot, surface)
		}
		if math.Abs(float64(stage.W-(900-sidebar.SidebarMinWidth))) > 0.5 {
			t.Fatalf("Video Stage width = %.2f, want %.0f", stage.W, 900-sidebar.SidebarMinWidth)
		}
		if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
			t.Fatalf("reactive hygiene: untracked=%v owned=%v", u, ow)
		}
	})

	t.Run("async window resize on narrow window settles at full SidebarMinWidth once WM delivers frame", func(t *testing.T) {
		mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		_ = cfg.Set(config.KeyLockViewportToVideoSize, false)

		var tt *ui.Tester
		fw := &fakeAspectWindow{
			bounds:      mygo.Rectangle{X: 100, Y: 100, Width: 500, Height: 450},
			workArea:    mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900},
			asyncResize: true,
			liveKnown:   true,
			onApply: func(r mygo.Rectangle) {
				if tt != nil {
					tt.Resize(float32(r.Width), float32(r.Height))
				}
			},
		}
		mw.aspect.hostWin = fw

		tt = ui.NewTester(mw.View, 500, 450)
		t.Cleanup(tt.Close)

		ctrl.Show(appuib.SidebarTranscript)
		tt.Frame()
		tt.Advance(32 * time.Millisecond)

		// WM delivers the requested 660px frame mid-animation.
		fw.FlushPendingResize()
		tt.Advance(450 * time.Millisecond)

		slot, _ := tt.Find("Sidebar Slot")
		surface, _ := tt.Find("Trailing Sidebar Surface")
		if math.Abs(float64(slot.W-sidebar.SidebarMinWidth)) > 0.5 || math.Abs(float64(surface.W-sidebar.SidebarMinWidth)) > 0.5 {
			t.Fatalf("expected async-widened sidebar to settle at %.0f, got slot=%+v surface=%+v", sidebar.SidebarMinWidth, slot, surface)
		}
		if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
			t.Fatalf("reactive hygiene: untracked=%v owned=%v", u, ow)
		}
	})
}

func TestControlsAutoHideWithOpenSidebarAndIdleMouseOnControls(t *testing.T) {
	mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
	if err := cfg.Set(config.KeyEnableControlBarAutoHide, true); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyControlBarAutoHideTimeout, 0.4); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(mw.View, 1100, 620)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Controls auto-hide on initial open even without prior pointer movement.
	if !mw.shouldShowFadeableControls() {
		t.Fatal("expected controls visible immediately on initial window mount")
	}
	tt.Advance(600 * time.Millisecond)
	if mw.shouldShowFadeableControls() || mw.controlsVisible.Peek() {
		t.Fatal("expected controls to auto-hide after idle timeout on initial mount")
	}

	// 2. Moving pointer over video reveals controls; opening sidebar does NOT pin controls open forever.
	tt.MoveTo(ui.Point{X: 300, Y: 300})
	tt.Frame()
	if !mw.shouldShowFadeableControls() {
		t.Fatal("expected pointer movement to reveal controls")
	}
	ctrl.Show(appuib.SidebarTranscript)
	tt.Advance(600 * time.Millisecond)
	if !ctrl.IsAnyShowing() {
		t.Fatal("expected sidebar still open")
	}
	if mw.shouldShowFadeableControls() || mw.controlsVisible.Peek() {
		t.Fatal("expected playback controls to auto-hide when mouse is idle even while sidebar is open")
	}

	// 3. Moving pointer onto the bottom playback control bar reveals controls, and leaving mouse
	// motionless over the bottom bar still auto-hides after timeout.
	tt.MoveTo(ui.Point{X: 300, Y: 300})
	tt.Frame()
	barRect, ok := tt.Find("Bottom Playback Controls")
	if !ok {
		t.Fatal("expected Bottom Playback Controls")
	}
	tt.MoveTo(ui.Point{X: barRect.X + barRect.W/2, Y: barRect.Y + barRect.H/2})
	tt.Frame()
	if !mw.shouldShowFadeableControls() {
		t.Fatal("expected controls visible while interacting with bottom bar")
	}
	tt.Advance(600 * time.Millisecond)
	if mw.shouldShowFadeableControls() || mw.controlsVisible.Peek() {
		t.Fatal("expected playback controls to auto-hide when mouse remains motionless over bottom bar")
	}

	// 4. Moving pointer again reveals controls; keeping a popover open pauses auto-hide until closed.
	tt.MoveTo(ui.Point{X: 280, Y: 280})
	tt.Frame()
	if !mw.shouldShowFadeableControls() {
		t.Fatal("expected controls to reappear on pointer movement")
	}
	mw.speedPopoverOpen.Set(true)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	if !mw.shouldShowFadeableControls() {
		t.Fatal("expected controls to stay visible while an OSC popover is open")
	}
	mw.speedPopoverOpen.Set(false)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	if mw.shouldShowFadeableControls() || mw.controlsVisible.Peek() {
		t.Fatal("expected controls to auto-hide after OSC popover closes and mouse stays idle")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestQuickSettingsGearPopoverMutualExclusionNavigationAndToggles(t *testing.T) {
	mw, core, cfg, ctrl := newRealSidebarTestMainWindow(t)
	_ = cfg.Set(config.KeyControlBarAutoHideTimeout, 0.35)
	mw.goos = "darwin"

	backend := &stubSpeedMPVBackend{}
	core.MPV = mpv.NewController(backend)

	var openedSettingsPages []string
	pipToggled := false
	loadExtCalled := false
	searchOnlineCalled := false
	mw.actions.OpenSettingsWindow = func(page string) {
		openedSettingsPages = append(openedSettingsPages, page)
	}
	mw.actions.TogglePIP = func(*player.Core) { pipToggled = true }
	mw.actions.LoadExternalSubDialog = func(*player.Core) { loadExtCalled = true }
	mw.actions.ShowOnlineSubChooser = func(*player.Core) { searchOnlineCalled = true }

	core.Info.Update(func(snap *player.Snapshot) {
		snap.Speed = 1.25
		snap.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio, Title: "English 5.1", Lang: "en"}}
		snap.AID = 1
		snap.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "Chinese", Lang: "zh"},
			{ID: 2, Type: model.TrackSub, Title: "English", Lang: "en"},
		}
		snap.SecondSubTracks = snap.SubTracks
		snap.SID = 1
		snap.SubVisible = true
		snap.SecondSID = 0
		snap.SecondSubVisible = false
		snap.HWDec = "auto"
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Click PiP button fires TogglePIP action.
	if err := tt.Click("Picture in Picture"); err != nil {
		t.Fatalf("click Picture in Picture: %v", err)
	}
	if !pipToggled {
		t.Fatal("expected Picture in Picture button to invoke TogglePIP")
	}

	// 2. Open Speed popover first, then click Quick Settings gear -> mutually exclusive!
	if err := tt.Click("Playback Speed"); err != nil {
		t.Fatalf("click Playback Speed: %v", err)
	}
	if !mw.speedPopoverOpen.Peek() {
		t.Fatal("expected Speed popover open")
	}
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("click Quick Settings: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.speedPopoverOpen.Peek() || mw.volumePopoverOpen.Peek() {
		t.Fatalf("expected only Quick Settings popover open: settings=%v speed=%v vol=%v",
			mw.settingsPopoverOpen.Peek(), mw.speedPopoverOpen.Peek(), mw.volumePopoverOpen.Peek())
	}

	// Verify all compact macOS Quick Settings Popover root rows & summaries,
	// and verify Always on Top / Picture in Picture / Playback Speed are NOT inside Quick Settings.
	for _, want := range []string{
		"Primary Subtitle", "Chinese", "Secondary Subtitle", "Off",
		"Video Settings", "Audio Track", "English 5.1",
		"Loop File", "Hardware Decoding", "Preferences…", "⌘,",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected Quick Settings Popover text %q, texts=%v", want, tt.Texts())
		}
	}
	popBox, okPop := tt.Find("Quick Settings Popover")
	if !okPop {
		t.Fatal("expected Quick Settings Popover mounted")
	}
	for _, info := range tt.AccessAll() {
		cx := info.Bounds.X + info.Bounds.W/2
		cy := info.Bounds.Y + info.Bounds.H/2
		inPop := cx >= popBox.X && cx <= popBox.X+popBox.W && cy >= popBox.Y && cy <= popBox.Y+popBox.H
		if !inPop {
			continue
		}
		for _, forbidden := range []string{"Always on Top", "Picture in Picture", "Playback Speed"} {
			if info.Name == forbidden {
				t.Fatalf("did not expect %q inside Quick Settings Popover (bounds=%+v, pop=%+v)", forbidden, info.Bounds, popBox)
			}
		}
	}

	// 2b. Drill down into Primary Subtitle submenu -> select track -> Off -> Back -> Secondary Subtitle.
	if err := tt.Click("Primary Subtitle"); err != nil {
		t.Fatalf("click Primary Subtitle: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePrimarySub {
		t.Fatalf("expected Primary Subtitle submenu active, got %v", mw.settingsPopoverPage.Peek())
	}
	if err := tt.Click("English"); err != nil {
		t.Fatalf("click English primary subtitle: %v", err)
	}
	if err := tt.Click("Off"); err != nil {
		t.Fatalf("click Off primary subtitle: %v", err)
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from Primary Subtitle: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
		t.Fatalf("expected Root after Back, got %v", mw.settingsPopoverPage.Peek())
	}
	if err := tt.Click("Secondary Subtitle"); err != nil {
		t.Fatalf("click Secondary Subtitle: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPageSecondarySub {
		t.Fatalf("expected Secondary Subtitle submenu active, got %v", mw.settingsPopoverPage.Peek())
	}
	if err := tt.Click("English"); err != nil {
		t.Fatalf("click English secondary subtitle: %v", err)
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from Secondary Subtitle: %v", err)
	}

	// 3. Keeps OSC visible while open (pauses auto-hide).
	tt.MoveTo(ui.Point{X: 480, Y: 180})
	tt.Advance(600 * time.Millisecond)
	if !mw.shouldShowFadeableControls() || !mw.controlsVisible.Peek() {
		t.Fatal("expected OSC to stay visible while Quick Settings Popover is open")
	}

	// 4. Inline toggle switches: Loop File, Hardware Decoding.
	if err := tt.Click("Loop File"); err != nil {
		t.Fatalf("click Loop File: %v", err)
	}
	if err := tt.Click("Hardware Decoding"); err != nil {
		t.Fatalf("click Hardware Decoding: %v", err)
	}

	// 5. Video Settings opens global Settings -> Video and closes the popover (never opens retired Video sidebar).
	if err := tt.Click("Video Settings"); err != nil {
		t.Fatalf("click Video Settings: %v", err)
	}
	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected Quick Settings Popover closed after clicking Video Settings")
	}
	if ctrl.IsAnyShowing() || ctrl.IsShowing(appuib.SidebarVideo) {
		t.Fatal("expected Video Settings NOT to open retired right Sidebar Video tab")
	}
	if len(openedSettingsPages) != 1 || openedSettingsPages[0] != "video" {
		t.Fatalf("expected OpenSettingsWindow(%q), got %v", "video", openedSettingsPages)
	}

	// Legacy video-panel command and SidebarVideo/SidebarLayout requests also route to Settings -> Video
	// and close any open popovers without opening a sidebar tab.
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("reopen Quick Settings before video-panel: %v", err)
	}
	if !core.HandleBindingCommand("video-panel") {
		t.Fatal("expected video-panel command handled")
	}
	if mw.settingsPopoverOpen.Peek() || ctrl.IsAnyShowing() {
		t.Fatalf("expected video-panel to close popover without opening sidebar: open=%v sb=%v",
			mw.settingsPopoverOpen.Peek(), ctrl.IsAnyShowing())
	}
	ctrl.Show(appuib.SidebarVideo)
	ctrl.Toggle(appuib.SidebarVideo)
	ctrl.Show(appuib.SidebarLayout)
	ctrl.Toggle(appuib.SidebarLayout)
	if ctrl.IsAnyShowing() {
		t.Fatal("expected legacy SidebarVideo/SidebarLayout requests not to open right sidebar")
	}
	if len(openedSettingsPages) != 6 {
		t.Fatalf("expected 6 OpenSettingsWindow(%q) calls total, got %v", "video", openedSettingsPages)
	}
	for i, page := range openedSettingsPages {
		if page != "video" {
			t.Fatalf("openedSettingsPages[%d] = %q, want %q", i, page, "video")
		}
	}

	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("reopen Quick Settings for Audio: %v", err)
	}
	if err := tt.Click("Audio Track"); err != nil {
		t.Fatalf("click Audio Track: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPageAudio || ctrl.IsAnyShowing() {
		t.Fatalf("expected Audio Track to drill into QuickSettingsPageAudio without opening sidebar: open=%v page=%v sb=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek(), ctrl.IsAnyShowing())
	}
	mw.closeSettingsPopover()
	tt.Frame()

	// 6. Clicking CC button opens Primary Subtitle directly; Load External & Search Online fire cleanly,
	// and reopening via Quick Settings resets back to Root level.
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("click CC button: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePrimarySub {
		t.Fatalf("expected CC button to open Primary Subtitle submenu, open=%v page=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek())
	}
	if err := tt.Click("Load External Subtitle…"); err != nil {
		t.Fatalf("click Load External Subtitle: %v", err)
	}
	if !loadExtCalled || mw.settingsPopoverOpen.Peek() {
		t.Fatalf("expected LoadExternalSubDialog fired and popover closed: called=%v open=%v", loadExtCalled, mw.settingsPopoverOpen.Peek())
	}
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("reopen CC for Search Online: %v", err)
	}
	if err := tt.Click("Search Online Subtitles…"); err != nil {
		t.Fatalf("click Search Online Subtitles: %v", err)
	}
	if !searchOnlineCalled || mw.settingsPopoverOpen.Peek() {
		t.Fatalf("expected ShowOnlineSubChooser fired and popover closed: called=%v open=%v", searchOnlineCalled, mw.settingsPopoverOpen.Peek())
	}
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("reopen Quick Settings after CC close: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
		t.Fatalf("expected Quick Settings to reset to Root after close, got %v", mw.settingsPopoverPage.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 7. Esc closes open popover without exiting fullscreen.
	mw.SetFullScreen(true)
	tt.Frame()
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("reopen Quick Settings in fullscreen: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected Esc to close Quick Settings Popover")
	}
	if !mw.isFullScreenSig.Peek() {
		t.Fatal("expected Esc closing popover NOT to exit fullscreen")
	}
	mw.SetFullScreen(false)
	tt.Frame()

	// 8. Preferences… opens full settings window and closes popover.
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("reopen Quick Settings for Preferences: %v", err)
	}
	beforePrefs := len(openedSettingsPages)
	if err := tt.Click("Preferences…"); err != nil {
		t.Fatalf("click Preferences…: %v", err)
	}
	if len(openedSettingsPages) != beforePrefs+1 || openedSettingsPages[beforePrefs] != "" || mw.settingsPopoverOpen.Peek() {
		t.Fatalf("expected Preferences opened with empty page and popover closed: pages=%v open=%v", openedSettingsPages, mw.settingsPopoverOpen.Peek())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestCinemaOSCResponsiveZeroOverlap(t *testing.T) {
	type timeScenario struct {
		name          string
		pos           float64
		dur           float64
		showRemaining bool
		wantPrimary   string
		wantTotal     string
	}
	scenarios := []timeScenario{
		{
			name:          "short_video_elapsed",
			pos:           11,
			dur:           44,
			showRemaining: false,
			wantPrimary:   "0:11",
			wantTotal:     "0:44",
		},
		{
			name:          "short_video_remaining",
			pos:           11,
			dur:           44,
			showRemaining: true,
			wantPrimary:   "-0:33",
			wantTotal:     "0:44",
		},
		{
			name:          "long_video_elapsed",
			pos:           3900,
			dur:           7800,
			showRemaining: false,
			wantPrimary:   "1:05:00",
			wantTotal:     "2:10:00",
		},
		{
			name:          "long_video_remaining",
			pos:           3900,
			dur:           7800,
			showRemaining: true,
			wantPrimary:   "-1:05:00",
			wantTotal:     "2:10:00",
		},
	}

	widths := []float32{280, 300, 359, 360, 380, 439, 440, 460, 559, 560, 640, 960}

	type rowControl struct {
		label string
		rect  ui.Rect
	}

	allRow2Labels := []string{
		"Play or Pause",
		"Toggle Mute",
		"Toggle Remaining Time",
		"Current Chapter",
		"Playback Speed",
		"Subtitles",
		"Quick Settings",
		"Full Screen",
		"Toggle Sidebar",
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			mw, core, cfg, sidebars := newTestMainWindow(t)
			_ = cfg.Set(config.KeyShowRemainingTime, sc.showRemaining)
			mw.showRemainingSig.Set(sc.showRemaining)
			core.Info.Update(func(snap *player.Snapshot) {
				snap.Position = sc.pos
				snap.Duration = sc.dur
				snap.Speed = 1.25
				snap.Chapters = []model.Chapter{
					{Index: 0, Title: "An Extremely Long Chapter Title That Must Truncate Cleanly Without Ever Overlapping Right Controls", Time: 0},
					{Index: 1, Title: "Closing Credits", Time: sc.dur / 2},
				}
				snap.CurrentChapterIndex = 0
			})

			tt := ui.NewTester(mw.View, 960, 540)
			t.Cleanup(tt.Close)

			for _, stageW := range widths {
				tt.Resize(stageW, 540)
				tt.Frame()
				tt.Frame()

				lay := ComputeCinemaOSCLayout(stageW)

				// 1. Verify expected visible/hidden controls for this responsive tier.
				wantVisible := map[string]bool{
					"Play or Pause":         true,
					"Toggle Mute":           true,
					"Toggle Remaining Time": true,
					"Current Chapter":       lay.ShowChapter,
					"Playback Speed":        lay.ShowSpeed,
					"Subtitles":             lay.ShowSubtitles,
					"Quick Settings":        true,
					"Full Screen":           true,
					"Toggle Sidebar":        true,
				}

				var visible []rowControl
				var leftRightEdge float32
				rightLeftEdge := float32(math.MaxFloat32)

				for _, label := range allRow2Labels {
					rect, found := tt.Find(label)
					if found != wantVisible[label] {
						t.Fatalf("width=%.0f: control %q visible=%v, want %v (mode=%v)",
							stageW, label, found, wantVisible[label], lay.Mode)
					}
					if !found {
						continue
					}
					if rect.W <= 0 || rect.H <= 0 {
						t.Fatalf("width=%.0f: control %q has degenerate bounds %+v", stageW, label, rect)
					}
					// Strictly inside [0, stageWidth]
					if rect.X < -0.5 || rect.X+rect.W > stageW+0.5 {
						t.Fatalf("width=%.0f: control %q outside [0, %.0f]: %+v", stageW, label, stageW, rect)
					}
					visible = append(visible, rowControl{label: label, rect: rect})

					switch label {
					case "Play or Pause", "Toggle Mute", "Toggle Remaining Time", "Current Chapter":
						if rect.X+rect.W > leftRightEdge {
							leftRightEdge = rect.X + rect.W
						}
					default:
						if rect.X < rightLeftEdge {
							rightLeftEdge = rect.X
						}
					}
				}

				// 2. Assert ZERO overlapping bounding boxes across ALL visible Row 2 controls in strict L->R order.
				for i := 0; i < len(visible)-1; i++ {
					a := visible[i]
					b := visible[i+1]
					aRight := a.rect.X + a.rect.W
					if aRight > b.rect.X+0.01 {
						t.Fatalf("width=%.0f: OVERLAP between %q (right=%.2f, rect=%+v) and %q (left=%.2f, rect=%+v)",
							stageW, a.label, aRight, a.rect, b.label, b.rect.X, b.rect)
					}
				}

				// 3. Verify time readout texts themselves stay inside [0, stageWidth] and never overlap right cluster.
				if !tt.HasText(sc.wantPrimary) {
					t.Fatalf("width=%.0f: expected primary time %q, texts=%v", stageW, sc.wantPrimary, tt.Texts())
				}
				if pRect, ok := tt.Find(sc.wantPrimary); !ok {
					t.Fatalf("width=%.0f: primary time rect %q not found", stageW, sc.wantPrimary)
				} else if pRect.X < -0.5 || pRect.X+pRect.W > rightLeftEdge+0.01 || pRect.X+pRect.W > stageW+0.5 {
					t.Fatalf("width=%.0f: primary time %q (%+v) overlaps right cluster (left=%.2f) or stage",
						stageW, sc.wantPrimary, pRect, rightLeftEdge)
				}

				if lay.ShowTotalTime {
					if !tt.HasText(sc.wantTotal) {
						t.Fatalf("width=%.0f: expected total time %q in wide/medium tier, texts=%v", stageW, sc.wantTotal, tt.Texts())
					}
					if tRect, ok := tt.Find(sc.wantTotal); !ok {
						t.Fatalf("width=%.0f: total time rect %q not found", stageW, sc.wantTotal)
					} else if tRect.X < -0.5 || tRect.X+tRect.W > rightLeftEdge+0.01 || tRect.X+tRect.W > stageW+0.5 {
						t.Fatalf("width=%.0f: total time %q (%+v) overlaps right cluster (left=%.2f) or stage",
							stageW, sc.wantTotal, tRect, rightLeftEdge)
					}
				} else if sc.wantTotal != sc.wantPrimary {
					if tt.HasText(" / ") {
						t.Fatalf("width=%.0f: expected compact single time without ' / ' on narrow stage, texts=%v", stageW, tt.Texts())
					}
				}

				// 4. Ultra-narrow (<= 300px) must keep a clean >= 10px center gap between left and right clusters.
				centerGap := rightLeftEdge - leftRightEdge
				if stageW <= 300 && centerGap < 10.0 {
					t.Fatalf("width=%.0f: center gap %.2fpx < 10px (leftRight=%.2f, rightLeft=%.2f)",
						stageW, centerGap, leftRightEdge, rightLeftEdge)
				}
			}

			// 5. Verify docked sidebar shrinking stage width also triggers responsive layout cleanly with zero overlap.
			tt.Resize(680, 540)
			tt.Frame()
			sidebars.Show(appuib.SidebarPlaylist) // 300px sidebar -> 380px Video Stage (Narrow tier!)
			tt.Frame()
			tt.Frame()
			stageBox, okSt := tt.Find("Video Stage")
			if !okSt || math.Abs(float64(stageBox.W-380)) > 1 {
				t.Fatalf("expected 380px Video Stage with sidebar open, got %+v ok=%v", stageBox, okSt)
			}
			if _, found := tt.Find("Playback Speed"); found {
				t.Fatal("expected Playback Speed hidden when sidebar narrows Video Stage to 380px")
			}
			if pipBox, found := tt.Find("Picture in Picture"); !found || pipBox.Y > 40 {
				t.Fatalf("expected Picture in Picture always accessible in top-right header, found=%v rect=%+v", found, pipBox)
			}
			if _, found := tt.Find("Subtitles"); !found {
				t.Fatal("expected Subtitles still visible at 380px Video Stage")
			}
			sidebars.HideAll()
			tt.Frame()

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("owned writes: %v", ow)
			}
		})
	}

	// Verify narrow-window popover clamping and clean Quick Settings contents (no Always on Top / PiP / Speed).
	t.Run("narrow_popovers_clamped_and_full_access", func(t *testing.T) {
		mw, _, _, _ := newTestMainWindow(t)

		const narrowW = float32(300)
		tt := ui.NewTester(mw.View, narrowW, 540)
		t.Cleanup(tt.Close)
		tt.Frame()

		// Quick Settings Popover stays strictly inside [0, 300] and exposes Primary/Secondary Subtitles, Video/Audio, Loop, HWDec, Preferences.
		if err := tt.Click("Quick Settings"); err != nil {
			t.Fatalf("click Quick Settings at %.0fpx: %v", narrowW, err)
		}
		qsBox, okQS := tt.Find("Quick Settings Popover")
		if !okQS {
			t.Fatal("Quick Settings Popover not found at 300px")
		}
		if qsBox.X < -0.5 || qsBox.X+qsBox.W > narrowW+0.5 || qsBox.W > narrowW-15 {
			t.Fatalf("Quick Settings Popover clipped at %.0fpx: %+v", narrowW, qsBox)
		}
		for _, want := range []string{"Primary Subtitle", "Secondary Subtitle", "Video Settings", "Audio Track", "Loop File", "Hardware Decoding", "Preferences…"} {
			if !tt.HasText(want) {
				t.Fatalf("expected %q in Quick Settings Popover on narrow stage, texts=%v", want, tt.Texts())
			}
		}
		for _, forbidden := range []string{"Always on Top", "Playback Speed"} {
			if tt.HasText(forbidden) {
				t.Fatalf("did not expect %q in Quick Settings Popover on narrow stage, texts=%v", forbidden, tt.Texts())
			}
		}
		mw.settingsPopoverOpen.Set(false)
		tt.Frame()

		// Volume Popover stays strictly inside [0, 300] too.
		muteBox, okM := tt.Find("Toggle Mute")
		if !okM {
			t.Fatal("Toggle Mute not found at 300px")
		}
		tt.MoveTo(ui.Point{X: muteBox.X + muteBox.W/2, Y: muteBox.Y + muteBox.H/2})
		tt.Frame()
		volPopBox, okVP := tt.Find("Volume Popover")
		if !okVP {
			t.Fatal("Volume Popover not found at 300px")
		}
		if volPopBox.X < -0.5 || volPopBox.X+volPopBox.W > narrowW+0.5 || volPopBox.W > narrowW-15 {
			t.Fatalf("Volume Popover clipped at %.0fpx: %+v", narrowW, volPopBox)
		}
		mw.volumePopoverOpen.Set(false)
		tt.Frame()

		// Even at 240px ultra-narrow width, Quick Settings (default 256px) and Speed (default 332px) clamp cleanly <= 224px.
		const ultraW = float32(240)
		tt.Resize(ultraW, 540)
		tt.Frame()
		tt.Frame()
		if err := tt.Click("Quick Settings"); err != nil {
			t.Fatalf("click Quick Settings at %.0fpx: %v", ultraW, err)
		}
		qsUltra, okQSU := tt.Find("Quick Settings Popover")
		if !okQSU {
			t.Fatal("Quick Settings Popover not found at 240px")
		}
		if qsUltra.X < -0.5 || qsUltra.X+qsUltra.W > ultraW+0.5 || qsUltra.W > ultraW-15 {
			t.Fatalf("Quick Settings Popover not clamped at %.0fpx: %+v", ultraW, qsUltra)
		}
		mw.settingsPopoverOpen.Set(false)
		tt.Frame()

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned writes: %v", ow)
		}
	})
}

func TestCinemaOSCIconsUniformSizeAndVerticalAlignment(t *testing.T) {
	// 1. Verify every responsive tier assigns identical button & icon sizes to Play/Pause and all Row 2 controls.
	tierChecks := []struct {
		name     string
		width    float32
		wantBtn  float32
		wantIcon float32
	}{
		{"wide", 960, 32, 18},
		{"wide_edge", 560, 32, 18},
		{"medium", 480, 30, 17},
		{"narrow", 380, 28, 16},
		{"ultra_narrow", 300, 26, 16},
	}

	for _, tc := range tierChecks {
		lay := ComputeCinemaOSCLayout(tc.width)
		if lay.PlayBtnSize != tc.wantBtn || lay.IconBtnSize != tc.wantBtn {
			t.Fatalf("%s (%.0fpx): PlayBtnSize=%.1f IconBtnSize=%.1f, want both %.1f",
				tc.name, tc.width, lay.PlayBtnSize, lay.IconBtnSize, tc.wantBtn)
		}
		if lay.PlayIconSize != tc.wantIcon || lay.IconSize != tc.wantIcon {
			t.Fatalf("%s (%.0fpx): PlayIconSize=%.1f IconSize=%.1f, want both %.1f",
				tc.name, tc.width, lay.PlayIconSize, lay.IconSize, tc.wantIcon)
		}
	}

	mw, core, _, sidebars := newTestMainWindow(t)
	core.Info.Update(func(snap *player.Snapshot) {
		snap.Chapters = []model.Chapter{
			{Index: 0, Title: "Opening Scene", Time: 0},
		}
		snap.CurrentChapterIndex = 0
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	iconButtons := []string{
		"Play or Pause",
		"Toggle Mute",
		"Subtitles",
		"Quick Settings",
		"Full Screen",
		"Toggle Sidebar",
	}

	verifyGeometry := func(tag string, wantBtn, wantIcon float32) {
		t.Helper()
		var refBtnCenterY, refIconCenterY float32
		haveRef := false

		for _, label := range iconButtons {
			btnRect, found := tt.Find(label)
			if !found {
				continue
			}
			if math.Abs(float64(btnRect.W-wantBtn)) > 0.5 || math.Abs(float64(btnRect.H-wantBtn)) > 0.5 {
				t.Errorf("%s: button %q size=(%.2f×%.2f), want uniform (%.0f×%.0f)",
					tag, label, btnRect.W, btnRect.H, wantBtn, wantBtn)
			}

			iconEl, ok := mw.oscIconEls[label]
			if !ok || !iconEl.Valid() {
				t.Fatalf("%s: missing rendered ui.Icon element for %q", tag, label)
			}
			iconRect := iconEl.Bounds()
			if math.Abs(float64(iconRect.W-wantIcon)) > 0.5 || math.Abs(float64(iconRect.H-wantIcon)) > 0.5 {
				t.Errorf("%s: icon %q size=(%.2f×%.2f), want uniform (%.0f×%.0f)",
					tag, label, iconRect.W, iconRect.H, wantIcon, wantIcon)
			}

			btnCenterY := btnRect.Y + btnRect.H/2
			iconCenterY := iconRect.Y + iconRect.H/2
			if math.Abs(float64(iconCenterY-btnCenterY)) > 0.5 {
				t.Errorf("%s: icon %q centerY=%.2f not vertically centered in button centerY=%.2f",
					tag, label, iconCenterY, btnCenterY)
			}

			if !haveRef {
				refBtnCenterY = btnCenterY
				refIconCenterY = iconCenterY
				haveRef = true
			} else {
				if math.Abs(float64(btnCenterY-refBtnCenterY)) > 0.5 {
					t.Errorf("%s: button %q centerY=%.2f misaligned vs Play/Pause centerY=%.2f",
						tag, label, btnCenterY, refBtnCenterY)
				}
				if math.Abs(float64(iconCenterY-refIconCenterY)) > 0.5 {
					t.Errorf("%s: icon %q centerY=%.2f misaligned vs Play/Pause centerY=%.2f",
						tag, label, iconCenterY, refIconCenterY)
				}
			}
		}

		if !haveRef {
			t.Fatalf("%s: found zero Row 2 icon buttons", tag)
		}

		// Playback time & 1.0x speed buttons must share the exact same horizontal midline.
		for _, textBtn := range []string{"Toggle Remaining Time", "Playback Speed"} {
			if r, ok := tt.Find(textBtn); ok {
				cy := r.Y + r.H/2
				if math.Abs(float64(cy-refIconCenterY)) > 0.5 {
					t.Errorf("%s: %q centerY=%.2f misaligned vs Row 2 icon centerY=%.2f",
						tag, textBtn, cy, refIconCenterY)
				}
			}
		}
	}

	// 2. Verify all 4 responsive tiers with sidebar closed.
	for _, tc := range tierChecks {
		tt.Resize(tc.width, 540)
		tt.Frame()
		tt.Frame()
		verifyGeometry(tc.name+"_sidebar_closed", tc.wantBtn, tc.wantIcon)
	}

	// 3. Open the right sidebar (activating the blue underline under Toggle Sidebar)
	//    and verify Toggle Sidebar icon stays dead-center on the exact same midline.
	tt.Resize(960, 540)
	tt.Frame()
	sidebars.Show(appuib.SidebarPlaylist) // 300px sidebar -> 660px stage (Wide tier)
	tt.Frame()
	tt.Frame()
	verifyGeometry("wide_sidebar_open", 32, 18)

	// Also verify Play <-> Pause icon swap preserves exact 18x18 size & alignment.
	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePaused
	})
	tt.Frame()
	verifyGeometry("wide_paused_sidebar_open", 32, 18)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSubtitleSubmenuStableHoverAndClickDuringLivePlaybackTicks(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)

	var lastSID, lastSecSID string
	var lastSubVis, lastSecSubVis bool
	backend := &stubSpeedMPVBackend{
		closed: make(chan struct{}),
		onSet: func(prop string, val any) {
			switch prop {
			case "sid":
				if s, ok := val.(string); ok {
					lastSID = s
					core.Info.Update(func(snap *player.Snapshot) {
						switch s {
						case "1":
							snap.SID = 1
						case "2":
							snap.SID = 2
						case "3":
							snap.SID = 3
						default:
							snap.SID = 0
						}
					})
				}
			case "secondary-sid":
				if s, ok := val.(string); ok {
					lastSecSID = s
					core.Info.Update(func(snap *player.Snapshot) {
						switch s {
						case "1":
							snap.SecondSID = 1
						case "2":
							snap.SecondSID = 2
						case "3":
							snap.SecondSID = 3
						default:
							snap.SecondSID = 0
						}
					})
				}
			case "sub-visibility":
				if b, ok := val.(bool); ok {
					lastSubVis = b
					core.Info.Update(func(snap *player.Snapshot) { snap.SubVisible = b })
				}
			case "secondary-sub-visibility":
				if b, ok := val.(bool); ok {
					lastSecSubVis = b
					core.Info.Update(func(snap *player.Snapshot) { snap.SecondSubVisible = b })
				}
			}
		},
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core.MPV = mpvCtrl

	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.Position = 1.0
		snap.Duration = 120.0
		snap.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "Chinese (Simplified)", Lang: "zho"},
			{ID: 2, Type: model.TrackSub, Title: "English", Lang: "eng"},
			{ID: 3, Type: model.TrackSub, Title: "en.vtt"},
		}
		snap.SecondSubTracks = snap.SubTracks
		snap.SID = 3
		snap.SubVisible = true
		snap.SecondSID = 0
		snap.SecondSubVisible = false
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Open Primary Subtitle submenu directly via CC button.
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("click Subtitles: %v", err)
	}
	if !mw.settingsPopoverOpen.Peek() || mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePrimarySub {
		t.Fatalf("expected Primary Subtitle submenu open, open=%v page=%v",
			mw.settingsPopoverOpen.Peek(), mw.settingsPopoverPage.Peek())
	}

	// Hover "Chinese (Simplified)" and fire 10 consecutive 100ms Position ticks while hovering
	// AND between PointerPress and PointerRelease!
	rowBox, ok := tt.Find("Chinese (Simplified)")
	if !ok {
		t.Fatal("Chinese (Simplified) subtitle row not found")
	}
	pt := ui.Point{X: rowBox.X + rowBox.W/2, Y: rowBox.Y + rowBox.H/2}
	tt.MoveTo(pt)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorPointer {
		t.Fatalf("expected pointer cursor while hovering subtitle row, got %v", got)
	}

	remakeStart := len(tt.Remakes())
	for i := 1; i <= 5; i++ {
		pos := 1.0 + float64(i)*0.1
		core.Info.Update(func(snap *player.Snapshot) { snap.Position = pos })
		tt.Frame()
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Fatalf("tick %d: hover lost during live Position tick (cursor=%v)", i, got)
		}
	}

	// Press mouse button, fire 5 more Position ticks while held down, then Release!
	tt.Press(pt, 0)
	for i := 6; i <= 10; i++ {
		pos := 1.0 + float64(i)*0.1
		core.Info.Update(func(snap *player.Snapshot) { snap.Position = pos })
		tt.Frame()
	}
	tt.Release(pt)
	tt.Frame()

	for _, r := range tt.Remakes()[remakeStart:] {
		if r.Remade() && strings.Contains(r.At, "quick_settings_popover.go") {
			t.Fatalf("Primary Subtitle submenu remade during live Position ticks: %s made %d nodes (%s)", r.At, r.Made, r.Cause)
		}
	}
	if lastSID != "1" || !lastSubVis || core.Info.Snapshot().SID != 1 {
		t.Fatalf("Primary Subtitle click swallowed during ticks: lastSID=%q vis=%v snap.SID=%d",
			lastSID, lastSubVis, core.Info.Snapshot().SID)
	}
	if err := tt.Click("Off"); err != nil {
		t.Fatal(err)
	}
	if snap := core.Info.Snapshot(); lastSID != "no" || snap.SID != 0 || !snap.SubVisible {
		t.Fatalf("primary Off: sid=%q snapshot sid=%d visibility=%v", lastSID, snap.SID, snap.SubVisible)
	}
	if err := tt.Click("Chinese (Simplified)"); err != nil {
		t.Fatal(err)
	}
	if snap := core.Info.Snapshot(); snap.SID != 1 || !snap.SubVisible {
		t.Fatalf("primary reselect: sid=%d visibility=%v", snap.SID, snap.SubVisible)
	}

	// 2. Navigate Back -> Secondary Subtitle and repeat the exact 10-tick hover + press/release test.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	if err := tt.Click("Secondary Subtitle"); err != nil {
		t.Fatalf("click Secondary Subtitle: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPageSecondarySub {
		t.Fatalf("expected Secondary Subtitle submenu open, got %v", mw.settingsPopoverPage.Peek())
	}

	secRowBox, ok := tt.Find("English")
	if !ok {
		t.Fatal("English secondary subtitle row not found")
	}
	secPt := ui.Point{X: secRowBox.X + secRowBox.W/2, Y: secRowBox.Y + secRowBox.H/2}
	tt.MoveTo(secPt)
	tt.Frame()

	secRemakeStart := len(tt.Remakes())
	for i := 1; i <= 5; i++ {
		pos := 2.0 + float64(i)*0.1
		core.Info.Update(func(snap *player.Snapshot) { snap.Position = pos })
		tt.Frame()
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Fatalf("secondary tick %d: hover lost during live Position tick (cursor=%v)", i, got)
		}
	}
	tt.Press(secPt, 0)
	for i := 6; i <= 10; i++ {
		pos := 2.0 + float64(i)*0.1
		core.Info.Update(func(snap *player.Snapshot) { snap.Position = pos })
		tt.Frame()
	}
	tt.Release(secPt)
	tt.Frame()

	for _, r := range tt.Remakes()[secRemakeStart:] {
		if r.Remade() && strings.Contains(r.At, "quick_settings_popover.go") {
			t.Fatalf("Secondary Subtitle submenu remade during live Position ticks: %s made %d nodes (%s)", r.At, r.Made, r.Cause)
		}
	}
	if lastSecSID != "2" || !lastSecSubVis || core.Info.Snapshot().SecondSID != 2 {
		t.Fatalf("Secondary Subtitle click swallowed during ticks: lastSecSID=%q vis=%v snap.SecondSID=%d",
			lastSecSID, lastSecSubVis, core.Info.Snapshot().SecondSID)
	}
	if err := tt.Click("Off"); err != nil {
		t.Fatal(err)
	}
	if snap := core.Info.Snapshot(); lastSecSID != "no" || snap.SecondSID != 0 || !snap.SecondSubVisible || snap.SID != 1 {
		t.Fatalf("secondary Off: secondary-sid=%q snapshot secondary-sid=%d visibility=%v primary sid=%d",
			lastSecSID, snap.SecondSID, snap.SecondSubVisible, snap.SID)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

type stubPIPController struct {
	status     platform.PIPStatus
	pausedArgs []bool
	exitCalls  int
	onSetPause func(bool)
}

func (p *stubPIPController) Enter() error               { p.status = platform.PIPInPIP; return nil }
func (p *stubPIPController) Exit()                      { p.exitCalls++; p.status = platform.PIPNotInPIP }
func (p *stubPIPController) Status() platform.PIPStatus { return p.status }
func (p *stubPIPController) Window() *mygo.Window       { return nil }
func (p *stubPIPController) SetPaused(paused bool) {
	p.pausedArgs = append(p.pausedArgs, paused)
	if p.onSetPause != nil {
		p.onSetPause(paused)
	}
}
func (p *stubPIPController) Snap()             {}
func (p *stubPIPController) Resize(int, int)   {}
func (p *stubPIPController) SetAspect(float64) {}

type stubPIPMPVBackend struct {
	muted     bool
	muteCalls int
	onMute    func(bool)
	commands  [][]string
	closed    chan struct{}
}

func (b *stubPIPMPVBackend) Start() error                             { return nil }
func (b *stubPIPMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *stubPIPMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *stubPIPMPVBackend) Command(args []string, _ uint64, _ bool) error {
	cp := make([]string, len(args))
	copy(cp, args)
	b.commands = append(b.commands, cp)
	return nil
}
func (b *stubPIPMPVBackend) CommandString(string) error        { return nil }
func (b *stubPIPMPVBackend) Wake()                             {}
func (b *stubPIPMPVBackend) AddHook(uint64, string, int) error { return nil }
func (b *stubPIPMPVBackend) ContinueHook(uint64) error         { return nil }
func (b *stubPIPMPVBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}
func (b *stubPIPMPVBackend) Close() {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
}
func (b *stubPIPMPVBackend) Get(prop string, _ mpv.Format) (any, error) {
	if prop == "mute" {
		return b.muted, nil
	}
	return nil, nil
}
func (b *stubPIPMPVBackend) Set(prop string, _ mpv.Format, val any) error {
	if prop == "mute" {
		if v, ok := val.(bool); ok {
			b.muted = v
			b.muteCalls++
			if b.onMute != nil {
				b.onMute(v)
			}
		}
	}
	return nil
}

func TestMainWindowRenderPIPAppleHUD(t *testing.T) {
	const (
		winW = 400
		winH = 225
	)
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}

	var mw *MainWindow
	var core *player.Core
	backend := &stubPIPMPVBackend{
		closed: make(chan struct{}),
		onMute: func(muted bool) {
			core.Info.Update(func(s *player.Snapshot) { s.Muted = muted })
			if mw != nil {
				mw.snapSig.Set(core.Info.Snapshot())
			}
		},
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)

	core = player.NewCore(1, player.CoreDeps{Config: cfg, MPV: mpvCtrl})
	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePaused // Paused at rest: unhovered video must still stay 100% unobstructed.
		snap.Title = "Lecture.mp4"
		snap.MediaTitle = "Full-Duplex Lecture"
		snap.Position = 12
		snap.Duration = 120
		snap.Muted = false
		snap.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
	})
	mw = New(core, cfg, newStubSidebarHost(), appuib.AppActions{})
	t.Cleanup(mw.Close)

	stubPIP := &stubPIPController{
		status: platform.PIPInPIP,
		onSetPause: func(paused bool) {
			core.Info.Update(func(s *player.Snapshot) {
				if paused {
					s.State = model.StatePaused
				} else {
					s.State = model.StatePlaying
				}
			})
			mw.snapSig.Set(core.Info.Snapshot())
		},
	}

	tt := ui.NewTester(func() {
		mw.renderPIP(nil, stubPIP)
	}, winW, winH)
	t.Cleanup(tt.Close)

	// 1. At rest (unhovered, even while paused): zero idle animation ticks, unobstructed drag surface, zero HUD painted.
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks at rest")
	}
	if !tt.DragRegionAt(ui.Point{X: winW / 2, Y: winH / 2}) || !tt.DragRegionAt(ui.Point{X: 24, Y: 24}) {
		t.Fatalf("expected unhovered PiP window to remain a full drag surface")
	}
	restImg := tt.Image()
	for _, pt := range [][2]int{{24, 24}, {winW - 24, 24}, {winW / 2, winH / 2}, {winW / 2, winH - 20}} {
		px := restImg.RGBAAt(pt[0], pt[1])
		if px.R != 0 || px.G != 0 || px.B != 0 {
			t.Fatalf("expected unhovered PiP pixel at %v to be unobstructed black, got %+v", pt, px)
		}
	}

	// Simulate 10Hz Position ticks while unhovered — must not wake HUD or start animations.
	for i := 1; i <= 5; i++ {
		core.Info.Update(func(s *player.Snapshot) { s.Position = 12 + float64(i)*0.1 })
		mw.snapSig.Set(core.Info.Snapshot())
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatalf("10Hz position updates must not trigger HUD animations while unhovered")
	}

	// 2. Hover reveals cinema top bar (Close top-left, Title, Return top-right) and bottom bar (Seek slider + Play/Pause + Mute + Time).
	tt.MoveTo(ui.Point{X: 200, Y: 112})
	tt.Advance(240 * time.Millisecond)
	if tt.Animating() {
		t.Fatalf("expected zero idle animation ticks once hover fade-in settled")
	}

	closeRect, ok := tt.Find("Close Picture-in-Picture")
	if !ok {
		t.Fatalf("Close Picture-in-Picture button not found on hover")
	}
	returnRect, ok := tt.Find("Return to Window")
	if !ok {
		t.Fatalf("Return to Window button not found on hover")
	}
	muteRect, ok := tt.Find("Mute")
	if !ok {
		t.Fatalf("Mute button not found on hover")
	}
	playRect, ok := tt.Find("Play")
	if !ok {
		t.Fatalf("Play button not found on hover while paused")
	}
	seekRect, ok := tt.Find("PiP Controls Timeline")
	if !ok {
		t.Fatalf("PiP Controls Timeline seek bar not found on hover")
	}

	// Verify cinema top-bar and bottom-bar geometry matching MainWindow.
	if closeRect.X > 20 || closeRect.Y > 20 {
		t.Fatalf("Close button should be in top-left corner, got %+v", closeRect)
	}
	if returnRect.X+returnRect.W < winW-20 || returnRect.Y > 20 {
		t.Fatalf("Return to Window button should be in top-right corner, got %+v", returnRect)
	}
	if playRect.Y < float32(winH)/2 || muteRect.Y < float32(winH)/2 || muteRect.X <= playRect.X {
		t.Fatalf("Play/Pause and Mute should sit left-to-right in bottom cinema bar, got play=%+v mute=%+v", playRect, muteRect)
	}
	if seekRect.Y+seekRect.H > playRect.Y+1 {
		t.Fatalf("Seek bar should sit directly above bottom controls row, got seek=%+v play=%+v", seekRect, playRect)
	}
	if !tt.HasText("0:12") || !tt.HasText("2:00") {
		t.Fatalf("expected compact cinema time readout 0:12 / 2:00 in PiP bottom bar, texts=%v", tt.Texts())
	}

	// 3. Verify clicking each HUD button invokes the expected MainWindow / PIPController action.
	if err := tt.Click("Play"); err != nil {
		t.Fatalf("click Play: %v", err)
	}
	if len(stubPIP.pausedArgs) != 1 || stubPIP.pausedArgs[0] != false {
		t.Fatalf("expected SetPaused(false) on Play click, got %v", stubPIP.pausedArgs)
	}
	if _, ok := tt.Find("Pause"); !ok {
		t.Fatalf("expected center button label to update to Pause after resuming")
	}

	if err := tt.Click("Mute"); err != nil {
		t.Fatalf("click Mute: %v", err)
	}
	if backend.muteCalls != 1 || !backend.muted {
		t.Fatalf("expected Core.ToggleMute() to mute audio, calls=%d muted=%v", backend.muteCalls, backend.muted)
	}
	if _, ok := tt.Find("Unmute"); !ok {
		t.Fatalf("expected Mute button label to update to Unmute")
	}

	if err := tt.Click("Return to Window"); err != nil {
		t.Fatalf("click Return to Window: %v", err)
	}
	if stubPIP.exitCalls != 1 || len(stubPIP.pausedArgs) != 1 {
		t.Fatalf("Return to Window should exit PiP without pausing: exits=%d pausedArgs=%v", stubPIP.exitCalls, stubPIP.pausedArgs)
	}

	if err := tt.Click("Close Picture-in-Picture"); err != nil {
		t.Fatalf("click Close Picture-in-Picture: %v", err)
	}
	if stubPIP.exitCalls != 2 || len(stubPIP.pausedArgs) != 2 || stubPIP.pausedArgs[1] != true {
		t.Fatalf("Close should pause playback and exit PiP: exits=%d pausedArgs=%v", stubPIP.exitCalls, stubPIP.pausedArgs)
	}

	// 4. Verify audio-only title fallback renders when there are no video tracks.
	core.Info.Update(func(s *player.Snapshot) {
		s.IsAudioOnly = model.MediaIsAudio
		s.VideoTracks = nil
	})
	mw.snapSig.Set(core.Info.Snapshot())
	tt.Frame()
	if !tt.HasText("Full-Duplex Lecture") {
		t.Fatalf("expected audio-only title fallback to render, texts=%v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func TestTitlebarScreenshotButtonCapturesImmediately(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	_ = cfg.Set(config.KeyScreenshotSaveToFile, true)
	_ = cfg.Set(config.KeyScreenshotShowPreview, false)
	_ = cfg.Set(config.KeyScreenshotCopyToClipboard, false)
	_ = cfg.Set(config.KeyScreenshotFolder, t.TempDir())
	_ = cfg.Set(config.KeyScreenshotIncludeSubtitle, true)

	backend := &stubPIPMPVBackend{closed: make(chan struct{})}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv controller: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)

	core := player.NewCore(1, player.CoreDeps{Config: cfg, MPV: mpvCtrl})
	core.Info.Update(func(snap *player.Snapshot) {
		snap.CurrentURL = "/movies/demo.mkv"
		snap.MediaTitle = "demo.mkv"
	})
	mw := New(core, cfg, newStubSidebarHost(), appuib.AppActions{})
	t.Cleanup(mw.Close)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	shotRect, ok := tt.Find("Screenshot")
	if !ok {
		t.Fatal("expected Screenshot button in top-right Window Titlebar")
	}
	if shotRect.Y > 36 || shotRect.X < 800 {
		t.Fatalf("expected Screenshot button in top-right header, got %+v", shotRect)
	}
	if err := tt.Click("Screenshot"); err != nil {
		t.Fatalf("click Screenshot: %v", err)
	}

	foundShot := false
	for _, cmd := range backend.commands {
		if len(cmd) >= 3 && cmd[0] == "screenshot-to-file" && cmd[2] == "subtitles" {
			foundShot = true
			break
		}
	}
	if !foundShot {
		t.Fatalf("expected clicking top-right Screenshot button to execute screenshot-to-file immediately, got commands=%v", backend.commands)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestScreenshotOSDPositionedTopRightWithAndWithoutSidebar(t *testing.T) {
	const (
		winW = 960
		winH = 540
	)
	mw, _, _, sidebars := newTestMainWindow(t)
	mw.goos = "darwin"

	tt := ui.NewTester(mw.View, winW, winH)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78})

	assertScreenshotTopRight := func(tag string) {
		t.Helper()
		toastRect, ok := tt.Find("OSD Toast")
		if !ok {
			t.Fatalf("%s: expected OSD Toast visible", tag)
		}
		wantRight := float32(winW - 16)
		if math.Abs(float64((toastRect.X+toastRect.W)-wantRight)) > 1.5 {
			t.Fatalf("%s: screenshot OSD right=%.1f, want top-right %.1f (rect=%+v)",
				tag, toastRect.X+toastRect.W, wantRight, toastRect)
		}
		if toastRect.Y < 40 || toastRect.Y > 60 {
			t.Fatalf("%s: screenshot OSD top=%.1f expected cleanly below titlebar (40..60)", tag, toastRect.Y)
		}
	}

	// 1. Sidebar closed -> compact screenshot toast renders at top-right of window.
	mw.ShowOSD(model.OSDMessage{Type: model.OSDScreenshot})
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("Screenshot Captured") {
		t.Fatalf("expected Screenshot Captured toast text, got %v", tt.Texts())
	}
	assertScreenshotTopRight("sidebar_closed_compact")

	// 2. Sidebar open -> screenshot preview card STILL stays anchored at far top-right of window.
	sidebars.Show(appuib.SidebarTranscript)
	mw.ShowOSD(model.OSDMessage{
		Type:           model.OSDScreenshot,
		ScreenshotPath: "/tmp/shot-001.png",
	})
	tt.Advance(300 * time.Millisecond)
	assertScreenshotTopRight("sidebar_open_card")

	// 3. Regular playback OSD (Pause) is unified at top-center of Video Stage.
	mw.ShowOSD(model.OSDMessage{Type: model.OSDPause})
	tt.Advance(300 * time.Millisecond)
	pauseRect, ok := tt.Find("OSD Toast")
	if !ok {
		t.Fatal("expected Pause OSD Toast visible")
	}
	stageRect, okStage := tt.Find("Video Stage")
	if !okStage {
		t.Fatal("expected Video Stage visible")
	}
	wantCenterX := stageRect.X + stageRect.W/2
	gotCenterX := pauseRect.X + pauseRect.W/2
	if math.Abs(float64(gotCenterX-wantCenterX)) > 2.0 {
		t.Fatalf("expected regular Pause OSD horizontally centered in Video Stage (center=%.1f), got center=%.1f rect=%+v",
			wantCenterX, gotCenterX, pauseRect)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestUnifiedTopCenterHUDStackNoOverlap(t *testing.T) {
	const (
		winW = 960
		winH = 540
	)
	mw, core, cfg, _ := newTestMainWindow(t)
	mw.goos = "darwin"
	_ = cfg.Set(config.KeyEnableOSD, true)
	_ = cfg.Set(config.KeyShowHdrBadge, true)

	tt := ui.NewTester(mw.View, winW, winH)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78})
	tt.Frame()

	// Trigger HDR badge, regular OSD, and Studio suggest banner simultaneously.
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/movies/sample_dv.mkv"
		s.DoviProfile = 8
		s.HDRFormat = "Dolby Vision"
	})
	mw.ShowOSD(model.OSDMessage{Type: model.OSDPause})
	mw.SetStudioSuggestBanner("ProRes 422 HQ", nil, nil)
	tt.Advance(300 * time.Millisecond)

	stageRect, okStage := tt.Find("Video Stage")
	osdRect, okOSD := tt.Find("OSD Toast")
	hdrRect, okHDR := tt.Find("HDR Format Badge")
	studioRect, okStudio := tt.Find("Studio Suggest Banner")
	if !okStage || !okOSD || !okHDR || !okStudio {
		t.Fatalf("expected all top-center HUD pills visible: stage=%v osd=%v hdr=%v studio=%v",
			okStage, okOSD, okHDR, okStudio)
	}

	wantCenterX := stageRect.X + stageRect.W/2
	for _, item := range []struct {
		name string
		r    ui.Rect
	}{
		{"OSD Toast", osdRect},
		{"HDR Format Badge", hdrRect},
		{"Studio Suggest Banner", studioRect},
	} {
		cx := item.r.X + item.r.W/2
		if math.Abs(float64(cx-wantCenterX)) > 2.0 {
			t.Errorf("%s centerX=%.1f, want top-center %.1f (rect=%+v)", item.name, cx, wantCenterX, item.r)
		}
	}

	// Stacked cleanly top-to-bottom with positive vertical gaps (zero overlap).
	if osdRect.Y+osdRect.H > hdrRect.Y+0.5 {
		t.Errorf("OSD Toast overlaps HDR Format Badge: osd=%+v hdr=%+v", osdRect, hdrRect)
	}
	if hdrRect.Y+hdrRect.H > studioRect.Y+0.5 {
		t.Errorf("HDR Format Badge overlaps Studio Suggest Banner: hdr=%+v studio=%+v", hdrRect, studioRect)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func TestPlaybackWindowMediaTitleAndIdleCursor(t *testing.T) {
	w, core, cfg, _ := newTestMainWindow(t)
	for key, value := range map[config.Key]any{
		config.KeyEnableControlBarAutoHide:  false,
		config.KeyControlBarAutoHideTimeout: 0.25,
	} {
		if err := cfg.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.Title = "filename.mp4"
		s.MediaTitle = "Stream title"
	})
	tester := ui.NewTester(w.View, 960, 540)
	t.Cleanup(tester.Close)
	tester.Frame()
	if got := w.windowTitle(); got != "Stream title" {
		t.Fatalf("window title = %q, want metadata title", got)
	}
	if err := cfg.Set(config.KeyUseMediaTitle, false); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if got := w.windowTitle(); got != "filename.mp4" {
		t.Fatalf("window title = %q, want filename", got)
	}
	tester.MoveTo(ui.Point{X: 480, Y: 220})
	tester.Advance(400 * time.Millisecond)
	if !w.cursorIdleSig.Peek() || !w.controlsVisible.Peek() {
		t.Fatal("playback cursor and controls did not time out independently")
	}
	if got := tester.Cursor(); got != s.CursorNone {
		t.Fatalf("cursor = %v, want hidden during idle playback", got)
	}
	if err := cfg.Set(config.KeyHideCursorDuringPlayback, false); err != nil {
		t.Fatal(err)
	}
	tester.Advance(400 * time.Millisecond)
	if got := tester.Cursor(); got == s.CursorNone {
		t.Fatal("cursor stayed hidden after switching off the preference")
	}
}

func TestCollapsedSidebarExpandTabRevealsOnRightEdgeHover(t *testing.T) {
	// 1. Unit-verify right-edge proximity zone geometry.
	if !IsInCollapsedSidebarRevealZone(910, 270, 960, 540) {
		t.Fatal("expected middle-right proximity point inside reveal zone")
	}
	if IsInCollapsedSidebarRevealZone(480, 270, 960, 540) {
		t.Fatal("expected stage center outside reveal zone")
	}
	if IsInCollapsedSidebarRevealZone(930, 24, 960, 540) {
		t.Fatal("expected top-right titlebar area outside reveal zone")
	}
	if IsInCollapsedSidebarRevealZone(930, 510, 960, 540) {
		t.Fatal("expected bottom-right OSC area outside reveal zone")
	}

	// 2. End-to-end MainWindow + real sidebar.Controller interaction.
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	_ = cfg.Set(config.KeyDisableAnimations, true)
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePaused
		sn.Title = "demo.mp4"
		sn.VideoWidth = 1920
		sn.VideoHeight = 1080
	})
	sbCtrl := sidebar.New(core, cfg, nil, appuib.AppActions{})
	t.Cleanup(sbCtrl.Close)
	mw := New(core, cfg, sbCtrl, appuib.AppActions{})
	t.Cleanup(mw.Close)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Start collapsed: moving to center keeps expand tab pass-through.
	tt.MoveTo(ui.Point{X: 480, Y: 270})
	tt.Frame()
	if sbCtrl.IsAnyShowing() {
		t.Fatal("expected sidebar initially collapsed")
	}

	// Move pointer near the middle-right edge of Video Stage -> expand tab (<) reveals.
	tt.MoveTo(ui.Point{X: 910, Y: 270})
	tt.Advance(250 * time.Millisecond)

	expRect, ok := tt.Find("Sidebar Expand Indicator")
	if !ok {
		t.Fatal("expected Sidebar Expand Indicator mounted when collapsed")
	}
	expCenter := ui.Point{X: expRect.X + expRect.W/2, Y: expRect.Y + expRect.H/2}

	// Move cursor directly onto the revealed expand tab -> handoff stays hovered without flicker.
	tt.MoveTo(expCenter)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorPointer {
		t.Fatalf("expected CursorPointer over revealed expand tab, got %v", got)
	}

	// Click expand tab -> sidebar opens to last tab and shows collapse handle (>).
	tt.ClickAt(expCenter)
	tt.Frame()
	if !sbCtrl.IsAnyShowing() {
		t.Fatal("expected clicking revealed expand tab to open sidebar")
	}
	colRect, ok := tt.Find("Sidebar Resize Indicator")
	if !ok {
		t.Fatal("expected Sidebar Resize Indicator (>) when sidebar is open")
	}

	// Click collapse tab (>) -> sidebar collapses cleanly.
	tt.ClickAt(ui.Point{X: colRect.X + colRect.W/2, Y: colRect.Y + colRect.H/2})
	tt.Frame()
	if sbCtrl.IsAnyShowing() {
		t.Fatal("expected clicking collapse tab (>) to close sidebar")
	}

	// Move pointer away to stage center -> expand tab hides and stays non-interactive.
	tt.MoveTo(ui.Point{X: 480, Y: 270})
	tt.Advance(250 * time.Millisecond)
	if sbCtrl.IsAnyShowing() {
		t.Fatal("expected sidebar to stay collapsed while cursor is away from right edge")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

type stubPlaylistNavMPVBackend struct {
	stubSpeedMPVBackend
	cmds [][]string
}

func (b *stubPlaylistNavMPVBackend) Command(args []string, _ uint64, _ bool) error {
	cp := make([]string, len(args))
	copy(cp, args)
	b.cmds = append(b.cmds, cp)
	return nil
}

func TestCinemaOSCPlaylistPrevNextButtonsAndResponsiveZeroOverlap(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	backend := &stubPlaylistNavMPVBackend{
		stubSpeedMPVBackend: stubSpeedMPVBackend{closed: make(chan struct{})},
	}
	ctrl := mpv.NewController(backend)
	if err := ctrl.Start(); err != nil {
		t.Fatalf("start stub mpv: %v", err)
	}
	t.Cleanup(ctrl.Shutdown)
	core := player.NewCore(1, player.CoreDeps{MPV: ctrl, Config: cfg})
	t.Cleanup(core.Shutdown)
	sidebars := newStubSidebarHost()
	mw := New(core, cfg, sidebars, appuib.AppActions{})
	t.Cleanup(mw.Close)

	// 1. Single-item playlist: Prev/Next stay hidden for clean cinema view.
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Position = 60
		s.Duration = 1681
		s.Speed = 1.25
		s.Playlist = []model.PlaylistItem{{Filename: "movie.mkv", Title: "Movie", IsCurrent: true}}
		s.CurrentPlaylistIndex = 0
	})
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()
	if _, ok := tt.Find("Previous Item"); ok {
		t.Fatal("expected Previous Item hidden for single-item playlist")
	}
	if _, ok := tt.Find("Next Item"); ok {
		t.Fatal("expected Next Item hidden for single-item playlist")
	}

	// 2. Multi-item series playlist: Prev + Next visible on Wide; Next visible on Medium/Narrow/UltraNarrow with zero overlap.
	core.Info.Update(func(s *player.Snapshot) {
		s.Position = 1681
		s.Duration = 1681
		s.Playlist = []model.PlaylistItem{
			{Filename: "ep01.mkv", Title: "S02E01 · Ep 1"},
			{Filename: "ep02.mkv", Title: "S02E02 · Ep 2", IsCurrent: true},
			{Filename: "ep03.mkv", Title: "S02E03 · Ep 3"},
		}
		s.CurrentPlaylistIndex = 1
	})
	tt.Frame()
	tt.Frame()

	for _, stageW := range []float32{300, 360, 440, 560, 960} {
		tt.Resize(stageW, 540)
		tt.Frame()
		tt.Frame()
		lay := ComputeCinemaOSCLayout(stageW)

		prevRect, hasPrev := tt.Find("Previous Item")
		nextRect, hasNext := tt.Find("Next Item")
		playRect, hasPlay := tt.Find("Play or Pause")
		volRect, hasVol := tt.Find("Toggle Mute")
		if hasPrev != lay.ShowPrev {
			t.Fatalf("width=%.0f: Previous Item visible=%v, want %v", stageW, hasPrev, lay.ShowPrev)
		}
		if hasNext != lay.ShowNext {
			t.Fatalf("width=%.0f: Next Item visible=%v, want %v", stageW, hasNext, lay.ShowNext)
		}
		if !hasPlay || !hasVol {
			t.Fatalf("width=%.0f: missing core Play/Volume controls", stageW)
		}
		if hasPrev && prevRect.X+prevRect.W > playRect.X+0.01 {
			t.Fatalf("width=%.0f: Previous (%+v) overlaps Play (%+v)", stageW, prevRect, playRect)
		}
		if hasNext && (playRect.X+playRect.W > nextRect.X+0.01 || nextRect.X+nextRect.W > volRect.X+0.01) {
			t.Fatalf("width=%.0f: Next (%+v) overlaps Play (%+v) or Volume (%+v)", stageW, nextRect, playRect, volRect)
		}
	}

	// 3. Click Next & Previous at Wide width -> dispatches playlist-next / playlist-prev.
	tt.Resize(960, 540)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Next Item"); err != nil {
		t.Fatalf("click Next Item: %v", err)
	}
	if err := tt.Click("Previous Item"); err != nil {
		t.Fatalf("click Previous Item: %v", err)
	}
	var gotNext, gotPrev int
	for _, cmd := range backend.cmds {
		if len(cmd) == 1 && cmd[0] == "playlist-next" {
			gotNext++
		}
		if len(cmd) == 1 && cmd[0] == "playlist-prev" {
			gotPrev++
		}
	}
	if gotNext != 1 || gotPrev != 1 {
		t.Fatalf("expected 1 playlist-next and 1 playlist-prev, got next=%d prev=%d cmds=%v", gotNext, gotPrev, backend.cmds)
	}

	// 4. On last item without PlaylistLoop, clicking disabled Next Item is a no-op.
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentPlaylistIndex = 2
		s.Playlist[1].IsCurrent = false
		s.Playlist[2].IsCurrent = true
		s.PlaylistLoop = false
	})
	tt.Frame()
	if err := tt.Click("Next Item"); err != nil {
		t.Fatalf("click disabled Next Item: %v", err)
	}
	nextAfterLast := 0
	for _, cmd := range backend.cmds {
		if len(cmd) == 1 && cmd[0] == "playlist-next" {
			nextAfterLast++
		}
	}
	if nextAfterLast != 1 {
		t.Fatalf("expected disabled Next Item on last episode to be a no-op, got %d playlist-next calls", nextAfterLast)
	}
}

func TestCinemaOSCPlaylistButtonOpensSidebarAndResponsiveZeroOverlap(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("open in-memory config: %v", err)
	}
	backend := &stubPlaylistNavMPVBackend{
		stubSpeedMPVBackend: stubSpeedMPVBackend{closed: make(chan struct{})},
	}
	ctrl := mpv.NewController(backend)
	if err := ctrl.Start(); err != nil {
		t.Fatalf("start stub mpv: %v", err)
	}
	t.Cleanup(ctrl.Shutdown)
	core := player.NewCore(1, player.CoreDeps{MPV: ctrl, Config: cfg})
	t.Cleanup(core.Shutdown)
	sb := sidebar.New(core, cfg, nil, appuib.AppActions{})
	t.Cleanup(sb.Close)
	mw := New(core, cfg, sb, appuib.AppActions{})
	t.Cleanup(mw.Close)

	// 1. Empty playlist: Playlist button is hidden.
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Position = 60
		s.Duration = 1681
		s.Speed = 1.25
		s.Playlist = nil
		s.CurrentPlaylistIndex = -1
	})
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()
	if _, ok := tt.Find("Playlist"); ok {
		t.Fatal("expected Playlist button hidden when playlist is empty")
	}

	// 2. Single-item non-empty playlist: Playlist button appears on the right cluster.
	core.Info.Update(func(s *player.Snapshot) {
		s.Playlist = []model.PlaylistItem{{Filename: "movie.mkv", Title: "Movie", IsCurrent: true}}
		s.CurrentPlaylistIndex = 0
	})
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Playlist"); !ok {
		t.Fatal("expected Playlist button visible when playlist is non-empty")
	}

	// 3. Multi-item playlist: check responsive visibility, right-cluster ordering, and zero overlap.
	core.Info.Update(func(s *player.Snapshot) {
		s.Position = 1681
		s.Duration = 1681
		s.Playlist = []model.PlaylistItem{
			{Filename: "ep01.mkv", Title: "S02E01 · Ep 1"},
			{Filename: "ep02.mkv", Title: "S02E02 · Ep 2", IsCurrent: true},
			{Filename: "ep03.mkv", Title: "S02E03 · Ep 3"},
		}
		s.CurrentPlaylistIndex = 1
	})
	tt.Frame()
	tt.Frame()

	for _, stageW := range []float32{300, 360, 440, 560, 960} {
		tt.Resize(stageW, 540)
		tt.Frame()
		tt.Frame()
		lay := ComputeCinemaOSCLayout(stageW)

		plRect, hasPl := tt.Find("Playlist")
		if hasPl != lay.ShowPlaylist {
			t.Fatalf("width=%.0f: Playlist visible=%v, want %v", stageW, hasPl, lay.ShowPlaylist)
		}
		if !hasPl {
			continue
		}
		if plRect.X < -0.5 || plRect.X+plRect.W > stageW+0.5 {
			t.Fatalf("width=%.0f: Playlist (%+v) outside stage [0, %.0f]", stageW, plRect, stageW)
		}
		if speedRect, hasSpeed := tt.Find("Playback Speed"); hasSpeed {
			if speedRect.X+speedRect.W > plRect.X+0.01 {
				t.Fatalf("width=%.0f: Playback Speed (%+v) overlaps Playlist (%+v)", stageW, speedRect, plRect)
			}
		}
		if subRect, hasSub := tt.Find("Subtitles"); hasSub {
			if plRect.X+plRect.W > subRect.X+0.01 {
				t.Fatalf("width=%.0f: Playlist (%+v) overlaps Subtitles (%+v)", stageW, plRect, subRect)
			}
		}
		if timeRect, hasTime := tt.Find("Toggle Remaining Time"); hasTime {
			if timeRect.X+timeRect.W > plRect.X+0.01 {
				t.Fatalf("width=%.0f: Time (%+v) overlaps Playlist (%+v)", stageW, timeRect, plRect)
			}
		}
	}

	// 4. Clicking Playlist opens sidebar to Playlist, switches from Transcript to Playlist, and toggles closed.
	tt.Resize(960, 540)
	tt.Frame()
	tt.Frame()
	if sb.IsAnyShowing() {
		t.Fatal("expected sidebar initially closed")
	}
	if err := tt.Click("Playlist"); err != nil {
		t.Fatalf("click Playlist (open): %v", err)
	}
	tt.Frame()
	if !sb.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected clicking Playlist to open sidebar Playlist tab")
	}

	// Switch to Transcript, then click Playlist again -> switches straight back to Playlist (stays open).
	sb.Show(appuib.SidebarTranscript)
	tt.Frame()
	if !sb.IsShowing(appuib.SidebarTranscript) || sb.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected sidebar showing Transcript tab")
	}
	if err := tt.Click("Playlist"); err != nil {
		t.Fatalf("click Playlist (switch from Transcript): %v", err)
	}
	tt.Frame()
	if !sb.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected clicking Playlist from Transcript to switch to Playlist tab")
	}

	// Click Playlist once more while already showing Playlist -> closes sidebar.
	if err := tt.Click("Playlist"); err != nil {
		t.Fatalf("click Playlist (close): %v", err)
	}
	tt.Frame()
	if sb.IsAnyShowing() {
		t.Fatal("expected clicking Playlist while already on Playlist tab to close sidebar")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMainWindowWindowsCustomWindowControls(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	mw.goos = "windows"
	mw.SetOnTop(true)
	core.Info.Update(func(snap *player.Snapshot) {
		snap.MediaTitle = "Custom.Windows.Titlebar.Controls.4K.HDR.mkv"
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	// With HideWindowButtons: true on Windows, MyGo reports zero TitleBar.
	tt.SetTitleBar(ui.TitleBar{})
	tt.Frame()

	pipBox, okPIP := tt.Find("Picture in Picture")
	minBox, okMin := tt.Find("Minimize Window")
	maxBox, okMax := tt.Find("Maximize Window")
	closeBox, okClose := tt.Find("Close Window")
	titleBox, okTitle := tt.Find("Window Title")
	if !okPIP || !okMin || !okMax || !okClose || !okTitle {
		t.Fatalf("missing custom titlebar nodes: pip=%v min=%v max=%v close=%v title=%v", okPIP, okMin, okMax, okClose, okTitle)
	}
	if !(pipBox.X+pipBox.W < minBox.X && minBox.X < maxBox.X && maxBox.X < closeBox.X) {
		t.Fatalf("expected PiP -> Minimize -> Maximize -> Close ordering, got pip=%+v min=%+v max=%+v close=%+v", pipBox, minBox, maxBox, closeBox)
	}
	if math.Abs(float64((closeBox.X+closeBox.W)-(960-titlebarEdgePad))) > 1.0 {
		t.Fatalf("Close right=%.2f want %.2f", closeBox.X+closeBox.W, 960-titlebarEdgePad)
	}
	if titleBox.X+titleBox.W > pipBox.X {
		t.Fatalf("title overlapped trailing cluster: title=%+v pip=%+v", titleBox, pipBox)
	}
	snapRect := tt.MaximizeButton()
	if math.Abs(float64(snapRect.X-maxBox.X)) > 0.5 || math.Abs(float64(snapRect.Y-maxBox.Y)) > 0.5 {
		t.Fatalf("MaximizeButton snap rect=%+v want %+v", snapRect, maxBox)
	}

	// Fullscreen hides the titlebar and custom window controls cleanly.
	mw.onFullScreenChanged(true)
	tt.Frame()
	if _, ok := tt.Find("Close Window"); ok {
		t.Fatal("did not expect custom Close Window button in fullscreen")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMainWindowMobileFullBleedViewportAndAutoHideWithSidebar(t *testing.T) {
	mw, core, cfg, ctrl := newRealSidebarTestMainWindow(t)
	mw.goos = "ios"
	_ = cfg.Set(config.KeyDisableAnimations, true)
	_ = cfg.Set(config.KeyEnableControlBarAutoHide, true)
	_ = cfg.Set(config.KeyControlBarAutoHideTimeout, 1.5)
	mw.SetEmbeddedHost(nil, nil, nil)
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Duration = 600
		s.Position = 120
	})

	tt := ui.NewTester(mw.EmbeddedView(), 874, 402)
	t.Cleanup(tt.Close)
	tt.SetInsets(0, 59, 21, 59)
	tt.Frame()

	// 1. Mobile Video Stage always fills 100% of full-bleed viewport (0, 0, winW, winH) with zero docked header.
	stageRect, okStage := tt.Find("Video Stage")
	if !okStage {
		t.Fatal("Video Stage not found")
	}
	if stageRect.X != 0 || stageRect.Y != 0 || math.Abs(float64(stageRect.W-874)) > 0.5 || math.Abs(float64(stageRect.H-402)) > 0.5 {
		t.Fatalf("mobile stage rect = %+v, want full-bleed (0, 0, 874, 402)", stageRect)
	}

	// 2. Opening sidebar drawer on mobile prevents controls auto-hide even after 6s; closing resumes 4.5s auto-hide.
	ctrl.Show(appuib.SidebarPlaylist)
	tt.Frame()
	tt.Advance(6000 * time.Millisecond)
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected mobile controls not to auto-hide while sidebar drawer is open")
	}

	ctrl.HideAll()
	tt.Frame()
	tt.Advance(3500 * time.Millisecond)
	tt.Frame()
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected mobile controls still visible 3.5s after closing sidebar")
	}
	tt.Advance(1200 * time.Millisecond)
	tt.Frame()
	if mw.controlsVisible.Peek() {
		t.Fatal("expected mobile controls to auto-hide 4.5s after closing sidebar while playing")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMobileOSCHidesDesktopSidebarToggleAndZeroBitrateNetworkBadge(t *testing.T) {
	mw, core, cfg, _ := newRealSidebarTestMainWindow(t)
	mw.goos = "ios"
	_ = cfg.Set(config.KeyDisableAnimations, true)
	_ = cfg.Set(config.KeyEnableControlBarAutoHide, false)
	mw.SetEmbeddedHost(nil, nil, nil)
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Duration = 600
		s.Position = 120
		s.IsNetworkResource = true
		s.CacheSpeed = 0
		s.Buffering = false
		s.PausedForCache = false
	})

	tt := ui.NewTester(mw.EmbeddedView(), 951, 669)
	t.Cleanup(tt.Close)
	tt.SetInsets(0, 88, 21, 0)
	tt.Frame()

	// 1. Desktop sidebar toggle [|] is hidden on mobile, while network rate pill stays steadily
	// visible on network streams even when CacheSpeed momentarily drops to 0 between bursts.
	if _, hasSidebar := tt.Find(i18n.T("osc.toggleSidebar")); hasSidebar {
		t.Fatal("expected desktop Toggle Sidebar button hidden on mobile OSC")
	}
	if _, hasNet := tt.Find(i18n.T("osc.network.label")); !hasNet || !tt.HasText("0 B/s") {
		t.Fatalf("expected steady network badge on active network stream (no disappear/reappear flicker), texts=%v", tt.Texts())
	}

	// 2. When actively transferring (CacheSpeed > 0), network speed pill updates live throughput
	// and opens inside the unified mobile right-side floating glass drawer.
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL = "https://cdn.example.com/movie.m3u8"
		s.CacheSpeed = 2 * 1024 * 1024
	})
	tt.Frame()
	if _, hasNet := tt.Find(i18n.T("osc.network.label")); !hasNet || !tt.HasText("2.00 MiB/s") {
		t.Fatalf("expected active network throughput pill on mobile OSC, texts=%v", tt.Texts())
	}
	if err := tt.Click(i18n.T("osc.network.label")); err != nil {
		t.Fatalf("click network pill: %v", err)
	}
	tt.Frame()
	if _, hasDrawer := tt.Find("Mobile Sheet Surface"); !hasDrawer {
		t.Fatal("expected mobile right-side drawer when clicking network rate pill")
	}
	if _, hasNetPanel := tt.Find("Network Info Popover"); !hasNetPanel || !tt.HasText("cdn.example.com") {
		t.Fatalf("expected shared Network Info Popover inside mobile right drawer, texts=%v", tt.Texts())
	}

	// 3. Dropping back to 0 B/s between bursts must NOT dismiss the open network drawer or hide the pill.
	core.Info.Update(func(s *player.Snapshot) {
		s.CacheSpeed = 0
		s.Buffering = false
		s.PausedForCache = false
	})
	tt.Frame()
	if _, hasNet := tt.Find(i18n.T("osc.network.label")); !hasNet {
		t.Fatal("expected network pill to remain steadily visible when CacheSpeed drops to 0 between bursts")
	}
	if !mw.networkPopoverOpen.Peek() {
		t.Fatal("expected open network drawer to remain open when CacheSpeed briefly drops to 0")
	}

	// 4. Switching to local file hides the network pill and closes the drawer cleanly.
	core.Info.Update(func(s *player.Snapshot) {
		s.IsNetworkResource = false
		s.CurrentURL = "/tmp/local.mp4"
	})
	tt.Frame()
	if _, hasNet := tt.Find(i18n.T("osc.network.label")); hasNet {
		t.Fatal("expected network pill hidden on local file playback")
	}
	if mw.networkPopoverOpen.Peek() {
		t.Fatal("expected network drawer closed on local file playback")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
