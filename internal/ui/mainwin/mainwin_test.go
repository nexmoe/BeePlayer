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

func (h *stubSidebarHost) IsAnyShowing() bool {
	for _, v := range h.shown {
		if v {
			return true
		}
	}
	return false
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

	// 2. Row 2 layout geometry: exact left-to-right ordering matching reference screenshot:
	//    Left:  Play/Pause -> Speaker -> Playback Time -> (Optional Chapter)
	//    Right: 1.0x Speed -> Subtitles (CC) -> Settings Gear -> PiP -> Fullscreen -> Right Sidebar Toggle
	playBox, okP := tt.Find("Play or Pause")
	muteBox, okM := tt.Find("Toggle Mute")
	timeBox, okT := tt.Find("Toggle Remaining Time")
	speedBox, okS := tt.Find("Playback Speed")
	_, okA := tt.Find("Aspect Ratio")
	subBox, okSu := tt.Find("Subtitles")
	gearBox, okG := tt.Find("Quick Settings")
	pipBox, okPiP := tt.Find("Picture in Picture")
	fsBox, okFS := tt.Find("Full Screen")
	sbToggleBox, okSB := tt.Find("Toggle Sidebar")
	if !okP || !okM || !okT || !okS || !okSu || !okG || !okPiP || !okFS || !okSB {
		t.Fatalf("missing Row 2 controls: play=%v mute=%v time=%v speed=%v sub=%v gear=%v pip=%v fs=%v sidebar=%v",
			okP, okM, okT, okS, okSu, okG, okPiP, okFS, okSB)
	}
	if okA {
		t.Fatal("expected Aspect Ratio button removed from cinema bottom playback bar")
	}
	if !(playBox.X < muteBox.X && muteBox.X < timeBox.X && timeBox.X < speedBox.X &&
		speedBox.X < subBox.X && subBox.X < gearBox.X && gearBox.X < pipBox.X &&
		pipBox.X < fsBox.X && fsBox.X < sbToggleBox.X) {
		t.Fatalf("unexpected horizontal ordering in Row 2: play=%.1f mute=%.1f time=%.1f speed=%.1f sub=%.1f gear=%.1f pip=%.1f fs=%.1f sb=%.1f",
			playBox.X, muteBox.X, timeBox.X, speedBox.X, subBox.X, gearBox.X, pipBox.X, fsBox.X, sbToggleBox.X)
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
	if !tt.HasText("速度") || !tt.HasText("0.5x – 3x") {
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

	// 2. Titlebar metrics & middle truncation (clean dark-gradient centered-title header)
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

	for _, label := range []string{"Play or Pause", "Toggle Mute", "Toggle Remaining Time", "Playback Speed", "Subtitles", "Quick Settings", "Picture in Picture", "Full Screen", "Toggle Sidebar"} {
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

func TestTitlebarTitleDeadCenterWithAsymmetricInsetsAndSidebar(t *testing.T) {
	mw, core, _, sidebars := newTestMainWindow(t)
	mw.goos = "darwin"
	core.Info.Update(func(snap *player.Snapshot) {
		snap.MediaTitle = "Interstellar.2014.4K.HDR.mkv"
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	// Asymmetric macOS titlebar: 78px traffic lights on left vs 0px system inset (+~32px pin slot) on right.
	tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, Right: 0, Bottom: 38})

	assertTitleDeadCenter := func(label string, minLeftClearance float32) {
		t.Helper()
		headerBox, okH := tt.Find("Window Titlebar")
		titleBox, okT := tt.Find("Window Title")
		if !okH || !okT {
			t.Fatalf("%s: missing header=%v title=%v", label, okH, okT)
		}
		headerCenterX := headerBox.X + headerBox.W/2
		titleCenterX := titleBox.X + titleBox.W/2
		if math.Abs(float64(titleCenterX-headerCenterX)) > 1.0 {
			t.Fatalf("%s: title not mathematically centered: titleCenterX=%.2f headerCenterX=%.2f (header=%+v title=%+v)",
				label, titleCenterX, headerCenterX, headerBox, titleBox)
		}
		if titleBox.X < headerBox.X+minLeftClearance-0.5 {
			t.Fatalf("%s: title overlaps left traffic-light safe zone: titleX=%.2f minLeft=%.2f",
				label, titleBox.X, headerBox.X+minLeftClearance)
		}
	}

	// 1. Sidebar closed (960px full window), pin hidden -> dead-center at 480px.
	assertTitleDeadCenter("macOS full window pin hidden", 78)

	// 2. Pin button visible on right -> still dead-center at 480px.
	mw.SetOnTop(true)
	tt.Frame()
	assertTitleDeadCenter("macOS full window pin visible", 78)

	// 3. Long filename truncates cleanly while remaining dead-center and clearing both traffic lights and pin.
	core.Info.Update(func(snap *player.Snapshot) {
		snap.MediaTitle = "Very.Long.Cinematic.Demonstration.Movie.Title.2026.Remastered.2160p.HEVC.10bit.HDR10Plus.Atmos.mkv"
	})
	tt.Frame()
	assertTitleDeadCenter("macOS long title truncation", 78)
	pinBox, okPin := tt.Find("Float on Top")
	titleBox, _ := tt.Find("Window Title")
	if okPin && titleBox.X+titleBox.W > pinBox.X-2 {
		t.Fatalf("long title overlaps right pin button: titleRight=%.2f pinX=%.2f", titleBox.X+titleBox.W, pinBox.X)
	}

	// 4. Right sidebar open (300px -> Video Stage is 660px): title stays dead-center over Video Stage (330px).
	sidebars.Show(appuib.SidebarPlaylist)
	tt.Frame()
	headerBox, _ := tt.Find("Window Titlebar")
	if math.Abs(float64(headerBox.W-660)) > 1.0 {
		t.Fatalf("expected titlebar scoped to 660px Video Stage when sidebar open, got %.1f", headerBox.W)
	}
	assertTitleDeadCenter("macOS with right sidebar open", 78)

	// 5. Windows/Linux asymmetric right controls (Left: 0, Right: 138 + App Menu on left) -> dead-center too.
	sidebars.HideAll()
	mw.goos = "windows"
	core.Info.Update(func(snap *player.Snapshot) {
		snap.MediaTitle = "Demo Clip"
	})
	tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 32})
	tt.Frame()
	assertTitleDeadCenter("Windows asymmetric right controls", 32)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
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
	t.Run("user opens and closes a drawer in lockstep with the window edge", func(t *testing.T) {
		// Given an 800 DIP video stage and room to add a 300 DIP drawer.
		mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		if err := cfg.Set(config.KeyEnableControlBarAutoHide, false); err != nil {
			t.Fatal(err)
		}
		ctrl.SetTrailingWidth(300)
		fw := &fakeAspectWindow{
			bounds:      mygo.Rectangle{X: 120, Y: 100, Width: 800, Height: 450},
			workArea:    mygo.Rectangle{Width: 1440, Height: 900},
			asyncResize: true,
			liveKnown:   true,
		}
		mw.aspect.hostWin = fw
		tt := ui.NewTester(mw.View, 800, 450)
		t.Cleanup(tt.Close)
		fw.onApply = func(r mygo.Rectangle) { tt.Resize(float32(r.Width), float32(r.Height)) }

		checkFrame := func(width int) {
			t.Helper()
			// Deliver the intermediate geometry the window system reports to MyGo.
			fw.bounds.Width = width
			mw.handleWindowResize(fw)
			tt.Resize(float32(width), 450)
			stage, _ := tt.Find("Video Stage")
			slot, _ := tt.Find("Sidebar Slot")
			revealed := float32(width - 800)
			if stage.W != 800 || slot.W != revealed || slot.X != stage.X+stage.W || stage.W+slot.W != float32(width) {
				t.Fatalf("viewport %d: stage=%+v slot=%+v, want contiguous 800 | %g", width, stage, slot, revealed)
			}
			if revealed > 0 {
				surface, ok := tt.Find("Trailing Sidebar Surface")
				snap := ctrl.TransitionSnapshot()
				if !ok || surface.X != slot.X || surface.W != 300 ||
					math.Abs(float64(snap.Opacity-(0.88+0.12*revealed/300))) > 0.001 {
					t.Fatalf("viewport %d: surface=%+v transition=%+v", width, surface, snap)
				}
			}
		}

		// When the user opens the drawer, then each revealed pixel fills the new window area.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		for _, width := range []int{800, 860, 950, 1040, 1100} {
			checkFrame(width)
		}
		fw.FlushPendingResize()
		if fw.bounds.Width != 1100 || !ctrl.TransitionSnapshot().Settled {
			t.Fatalf("open did not settle at 1100: bounds=%+v sidebar=%+v", fw.bounds, ctrl.TransitionSnapshot())
		}

		// When the user closes it, then the same seam stays fixed until the content is hidden.
		ctrl.HideAll()
		tt.Frame()
		for _, width := range []int{1100, 1000, 880, 800} {
			checkFrame(width)
		}
		fw.FlushPendingResize()
		if _, mounted := tt.Find("Trailing Sidebar"); mounted {
			t.Fatal("closed sidebar is still mounted")
		}
		if fw.bounds.Width != 800 || !ctrl.TransitionSnapshot().Settled || tt.Timers() != 0 {
			t.Fatalf("closed drawer did not go idle at 800: bounds=%+v timers=%d", fw.bounds, tt.Timers())
		}

		// When the user changes direction mid-close, then the window reopens to the same size.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		fw.FlushPendingResize()
		ctrl.HideAll()
		tt.Frame()
		checkFrame(1000)
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		checkFrame(1000)
		fw.FlushPendingResize()
		checkFrame(1100)
		if fw.bounds.Width != 1100 || !ctrl.TransitionSnapshot().Settled || tt.Timers() != 0 {
			t.Fatalf("reopened drawer did not settle at 1100: bounds=%+v timers=%d", fw.bounds, tt.Timers())
		}
		tt.Advance(300 * time.Millisecond)
		if tt.Animating() {
			t.Fatal("drawer left animation ticks after the window and controls settled")
		}
		if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
			t.Fatalf("reactive layout: untracked=%v owned writes=%v", u, ow)
		}
	})
}

func TestSidebarFallsBackWhenWindowManagerDeclinesFrame(t *testing.T) {
	t.Run("user still sees the drawer when the window manager keeps its window tiled", func(t *testing.T) {
		// Given a window manager that can decline the requested size.
		mw, _, _, ctrl := newRealSidebarTestMainWindow(t)
		ctrl.SetTrailingWidth(300)
		fw := &fakeAspectWindow{
			bounds:      mygo.Rectangle{Width: 800, Height: 450},
			workArea:    mygo.Rectangle{Width: 1440, Height: 900},
			asyncResize: true,
		}
		mw.aspect.hostWin = fw
		tt := ui.NewTester(mw.View, 800, 450)
		t.Cleanup(tt.Close)

		// When the user opens the sidebar but the viewport does not grow.
		ctrl.Show(appuib.SidebarPlaylist)
		tt.Frame()
		start, _ := tt.Find("Video Stage")
		if start.W != 800 {
			t.Fatalf("stage while waiting for the native frame = %g, want 800", start.W)
		}
		tt.Advance(450 * time.Millisecond)
		tt.Advance(220 * time.Millisecond)

		// Then the split finishes at the same window size and closes in place.
		stage, _ := tt.Find("Video Stage")
		slot, _ := tt.Find("Sidebar Slot")
		if stage.W != 500 || slot.X != stage.X+stage.W || slot.W != 300 || !ctrl.TransitionSnapshot().Settled {
			t.Fatalf("fallback split = %+v | %+v", stage, slot)
		}
		ctrl.HideAll()
		tt.Frame()
		tt.Advance(180 * time.Millisecond)
		stage, _ = tt.Find("Video Stage")
		if stage.W != 800 || fw.bounds.Width != 800 || !ctrl.TransitionSnapshot().Settled {
			t.Fatalf("fallback close: stage=%+v bounds=%+v", stage, fw.bounds)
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

			// OPEN: Video Stage glides monotonically narrower from winW -> winW-360 with zero jump/reversal.
			ctrl.Show(appuib.SidebarPlaylist)
			tt.Frame()
			prevStageW := float32(tc.winW)
			var seenMidOpen bool
			for step := 0; step < 20; step++ {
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
				if snap.SlotWidth > 10 && snap.SlotWidth < 350 {
					surface, ok := tt.Find("Trailing Sidebar Surface")
					if !ok || surface.X != slot.X || surface.W != 360 {
						t.Fatalf("drawer moved relative to the divider: slot=%+v surface=%+v", slot, surface)
					}
					seenMidOpen = true
				}
			}
			if !seenMidOpen {
				t.Fatalf("expected smooth mid-open width+opacity transition in Case B, snap=%+v", ctrl.TransitionSnapshot())
			}
			if math.Abs(float64(prevStageW-float32(tc.winW-360))) > 1 {
				t.Fatalf("final open Video Stage width = %.2f, want %d", prevStageW, tc.winW-360)
			}
			if tt.Animating() {
				t.Fatal("expected zero animation ticks after Case B open settled")
			}

			// CLOSE: Video Stage glides monotonically wider from winW-360 -> winW with zero jump/reversal.
			ctrl.HideAll()
			tt.Frame()
			var seenMidClose bool
			for step := 0; step < 18; step++ {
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
				if snap.SlotWidth > 10 && snap.SlotWidth < 350 {
					surface, ok := tt.Find("Trailing Sidebar Surface")
					if !ok || surface.X != slot.X || surface.W != 360 {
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

	// Open -> close -> reopen: Video Stage & ui.Video keep identical tree identity (never remounted).
	ctrl.Show(appuib.SidebarPlaylist)
	tt.Advance(300 * time.Millisecond)
	ctrl.HideAll()
	tt.Advance(300 * time.Millisecond)
	ctrl.Show(appuib.SidebarPlaylist)
	tt.Advance(300 * time.Millisecond)

	if mw.videoStage != initialStage {
		t.Fatal("expected Video Stage element identity preserved across sidebar toggles (never remounted)")
	}
	if core.VideoPlayer() != vp {
		t.Fatal("expected VideoPlayer instance unchanged across sidebar toggles")
	}
	if _, ok := tt.Find("Sidebar Slot"); !ok {
		t.Fatal("expected Sidebar Slot permanently mounted after toggles")
	}
	if stage, ok := tt.Find("Video Stage"); !ok || math.Abs(float64(stage.W-800)) > 0.5 {
		t.Fatalf("expected Video Stage stably at 800px after toggles, got %+v ok=%v", stage, ok)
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
	if !core.HandleIINACommand("video-panel") {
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
		"Picture in Picture",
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
					"Picture in Picture":    lay.ShowPIP,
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
			if _, found := tt.Find("Picture in Picture"); found {
				t.Fatal("expected Picture in Picture hidden from bar when sidebar narrows Video Stage to 380px")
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
		for _, forbidden := range []string{"Always on Top", "Picture in Picture", "Playback Speed"} {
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
		"Picture in Picture",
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

func (p *stubPIPController) Enter() error         { p.status = platform.PIPInPIP; return nil }
func (p *stubPIPController) Exit()                { p.exitCalls++; p.status = platform.PIPNotInPIP }
func (p *stubPIPController) Status() platform.PIPStatus { return p.status }
func (p *stubPIPController) Window() *mygo.Window { return nil }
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
	closed    chan struct{}
}

func (b *stubPIPMPVBackend) Start() error                             { return nil }
func (b *stubPIPMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *stubPIPMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *stubPIPMPVBackend) Command([]string, uint64, bool) error     { return nil }
func (b *stubPIPMPVBackend) CommandString(string) error               { return nil }
func (b *stubPIPMPVBackend) Wake()                                    {}
func (b *stubPIPMPVBackend) AddHook(uint64, string, int) error        { return nil }
func (b *stubPIPMPVBackend) ContinueHook(uint64) error                { return nil }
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

	// 2. Hover reveals Close (top-left), Mute + Return to Window (top-right), and Play/Pause (dead center).
	tt.MoveTo(ui.Point{X: 100, Y: 100})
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

	// Verify circular icon-only button geometry & clear bottom-third subtitle zone (y >= 2*H/3 = 150).
	bottomThirdTop := float32(winH) * 2 / 3
	for name, r := range map[string]ui.Rect{
		"Close":            closeRect,
		"Mute":             muteRect,
		"Return to Window": returnRect,
		"Play":             playRect,
	} {
		if math.Abs(float64(r.W-r.H)) > 1.0 || r.W > 48 {
			t.Fatalf("%s button should be a compact circular icon button (no wide text pill), got %+v", name, r)
		}
		if r.Y+r.H > bottomThirdTop {
			t.Fatalf("%s button (bottom=%.1f) intrudes into bottom-third subtitle zone (y>=%.1f)", name, r.Y+r.H, bottomThirdTop)
		}
	}
	if closeRect.X > 20 || closeRect.Y > 20 {
		t.Fatalf("Close button should be in top-left corner, got %+v", closeRect)
	}
	if returnRect.X+returnRect.W < winW-20 || returnRect.Y > 20 {
		t.Fatalf("Return to Window button should be in top-right corner, got %+v", returnRect)
	}
	if muteRect.X+muteRect.W > returnRect.X || muteRect.Y > 20 {
		t.Fatalf("Mute button should sit cleanly to the left of Return to Window in top-right, got mute=%+v return=%+v", muteRect, returnRect)
	}
	centerX := playRect.X + playRect.W/2
	centerY := playRect.Y + playRect.H/2
	if math.Abs(float64(centerX-winW/2)) > 2 || math.Abs(float64(centerY-winH/2)) > 2 {
		t.Fatalf("Play/Pause button should be dead-center, got %+v", playRect)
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
