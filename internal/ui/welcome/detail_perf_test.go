package welcome

import (
	"context"
	"fmt"
	"image/color"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type detailCountingLibrary struct {
	*stubLibrary
	detailCalls atomic.Int64
}

func (l *detailCountingLibrary) GetDetail(id string) (*MediaDetail, bool) {
	l.detailCalls.Add(1)
	return l.stubLibrary.GetDetail(id)
}

func makeDetailPerfWindow(tb testing.TB, posterOnly bool, episodeCount, castCount, stillCount int) (*WelcomeWindow, *detailCountingLibrary, string) {
	tb.Helper()
	posterBmp := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{234, 88, 12, 255}, color.RGBA{24, 24, 27, 255})
	backdropBmp := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{56, 189, 248, 255}, color.RGBA{15, 23, 42, 255})

	cards := makeBenchmarkCards(60)
	target := cards[0]
	target.ID = "perf-series"
	target.Kind = MediaSeries
	target.Title = "Perf Series Alpha"
	target.PosterKey = "perf-poster"
	if posterOnly {
		target.BackdropKey = ""
	} else {
		target.BackdropKey = "perf-backdrop"
	}
	cards[0] = target

	eps := make([]Episode, episodeCount)
	stills := make([]string, 0, stillCount)
	for i := range episodeCount {
		stillKey := ""
		if i < stillCount {
			stillKey = fmt.Sprintf("still-%03d", i)
			stills = append(stills, stillKey)
		}
		eps[i] = Episode{
			ID:         fmt.Sprintf("ep-%03d", i+1),
			SeasonNum:  1,
			EpisodeNum: i + 1,
			Title:      fmt.Sprintf("Episode %d: The Long Journey", i+1),
			Overview:   "A vivid episode summary describing key events.",
			StillKey:   stillKey,
			Runtime:    45 * time.Minute,
			PlayURL:    fmt.Sprintf("beeplayer-file:ep-%03d", i+1),
		}
	}
	cast := make([]CastMember, castCount)
	for i := range castCount {
		cast[i] = CastMember{
			Name:       fmt.Sprintf("Actor Name %02d", i+1),
			Character:  fmt.Sprintf("Role %02d", i+1),
			Role:       "cast",
			ProfileKey: fmt.Sprintf("cast-%02d", i+1),
		}
	}
	det := &MediaDetail{
		MediaCard:   target,
		Overview:    "An expansive sci-fi drama spanning multiple seasons with rich visual effects and intricate plotlines.",
		Genres:      []string{"Sci-Fi", "Drama", "Thriller"},
		Countries:   []string{"US"},
		Status:      "Returning Series",
		Runtime:     52 * time.Minute,
		CastMembers: cast,
		Stills:      stills,
		Seasons:     []Season{{Number: 1, Title: "Season 1", Episodes: eps}},
	}
	lib := &detailCountingLibrary{
		stubLibrary: &stubLibrary{
			cards:   cards,
			details: map[string]*MediaDetail{target.ID: det},
		},
	}
	w := New(WelcomeDeps{
		Library: lib,
		ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			if key == "perf-backdrop" {
				return backdropBmp, true
			}
			return posterBmp, true
		},
		HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			if key == "perf-backdrop" {
				return backdropBmp, true
			}
			return posterBmp, true
		},
	})
	w.putPosterLocked("art:perf-poster", posterBmp)
	w.putPosterLocked("hero:perf-poster", posterBmp)
	w.putPosterLocked("hero:perf-backdrop", backdropBmp)
	return w, lib, target.ID
}

func TestDetailEntryMetrics(t *testing.T) {
	for _, posterOnly := range []bool{false, true} {
		name := "crisp_backdrop"
		if posterOnly {
			name = "poster_only_ambient_blur"
		}
		t.Run(name, func(t *testing.T) {
			w, lib, id := makeDetailPerfWindow(t, posterOnly, 24, 40, 200)
			tt := ui.NewTester(w.View(), 1200, 900)
			defer tt.Close()
			defer w.Close()
			tt.Frame()

			lib.detailCalls.Store(0)
			t0 := time.Now()
			w.openDetailFrom(id, "poster:home:"+id)
			tt.Frame()
			firstFrame := time.Since(t0)
			callsAfterFirst := lib.detailCalls.Load()

			// Simulate 25 animation frames across the 450ms transition, including software rasterization.
			tAnim := time.Now()
			for range 25 {
				tt.Advance(18 * time.Millisecond)
				tt.Frame()
			}
			animLayoutPaint := time.Since(tAnim)

			tRaster := time.Now()
			_ = tt.Image()
			rasterOne := time.Since(tRaster)

			callsTotal := lib.detailCalls.Load()
			t.Logf("[%s] firstFrame=%v anim25Frames=%v raster1Frame=%v GetDetailCalls(first=%d, total=%d)",
				name, firstFrame, animLayoutPaint, rasterOne, callsAfterFirst, callsTotal)
			if callsAfterFirst != 1 || callsTotal != 1 {
				t.Errorf("expected exactly 1 GetDetail call on detail entry & transition, got first=%d total=%d", callsAfterFirst, callsTotal)
			}
			// Verify progressive horizontal windowing on large Stills (200) and Cast (40) shelves.
			if _, ok := tt.Find("Still 1"); !ok {
				t.Error("expected Still 1 to be mounted")
			}
			if _, ok := tt.Find("Still 12"); !ok {
				t.Error("expected Still 12 to be mounted in initial window")
			}
			if _, ok := tt.Find("Still 13"); ok {
				t.Error("expected Still 13 to be deferred until horizontal scroll")
			}
			if _, ok := tt.Find("Cast Member Actor Name 01"); !ok {
				t.Error("expected Cast Member Actor Name 01 to be mounted")
			}
			if _, ok := tt.Find("Cast Member Actor Name 14"); !ok {
				t.Error("expected Cast Member Actor Name 14 to be mounted in initial window")
			}
			if _, ok := tt.Find("Cast Member Actor Name 15"); ok {
				t.Error("expected Cast Member Actor Name 15 to be deferred until horizontal scroll")
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestDetailWholeCardZoomTransition(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	posterBmp := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{234, 88, 12, 255}, color.RGBA{24, 24, 27, 255})
	backdropBmp := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{56, 189, 248, 255}, color.RGBA{15, 23, 42, 255})

	lib.mu.Lock()
	videoCard := MediaCard{
		ID:        "v-zoom",
		Kind:      MediaVideo,
		Title:     "Apple Zoom Video Card",
		Year:      2025,
		PosterKey: "bd-zoom",
		Platform:  "youtube",
	}
	lib.cards = append(lib.cards, videoCard)
	lib.details[videoCard.ID] = &MediaDetail{
		MediaCard: videoCard,
		Overview:  "Video overview for whole-card zoom transition test.",
	}
	lib.mu.Unlock()

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			if key == "bd-zoom" {
				return backdropBmp, true
			}
			return posterBmp, true
		},
		HeroArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
			if key == "bd-zoom" {
				return backdropBmp, true
			}
			return posterBmp, true
		},
	})
	tt := ui.NewTester(w.View(), 1200, 900)
	defer tt.Close()
	defer w.Close()
	tt.Frame()

	// 1. Poster card: expanding surface launches from the ENTIRE card rect (including title footer),
	// not just the shorter inner poster image, and expands to full window (1200x900).
	w.scrollFor(NavHome).ScrollTo(0, 150)
	tt.Frame()
	cardRect := findButtonUnclipped(t, tt, "Dune: Part Two")
	thumbRect := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
	if cardRect.H <= thumbRect.H+10 {
		t.Fatalf("expected full poster card height (%.1f) > thumb height (%.1f)", cardRect.H, thumbRect.H)
	}
	if err := tt.Click("Dune: Part Two"); err != nil {
		t.Fatalf("click Dune: Part Two: %v", err)
	}

	// Expanding opaque whole-card surface launches directly from the ENTIRE clicked poster card's bounds.
	stageStart := findUnclipped(t, tt, "Detail Cover Hero Morph")
	assertDIPNear(t, "poster.stageStart.X", stageStart.X, cardRect.X, 6.0)
	assertDIPNear(t, "poster.stageStart.Y", stageStart.Y, cardRect.Y, 24.0)
	if stageStart.W < cardRect.W-1 || stageStart.W > cardRect.W+50 {
		t.Fatalf("poster.stageStart.W = %.1f, expected near full card width %.1f", stageStart.W, cardRect.W)
	}
	if stageStart.H < cardRect.H-1 || stageStart.H > cardRect.H+40 {
		t.Fatalf("poster.stageStart.H = %.1f, expected near full card height %.1f (thumb=%.1f)", stageStart.H, cardRect.H, thumbRect.H)
	}

	tt.Advance(140 * time.Millisecond)
	tt.Frame()
	stageMid := findUnclipped(t, tt, "Detail Cover Hero Morph")
	if stageMid.W <= stageStart.W+120 || stageMid.H <= stageStart.H+120 {
		t.Fatalf("expected mid-flight card expansion beyond start rect: start=%.1fx%.1f mid=%.1fx%.1f",
			stageStart.W, stageStart.H, stageMid.W, stageMid.H)
	}

	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	morphEnd := findUnclipped(t, tt, "Detail Cover Hero Morph")
	assertDIPNear(t, "poster.morphEnd.X", morphEnd.X, 0, 1.0)
	assertDIPNear(t, "poster.morphEnd.Y", morphEnd.Y, 0, 1.0)
	assertDIPNear(t, "poster.morphEnd.W", morphEnd.W, 1200, 1.0)
	assertDIPNear(t, "poster.morphEnd.H", morphEnd.H, 900, 1.0)

	// Pop back: the whole card must fly symmetrically back into the exact clicked
	// card rect ("从哪来回哪去") and unmount cleanly once docked.
	w.PopDetail()
	tt.Frame()
	retStart := findUnclipped(t, tt, "Detail Card Return Flight")
	if retStart.W < 900 || retStart.H < 700 {
		t.Fatalf("poster.retStart = %.1fx%.1f, expected launch near full window 1200x900", retStart.W, retStart.H)
	}
	tt.Advance(90 * time.Millisecond)
	retMid := findUnclipped(t, tt, "Detail Card Return Flight")
	if retMid.W >= retStart.W-150 || retMid.W <= cardRect.W+40 {
		t.Fatalf("poster.retMid.W = %.1f, expected mid-flight between %.1f and %.1f", retMid.W, cardRect.W, retStart.W)
	}
	if retMid.X <= retStart.X || retMid.Y <= retStart.Y {
		t.Fatalf("poster.retMid = (%.1f, %.1f), expected motion toward cardRect (%.1f, %.1f)",
			retMid.X, retMid.Y, cardRect.X, cardRect.Y)
	}
	tt.Advance(210 * time.Millisecond)
	if retNear, ok := tt.Find("Detail Card Return Flight"); ok {
		if retNear.W > retMid.W || retNear.H > retMid.H {
			t.Fatalf("expected return card to continue shrinking toward target: mid=%.1fx%.1f near=%.1fx%.1f",
				retMid.W, retMid.H, retNear.W, retNear.H)
		}
	}
	tt.Advance(250 * time.Millisecond)
	if _, ok := tt.Find("Detail Card Return Flight"); ok {
		t.Fatal("expected Detail Card Return Flight to unmount once settled")
	}
	if w.detailReturningTag.Peek() != "" || w.detailReturnFlight.Peek() != nil {
		t.Fatalf("expected return flight state cleared after settle: tag=%q flight=%v",
			w.detailReturningTag.Peek(), w.detailReturnFlight.Peek())
	}

	// Switch to Videos to verify 16:9 videoWideCard also uses symmetric whole-card zoom + return.
	w.SelectNav(NavVideos)
	tt.Frame()

	vidCardRect := findButtonUnclipped(t, tt, "Apple Zoom Video Card")
	if err := tt.Click("Apple Zoom Video Card"); err != nil {
		t.Fatalf("click Apple Zoom Video Card: %v", err)
	}
	vidStageStart := findUnclipped(t, tt, "Detail Cover Hero Morph")
	assertDIPNear(t, "video.stageStart.X", vidStageStart.X, vidCardRect.X, 6.0)
	assertDIPNear(t, "video.stageStart.Y", vidStageStart.Y, vidCardRect.Y, 16.0)
	if vidStageStart.W < vidCardRect.W-1 || vidStageStart.W > vidCardRect.W+50 {
		t.Fatalf("video.stageStart.W = %.1f, expected near full card width %.1f", vidStageStart.W, vidCardRect.W)
	}
	if vidStageStart.H < vidCardRect.H-1 || vidStageStart.H > vidCardRect.H+40 {
		t.Fatalf("video.stageStart.H = %.1f, expected near full card height %.1f", vidStageStart.H, vidCardRect.H)
	}

	tt.Advance(550 * time.Millisecond)
	tt.Frame()
	vidMorphEnd := findUnclipped(t, tt, "Detail Cover Hero Morph")
	assertDIPNear(t, "video.morphEnd.W", vidMorphEnd.W, 1200, 1.0)
	assertDIPNear(t, "video.morphEnd.H", vidMorphEnd.H, 900, 1.0)

	// Return flight for 16:9 video card too.
	w.PopDetail()
	tt.Frame()
	vidRetStart := findUnclipped(t, tt, "Detail Card Return Flight")
	if vidRetStart.W < 900 || vidRetStart.H < 700 {
		t.Fatalf("video.retStart = %.1fx%.1f, expected launch near full window", vidRetStart.W, vidRetStart.H)
	}
	tt.Advance(90 * time.Millisecond)
	vidRetMid := findUnclipped(t, tt, "Detail Card Return Flight")
	if vidRetMid.W >= vidRetStart.W-150 || vidRetMid.W <= vidCardRect.W+40 {
		t.Fatalf("video.retMid.W = %.1f, expected mid-flight between %.1f and %.1f", vidRetMid.W, vidCardRect.W, vidRetStart.W)
	}
	tt.Advance(450 * time.Millisecond)
	if _, ok := tt.Find("Detail Card Return Flight"); ok {
		t.Fatal("expected video Detail Card Return Flight to unmount once settled")
	}

	// Navigating away via SelectNav while Detail is open must NOT trigger a return flight.
	if err := tt.Click("Apple Zoom Video Card"); err != nil {
		t.Fatalf("re-click Apple Zoom Video Card: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	w.SelectNav(NavHome)
	tt.Frame()
	if _, ok := tt.Find("Detail Card Return Flight"); ok {
		t.Fatal("expected SelectNav to cancel return flight instead of flying to previous tab card")
	}
	assertReactiveClean(t, tt)
}

func BenchmarkDetailOpenFirstFrameAndTransition(b *testing.B) {
	for _, posterOnly := range []bool{false, true} {
		name := "CrispBackdrop"
		if posterOnly {
			name = "PosterAmbientFallback"
		}
		b.Run(name, func(b *testing.B) {
			w, _, id := makeDetailPerfWindow(b, posterOnly, 24, 40, 200)
			tt := ui.NewTester(w.View(), 1200, 900)
			defer tt.Close()
			defer w.Close()
			tt.Frame()

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				w.openDetailFrom(id, "poster:home:"+id)
				tt.Frame()
				for range 10 {
					tt.Advance(45 * time.Millisecond)
					tt.Frame()
				}
				w.PopDetail()
				tt.Frame()
				tt.Advance(300 * time.Millisecond)
				tt.Frame()
			}
		})
	}
}

func BenchmarkDetailPosterAmbientRaster(b *testing.B) {
	w, _, id := makeDetailPerfWindow(b, true, 24, 20, 50)
	tt := ui.NewTester(w.View(), 1200, 900)
	defer tt.Close()
	defer w.Close()
	tt.Frame()
	w.openDetailFrom(id, "poster:home:"+id)
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		_ = tt.Image()
	}
}

func TestDetailTransitionKeptAliveBrowseAndReturnPerf(t *testing.T) {
	resetBigScreenPlatform(t)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	posterBmp := makeHighContrastStripesBitmap(240, 360, 12, color.RGBA{234, 88, 12, 255}, color.RGBA{24, 24, 27, 255})
	backdropBmp := makeHighContrastStripesBitmap(640, 360, 18, color.RGBA{56, 189, 248, 255}, color.RGBA{15, 23, 42, 255})
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		ArtworkLoader: func(_ context.Context, _ string) (*ui.Bitmap, bool) {
			return posterBmp, true
		},
		HeroArtworkLoader: func(_ context.Context, _ string) (*ui.Bitmap, bool) {
			return backdropBmp, true
		},
	})
	defer w.Close()

	tt := ui.NewTester(w.View(), 1280, 900)
	defer tt.Close()
	tt.SetScale(2)
	tt.Advance(time.Second)

	w.scrollFor(NavHome).ScrollTo(0, 150)
	tt.Frame()
	if err := tt.Click("Dune: Part Two"); err != nil {
		t.Fatalf("click Dune: Part Two: %v", err)
	}
	tt.Frame()

	// Welcome Browse Stage must be hidden from Find/focus immediately after Frame 0's snapshot.
	if _, ok := tt.Find("Search Welcome"); ok {
		t.Fatal("expected browse header search control hidden immediately after entering Detail")
	}

	// Mid-flight open frames (after mount settle) must not create elements or re-shape text.
	tt.Advance(96 * time.Millisecond)
	midStart := tt.Stats()
	for range 12 {
		tt.Advance(16 * time.Millisecond)
	}
	midEnd := tt.Stats()
	if made := midEnd.Made - midStart.Made; made > 20 {
		t.Errorf("unexpected mid-flight element creation during Detail entry: made=%d", made)
	}
	if shaped := midEnd.Shaped - midStart.Shaped; shaped > 4 {
		t.Errorf("unexpected mid-flight text shaping during Detail entry: shaped=%d", shaped)
	}

	tt.Advance(500 * time.Millisecond)
	if freeze := detailBrowseFreezeCount.Load(); freeze != 0 {
		t.Errorf("detailBrowseFreezeCount = %d after Detail settled, want 0", freeze)
	}

	// PopDetail on desktop must unhide the kept-alive Welcome Browse Stage instead of
	// rebuilding hundreds of browse elements and shaping dozens of text labels.
	popStart := tt.Stats()
	w.PopDetail()
	tt.Frame()
	popEnd := tt.Stats()
	if made := popEnd.Made - popStart.Made; made > 40 {
		t.Errorf("PopDetail rebuilt too many elements (browse stage not kept alive?): made=%d", made)
	}
	if shaped := popEnd.Shaped - popStart.Shaped; shaped > 8 {
		t.Errorf("PopDetail shaped too many text nodes: shaped=%d", shaped)
	}

	tt.Advance(600 * time.Millisecond)
	if freeze := detailBrowseFreezeCount.Load(); freeze != 0 {
		t.Errorf("detailBrowseFreezeCount = %d after PopDetail settled, want 0", freeze)
	}
	if _, ok := tt.Find("Search Welcome"); !ok {
		t.Fatal("expected browse header search control restored after PopDetail")
	}
	assertReactiveClean(t, tt)
}
