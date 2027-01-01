// Surface: source picker, NAS account login and network share setup.
package welcome

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestNASSetupSheet(t *testing.T) {
	for _, kind := range []SourceKind{"ugreen", "zspace", "xiaomi", "huawei", "hikvision", "lenovo", "terramaster", "synology", "qnap"} {
		t.Run("user connects "+string(kind)+" using the NAS service account", func(t *testing.T) {
			// Given just this NAS plugin, with no optional media server packages.
			w := New(WelcomeDeps{BuiltinSourceKinds: func() []SourceKind { return []SourceKind{kind} }})
			t.Cleanup(w.Close)
			w.SelectNav(NavSources)
			view := ui.NewTester(w.View(), 1080, 890)
			t.Cleanup(view.Close)
			view.Frame()
			server := kind == "ugreen" || kind == "zspace"
			group := "nas"
			if server {
				group = "media-server"
			}
			grid, _ := view.Find("Source Choices Grid " + group)
			card, ok := view.Find("Quick Connect " + string(kind))
			if !ok || !grid.Contains(card.Center()) {
				t.Fatalf("missing %s entry under %s", kind, group)
			}
			// When the user opens the brand setup sheet.
			if err := view.Click("Quick Connect " + string(kind)); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			// Then the name and help identify this device, with no generic API key field.
			f := w.sourceForm
			if f.name.Peek() != i18n.T("welcome.sources."+string(kind)+"Name") || !view.HasText(i18n.T("welcome.sourceForm.nasHint."+string(kind))) || view.HasText(i18n.T("welcome.sourceForm.apiKey")) {
				t.Fatal(view.Texts())
			}
			if server {
				if !view.HasText(i18n.T("welcome.sourceForm.nasAccount")) || view.HasText(i18n.T("welcome.sourceForm.nasFolder")) {
					t.Fatal(view.Texts())
				}
				return
			}
			if f.port.Peek() != "445" || !view.HasText(i18n.T("welcome.sourceForm.driveChoose")) || !view.HasText(i18n.T("welcome.sourceForm.driveBrowseOnly")) {
				t.Fatal(view.Texts())
			}
			f.host.Set("nas.local")
			f.exportPath.Set("Media/Shows/动画")
			f.browseOnly.Set(true)
			cfg := f.toConfig(nil)
			if cfg.Kind != kind || cfg.Share != "Media" || cfg.ExportPath != "Shows/动画" || !cfg.BrowseOnly {
				t.Fatal("scope and browse-only selection were lost")
			}
			f.loadFrom(SourceItem{ID: "saved", Kind: kind, Config: cfg})
			if f.exportPath.Peek() != "Media/Shows/动画" || f.port.Peek() != "445" {
				t.Fatal("editing changed the folder")
			}
		})
	}
}

func TestNASFolderPickerSamba(t *testing.T) {
	port := os.Getenv("BEEPLAYER_TEST_SAMBA_PORT")
	if port == "" {
		t.Skip("requires the local Samba test fixture")
	}
	t.Run("user chooses a share and a folder without granting access to the whole NAS", func(t *testing.T) {
		// Given a real Samba server with a Media share containing Shows.
		w := New(WelcomeDeps{BuiltinSourceKinds: func() []SourceKind { return []SourceKind{"xiaomi"} }})
		t.Cleanup(w.Close)
		w.SelectNav(NavSources)
		view := ui.NewTester(w.View(), 1120, 900)
		t.Cleanup(view.Close)
		view.Frame()
		click := func(name string) {
			t.Helper()
			waitUntilWelcome(t, view, func() bool { _, ok := view.Find(name); return ok }, name)
			if err := view.Click(name); err != nil {
				t.Fatal(err)
			}
			view.Frame()
		}
		// When the user browses shares and selects a nested media folder.
		click("Quick Connect xiaomi")
		f := w.sourceForm
		f.host.Set("127.0.0.1")
		f.port.Set(port)
		f.username.Set("viewer")
		f.password.Set("nas-test-only")
		view.Frame()
		click(i18n.T("welcome.sourceForm.driveChoose"))
		waitUntilWelcome(t, view, func() bool { _, ok := view.Find("Media"); return ok }, "Media share")
		if view.HasText("IPC$") || view.HasText(i18n.T("welcome.sourceForm.driveFolderUse")) {
			t.Fatal("system or server root selectable")
		}
		click("Media")
		click("Shows")
		click(i18n.T("welcome.sourceForm.driveFolderUse"))
		// Then the selection is scoped to the chosen subdirectory, ready to save.
		cfg := f.toConfig(nil)
		if cfg.Share != "Media" || cfg.ExportPath != "Shows" || !w.sourceModalOpen.Peek() {
			t.Fatal(cfg.Share, cfg.ExportPath)
		}
		assertReactiveClean(t, view)
	})
}
