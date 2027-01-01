package menu

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Surface: desktop player plugin menu.
func TestPlayerPluginMenu(t *testing.T) {
	t.Run("user sees only the active window's commands beside global commands", func(t *testing.T) {
		// Given a global tool with separate commands for two movies.
		reg := NewPluginMenuRegistry(nil)
		for id, label := range map[string]string{"tools": "Settings", "tools:player-1": "Mark A", "tools:player-2": "Mark B"} {
			if err := reg.HostFor(id).AddItem(plugin.MenuItem{Title: label}); err != nil {
				t.Fatal(err)
			}
		}
		mc := &MenuController{deps: MenuDeps{PluginMenus: reg}}
		// When the second window is active.
		m := mc.buildPluginMenu(player.NewCore(2, player.CoreDeps{}))
		// Then its commands share one submenu, with no actions from the first window.
		i := slices.IndexFunc(m.Submenu, func(item *mygo.MenuItem) bool { return item.ID == "plugin.sub.tools" })
		if i < 0 || len(m.Submenu[i].Submenu) != 2 || m.Submenu[i].Submenu[0].Label != "Settings" || m.Submenu[i].Submenu[1].Label != "Mark B" {
			t.Fatal("expected Settings and Mark B in one menu for the second movie")
		}
	})
	t.Run("user can open a playback tool even when its tab is scrolled out of view", func(t *testing.T) {
		// Given a playback plugin that contributes a sidebar tab.
		slots := pluginui.NewSlotRegistry()
		if err := slots.RegisterMutation(pluginui.SlotMutation{
			PluginID: "io.beeplayer.cast", ID: "cast", SlotID: pluginui.SlotMainSidebarTabs, Kind: pluginui.MutationInsert,
			Surface: pluginui.SurfaceSpec{Title: "Cast", Mode: pluginui.SurfaceModeSDUI, SurfaceID: "cast", TopLevel: true},
		}); err != nil {
			t.Fatal(err)
		}
		core := player.NewCore(2, player.CoreDeps{})
		var current *player.Core
		var tab string
		mc := &MenuController{deps: MenuDeps{PluginUI: slots, OnOpenPluginTab: func(c *player.Core, key string) { current, tab = c, key }}}
		// When opening Cast from the plugin menu.
		m := mc.buildPluginMenu(core)
		for _, item := range m.Submenu {
			if item.Label == "Cast" && !item.Disabled && item.Click != nil {
				item.Click(item, nil)
			}
		}
		// Then the sidebar opens in the selected player.
		if current != core || tab != "io.beeplayer.cast:cast" {
			t.Fatalf("wrong player or tab %q", tab)
		}
	})
}
