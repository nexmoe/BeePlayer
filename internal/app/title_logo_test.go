package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogEnglishTitleLogoBackfill(t *testing.T) {
	b, source := enrichmentCatalog(t)
	ctx := t.Context()
	checkPluginE2E(t, b.app.Config.Set(config.KeyAppLanguage, "en"))
	id := library.CatalogItemID(source, "screen")
	view, ok := b.catalogView(id)
	if !ok {
		t.Fatal("missing catalog listing")
	}
	key, err := b.catalogWorkKey(ctx, view)
	checkPluginE2E(t, err)
	now := time.Now().UnixMicro()
	meta := library.MediaMetadata{ScrapeLanguage: "en-US", LocalizedMerge: true, ScrapedAt: now,
		SeasonScrapedAt: map[int]int64{1: now}}
	work, err := b.app.LibraryDB.PutCatalogWork(ctx, key, library.MediaItem{Kind: "series", Title: "City",
		Overview: "City overview", ExternalIDsJSON: `{"imdb":"tt33"}`, MetadataJSON: library.EncodeMediaMetadata(meta),
		UpdatedAt: time.Now()}, nil)
	checkPluginE2E(t, err)
	if !work.ScrapeCovers("en-US", []library.Episode{{SeasonNum: 1, EpisodeNum: 1}}) {
		t.Fatal("the old English metadata should already cover the detail")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/find/tt33":
			fmt.Fprint(w, `{"tv_results":[{"id":7}]}`)
		case "/tv/7":
			fmt.Fprint(w, `{"id":7,"name":"City","external_ids":{"imdb_id":"tt33"},"images":{"logos":[{"iso_639_1":"en","file_path":"/title.png"}]}}`)
		case "/tv/7/season/1":
			fmt.Fprint(w, `{"id":8,"name":"Season 1","episodes":[{"episode_number":1,"name":"Pilot"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	provider, err := library.NewTMDB(library.TMDBOptions{APIKey: "test", BaseURL: srv.URL})
	checkPluginE2E(t, err)
	checkPluginE2E(t, b.app.Library.Scrapers.RegisterProvider(provider))

	_, err = b.CatalogDetail(ctx, id, "", "", false)
	checkPluginE2E(t, err)
	waitForPlugin(t, "English artwork on the cached catalog detail", func() bool {
		detail, ok := b.GetDetail(id)
		return ok && detail.LogoKey == "https://image.tmdb.org/t/p/w500/title.png"
	})
}

// Surface: native library, home and detail.
func TestTitleLogoOnOpen(t *testing.T) {
	t.Run("user reopens a complete film with local title artwork without restarting scraping", func(t *testing.T) {
		// Given an older TMDB match with a local clearlogo and no previous logo lookup.
		ctx := t.Context()
		app := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, app)
		checkPluginE2E(t, app.ensureMediaPlatform())
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		p, err := library.NewTMDB(library.TMDBOptions{APIKey: "test", BaseURL: srv.URL})
		checkPluginE2E(t, err)
		checkPluginE2E(t, app.Library.Scrapers.RegisterProvider(p))
		b := welcomeLibrary{welcomeBridge{app: app}}
		meta := library.MediaMetadata{ScrapeLanguage: app.scrapeLanguage(), LocalizedMerge: true, LocalLogoKey: "vfs:films/clearlogo.png",
			CastMembers: []library.CastMember{{Name: "Lead", Role: "cast"}}}
		item := library.MediaItem{ID: "local-film", Kind: "movie", Title: "City", Overview: "城市", PosterKey: "cover", BackdropKey: "wide",
			ExternalIDsJSON: `{"tmdb":"7"}`, MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, app.LibraryDB.PutMediaItem(ctx, item))
		// When the user reopens the film.
		d, ok := b.GetDetail(item.ID)
		if !ok || d.LogoKey != meta.LocalLogoKey {
			t.Fatalf("lost local title artwork: %+v", d)
		}
		b.EnrichOnOpen(d)
		// Then its detail remains complete even while TMDB is unavailable.
		if state := b.DetailScrapeState(d, -1); state != welcome.DetailScraped {
			t.Fatalf("unexpected scrape status for complete movie with local logo: %v", state)
		}
	})

	t.Run("user sees text while an older film loads its title artwork, then sees the artwork on detail and home", func(t *testing.T) {
		// Given a complete movie saved before TMDB logos were available.
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/movie/7":
				fmt.Fprint(w, `{"id":7,"title":"City","images":{"logos":[{"iso_639_1":"en","file_path":"/title.png"}]}}`)
			case "/w500/title.png":
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "image/png")
				_ = png.Encode(w, testTitleLogo())
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		p, err := library.NewTMDB(library.TMDBOptions{APIKey: "test", BaseURL: srv.URL, ImageBaseURL: srv.URL})
		checkPluginE2E(t, err)
		app := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, app)
		checkPluginE2E(t, app.ensureMediaPlatform())
		checkPluginE2E(t, app.Library.Scrapers.RegisterProvider(p))
		b := welcomeLibrary{welcomeBridge{app: app}}
		checkPluginE2E(t, app.LibraryDB.PutSource(t.Context(), library.Source{ID: "library", Name: "Films", Kind: "local", Endpoint: t.TempDir()}))
		meta := library.MediaMetadata{ScrapeLanguage: b.app.scrapeLanguage(), LocalizedMerge: true, CastMembers: []library.CastMember{{Name: "Lead", Role: "cast"}}}
		item := library.MediaItem{ID: "local-city", Kind: "movie", Title: "City", Overview: "城市", PosterKey: srv.URL + "/poster.jpg", BackdropKey: srv.URL + "/wide.jpg", ExternalIDsJSON: `{"tmdb":"7"}`, MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, b.app.LibraryDB.PutMediaItem(t.Context(), item))
		checkPluginE2E(t, app.LibraryDB.PutMediaFile(t.Context(), library.MediaFile{ID: "film-file", ItemID: item.ID, SourceID: "library", Path: "City.mp4", Size: 200}))
		win := b.app.newWelcomeWindow("test")
		defer win.Close()
		view := ui.NewTester(win.View(), 1200, 900)
		defer view.Close()
		// When the user opens the detail before the transparent image is ready.
		win.OpenDetail(item.ID)
		view.Frame()
		if !view.HasText("City") {
			t.Fatal("missing text while loading title art")
		}
		unblock()
		// Then the native header shows the correct, accessible title artwork.
		waitForPlugin(t, "movie title artwork", func() bool {
			view.Frame()
			_, ok := view.AccessByRole(ui.RoleImage, "City")
			return ok
		})
		checkLogoPosition(t, view, "Detail Meta Primary", "City")
		if _, ok := view.Find("Detail Hero Title"); ok {
			t.Error("duplicate text and logo")
		}
		d, ok := b.GetDetail(item.ID)
		if !ok || d.Title != "City" || d.PosterKey != item.PosterKey || d.BackdropKey != item.BackdropKey {
			t.Fatalf("lost movie data: %+v", d)
		}
		// Then home also shows the logo while posters retain searchable text.
		home := b.app.newWelcomeWindow("test")
		defer home.Close()
		home.SelectNav(welcome.NavHome)
		compact := ui.NewTester(home.View(), 390, 844)
		defer compact.Close()
		waitForPlugin(t, "compact home title artwork", func() bool {
			compact.Frame()
			_, ok := compact.AccessByRole(ui.RoleImage, "City")
			return ok
		})
		checkLogoPosition(t, compact, "Spotlight Meta Row", "City")
		if _, ok := compact.Find("Poster Title City"); !ok {
			t.Fatal("missing plain poster title")
		}
	})
}

func testTitleLogo() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 500, 125))
	draw.Draw(img, image.Rect(0, 0, 250, 125), image.NewUniform(color.RGBA{255, 0, 200, 255}), image.Point{}, draw.Src)
	return img
}

func checkLogoPosition(t *testing.T, view *ui.Tester, metaLabel, title string) {
	t.Helper()
	// Advance the native transition on the tester clock.
	view.Advance(500 * time.Millisecond)
	info, ok := view.AccessByRole(ui.RoleImage, title)
	meta, visible := view.Find(metaLabel)
	box := info.Bounds
	if !ok || !visible || box.W < 100 || box.H < 32 || box.Y+box.H > meta.Y || box.X != meta.X || box != info.UnclippedBounds {
		t.Fatalf("clipped or misplaced logo %+v, metadata %+v", info, meta)
	}
	// The fixture's left half is magenta. The right half must let the
	// background through, even when a card thumbnail would be a JPEG.
	screen := view.Image()
	x, y := int(box.X+box.W/4), int(box.Y+box.H*0.6)
	ink := screen.RGBAAt(x, y)
	// Compare the transparent half against the adjacent background.
	bg, transparent := screen.RGBAAt(int(box.X+box.W+3), y), screen.RGBAAt(int(box.X+box.W-16), y)
	if distance := max(bg.B, transparent.B) - min(bg.B, transparent.B); distance > 16 || transparent.B == 0 {
		t.Fatalf("lost title transparency: got %v next to %v", transparent, bg)
	}
	if ink.R < 200 || ink.B < 150 || ink.G > 50 {
		t.Fatalf("title art did not reach the screen at %v: %v", box, ink)
	}
}

func TestTitleLogoSeasonNavigation(t *testing.T) {
	t.Run("user sees the same series artwork from Continue Watching through both season tabs", func(t *testing.T) {
		// Given a saved series with a transparent logo and localized titles for each season.
		ctx := t.Context()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, testTitleLogo())
		}))
		defer srv.Close()
		app := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, app)
		checkPluginE2E(t, app.ensureMediaPlatform())
		db := app.LibraryDB
		checkPluginE2E(t, db.PutSource(ctx, library.Source{ID: "films", Kind: "local", Name: "Films", Endpoint: t.TempDir()}))
		const title = "最后生还者"
		meta := library.MediaMetadata{LogoURL: srv.URL + "/title.png", ScrapeDisabled: true, Seasons: map[int]library.SeasonMetadata{
			1: {Number: 1, Title: title + " 第一季", Year: 2023},
			2: {Number: 2, Title: title + " 第二季", Year: 2025},
		}}
		item := library.MediaItem{ID: "series", Kind: "series", Title: title, MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, db.PutMediaItem(ctx, item))
		for n := 1; n <= 2; n++ {
			id := fmt.Sprintf("S%02dE01", n)
			checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: id, SeriesID: item.ID, SeasonNum: n, EpisodeNum: 1}))
			checkPluginE2E(t, db.PutMediaFile(ctx, library.MediaFile{ID: id + "-file", EpisodeID: id, SourceID: "films", Path: id + ".mkv", Size: 200}))
		}
		checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{MediaKey: "S01E01-file", PositionSec: 680, DurationSec: 4800, LastPlayedAt: time.Now()}))

		// When the user views the desktop home page with a standard title bar.
		win := app.newWelcomeWindow("test")
		defer win.Close()
		win.SelectNav(welcome.NavHome)
		view := ui.NewTester(win.View(), 1280, 720)
		defer view.Close()
		view.SetLocale("zh-Hans")
		view.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		waitForPlugin(t, "home series logo", func() bool {
			view.Frame()
			_, ok := view.AccessByRole(ui.RoleImage, title)
			return ok
		})
		// Then the full-size wordmark clears the app brand and the first row stays in view.
		checkLogoPosition(t, view, "Spotlight Meta Row", title)
		brand, branded := view.Find("BeePlayer Brand Lettering")
		logo, _ := view.AccessByRole(ui.RoleImage, title)
		row, visible := view.Find("Continue Watching Row")
		if !branded || logo.Bounds.Y-brand.Y-brand.H < 96 || logo.Bounds.H < 96 || !visible || row.Y+row.H > 720 {
			t.Errorf("home spacing: brand=%+v logo=%+v row=%+v", brand, logo.Bounds, row)
		}

		// When the user opens the detail and switches seasons.
		win.OpenDetail(item.ID)
		for _, season := range []struct{ tab, name, year, episode string }{
			{"", title + " 第一季", "2023", "第1季 第1集"},
			{"第 2 季", title + " 第二季", "2025", "第2季 第1集"},
		} {
			if season.tab != "" {
				checkPluginE2E(t, view.Click(season.tab))
			}
			view.Frame()
			view.Advance(500 * time.Millisecond)
			// Then the image label, year and play action follow the selected season.
			if !view.HasText(season.year) || !view.HasText(season.episode) {
				t.Fatalf("wrong year or play action for %s: %v", season.name, view.Texts())
			}
			checkLogoPosition(t, view, "Detail Meta Primary", season.name)
		}
	})
}

func TestTitleLogoContinue(t *testing.T) {
	t.Run("user resumes a series with local artwork and opens another movie with a broken logo", func(t *testing.T) {
		// Given local titles with a valid transparent series logo and a damaged movie logo.
		ctx, dir := t.Context(), t.TempDir()
		app := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, app)
		checkPluginE2E(t, app.ensureMediaPlatform())
		for _, name := range []string{"Harbor.S01E01.mkv", "River.2024.mkv", "River.2024-clearlogo.png"} {
			checkPluginE2E(t, os.WriteFile(filepath.Join(dir, name), []byte("invalid"), 0600))
		}
		file, err := os.Create(filepath.Join(dir, "Harbor.S01E01-clearlogo.png"))
		checkPluginE2E(t, err)
		checkPluginE2E(t, png.Encode(file, testTitleLogo()))
		checkPluginE2E(t, file.Close())
		src, err := vfs.NewLocal("films", dir)
		checkPluginE2E(t, err)
		checkPluginE2E(t, app.Library.Sources.Register(src))
		checkPluginE2E(t, app.LibraryDB.PutSource(ctx, library.Source{ID: src.ID(), Kind: "local", Name: "Films", Endpoint: dir}))
		_, err = app.Library.Scan(ctx, src.ID(), "", nil)
		checkPluginE2E(t, err)
		show, err := app.LibraryDB.FindMediaFile(ctx, src.ID(), "Harbor.S01E01.mkv")
		checkPluginE2E(t, err)
		movie, err := app.LibraryDB.FindMediaFile(ctx, src.ID(), "River.2024.mkv")
		checkPluginE2E(t, err)
		checkPluginE2E(t, app.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{MediaKey: show.ID, PositionSec: 123, DurationSec: 3600, LastPlayedAt: time.Now()}))
		// When the user visits Continue Watching in big screen mode.
		defer platform.SetBigScreenMode(platform.IsBigScreen())
		platform.SetBigScreenMode(true)
		win := app.newWelcomeWindow("test")
		defer win.Close()
		win.SelectNav(welcome.NavHome)
		view := ui.NewTester(win.View(), 1920, 1080)
		defer view.Close()
		waitForPlugin(t, "series logo in Continue Watching", func() bool {
			view.Frame()
			_, ok := view.AccessByRole(ui.RoleImage, "Harbor")
			_, playing := view.Find("Continue Harbor")
			return ok && playing
		})
		// Then the show wordmark is visible until opening the other title.
		checkLogoPosition(t, view, "Spotlight Meta Row", "Harbor")
		win.OpenDetail(movie.ItemID)
		view.Frame()
		if _, ok := view.AccessByRole(ui.RoleImage, "Harbor"); ok || !view.HasText("River") {
			t.Fatalf("missing replacement title: %v", view.Texts())
		}
	})
}
