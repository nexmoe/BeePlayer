package menu

import (
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func TestMenuPluginUISlotsContextDockAndAppPreservingLegacy(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)

	reg := pluginui.NewSlotRegistry()
	var dispatched []pluginui.ActionEvent
	deps.PluginUI = reg
	deps.OnPluginAction = func(ev pluginui.ActionEvent) {
		dispatched = append(dispatched, ev)
	}

	// Register main.contextMenu, menu.dock, menu.app.playback, and custom menu.app.anime items.
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "ctx-sync",
		PluginID: "io.beeplayer.sync",
		SlotID:   pluginui.SlotMainContextMenu,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:  "Share Sync Room",
			Action: "share-room",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(main.contextMenu): %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "dock-discover",
		PluginID: "io.beeplayer.anime",
		SlotID:   pluginui.SlotMenuDock,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:  "Open Airing Schedule",
			Action: "open-airing",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(menu.dock): %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "pb-skip-op",
		PluginID: "io.beeplayer.sponsor",
		SlotID:   "menu.app.playback",
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:  "Skip Current Intro",
			Action: "skip-intro",
			Meta:   map[string]any{"accelerator": "CmdOrCtrl+Shift+S"},
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(menu.app.playback): %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "anime-sync",
		PluginID: "io.beeplayer.anime",
		SlotID:   "menu.app.anime",
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:  "Sync Bangumi Progress",
			Action: "sync-bgm",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(menu.app.anime): %v", err)
	}

	mc := New(deps)

	// 1. Verify BuildContextMenu contains main.contextMenu item & dispatches ActionEvent.
	ctxMenu := mc.BuildContextMenu(core)
	ctxItem := ctxMenu.ItemByID("pluginui.main.contextMenu.io.beeplayer.sync.ctx-sync")
	if ctxItem == nil || ctxItem.Label != "Share Sync Room" {
		t.Fatalf("expected Share Sync Room in BuildContextMenu, got %+v", ctxItem)
	}
	ctxItem.Click(ctxItem, nil)

	// 2. Verify BuildDockMenu contains menu.dock item & dispatches ActionEvent.
	dockMenu := mc.BuildDockMenu()
	dockItem := dockMenu.ItemByID("pluginui.menu.dock.io.beeplayer.anime.dock-discover")
	if dockItem == nil || dockItem.Label != "Open Airing Schedule" {
		t.Fatalf("expected Open Airing Schedule in BuildDockMenu, got %+v", dockItem)
	}
	dockItem.Click(dockItem, nil)

	// 3. Verify BuildAppMenu contains menu.app.playback item, custom menu.app.anime top group,
	// AND preserves 100% of existing PluginMenuRegistry submenus ("Fetch Metadata").
	appMenu := mc.BuildAppMenu()
	pbItem := appMenu.ItemByID("pluginui.menu.app.playback.io.beeplayer.sponsor.pb-skip-op")
	if pbItem == nil || pbItem.Label != "Skip Current Intro" || pbItem.Accelerator != "CmdOrCtrl+Shift+S" {
		t.Fatalf("expected Skip Current Intro in Playback menu, got %+v", pbItem)
	}
	pbItem.Click(pbItem, nil)

	topLabels := make([]string, 0, len(appMenu.Items()))
	for _, it := range appMenu.Items() {
		topLabels = append(topLabels, it.Label)
	}
	if !slices.Contains(topLabels, "Anime") {
		t.Fatalf("expected custom top-level 'Anime' menu group from menu.app.anime, got %v", topLabels)
	}
	if legacyItem := appMenu.ItemByID("plugin.item.example.plugin.demo.0"); legacyItem == nil || legacyItem.Label != "Fetch Metadata" {
		t.Fatalf("expected existing PluginMenuRegistry item preserved, got %+v", legacyItem)
	}

	if len(dispatched) != 3 {
		t.Fatalf("expected 3 dispatched plugin actions, got %+v", dispatched)
	}
	if dispatched[0].Action != "share-room" || dispatched[1].Action != "open-airing" || dispatched[2].Action != "skip-intro" {
		t.Fatalf("unexpected dispatched actions: %+v", dispatched)
	}
}
