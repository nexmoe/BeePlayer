package mainwin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

// Surface: native playback window with a real unified sidebar, stage and slot registry.
func TestPlayerSkins(t *testing.T) {
	t.Run("user swaps sides while watching and resizes from the video edge", func(t *testing.T) {
		// Given a playing movie and a docked playlist.
		w, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
		if err := cfg.Set(config.KeyDisableAnimations, true); err != nil {
			t.Fatal(err)
		}
		tm := pluginui.NewThemeManager()
		w.SetPluginUI(nil, nil, nil, tm, nil)
		ctrl.Show(beeui.SidebarPlaylist)
		v := ui.NewTester(w.View, 1260, 720)
		defer v.Close()
		v.Frame()
		// When the skin docks the panel on the left without closing the playlist.
		if err := tm.SetLayout("skin", pluginui.Layout{PlayerSidebar: "left"}); err != nil {
			t.Fatal(err)
		}
		v.Frame()
		side, shown := v.Find("Trailing Sidebar")
		stage, video := v.Find("Video Stage")
		handle, resizable := v.Find("Sidebar Resize Indicator")
		// Then the panel, video and resize target touch at their shared divider.
		if !shown || !video || !resizable || side.X != 0 || side.W != stage.X || handle.X != stage.X {
			t.Fatalf("left dock side=%v video=%v handle=%v", side, stage, handle)
		}
		at := ui.Point{X: handle.X + handle.W/2, Y: handle.Y + handle.H/2}
		v.Drag(at, ui.Point{X: at.X + 60, Y: at.Y})
		v.Frame()
		wider, _ := v.Find("Trailing Sidebar")
		if wider.W <= side.W {
			t.Fatalf("dragging right must widen the left panel: %v -> %v", side, wider)
		}
		tm.SetOverridesEnabled(false)
		v.Frame()
		side, _ = v.Find("Trailing Sidebar")
		stage, _ = v.Find("Video Stage")
		if side.X != stage.W || stage.X != 0 || side.W != wider.W {
			t.Fatalf("stock placement %v %v", side, stage)
		}
	})
	t.Run("user sees a custom HUD and timeline caption and gets native overlays back when the plugin unloads", func(t *testing.T) {
		// Given a HUD from another provider and an enabled video skin.
		w, _, _, _ := newRealSidebarTestMainWindow(t)
		stage := pluginui.NewStageState()
		text := func(msg string) *pluginui.SDUINode {
			return &pluginui.SDUINode{Type: "text", Props: map[string]any{"text": msg}}
		}
		stage.SetHUD(pluginui.HUDTopLeft, "stats", "status", text("Player statistics"))
		reg := pluginui.NewSlotRegistry()
		store := pluginui.NewSDUISurfaceStore()
		store.SetBatchInterval(0)
		w.SetPluginUI(reg, store, stage, nil, nil)
		// When the skin replaces the HUD and augments the seek bar.
		for slot, kind := range map[string]pluginui.MutationKind{pluginui.SlotMainStageHUD: pluginui.MutationReplace, pluginui.SlotMainOSCTimeline: pluginui.MutationAugment} {
			if e := reg.RegisterMutation(pluginui.SlotMutation{PluginID: "skin", ID: slot, SlotID: slot, Kind: kind, Surface: pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeSDUI, SurfaceID: slot}}); e != nil {
				t.Fatal(e)
			}
			if e := store.Render("skin", slot, text("New "+slot)); e != nil {
				t.Fatal(e)
			}
		}
		v := ui.NewTester(w.View, 1280, 720)
		defer v.Close()
		v.Frame()
		// Then both arrive in their slots and the provider survives the skin being disabled.
		if !v.HasText("New main.stage.hud") || !v.HasText("New main.osc.timeline") || v.HasText("Player statistics") {
			t.Fatalf("skin %v", v.Texts())
		}
		reg.UnregisterPlugin("skin")
		v.Frame()
		if !v.HasText("Player statistics") || v.HasText("New main.stage.hud") || v.HasText("New main.osc.timeline") {
			t.Fatalf("restore %v", v.Texts())
		}
	})
}
