package sidebar

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func packSidebarTestPlugin(t *testing.T, id, name, sidebarTabName, entryJS string) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), id+".beeplugin")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatalf("create plugin zip: %v", err)
	}
	zw := zip.NewWriter(f)
	manifest := map[string]any{
		"beeplayerApiVersion": 1,
		"name":                name,
		"identifier":          id,
		"version":             "1.0.0",
		"author":              map[string]string{"name": "BeePlayer"},
		"entry":               "index.js",
		"permissions":         []string{},
	}
	if sidebarTabName != "" {
		manifest["sidebarTab"] = map[string]string{"name": sidebarTabName}
	}
	mb, _ := json.Marshal(manifest)
	w1, _ := zw.Create("Info.json")
	_, _ = w1.Write(mb)
	w2, _ := zw.Create("index.js")
	_, _ = w2.Write([]byte(entryJS))
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	_ = f.Close()
	return archive
}

func TestSidebarTopLevelPluginTabsAndLegacyCoexistence(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()

	// Install one existing plugin declaring sidebarTab to verify 100% coexistence.
	pm, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{})
	if err != nil {
		t.Fatalf("plugin.NewManager: %v", err)
	}
	t.Cleanup(func() { _ = pm.Close() })
	legacyPkg := packSidebarTestPlugin(t, "example.plugin.legacy-tab", "Legacy Panel", "LegacyTab", `// no-op`)
	if _, err := pm.InstallPackage(legacyPkg); err != nil {
		t.Fatalf("InstallPackage: %v", err)
	}
	if err := pm.PrepareInstalled("example.plugin.legacy-tab"); err != nil {
		t.Fatalf("Enable legacy plugin: %v", err)
	}

	ctrl := New(core, cfg, pm, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	var (
		mu      sync.Mutex
		actions []pluginui.ActionEvent
	)
	ctrl.SetPluginUI(reg, sdui, func(ev pluginui.ActionEvent) {
		mu.Lock()
		actions = append(actions, ev)
		mu.Unlock()
	})

	// Register a top-level plugin tab with SDUI content, badge, statusDot, and closable button.
	if err := sdui.Render("io.beeplayer.danmaku", "danmaku-list", &pluginui.SDUINode{
		Type: "column",
		Key:  "root",
		Children: []*pluginui.SDUINode{
			{Type: "heading", Key: "h", Props: map[string]any{"text": "Live Danmaku Feed", "level": 3}},
			{Type: "button", Key: "btn", Props: map[string]any{"label": "Send Bullet", "onClick": "send-bullet"}},
		},
	}); err != nil {
		t.Fatalf("sdui.Render: %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "danmaku-tab",
		PluginID: "io.beeplayer.danmaku",
		SlotID:   pluginui.SlotMainSidebarTabs,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "danmaku-list",
			Title:     "Danmaku",
			Icon:      "plugins",
			Badge:     "42",
			TopLevel:  true,
			Meta: map[string]any{
				"statusDot": "#34D399",
				"closable":  true,
			},
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(main.sidebar.tabs): %v", err)
	}

	ctrl.SetTrailingWidth(520)
	ctrl.Show(beeui.SidebarTranscript)
	tt := ui.NewTester(ctrl.RenderTrailing, 900, 640)
	t.Cleanup(tt.Close)

	// Both the top-level "Danmaku" plugin tab AND the legacy "Plugins" tab must appear on the underline bar!
	if _, ok := tt.Find("Danmaku"); !ok {
		t.Fatalf("expected top-level Danmaku tab on underline bar, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Plugins"); !ok {
		t.Fatalf("expected legacy Plugins tab coexisting on underline bar, texts=%v", tt.Texts())
	}

	// Switch to top-level Danmaku plugin tab and click SDUI button -> verifies ActionEvent dispatch!
	if err := tt.Click("Danmaku"); err != nil {
		t.Fatalf("click Danmaku tab: %v", err)
	}
	if ctrl.ActivePluginTab() != "io.beeplayer.danmaku:danmaku-tab" {
		t.Fatalf("expected ActivePluginTab=io.beeplayer.danmaku:danmaku-tab, got %q", ctrl.ActivePluginTab())
	}
	if !tt.HasText("Live Danmaku Feed") {
		t.Fatalf("expected SDUI content Live Danmaku Feed, texts=%v", tt.Texts())
	}
	if err := tt.Click("Send Bullet"); err != nil {
		t.Fatalf("click Send Bullet SDUI button: %v", err)
	}
	mu.Lock()
	got := append([]pluginui.ActionEvent(nil), actions...)
	mu.Unlock()
	if len(got) != 1 || got[0].Action != "send-bullet" || got[0].PluginID != "io.beeplayer.danmaku" {
		t.Fatalf("expected send-bullet ActionEvent, got %+v", got)
	}

	// Switch to legacy Plugins tab -> existing sidebarTab still works!
	if err := tt.Click("Plugins"); err != nil {
		t.Fatalf("click legacy Plugins tab: %v", err)
	}
	if !tt.HasText("LegacyTab") {
		t.Fatalf("expected existing sidebarTab 'LegacyTab' inside Plugins pane, texts=%v", tt.Texts())
	}

	// Re-open Danmaku tab and click its Close button -> closes tab and falls back to Transcript.
	if err := tt.Click("Danmaku"); err != nil {
		t.Fatalf("re-click Danmaku: %v", err)
	}
	if err := tt.Click("Close Danmaku"); err != nil {
		t.Fatalf("click Close Danmaku: %v", err)
	}
	if !ctrl.IsShowing(beeui.SidebarTranscript) {
		t.Fatal("expected closing active plugin tab to fall back to Transcript")
	}
	if _, ok := tt.Find("Danmaku"); ok {
		t.Fatal("expected closed plugin tab removed from tab bar")
	}
}

type fakeSlowPlaylistBuilder struct {
	delay time.Duration
	val   any
}

func (f fakeSlowPlaylistBuilder) BuildPlaylistMenu(index int) (any, error) {
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return f.val, nil
}

func TestPlaylistContextMenuPluginBuildPlaylistMenuAndTimeoutGuard(t *testing.T) {
	// 1. Verify 150ms per-plugin timeout guard directly: a slow plugin (400ms) is skipped
	// without stalling while fast plugins succeed cleanly!
	start := time.Now()
	items := collectPlaylistMenuFromBuilders([]PlaylistMenuBuilder{
		fakeSlowPlaylistBuilder{delay: 400 * time.Millisecond, val: map[string]any{"title": "Too Slow Item"}},
		fakeSlowPlaylistBuilder{delay: 0, val: map[string]any{"title": "Fast Plugin Item", "action": "fast-act"}},
	}, 0, playlistPluginMenuTimeout)
	elapsed := time.Since(start)
	if elapsed > 320*time.Millisecond {
		t.Fatalf("expected slow plugin guarded by 150ms timeout, took %v", elapsed)
	}
	if len(items) != 1 || items[0].Title != "Fast Plugin Item" {
		t.Fatalf("expected only Fast Plugin Item after slow plugin timeout, got %+v", items)
	}

	// 2. End-to-end with real plugin.Manager + moejs plugin + SlotRegistry main.sidebar.playlist.item!
	cfg := openTestConfig(t)
	core := newTestCore()
	pm, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{})
	if err != nil {
		t.Fatalf("plugin.NewManager: %v", err)
	}
	t.Cleanup(func() { _ = pm.Close() })

	pkg := packSidebarTestPlugin(t, "example.plugin.plmenu", "PL Menu", "", `
		beeplayer.playlist.registerMenuItemBuilder(index => [
			{ title: "Inspect Episode #" + (index + 1), enabled: true, action: "inspect-pl" }
		]);
	`)
	if _, err := pm.InstallPackage(pkg); err != nil {
		t.Fatalf("InstallPackage: %v", err)
	}
	if err := pm.PrepareInstalled("example.plugin.plmenu"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if err := pm.AddPlayer("example.plugin.plmenu", core); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}

	ctrl := New(core, cfg, pm, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	reg := pluginui.NewSlotRegistry()
	var (
		mu      sync.Mutex
		actions []pluginui.ActionEvent
	)
	ctrl.SetPluginUI(reg, nil, func(ev pluginui.ActionEvent) {
		mu.Lock()
		actions = append(actions, ev)
		mu.Unlock()
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "pl-badge-act",
		PluginID: "io.beeplayer.meta",
		SlotID:   pluginui.SlotMainSidebarPlaylistItem,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:   pluginui.SurfaceModeAction,
			Title:  "Fetch Episode Info",
			Badge:  "BGM",
			Action: "fetch-ep",
		},
	})

	ctrl.Show(beeui.SidebarPlaylist)
	tt := ui.NewTester(ctrl.RenderTrailing, 440, 640)
	t.Cleanup(tt.Close)

	// Row badge from main.sidebar.playlist.item should appear.
	if !tt.HasText("BGM") {
		t.Fatalf("expected playlist row badge BGM, texts=%v", tt.Texts())
	}

	// Right-click Episode 1 row -> verify BOTH plugin playlist menu item AND SlotRegistry item appear!
	if err := tt.RightClick("Episode 1"); err != nil {
		t.Fatalf("RightClick Episode 1: %v", err)
	}
	menuLabels := tt.Menu()
	hasPluginItem := false
	hasSlot := false
	for _, lbl := range menuLabels {
		if strings.Contains(lbl, "Inspect Episode #1") {
			hasPluginItem = true
		}
		if strings.Contains(lbl, "Fetch Episode Info") {
			hasSlot = true
		}
	}
	if !hasPluginItem {
		t.Fatalf("expected plugin playlist menu item 'Inspect Episode #1' in context menu, got %v", menuLabels)
	}
	if !hasSlot {
		t.Fatalf("expected SlotRegistry item 'Fetch Episode Info' in context menu, got %v", menuLabels)
	}

	if err := tt.ChooseMenuItem("Fetch Episode Info"); err != nil {
		t.Fatalf("ChooseMenuItem(Fetch Episode Info): %v", err)
	}
	mu.Lock()
	got := append([]pluginui.ActionEvent(nil), actions...)
	mu.Unlock()
	if len(got) == 0 || got[0].Action != "fetch-ep" {
		t.Fatalf("expected fetch-ep action from playlist context menu, got %+v", got)
	}
}

func TestSidebarTranscriptToolbarAndCueSlots(t *testing.T) {
	cfg := openTestConfig(t)
	core := newTestCore()

	// Create a real temporary SRT file so Transcript loads cues cleanly!
	srtPath := filepath.Join(t.TempDir(), "demo.srt")
	srtData := "1\n00:00:01,000 --> 00:00:04,000\nHello from BeePlayer transcript\n\n2\n00:00:05,000 --> 00:00:08,000\nSecond line of dialogue\n"
	if err := os.WriteFile(srtPath, []byte(srtData), 0600); err != nil {
		t.Fatalf("write srt: %v", err)
	}
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL = "/movies/demo.mkv"
		sn.SID = 1
		sn.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "subrip", External: true, ExternalFilename: srtPath, Selected: true},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	reg := pluginui.NewSlotRegistry()
	var (
		mu      sync.Mutex
		actions []pluginui.ActionEvent
	)
	ctrl.SetPluginUI(reg, nil, func(ev pluginui.ActionEvent) {
		mu.Lock()
		actions = append(actions, ev)
		mu.Unlock()
	})

	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "translate-all",
		PluginID: "io.beeplayer.sub-ai",
		SlotID:   pluginui.SlotMainSidebarTranscriptToolbar,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:   pluginui.SurfaceModeAction,
			Title:  "Translate Subtitles",
			Icon:   "languages",
			Action: "translate-all",
		},
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "cue-note",
		PluginID: "io.beeplayer.notes",
		SlotID:   pluginui.SlotMainSidebarTranscriptCue,
		Kind:     pluginui.MutationAugment,
		Surface: pluginui.SurfaceSpec{
			Mode:   pluginui.SurfaceModeAction,
			Title:  "Save Note",
			Badge:  "Note",
			Action: "save-cue-note",
		},
	})

	ctrl.SetTrailingWidth(520)
	ctrl.Show(beeui.SidebarTranscript)
	tt := ui.NewTester(ctrl.RenderTrailing, 600, 640)
	t.Cleanup(tt.Close)

	// Wait briefly for async SRT load to commit via dispatch.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("Hello from BeePlayer transcript") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("Hello from BeePlayer transcript") {
		t.Fatalf("expected loaded transcript cue, texts=%v", tt.Texts())
	}

	// Verify transcript toolbar plugin button & click dispatch.
	if err := tt.Click("Translate Subtitles"); err != nil {
		t.Fatalf("click Translate Subtitles toolbar button: %v", err)
	}
	// Verify cue augmentation badge/action button & click dispatch.
	if err := tt.Click("Save Note"); err != nil {
		t.Fatalf("click Save Note cue button: %v", err)
	}

	mu.Lock()
	got := append([]pluginui.ActionEvent(nil), actions...)
	mu.Unlock()
	if len(got) < 2 {
		t.Fatalf("expected 2 actions (toolbar + cue), got %+v", got)
	}
	if got[0].Action != "translate-all" || got[1].Action != "save-cue-note" {
		t.Fatalf("unexpected action sequence: %+v", got)
	}
	if got[1].Payload["cueId"] == nil || got[1].Payload["text"] == nil {
		t.Fatalf("expected cue payload metadata on save-cue-note, got %+v", got[1].Payload)
	}
}
