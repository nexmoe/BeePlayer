package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

// Surface: desktop store, package installation, player sidebar and plugin menus.
func TestStorePlaybackTools(t *testing.T) {
	t.Run("user installs three independent playback tools and removes them without leaving player controls", func(t *testing.T) {
		// Given a new profile with no playback tools installed.
		profile := t.TempDir()
		a := newV2App(t, profile)
		store := sourceplugin.Store()
		entries := store.StoreCatalog()
		const cast, danmaku, skip = "io.beeplayer.cast", "io.beeplayer.danmaku", "io.beeplayer.skip-intro"
		for _, id := range []string{cast, danmaku, skip} {
			if a.Plugins.Plugin(id) != nil {
				t.Fatalf("%s was installed before the user opted in", id)
			}
			i := slices.IndexFunc(entries, func(e plugin.StoreEntry) bool { return e.ID == id })
			if i < 0 {
				t.Fatalf("%s is not in the store", id)
			}
			e := entries[i]
			if !e.IsOfficial() || e.EffectiveCategory() != plugin.CategoryPlayback || e.Manifest == nil || e.IconImage() == nil {
				t.Fatalf("missing playback package or store artwork for %s", id)
			}
			// An older host may support playback APIs but lack the required native tool.
			legacy := a.Plugins.HostProfile()
			legacy.Capabilities = []string{"player.snapshot@1", "player.control@1", "ui.render@1", "stage.hud@1"}
			if r := plugin.Evaluate(*e.Manifest, legacy); r.Status != "blocked" {
				t.Fatalf("incompatible host allowed to install %s: %+v", id, r)
			}
			// When the user installs each published archive from the store.
			p, err := store.InstallBundled(t.Context(), id, a.Plugins)
			checkPluginE2E(t, err)
			if p.Builtin || !p.Available() || p.Manifest.Version != e.Version {
				t.Fatalf("failed to install %s from the store", id)
			}
			for _, locale := range []string{"en", "zh-Hans", "ja", "ko"} {
				desc := e.Presentation(locale).Description
				if desc == "" || desc != p.Presentation(locale).Description {
					t.Errorf("%s description differs after installation in %s: %q", id, locale, desc)
				}
			}
		}
		checkPluginE2E(t, a.Shutdown())
		a = newV2App(t, profile)
		core := a.Players.NewPlayerCore()
		s := a.session(core)
		defer s.Sidebar.Close()
		// Each control appears in its player surface and disappears independently.
		contribution := func(slot, id string) bool {
			items := a.PluginSlots.ResolveSlot(slot, nil, nil).Items
			return slices.ContainsFunc(items, func(it pluginui.ResolvedItem) bool {
				return it.Mutation != nil && it.Mutation.PluginID == id
			})
		}
		tab := func(id string) bool { return contribution(pluginui.SlotMainSidebarTabs, id) }
		castButton := func() bool { return contribution(pluginui.SlotMainOSCRight, cast) }
		menu := func() bool { return len(a.PluginMenus.ItemsFor(skip+":"+core.Label())) > 0 }
		for _, id := range []string{cast, danmaku, skip} {
			if a.Plugins.State(id) != plugin.StateActive {
				t.Fatalf("%s did not activate: %+v", id, a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id}))
			}
		}
		if tab(cast) || !castButton() || !tab(danmaku) || !menu() {
			t.Fatalf("unexpected controls: cast sidebar=%v, cast OSC=%v, danmaku=%v, skip=%v", tab(cast), castButton(), tab(danmaku), menu())
		}
		core.Info.Update(func(s *player.Snapshot) {
			s.CurrentURL, s.State, s.PlaybackGeneration = "/movie.mp4", model.StatePaused, 1
		})
		castPlugin := a.Plugins.Plugin(cast)
		for _, width := range []float32{900, 345} {
			controls := ui.NewTester(s.Main.View, width, 600)
			controls.Frame()
			if width < 360 {
				checkPluginE2E(t, controls.Click("More Plugin Controls"))
				controls.Frame()
			}
			checkPluginE2E(t, controls.Click(castPlugin.Text(i18n.Locale(), castPlugin.Manifest.Name)))
			waitForPlugin(t, "Cast device chooser", func() bool {
				controls.Frame()
				return controls.HasText(castPlugin.Text(i18n.Locale(), "$t:nearby"))
			})
			controls.Close()
		}
		s.Sidebar.SetTrailingWidth(520)
		s.Sidebar.ShowPluginTab(danmaku + ":danmaku")
		view := ui.NewTester(s.Sidebar.RenderTrailing, 900, 760)
		defer view.Close()
		p := a.Plugins.Plugin(danmaku)
		waitForPlugin(t, "Danmaku sidebar", func() bool {
			view.Frame()
			return view.HasText(p.Text(i18n.Locale(), "$t:find"))
		})
		checkPluginE2E(t, a.Plugins.Uninstall(cast))
		if castButton() || !tab(danmaku) || !menu() {
			t.Fatal("removing Cast affected the other playback tools or left a Cast control")
		}
		checkPluginE2E(t, a.Plugins.Uninstall(danmaku))
		checkPluginE2E(t, a.Plugins.Uninstall(skip))
		if tab(danmaku) || menu() {
			t.Fatal("uninstalled tools still have visible controls")
		}
	})
}
