package menu

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func setupTestMenuDeps(t *testing.T) (MenuDeps, *player.Core, *PluginMenuRegistry) {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = hist.Add(model.HistoryEntry{
		URL:      "/movies/Spirited Away.mkv",
		Name:     "Spirited Away.mkv",
		Date:     time.Now(),
		Duration: 2 * time.Hour,
	})

	filters := config.NewFilterStore(cfg)
	_ = filters.Set(config.VideoFilters, []model.SavedFilter{
		{Name: "Sharpen", FilterString: "lavfi=[unsharp=5:5:1:5:5:1]", ShortcutKey: "CmdOrCtrl+Shift+1"},
	})
	_ = filters.Set(config.AudioFilters, []model.SavedFilter{
		{Name: "Normalize", FilterString: "lavfi=[dynaudnorm]"},
	})

	subReg := subtitle.NewRegistry()
	_ = subReg.RegisterPluginProvider(subtitle.PluginProvider{
		PluginID:    "com.example.sub",
		ProviderID:  "custom",
		DisplayName: "Custom SubDB",
		OnSearch:    func(context.Context, subtitle.SearchRequest) ([]subtitle.Candidate, error) { return nil, nil },
	})

	mgr := player.NewManager(player.ManagerDeps{
		Config:  cfg,
		History: hist,
		Filters: filters,
	})
	core := mgr.NewPlayerCore()
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/movies/Spirited Away.mkv"
		s.Title = "Spirited Away"
		s.Speed = 1.25
		s.Volume = 80
		s.Muted = false
		s.AudioDelay = 0.5
		s.SubDelay = -0.25
		s.SubVisible = true
		s.Aspect = "16:9"
		s.Crop = "2.35:1"
		s.Rotation = 90
		s.Deinterlace = true
		s.HWDec = "auto"
		s.IsOnTop = true
		s.FileLoop = true
		s.LoopStatus = model.LoopBSet
		s.VID = 1
		s.AID = 2
		s.SID = 3
		s.SecondSID = 4
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo, Title: "Main 4K", Codec: "hevc"}}
		s.AudioTracks = []model.Track{
			{ID: 1, Type: model.TrackAudio, Lang: "jpn", Title: "Japanese", Codec: "flac"},
			{ID: 2, Type: model.TrackAudio, Lang: "eng", Title: "English", Codec: "aac"},
		}
		s.SubTracks = []model.Track{
			{ID: 3, Type: model.TrackSub, Lang: "eng", Title: "English ASS", Codec: "ass"},
			{ID: 4, Type: model.TrackSub, Lang: "zho", Title: "Chinese SRT", Codec: "subrip"},
		}
		s.Playlist = []model.PlaylistItem{
			{Filename: "/movies/Ep01.mkv", Title: "Episode 1", IsCurrent: false},
			{Filename: "/movies/Ep02.mkv", Title: "Episode 2", IsCurrent: true},
		}
		s.CurrentPlaylistIndex = 1
		s.Chapters = []model.Chapter{
			{Index: 0, Title: "Opening", Time: 0},
			{Index: 1, Title: "Main Story", Time: 95},
		}
		s.CurrentChapterIndex = 1
		s.AudioDevices = []model.AudioDevice{
			{Name: "auto", Desc: "Autoselect device"},
			{Name: "coreaudio/BuiltInSpeaker", Desc: "MacBook Pro Speakers"},
		}
		s.CurrentAudioDevice = "coreaudio/BuiltInSpeaker"
		s.VideoFilters = []model.Filter{
			{Name: "hflip", Enabled: true},
			{Name: "lavfi", RawParamStr: "[unsharp=5:5:1:5:5:1]", Enabled: true},
		}
	})

	plugReg := NewPluginMenuRegistry(nil)
	_ = plugReg.HostFor("io.iina.demo").AddItem(plugin.MenuItem{
		Title:   "Fetch Metadata",
		Enabled: true,
		Checked: true,
	})
	_ = plugReg.HostFor("io.iina.demo").AddItem(plugin.MenuItem{Separator: true})
	_ = plugReg.HostFor("io.iina.demo").AddItem(plugin.MenuItem{
		Title:   "Tools",
		Enabled: true,
		Children: []plugin.MenuItem{
			{Title: "Inspect Stream", Enabled: true},
		},
	})

	deps := MenuDeps{
		Manager:     mgr,
		Config:      cfg,
		History:     hist,
		Filters:     filters,
		Subtitles:   subReg,
		PluginMenus: plugReg,
	}
	return deps, core, plugReg
}

func TestBuildAppMenuCompleteHierarchy(t *testing.T) {
	deps, _, _ := setupTestMenuDeps(t)
	mc := New(deps)
	m := mc.BuildAppMenu()

	// Verify all 6 core IINA menus + App + Window + Help
	topLabels := make([]string, 0, len(m.Items()))
	for _, it := range m.Items() {
		topLabels = append(topLabels, it.Label)
	}
	for _, want := range []string{"BeePlayer", "File", "Playback", "Video", "Audio", "Subtitles", "Plugin", "Window", "Help"} {
		if !slices.Contains(topLabels, want) {
			t.Errorf("missing top-level menu %q in %v", want, topLabels)
		}
	}

	// App Menu: Settings shortcut
	settingsItem := m.ItemByID("app.settings")
	if settingsItem == nil || settingsItem.Accelerator != "CmdOrCtrl+," {
		t.Fatalf("unexpected app.settings item: %+v", settingsItem)
	}

	// File › Open Recent populated from HistoryStore
	recent0 := m.ItemByID("file.openRecent.0")
	if recent0 == nil || recent0.Label != "Spirited Away.mkv" {
		t.Fatalf("expected Open Recent item Spirited Away.mkv, got %+v", recent0)
	}

	// Playback dynamic states: checkboxes, playlist, chapters, speed indicator
	if it := m.ItemByID("playback.abLoop"); it == nil || !it.IsChecked() {
		t.Errorf("expected A-B Loop checked")
	}
	if it := m.ItemByID("playback.fileLoop"); it == nil || !it.IsChecked() {
		t.Errorf("expected File Loop checked")
	}
	if it := m.ItemByID("playback.speedIndicator"); it == nil || !strings.Contains(it.Label, "1.25x") {
		t.Errorf("expected Speed: 1.25x indicator, got %+v", it)
	}
	if it := m.ItemByID("playback.playlist.1"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected playlist item 1 radio checked, got %+v", it)
	}
	if it := m.ItemByID("playback.chapters.1"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() || !strings.Contains(it.Label, "Main Story") {
		t.Errorf("expected chapter 1 radio checked, got %+v", it)
	}

	// Video dynamic states: track, aspect, crop + interactive crop, rotation, flip, deinterlace, hwdec, float on top, saved video filter
	if it := m.ItemByID("track.video.1"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected video track 1 radio checked, got %+v", it)
	}
	if it := m.ItemByID("video.aspect.16:9"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected aspect 16:9 radio checked, got %+v", it)
	}
	if it := m.ItemByID("video.crop.2.35:1"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected crop 2.35:1 radio checked, got %+v", it)
	}
	if it := m.ItemByID("video.crop.interactive"); it == nil {
		t.Errorf("expected Interactive Crop item")
	}
	if it := m.ItemByID("video.rotation.90"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected rotation 90° radio checked, got %+v", it)
	}
	if it := m.ItemByID("video.flip.horizontal"); it == nil || !it.IsChecked() {
		t.Errorf("expected Flip Horizontal checked")
	}
	if it := m.ItemByID("video.deinterlace"); it == nil || !it.IsChecked() {
		t.Errorf("expected Deinterlace checked")
	}
	if it := m.ItemByID("video.hwdec"); it == nil || !it.IsChecked() {
		t.Errorf("expected Hardware Decoding checked")
	}
	if it := m.ItemByID("video.floatOnTop"); it == nil || !it.IsChecked() {
		t.Errorf("expected Float on Top checked")
	}
	if it := m.ItemByID("video.savedFilters.0"); it == nil || it.Type != mygo.MenuItemCheckbox || !it.IsChecked() {
		t.Errorf("expected saved video filter Sharpen checked, got %+v", it)
	}

	// Audio dynamic states: track, volume, delay, audio device, saved audio filters
	if it := m.ItemByID("track.audio.2"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected audio track 2 radio checked, got %+v", it)
	}
	if it := m.ItemByID("audio.volumeIndicator"); it == nil || !strings.Contains(it.Label, "80%") {
		t.Errorf("expected Volume: 80%%, got %+v", it)
	}
	if it := m.ItemByID("audio.device.1"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected audio device 1 radio checked, got %+v", it)
	}
	if it := m.ItemByID("audio.savedFilters.0"); it == nil || it.Label != "Normalize" || it.IsChecked() {
		t.Errorf("expected saved audio filter Normalize unchecked, got %+v", it)
	}

	// Subtitles dynamic states: primary & secondary track, online sources incl. plugin provider, encodings
	if it := m.ItemByID("track.sub.3"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected sub track 3 radio checked, got %+v", it)
	}
	if it := m.ItemByID("track.secondSub.4"); it == nil || it.Type != mygo.MenuItemRadio || !it.IsChecked() {
		t.Errorf("expected secondary sub track 4 radio checked, got %+v", it)
	}
	if it := m.ItemByID("sub.onlineSource.plugin:com.example.sub:custom"); it == nil || it.Label != "Custom SubDB" {
		t.Errorf("expected plugin online subtitle provider in submenu, got %+v", it)
	}
	if it := m.ItemByID("sub.encoding.UTF-8"); it == nil || it.Type != mygo.MenuItemRadio {
		t.Errorf("expected UTF-8 encoding radio item, got %+v", it)
	}

	// Plugin dynamic submenu populated from registered plugin items
	if it := m.ItemByID("plugin.sub.io.iina.demo"); it == nil || len(it.Submenu) != 3 {
		t.Fatalf("expected plugin submenu with 3 items, got %+v", it)
	}
	if it := m.ItemByID("plugin.item.io.iina.demo.0"); it == nil || !it.IsChecked() || it.Label != "Fetch Metadata" {
		t.Errorf("expected checked plugin item Fetch Metadata, got %+v", it)
	}
	if it := m.ItemByID("plugin.item.io.iina.demo.2.0"); it == nil || it.Label != "Inspect Stream" {
		t.Errorf("expected nested plugin item Inspect Stream, got %+v", it)
	}
}

func TestBuildContextMenuAndDockMenu(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	mc := New(deps)

	ctxMenu := mc.BuildContextMenu(core)
	for _, id := range []string{"ctx.togglePause", "ctx.stop", "ctx.videoTrack", "ctx.audioTrack", "ctx.subTrack", "ctx.chapters", "ctx.screenshot", "ctx.fullScreen", "ctx.pip", "ctx.musicMode", "ctx.inspector", "ctx.settings"} {
		if ctxMenu.ItemByID(id) == nil {
			t.Errorf("context menu missing item %q", id)
		}
	}

	dockMenu := mc.BuildDockMenu()
	for _, id := range []string{"dock.open", "dock.openURL", "dock.newWindow", "dock.history", "dock.settings"} {
		if dockMenu.ItemByID(id) == nil {
			t.Errorf("dock menu missing item %q", id)
		}
	}
}

func TestRefreshAndLifecycleDynamicUpdates(t *testing.T) {
	deps, core, plugReg := setupTestMenuDeps(t)
	mc := New(deps)
	cleanup := mc.BindLifecycle()
	defer cleanup()

	if mc.CurrentMenu() == nil {
		t.Fatal("expected CurrentMenu populated after BindLifecycle")
	}
	if it := mc.CurrentMenu().ItemByID("playback.togglePause"); it == nil || it.Label != "Pause" {
		t.Fatalf("expected Pause while playing, got %+v", it)
	}

	// Mutating PlaybackInfo triggers automatic Refresh()
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePaused
		s.Muted = true
		s.AID = 1
	})
	if it := mc.CurrentMenu().ItemByID("playback.togglePause"); it == nil || it.Label != "Play" {
		t.Fatalf("expected Play after pause, got %+v", it)
	}
	if it := mc.CurrentMenu().ItemByID("audio.mute"); it == nil || !it.IsChecked() {
		t.Fatalf("expected Mute checked after mute")
	}
	if it := mc.CurrentMenu().ItemByID("track.audio.1"); it == nil || !it.IsChecked() {
		t.Fatalf("expected audio track 1 checked after track switch")
	}

	// Adding a plugin menu item triggers Refresh() automatically
	_ = plugReg.HostFor("io.iina.newplug").AddItem(plugin.MenuItem{
		Title:   "Run Action",
		Enabled: true,
	})
	if it := mc.CurrentMenu().ItemByID("plugin.item.io.iina.newplug.0"); it == nil || it.Label != "Run Action" {
		t.Fatalf("expected dynamically added plugin menu item, got %+v", it)
	}
}
