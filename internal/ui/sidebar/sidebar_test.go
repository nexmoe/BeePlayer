package sidebar

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func openTestConfig(t *testing.T) *config.Store {
	t.Helper()
	store, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return store
}

func newTestCore() *player.Core {
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.Title = "Sample Movie.mkv"
		sn.Duration = 3600
		sn.Position = 120
		sn.Volume = 80
		sn.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo, Title: "Main 4K", Codec: "hevc"}}
		sn.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio, Title: "English 5.1", Lang: "en", Codec: "aac"}}
		sn.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "ass"}}
		sn.SecondSubTracks = sn.SubTracks
		sn.AudioDevices = []model.AudioDevice{{Name: "auto", Desc: "Autoselect device"}, {Name: "coreaudio/BuiltIn", Desc: "Built-in Speakers"}}
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/movies/ep01.mkv", Title: "Episode 1", IsCurrent: true, IsPlaying: true, Duration: 1440},
			{Filename: "/movies/ep02.mkv", Title: "Episode 2", Duration: 1500},
		}
		sn.Chapters = []model.Chapter{
			{Index: 0, Title: "Intro", Time: 0},
			{Index: 1, Title: "Main Story", Time: 90},
		}
		sn.CurrentChapterIndex = 1
	})
	return core
}

func TestControllerUnifiedRightSidebarTabSwitching(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	if ctrl.IsAnyShowing() {
		t.Fatal("expected no sidebar open initially")
	}

	// All panel groups resolve exclusively to the unified right (Trailing) sidebar.
	for _, grp := range []PanelGroup{GroupQuickSettings, GroupPlaylist, GroupPlugins} {
		if ctrl.SideForGroup(grp) != SideTrailing {
			t.Fatalf("expected group %v on SideTrailing, got %v", grp, ctrl.SideForGroup(grp))
		}
	}

	// Even if legacy leading prefs are toggled, every panel group stays unified on SideTrailing.
	if err := cfg.Set(config.KeySidebarPlaylistDisplayAtLeading, true); err != nil {
		t.Fatalf("Set legacy pref: %v", err)
	}
	if ctrl.SideForGroup(GroupPlaylist) != SideTrailing {
		t.Fatal("expected Playlist to remain unified on SideTrailing")
	}

	ctrl.Show(beeui.SidebarVideo)
	if !ctrl.IsShowing(beeui.SidebarVideo) || !ctrl.IsAnyShowing() {
		t.Fatal("expected SidebarVideo to be showing")
	}
	if ctrl.IsShowing(beeui.SidebarAudio) {
		t.Fatal("did not expect SidebarAudio to be showing")
	}

	// Opening Playlist switches inside the single unified right sidebar (replacing Video).
	ctrl.Show(beeui.SidebarPlaylist)
	if !ctrl.IsShowing(beeui.SidebarPlaylist) || ctrl.IsShowing(beeui.SidebarVideo) {
		t.Fatal("expected Playlist to replace Video in the unified right sidebar")
	}

	// Retired SidebarSubtitles safely no-ops without opening a broken sidebar tab,
	// and delegates to SetOnSubtitlesRequested when configured.
	subDelegated := 0
	ctrl.SetOnSubtitlesRequested(func() { subDelegated++ })
	ctrl.Show(beeui.SidebarSubtitles)
	if ctrl.IsShowing(beeui.SidebarSubtitles) || !ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected Show(SidebarSubtitles) not to open a sidebar tab or disturb Playlist")
	}
	ctrl.Toggle(beeui.SidebarSubtitles)
	if subDelegated != 2 {
		t.Fatalf("expected SidebarSubtitles delegate called twice, got %d", subDelegated)
	}
	ctrl.SetOnSubtitlesRequested(nil)

	// Toggling the currently visible tab closes the unified right sidebar.
	ctrl.Toggle(beeui.SidebarPlaylist)
	if ctrl.IsShowing(beeui.SidebarPlaylist) || ctrl.IsAnyShowing() {
		t.Fatal("expected Toggle on active tab to close the unified right sidebar")
	}

	ctrl.Show(beeui.SidebarChapters)
	if !ctrl.IsShowing(beeui.SidebarChapters) {
		t.Fatal("expected Chapters to show in unified right sidebar")
	}

	// Deprecated SidebarLayout safely redirects to SidebarVideo.
	ctrl.Show(beeui.SidebarLayout)
	if !ctrl.IsShowing(beeui.SidebarVideo) {
		t.Fatal("expected Show(SidebarLayout) to redirect to SidebarVideo")
	}
	if ctrl.IsShowing(beeui.SidebarLayout) {
		t.Fatal("did not expect deprecated SidebarLayout to report showing")
	}
	// Toggling deprecated SidebarLayout toggles SidebarVideo cleanly.
	ctrl.Toggle(beeui.SidebarLayout)
	if ctrl.IsAnyShowing() {
		t.Fatal("expected Toggle(SidebarLayout) while Video is open to close sidebar")
	}
	ctrl.Toggle(beeui.SidebarLayout)
	if !ctrl.IsShowing(beeui.SidebarVideo) {
		t.Fatal("expected Toggle(SidebarLayout) while closed to open SidebarVideo")
	}

	ctrl.HideAll()
	if ctrl.IsAnyShowing() {
		t.Fatal("expected HideAll to close the unified right sidebar")
	}
}

func TestControllerWidthPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ctrl := New(nil, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	// Width clamping & persistence (min: 240, max: 560).
	ctrl.SetLeadingWidth(310)
	ctrl.SetTrailingWidth(999) // clamped to SidebarMaxWidth (560)
	if ctrl.LeadingWidth() != 310 {
		t.Fatalf("leadingWidth = %v, want 310", ctrl.LeadingWidth())
	}
	if ctrl.TrailingWidth() != SidebarMaxWidth {
		t.Fatalf("trailingWidth = %v, want %v (clamped)", ctrl.TrailingWidth(), SidebarMaxWidth)
	}

	// Re-open store and verify widths persisted.
	cfg2, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctrl2 := New(nil, cfg2, nil, beeui.AppActions{})
	t.Cleanup(ctrl2.Close)
	if ctrl2.LeadingWidth() != 310 || ctrl2.TrailingWidth() != SidebarMaxWidth {
		t.Fatalf("reloaded widths = (%v, %v), want (310, %v)", ctrl2.LeadingWidth(), ctrl2.TrailingWidth(), SidebarMaxWidth)
	}
}

func TestDockedSplitLayoutAndDragToResize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	core := newTestCore()
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	const winW float32 = 1200
	const winH float32 = 720

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, winW, winH)
	t.Cleanup(tt.Close)

	// Closed: Video Stage occupies full window width.
	stageRect, ok := tt.Find("Video Stage")
	if !ok {
		t.Fatal("expected Video Stage rect")
	}
	if stageRect.W != winW {
		t.Fatalf("closed Video Stage width = %v, want %v", stageRect.W, winW)
	}

	// Open sidebar: smoothly animates width from 0 -> SidebarDefaultWidth, then settles with zero idle timers.
	ctrl.Show(beeui.SidebarVideo)
	tt.Advance(60 * time.Millisecond)
	midRect, ok := tt.Find("Trailing Sidebar")
	if !ok {
		t.Fatal("expected Trailing Sidebar during open animation")
	}
	if midRect.W <= 0 || midRect.W >= SidebarDefaultWidth {
		t.Fatalf("expected mid-open animated sidebar width in (0, %v), got %v", SidebarDefaultWidth, midRect.W)
	}
	tt.Advance(600 * time.Millisecond)

	stageRect, ok = tt.Find("Video Stage")
	if !ok {
		t.Fatal("expected Video Stage rect when sidebar open")
	}
	sbRect, ok := tt.Find("Trailing Sidebar")
	if !ok {
		t.Fatal("expected Trailing Sidebar rect")
	}
	if sbRect.W != SidebarDefaultWidth || sbRect.H != winH || sbRect.Y != 0 || sbRect.X+sbRect.W != winW {
		t.Fatalf("docked sidebar rect = %+v, want X=%v Y=0 W=%v H=%v", sbRect, winW-SidebarDefaultWidth, SidebarDefaultWidth, winH)
	}
	if stageRect.W != winW-SidebarDefaultWidth {
		t.Fatalf("open Video Stage width = %v, want %v", stageRect.W, winW-SidebarDefaultWidth)
	}
	if timers := tt.Timers(); timers != 0 {
		t.Fatalf("expected 0 idle timers after open animation settled, got %d", timers)
	}

	// Hovering left-edge resize handle shows horizontal column-resize cursor.
	handleRect, ok := tt.Find("Resize Trailing Sidebar")
	if !ok {
		t.Fatal("expected Resize Trailing Sidebar handle")
	}
	if handleRect.W < 6 || handleRect.W > 8 || handleRect.H != winH {
		t.Fatalf("resize handle rect = %+v, want W in [6,8] and H=%v", handleRect, winH)
	}
	if err := tt.Hover("Resize Trailing Sidebar"); err != nil {
		t.Fatalf("Hover resize handle: %v", err)
	}
	if tt.Cursor() != s.CursorResizeColumn {
		t.Fatalf("cursor over resize handle = %v, want CursorResizeColumn", tt.Cursor())
	}

	// Drag left by 100px -> widens sidebar from 360 to 460 and shrinks Video Stage to 740,
	// with multi-step moves verifying zero jitter.
	startPt := ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.PressButton(startPt, 0, 1)
	tt.MoveTo(ui.Point{X: startPt.X - 40, Y: winH / 2})
	tt.Frame()
	if got := ctrl.TrailingWidth(); got != 400 {
		t.Fatalf("mid-drag width = %v, want 400", got)
	}
	tt.MoveTo(ui.Point{X: startPt.X - 100, Y: winH / 2})
	tt.Frame()
	if got := ctrl.TrailingWidth(); got != 460 {
		t.Fatalf("drag-left width = %v, want 460", got)
	}
	tt.ReleaseButton(ui.Point{X: startPt.X - 100, Y: winH / 2}, 0)
	tt.Frame()

	stageRect, _ = tt.Find("Video Stage")
	sbRect, _ = tt.Find("Trailing Sidebar")
	if sbRect.W != 460 || stageRect.W != winW-460 {
		t.Fatalf("after drag left: stageW=%v sbW=%v, want (%v, 460)", stageRect.W, sbRect.W, winW-460)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != 460 {
		t.Fatalf("persisted KeyTrailingSidebarWidth = %d, want 460", got)
	}

	// Drag right by 140px -> narrows sidebar from 460 to 320 and expands Video Stage to 880.
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X + 140, Y: winH / 2})
	stageRect, _ = tt.Find("Video Stage")
	sbRect, _ = tt.Find("Trailing Sidebar")
	if ctrl.TrailingWidth() != 320 || sbRect.W != 320 || stageRect.W != winW-320 {
		t.Fatalf("after drag right: ctrlW=%v sbW=%v stageW=%v, want (320, 320, %v)", ctrl.TrailingWidth(), sbRect.W, stageRect.W, winW-320)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != 320 {
		t.Fatalf("persisted KeyTrailingSidebarWidth = %d, want 320", got)
	}

	// Drag far left -> clamped at SidebarMaxWidth (560).
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X - 500, Y: winH / 2})
	if ctrl.TrailingWidth() != SidebarMaxWidth {
		t.Fatalf("drag past max width = %v, want %v", ctrl.TrailingWidth(), SidebarMaxWidth)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != int(SidebarMaxWidth) {
		t.Fatalf("persisted max width = %d, want %d", got, int(SidebarMaxWidth))
	}

	// Drag far right -> clamped at SidebarMinWidth (240).
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X + 500, Y: winH / 2})
	if ctrl.TrailingWidth() != SidebarMinWidth {
		t.Fatalf("drag past min width = %v, want %v", ctrl.TrailingWidth(), SidebarMinWidth)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != int(SidebarMinWidth) {
		t.Fatalf("persisted min width = %d, want %d", got, int(SidebarMinWidth))
	}

	// Narrow window (800px): dragging far left caps width at 55% of window width (440px).
	tt.Resize(800, winH)
	tt.Frame()
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X - 400, Y: winH / 2})
	if ctrl.TrailingWidth() != 440 {
		t.Fatalf("narrow window 55%% cap width = %v, want 440", ctrl.TrailingWidth())
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != 440 {
		t.Fatalf("persisted 55%% capped width = %d, want 440", got)
	}

	// Close sidebar: smoothly animates shut, unmounts cleanly, restores full Video Stage width, and leaves 0 idle timers.
	ctrl.HideAll()
	tt.Advance(50 * time.Millisecond)
	closingRect, ok := tt.Find("Trailing Sidebar")
	if !ok || closingRect.W <= 0 || closingRect.W >= 440 {
		t.Fatalf("expected mid-close animated sidebar width in (0, 440), ok=%v rect=%+v", ok, closingRect)
	}
	tt.Advance(400 * time.Millisecond)
	if _, stillVisible := tt.Find("Trailing Sidebar"); stillVisible {
		t.Fatal("expected Trailing Sidebar unmounted after close animation settled")
	}
	stageRect, _ = tt.Find("Video Stage")
	if stageRect.W != 800 {
		t.Fatalf("closed Video Stage width = %v, want 800", stageRect.W)
	}
	if timers := tt.Timers(); timers != 0 {
		t.Fatalf("expected 0 idle timers after close animation settled, got %d", timers)
	}

	// Re-open config store and verify dragged width persisted on disk.
	cfg2, err := config.OpenStore(path)
	if err != nil {
		t.Fatalf("reopen config: %v", err)
	}
	ctrl2 := New(nil, cfg2, nil, beeui.AppActions{})
	t.Cleanup(ctrl2.Close)
	if ctrl2.TrailingWidth() != 440 {
		t.Fatalf("reloaded TrailingWidth = %v, want 440", ctrl2.TrailingWidth())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestSidebarRenderAllPanesAndInteractions(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()

	// Create a real temp plugin dir with a sidebarTab plugin for Plugins pane testing.
	plugDir := t.TempDir()
	bundleDir := filepath.Join(plugDir, "demo.iinaplugin")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"Demo Panel","identifier":"com.bee.demo","version":"1.0.0","author":{"name":"Bee"},"entry":"index.js","sidebarTab":{"name":"Demo Tab"}}`
	if err := os.WriteFile(filepath.Join(bundleDir, "Info.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "index.js"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	pm, err := plugin.NewManager(plugDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatalf("plugin.NewManager: %v", err)
	}
	t.Cleanup(func() { _ = pm.Close() })
	if err := pm.Enable("com.bee.demo"); err != nil {
		t.Fatalf("plugin.Enable: %v", err)
	}

	var cropCalled, devToolCalled bool
	var devToolPluginID string
	actions := beeui.AppActions{
		EnterInteractiveCrop: func(*player.Core) { cropCalled = true },
		OpenPluginDevTool: func(id string) {
			devToolCalled = true
			devToolPluginID = id
		},
	}

	ctrl := New(core, cfg, pm, actions)
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarVideo)

	testWV := &ui.TestWebView{}
	ctrl.AttachNativeWebView("com.bee.demo", testWV)

	// Verify RenderLeading() is a no-op even when a sidebar tab is showing.
	ttLeadingOnly := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ctrl.RenderLeading()
		})
	}, 800, 600)
	if len(ttLeadingOnly.Texts()) != 0 {
		t.Fatalf("expected RenderLeading() to be a no-op, got texts: %v", ttLeadingOnly.Texts())
	}
	ttLeadingOnly.Close()

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderLeading()
			ctrl.RenderTrailing()
		})
	}, 1100, 760)
	t.Cleanup(tt.Close)

	// Verify Video pane rendered in unified Trailing Sidebar and Leading Sidebar is absent.
	if tt.HasText("Leading Sidebar") {
		t.Fatalf("did not expect Leading Sidebar to render: %v", tt.Texts())
	}
	if !tt.HasText("Trailing Sidebar") || !tt.HasText("Video") || !tt.HasText("<None>") || !tt.HasText("Aspect Ratio") {
		t.Fatalf("missing expected sidebar texts: %v", tt.Texts())
	}
	if got := formatTrackRow(model.Track{ID: 1, Codec: "h264", DemuxW: 1280, DemuxH: 720, DemuxFPS: 30, Default: true}); got != "No Title (h264, 1280×720, 30fps, Default)" {
		t.Fatalf("formatTrackRow = %q, want %q", got, "No Title (h264, 1280×720, 30fps, Default)")
	}

	// Click Interactive Crop button.
	if err := tt.Click("Interactive Crop"); err != nil {
		t.Fatalf("Click Interactive Crop: %v", err)
	}
	if !cropCalled {
		t.Fatal("expected EnterInteractiveCrop action to fire")
	}

	// Switch to Audio tab via unified header pill.
	if err := tt.Click("Audio"); err != nil {
		t.Fatalf("Click Audio: %v", err)
	}
	if !tt.HasText("Audio Equalizer") || !tt.HasText("Audio Delay") {
		t.Fatalf("expected Audio pane controls, got %v", tt.Texts())
	}

	// Verify right sidebar has NO Subtitles tab (retired to Quick Settings Popover).
	if tt.HasText("Subtitles") {
		t.Fatalf("did not expect retired Subtitles tab in right sidebar: %v", tt.Texts())
	}
	if _, found := tt.Find("Subtitles"); found {
		t.Fatal("expected no Subtitles button in right sidebar header")
	}

	// Verify deprecated Layout tab and legacy material/compact/position controls are completely gone.
	for _, deprecated := range []string{"Layout", "Liquid Glass", "Compact UI", "Compact Interface", "OSC Layout", "Sidebar Position"} {
		if tt.HasText(deprecated) {
			t.Fatalf("did not expect deprecated control %q in sidebar: %v", deprecated, tt.Texts())
		}
	}

	// Legacy callers passing SidebarLayout safely redirect to the Video pane.
	ctrl.Show(beeui.SidebarLayout)
	tt.Frame()
	if !tt.HasText("Aspect Ratio") || tt.HasText("Liquid Glass") {
		t.Fatalf("expected Show(SidebarLayout) to render Video pane, got %v", tt.Texts())
	}

	// Switch directly to Playlist inside the unified right sidebar via header pill.
	if err := tt.Click("Playlist"); err != nil {
		t.Fatalf("Click Playlist: %v", err)
	}
	if !tt.HasText("Episode 1") {
		t.Fatalf("expected playlist items in unified right sidebar, got %v", tt.Texts())
	}

	// Switch directly to Chapters inside the unified right sidebar via header pill.
	if err := tt.Click("Chapters"); err != nil {
		t.Fatalf("Click Chapters: %v", err)
	}
	if !tt.HasText("Main Story") {
		t.Fatalf("expected chapter list rendered, got %v", tt.Texts())
	}

	// Switch to Plugins tab via unified header pill and verify WebView + DevTool button.
	if err := tt.Click("Plugins"); err != nil {
		t.Fatalf("Click Plugins: %v", err)
	}
	if !tt.HasText("Demo Tab") {
		t.Fatalf("expected plugin tab name, got %v", tt.Texts())
	}
	if err := tt.Click("DevTool"); err != nil {
		t.Fatalf("Click DevTool: %v", err)
	}
	if !devToolCalled || devToolPluginID != "com.bee.demo" {
		t.Fatalf("expected DevTool callback for com.bee.demo, got (%v, %q)", devToolCalled, devToolPluginID)
	}

	// Check reactive graph hygiene!
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestSidebarMouseWheelScrollAndTranslucentControls(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	// Verify translucent sidebar control tokens are never solid black.
	if cinemaSidebarTokens.inputBg.A == 0 || cinemaSidebarTokens.inputBg.A >= 80 {
		t.Fatalf("expected translucent sidebar inputBg, got %+v", cinemaSidebarTokens.inputBg)
	}
	if cinemaSidebarTokens.inputHoverBg.A <= cinemaSidebarTokens.inputBg.A {
		t.Fatalf("expected inputHoverBg more visible than inputBg: %+v vs %+v", cinemaSidebarTokens.inputHoverBg, cinemaSidebarTokens.inputBg)
	}

	ctrl.Show(beeui.SidebarAudio)

	// Render inside a short window (420px tall) so the Audio pane overflows and must scroll.
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 900, 420)
	t.Cleanup(tt.Close)

	scrollRect, ok := tt.Find("Sidebar Quick Settings Scroll")
	if !ok {
		t.Fatal("expected Sidebar Quick Settings Scroll container")
	}
	if scrollRect.H <= 0 || scrollRect.H >= 420 {
		t.Fatalf("expected scroll container height bounded below window height 420, got %+v", scrollRect)
	}

	scrollState := ctrl.scrollStateForQuickTab(beeui.SidebarAudio)
	if scrollState.MaxY() <= 0 {
		t.Fatalf("expected Audio pane to overflow vertically in 420px window, got MaxY=%v", scrollState.MaxY())
	}
	if scrollState.Y() != 0 {
		t.Fatalf("expected initial scroll Y=0, got %v", scrollState.Y())
	}

	// Send mouse wheel / trackpad scroll down over the sidebar scroll viewport.
	center := ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}
	tt.Scroll(center, 0, 120)
	if scrollState.Y() <= 0 {
		t.Fatalf("expected mouse-wheel scroll down to advance sidebar scroll Y > 0, got %v", scrollState.Y())
	}

	// Scroll back up to top.
	scrolledY := scrollState.Y()
	tt.Scroll(center, 0, -scrolledY)
	if scrollState.Y() >= scrolledY {
		t.Fatalf("expected mouse-wheel scroll up to decrease sidebar scroll Y from %v, got %v", scrolledY, scrollState.Y())
	}

	// Scroll down to bring Audio Delay Stepper and Audio EQ Preset into the 420px viewport and interact with them.
	tt.Scroll(center, 0, 360)

	// Verify translucent sidebarStepper increments and decrements Audio Delay cleanly.
	if err := tt.Click("Audio Delay Stepper Increment"); err != nil {
		t.Fatalf("Click Audio Delay Stepper Increment: %v", err)
	}
	if !tt.HasText("+0.05s") {
		t.Fatalf("expected Audio Delay to increment to +0.05s, texts=%v", tt.Texts())
	}
	if err := tt.Click("Audio Delay Stepper Decrement"); err != nil {
		t.Fatalf("Click Audio Delay Stepper Decrement: %v", err)
	}
	if !tt.HasText("+0.00s") {
		t.Fatalf("expected Audio Delay to decrement back to +0.00s, texts=%v", tt.Texts())
	}

	// Verify translucent sidebarSelect popup opens and updates selection cleanly.
	if err := tt.Click("Audio EQ Preset"); err != nil {
		t.Fatalf("Click Audio EQ Preset select: %v", err)
	}
	if err := tt.Click("Rock"); err != nil {
		t.Fatalf("Click Rock option: %v", err)
	}
	if !tt.HasText("Rock") {
		t.Fatalf("expected Audio EQ Preset trigger to display Rock, texts=%v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestFilterPlaylistItems(t *testing.T) {
	items := []model.PlaylistItem{
		{Filename: "/a/Movie_01.mkv", Title: "Alpha"},
		{Filename: "/a/Movie_02.mkv", Title: "Beta"},
		{Filename: "/a/Gamma.mp4"},
	}
	got := FilterPlaylistItems(items, "gam")
	if len(got) != 1 || got[0].Index != 2 {
		t.Fatalf("FilterPlaylistItems(gam) = %+v, want index 2", got)
	}
	all := FilterPlaylistItems(items, "")
	if len(all) != 3 {
		t.Fatalf("FilterPlaylistItems('') len = %d, want 3", len(all))
	}
}

func TestSidebarAlignedHeaderAndImmediateDragResize(t *testing.T) {
	t.Run("user opens an aligned drawer and drags its divider with immediate feedback", func(t *testing.T) {
		// Given a 38 DIP custom titlebar and an 800 DIP viewport.
		cfg := openTestConfig(t)
		ctrl := New(newTestCore(), cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
				ctrl.RenderTrailing()
			})
		}, 800, 450)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 38})

		// When the user opens the sidebar, then its first control aligns below
		// the titlebar and the clipped panel stays flush with the video stage.
		ctrl.Show(beeui.SidebarVideo)
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
		slot, _ := tt.Find("Sidebar Slot")
		surface, _ := tt.Find("Trailing Sidebar Surface")
		header, ok := tt.Find("Close Sidebar")
		if !ok || (header.Y < 38 || header.Y > 42) || surface.X != slot.X || surface.W != SidebarDefaultWidth ||
			slot.W <= 0 || slot.W >= surface.W || slot.X+slot.W != 800 {
			t.Fatalf("partially revealed drawer: header=%+v surface=%+v slot=%+v", header, surface, slot)
		}
		tt.Advance(220 * time.Millisecond)

		// When the user drags the divider 60 DIPs left, then the split responds
		// on the same frame without advancing the animation clock.
		handle, ok := tt.Find("Resize Trailing Sidebar")
		if !ok {
			t.Fatal("missing divider resize handle")
		}
		start := ui.Point{X: handle.X + 3, Y: 225}
		end := ui.Point{X: start.X - 60, Y: start.Y}
		tt.PressButton(start, 0, 1)
		tt.MoveTo(end)
		tt.Frame()
		stage, _ := tt.Find("Video Stage")
		slot, _ = tt.Find("Sidebar Slot")
		if stage.W != 380 || slot.X != stage.X+stage.W || slot.W != 420 {
			t.Fatalf("split lagged the pointer: stage=%+v slot=%+v", stage, slot)
		}
		tt.ReleaseButton(end, 0)

		// When the user closes the drawer, then its content remains only while
		// the slot is visible and the animation clock goes idle afterward.
		ctrl.HideAll()
		tt.Frame()
		tt.Advance(80 * time.Millisecond)
		if _, ok := tt.Find("Trailing Sidebar"); !ok {
			t.Fatal("sidebar content vanished before its slot closed")
		}
		tt.Advance(180 * time.Millisecond)
		if _, ok := tt.Find("Trailing Sidebar"); ok || tt.Timers() != 0 || tt.Animating() {
			t.Fatalf("closed sidebar still mounted or animating: mounted=%v timers=%d", ok, tt.Timers())
		}
		if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
			t.Fatalf("reactive layout: untracked=%v owned writes=%v", u, ow)
		}
	})
}

func TestUserChoosesPlaylistMetadataIndependently(t *testing.T) {
	for _, mode := range []struct {
		name       string
		compact    bool
		key, other config.Key
	}{
		{"user hides metadata in the main playlist", false, config.KeyPlaylistShowMetadata, config.KeyPlaylistShowMetadataInMusicMode},
		{"user hides metadata in the Music Mode playlist", true, config.KeyPlaylistShowMetadataInMusicMode, config.KeyPlaylistShowMetadata},
	} {
		t.Run(mode.name, func(t *testing.T) {
			// Given a playlist containing a tagged track.
			cfg, _ := config.OpenStore("")
			snap := ui.NewSignalFunc(player.Snapshot{Playlist: []model.PlaylistItem{
				{Filename: "/media/track.flac", Title: "Tagged Track", Artist: "Tagged Artist", Duration: 71},
			}}, nil)
			tt := ui.NewTester(func() { RenderPlaylistPanel(nil, cfg, beeui.AppActions{}, snap, mode.compact) }, 360, 360)
			defer tt.Close()
			if !tt.HasText("Tagged Track") || !tt.HasText("Tagged Artist · 01:11") {
				t.Fatalf("initial playlist text = %v", tt.Texts())
			}
			// When the other playlist's preference changes, metadata still appears here.
			if err := cfg.Set(mode.other, false); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("Tagged Track") {
				t.Fatal("other playlist preference changed this playlist")
			}
			// Then switching this playlist to filenames hides its title, artist and duration.
			if err := cfg.Set(mode.key, false); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("track.flac") || tt.HasText("Tagged Track") || tt.HasText("Tagged Artist") || tt.HasText("01:11") {
				t.Fatalf("metadata-off playlist text = %v", tt.Texts())
			}
		})
	}
}
