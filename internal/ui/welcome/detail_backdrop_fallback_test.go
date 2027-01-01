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
		if got := detailUsesPosterBackdropFallback(tc.det); got != tc.want {
			t.Errorf("%s: detailUsesPosterBackdropFallback = %v, want %v", tc.name, got, tc.want)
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
