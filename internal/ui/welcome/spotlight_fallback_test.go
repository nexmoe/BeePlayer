package welcome

import (
	"context"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type historyMetaFixture struct {
	*stubLibrary
	meta map[string]HistoryMetadata
}

func (h *historyMetaFixture) ResolveHistoryMetadata(urls []string) map[string]HistoryMetadata {
	out := make(map[string]HistoryMetadata)
	for _, u := range urls {
		if m, ok := h.meta[u]; ok {
			out[u] = m
		}
	}
	return out
}

func TestHomeSpotlightFallsBackToCatalogWhenContinueAndLocalEmpty(t *testing.T) {
	src := homeSource("yinghui")
	src.Name = "影汇"

	bdBmp := makeGradientBitmap(640, 360, color.RGBA{18, 28, 46, 255}, color.RGBA{72, 98, 140, 255}, color.RGBA{220, 180, 120, 255})
	psBmp := makeGradientBitmap(240, 360, color.RGBA{30, 42, 66, 255}, color.RGBA{90, 120, 160, 255}, color.RGBA{240, 200, 140, 255})

	f := &fixtureCatalog{
		stubLibrary:      &stubLibrary{details: map[string]*MediaDetail{}},
		sources:          []CatalogSource{src},
		requests:         make(chan catalogCall, 32),
		detailsRequested: make(chan catalogDetailCall, 32),
	}
	w := New(WelcomeDeps{
		Library: f,
		ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			if key == "ps-got" {
				return psBmp, true
			}
			return nil, false
		},
		HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			if key == "bd-got" {
				return bdBmp, true
			}
			return nil, false
		},
	})
	w.SelectNav(NavHome)
	tt := ui.NewTester(w.View(), 1240, 1000)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()

	// Drain initial catalog section requests (Trending + In theaters).
	a, b := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if a.req.Category == "movies" {
		a, b = b, a
	}
	gotCard := MediaCard{
		ID:          "catalog:yinghui:got",
		SourceID:    "yinghui",
		SourceName:  "影汇",
		Kind:        MediaSeries,
		Title:       "权力的游戏",
		Year:        2011,
		Rating:      9.4,
		Overview:    "七大王国的铁王座之争。",
		PosterKey:   "ps-got",
		BackdropKey: "bd-got",
	}
	lokiCard := MediaCard{
		ID:         "catalog:yinghui:loki",
		SourceID:   "yinghui",
		SourceName: "影汇",
		Kind:       MediaSeries,
		Title:      "洛基",
		Year:       2021,
		Rating:     8.5,
		PosterKey:  "ps-got",
	}
	a.reply <- CatalogPage{Items: []MediaCard{lokiCard, gotCard}}
	b.reply <- CatalogPage{}

	waitUntilWelcome(t, tt, func() bool {
		_, hasSpot := tt.Find("Home Hero Spotlight")
		return hasSpot && tt.HasText("权力的游戏")
	}, "catalog spotlight rendered when Continue Watching is empty")

	if !w.hasHomeSpotlight() {
		t.Fatal("expected hasHomeSpotlight() == true with catalog spotlight cards")
	}
	if _, ok := tt.Find("Quick Open Card"); ok {
		t.Fatal("expected Quick Open Card hidden when a catalog source is configured")
	}
	if _, ok := tt.Find("Spotlight Card 权力的游戏"); !ok {
		t.Fatal("expected Spotlight Card for highest-scoring catalog item with backdrop")
	}
	if _, ok := tt.Find("Spotlight Card 洛基"); !ok {
		t.Fatal("expected Spotlight Card for second catalog item")
	}

	// Removing the catalog source must immediately tear down the spotlight catalog fallback.
	f.sources = nil
	f.notify()
	tt.Frame()
	if w.hasHomeSpotlight() {
		t.Fatal("expected hasHomeSpotlight() == false after catalog source removal")
	}
	if _, ok := tt.Find("Home Hero Spotlight"); ok {
		t.Fatal("expected Home Hero Spotlight hidden after catalog source removal")
	}
	assertReactiveClean(t, tt)
}

func TestHomeSpotlightDirectCatalogFallbackWithoutHomeSections(t *testing.T) {
	src := CatalogSource{
		ID: "minimal", Name: "Minimal", Provider: "org.test/minimal",
		Browse: true, Search: true, Revision: 1,
		Schema: vfs.PluginLibrarySchema{
			Catalog: &vfs.CatalogSchema{Version: 1, Categories: []string{"all"}},
			Layout:  &vfs.LibraryLayout{Preset: "media", Slots: map[string][]vfs.LibraryMutation{}},
		},
	}
	f := &fixtureCatalog{
		stubLibrary:      &stubLibrary{details: map[string]*MediaDetail{}},
		sources:          []CatalogSource{src},
		requests:         make(chan catalogCall, 16),
		detailsRequested: make(chan catalogDetailCall, 16),
	}
	w := New(WelcomeDeps{Library: f})
	w.SelectNav(NavHome)
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()

	req := nextCatalogCall(t, f.requests)
	if req.source != "minimal" || req.req.Category != "all" || req.req.Limit != 12 {
		t.Fatalf("unexpected fallback catalog request: %+v", req)
	}
	req.reply <- CatalogPage{Items: []MediaCard{
		{ID: "catalog:minimal:1", SourceID: "minimal", Kind: MediaMovie, Title: "星际穿越", BackdropKey: "bd-1", PosterKey: "ps-1"},
	}}

	waitUntilWelcome(t, tt, func() bool {
		_, hasSpot := tt.Find("Home Hero Spotlight")
		return hasSpot && tt.HasText("星际穿越")
	}, "direct catalog fallback spotlight")
	assertReactiveClean(t, tt)
}

func TestHomeSpotlightIncludesCustomCategoryFavoritesAndFinishedHistory(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	// Finished playback (>= 96% watched -> excluded from Continue Watching).
	if err := hist.Add(model.HistoryEntry{
		URL:      "beeplayer-vfs://play?source=yinghui&path=ep1",
		Name:     "怪奇物语",
		Progress: 58 * time.Minute,
		Duration: 60 * time.Minute,
		Date:     time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Add(model.HistoryEntry{
		URL:      "beeplayer-vfs://play?source=yinghui&path=hidden",
		Name:     "已移除影片",
		Progress: 58 * time.Minute,
		Duration: 60 * time.Minute,
		Date:     time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	animeCard := MediaCard{
		ID:          "media:anime-1",
		Kind:        MediaSeries,
		Title:       "葬送的芙莉莲",
		Favorite:    true,
		PosterKey:   "ps-frieren",
		BackdropKey: "bd-frieren",
		PluginLibrary: &vfs.PluginClassification{
			Provider:   "org.test/anime",
			Categories: []vfs.PluginLibraryField{{ID: "anime", Label: "Anime"}},
		},
	}
	historyDet := &MediaDetail{
		MediaCard: MediaCard{
			ID:          "catalog:yinghui:stranger",
			Kind:        MediaSeries,
			Title:       "怪奇物语",
			PosterKey:   "ps-st",
			BackdropKey: "bd-st",
		},
		Overview: "霍金斯小镇的奇异事件。",
	}
	hiddenDet := &MediaDetail{
		MediaCard: MediaCard{
			ID:    "catalog:yinghui:hidden",
			Kind:  MediaMovie,
			Title: "已移除影片",
		},
	}

	lib := &historyMetaFixture{
		stubLibrary: &stubLibrary{
			// Only CategoryAll / CategoryFavorites has animeCard (RecentlyAdded and native Movies/Series are empty).
			cards: []MediaCard{animeCard},
			details: map[string]*MediaDetail{
				animeCard.ID:  {MediaCard: animeCard},
				historyDet.ID: historyDet,
				hiddenDet.ID:  hiddenDet,
			},
		},
		meta: map[string]HistoryMetadata{
			"beeplayer-vfs://play?source=yinghui&path=ep1": {
				MediaID: "catalog:yinghui:stranger",
				Title:   "怪奇物语",
			},
			"beeplayer-vfs://play?source=yinghui&path=hidden": {
				MediaID:          "catalog:yinghui:hidden",
				Title:            "已移除影片",
				HideFromContinue: true,
			},
		},
	}

	w := New(WelcomeDeps{
		Config:  cfg,
		History: hist,
		Library: lib,
	})
	w.SelectNav(NavHome)
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()

	if len(w.cachedContinueItems(w.dataRev.Peek())) != 0 {
		t.Fatal("expected empty Continue Watching for finished history items")
	}
	if _, ok := tt.Find("Home Hero Spotlight"); !ok {
		t.Fatal("expected Home Hero Spotlight from custom category favorite + finished history")
	}
	if _, ok := tt.Find("Spotlight Card 葬送的芙莉莲"); !ok {
		t.Fatal("expected custom category favorite card in Spotlight")
	}
	if _, ok := tt.Find("Spotlight Card 怪奇物语"); !ok {
		t.Fatal("expected finished history item in Spotlight")
	}
	if _, ok := tt.Find("Spotlight Card 已移除影片"); ok {
		t.Fatal("expected HideFromContinue history item excluded from Spotlight fallback")
	}
	assertReactiveClean(t, tt)
}

func TestHomeSpotlightDeduplicatesLocalAndCatalogCards(t *testing.T) {
	local := []MediaCard{
		{
			ID:          "media:les-mis",
			CatalogID:   "catalog:yinghui:douban:6860160",
			Kind:        MediaMovie,
			Title:       "悲惨世界",
			Year:        2012,
			PosterKey:   "ps-lm",
			BackdropKey: "bd-lm",
			ExternalIDs: map[string]string{"douban": "6860160"},
		},
	}
	catalog := []MediaCard{
		{
			ID:          "catalog:yinghui:douban:6860160",
			CatalogID:   "catalog:yinghui:douban:6860160",
			SourceID:    "yinghui",
			Kind:        MediaMovie,
			Title:       "悲惨世界",
			Year:        2012,
			PosterKey:   "ps-lm",
			BackdropKey: "bd-lm",
			ExternalIDs: map[string]string{"douban": "6860160"},
		},
		{
			ID:          "catalog:yinghui:loki",
			SourceID:    "yinghui",
			Kind:        MediaSeries,
			Title:       "洛基",
			PosterKey:   "ps-loki",
			BackdropKey: "bd-loki",
		},
	}

	got := buildSpotlightItems(local, nil, nil, nil, local, nil, nil, catalog)
	if len(got) != 2 {
		t.Fatalf("expected 2 deduplicated spotlight items, got %d: %+v", len(got), got)
	}
}

func TestCinemaPlaceholderCoverAndAmbientBackdropWithoutArtwork(t *testing.T) {
	for _, dark := range []bool{true, false} {
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if dark {
			_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)
		} else {
			_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
		}
		lib := &stubLibrary{
			cont: []ContinueItem{
				{
					ID:        "media:les-mis",
					MediaID:   "media:les-mis",
					Title:     "悲惨世界",
					Remaining: 151 * time.Minute,
					Position:  10 * time.Minute,
					Duration:  161 * time.Minute,
				},
			},
			cards: []MediaCard{
				{ID: "media:les-mis", Kind: MediaMovie, Title: "悲惨世界", Year: 2012},
			},
			details: map[string]*MediaDetail{
				"media:les-mis": {
					MediaCard: MediaCard{ID: "media:les-mis", Kind: MediaMovie, Title: "悲惨世界", Year: 2012},
				},
			},
		}
		w := New(WelcomeDeps{Config: cfg, Library: lib})
		w.SelectNav(NavHome)
		tt := ui.NewTester(w.View(), 1200, 900)
		tt.SetDark(dark)
		tt.Frame()

		if _, ok := tt.Find("Cinema Placeholder 悲惨世界"); !ok {
			tt.Close()
			t.Fatalf("dark=%v: expected Cinema Placeholder for 悲惨世界", dark)
		}
		if img := tt.Image(); img == nil {
			tt.Close()
			t.Fatalf("dark=%v: expected rendered image", dark)
		}
		assertReactiveClean(t, tt)
		tt.Close()
	}
}

func TestHomeSpotlightAndBackdropGrabFrameViaPosterLoader(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)

	var requested []model.HistoryEntry
	lib := &stubLibrary{
		cards: []MediaCard{
			{ID: "media:les-mis", Kind: MediaMovie, Title: "悲惨世界", Year: 2012, PlayURL: "beeplayer-file:les-mis-file"},
		},
		details: map[string]*MediaDetail{
			"media:les-mis": {
				MediaCard: MediaCard{ID: "media:les-mis", Kind: MediaMovie, Title: "悲惨世界", Year: 2012, PlayURL: "beeplayer-file:les-mis-file"},
				Runtime:   160 * time.Minute,
			},
		},
	}

	frameThumb := model.Thumbnail{
		Width:  4,
		Height: 4,
		RGBA: []byte{
			200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255,
			200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255,
			200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255,
			200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255, 200, 120, 60, 255,
		},
	}

	w := New(WelcomeDeps{
		Config:  cfg,
		Library: lib,
		PosterLoader: func(_ context.Context, entry model.HistoryEntry) (model.Thumbnail, bool) {
			requested = append(requested, entry)
			return frameThumb, true
		},
	})
	w.SelectNav(NavHome)
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.SetDark(true)

	waitUntilWelcome(t, tt, func() bool {
		_, hasBackdrop := tt.Find("Welcome Crisp Backdrop")
		return hasBackdrop && len(requested) > 0
	}, "video frame extracted for coverless spotlight and backdrop")

	if requested[0].URL != "beeplayer-file:les-mis-file" || !requested[0].IsNetwork {
		t.Fatalf("unexpected PosterLoader request: %+v", requested[0])
	}
	assertReactiveClean(t, tt)
}

func TestHomeSpotlightUsesCurrentEpisodeArtwork(t *testing.T) {
	for _, tc := range []struct {
		name         string
		continueItem *ContinueItem
		wantKey      string
	}{
		{name: "featured follows playback target", wantKey: "resume-still"},
		{
			name: "continue follows history episode",
			continueItem: &ContinueItem{
				ID: "continue", MediaID: "show", Title: "Test Show", SeasonNum: 1, EpisodeNum: 2,
				BackdropKey: "series-backdrop",
			},
			wantKey: "history-still",
		},
		{
			name: "continue still works before detail loads",
			continueItem: &ContinueItem{
				ID: "continue", MediaID: "unloaded", Title: "Test Show", EpisodeStillKey: "history-still",
				BackdropKey: "series-backdrop",
			},
			wantKey: "history-still",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			card := MediaCard{ID: "show", Kind: MediaSeries, Title: "Test Show", BackdropKey: "series-backdrop"}
			lib := &stubLibrary{
				cards: []MediaCard{card},
				details: map[string]*MediaDetail{card.ID: {
					MediaCard:     card,
					ResumeEpisode: &Episode{ID: "resume", SeasonNum: 1, EpisodeNum: 1},
					Seasons: []Season{{
						Number: 1, PosterKey: "season-poster", BackdropKey: "season-backdrop",
						Episodes: []Episode{
							{ID: "resume", SeasonNum: 1, EpisodeNum: 1, StillKey: "resume-still"},
							{ID: "history", SeasonNum: 1, EpisodeNum: 2, StillKey: "history-still"},
						},
					}},
				}},
			}
			if tc.continueItem != nil {
				lib.cont = []ContinueItem{*tc.continueItem}
			}
			image := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{240, 184, 92, 255}, color.RGBA{24, 32, 48, 255})
			w := New(WelcomeDeps{
				Config: cfg, Library: lib,
				HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
					if key == tc.wantKey {
						return image, true
					}
					return nil, false
				},
			})
			tt := ui.NewTester(w.View(), 1200, 900)
			t.Cleanup(tt.Close)
			t.Cleanup(w.Close)
			waitUntilWelcome(t, tt, func() bool {
				_, displayed := tt.Find("Welcome Crisp Backdrop")
				return displayed
			}, "current episode Hero backdrop "+tc.wantKey)
			assertReactiveClean(t, tt)
		})
	}
}

func TestHomeSpotlightLightBackdropPreservesArtworkContrast(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
	art := makeHighContrastStripesBitmap(960, 540, 16, color.RGBA{24, 32, 48, 255}, color.RGBA{240, 184, 92, 255})
	lib := &stubLibrary{
		cards: []MediaCard{{ID: "film", Kind: MediaMovie, Title: "Film", BackdropKey: "film-art"}},
	}
	w := New(WelcomeDeps{
		Config: cfg, Library: lib,
		HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			return art, key == "film-art"
		},
	})
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.SetDark(false)
	waitUntilWelcome(t, tt, func() bool {
		_, ok := tt.Find("Welcome Crisp Backdrop")
		return ok
	}, "light Home spotlight artwork")
	tt.Advance(time.Second)

	img := tt.Image()
	if contrast := regionHorizontalEdgeEnergy(img, 575, 125, 745, 165); contrast < 6 {
		t.Errorf("center artwork lost contrast in light mode: edge energy %.2f, want at least 6", contrast)
	}
	if underTitle := img.RGBAAt(260, 145); min(underTitle.R, underTitle.G, underTitle.B) < 215 {
		t.Errorf("light backdrop is too dark in the title column: %v", underTitle)
	}
	if bottom := img.RGBAAt(900, 679); min(bottom.R, bottom.G, bottom.B) < 250 {
		t.Errorf("light backdrop did not blend into the page canvas: %v", bottom)
	}
}

func TestHomeBackdropStaysMountedWhileNewArtworkLoads(t *testing.T) {
	w, lib, id := makeDetailPerfWindow(t, false, 0, 0, 0)
	lib.cards = lib.cards[:1]
	started, release := make(chan struct{}, 1), make(chan struct{})
	load := w.deps.HeroArtworkLoader
	next := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{240, 90, 60, 255}, color.RGBA{185, 55, 30, 255})
	w.deps.HeroArtworkLoader = func(ctx context.Context, key string) (*ui.Bitmap, bool) {
		if key != "updated-backdrop" {
			return load(ctx, key)
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return next, true
		case <-ctx.Done():
			return nil, false
		}
	}
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	tt.Advance(time.Second)
	before := tt.Image().RGBAAt(1000, 170)
	if _, ok := tt.Find("Welcome Crisp Backdrop"); !ok {
		t.Fatal("initial homepage backdrop is missing")
	}

	lib.mu.Lock()
	lib.cards[0].BackdropKey = "updated-backdrop"
	lib.details[id].BackdropKey = "updated-backdrop"
	lib.mu.Unlock()
	w.Refresh()
	waitUntilWelcome(t, tt, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	}, "updated homepage backdrop request")

	if got := tt.Image().RGBAAt(1000, 170); got != before {
		t.Errorf("homepage backdrop changed before replacement decoded: %v, want %v", got, before)
	}
	close(release)
	waitUntilWelcome(t, tt, func() bool {
		p := tt.Image().RGBAAt(1000, 170)
		return p.R > p.B
	}, "updated homepage backdrop painting")
	assertReactiveClean(t, tt)
}

func TestCardArtworkSurvivesRemountAfterMemoryPrune(t *testing.T) {
	w := New(WelcomeDeps{ArtworkLoader: func(ctx context.Context, _ string) (*ui.Bitmap, bool) {
		<-ctx.Done()
		return nil, false
	}})
	original := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{15, 235, 55, 255}, color.RGBA{15, 210, 55, 255})
	w.putPosterLocked("art:poster", original)
	rev := ui.NewSignal(0)
	tt := ui.NewTester(func() {
		w.poster.bind()
		ui.DynamicOn(rev.Get, func(int) {
			slot := w.loadCardArtwork(t.Context(), "poster")
			ui.Show(func() bool { return slot.Get().Ready() }, func() {
				ui.Image(func() ui.ImageSource { return slot.Get().bmp }).Label("Media poster")
			})
		})
	}, 420, 500)
	t.Cleanup(tt.Close)
	tt.Frame()
	if _, ok := tt.Find("Media poster"); !ok {
		t.Fatal("initial card poster is missing")
	}

	w.PrunePosterCache()
	rev.Set(1)
	tt.Frame()
	if _, ok := tt.Find("Media poster"); !ok {
		t.Fatal("card remount showed a placeholder for an already decoded poster")
	}
	assertReactiveClean(t, tt)
}
