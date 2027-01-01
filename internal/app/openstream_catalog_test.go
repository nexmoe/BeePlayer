package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Add the catalog through the real form, once, for all subsequent operations.
func openStreamCatalog(t *testing.T, a *Application) (*vfs.PluginSource, welcomeSources) {
	t.Helper()
	ws := welcomeSources{welcomeBridge{app: a}}
	w := a.newWelcomeWindow("test")
	tt := ui.NewTester(w.View(), 1440, 980)
	defer tt.Close()
	w.SelectNav(welcome.NavSources)
	tt.Frame()
	checkPluginE2E(t, tt.Click("Plugin Source Provider "+openStreamID))
	tt.Frame()
	for _, hidden := range []string{"片源地址 (URL)", "Referer（可选）", "User-Agent（可选）", "量子资源"} {
		if _, ok := tt.Find(hidden); ok {
			t.Fatalf("unexpected field %s", hidden)
		}
	}
	// When the user accepts the defaults, then one subscription reaches all sites.
	checkPluginE2E(t, tt.Click(i18n.T("welcome.sourceForm.save")))
	tt.Frame()
	var id string
	var count int
	for _, src := range ws.ListSources() {
		if src.Kind != welcome.SourcePlugin || src.Name != "OpenStream" {
			continue
		}
		count++
		id = src.ID
	}
	if count != 1 {
		t.Fatalf("expected one subscription, got %d", count)
	}
	backend, err := a.sourceProvider(t.Context(), id)
	checkPluginE2E(t, err)
	return backend.(*vfs.PluginSource), ws
}

func TestOpenStreamCatalogForm(t *testing.T) {
	a := openStreamApp(t)
	for _, schema := range a.pluginSourceSchemas() {
		if schema.PluginID != openStreamID {
			continue
		}
		if len(schema.Fields) == 0 || schema.Fields[0].Key != "mode" {
			t.Fatal("missing mode selector")
		}
		mode := schema.Fields[0]
		if len(mode.Choices) != 3 || mode.Default != "aggregate" || !strings.HasPrefix(mode.Choices[0].Label, "全部内容") ||
			mode.Choices[0].Value != "aggregate" || mode.Choices[1].Value != "m3u" || mode.Choices[2].Value != "cms" {
			t.Fatalf("unexpected mode menu, default %q count %d", mode.Default, len(mode.Choices))
		}
		for _, opt := range mode.Choices {
			if strings.Contains(strings.ToLower(opt.Label), "panda") || strings.Contains(opt.Value, "panda") {
				t.Fatal("retired site in add menu")
			}
		}
		p, ws := openStreamCatalog(t, a)
		rows, err := ws.ListDir(t.Context(), p.ID(), "sites")
		checkPluginE2E(t, err)
		if len(rows) != 17 {
			t.Fatalf("got %d sites", len(rows))
		}
		return
	}
	t.Fatal("missing source schema")
}

func TestOpenStreamCatalog(t *testing.T) {
	// Given just one source added with the defaults.
	a := openStreamApp(t)
	p, ws := openStreamCatalog(t, a)
	ctx := t.Context()
	root, err := ws.ListDir(ctx, p.ID(), "")
	checkPluginE2E(t, err)
	// When entering it, then content categories precede the optional site directory.
	want := []string{"movies", "series", "anime", "shows", "live", "open-cinema", "hls-streams", "sites"}
	if len(root) != len(want) || root[0].Name != "电影" {
		t.Fatalf("root: %+v", root)
	}
	for i, dir := range root {
		info, e := p.Stat(ctx, dir.Path)
		if dir.Path != want[i] || e != nil || !info.IsDir || info.Name != dir.Name {
			t.Errorf("category %s: %v", dir.Path, e)
		}
	}
	for folder, count := range map[string]int{"open-cinema": 4, "hls-streams": 3} {
		items, err := ws.ListDir(ctx, p.ID(), folder)
		checkPluginE2E(t, err)
		if len(items) != count {
			t.Fatalf("%s has %d items", folder, len(items))
		}
		for _, item := range items {
			if item.PlayURL == "" || item.ArtworkURL == "" {
				t.Fatalf("incomplete item %s", item.Path)
			}
			_, err := a.Library.Artwork.Get(ctx, item.ArtworkURL, library.ArtworkCard)
			checkPluginE2E(t, err)
		}
	}
	rows, err := ws.ListDir(ctx, p.ID(), "sites")
	checkPluginE2E(t, err)
	if len(rows) != 17 {
		t.Fatalf("%d sites", len(rows))
	}
	got := map[string]bool{}
	for _, r := range rows {
		if got[r.Path] || !r.IsDir || !strings.HasPrefix(r.Path, "sites/") {
			t.Fatal("invalid site")
		}
		got[r.Path] = true
		info, err := p.Stat(ctx, r.Path)
		if err != nil || info.Name != r.Name {
			t.Fatalf("invalid site %q", r.Path)
		}
	}
}

func TestOpenStreamLegacySites(t *testing.T) {
	// Given existing subscriptions from v1.3, when reopening them, then old paths remain readable.
	a := openStreamApp(t)
	ctx := t.Context()
	p := openStreamSource(t, a, "panda", "")
	for key, n := range map[string]int{"ikanpp-official": 4, "dongpiandi": 5, "changzhang": 15} {
		// Single-site and aggregate instances must return the same catalogue.
		single := openStreamSource(t, a, "panda_"+key, "")
		direct, err := single.List(ctx, "")
		checkPluginE2E(t, err)
		group, err := p.List(ctx, key)
		checkPluginE2E(t, err)
		if len(group) != n || len(direct) != n || key+"/"+direct[0].Path != group[0].Path {
			t.Fatalf("%s categories: %d vs %d", key, len(group), len(direct))
		}
	}
}

// Explicitly opt into live network and native playback. Keep signed URLs out of test logs.
func TestOpenStreamSitesRemote(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_CATALOG") != "1" {
		t.Skip("set BEEPLAYER_TEST_CATALOG=1 for live catalogues")
	}
	for _, key := range strings.Fields("lzi modu ffzy ukzy hongniu ikun guangsu wujin 360zy subo huya bfzy dyttzy jyzy ikanpp-official dongpiandi changzhang") {
		t.Run("user opens "+key, func(t *testing.T) {
			// Given a clean profile with the real provider and a public site.
			a := openStreamApp(t)
			p := openStreamSource(t, a, "aggregate", "")
			ctx := t.Context()
			cats, err := p.List(ctx, "sites/"+key)
			checkPluginE2E(t, err)
			if len(cats) == 0 {
				t.Fatal("no categories")
			}
			items, err := p.List(ctx, cats[0].Path)
			checkPluginE2E(t, err)
			if len(items) > 0 && strings.HasPrefix(items[0].Path, cats[0].Path+"/t-") {
				items, err = p.List(ctx, items[0].Path)
				checkPluginE2E(t, err)
			}
			var title vfs.Entry
			for _, item := range items {
				if item.IsDir && strings.Contains(item.Path, "/v-") && item.ArtworkURL != "" {
					title = item
					break
				}
			}
			if title.Name == "" {
				t.Fatal("no titles with posters")
			}
			t.Logf("%s: %d categories, %s", key, len(cats), title.Name)
			// When the user opens a title, then metadata and a playable episode are available.
			eps, err := p.List(ctx, title.Path)
			checkPluginE2E(t, err)
			if len(eps) == 0 {
				t.Fatal("no episodes")
			}
			ep := eps[0]
			meta, err := p.Metadata(ctx, ep.Path)
			checkPluginE2E(t, err)
			if meta.Title == "" || ep.ArtworkURL == "" || len(ep.Filters["site"]) == 0 {
				t.Fatal("missing title, artwork or site")
			}
			s, err := p.ResolvePlaybackStream(ctx, ep.Path)
			checkPluginE2E(t, err)
			if !s.Direct || !strings.HasPrefix(s.URL, "http") {
				t.Fatal("no direct stream")
			}
			t.Logf("%s: %d episodes, %s", key, len(eps), s.Format)
			if os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") == "1" {
				playOpenStream(t, a, p, ep.Path, 18*time.Second)
			}
		})
	}
}

func TestOpenStreamCatalogPlayback(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_CATALOG") != "1" {
		t.Skip("opt in to remote catalog tests")
	}
	// Given one source, use the actual welcome window bridge including its search timeout.
	a := openStreamApp(t)
	p, ws := openStreamCatalog(t, a)
	ctx := t.Context()
	for _, via := range []string{"电影", "剧集", "动漫", "综艺", "search"} {
		t.Run(via, func(t *testing.T) {
			// When opening a movie from either entry point.
			var rows []welcome.BrowserEntry
			if via == "search" {
				rows = ws.SearchFiles("大闹天宫")
			} else {
				root, err := ws.ListDir(ctx, p.ID(), "")
				checkPluginE2E(t, err)
				for _, dir := range root {
					if dir.Name == via {
						rows, err = ws.ListDir(ctx, p.ID(), dir.Path)
						checkPluginE2E(t, err)
						break
					}
				}
				posters := 0
				for _, row := range rows {
					if row.ArtworkURL != "" {
						posters++
					}
				}
				if posters < 5 {
					t.Fatalf("only %d titles with artwork", posters)
				}
			}
			for _, card := range rows {
				if card.SourceID != p.ID() || !card.IsDir || card.ArtworkURL == "" {
					continue
				}
				if via == "search" && (!strings.Contains(card.Name, "大闹天宫") || strings.Contains(card.Name, "解说")) {
					continue
				}
				eps, err := ws.ListDir(ctx, p.ID(), card.Path)
				checkPluginE2E(t, err)
				if len(eps) == 0 || eps[0].IsDir || eps[0].PlayURL == "" {
					t.Fatalf("no playable item for %s", card.Name)
				}
				m, err := p.Metadata(ctx, eps[0].Path)
				checkPluginE2E(t, err)
				if m.Title == "" || eps[0].ArtworkURL == "" {
					t.Fatal("missing title or poster")
				}
				t.Logf("%s: %d results, %s, %d episodes", via, len(rows), card.Name, len(eps))
				// Then the first item is playable without choosing a site.
				if os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") == "1" {
					playOpenStream(t, a, p, eps[0].Path, 30*time.Second)
					s := a.Players.Active().Info.Snapshot()
					if got := s.DisplayTitle(true); !strings.Contains(got, card.Name) {
						t.Errorf("player title %q missing program %q", got, card.Name)
					} else {
						assertOpenStreamTitle(t, a, got)
					}
				}
				return
			}
			t.Fatalf("no matching titles with artwork (%d rows)", len(rows))
		})
	}
	// The same saved source must handle a live channel and then switch back
	// to seekable public films and HLS samples.
	for _, sample := range []struct{ folder, query, path string }{
		{"live", "CCTV+ 1", ""},
		{"open-cinema", "Sintel", "open-cinema/sintel.mp4"},
		{"hls-streams", "Mux Demo", "hls-streams/mux-demo.m3u8"},
	} {
		t.Run(sample.folder, func(t *testing.T) {
			rows, err := ws.ListDir(ctx, p.ID(), sample.folder)
			checkPluginE2E(t, err)
			if len(rows) == 0 {
				t.Fatal("empty collection")
			}
			for _, hit := range ws.SearchFiles(sample.query) {
				if hit.SourceID != p.ID() || hit.IsDir || hit.PlayURL == "" || !strings.HasPrefix(hit.Path, sample.folder+"/") {
					continue
				}
				if sample.path != "" && hit.Path != sample.path {
					continue
				}
				info, err := p.Stat(ctx, hit.Path)
				checkPluginE2E(t, err)
				meta, err := p.Metadata(ctx, hit.Path)
				checkPluginE2E(t, err)
				live := sample.folder == "live"
				if info.Live != live || meta.Title == "" {
					t.Fatal("invalid title or live flag")
				}
				t.Logf("%s: %d entries, %s", sample.folder, len(rows), meta.Title)
				if os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") == "1" {
					playOpenStream(t, a, p, hit.Path, 45*time.Second)
					s := a.Players.Active().Info.Snapshot()
					if s.Live != live || s.CanSeek() == live || live && s.Duration != 0 {
						t.Fatalf("live=%t seekable=%t duration=%.2f", s.Live, s.CanSeek(), s.Duration)
					}
				}
				return
			}
			t.Fatal("no matching playable search result")
		})
	}
}

// Test the native library after saving, independently of the provider browser.
func TestOpenStreamSavedLibrary(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_CATALOG") != "1" {
		t.Skip("opt in to remote catalog tests")
	}
	a := openStreamApp(t)
	p, _ := openStreamCatalog(t, a)
	ctx := t.Context()
	waitSavedCatalog(t, a, p.ID())
	files, err := a.LibraryDB.ListMediaFiles(ctx, p.ID())
	checkPluginE2E(t, err)
	counts := map[string]int{}
	for _, f := range files {
		root, _, _ := strings.Cut(f.Path, "/")
		counts[root]++
		if root == "sites" || strings.Contains(f.Path, "/pages/") {
			t.Fatalf("alternative browser directory indexed: %s", f.Path)
		}
	}
	t.Logf("indexed files by folder: %v", counts)
	for _, key := range []string{"movies", "series", "anime", "shows", "live", "open-cinema", "hls-streams"} {
		if counts[key] == 0 {
			t.Errorf("missing %s entries", key)
		}
	}
	rescanStart := time.Now()
	rescan, err := a.ScanSource(ctx, p.ID())
	checkPluginE2E(t, err)
	t.Logf("incremental rescan in %s: visited=%d updated=%d skipped=%d", time.Since(rescanStart).Round(time.Millisecond), rescan.Visited, rescan.Updated, rescan.Skipped)
	if rescan.Skipped <= rescan.Updated {
		t.Fatalf("expected incremental rescan to skip most unchanged entries: %+v", rescan)
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	films := lib.ListMedia(welcome.MediaMovie, false)
	series := lib.ListMedia(welcome.MediaSeries, false)
	t.Logf("native tabs: %d movies, %d series", len(films), len(series))
	if len(films) < 10 || len(series) < 10 {
		t.Fatal("missing indexed titles in native tabs")
	}
	for _, show := range series {
		eps, err := a.LibraryDB.ListEpisodes(ctx, show.ID)
		checkPluginE2E(t, err)
		if len(eps) == 0 || eps[0].Title == "" {
			t.Fatalf("missing episodes for %s", show.Title)
		}
	}
	// Exercise the rendered tabs, including those derived from indexed facets.
	w := a.newWelcomeWindow("test")
	tt := ui.NewTester(w.View(), 1440, 980)
	defer tt.Close()
	w.SelectNav(welcome.NavAllMedia)
	tt.Frame()
	for _, label := range []string{"开放电影", "HLS"} {
		if _, found := tt.Find(label); found {
			t.Errorf("unexpected library tab: %s", label)
		}
	}
	for _, label := range []string{i18n.T("welcome.nav.movies"), i18n.T("welcome.nav.series"), "动漫", "综艺", "电视直播", "在线点播"} {
		checkPluginE2E(t, tt.Click(label))
		tt.Frame()
		t.Logf("selected library tab: %s", label)
	}
	// Prefer the title used to reproduce the empty tab when it is still
	// in the feed. Open it by library ID, as the native movie card does.
	for i, film := range films {
		if film.Title == "无间特警" {
			films[0], films[i] = film, films[0]
			break
		}
	}
	for _, film := range films {
		if film.PosterKey != "" && film.PluginLibrary != nil && strings.HasPrefix(film.PosterKey, "http") {
			hits, err := a.Library.Search(ctx, film.Title, 10)
			checkPluginE2E(t, err)
			if len(hits) == 0 {
				t.Fatal("movie missing from local search")
			}
			if os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") == "1" {
				checkPluginE2E(t, a.PlayMediaItem(ctx, film.ID, ""))
				waitOpenStream(t, a, film.Title, 45*time.Second)
				assertOpenStreamTitle(t, a, film.Title)
			}
			return
		}
	}
	t.Fatal("missing movie artwork")
}

func waitSavedCatalog(t *testing.T, a *Application, sourceID string) {
	t.Helper()
	// Join the one-shot index started by the actual form. Calling ScanSource
	// here would hide a regression where saving never populates the library.
	a.media.sourceMu.Lock()
	scan := a.media.scans[sourceID]
	a.media.sourceMu.Unlock()
	if scan != nil {
		select {
		case <-scan.done:
			t.Logf("visited %d files in %d folders", scan.result.Visited, scan.result.Directories)
			checkPluginE2E(t, scan.err)
		case <-time.After(110 * time.Second):
			progress, _ := a.SourceScanProgress(sourceID)
			t.Fatalf("scan did not complete: %+v", progress)
		}
	}
}
