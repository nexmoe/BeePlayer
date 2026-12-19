package sidebar

import (
	"os"
	"path/filepath"
	"testing"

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

	// Switching to Subtitles replaces Playlist in the unified right sidebar.
	ctrl.Show(beeui.SidebarSubtitles)
	if !ctrl.IsShowing(beeui.SidebarSubtitles) || ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected Subtitles active in the unified right sidebar")
	}

	// Toggling the currently visible tab closes the unified right sidebar.
	ctrl.Toggle(beeui.SidebarSubtitles)
	if ctrl.IsShowing(beeui.SidebarSubtitles) || ctrl.IsAnyShowing() {
		t.Fatal("expected Toggle on active tab to close the unified right sidebar")
	}

	ctrl.Show(beeui.SidebarChapters)
	if !ctrl.IsShowing(beeui.SidebarChapters) {
		t.Fatal("expected Chapters to show in unified right sidebar")
	}

	ctrl.HideAll()
	if ctrl.IsAnyShowing() {
		t.Fatal("expected HideAll to close the unified right sidebar")
	}
}

func TestControllerWidthPersistenceAndLiquidGlass(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ctrl := New(nil, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	// Width clamping & persistence.
	ctrl.SetLeadingWidth(310)
	ctrl.SetTrailingWidth(999) // clamped to SidebarMaxW (480)
	if ctrl.LeadingWidth() != 310 {
		t.Fatalf("leadingWidth = %v, want 310", ctrl.LeadingWidth())
	}
	if ctrl.TrailingWidth() != 480 {
		t.Fatalf("trailingWidth = %v, want 480 (clamped)", ctrl.TrailingWidth())
	}

	// Liquid Glass toggle via config preference.
	if !ctrl.UseLiquidGlass() {
		t.Fatal("expected Liquid Glass enabled by default")
	}
	if err := cfg.Set(config.KeyUseLiquidGlassSidebar, false); err != nil {
		t.Fatal(err)
	}
	if ctrl.UseLiquidGlass() {
		t.Fatal("expected Liquid Glass disabled after pref update")
	}

	// Re-open store and verify widths persisted.
	cfg2, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctrl2 := New(nil, cfg2, nil, beeui.AppActions{})
	t.Cleanup(ctrl2.Close)
	if ctrl2.LeadingWidth() != 310 || ctrl2.TrailingWidth() != 480 {
		t.Fatalf("reloaded widths = (%v, %v), want (310, 480)", ctrl2.LeadingWidth(), ctrl2.TrailingWidth())
	}
	if ctrl2.UseLiquidGlass() {
		t.Fatal("expected Liquid Glass false after reload")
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

	var cropCalled, onlineSubCalled, devToolCalled bool
	var devToolPluginID string
	actions := beeui.AppActions{
		EnterInteractiveCrop: func(*player.Core) { cropCalled = true },
		ShowOnlineSubChooser: func(*player.Core) { onlineSubCalled = true },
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
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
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

	// Switch to Subtitles tab & click Search Online Subtitles.
	if err := tt.Click("Subtitles"); err != nil {
		t.Fatalf("Click Subtitles: %v", err)
	}
	if !tt.HasText("Primary Subtitle") || !tt.HasText("Text Encoding") {
		t.Fatalf("expected Subtitles pane controls, got %v", tt.Texts())
	}
	if err := tt.Click("Search Online Subtitles…"); err != nil {
		t.Fatalf("Click Search Online Subtitles: %v", err)
	}
	if !onlineSubCalled {
		t.Fatal("expected ShowOnlineSubChooser action to fire")
	}

	// Switch to Layout tab (no Left/Right sidebar position split controls).
	if err := tt.Click("Layout"); err != nil {
		t.Fatalf("Click Layout: %v", err)
	}
	if !tt.HasText("Liquid Glass") || !tt.HasText("Compact UI") {
		t.Fatalf("expected Layout pane controls, got %v", tt.Texts())
	}
	if tt.HasText("Sidebar Position") {
		t.Fatalf("did not expect split Sidebar Position controls in unified layout pane: %v", tt.Texts())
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
