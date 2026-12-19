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

func TestControllerTabSwitchingAndDualPlacement(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	if ctrl.IsAnyShowing() {
		t.Fatal("expected no sidebar open initially")
	}

	// Default: QuickSettings -> Trailing, Playlist -> Leading.
	if ctrl.SideForGroup(GroupQuickSettings) != SideTrailing {
		t.Fatalf("expected QuickSettings on Trailing, got %v", ctrl.SideForGroup(GroupQuickSettings))
	}
	if ctrl.SideForGroup(GroupPlaylist) != SideLeading {
		t.Fatalf("expected Playlist on Leading, got %v", ctrl.SideForGroup(GroupPlaylist))
	}

	ctrl.Show(beeui.SidebarVideo)
	if !ctrl.IsShowing(beeui.SidebarVideo) || !ctrl.IsAnyShowing() {
		t.Fatal("expected SidebarVideo to be showing")
	}
	if ctrl.IsShowing(beeui.SidebarAudio) {
		t.Fatal("did not expect SidebarAudio to be showing")
	}

	// Opening Playlist on Leading keeps QuickSettings open on Trailing simultaneously!
	ctrl.Show(beeui.SidebarPlaylist)
	if !ctrl.IsShowing(beeui.SidebarVideo) || !ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected both Leading Playlist and Trailing Video sidebars open")
	}

	// Switching quick tab replaces active tab within QuickSettings group.
	ctrl.Show(beeui.SidebarSubtitles)
	if !ctrl.IsShowing(beeui.SidebarSubtitles) || ctrl.IsShowing(beeui.SidebarVideo) {
		t.Fatal("expected Subtitles tab active in QuickSettings")
	}

	// Toggling an already visible tab hides that side.
	ctrl.Toggle(beeui.SidebarSubtitles)
	if ctrl.IsShowing(beeui.SidebarSubtitles) {
		t.Fatal("expected Subtitles to hide on Toggle")
	}
	if !ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected Leading Playlist to remain visible")
	}

	// Changing dock side preference relocates currently visible panel.
	if err := cfg.Set(config.KeySidebarPlaylistDisplayAtLeading, false); err != nil {
		t.Fatalf("Set dock side: %v", err)
	}
	if ctrl.SideForGroup(GroupPlaylist) != SideTrailing {
		t.Fatal("expected Playlist side to move to Trailing")
	}
	if !ctrl.IsShowing(beeui.SidebarPlaylist) {
		t.Fatal("expected Playlist to stay visible after relocating")
	}

	ctrl.HideAll()
	if ctrl.IsAnyShowing() {
		t.Fatal("expected HideAll to close both sidebars")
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
	ctrl.Show(beeui.SidebarPlaylist)

	testWV := &ui.TestWebView{}
	ctrl.AttachNativeWebView("com.bee.demo", testWV)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ctrl.RenderLeading()
			ui.Box().Style(s.Grow(1))
			ctrl.RenderTrailing()
		})
	}, 1100, 760)
	t.Cleanup(tt.Close)

	// Verify Video pane & Playlist pane rendered.
	if !tt.HasText("Quick Settings") || !tt.HasText("Aspect Ratio") || !tt.HasText("Episode 1") {
		t.Fatalf("missing expected sidebar texts: %v", tt.Texts())
	}

	// Click Interactive Crop button.
	if err := tt.Click("Interactive Crop"); err != nil {
		t.Fatalf("Click Interactive Crop: %v", err)
	}
	if !cropCalled {
		t.Fatal("expected EnterInteractiveCrop action to fire")
	}

	// Switch to Audio tab.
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

	// Switch to Layout tab.
	if err := tt.Click("Layout"); err != nil {
		t.Fatalf("Click Layout: %v", err)
	}
	if !tt.HasText("Liquid Glass") || !tt.HasText("Compact UI") {
		t.Fatalf("expected Layout pane controls, got %v", tt.Texts())
	}

	// Switch Leading sidebar from Playlist to Chapters.
	if err := tt.Click("Chapters"); err != nil {
		t.Fatalf("Click Chapters: %v", err)
	}
	if !tt.HasText("Main Story") {
		t.Fatalf("expected chapter list rendered, got %v", tt.Texts())
	}

	// Show Plugins tab and verify WebView + DevTool button.
	ctrl.Show(beeui.SidebarPlugins)
	tt.Frame()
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
