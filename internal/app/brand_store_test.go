// Surface: Store installation and recovery of branded sources.
package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestBrandStore(t *testing.T) {
	t.Run("user sees the packages before installing any of them", func(t *testing.T) {
		// Given a clean profile, open Sources without signing in.
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		w := a.newWelcomeWindow("test")
		defer w.Close()
		w.SelectNav(welcome.NavSources)
		view := ui.NewTester(w.View(), 1280, 1660)
		defer view.Close()
		view.Frame()
		// Each connector has a single Store entry with artwork from the package.
		for _, kind := range testBrandSources {
			group := "media-server"
			switch {
			case kind.IsNASShare():
				group = "nas"
			case kind.IsWebDAVDrive():
				group = "cloud"
			case kind.IsStreaming():
				group = "streaming"
			}
			grid, _ := view.Find("Source Choices Grid " + group)
			card, ok := view.Find("Store Source " + string(kind))
			badge, tagged := view.Find("Store Badge " + string(kind))
			icon, art := view.Find("Plugin Icon Store Source " + string(kind))
			_, quick := view.Find("Quick Connect " + string(kind))
			if !ok || !tagged || !art || quick || !grid.Contains(card.Center()) || !card.Contains(badge.Center()) || !card.Contains(icon.Center()) {
				t.Errorf("%s: missing or misplaced Store card, badge or icon in %s", kind, group)
			}
		}
	})
	t.Run("user installs an index from Settings and opens it without an API key", func(t *testing.T) {
		// Given the real Store in Settings, choose Netflix.
		a, view, wait, click := sourceInstallView(t)
		a.SettingsWindow.OpenPluginDialog("io.beeplayer.source.netflix")
		wait("Install Netflix")
		click("Install Netflix")
		// Then the installation opens a single credential-free catalog.
		waitForPlugin(t, "Netflix index", func() bool {
			view.Frame()
			rows, err := a.LibraryDB.ListSources(t.Context())
			checkPluginE2E(t, err)
			for _, row := range rows {
				if row.Kind == "netflix" {
					_, _, active := a.activeCatalog(row.ID)
					return active && row.SecretRef == "" && !row.ScanEnabled && !a.SettingsWindow.IsPluginDialogOpen()
				}
			}
			return false
		})
		if _, open := view.Find("Add Source Sheet"); open {
			t.Fatal("platform index requested credentials")
		}
	})
	t.Run("user reinstalls a missing plugin from the saved account", func(t *testing.T) {
		// Given an old connection whose package is missing.
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		row := library.Source{ID: "saved", Kind: "netflix", Name: "Netflix", ConfigJSON: `{"pluginId":"io.beeplayer.source.netflix","market":"us"}`}
		checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), row))
		a.SettingsWindow = a.newSettingsWindow("test", "dev", nil)
		a.WelcomeWindow = a.newWelcomeWindow("test")
		w := a.WelcomeWindow
		w.SelectNav(welcome.NavSources)
		view := ui.NewTester(w.View(), 1160, 900)
		defer func() { view.SetLocale(""); view.Close() }()
		view.SetLocale("en")
		waitForPlugin(t, "saved source card", func() bool {
			view.Frame()
			_, ok := view.Find("Source Row saved")
			return ok
		})
		// When the user opens the saved connection, require explicit installation.
		w.OpenSource(row.ID)
		view.Advance(250 * time.Millisecond)
		waitForPlugin(t, "Store install action", func() bool {
			view.Frame()
			_, ok := view.Find("Install Netflix")
			return ok
		})
		if _, enabled := a.Plugins.NativeSource(vfs.SourceNetflix); enabled {
			t.Fatal("opening the old account silently installed an adapter")
		}
		checkPluginE2E(t, view.Click("Install Netflix"))
		waitForPlugin(t, "original connection restored", func() bool {
			view.Frame()
			_, _, ok := a.activeCatalog(row.ID)
			return ok && !a.SettingsWindow.IsPluginDialogOpen()
		})
		// Then the saved ID and region remain unchanged.
		saved, err := a.LibraryDB.GetSource(t.Context(), row.ID)
		checkPluginE2E(t, err)
		if !sameSourceSettings(saved, row) {
			t.Fatal("restoring the package replaced the original connection")
		}
	})
}
