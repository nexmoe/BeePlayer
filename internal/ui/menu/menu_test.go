package menu

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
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
	_ = plugReg.HostFor("example.plugin.demo").AddItem(plugin.MenuItem{
		Title:   "Fetch Metadata",
		Enabled: true,
		Checked: true,
	})
	_ = plugReg.HostFor("example.plugin.demo").AddItem(plugin.MenuItem{Separator: true})
	_ = plugReg.HostFor("example.plugin.demo").AddItem(plugin.MenuItem{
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

	// Verify the six core player menus + App + Window + Help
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
	if it := m.ItemByID("plugin.sub.example.plugin.demo"); it == nil || len(it.Submenu) != 3 {
		t.Fatalf("expected plugin submenu with 3 items, got %+v", it)
	}
	if it := m.ItemByID("plugin.item.example.plugin.demo.0"); it == nil || !it.IsChecked() || it.Label != "Fetch Metadata" {
		t.Errorf("expected checked plugin item Fetch Metadata, got %+v", it)
	}
	if it := m.ItemByID("plugin.item.example.plugin.demo.2.0"); it == nil || it.Label != "Inspect Stream" {
		t.Errorf("expected nested plugin item Inspect Stream, got %+v", it)
	}
}

func TestBuildContextMenuAndDockMenu(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	mc := New(deps)

	ctxMenu := mc.BuildContextMenu(core)
	for _, id := range []string{"ctx.togglePause", "ctx.stop", "ctx.videoTrack", "ctx.audioTrack", "ctx.subTrack", "ctx.secondSubTrack", "ctx.chapters", "ctx.screenshot", "ctx.fullScreen", "ctx.pip", "ctx.musicMode", "ctx.inspector", "ctx.settings", "ctx.about"} {
		if ctxMenu.ItemByID(id) == nil {
			t.Errorf("context menu missing item %q", id)
		}
	}
	if ctxItems := ctxMenu.Items(); len(ctxItems) == 0 || ctxItems[len(ctxItems)-1].ID != "ctx.about" {
		t.Errorf("last context menu item = %v, want %q", ctxItems, "ctx.about")
	}

	dockMenu := mc.BuildDockMenu()
	for _, id := range []string{"dock.open", "dock.openURL", "dock.newWindow", "dock.history", "dock.settings"} {
		if dockMenu.ItemByID(id) == nil {
			t.Errorf("dock menu missing item %q", id)
		}
	}
}

func TestContextMenuSubtitleActionsWithoutTracks(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	t.Cleanup(core.Shutdown)
	core.Info.Update(func(s *player.Snapshot) {
		s.SID = 0
		s.SubTracks = nil
	})
	var loadTarget, searchTarget *player.Core
	deps.Actions.LoadExternalSubDialog = func(c *player.Core) { loadTarget = c }
	deps.Actions.ShowOnlineSubChooser = func(c *player.Core) { searchTarget = c }
	// Build the context menu for the clicked player with another player active.
	other := deps.Manager.NewPlayerCore()
	t.Cleanup(other.Shutdown)
	menu := New(deps).BuildContextMenu(core)
	primary := menu.ItemByID("ctx.subTrack")
	if primary == nil || len(primary.Submenu) != 4 || !primary.Submenu[0].IsChecked() {
		t.Fatalf("expected Off, a separator, and both subtitle actions, got %+v", primary)
	}
	for _, id := range []string{"ctx.loadExternalSub", "ctx.searchOnlineSub"} {
		item := menu.ItemByID(id)
		if item == nil || !item.IsEnabled() || item.Click == nil {
			t.Fatalf("missing enabled subtitle action %s: %+v", id, item)
		}
		item.Click(item, nil)
	}
	if loadTarget != core || searchTarget != core {
		t.Fatal("subtitle actions did not target the right-clicked player")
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
	_ = plugReg.HostFor("example.plugin.newplug").AddItem(plugin.MenuItem{
		Title:   "Run Action",
		Enabled: true,
	})
	if it := mc.CurrentMenu().ItemByID("plugin.item.example.plugin.newplug.0"); it == nil || it.Label != "Run Action" {
		t.Fatalf("expected dynamically added plugin menu item, got %+v", it)
	}
}

func TestMenusLocalizedAcrossAllFourLanguages(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	mc := New(deps)

	cases := []struct {
		locale   string
		fileMenu string
		openItem string
		pause    string
	}{
		{"en", "File", "Open…", "Pause"},
		{"zh-Hans", "文件", "打开…", "暂停"},
		{"ja", "ファイル", "開く…", "一時停止"},
		{"ko", "파일", "열기…", "일시 정지"},
	}

	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", tc.locale)

			appMenu := mc.BuildAppMenu()
			if it := appMenu.ItemByID("menu.file"); it == nil || it.Label != tc.fileMenu {
				t.Fatalf("locale %s: menu.file = %+v, want %q", tc.locale, it, tc.fileMenu)
			}
			if it := appMenu.ItemByID("file.open"); it == nil || it.Label != tc.openItem {
				t.Fatalf("locale %s: file.open = %+v, want %q", tc.locale, it, tc.openItem)
			}

			ctxMenu := mc.BuildContextMenu(core)
			if it := ctxMenu.ItemByID("ctx.togglePause"); it == nil || it.Label != tc.pause {
				t.Fatalf("locale %s: ctx.togglePause = %+v, want %q", tc.locale, it, tc.pause)
			}

			dockMenu := mc.BuildDockMenu()
			if it := dockMenu.ItemByID("dock.open"); it == nil || it.Label != tc.openItem {
				t.Fatalf("locale %s: dock.open = %+v, want %q", tc.locale, it, tc.openItem)
			}
		})
	}
}

type subtitleMenuBackend struct {
	recordingMenuBackend
	info *player.PlaybackInfo
}

func (b *subtitleMenuBackend) Get(name string, _ mpv.Format) (any, error) {
	s := b.info.Snapshot()
	switch name {
	case "sid":
		return int64(s.SID), nil
	case "secondary-sid":
		return int64(s.SecondSID), nil
	}
	return nil, nil
}

func (b *subtitleMenuBackend) Set(name string, _ mpv.Format, value any) error {
	b.info.Update(func(s *player.Snapshot) {
		switch name {
		case "sid":
			s.SID, _ = strconv.Atoi(value.(string))
		case "secondary-sid":
			s.SecondSID, _ = strconv.Atoi(value.(string))
		case "sub-visibility":
			s.SubVisible = value.(bool)
		case "secondary-sub-visibility":
			s.SecondSubVisible = value.(bool)
		}
	})
	return nil
}

func TestSubtitleMenuTracksFollowSelectionAndVisibility(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	core.Info.Update(func(s *player.Snapshot) { s.SecondSubVisible = false })
	core.MPV = mpv.NewController(&subtitleMenuBackend{info: core.Info})
	if err := core.MPV.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.MPV.Shutdown)
	mc := New(deps)
	t.Cleanup(mc.BindLifecycle())

	top := func() *mygo.Menu { return mc.CurrentMenu() }
	contextMenu := func() *mygo.Menu { return mc.BuildContextMenu(core) }
	check := func(menu *mygo.Menu, submenu, want string) *mygo.MenuItem {
		t.Helper()
		group := menu.ItemByID(submenu)
		if group == nil {
			t.Fatalf("missing submenu %s", submenu)
		}
		var target *mygo.MenuItem
		for _, item := range group.Submenu {
			if item.IsChecked() != (item.ID == want) {
				t.Fatalf("%s: radio item %s checked=%t, expected %s to be checked", submenu, item.ID, item.IsChecked(), want)
			}
			if item.ID == want {
				target = item
			}
		}
		if target == nil {
			t.Fatalf("%s: missing track %s", submenu, want)
		}
		if strings.HasSuffix(want, ".none") {
			label := i18n.T("common.noneAngle")
			if strings.HasPrefix(submenu, "ctx.") {
				label = i18n.T("common.off")
			}
			if target.Label != label {
				t.Fatalf("%s: off row label = %q, want %q", submenu, target.Label, label)
			}
		}
		return target
	}
	click := func(menu *mygo.Menu, submenu, track string) {
		t.Helper()
		group := menu.ItemByID(submenu)
		if group != nil {
			for _, item := range group.Submenu {
				if item.ID == track {
					item.Click(item, nil)
					return
				}
			}
		}
		t.Fatalf("%s: missing track %s", submenu, track)
	}

	check(top(), "sub.track", "track.sub.3")
	check(contextMenu(), "ctx.subTrack", "track.sub.3")
	click(contextMenu(), "ctx.subTrack", "track.sub.none")
	check(top(), "sub.track", "track.sub.none")
	check(contextMenu(), "ctx.subTrack", "track.sub.none")
	click(top(), "sub.track", "track.sub.3")
	check(contextMenu(), "ctx.subTrack", "track.sub.3")

	if err := core.SetSubVisible(false); err != nil {
		t.Fatal(err)
	}
	check(top(), "sub.track", "track.sub.none")
	check(contextMenu(), "ctx.subTrack", "track.sub.none")
	click(contextMenu(), "ctx.subTrack", "track.sub.3")
	check(top(), "sub.track", "track.sub.3")
	if !core.Info.Snapshot().SubVisible {
		t.Fatal("context menu selection left the subtitle hidden")
	}
	if err := core.SetSubVisible(false); err != nil {
		t.Fatal(err)
	}
	click(top(), "sub.track", "track.sub.3")
	check(contextMenu(), "ctx.subTrack", "track.sub.3")

	check(top(), "sub.secondTrack", "track.secondSub.none")
	check(contextMenu(), "ctx.secondSubTrack", "track.secondSub.none")
	click(contextMenu(), "ctx.secondSubTrack", "track.secondSub.4")
	check(top(), "sub.secondTrack", "track.secondSub.4")
	check(contextMenu(), "ctx.secondSubTrack", "track.secondSub.4")
	if err := core.SetSecondSubVisible(false); err != nil {
		t.Fatal(err)
	}
	// A visibility-only update must refresh the top menu even with a nonzero ID.
	check(top(), "sub.secondTrack", "track.secondSub.none")
	check(contextMenu(), "ctx.secondSubTrack", "track.secondSub.none")
	click(top(), "sub.secondTrack", "track.secondSub.4")
	check(contextMenu(), "ctx.secondSubTrack", "track.secondSub.4")
	click(contextMenu(), "ctx.secondSubTrack", "track.secondSub.none")
	check(top(), "sub.secondTrack", "track.secondSub.none")
	check(contextMenu(), "ctx.subTrack", "track.sub.3")
}

type recordingMenuBackend struct {
	mpv.Backend
	path string
}

func (*recordingMenuBackend) Start() error           { return nil }
func (*recordingMenuBackend) Close()                 {}
func (*recordingMenuBackend) Wake()                  {}
func (*recordingMenuBackend) Unobserve(uint64) error { return nil }
func (*recordingMenuBackend) Poll(d time.Duration) (mpv.Event, error) {
	time.Sleep(d)
	return mpv.Event{}, nil
}
func (b *recordingMenuBackend) Set(name string, _ mpv.Format, value any) error {
	if name == "stream-record" {
		b.path = value.(string)
	}
	return nil
}

func TestRecordingMenuTogglesInBothSurfaces(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	for _, key := range []config.Key{
		config.KeyRecordVideoFolder, config.KeyRecordAudioFolder, config.KeyRecordStreamFolder, config.KeyRecordLiveFolder,
	} {
		if err := cfg.Set(key, folder); err != nil {
			t.Fatal(err)
		}
	}
	backend := &recordingMenuBackend{}
	controller := mpv.NewController(backend)
	if err := controller.Start(); err != nil {
		t.Fatal(err)
	}
	mgr := player.NewManager(player.ManagerDeps{Config: cfg, NewMPV: func() *mpv.Controller { return controller }})
	core := mgr.NewPlayerCore()
	t.Cleanup(core.Shutdown)
	mgr.SetActive(core)
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = filepath.Join(folder, "clip.mkv")
	})
	mc := New(MenuDeps{Manager: mgr, Config: cfg})
	t.Cleanup(mc.BindLifecycle())
	for _, tc := range []struct {
		kind player.RecordKind
		ext  string
	}{
		{player.RecordVideo, ".mkv"}, {player.RecordAudio, ".mka"}, {player.RecordStream, ".ts"}, {player.RecordLive, ".ts"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			topID := "playback.recording." + string(tc.kind)
			contextID := "ctx.recording." + string(tc.kind)
			top := mc.CurrentMenu().ItemByID(topID)
			if top == nil || top.IsChecked() || !top.IsEnabled() {
				t.Fatalf("could not start recording from the top menu: %+v", top)
			}
			top.Click(top, nil)
			if core.RecordingKind() != tc.kind || filepath.Dir(backend.path) != folder || filepath.Ext(backend.path) != tc.ext {
				t.Fatalf("active recording = %q (%q)", core.RecordingKind(), backend.path)
			}
			if !mc.CurrentMenu().ItemByID(topID).IsChecked() {
				t.Fatal("top menu did not refresh its checkmark")
			}
			right := mc.BuildContextMenu(core).ItemByID(contextID)
			if right == nil || !right.IsChecked() || !right.IsEnabled() {
				t.Fatalf("context menu did not reflect recording: %+v", right)
			}
			right.Click(right, nil)
			if core.IsRecording() || backend.path != "" || mc.CurrentMenu().ItemByID(topID).IsChecked() {
				t.Fatal("context action did not stop and clear the recording checkmark")
			}
			right = mc.BuildContextMenu(core).ItemByID(contextID)
			right.Click(right, nil)
			if core.RecordingKind() != tc.kind || !mc.CurrentMenu().ItemByID(topID).IsChecked() {
				t.Fatal("context action did not start and check the recording")
			}
			top = mc.CurrentMenu().ItemByID(topID)
			top.Click(top, nil)
			if msg := core.Info.Snapshot().LastOSD; core.IsRecording() || msg.Type != model.OSDRecordingStopped {
				t.Fatalf("top action did not stop recording and display OSD: %+v", msg)
			}
		})
	}
}

func TestRecordingMenuLabelsInAllLocales(t *testing.T) {
	tester := ui.NewTester(func() {}, 1, 1)
	t.Cleanup(tester.Close)
	t.Cleanup(func() { tester.SetLocale("") })
	mc := &MenuController{}
	for _, tc := range []struct {
		locale, title, stop string
		actions             []string
	}{
		{i18n.LangEnglish, "Recording", "Stop Recording", []string{"Record Video", "Record Audio", "Record Media Stream", "Record Live Stream"}},
		{i18n.LangChineseSimplified, "录制", "停止录制", []string{"录制视频", "录制音频", "录制媒体流", "录制直播流"}},
		{i18n.LangJapanese, "録画・録音", "記録を停止", []string{"動画を録画", "音声を録音", "メディアストリームを記録", "ライブ配信を記録"}},
		{i18n.LangKorean, "녹화 및 녹음", "기록 중지", []string{"동영상 녹화", "오디오 녹음", "미디어 스트림 저장", "라이브 스트림 저장"}},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			tester.SetLocale(tc.locale)
			snap := player.Snapshot{State: model.StatePlaying}
			core := &player.Core{}
			menu := mc.buildRecordingMenu("playback.recording", core, snap)
			if menu.Label != tc.title {
				t.Errorf("submenu title = %q, want %q", menu.Label, tc.title)
			}
			var labels []string
			for _, item := range menu.Submenu {
				labels = append(labels, item.Label)
			}
			if !slices.Equal(labels, tc.actions) {
				t.Errorf("recording actions = %q, want %q", labels, tc.actions)
			}
			snap.RecordingKind = player.RecordAudio
			menu = mc.buildRecordingMenu("ctx.recording", core, snap)
			active := mygo.NewMenu(menu.Submenu).ItemByID("ctx.recording." + string(player.RecordAudio))
			if active == nil || !active.IsChecked() || active.Label != tc.stop {
				t.Errorf("active action = %+v, want checked %q", active, tc.stop)
			}
		})
	}
}

func TestPlaybackStepMenuItemsDoNotHijackBareArrowKeys(t *testing.T) {
	deps, _, _ := setupTestMenuDeps(t)
	mc := New(deps)
	m := mc.BuildAppMenu()
	for _, id := range []string{"playback.stepForward", "playback.stepBackward"} {
		item := m.ItemByID(id)
		if item == nil {
			t.Fatalf("menu item %q not found", id)
		}
		if item.Accelerator != "" {
			t.Errorf("menu item %q has Accelerator %q; bare arrow accelerators hijack MainWindow key hold", id, item.Accelerator)
		}
	}
}
