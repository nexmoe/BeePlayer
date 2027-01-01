package app

import (
	"os"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: opt-in live OpenStream integration, isolated desktop profile.
func TestOpenStreamLive(t *testing.T) {
	t.Run("user sees a working channel logo from the public Chinese IPTV preset", func(t *testing.T) {
		// Given a real checkout of OpenStream and an isolated library.
		root := os.Getenv("BEEPLAYER_TEST_OPENSTREAM")
		if root == "" {
			t.Skip("set BEEPLAYER_TEST_OPENSTREAM to run live IPTV integration")
		}
		const id = "org.beeplayer.openstream"
		dir := t.TempDir()
		a := v2App(t, dir)
		dev, err := a.Plugins.LoadDevelopment(root)
		checkPluginE2E(t, err)
		if dev.Manifest.Identifier != id || !dev.Development {
			t.Fatal("wrong development plugin")
		}
		src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "IPTV", PluginID: id, PluginFields: map[string]string{"mode": "iptv_zho"}})
		checkPluginE2E(t, err)
		// When the user scans the provider.
		checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		result, err := a.ScanSource(t.Context(), src.ID)
		checkPluginE2E(t, err)
		// Then the library can decode an actual channel logo.
		rows, err := a.LibraryDB.ListMediaItems(t.Context())
		checkPluginE2E(t, err)
		posters := 0
		loaded := false
		for _, row := range rows {
			meta := library.DecodeMediaMetadata(row.MetadataJSON)
			if row.Kind != "video" || !meta.Live || meta.PluginLibrary == nil || len(meta.PluginLibrary.Categories) != 1 || meta.PluginLibrary.Categories[0].Label != "电视直播" || len(meta.PluginLibrary.Filters) == 0 {
				t.Fatalf("missing channel metadata for %s", row.Title)
			}
			if row.PosterKey == "" {
				continue
			}
			posters++
			if !loaded && posters <= 10 && !strings.Contains(row.PosterKey, "i.imgur.com") {
				if _, err := a.Library.Artwork.Get(t.Context(), row.PosterKey, library.ArtworkCard); err == nil {
					t.Logf("loaded poster for %s", row.Title)
					loaded = true
				} else {
					t.Log(err)
				}
			}
		}
		t.Logf("%d visited, %d items, %d with artwork", result.Visited, len(rows), posters)
		for _, source := range []string{"lifecycle", "vfs", "network", "js.console"} {
			if records := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: source}); len(records) == 0 {
				t.Errorf("no %s diagnostics", source)
			}
		}
		if !loaded {
			t.Fatal("no usable poster")
		}
	})
}
