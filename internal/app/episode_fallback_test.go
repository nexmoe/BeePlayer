package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: native detail view, SQLite, artwork cache and local HTTP image files.
func TestEpisodeArtFallback(t *testing.T) {
	t.Run("user sees a poster for missing and broken episode images and a real still when available", func(t *testing.T) {
		// Given a series with a red poster, no backdrop, and a green still only for episode three.
		dir := t.TempDir()
		for name, fill := range map[string]color.RGBA{"series.png": {235, 8, 10, 255}, "episode.png": {8, 230, 10, 255}} {
			img := image.NewRGBA(image.Rect(0, 0, 320, 180))
			draw.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
			file, err := os.Create(filepath.Join(dir, name))
			checkPluginE2E(t, err)
			checkPluginE2E(t, png.Encode(file, img))
			checkPluginE2E(t, file.Close())
		}
		server := httptest.NewServer(http.FileServer(http.Dir(dir)))
		defer server.Close()
		a := v2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		ctx := t.Context()
		item := library.MediaItem{ID: "tv", Kind: "series", Title: "City", PosterKey: server.URL + "/series.png"}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))
		for i, key := range []string{"", server.URL + "/gone.png", server.URL + "/episode.png"} {
			checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{ID: fmt.Sprint(i), SeriesID: item.ID, SeasonNum: 1, EpisodeNum: i + 1, StillKey: key}))
		}
		// When the user opens the episode shelf.
		if err := a.devOpen(ctx, "", "detail:"+item.ID); err == nil {
			t.Fatal("inspecting library details requires developer mode")
		}
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
		w := a.newWelcomeWindow("test")
		a.WelcomeWindow = w
		tt := ui.NewTester(w.View(), 1360, 920)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		checkPluginE2E(t, a.devOpen(ctx, "", "detail:"+item.ID))
		// Then the first two thumbnails show the series art and the last shows its own image.
		var pixels [3]color.RGBA
		if !awaitPluginCondition(3*time.Second, func() bool {
			// Advance the native fade even when rendering a frame takes longer under -race.
			tt.Advance(50 * time.Millisecond)
			img := tt.Image()
			for i := range pixels {
				r, ok := tt.Find(fmt.Sprintf("Episode Thumb S01E%02d", i+1))
				if !ok {
					return false
				}
				pixels[i] = img.RGBAAt(int(r.X+r.W/3), int(r.Y+r.H/3))
			}
			return pixels[0].R > 180 && pixels[0].G < 50 && pixels[1].R > 180 && pixels[1].G < 50 && pixels[2].G > 180 && pixels[2].R < 50
		}) {
			t.Fatalf("wanted red, red, green. rendered %v", pixels)
		}
	})
}

func TestDetailScrapeRetry(t *testing.T) {
	t.Run("user retries a failed metadata lookup, sees no match and can still view the series", func(t *testing.T) {
		// Given the catalog is installed, but the available metadata service is offline.
		const pluginID = "org.example.series"
		dir := t.TempDir()
		installV2(t, dir, pluginID, true, map[string]any{"permissions": []string{"beeplayer-source"}}, `beeplayer.vfs.registerProvider({
			id:"shows", name:"Series",scan:false,scrape:false,library:{scrapeOnOpen:true,categories:[{id:"series",label:"TV"}]},
			list:()=>[],stat:path=>({path}),resolveStream:()=>{throw new Error("No files")}
		})`)
		a := v2App(t, dir, pluginID)
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		for _, p := range a.Library.Scrapers.List() {
			checkPluginE2E(t, a.Library.Scrapers.UnregisterProvider(p.ID()))
		}
		meta := library.MediaMetadata{PluginLibrary: &vfs.PluginClassification{Provider: pluginID + "/shows", Name: "Series"}}
		item := library.MediaItem{ID: "tv", Kind: "series", Title: "Unlisted program", MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), item))
		var offline atomic.Bool
		offline.Store(true)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if offline.Load() {
				http.Error(w, "Unavailable", http.StatusServiceUnavailable)
				return
			}
			if r.URL.Path != "/search/shows" || r.URL.Query().Get("q") != item.Title {
				http.NotFound(w, r)
				return
			}
			io.WriteString(w, "[]")
		}))
		defer server.Close()
		provider, err := library.NewTVmaze(library.TVmazeOptions{BaseURL: server.URL})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(provider))
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1200, 820)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		w.OpenDetail(item.ID)
		waitMessage := func(key string) {
			t.Helper()
			waitForPlugin(t, key, func() bool { tt.Frame(); return tt.HasText(i18n.T("welcome.detail." + key)) })
		}
		waitMessage("scrapeFailed")
		// When the service comes back online and the user retries without leaving the page.
		offline.Store(false)
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.scrapeRetry")))
		// Then a valid empty result is distinct from failure and disabled providers.
		waitMessage("scrapeNoMatch")
		checkPluginE2E(t, a.Library.Scrapers.UnregisterProvider(provider.ID()))
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.scrapeRetry")))
		waitMessage("scrapeDisabled")
		if !tt.HasText(item.Title) || tt.HasText(i18n.T("welcome.detail.scraping")) {
			t.Fatal("the series should remain visible after lookup finishes")
		}
	})
}
