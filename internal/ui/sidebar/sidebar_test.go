package sidebar

import (
	"fmt"
	"image/png"
	"math"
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
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func openTestConfig(t *testing.T) *config.Store {
	t.Helper()
	return sidebartest.OpenConfig(t)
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
	for _, grp := range []PanelGroup{GroupTranscript, GroupPlaylist, GroupPlugins} {
		if ctrl.SideForGroup(grp) != SideTrailing {
			t.Fatalf("expected group %v on SideTrailing, got %v", grp, ctrl.SideForGroup(grp))
		}
	}

	// ShowLast defaults to Transcript on first open.
	ctrl.ShowLast()
	if !ctrl.IsShowing(beeui.SidebarTranscript) || !ctrl.IsAnyShowing() {
		t.Fatal("expected ShowLast to open SidebarTranscript by default")
	}
	ctrl.Toggle(beeui.SidebarTranscript)
	if ctrl.IsAnyShowing() {
		t.Fatal("expected Toggle(SidebarTranscript) to close active transcript sidebar")
	}

	// Even if legacy leading prefs are toggled, every panel group stays unified on SideTrailing.
	if err := cfg.Set(config.KeySidebarPlaylistDisplayAtLeading, true); err != nil {
		t.Fatalf("Set legacy pref: %v", err)
	}
	if ctrl.SideForGroup(GroupPlaylist) != SideTrailing {
		t.Fatal("expected Playlist to remain unified on SideTrailing")
	}

	// Retired SidebarVideo and deprecated SidebarLayout have no sidebar TabGroup
	// and delegate to SetOnVideoRequested without opening the sidebar.
	if TabGroup(beeui.SidebarVideo) != GroupNone {
		t.Fatalf("expected TabGroup(SidebarVideo) == GroupNone, got %v", TabGroup(beeui.SidebarVideo))
	}
	if TabGroup(beeui.SidebarLayout) != GroupNone {
		t.Fatalf("expected TabGroup(SidebarLayout) == GroupNone, got %v", TabGroup(beeui.SidebarLayout))
	}
	videoDelegated := 0
	ctrl.SetOnVideoRequested(func() { videoDelegated++ })
	for _, tab := range []beeui.SidebarTab{beeui.SidebarVideo, beeui.SidebarLayout} {
		ctrl.Show(tab)
		if ctrl.IsShowing(tab) || ctrl.IsAnyShowing() {
			t.Fatalf("expected Show(%q) not to open sidebar", tab)
		}
		ctrl.Toggle(tab)
		if ctrl.IsShowing(tab) || ctrl.IsAnyShowing() {
			t.Fatalf("expected Toggle(%q) not to open sidebar", tab)
		}
	}
	if videoDelegated != 4 {
		t.Fatalf("expected SidebarVideo/SidebarLayout delegate called 4 times, got %d", videoDelegated)
	}

	// Opening Playlist displays Playlist cleanly inside the unified right sidebar.
	ctrl.Show(beeui.SidebarPlaylist)
	if !ctrl.IsShowing(beeui.SidebarPlaylist) || !ctrl.IsAnyShowing() {
		t.Fatal("expected SidebarPlaylist to be showing")
	}
	if ctrl.IsShowing(beeui.SidebarVideo) || ctrl.IsShowing(beeui.SidebarAudio) || ctrl.IsShowing(beeui.SidebarLayout) {
		t.Fatal("did not expect retired Video, Audio, or Layout tabs to report showing")
	}

	// Retired SidebarVideo/SidebarLayout requests while Playlist is open still delegate
	// without disturbing the active Playlist panel.
	ctrl.Show(beeui.SidebarVideo)
	ctrl.Toggle(beeui.SidebarLayout)
	if !ctrl.IsShowing(beeui.SidebarPlaylist) || ctrl.IsShowing(beeui.SidebarVideo) {
		t.Fatal("expected Video/Layout requests not to disturb active Playlist panel")
	}
	if videoDelegated != 6 {
		t.Fatalf("expected video delegate called 6 times total, got %d", videoDelegated)
	}
	ctrl.SetOnVideoRequested(nil)

	// Retired SidebarAudio safely no-ops without opening a sidebar tab,
	// and delegates to SetOnAudioRequested when configured.
	if TabGroup(beeui.SidebarAudio) != GroupNone {
		t.Fatalf("expected TabGroup(SidebarAudio) == GroupNone, got %v", TabGroup(beeui.SidebarAudio))
	}
	audioDelegated := 0
	ctrl.SetOnAudioRequested(func() { audioDelegated++ })
	ctrl.Show(beeui.SidebarAudio)
	if ctrl.IsShowing(beeui.SidebarAudio) || !ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected Show(SidebarAudio) not to open a sidebar tab or disturb Playlist")
	}
	ctrl.Toggle(beeui.SidebarAudio)
	if ctrl.IsShowing(beeui.SidebarAudio) || !ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected Toggle(SidebarAudio) not to open a sidebar tab or disturb Playlist")
	}
	if audioDelegated != 2 {
		t.Fatalf("expected SidebarAudio delegate called twice, got %d", audioDelegated)
	}
	ctrl.SetOnAudioRequested(nil)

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

	// Retired SidebarChapters safely no-ops without opening a sidebar tab,
	// and delegates to SetOnChaptersRequested when configured.
	if TabGroup(beeui.SidebarChapters) != GroupNone {
		t.Fatalf("expected TabGroup(SidebarChapters) == GroupNone, got %v", TabGroup(beeui.SidebarChapters))
	}
	chapDelegated := 0
	ctrl.SetOnChaptersRequested(func() { chapDelegated++ })
	ctrl.Show(beeui.SidebarChapters)
	if ctrl.IsShowing(beeui.SidebarChapters) || ctrl.IsAnyShowing() {
		t.Fatal("expected Show(SidebarChapters) not to open the sidebar")
	}
	ctrl.Toggle(beeui.SidebarChapters)
	if ctrl.IsShowing(beeui.SidebarChapters) || ctrl.IsAnyShowing() {
		t.Fatal("expected Toggle(SidebarChapters) not to open the sidebar")
	}
	if chapDelegated != 2 {
		t.Fatalf("expected SidebarChapters delegate called twice, got %d", chapDelegated)
	}
	ctrl.SetOnChaptersRequested(nil)

	ctrl.Show(beeui.SidebarPlaylist)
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

	// Width clamping & persistence (min: 420, max: 1440).
	ctrl.SetLeadingWidth(510)
	ctrl.SetTrailingWidth(2000) // clamped to SidebarMaxWidth (1440)
	if ctrl.LeadingWidth() != 510 {
		t.Fatalf("leadingWidth = %v, want 510", ctrl.LeadingWidth())
	}
	if ctrl.TrailingWidth() != SidebarMaxWidth {
		t.Fatalf("trailingWidth = %v, want %v (clamped)", ctrl.TrailingWidth(), SidebarMaxWidth)
	}

	// Below-minimum width clamps cleanly to SidebarMinWidth (460).
	ctrl.SetLeadingWidth(310)
	if ctrl.LeadingWidth() != SidebarMinWidth {
		t.Fatalf("below-min leadingWidth = %v, want %v", ctrl.LeadingWidth(), SidebarMinWidth)
	}
	ctrl.SetLeadingWidth(510)

	// Re-open store and verify widths persisted.
	cfg2, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctrl2 := New(nil, cfg2, nil, beeui.AppActions{})
	t.Cleanup(ctrl2.Close)
	if ctrl2.LeadingWidth() != 510 || ctrl2.TrailingWidth() != SidebarMaxWidth {
		t.Fatalf("reloaded widths = (%v, %v), want (510, %v)", ctrl2.LeadingWidth(), ctrl2.TrailingWidth(), SidebarMaxWidth)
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
	ctrl.Show(beeui.SidebarPlaylist)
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

	// Hovering left-edge resize handle shows horizontal column-resize cursor;
	// protruding left-rounded edge tab sits flush on the left side of the sidebar divider.
	handleRect, ok := tt.Find("Resize Trailing Sidebar")
	if !ok {
		t.Fatal("expected Resize Trailing Sidebar handle")
	}
	if handleRect.W != resizeHandleHitWidth || handleRect.H != winH {
		t.Fatalf("resize handle rect = %+v, want W=%v and H=%v", handleRect, resizeHandleHitWidth, winH)
	}
	indicatorRect, ok := tt.Find("Sidebar Resize Indicator")
	if !ok {
		t.Fatal("expected protruding Sidebar Resize Indicator half-tab")
	}
	if math.Abs(float64((indicatorRect.X+indicatorRect.W)-sbRect.X)) > 0.5 ||
		math.Abs(float64(indicatorRect.W-collapseTabWidth)) > 0.5 ||
		math.Abs(float64(indicatorRect.H-collapseTabHeight)) > 0.5 {
		t.Fatalf("protruding half-tab rect = %+v, want flush left of sidebar X=%v with size %vx%v",
			indicatorRect, sbRect.X, collapseTabWidth, collapseTabHeight)
	}
	if err := tt.Hover("Resize Trailing Sidebar"); err != nil {
		t.Fatalf("Hover resize handle: %v", err)
	}
	if tt.Cursor() != s.CursorResizeColumn {
		t.Fatalf("cursor over resize handle = %v, want CursorResizeColumn", tt.Cursor())
	}

	// Drag left by 100px -> widens sidebar from 420 to 520 and shrinks Video Stage to 680,
	// with multi-step moves verifying zero jitter.
	startPt := ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.PressButton(startPt, 0, 1)
	tt.MoveTo(ui.Point{X: startPt.X - 40, Y: winH / 2})
	tt.Frame()
	if got := ctrl.TrailingWidth(); got != 460 {
		t.Fatalf("mid-drag width = %v, want 460", got)
	}
	tt.MoveTo(ui.Point{X: startPt.X - 100, Y: winH / 2})
	tt.Frame()
	if got := ctrl.TrailingWidth(); got != 520 {
		t.Fatalf("drag-left width = %v, want 520", got)
	}
	tt.ReleaseButton(ui.Point{X: startPt.X - 100, Y: winH / 2}, 0)
	tt.Frame()

	stageRect, _ = tt.Find("Video Stage")
	sbRect, _ = tt.Find("Trailing Sidebar")
	if sbRect.W != 520 || stageRect.W != winW-520 {
		t.Fatalf("after drag left: stageW=%v sbW=%v, want (%v, 520)", stageRect.W, sbRect.W, winW-520)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != 520 {
		t.Fatalf("persisted KeyTrailingSidebarWidth = %d, want 520", got)
	}

	// Drag right by 60px via the protruding half-tab -> narrows sidebar from 520 to 460 and expands Video Stage to 740.
	indicatorRect, ok = tt.Find("Sidebar Resize Indicator")
	if !ok {
		t.Fatal("expected Sidebar Resize Indicator after widening")
	}
	tabPt := ui.Point{X: indicatorRect.X + indicatorRect.W/2, Y: indicatorRect.Y + indicatorRect.H/2}
	tt.Drag(tabPt, ui.Point{X: tabPt.X + 60, Y: tabPt.Y})
	stageRect, _ = tt.Find("Video Stage")
	sbRect, _ = tt.Find("Trailing Sidebar")
	if ctrl.TrailingWidth() != 460 || sbRect.W != 460 || stageRect.W != winW-460 {
		t.Fatalf("after half-tab drag right: ctrlW=%v sbW=%v stageW=%v, want (460, 460, %v)", ctrl.TrailingWidth(), sbRect.W, stageRect.W, winW-460)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != 460 {
		t.Fatalf("persisted KeyTrailingSidebarWidth = %d, want 460", got)
	}

	// Drag far left -> clamped at window 72% cap on 1200px window (864px).
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X - 600, Y: winH / 2})
	wantWideCap := float32(math.Round(float64(winW) * float64(SidebarMaxWindowRatio)))
	if math.Abs(float64(ctrl.TrailingWidth()-wantWideCap)) > 0.5 {
		t.Fatalf("drag past max width on 1200px window = %v, want %v", ctrl.TrailingWidth(), wantWideCap)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != int(wantWideCap) {
		t.Fatalf("persisted max width = %d, want %d", got, int(wantWideCap))
	}

	// Drag far right past SidebarMinWidth -> clamps cleanly at 420 and NEVER auto-collapses!
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X + 600, Y: winH / 2})
	if !ctrl.IsAnyShowing() {
		t.Fatal("dragging past minimum width must NOT auto-collapse sidebar")
	}
	if ctrl.TrailingWidth() != SidebarMinWidth {
		t.Fatalf("drag past min width = %v, want %v", ctrl.TrailingWidth(), SidebarMinWidth)
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != int(SidebarMinWidth) {
		t.Fatalf("persisted min width = %d, want %d", got, int(SidebarMinWidth))
	}

	// Clicking the protruding '>' half-tab collapses the sidebar cleanly.
	if err := tt.Click("Sidebar Resize Indicator"); err != nil {
		t.Fatalf("Click Sidebar Resize Indicator: %v", err)
	}
	if ctrl.IsAnyShowing() {
		t.Fatal("expected clicking protruding half-tab to collapse sidebar")
	}
	tt.Advance(400 * time.Millisecond)
	if _, stillVisible := tt.Find("Trailing Sidebar"); stillVisible {
		t.Fatal("expected Trailing Sidebar unmounted after half-tab click close settled")
	}

	// Re-open sidebar cleanly at 420px, then test narrow-window 72% cap (900px * 0.72 = 648px).
	ctrl.Show(beeui.SidebarPlaylist)
	tt.Advance(400 * time.Millisecond)
	tt.Resize(900, winH)
	tt.Frame()
	handleRect, _ = tt.Find("Resize Trailing Sidebar")
	startPt = ui.Point{X: handleRect.X + 3, Y: winH / 2}
	tt.Drag(startPt, ui.Point{X: startPt.X - 400, Y: winH / 2})
	if math.Abs(float64(ctrl.TrailingWidth()-648)) > 0.5 {
		t.Fatalf("narrow window 72%% cap width = %v, want 648", ctrl.TrailingWidth())
	}
	if got := cfg.Int(config.KeyTrailingSidebarWidth); got != 648 {
		t.Fatalf("persisted 72%% capped width = %d, want 648", got)
	}

	// Close sidebar: smoothly animates shut, unmounts cleanly, restores full Video Stage width, and leaves 0 idle timers.
	ctrl.HideAll()
	tt.Advance(50 * time.Millisecond)
	closingRect, ok := tt.Find("Trailing Sidebar")
	if !ok || closingRect.W <= 0 || closingRect.W >= 648 {
		t.Fatalf("expected mid-close animated sidebar width in (0, 648), ok=%v rect=%+v", ok, closingRect)
	}
	tt.Advance(400 * time.Millisecond)
	if _, stillVisible := tt.Find("Trailing Sidebar"); stillVisible {
		t.Fatal("expected Trailing Sidebar unmounted after close animation settled")
	}
	stageRect, _ = tt.Find("Video Stage")
	if stageRect.W != 900 {
		t.Fatalf("closed Video Stage width = %v, want 900", stageRect.W)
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
	if ctrl2.TrailingWidth() != 648 {
		t.Fatalf("reloaded TrailingWidth = %v, want 648", ctrl2.TrailingWidth())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestSidebarRenderAllPanesAndInteractions(t *testing.T) {
	t.Run("transcript and playlist underline tab bar without plugin tabs", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := newTestCore()
		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)

		videoRequested := 0
		ctrl.SetOnVideoRequested(func() { videoRequested++ })
		ctrl.Show(beeui.SidebarPlaylist)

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

		// Verify VidBee-style underline tab bar shows Transcript + Playlist (no Plugins tab when none installed).
		if tt.HasText("Leading Sidebar") {
			t.Fatalf("did not expect Leading Sidebar to render: %v", tt.Texts())
		}
		if !tt.HasText("Trailing Sidebar") || !tt.HasText("Transcript") || !tt.HasText("Playlist") || !tt.HasText("Episode 1") {
			t.Fatalf("missing expected sidebar texts: %v", tt.Texts())
		}
		if _, found := tt.Find("Sidebar Tab Bar"); !found {
			t.Fatal("expected VidBee-style Sidebar Tab Bar")
		}
		if _, found := tt.Find("Transcript"); !found {
			t.Fatal("expected Transcript tab button in Sidebar Tab Bar")
		}
		if _, found := tt.Find("Playlist"); !found {
			t.Fatal("expected Playlist tab button in Sidebar Tab Bar")
		}
		if _, found := tt.Find("Plugins"); found {
			t.Fatal("did not expect Plugins tab button when no plugin tabs exist")
		}

		// Verify retired tabs and unrelated VidBee AI tabs are absent.
		for _, retired := range []string{"Video", "Audio", "Subtitles", "Chapters", "Layout", "Overview", "Bullet Points", "Ask AI", "New chat", "History", "Aspect Ratio", "Liquid Glass", "Compact UI", "Compact Interface", "OSC Layout", "Sidebar Position"} {
			if tt.HasText(retired) {
				t.Fatalf("did not expect retired/excluded text %q in right sidebar: %v", retired, tt.Texts())
			}
			if _, found := tt.Find(retired); found {
				t.Fatalf("did not expect retired/excluded button %q in right sidebar", retired)
			}
		}

		// Switch to Transcript tab via underline tab bar.
		if err := tt.Click("Transcript"); err != nil {
			t.Fatalf("Click Transcript: %v", err)
		}
		if !ctrl.IsShowing(beeui.SidebarTranscript) {
			t.Fatal("expected SidebarTranscript active after clicking Transcript tab")
		}

		// Switch back to Playlist tab.
		if err := tt.Click("Playlist"); err != nil {
			t.Fatalf("Click Playlist: %v", err)
		}
		if !ctrl.IsShowing(beeui.SidebarPlaylist) || !tt.HasText("Episode 1") {
			t.Fatalf("expected Playlist items after switching back, texts=%v", tt.Texts())
		}

		// Legacy callers passing SidebarVideo or SidebarLayout delegate cleanly without disturbing Playlist.
		ctrl.Show(beeui.SidebarVideo)
		ctrl.Show(beeui.SidebarLayout)
		tt.Frame()
		if videoRequested != 2 || !ctrl.IsShowing(beeui.SidebarPlaylist) || !tt.HasText("Episode 1") {
			t.Fatalf("expected legacy Video/Layout calls to delegate cleanly: count=%d showingPlaylist=%v texts=%v",
				videoRequested, ctrl.IsShowing(beeui.SidebarPlaylist), tt.Texts())
		}

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})

	t.Run("transcript, playlist, and plugins underline tab bar when plugin tabs exist", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := newTestCore()

		// Create a real temp plugin dir with a sidebarTab plugin for Plugins pane testing.
		plugDir := t.TempDir()
		bundleDir := filepath.Join(plugDir, "demo.beeplugin")
		if err := os.MkdirAll(bundleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"beeplayerApiVersion":1,"name":"Demo Panel","identifier":"com.bee.demo","version":"1.0.0","author":{"name":"Bee"},"entry":"index.js","sidebarTab":{"name":"Demo Tab"}}`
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
		if err := pm.PrepareInstalled("com.bee.demo"); err != nil {
			t.Fatalf("plugin.Enable: %v", err)
		}

		var devToolCalled bool
		var devToolPluginID string
		actions := beeui.AppActions{
			OpenPluginDevTool: func(id string) {
				devToolCalled = true
				devToolPluginID = id
			},
		}

		ctrl := New(core, cfg, pm, actions)
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarPlaylist)

		testWV := &ui.TestWebView{}
		ctrl.AttachNativeWebView("com.bee.demo", testWV)

		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
				ctrl.RenderLeading()
				ctrl.RenderTrailing()
			})
		}, 1100, 760)
		t.Cleanup(tt.Close)

		// Verify 3-tab underline bar (Transcript | Playlist | Plugins) is shown and NO retired/AI tabs exist.
		if _, found := tt.Find("Sidebar Tab Bar"); !found {
			t.Fatal("expected Sidebar Tab Bar when plugin tabs exist")
		}
		for _, retired := range []string{"Video", "Audio", "Subtitles", "Chapters", "Layout", "Overview"} {
			if tt.HasText(retired) {
				t.Fatalf("did not expect retired/excluded %s tab in right sidebar: %v", retired, tt.Texts())
			}
			if _, found := tt.Find(retired); found {
				t.Fatalf("expected no %s button in right sidebar header", retired)
			}
		}
		for _, activeTab := range []string{"Transcript", "Playlist", "Plugins"} {
			if _, found := tt.Find(activeTab); !found {
				t.Fatalf("expected %s button in right sidebar header", activeTab)
			}
		}
		if !tt.HasText("Episode 1") {
			t.Fatalf("expected playlist items in unified right sidebar, got %v", tt.Texts())
		}

		// Switch to Plugins tab via underline tab bar and verify WebView + DevTool button.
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

		// Switch back to Playlist via tab bar.
		if err := tt.Click("Playlist"); err != nil {
			t.Fatalf("Click Playlist: %v", err)
		}
		if !tt.HasText("Episode 1") {
			t.Fatalf("expected playlist items after switching back to Playlist, got %v", tt.Texts())
		}

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})
}

func TestSidebarMouseWheelScrollAndTranslucentControls(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()
	items := make([]model.PlaylistItem, 25)
	for i := range items {
		items[i] = model.PlaylistItem{
			Filename:  fmt.Sprintf("/movies/ep%02d.mkv", i+1),
			Title:     fmt.Sprintf("Episode %02d", i+1),
			Duration:  1440,
			IsCurrent: i == 0,
			IsPlaying: i == 0,
		}
	}
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Playlist = items
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	// Verify translucent sidebar control tokens are never solid black.
	if chrome.Cinema.InputBg.A == 0 || chrome.Cinema.InputBg.A >= 80 {
		t.Fatalf("expected translucent sidebar inputBg, got %+v", chrome.Cinema.InputBg)
	}
	if chrome.Cinema.InputHoverBg.A <= chrome.Cinema.InputBg.A {
		t.Fatalf("expected inputHoverBg more visible than inputBg: %+v vs %+v", chrome.Cinema.InputHoverBg, chrome.Cinema.InputBg)
	}

	ctrl.Show(beeui.SidebarPlaylist)

	// Render inside a short window (420px tall) so the Playlist list overflows and must scroll.
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 900, 420)
	t.Cleanup(tt.Close)

	listRect, ok := tt.Find("Playlist Items")
	if !ok {
		t.Fatal("expected Playlist Items list container")
	}
	if listRect.H <= 0 || listRect.H >= 420 {
		t.Fatalf("expected playlist list height bounded below window height 420, got %+v", listRect)
	}
	ep1Before, ok := tt.Find("Episode 01")
	if !ok {
		t.Fatalf("expected Episode 01 initially visible, texts=%v", tt.Texts())
	}

	// Send mouse wheel / trackpad scroll down over the playlist list viewport.
	center := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
	tt.Scroll(center, 0, 240)
	if ep1After, stillFound := tt.Find("Episode 01"); stillFound && ep1After.Y >= ep1Before.Y-10 {
		t.Fatalf("expected mouse-wheel scroll down to move Episode 01 upward, beforeY=%v afterY=%v", ep1Before.Y, ep1After.Y)
	}

	// Scroll down further to bring late episodes into view.
	tt.Scroll(center, 0, 1600)
	if !tt.HasText("Episode 25") {
		t.Fatalf("expected Episode 25 visible after scrolling playlist down, texts=%v", tt.Texts())
	}

	// Scroll back up to top.
	tt.Scroll(center, 0, -2000)
	if !tt.HasText("Episode 01") {
		t.Fatalf("expected Episode 01 visible again after scrolling back up, texts=%v", tt.Texts())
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
		// Given a 38 DIP custom titlebar and a 1000 DIP viewport.
		cfg := openTestConfig(t)
		ctrl := New(newTestCore(), cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
				ctrl.RenderTrailing()
			})
		}, 1000, 450)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 38})

		// When the user opens the sidebar, then the tab bar sits flush at the top
		// of the drawer (zero empty top band) and the clipped panel stays flush with the video stage.
		ctrl.Show(beeui.SidebarPlaylist)
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
		slot, _ := tt.Find("Sidebar Slot")
		surface, _ := tt.Find("Trailing Sidebar Surface")
		tabBar, okTab := tt.Find("Sidebar Tab Bar")
		playlistTab, okPL := tt.Find("Playlist")
		if _, foundClose := tt.Find("Close Sidebar"); foundClose {
			t.Fatal("did not expect a Close Sidebar button in the tab bar")
		}
		if !okTab || !okPL || tabBar.Y != 0 || playlistTab.Y != 0 || surface.X != slot.X || surface.W != SidebarDefaultWidth ||
			slot.W <= 0 || slot.W >= surface.W || slot.X+slot.W != 1000 {
			t.Fatalf("partially revealed drawer: tabBar=%+v playlistTab=%+v surface=%+v slot=%+v", tabBar, playlistTab, surface, slot)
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
		if stage.W != 520 || slot.X != stage.X+stage.W || slot.W != 480 {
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

func TestSidebarTabUnderlineGlidesAndBodyCrossfadesLikeVidBee(t *testing.T) {
	cfg := openTestConfig(t)
	ctrl := New(newTestCore(), cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 520)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	underlineBounds := func() (minX, maxX int, count int) {
		t.Helper()
		bar, ok := tt.Find("Sidebar Tab Underline")
		if !ok {
			t.Fatal("Sidebar Tab Underline not found")
		}
		img := tt.Image()
		y := int(bar.Y + bar.H/2)
		minX = 1 << 30
		maxX = -1
		for x := int(bar.X); x < int(bar.X+bar.W); x++ {
			px := img.RGBAAt(x, y)
			if px.B > 180 && px.R < 130 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				count++
			}
		}
		return minX, maxX, count
	}

	txRect, okTx := tt.Find("Transcript")
	plRect, okPl := tt.Find("Playlist")
	if !okTx || !okPl {
		t.Fatalf("expected Transcript and Playlist tabs, got tx=%v pl=%v", okTx, okPl)
	}

	// 1. Initially snapped cleanly under Transcript tab with zero idle animations.
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after initial sidebar settle")
	}
	txLabelLeft := txRect.X + sidebarTabItemPadX
	txLabelRight := txRect.X + txRect.W - sidebarTabItemPadX
	txMin, txMax, txCnt := underlineBounds()
	if txCnt == 0 || math.Abs(float64(txMin)-float64(txLabelLeft)) > 2 || math.Abs(float64(txMax)-float64(txLabelRight)) > 2 {
		t.Fatalf("initial underline span [%d,%d] (cnt=%d) did not align with Transcript text [%.1f,%.1f]", txMin, txMax, txCnt, txLabelLeft, txLabelRight)
	}

	// 2. Click Playlist tab -> continuous 200ms glide animation starts.
	if err := tt.Click("Playlist"); err != nil {
		t.Fatalf("Click Playlist tab: %v", err)
	}
	if !tt.Animating() {
		t.Fatal("expected VidBee sliding underline & crossfade animation on tab switch")
	}

	// 3. Mid-flight (~100ms): underline center is strictly between Transcript and Playlist!
	tt.Advance(100 * time.Millisecond)
	midMin, midMax, midCnt := underlineBounds()
	midCenter := float64(midMin+midMax) / 2
	txCenter := float64(txRect.X + txRect.W/2)
	plCenter := float64(plRect.X + plRect.W/2)
	if midCnt == 0 || midCenter <= txCenter+2 || midCenter >= plCenter-2 {
		t.Fatalf("expected gliding underline mid-flight strictly between Transcript (%.1f) and Playlist (%.1f), got [%d,%d] center=%.1f",
			txCenter, plCenter, midMin, midMax, midCenter)
	}

	// 4. Settled (after 200ms): underline aligns flush with Playlist tab and animations go idle.
	tt.Advance(160 * time.Millisecond)
	if tt.Animating() {
		t.Fatal("expected zero idle animation ticks after tab switch settled")
	}
	plLabelLeft := plRect.X + sidebarTabItemPadX
	plLabelRight := plRect.X + plRect.W - sidebarTabItemPadX
	plMin, plMax, plCnt := underlineBounds()
	if plCnt == 0 || math.Abs(float64(plMin)-float64(plLabelLeft)) > 2 || math.Abs(float64(plMax)-float64(plLabelRight)) > 2 {
		t.Fatalf("settled underline span [%d,%d] (cnt=%d) did not align with Playlist text [%.1f,%.1f]", plMin, plMax, plCnt, plLabelLeft, plLabelRight)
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

func TestCollapsedSidebarExpandHandleHoverAndClick(t *testing.T) {
	cfg := openTestConfig(t)
	_ = cfg.Set(config.KeyDisableAnimations, true)
	ctrl := New(newTestCore(), cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	// Verify both paired Kubai Line chevron icons exist and differ cleanly.
	rightIcon := chrome.Icon("chevron-right")
	leftIcon := chrome.Icon("chevron-left")
	if rightIcon == nil || leftIcon == nil || rightIcon == leftIcon {
		t.Fatalf("expected distinct Kubai chevron-right and chevron-left icons, got right=%v left=%v", rightIcon, leftIcon)
	}

	stageClicks := 0
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().
				Label("Video Stage").
				Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Background(s.RGB(12, 12, 14))).
				OnClick(func() { stageClicks++ })
			ctrl.RenderTrailing()
		})
	}, 960, 520)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Collapsed & cursor not near right edge: expand handle is mounted but hidden & pass-through.
	expRect, ok := tt.Find("Sidebar Expand Indicator")
	if !ok {
		t.Fatal("expected Sidebar Expand Indicator mounted when sidebar is collapsed")
	}
	if math.Abs(float64(expRect.W-collapseTabWidth)) > 1.5 || math.Abs(float64(expRect.H-collapseTabHeight)) > 1.5 {
		t.Fatalf("unexpected collapsed expand tab size: %+v", expRect)
	}
	// Clicking on the hidden handle region passes straight through to Video Stage.
	flushCenter := ui.Point{X: 960 - collapseTabWidth/2, Y: expRect.Y + expRect.H/2}
	tt.ClickAt(flushCenter)
	tt.Frame()
	if ctrl.IsAnyShowing() {
		t.Fatal("hidden collapsed expand handle must stay pass-through and not open sidebar")
	}
	if stageClicks != 1 {
		t.Fatalf("expected click on hidden expand region to pass through to stage, stageClicks=%d", stageClicks)
	}

	// 2. Pointer moves near right edge -> expand handle glides flush against right edge with Kubai chevron-left (<).
	ctrl.SetCollapsedEdgeHover(true, true)
	tt.Advance(250 * time.Millisecond)

	expRect, ok = tt.Find("Sidebar Expand Indicator")
	if !ok {
		t.Fatal("expected Sidebar Expand Indicator visible when edge-hovered")
	}
	if math.Abs(float64(expRect.X+expRect.W-960)) > 1.5 || math.Abs(float64(expRect.W-collapseTabWidth)) > 1.5 || math.Abs(float64(expRect.H-collapseTabHeight)) > 1.5 {
		t.Fatalf("expected revealed expand tab flush with right edge X=938, got %+v", expRect)
	}
	tabCenter := ui.Point{X: expRect.X + expRect.W/2, Y: expRect.Y + expRect.H/2}

	// Verify visible bright chevron pixels painted inside the tab box.
	img := tt.Image()
	brightPixels := 0
	for y := int(expRect.Y) + 4; y < int(expRect.Y+expRect.H)-4; y++ {
		for x := int(expRect.X) + 2; x < int(expRect.X+expRect.W)-2; x++ {
			px := img.RGBAAt(x, y)
			if px.R > 160 && px.G > 160 && px.B > 160 {
				brightPixels++
			}
		}
	}
	if brightPixels == 0 {
		t.Fatalf("expected visible Kubai chevron-left pixels inside revealed expand tab %+v", expRect)
	}

	// Optional visual snapshot dump for manual inspection.
	if dumpDir := os.Getenv("BEEPLAYER_DUMP_SIDEBAR_DIR"); dumpDir != "" {
		_ = os.MkdirAll(dumpDir, 0o755)
		f, err := os.Create(filepath.Join(dumpDir, "05_collapsed_expand_tab.png"))
		if err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}

	// 3. Hover handoff from stage onto the expand tab keeps it visible & clickable.
	ctrl.SetCollapsedEdgeHover(false, false)
	tt.MoveTo(tabCenter)
	tt.Frame()
	if tt.Cursor() != s.CursorPointer {
		t.Fatalf("expected CursorPointer when hovering revealed expand tab, got %v", tt.Cursor())
	}

	// 4. Clicking the revealed expand tab opens the sidebar and swaps to the collapse handle (>).
	tt.ClickAt(tabCenter)
	tt.Frame()
	if !ctrl.IsAnyShowing() {
		t.Fatal("expected clicking Sidebar Expand Indicator to open sidebar")
	}
	if _, ok := tt.Find("Sidebar Resize Indicator"); !ok {
		t.Fatal("expected Sidebar Resize Indicator (>) after expanding sidebar")
	}
	if _, ok := tt.Find("Sidebar Expand Indicator"); ok {
		t.Fatal("expected Sidebar Expand Indicator (<) to unmount while sidebar is expanded")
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

type stubSidebarCoordinator struct {
	openTarget   float32
	widthChanges []float32
}

func (sc *stubSidebarCoordinator) PrepareSidebarOpen(preferred float32) TransitionPlan {
	if sc.openTarget > 0 {
		return TransitionPlan{TargetSidebarWidth: sc.openTarget}
	}
	return TransitionPlan{TargetSidebarWidth: preferred}
}

func (sc *stubSidebarCoordinator) PrepareSidebarClose() TransitionPlan         { return TransitionPlan{} }
func (sc *stubSidebarCoordinator) FinishSidebarTransition(bool, bool, float32) {}
func (sc *stubSidebarCoordinator) SidebarWidthChanged(width float32) {
	sc.widthChanges = append(sc.widthChanges, width)
}

func TestHostedSidebarWidthRecoversWhenWindowWidens(t *testing.T) {
	cfg := openTestConfig(t)
	_ = cfg.Set(config.KeyDisableAnimations, true)
	ctrl := New(newTestCore(), cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	coord := &stubSidebarCoordinator{openTarget: 260}
	ctrl.SetTransitionCoordinator(coord)
	ctrl.SetTrailingWidth(500)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 500, 600)
	t.Cleanup(tt.Close)

	// Open while hosted in a 500px window -> coordinator caps initial target to 260px.
	ctrl.Show(beeui.SidebarTranscript)
	tt.Frame()
	if surf, ok := tt.Find("Trailing Sidebar Surface"); !ok || surf.W != 260 {
		t.Fatalf("narrow surface = %+v (ok=%v), want W=260", surf, ok)
	}

	// Window widens to 660px -> sidebar recovers to SidebarMinWidth (420px).
	tt.Resize(660, 600)
	tt.Frame()
	if surf, ok := tt.Find("Trailing Sidebar Surface"); !ok || surf.W != SidebarMinWidth {
		t.Fatalf("660px surface = %+v (ok=%v), want W=%v", surf, ok, SidebarMinWidth)
	}

	// Window widens to 1000px -> sidebar restores full preferred 500px.
	tt.Resize(1000, 600)
	tt.Frame()
	if surf, ok := tt.Find("Trailing Sidebar Surface"); !ok || surf.W != 500 {
		t.Fatalf("1000px surface = %+v (ok=%v), want W=500", surf, ok)
	}
	if len(coord.widthChanges) < 2 || coord.widthChanges[len(coord.widthChanges)-1] != 500 {
		t.Fatalf("expected coordinator width updates ending at 500, got %v", coord.widthChanges)
	}
	if u, ow := tt.Untracked(), tt.OwnedWrites(); len(u) > 0 || len(ow) > 0 {
		t.Fatalf("reactive hygiene: untracked=%v owned=%v", u, ow)
	}
}
