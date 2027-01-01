package welcome

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

// makeHighContrastStripesBitmap builds a sharp, high-frequency alternating stripe
// bitmap so pixel-level tests can reliably distinguish a crisp unblurred backdrop
// from a soft Gaussian-blurred ambient poster fallback.
func makeHighContrastStripesBitmap(w, h, stripeW int, a, b color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := a
			if ((x / stripeW) % 2) == 1 {
				c = b
			}
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

// regionHorizontalEdgeEnergy measures the mean absolute adjacent-pixel luminance
// difference along rows in the given rectangle. Sharp stripes yield high edge
// energy; a heavily Gaussian-blurred ambient backdrop yields near-zero edge energy.
func regionHorizontalEdgeEnergy(img *image.RGBA, x0, y0, x1, y1 int) float64 {
	b := img.Bounds()
	x0 = max(x0, b.Min.X)
	y0 = max(y0, b.Min.Y)
	x1 = min(x1, b.Max.X)
	y1 = min(y1, b.Max.Y)
	if x1-x0 < 2 || y1 <= y0 {
		return 0
	}
	luma := func(x, y int) float64 {
		c := img.RGBAAt(x, y)
		return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	}
	var sum float64
	var count int
	for y := y0; y < y1; y++ {
		prev := luma(x0, y)
		for x := x0 + 1; x < x1; x++ {
			cur := luma(x, y)
			sum += math.Abs(cur - prev)
			prev = cur
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func TestDetailUsesPosterBackdropFallbackHelper(t *testing.T) {
	cases := []struct {
		name string
		det  *MediaDetail
		want bool
	}{
		{name: "nil", det: nil, want: false},
		{name: "poster-only movie", det: &MediaDetail{MediaCard: MediaCard{Kind: MediaMovie, PosterKey: "p1"}}, want: true},
		{name: "poster-only series", det: &MediaDetail{MediaCard: MediaCard{Kind: MediaSeries, PosterKey: "p1"}}, want: true},
		{name: "widescreen backdrop movie", det: &MediaDetail{MediaCard: MediaCard{Kind: MediaMovie, PosterKey: "p1", BackdropKey: "b1"}}, want: false},
		{name: "widescreen backdrop series", det: &MediaDetail{MediaCard: MediaCard{Kind: MediaSeries, PosterKey: "p1", BackdropKey: "b1"}}, want: false},
		{name: "media video poster-only stays crisp", det: &MediaDetail{MediaCard: MediaCard{Kind: MediaVideo, PosterKey: "p1"}}, want: false},
		{name: "no artwork", det: &MediaDetail{MediaCard: MediaCard{Kind: MediaMovie}}, want: false},
	}
	for _, tc := range cases {
		var kind MediaKind
		if tc.det != nil {
			kind = tc.det.Kind
		}
		if got := detailHeroArtwork(tc.det, nil, "").usesPosterBackdrop(kind); got != tc.want {
			t.Errorf("%s: usesPosterBackdrop = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDetailBackdropFallbackPosterOnlyVsCrisp(t *testing.T) {
	posterStripes := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{249, 115, 22, 255}, color.RGBA{17, 24, 39, 255})
	backdropStripes := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{14, 165, 233, 255}, color.RGBA{15, 23, 42, 255})

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{name: "light", theme: config.ThemeLight},
		{name: "dark", theme: config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			_ = cfg.Set(config.KeyThemeMaterial, tc.theme)

			lib.mu.Lock()
			// Poster-only series (no BackdropKey)
			lib.cards[1].BackdropKey = ""
			lib.cards[1].PosterKey = "ps-stripes"
			detPosterOnly := lib.details["s-severance"]
			detPosterOnly.MediaCard = lib.cards[1]
			detPosterOnly.BackdropKey = ""
			detPosterOnly.PosterKey = "ps-stripes"
			for i := range detPosterOnly.Seasons {
				detPosterOnly.Seasons[i].BackdropKey = ""
				detPosterOnly.Seasons[i].PosterKey = "ps-stripes"
			}

			// True widescreen backdrop movie
			lib.cards[0].BackdropKey = "bd-stripes"
			lib.cards[0].PosterKey = "ps-stripes"
			detBackdrop := lib.details["m-dune"]
			detBackdrop.MediaCard = lib.cards[0]
			detBackdrop.BackdropKey = "bd-stripes"
			detBackdrop.PosterKey = "ps-stripes"

			// MediaVideo with 16:9 poster-only thumbnail (must stay crisp)
			videoDet := &MediaDetail{
				MediaCard: MediaCard{
					ID:        "v-demo",
					Kind:      MediaVideo,
					Title:     "Demo 16:9 Video",
					PosterKey: "bd-stripes",
					Platform:  "youtube",
				},
			}
			lib.details["v-demo"] = videoDet
			lib.mu.Unlock()

			w := New(WelcomeDeps{
				Config:    cfg,
				History:   hist,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
				ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
					switch key {
					case "ps-stripes":
						return posterStripes, true
					case "bd-stripes":
						return backdropStripes, true
					}
					return nil, false
				},
				HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
					switch key {
					case "ps-stripes":
						return posterStripes, true
					case "bd-stripes":
						return backdropStripes, true
					}
					return nil, false
				},
			})
			w.putPosterLocked("hero:ps-stripes", posterStripes)
			w.putPosterLocked("hero:bd-stripes", backdropStripes)

			tt := ui.NewTester(w.View(), 1200, 900)
			t.Cleanup(tt.Close)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
			tt.Frame()

			// 1. Poster-only series: ambient blurred backdrop + crisp framed 2:3 poster.
			w.OpenDetail("s-severance")
			tt.Advance(500 * time.Millisecond)
			tt.Frame()

			if _, ok := tt.Find("Detail Ambient Poster Backdrop"); !ok {
				t.Fatal("expected Detail Ambient Poster Backdrop for poster-only series detail")
			}
			if _, ok := tt.Find("Welcome Crisp Backdrop"); ok {
				t.Fatal("did not expect Welcome Crisp Backdrop for poster-only series detail")
			}
			framedPoster := findUnclipped(t, tt, "Detail Hero Poster")

			posterOnlyImg := tt.Image()
			// Exposed right-upper backdrop region (above the framed poster, clear of left text)
			ambientEnergy := regionHorizontalEdgeEnergy(posterOnlyImg, 780, 90, 1140, 170)
			// Inside the framed 2:3 poster itself: must stay crisp and sharp!
			framedPosterEnergy := regionHorizontalEdgeEnergy(
				posterOnlyImg,
				int(framedPoster.X)+16,
				int(framedPoster.Y)+24,
				int(framedPoster.X+framedPoster.W)-16,
				int(framedPoster.Y+framedPoster.H)-24,
			)
			if ambientEnergy > 1.2 {
				t.Errorf("expected soft blurred ambient backdrop (low edge energy <= 1.2), got %.3f", ambientEnergy)
			}
			if framedPosterEnergy < 6.0 {
				t.Errorf("expected crisp framed Detail Hero Poster (high edge energy >= 6.0), got %.3f", framedPosterEnergy)
			}

			// 2. True widescreen backdrop movie: crisp unblurred backdrop, no framed poster.
			w.OpenDetail("m-dune")
			tt.Advance(500 * time.Millisecond)
			tt.Frame()

			if _, ok := tt.Find("Welcome Crisp Backdrop"); !ok {
				t.Fatal("expected Welcome Crisp Backdrop for movie with BackdropKey")
			}
			if _, ok := tt.Find("Detail Ambient Poster Backdrop"); ok {
				t.Fatal("did not expect Detail Ambient Poster Backdrop when BackdropKey is present")
			}
			if _, ok := tt.Find("Detail Hero Poster"); ok {
				t.Fatal("did not expect framed Detail Hero Poster when BackdropKey is present")
			}

			crispImg := tt.Image()
			crispEnergy := regionHorizontalEdgeEnergy(crispImg, 780, 90, 1140, 170)
			if crispEnergy < ambientEnergy*4.0 || crispEnergy < 3.0 {
				t.Errorf("expected crisp widescreen backdrop energy (%.3f) to be far sharper than ambient fallback (%.3f)", crispEnergy, ambientEnergy)
			}

			// 3. MediaVideo (already 16:9 thumbnail): stays crisp without framed poster.
			w.OpenDetail("v-demo")
			tt.Advance(500 * time.Millisecond)
			tt.Frame()

			if _, ok := tt.Find("Welcome Crisp Backdrop"); !ok {
				t.Fatal("expected Welcome Crisp Backdrop for MediaVideo detail")
			}
			if _, ok := tt.Find("Detail Ambient Poster Backdrop"); ok {
				t.Fatal("did not expect Detail Ambient Poster Backdrop for MediaVideo detail")
			}
			if _, ok := tt.Find("Detail Hero Poster"); ok {
				t.Fatal("did not expect framed Detail Hero Poster for MediaVideo detail")
			}

			assertReactiveClean(t, tt)
		})
	}
}

func TestDetailBackdropFallbackAsyncEnrichmentAndCardMorph(t *testing.T) {
	posterStripes := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{234, 88, 12, 255}, color.RGBA{24, 24, 27, 255})
	backdropStripes := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{56, 189, 248, 255}, color.RGBA{15, 23, 42, 255})

	for _, viaCardMorph := range []bool{false, true} {
		name := "direct_open"
		if viaCardMorph {
			name = "card_hero_morph"
		}
		t.Run(name, func(t *testing.T) {
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

			lib.mu.Lock()
			lib.cards[0].BackdropKey = ""
			lib.cards[0].PosterKey = "ps-enrich"
			det := lib.details["m-dune"]
			det.MediaCard = lib.cards[0]
			det.BackdropKey = ""
			det.PosterKey = "ps-enrich"
			lib.mu.Unlock()

			w := New(WelcomeDeps{
				Config:    cfg,
				History:   hist,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
				ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
					switch key {
					case "ps-enrich":
						return posterStripes, true
					case "bd-enrich":
						return backdropStripes, true
					}
					return nil, false
				},
				HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
					switch key {
					case "ps-enrich":
						return posterStripes, true
					case "bd-enrich":
						return backdropStripes, true
					}
					return nil, false
				},
			})
			w.putPosterLocked("art:ps-enrich", posterStripes)
			w.putPosterLocked("hero:ps-enrich", posterStripes)
			w.putPosterLocked("hero:bd-enrich", backdropStripes)

			tt := ui.NewTester(w.View(), 1200, 900)
			t.Cleanup(tt.Close)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
			tt.Frame()

			if viaCardMorph {
				w.scrollFor(NavHome).ScrollTo(0, 150)
				tt.Frame()
				if err := tt.Click("Dune: Part Two"); err != nil {
					t.Fatalf("click Dune: Part Two poster card: %v", err)
				}
				tt.Frame()
				if _, ok := tt.Find("Detail Cover Hero Morph"); !ok {
					t.Fatal("expected Detail Cover Hero Morph when opening from poster card")
				}
			} else {
				w.OpenDetail("m-dune")
			}
			tt.Advance(550 * time.Millisecond)
			tt.Frame()

			// Phase 1: Poster-only fallback mode is active (blurred ambient background + framed poster).
			if _, ok := tt.Find("Detail Ambient Poster Backdrop"); !ok {
				t.Fatal("expected Detail Ambient Poster Backdrop before enrichment")
			}
			if _, ok := tt.Find("Welcome Crisp Backdrop"); ok {
				t.Fatal("did not expect Welcome Crisp Backdrop before enrichment")
			}
			if _, ok := tt.Find("Detail Hero Poster"); !ok {
				t.Fatal("expected Detail Hero Poster before enrichment")
			}
			beforeImg := tt.Image()
			beforeEnergy := regionHorizontalEdgeEnergy(beforeImg, 780, 90, 1140, 170)
			if beforeEnergy > 1.2 {
				t.Errorf("expected blurred ambient backdrop before enrichment (energy <= 1.2), got %.3f", beforeEnergy)
			}

			// Phase 2: Async enrichment delivers a real widescreen BackdropKey and refreshes the view.
			lib.mu.Lock()
			lib.cards[0].BackdropKey = "bd-enrich"
			lib.details["m-dune"].MediaCard.BackdropKey = "bd-enrich"
			lib.details["m-dune"].BackdropKey = "bd-enrich"
			lib.mu.Unlock()
			w.Refresh()

			tt.Advance(550 * time.Millisecond)
			tt.Frame()

			if _, ok := tt.Find("Welcome Crisp Backdrop"); !ok {
				t.Fatal("expected Welcome Crisp Backdrop after async BackdropKey enrichment")
			}
			if _, ok := tt.Find("Detail Ambient Poster Backdrop"); ok {
				t.Fatal("expected Detail Ambient Poster Backdrop to exit after async BackdropKey enrichment")
			}
			if _, ok := tt.Find("Detail Hero Poster"); ok {
				t.Fatal("expected Detail Hero Poster to hide after async BackdropKey enrichment")
			}
			afterImg := tt.Image()
			afterEnergy := regionHorizontalEdgeEnergy(afterImg, 780, 90, 1140, 170)
			if afterEnergy < beforeEnergy*4.0 || afterEnergy < 3.0 {
				t.Errorf("expected crisp widescreen backdrop after enrichment (after=%.3f vs before=%.3f)", afterEnergy, beforeEnergy)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func TestDetailKeepsBackdropWhileReplacementLoads(t *testing.T) {
	w, lib, id := makeDetailPerfWindow(t, false, 0, 0, 0)
	started, release := make(chan struct{}, 1), make(chan struct{})
	replacement := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{253, 224, 71, 255}, color.RGBA{160, 55, 26, 255})
	w.putPosterLocked("art:new-backdrop", replacement)
	load := w.deps.HeroArtworkLoader
	w.deps.HeroArtworkLoader = func(ctx context.Context, key string) (*ui.Bitmap, bool) {
		if key != "new-backdrop" {
			return load(ctx, key)
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return replacement, true
		case <-ctx.Done():
			return nil, false
		}
	}
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	w.OpenDetail(id)
	tt.Advance(time.Second)
	tt.Frame()
	before := tt.Image().At(1010, 180)

	lib.mu.Lock()
	lib.details[id].BackdropKey, lib.details[id].PosterKey = "", ""
	lib.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if got := tt.Image().At(1010, 180); got != before {
		t.Errorf("incomplete metadata cleared the visible backdrop: got %v, want %v", got, before)
	}

	lib.mu.Lock()
	lib.details[id].BackdropKey = "new-backdrop"
	lib.mu.Unlock()
	w.Refresh()
	waitUntilWelcome(t, tt, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	}, "replacement backdrop request")
	if got := tt.Image().At(1010, 180); got != before {
		t.Errorf("backdrop changed before the replacement loaded: got %v, want %v", got, before)
	}

	close(release)
	waitUntilWelcome(t, tt, func() bool {
		bmp, _ := w.peekPoster("hero:new-backdrop")
		return bmp != nil && tt.Image().At(1010, 180) != before
	}, "replacement backdrop displayed")
	assertReactiveClean(t, tt)
}

func TestDetailKeepsFramedPosterDuringMetadataRefresh(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float32
		ios           bool
	}{
		{name: "desktop", width: 1200, height: 900},
		{name: "Duo landscape", width: 951, height: 669, ios: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, lib, id := makeDetailPerfWindow(t, true, 8, 32, 0)
			holdPoster := func(load func(context.Context, string) (*ui.Bitmap, bool)) func(context.Context, string) (*ui.Bitmap, bool) {
				return func(ctx context.Context, key string) (*ui.Bitmap, bool) {
					if key != "perf-poster" {
						return load(ctx, key)
					}
					<-ctx.Done()
					return nil, false
				}
			}
			w.deps.HeroArtworkLoader = holdPoster(w.deps.HeroArtworkLoader)
			w.deps.ArtworkLoader = holdPoster(w.deps.ArtworkLoader)

			view := w.View()
			if tc.ios {
				w.goos = "ios"
				w.nativeActiveTab.Set(nativeTabHome)
				view = w.viewForNativeTab(nativeTabHome, NavHome)
			}
			tt := ui.NewTester(view, tc.width, tc.height)
			if tc.ios {
				tt.SetInsets(20, 84, 0, 0)
				tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
			}
			t.Cleanup(tt.Close)
			t.Cleanup(w.Close)
			tt.Frame()
			w.OpenDetail(id)
			tt.Advance(time.Second)
			tt.Frame()
			detail, ok := lib.GetDetail(id)
			if !ok {
				t.Fatal("fixture detail is missing")
			}
			play := detailPlayCTALabelForSeason(detail, detailSeasonByNumber(detail, 1))
			if err := tt.Focus(play); err != nil {
				t.Fatal(err)
			}
			tt.Frame()

			rect, found := tt.Find("Detail Hero Poster")
			if !found {
				t.Fatal("framed poster is missing before the refresh")
			}
			x, y := int(rect.X+rect.W/2), int(rect.Y+rect.H/2)
			before := tt.Image().At(x, y)

			// A low-memory eviction leaves the displayed poster intact. If the
			// metadata refresh remounts it, the new view has to wait on another load.
			w.PrunePosterCache()
			lib.mu.Lock()
			lib.details[id].Overview = "Updated while the poster is already on screen."
			lib.mu.Unlock()
			w.Refresh()
			tt.Frame()
			if !tt.HasText("Updated while the poster is already on screen.") {
				t.Fatal("detail did not receive the background metadata update")
			}
			if !tt.Focused(play) {
				t.Fatal("a synopsis-only update moved focus off Play")
			}

			if got := tt.Image().At(x, y); got != before {
				t.Fatalf("framed poster changed during metadata refresh: got %v, want %v", got, before)
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestDetailKeepsFramedPosterUntilReplacementIsReady(t *testing.T) {
	w, lib, id := makeDetailPerfWindow(t, true, 0, 0, 0)
	started, release := make(chan struct{}, 1), make(chan struct{})
	replacement := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{64, 240, 120, 255}, color.RGBA{12, 72, 60, 255})
	load := w.deps.HeroArtworkLoader
	w.deps.HeroArtworkLoader = func(ctx context.Context, key string) (*ui.Bitmap, bool) {
		if key != "new-poster" {
			return load(ctx, key)
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return replacement, true
		case <-ctx.Done():
			return nil, false
		}
	}
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	w.OpenDetail(id)
	tt.Advance(time.Second)
	tt.Frame()
	rect, found := tt.Find("Detail Hero Poster")
	if !found {
		t.Fatal("missing initial framed poster")
	}
	x, y := int(rect.X+rect.W/2), int(rect.Y+rect.H/2)
	before := tt.Image().At(x, y)

	lib.mu.Lock()
	lib.details[id].PosterKey = "new-poster"
	lib.mu.Unlock()
	w.Refresh()
	waitUntilWelcome(t, tt, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	}, "replacement poster request")
	if got := tt.Image().At(x, y); got != before {
		t.Fatalf("old poster disappeared before replacement: got %v, want %v", got, before)
	}
	close(release)
	waitUntilWelcome(t, tt, func() bool {
		bmp, _ := w.peekPoster("hero:new-poster")
		return bmp != nil && tt.Image().At(x, y).(color.RGBA).G > 150
	}, "replacement poster displayed")
	assertReactiveClean(t, tt)
}

func TestDetailEpisodeKeepsStillOnProgressRefresh(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
	}{
		{name: "horizontal shelf", count: 8},
		{name: "episode cards grid", count: 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, lib, id := makeDetailPerfWindow(t, false, tc.count, 0, 1)
			still := makeHighContrastStripesBitmap(320, 180, 12, color.RGBA{20, 240, 30, 255}, color.RGBA{20, 210, 30, 255})
			fallback := makeHighContrastStripesBitmap(320, 180, 12, color.RGBA{230, 20, 30, 255}, color.RGBA{210, 20, 30, 255})
			w.putPosterLocked("art:still-000", still)
			w.putPosterLocked("art:perf-backdrop", fallback)
			replacement := makeHighContrastStripesBitmap(320, 180, 12, color.RGBA{20, 30, 220, 255}, color.RGBA{20, 30, 200, 255})
			started, release := make(chan struct{}, 1), make(chan struct{})
			w.deps.ArtworkLoader = func(ctx context.Context, key string) (*ui.Bitmap, bool) {
				switch key {
				case "still-000":
					<-ctx.Done()
					return nil, false
				case "new-still":
					select {
					case started <- struct{}{}:
					default:
					}
					select {
					case <-release:
						return replacement, true
					case <-ctx.Done():
						return nil, false
					}
				default:
					return fallback, true
				}
			}
			tt := ui.NewTester(w.View(), 1200, 950)
			t.Cleanup(tt.Close)
			t.Cleanup(w.Close)
			tt.Frame()
			w.OpenDetail(id)
			if tc.count > largeEpisodeThreshold {
				w.detailEpisodeView.Set(episodeViewCards)
			}
			tt.Advance(time.Second)
			tt.Frame()
			sample := func() color.RGBA {
				t.Helper()
				rect, ok := tt.Find("Episode Thumb S01E01")
				if !ok {
					t.Fatal("first episode artwork is missing")
				}
				return tt.Image().RGBAAt(int(rect.X+rect.W/3), int(rect.Y+rect.H/3))
			}
			if c := sample(); c.G < 160 {
				t.Fatalf("first episode did not start with its own still: %v", c)
			}

			// The painted card still owns the image after the shared cache evicts it.
			w.dropPoster("art:still-000")
			update := func(key string) {
				lib.mu.Lock()
				det := *lib.details[id]
				det.Seasons = append([]Season(nil), det.Seasons...)
				season := &det.Seasons[0]
				season.Episodes = append([]Episode(nil), season.Episodes...)
				season.Episodes[0].Progress += time.Minute
				season.Episodes[0].StillKey = key
				lib.details[id] = &det
				lib.mu.Unlock()
				w.Refresh()
				tt.Frame()
			}
			for _, key := range []string{"still-000", "", "still-000"} {
				update(key)
				if c := sample(); c.G < 160 {
					t.Errorf("progress update with still key %q replaced the episode image: %v", key, c)
				}
			}
			update("new-still")
			waitUntilWelcome(t, tt, func() bool {
				select {
				case <-started:
					return true
				default:
					return false
				}
			}, "request for the newer episode still")
			if c := sample(); c.G < 160 {
				t.Errorf("episode lost its current still before the replacement loaded: %v", c)
			}
			close(release)
			waitUntilWelcome(t, tt, func() bool { return sample().B > 160 }, "new episode still painted")
			assertReactiveClean(t, tt)
		})
	}
}
