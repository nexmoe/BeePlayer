package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestCatalogPluginSettingsApplyLive(t *testing.T) {
	const id = "org.example.home-prefs"
	dir := t.TempDir()
	installV2(t, dir, id, false, map[string]any{
		"permissions":      []string{"beeplayer-source", "ui-slots", "preferences"},
		"activationEvents": []string{"onStartup"},
		"settingsSchema": map[string]any{
			"page": map[string]string{"id": "chart-settings", "title": "Chart preferences"},
			"sections": []any{map[string]any{"id": "charts", "items": []any{
				map[string]any{"type": "toggle", "key": "home.visible", "title": "Show film chart", "default": true},
				map[string]any{"type": "select", "key": "layout", "title": "Style", "options": []string{"ranking", "shelf"}, "default": "ranking"},
				map[string]any{"type": "select", "key": "order", "title": "Order", "options": []string{"a,b", "b,a"}, "default": "a,b"},
				map[string]any{"type": "input", "key": "other", "title": "Unrelated", "default": "private"},
			}}},
		},
	}, `
	globalThis.notified = null;
	beeplayer.preferences.onChange("home.visible", value => {globalThis.notified = value})
	beeplayer.vfs.registerProvider({
		id:"charts",name:"Charts",scan:false,scrape:false,configSchema:{fields:[]},
		library:{
			catalog:{version:1,categories:["movies","series"]},
			layout:{preset:"media",slots:{"welcome.home.sections":[
				{id:"a",label:"Film chart",kind:"insert",category:"movies",settings:{visible:"home.visible",presentation:"layout",order:"order"},placement:{position:"first",priority:10}},
				{id:"b",label:"TV chart",kind:"insert",category:"series",settings:{presentation:"layout",order:"order"},placement:{position:"first",priority:20}}
			]}}
		},
		list:()=>[],stat:path=>({path}),
		queryCatalog:r=>({items:[{id:r.category,mediaKind:"movie",title:r.category+" pick"}]}),
		getCatalogDetail:r=>({card:{id:r.id,mediaKind:"movie",title:r.id}}),
		resolveStream:()=>{throw new Error("unexpected playback")}
	})
	`)
	t.Run("native page and running provider", func(t *testing.T) {
		a := v2App(t, dir, id)
		source, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id})
		checkPluginE2E(t, err)
		inst := a.Plugins.GlobalInstance(id)
		w := a.newWelcomeWindow("test")
		a.WelcomeWindow = w
		w.SelectNav(welcome.NavHome)
		view := ui.NewTester(w.View(), 1160, 850)
		defer view.Close()
		key := "@catalog/" + source.ID + ":"
		wait := func(name string, ok func() bool) {
			t.Helper()
			waitForPlugin(t, name, func() bool { view.Frame(); return ok() })
		}
		left := func(first, second string) bool {
			x, ok1 := view.Find("Home Ranking " + key + first)
			y, ok2 := view.Find("Home Ranking " + key + second)
			return ok1 && ok2 && x.X < y.X
		}
		wait("schema defaults", func() bool { return left("a", "b") && view.HasText("movies pick") })
		checkPluginE2E(t, a.setPluginSetting(id, "order", "b,a"))
		wait("reordered charts", func() bool { return left("b", "a") })
		sw := a.newSettingsWindow("test", "dev", nil)
		defer sw.Close()
		sw.SelectPage("chart-settings")
		settings := ui.NewTester(sw.View(), 1080, 760)
		defer settings.Close()
		settings.Frame()
		checkPluginE2E(t, settings.Click("Show film chart"))
		settings.Frame()
		wait("hidden chart", func() bool { return !view.HasText("Film chart") && view.HasText("series pick") })
		wait("live preference", func() bool {
			v, err := inst.Eval("notified === false && beeplayer.preferences.get('home.visible') === false")
			return err == nil && v == true
		})
		checkPluginE2E(t, a.setPluginSetting(id, "layout", "shelf"))
		wait("poster shelf", func() bool { _, ok := view.Find("Home Catalog Row " + key + "b"); return ok })
		if a.Plugins.GlobalInstance(id) != inst {
			t.Fatal("setting reloaded plugin")
		}
		if a.setPluginSetting(id, "layout", "invalid") == nil || a.setPluginSetting(id, "unknown", true) == nil {
			t.Fatal("accepted undeclared preference")
		}
		if _, ok := a.Plugins.LayoutSettings(id)["other"]; ok {
			t.Fatal("non-layout preference exposed")
		}
	})
	t.Run("survives relaunch and rejected writes", func(t *testing.T) {
		a := v2App(t, dir, id)
		prefs := a.Plugins.LayoutSettings(id)
		if prefs["layout"] != "shelf" || prefs["home.visible"] != false || prefs["order"] != "b,a" {
			t.Fatal(prefs)
		}
		file := filepath.Join(dir, "plugins", ".preferences", id+".json")
		checkPluginE2E(t, os.Rename(file, file+".bak"))
		checkPluginE2E(t, os.Mkdir(file, 0700))
		if a.setPluginSetting(id, "home.visible", true) == nil || a.Plugins.LayoutSettings(id)["home.visible"] != false {
			t.Fatal("failed write changed the live value")
		}
	})
}
