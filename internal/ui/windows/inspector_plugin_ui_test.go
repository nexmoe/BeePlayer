package windows

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func TestInspectorPluginCustomTabAndSectionTelemetryRows(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	win := NewInspectorWindow(core, cfg)
	t.Cleanup(win.Close)

	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	// 1. Register a custom plugin tab rendered via SDUI.
	if err := sdui.Render("io.beeplayer.danmaku", "inspector-danmaku", &pluginui.SDUINode{
		Type: "column",
		Key:  "root",
		Children: []*pluginui.SDUINode{
			{Type: "kv", Key: "k1", Props: map[string]any{"label": "Active Comments", "value": "128 / min"}},
			{Type: "kv", Key: "k2", Props: map[string]any{"label": "Render Time", "value": "0.42 ms"}},
		},
	}); err != nil {
		t.Fatalf("sdui.Render(inspector-danmaku): %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "danmaku-tab",
		PluginID: "io.beeplayer.danmaku",
		SlotID:   pluginui.SlotInspectorTabs,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "inspector-danmaku",
			Title:     "Danmaku",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(inspector.tabs): %v", err)
	}

	// 2. Register live plugin telemetry rows on General, Status, and System sections.
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "gen-row",
		PluginID: "io.beeplayer.vfs",
		SlotID:   pluginui.SlotInspectorSectionGeneral,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:    "VFS Provider",
			Subtitle: "WebDAV NAS",
		},
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "status-row",
		PluginID: "io.beeplayer.danmaku",
		SlotID:   pluginui.SlotInspectorSectionStatus,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:    "Danmaku FPS",
			Subtitle: "60.0 fps",
		},
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "sys-row",
		PluginID: "io.beeplayer.runtime",
		SlotID:   pluginui.SlotInspectorSectionSystem,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:    "Active Plugins",
			Subtitle: "3 loaded",
		},
	})

	win.SetPluginUI(reg, sdui, nil)

	tt := ui.NewTester(win.View, 480, 440)
	t.Cleanup(tt.Close)

	// Tab 0 (General) should display the General plugin telemetry row.
	if !tt.HasText("VFS Provider") || !tt.HasText("WebDAV NAS") {
		t.Fatalf("expected General plugin telemetry row, texts=%v", tt.Texts())
	}

	// Switch to Status tab (index 2) -> displays Status plugin telemetry row.
	win.SetActiveTab(2)
	tt.Frame()
	if !tt.HasText("Danmaku FPS") || !tt.HasText("60.0 fps") {
		t.Fatalf("expected Status plugin telemetry row, texts=%v", tt.Texts())
	}

	// Switch to System tab (index 4) -> displays System plugin telemetry row.
	win.SetActiveTab(4)
	tt.Frame()
	if !tt.HasText("Active Plugins") || !tt.HasText("3 loaded") {
		t.Fatalf("expected System plugin telemetry row, texts=%v", tt.Texts())
	}

	// Click custom "Danmaku" plugin tab -> renders SDUI custom tab content!
	if err := tt.Click("Danmaku"); err != nil {
		t.Fatalf("click custom Danmaku tab: %v", err)
	}
	if win.ActiveTab() != 5 {
		t.Fatalf("expected ActiveTab() == 5 for first plugin tab, got %d", win.ActiveTab())
	}
	if !tt.HasText("Active Comments") || !tt.HasText("128 / min") || !tt.HasText("0.42 ms") {
		t.Fatalf("expected custom plugin tab SDUI content, texts=%v", tt.Texts())
	}

	assertInspectorReactiveClean(t, tt)
}
