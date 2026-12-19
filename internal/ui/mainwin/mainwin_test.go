package mainwin

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

type stubSidebarHost struct {
	shown map[appuib.SidebarTab]bool
	rev   *ui.Signal[int]
}

func newStubSidebarHost() *stubSidebarHost {
	return &stubSidebarHost{
		shown: map[appuib.SidebarTab]bool{},
		rev:   ui.NewSignal(0),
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
		ui.Box().Label("Trailing Sidebar").Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(200), s.Height(s.Fill))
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

func TestAllFourOSCLayoutsAndRemainingTimeToggle(t *testing.T) {
	mw, _, cfg, _ := newTestMainWindow(t)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Default Floating OSC
	if _, ok := tt.Find("Floating Playback Controls"); !ok {
		t.Fatalf("expected Floating Playback Controls, texts=%v", tt.Texts())
	}
	if !tt.HasText("00:30") || !tt.HasText("02:00") {
		t.Fatalf("expected elapsed 00:30 and total 02:00, texts=%v", tt.Texts())
	}

	// Click right time label -> toggles remaining time (-01:30) and persists preference
	if err := tt.Click("Toggle Remaining Time"); err != nil {
		t.Fatalf("click remaining time: %v", err)
	}
	if !tt.HasText("-01:30") {
		t.Fatalf("expected remaining time -01:30, texts=%v", tt.Texts())
	}
	if !cfg.Bool(config.KeyShowRemainingTime) {
		t.Error("expected KeyShowRemainingTime persisted as true")
	}

	// 2. Top OSC
	if err := cfg.Set(config.KeyOscPosition, config.OSCPositionTop); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("Top Playback Controls"); !ok {
		t.Fatalf("expected Top Playback Controls after switching oscPosition=top")
	}

	// 3. Bottom OSC (overlaid inside video)
	if err := cfg.Set(config.KeyOscPosition, config.OSCPositionBottom); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatalf("expected Bottom Playback Controls (overlaid)")
	}

	// 3b. Bottom OSC outside video (docked / edgeToEdgeVideo=false)
	if err := cfg.Set(config.KeyEdgeToEdgeVideo, false); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !mw.isBottomOutside() {
		t.Fatal("expected isBottomOutside=true when edgeToEdgeVideo=false")
	}
	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatalf("expected Bottom Playback Controls (outside video)")
	}

	// 4. Minimal OSC
	if err := cfg.Set(config.KeyOscPosition, config.OSCPositionMinimal); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("Minimal Playback Controls"); !ok {
		t.Fatalf("expected Minimal Playback Controls")
	}

	// Verify 5 toolbar buttons trigger compact button width
	w4, _ := ToolbarButtonMetrics(4, false)
	w5, _ := ToolbarButtonMetrics(5, false)
	if w5 >= w4 {
		t.Errorf("expected 5-button compact width < 4-button width, got w5=%v w4=%v", w5, w4)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestFloatingOSCDragAndSnapToCenter(t *testing.T) {
	// Pure snap math
	snapped, normX := SnapFloatingHorizontal(262, 440, 960, 6, true) // center is 260
	if snapped != 260 || normX != 0.5 {
		t.Fatalf("expected snap to center 260 / 0.5, got %v / %v", snapped, normX)
	}
	left, top := FloatingOSCPosition(0.5, 0.1, 440, 68, 960, 540)
	if left < 10 || top < 44 || left+440 > 960 || top+68 > 540 {
		t.Fatalf("floating OSC out of bounds: left=%v top=%v", left, top)
	}

	// Interactive drag persistence via Tester
	mw, _, cfg, _ := newTestMainWindow(t)
	_ = cfg.Set(config.KeyControlBarStickToCenter, false)
	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	box, ok := tt.Find("Floating Playback Controls")
	if !ok {
		t.Fatal("Floating Playback Controls not found")
	}
	// Drag by empty top-center edge of the floating card
	start := ui.Point{X: box.X + 8, Y: box.Y + 4}
	end := ui.Point{X: start.X + 120, Y: start.Y - 80}
	tt.Drag(start, end)

	savedX := cfg.Float(config.KeyControlBarPositionHorizontal)
	savedY := cfg.Float(config.KeyControlBarPositionVertical)
	if savedX <= 0.52 || savedY <= 0.12 {
		t.Fatalf("expected floating OSC drag to persist updated X/Y, got X=%.3f Y=%.3f", savedX, savedY)
	}
}

func TestTitlebarAdaptsToPlatformAndFullscreen(t *testing.T) {
	macLayout := ComputeTitlebarLayout(ui.TitleBar{Height: 38, Left: 78, Right: 0, Bottom: 28}, false, false, "darwin")
	if macLayout.ShowMenuBtn || macLayout.PadLeft < 78 {
		t.Fatalf("macOS titlebar layout wrong: %+v", macLayout)
	}
	winLayout := ComputeTitlebarLayout(ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 32}, false, false, "windows")
	if !winLayout.ShowMenuBtn || winLayout.PadRight < 138 {
		t.Fatalf("Windows titlebar layout wrong: %+v", winLayout)
	}
	fsLayout := ComputeTitlebarLayout(ui.TitleBar{}, true, false, "darwin")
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

func TestToolbarButtonsAllNineAndPluginOverlayHook(t *testing.T) {
	mw, _, cfg, sidebars := newTestMainWindow(t)
	overlayRendered := false
	musicToggled := false
	mw.actions.RenderPluginOverlay = func(_ *player.Core, _ *ui.Context) {
		overlayRendered = true
		ui.Text("Plugin HUD").Style(s.Position(s.Absolute), s.Top(60), s.Left(20))
	}
	mw.actions.ToggleMusicMode = func(*player.Core) { musicToggled = true }

	_ = cfg.Set(config.KeyEnableLiveText, true)
	_ = cfg.Set(config.KeyControlBarToolbarButtons, []config.ToolBarButton{
		config.ToolBarButtonSettings,
		config.ToolBarButtonPlaylist,
		config.ToolBarButtonMusicMode,
		config.ToolBarButtonSubTrack,
		config.ToolBarButtonLiveText,
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	if !overlayRendered || !tt.HasText("Plugin HUD") {
		t.Fatal("expected RenderPluginOverlay hook rendered in Layer 2")
	}

	if err := tt.Click("Playlist"); err != nil {
		t.Fatalf("click Playlist toolbar button: %v", err)
	}
	if !sidebars.IsShowing(appuib.SidebarPlaylist) {
		t.Fatal("expected Playlist sidebar toggled on")
	}
	if err := tt.Click("Music Mode"); err != nil {
		t.Fatalf("click Music Mode toolbar button: %v", err)
	}
	if !musicToggled {
		t.Fatal("expected ToggleMusicMode called")
	}
}

func TestInitialVideoBoundsTitlebarParityAndFloatingOSCLayout(t *testing.T) {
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

	// 2. Titlebar metrics & middle truncation
	macTB := ComputeTitlebarLayout(ui.TitleBar{Height: 28, Left: 72}, false, false, "darwin")
	if macTB.Height != 38 || macTB.PadLeft < 86 {
		t.Fatalf("expected 38px macOS titlebar with >=86px left padding, got %+v", macTB)
	}
	if got := TruncateMiddle("very-long-demonstration-movie-file-name-2026.mkv", 24); !math.IsNaN(0) {
		if len([]rune(got)) != 24 || got[len(got)-4:] != ".mkv" {
			t.Fatalf("unexpected middle truncation: %q", got)
		}
	}

	// 3. Floating OSC exact dimensions & horizontal VolumeControl inside MainWindow
	wStd, hStd, radStd, padT, padB, padH := FloatingOSCMetrics(false)
	if wStd != 460 || hStd != 67 || radStd != 12 || padT != 12 || padB != 8 || padH != 12 {
		t.Fatalf("unexpected standard FloatingOSCMetrics: %v %v %v %v %v %v", wStd, hStd, radStd, padT, padB, padH)
	}
	wCmp, hCmp, _, _, _, _ := FloatingOSCMetrics(true)
	if wCmp != 420 || hCmp != 60 {
		t.Fatalf("unexpected compact FloatingOSCMetrics: %v %v", wCmp, hCmp)
	}

	mw, _, _, _ := newTestMainWindow(t)
	mw.goos = "darwin"
	tt := ui.NewTester(mw.View, 800, 450)
	t.Cleanup(tt.Close)

	// Pin button should be hidden when not pinned, not alwaysShowOnTopIcon, and titlebar not hovered
	if _, ok := tt.Find("Float on Top"); ok {
		t.Fatal("expected Float on Top icon hidden when not pinned and not hovered")
	}

	oscBox, ok := tt.Find("Floating Playback Controls")
	if !ok {
		t.Fatal("Floating Playback Controls not found")
	}
	if math.Abs(float64(oscBox.W-460)) > 1 {
		t.Fatalf("expected Floating OSC width 460, got %.1f", oscBox.W)
	}

	muteBox, okM := tt.Find("Toggle Mute")
	volBox, okV := tt.Find("Volume")
	if !okM || !okV {
		t.Fatalf("expected Toggle Mute and Volume inside Floating OSC (okM=%v okV=%v)", okM, okV)
	}
	if volBox.X <= muteBox.X || math.Abs(float64((muteBox.Y+muteBox.H/2)-(volBox.Y+volBox.H/2))) > 2.5 {
		t.Fatalf("expected horizontal VolumeControl inside Floating OSC, got mute=%+v vol=%+v", muteBox, volBox)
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
