package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var testBrandSources = []vfs.SourceKind{
	"123pan", "pikpak", "jianguoyun", "nextcloud", "koofr", "infinicloud", "yandexdisk", "pcloud",
	"netflix", "apple-tv", "disney-plus",
	"ugreen", "zspace", "xiaomi", "huawei", "hikvision", "lenovo", "terramaster", "synology", "qnap",
}

func installTestSource(t *testing.T, a *Application, kind vfs.SourceKind) {
	t.Helper()
	id := "io.beeplayer.source." + string(kind)
	if _, active := a.Plugins.NativeSource(kind); active || a.Plugins.Plugin(id) != nil {
		t.Fatalf("%s was installed before the user chose it", id)
	}
	installed, err := sourceplugin.Store().InstallBundled(t.Context(), id, a.Plugins)
	checkPluginE2E(t, err)
	if installed.Builtin || !installed.Available() || installed.Manifest.Identifier != id {
		t.Fatalf("Store installation did not enable %s", id)
	}
}

func TestBuiltinSourceArtwork(t *testing.T) {
	// Given the user installed the brand plugins and saved a cloud account and a legacy folder.
	a := newV2App(t, t.TempDir())
	checkPluginE2E(t, a.ensureMediaPlatform())
	for _, kind := range testBrandSources {
		installTestSource(t, a, kind)
	}
	folder := library.Source{ID: "old-folder", Kind: "local", Name: "Videos", Endpoint: t.TempDir(),
		ConfigJSON: `{"pluginId":"obsolete.source.local"}`}
	checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), folder))
	drive, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: vfs.SourcePikPak, Name: "My films", Username: "user", Password: "pass", BrowseOnly: true})
	checkPluginE2E(t, err)
	// When the user opens Sources.
	w := a.newWelcomeWindow("test")
	defer w.Close()
	w.SelectNav(welcome.NavSources)
	view := ui.NewTester(w.View(), 1160, 900)
	defer view.Close()
	view.Frame()
	// Then every installed source, including file protocols, publishes its own artwork for the picker.
	for _, kind := range a.Plugins.NativeSourceKinds() {
		src, _ := a.Plugins.NativeSource(kind)
		installed := a.Plugins.Plugin(src.Manifest.Identifier)
		art := installed.IconImage()
		if art == nil || installed.Manifest.Icon == "" || art.Bounds().Dx() != art.Bounds().Dy() || art.Bounds().Dx() < 96 {
			t.Errorf("%s has no usable source icon", kind)
			continue
		}
		label := "Quick Connect " + string(kind)
		card, _ := view.Find(label)
		icon, ok := view.Find("Plugin Icon " + label)
		if !ok || !card.Contains(icon.Center()) || icon.W != 32 || icon.H != 32 {
			t.Errorf("%s icon missing or outside its picker card", kind)
		}
	}
	for _, id := range []string{folder.ID, drive.ID} {
		saved, ok := view.Find("Plugin Icon " + id)
		if !ok || saved.W != 40 || saved.H != 40 {
			t.Errorf("saved source %s lost its plugin icon", id)
		}
	}
	// Square App Store images use the same rounded mask as the other sources.
	frame := view.Image()
	for _, label := range []string{"Plugin Icon Quick Connect ftp", "Plugin Icon Quick Connect pikpak", "Plugin Icon " + drive.ID} {
		r, ok := view.Find(label)
		if !ok {
			t.Fatal(label)
		}
		x, y := int(r.X), int(r.Y)
		if frame.At(x+1, y+1) != frame.At(x-2, y+1) || frame.At(x+int(r.W)/2, y+2) == frame.At(x-2, y+1) {
			t.Errorf("%s should show a rounded tile with visible artwork", label)
		}
	}
}

func TestSourceArtworkAcrossWorkspaces(t *testing.T) {
	t.Run("user recognizes the same source in the browser and Studio", func(t *testing.T) {
		// Given a saved folder and the Studio store plugin.
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		_, err := sourceplugin.Store().InstallBundled(t.Context(), plugin.StudioID, a.Plugins)
		checkPluginE2E(t, err)
		folder, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: vfs.SourceLocal, Name: "Footage", LocalPath: t.TempDir()})
		checkPluginE2E(t, err)
		w := a.newWelcomeWindow("test")
		defer w.Close()
		// When the user opens the folder and then switches to Studio.
		w.OpenSource(folder.ID)
		view := ui.NewTester(w.View(), 1280, 900)
		defer view.Close()
		view.Frame()
		breadcrumb, browserOK := view.Find("Plugin Icon Breadcrumb " + folder.ID)
		w.SetWorkspaceMode(review.ModeStudio)
		view.Frame()
		row, _ := view.Find("Cull Source " + folder.ID)
		icon, studioOK := view.Find("Plugin Icon Cull " + folder.ID)
		// Then the source plugin artwork appears in both navigation areas.
		if !browserOK || breadcrumb.W != 16 || !studioOK || !row.Contains(icon.Center()) {
			t.Fatalf("folder artwork missing: breadcrumb=%v Studio row=%v icon=%v", breadcrumb, row, icon)
		}
	})
}

func TestBuiltinMediaSources(t *testing.T) {
	for _, kind := range testBrandSources {
		t.Run("user can choose "+string(kind)+" after installing its Store plugin", func(t *testing.T) {
			// Given a fresh profile with no installed source packages.
			a := newV2App(t, t.TempDir())
			id := "io.beeplayer.source." + string(kind)
			// When the user installs this brand from the Store.
			installTestSource(t, a, kind)
			// Then the connector is active under its stable brand ID.
			src, ok := a.Plugins.NativeSource(kind)
			if !ok || src.Manifest.Identifier != id || !src.Installable {
				t.Fatalf("missing Store source %s", id)
			}
		})
	}
	t.Run("user saves a Netflix catalog without a scan or credential", func(t *testing.T) {
		// Given a new profile with only the Netflix connector installed from the Store.
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		installTestSource(t, a, vfs.SourceNetflix)
		// Even a stale client sending credentials cannot store them.
		cfg := welcome.SourceConfig{Name: "Netflix", Kind: "netflix", APIKey: "test-local-secret", PrivateKeyPath: "/invalid/should-never-be-read"}
		// When the user adds the subscription source and then tries to add it twice.
		row, err := a.AddVFSSource(t.Context(), cfg)
		checkPluginE2E(t, err)
		// Then there is one browsing source and no file scan.
		if row.ScanEnabled || row.Kind != "netflix" || row.SecretRef != "" || strings.Contains(row.ConfigJSON, cfg.APIKey) {
			t.Fatalf("unsafe source config %s", row.Kind)
		}
		var saved welcome.SourceConfig
		checkPluginE2E(t, json.Unmarshal([]byte(row.ConfigJSON), &saved))
		if saved.PluginID != "io.beeplayer.source.netflix" {
			t.Fatal(saved.PluginID)
		}
		if _, err = a.AddVFSSource(t.Context(), cfg); err == nil {
			t.Fatal("duplicate platform and market accepted")
		}
		if _, _, ok := a.activeCatalog(row.ID); !ok {
			t.Fatal("missing catalog")
		}
	})
}

func addStreamingTestSource(t *testing.T, a *Application) library.Source {
	t.Helper()
	installTestSource(t, a, vfs.SourceNetflix)
	row, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: vfs.SourceNetflix})
	checkPluginE2E(t, err)
	if row.SecretRef != "" || row.ScanEnabled {
		t.Fatal("platform index must be credential-free and scan-free")
	}
	return row
}

// Surface: bundled store plugins, a fresh library and the catalog used by the poster grid.
func TestStreamingIndexPosters(t *testing.T) {
	for _, tc := range []struct {
		kind        vfs.SourceKind
		title, imdb string
	}{
		{vfs.SourceAppleTV, "Foundation", "tt0804484"},
		{vfs.SourceNetflix, "Stranger Things", "tt4574334"},
		{vfs.SourceDisneyPlus, "The Mandalorian", "tt8111088"},
	} {
		t.Run("user sees posters before opening any "+tc.kind.StreamingName()+" title", func(t *testing.T) {
			// Given an empty library, no metadata services and a newly installed index.
			a := newV2App(t, t.TempDir())
			disableV2BuiltinMetadata(t, a)
			checkPluginE2E(t, a.ensureMediaPlatform())
			installTestSource(t, a, tc.kind)
			src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: tc.kind})
			checkPluginE2E(t, err)
			lib := welcomeLibrary{welcomeBridge{app: a}}

			// When the user browses the first page and searches for a show.
			page, err := lib.CatalogPage(t.Context(), src.ID, vfs.CatalogQueryRequest{Limit: 30}, false)
			checkPluginE2E(t, err)
			search, err := lib.CatalogPage(t.Context(), src.ID, vfs.CatalogQueryRequest{Query: tc.imdb}, false)
			checkPluginE2E(t, err)

			// Then each poster points to its own work, with no dependency on a prior detail scrape.
			if len(page.Items) != 30 {
				t.Fatalf("expected a full page, got %d titles", len(page.Items))
			}
			if len(search.Items) != 1 || search.Items[0].ExternalIDs["imdb"] != tc.imdb {
				t.Fatalf("missing %s from search", tc.title)
			}
			for _, card := range append(page.Items, search.Items...) {
				if id := card.ExternalIDs["imdb"]; id != "" && card.PosterKey != "https://live.metahub.space/poster/medium/"+id+"/img" {
					t.Fatalf("%s (%s) has poster %q", card.Title, id, card.PosterKey)
				}
			}
		})
	}

	t.Run("user sees a newly scraped poster replace the index image on an open detail", func(t *testing.T) {
		// Given a streaming detail opened before the local library has artwork.
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		src := addStreamingTestSource(t, a)
		lib := welcomeLibrary{welcomeBridge{app: a}}
		ctx := t.Context()
		page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{Query: "tt4574334"}, false)
		checkPluginE2E(t, err)
		if len(page.Items) != 1 {
			t.Fatalf("expected one Stranger Things result, got %d", len(page.Items))
		}
		card := page.Items[0]
		detail, err := lib.CatalogDetail(ctx, card.ID, "", "", false)
		checkPluginE2E(t, err)
		if detail.Detail.PosterKey == "" || detail.Detail.PosterKey != card.PosterKey {
			t.Fatal("index poster lost on opening detail")
		}
		// When a matching library poster becomes available.
		item := library.MediaItem{Kind: "series", Title: "Stranger Things", Year: 2016,
			ExternalIDsJSON: `{"imdb":"tt4574334"}`, PosterKey: "https://example.org/w342/local.jpg"}
		_, err = a.LibraryDB.PutWork(ctx, card.ID, item, nil)
		checkPluginE2E(t, err)
		// Then the refreshed detail prefers the library image, even at thumbnail size.
		if got := lib.CatalogDetailWithProgress(&detail.Detail).PosterKey; got != item.PosterKey {
			t.Fatalf("detail still shows %q", got)
		}
	})
}

func TestBuiltinMixedPlayback(t *testing.T) {
	for _, startExternal := range []bool{true, false} {
		t.Run(fmt.Sprintf("user sees both ways to watch from a cold catalog, streaming first %t", startExternal), func(t *testing.T) {
			// Given one movie service and an existing independently installed JS source with two episodes.
			ctx, dir := t.Context(), t.TempDir()
			installTestCatalogForWork(t, dir, "66732")
			a := v2App(t, dir, catalogTestID)
			disableV2BuiltinMetadata(t, a)
			js := addCatalog(t, a, "both", "Stranger Things")
			tv := addStreamingTestSource(t, a)
			b := welcomeLibrary{welcomeBridge{app: a}}
			start := js.ID
			if startExternal {
				start = tv.ID
			}
			// When the user opens only the chosen source, without visiting the other list.
			page, err := b.CatalogPage(ctx, start, vfs.CatalogQueryRequest{Category: "series", Query: "Stranger Things", Year: 2016}, false)
			checkPluginE2E(t, err)
			if len(page.Items) != 1 {
				t.Fatalf("catalog returned %d titles", len(page.Items))
			}
			id := page.Items[0].ID
			first, err := b.CatalogDetail(ctx, id, "", "", false)
			checkPluginE2E(t, err)
			b.DiscoverCatalogDetailRoutes(ctx, id, 1)
			d := b.CatalogDetailWithProgress(&first.Detail)
			// Then a single detail opens the correct platform or plays the JS source's own first episode.
			if len(d.ExternalTargets) != 1 || d.ExternalTargets[0].SourceID != tv.ID || d.ExternalTargets[0].ItemID != "tv/66732" {
				t.Fatalf("wrong platform targets %+v", d.ExternalTargets)
			}
			if len(d.Seasons) != 1 || len(d.Seasons[0].Episodes) < 1 {
				t.Fatalf("missing JS episodes %+v", d.Seasons)
			}
			ep := d.Seasons[0].Episodes[0]
			jsID := library.CatalogItemID(js.ID, "item:with:colons")
			if ep.SourceID != js.ID || ep.PlayURL != catalogPlayURL(jsID, js.ID, "catalog/ep-1", "") {
				t.Fatalf("wrong play route %q", ep.PlayURL)
			}
			u, err := url.Parse(ep.PlayURL)
			checkPluginE2E(t, err)
			_, err = a.catalogPlaybackContext(ctx, u)
			checkPluginE2E(t, err)
			ref := d.ExternalTargets[0]
			checkPluginE2E(t, a.dispatchExternal(ctx, ref, func(s string) error {
				if s != "https://www.netflix.com/title/80057281" {
					return fmt.Errorf("wrong platform page %q", s)
				}
				return nil
			}))
			progress, err := a.LibraryDB.ListWatchProgress(ctx)
			checkPluginE2E(t, err)
			if len(progress) != 0 {
				t.Fatal("handoff created playback history")
			}
			params, _ := json.Marshal(map[string]string{"sourceId": tv.ID, "itemId": "tv/66732", "path": "catalog/ep-1"})
			_, err = a.mcpCatalogPlay(ctx, ipc.DevRequest{Params: params})
			if err == nil || err.Error() != "external_only" {
				t.Fatalf("unexpected MCP response %v", err)
			}
			forged, err := url.Parse(catalogPlayURL(library.CatalogItemID(tv.ID, ref.ItemID), tv.ID, "catalog/ep-1", ""))
			checkPluginE2E(t, err)
			if _, err := a.catalogPlaybackContext(ctx, forged); !errors.Is(err, fs.ErrPermission) {
				t.Fatal("platform URL entered playback resolution", err)
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if err = a.dispatchExternal(cancelled, ref, nil); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			_, err = a.UpdateVFSSource(ctx, tv.ID, welcome.SourceConfig{Kind: vfs.SourceNetflix, Market: "gb"})
			checkPluginE2E(t, err)
			if err = a.dispatchExternal(ctx, ref, nil); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("stale region accepted", err)
			}
		})
	}
}

func TestBuiltinConnectionLifecycle(t *testing.T) {
	// Given the user has saved a private Nextcloud and public platform indexes.
	ctx, dir := t.Context(), t.TempDir()
	a := newV2App(t, dir)
	checkPluginE2E(t, a.ensureMediaPlatform())
	for _, kind := range []vfs.SourceKind{vfs.SourceNextcloud, vfs.SourceNetflix, vfs.SourceAppleTV, vfs.SourceDisneyPlus} {
		installTestSource(t, a, kind)
	}
	drive := welcome.SourceConfig{Kind: vfs.SourceNextcloud, URL: "https://dav.example.org/remote.php/dav/files/user/", Username: "owner", Password: "dav-password", ExportPath: "Shows", BrowseOnly: true}
	row, err := a.AddVFSSource(ctx, drive)
	checkPluginE2E(t, err)
	if row.ScanEnabled || strings.Contains(row.ConfigJSON, drive.Username) || strings.Contains(row.ConfigJSON, drive.Password) {
		t.Fatal("private WebDAV fields exposed or browsing triggered a scan")
	}
	// When editing a folder with masked credentials, changing the server must require new credentials.
	edit, err := sourceSettings(row)
	checkPluginE2E(t, err)
	edit.ExportPath = "Movies"
	updated, err := a.UpdateVFSSource(ctx, row.ID, edit)
	checkPluginE2E(t, err)
	edit.URL = "https://other.example.org/"
	if _, err := a.UpdateVFSSource(ctx, row.ID, edit); err == nil {
		t.Fatal("old credentials would have been sent to a new server")
	}
	netflix, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: vfs.SourceNetflix, APIKey: "catalog-secret"})
	checkPluginE2E(t, err)
	apple, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: vfs.SourceAppleTV, Market: "HK"})
	checkPluginE2E(t, err)
	if apple.SecretRef != "" || netflix.SecretRef != "" || strings.Contains(netflix.ConfigJSON, "catalog-secret") {
		t.Fatal("a platform index retained credentials")
	}
	disney, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: vfs.SourceDisneyPlus})
	checkPluginE2E(t, err)
	// A previous profile may refer to a now missing service key. Restore must
	// not need access to that key, and saving must drop the obsolete reference.
	apple.SecretRef = "vfs.source." + apple.ID + ".legacy"
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, apple))
	checkPluginE2E(t, a.DeleteVFSSource(ctx, netflix.ID))
	secrets := a.Secrets
	checkPluginE2E(t, a.Shutdown())
	// Then each connection is independent and works after reopening with the same key store.
	reopened := newV2App(t, dir)
	reopened.Secrets = secrets
	checkPluginE2E(t, reopened.ensureMediaPlatform())
	for _, want := range []library.Source{updated, apple, disney} {
		saved, err := reopened.LibraryDB.GetSource(ctx, want.ID)
		checkPluginE2E(t, err)
		if !sameSourceSettings(want, saved) || saved.ScanEnabled {
			t.Fatal("connection changed after restart", want.Kind)
		}
		provider, err := reopened.sourceProvider(ctx, saved.ID)
		checkPluginE2E(t, err)
		if string(provider.Kind()) != saved.Kind {
			t.Fatal("brand lost on reopen")
		}
	}
	cfg, err := sourceSettings(apple)
	checkPluginE2E(t, err)
	cfg.Name = "Renamed"
	edited, err := reopened.UpdateVFSSource(ctx, apple.ID, cfg)
	checkPluginE2E(t, err)
	if edited.SecretRef != "" || edited.ScanEnabled {
		t.Fatal("editing a legacy platform retained a secret or enabled a scan")
	}
}

func TestBuiltinExternalRequiresConfirmedIdentity(t *testing.T) {
	// Given a local movie with the same title and date but no shared identifier.
	idx := &welcomeLibraryIndex{sources: map[string]library.Source{"stream": {ID: "stream", Kind: "netflix"}}, items: []library.MediaItem{{ID: "other", Kind: "movie", Title: "Orchard", Year: 2024}}}
	target := itemDetailIdentity(library.MediaItem{Kind: "movie", Title: "Orchard", Year: 2024, ExternalIDsJSON: `{"tmdb":"9"}`})
	// When the user opens the streaming detail, then a weak candidate must stay separate.
	if got := idx.matchingDetailItems(target, "catalog:stream", "stream"); len(got) > 0 {
		t.Fatal("streaming actions merged on title and year alone")
	}
}

func TestBuiltinIndexedPlayback(t *testing.T) {
	// Given a scraped episode on a branded WebDAV connection and a matching subscription.
	ctx := t.Context()
	a := newV2App(t, t.TempDir())
	checkPluginE2E(t, a.ensureMediaPlatform())
	disableV2BuiltinMetadata(t, a)
	tv := addStreamingTestSource(t, a)
	installTestSource(t, a, vfs.SourcePikPak)
	drive := library.Source{ID: "drive", Name: "PikPak", Kind: string(vfs.SourcePikPak)}
	series := addMultiSourceItem(t, a.LibraryDB, drive, "series", "Stranger Things", "stranger", false, 1)
	series.Year, series.PosterKey = 2016, "local-stranger-poster"
	series.ExternalIDsJSON = `{"tmdb":"66732"}`
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, series))
	lib := welcomeLibrary{welcomeBridge{app: a}}
	// When opening the indexed work first, no streaming wall needs to be loaded.
	lib.DiscoverIndexedDetailRoutes(ctx, series.ID, 1)
	d, ok := lib.GetDetail(series.ID)
	if !ok || len(d.ExternalTargets) != 1 || d.ExternalTargets[0].SourceID != tv.ID {
		t.Fatal("missing action on the drive detail")
	}
	// The platform wall can reuse already scraped artwork without borrowing a file route.
	wall, err := lib.CatalogPage(ctx, tv.ID, vfs.CatalogQueryRequest{Query: "tt4574334"}, false)
	checkPluginE2E(t, err)
	if len(wall.Items) != 1 || wall.Items[0].PosterKey != series.PosterKey || wall.Items[0].SourceID != tv.ID {
		t.Fatalf("poster not shared across matching IDs: %+v", wall.Items)
	}
	// Then opening the streaming result still offers the drive's own episode and brand.
	id := library.CatalogItemID(tv.ID, "tv/66732")
	page, err := lib.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	d = lib.CatalogDetailWithProgress(&page.Detail)
	if len(d.ExternalTargets) != 1 || len(d.Seasons) != 1 || len(d.Seasons[0].Episodes) != 2 {
		t.Fatal("missing subscription or indexed episodes")
	}
	ep := d.Seasons[0].Episodes[0]
	if ep.SourceID != drive.ID || ep.SourceKind != vfs.SourcePikPak || !strings.HasPrefix(ep.PlayURL, "beeplayer-file:") {
		t.Fatalf("wrong playback target %q / %q / %q", ep.SourceID, ep.SourceKind, ep.PlayURL)
	}
}
