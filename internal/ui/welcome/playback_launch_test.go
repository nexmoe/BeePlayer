package welcome

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestWelcomePlaybackActions(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	const resumeURL = "http://127.0.0.1:9999/sev-s01e04.mkv"
	const episodeURL = "http://127.0.0.1:9999/sev-101.mkv"
	var calls []string
	w := New(WelcomeDeps{
		Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls,
		Actions: WelcomeActions{
			PlayURL: func(raw string) {
				calls = append(calls, raw)
			},
		},
	})
	tt := ui.NewTester(w.View(), 1200, 1100)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}

	click("Continue Severance")
	w.OpenDetail("s-severance")
	tt.Advance(400 * time.Millisecond)
	click("S01E01 Good News About Hell")
	if !slices.Equal(calls, []string{resumeURL, episodeURL}) {
		t.Fatalf("welcome playback actions = %v", calls)
	}
}

func TestHomeSpotlightActionsFollowActiveCard(t *testing.T) {
	cfg, hist, lib, _, _ := makeFullFixture(t)
	lib.details["s-severance"].ResumeEpisode = &Episode{
		ID: "ep-104", SeasonNum: 1, EpisodeNum: 4, Progress: 15 * time.Minute,
		PlayURL: "http://127.0.0.1:9999/sev-s01e04.mkv",
	}
	const episodeResume = "S1 E4 · 15:00"
	var played []string
	w := New(WelcomeDeps{
		Config: cfg, History: hist, Library: lib,
		Actions: WelcomeActions{PlayURL: func(raw string) { played = append(played, raw) }},
	})
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.SetLocale("en")
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	homeButton := findButtonUnclipped(t, tt, episodeResume)
	click(episodeResume)
	if err := tt.Hover("Continue LocalClip.mp4"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find("Learn More"); ok {
		t.Fatal("history-only file has a details action")
	}
	click("Resume · 12:00")
	if !slices.Equal(played, []string{"http://127.0.0.1:9999/sev-s01e04.mkv", "/Users/demo/Movies/LocalClip.mp4"}) {
		t.Fatalf("Home spotlight resumed %v", played)
	}
	if err := tt.Hover("Continue Severance"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	click("Learn More")
	if id := w.detailID.Peek(); id != "s-severance" || len(played) != 2 {
		t.Fatalf("Learn More opened detail %q after %d playback calls", id, len(played))
	}
	tt.Advance(500 * time.Millisecond)
	detailButton := findButtonUnclipped(t, tt, episodeResume)
	assertDIPNear(t, "Home and Detail play button width", homeButton.W, detailButton.W, .5)
	assertDIPNear(t, "Home and Detail play button height", homeButton.H, detailButton.H, .5)
}

func TestHeroButtonsUseMyGoInteractiveGlass(t *testing.T) {
	cfg, hist, lib, _, _ := makeFullFixture(t)
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib})
	mounted := ui.NewSignal(false)
	tt := ui.NewTester(func() { ui.Show(mounted.Get, w.View()) }, 1200, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.SetNativeGlass(true)
	tt.SetLocale("en")
	mounted.Set(true)
	tt.Advance(time.Second)

	assertHoverRim := func(label string) {
		t.Helper()
		tt.MoveTo(ui.Point{X: 8, Y: 8})
		tt.Advance(500 * time.Millisecond)
		bounds := findButtonUnclipped(t, tt, label)
		idle := tt.Image()
		if idle.RGBAAt(int(bounds.Center().X), int(bounds.Y+1)).A == 0 {
			t.Fatalf("%q used the native cutout instead of painting glass", label)
		}
		tt.MoveTo(bounds.Center())
		tt.Advance(200 * time.Millisecond)
		hovered := tt.Image()
		tt.MoveTo(ui.Point{X: 8, Y: 8})
		tt.Advance(500 * time.Millisecond)
		after := tt.Image()
		var hoverPixels, afterPixels int
		for y := int(bounds.Y); y < int(bounds.Y+bounds.H); y++ {
			for x := int(bounds.X); x < int(bounds.X+bounds.W); x++ {
				base := idle.RGBAAt(x, y)
				if hovered.RGBAAt(x, y) != base {
					hoverPixels++
				}
				if after.RGBAAt(x, y) != base {
					afterPixels++
				}
			}
		}
		if hoverPixels == 0 || afterPixels != 0 {
			t.Errorf("%q glass pixels changed from idle: hovered=%d after pointer leave=%d", label, hoverPixels, afterPixels)
		}
	}
	assertHoverRim("S1 E4 · 15:00")
	assertHoverRim("Learn More")
	w.OpenDetail("s-severance")
	tt.Advance(time.Second)
	assertHoverRim("S1 E2")
	assertHoverRim("Back")
}

func swipeContinueCard(tt *ui.Tester, p ui.Point, dx float32) {
	tt.FingerDown(p)
	tt.Advance(120 * time.Millisecond) // Start dragging after the button has registered the press.
	p.X += dx / 4
	tt.FingerMove(p)
	p.X += 3 * dx / 4
	tt.FingerMove(p)
	tt.Advance(150 * time.Millisecond) // Lift at rest to avoid a fling.
	tt.FingerUp(p)
}

func TestContinueHeroTouch(t *testing.T) {
	t.Run("user can swipe both ways from the play icon after expanding a card", func(t *testing.T) {
		// Given a phone with three unfinished videos and no hover input.
		hist, err := config.OpenHistoryStore("")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for i, name := range []string{"First", "Second", "Third"} {
			if err := hist.Add(model.HistoryEntry{
				URL: "/Movies/" + name + ".mp4", Name: name, Date: now.Add(-time.Duration(i) * time.Hour),
				Progress: time.Minute, Duration: 5 * time.Minute,
			}); err != nil {
				t.Fatal(err)
			}
		}
		const width = 402
		w := New(WelcomeDeps{History: hist})
		tt := ui.NewTester(w.View(), width, 874)
		t.Cleanup(tt.Close)
		tt.SetPreferences(ui.Preferences{NoHover: true, NoAnyHover: true, Pointer: ui.PointerCoarse})
		tt.SetDark(true)

		// When the user taps the visible edge of the second card and lifts their finger.
		second := func() ui.Rect { return findButtonUnclipped(t, tt, "Continue Second") }
		r := second()
		tap := ui.Point{X: (r.X + width) / 2, Y: r.Center().Y}
		tt.FingerDown(tap)
		tt.FingerUp(tap)
		tt.Advance(300 * time.Millisecond)

		// Then the expanded card shows the white play glyph without hovering.
		expanded := second()
		if expanded.W <= r.W {
			t.Fatalf("second card did not expand: %+v -> %+v", r, expanded)
		}
		center := expanded.Center()
		if px := tt.Image().RGBAAt(int(center.X), int(center.Y)); min(px.R, px.G, px.B) < 200 {
			t.Errorf("expected a white play glyph at the expanded card center, got %v", px)
		}

		// When swiping left and right from the icon, the next and previous cards come into view.
		swipeContinueCard(tt, center, -180)
		if third := findButtonUnclipped(t, tt, "Continue Third"); third.X >= width {
			t.Errorf("third card still offscreen after swiping left: %+v", third)
		}
		swipeContinueCard(tt, second().Center(), 180)
		if first := findButtonUnclipped(t, tt, "Continue First"); first.X < 0 {
			t.Errorf("first card still clipped after swiping right: %+v", first)
		}
	})
}

func TestContinueHeroCardRequiresExpandedBeforePlay(t *testing.T) {
	const (
		card0Label = "Continue Severance"
		card0URL   = "http://127.0.0.1:9999/sev-s01e04.mkv"
		card1Label = "Continue LocalClip.mp4"
		card1URL   = "/Users/demo/Movies/LocalClip.mp4"
	)

	newHarness := func(t *testing.T, width, height float32) (*WelcomeWindow, *ui.Tester, *[]string) {
		t.Helper()
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		var calls []string
		w := New(WelcomeDeps{
			Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls,
			Actions: WelcomeActions{
				PlayURL: func(raw string) {
					calls = append(calls, raw)
				},
			},
		})
		tt := ui.NewTester(w.View(), width, height)
		t.Cleanup(tt.Close)
		tt.SetLocale("en")
		tt.Frame()
		return w, tt, &calls
	}

	t.Run("user can swipe inside the expanded card and play only on the next tap", func(t *testing.T) {
		// Given the second card is initially collapsed on a phone.
		const vpW = float32(402)
		_, tt, calls := newHarness(t, vpW, 874)
		tt.SetPreferences(ui.Preferences{NoHover: true, NoAnyHover: true, Pointer: ui.PointerCoarse})
		tap := func(label string) {
			t.Helper()
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("missing %q", label)
			}
			// Clamp X into the visible viewport when the collapsed card peeks on the right edge.
			visRight := min(r.X+r.W, vpW-2)
			visLeft := max(r.X, 2)
			p := ui.Point{X: (visLeft + visRight) / 2, Y: r.Y + r.H/2}
			tt.FingerDown(p)
			tt.FingerUp(p)
			tt.Advance(300 * time.Millisecond)
		}

		// When the user expands the card and swipes without leaving its bounds.
		tap(card1Label)
		swipeContinueCard(tt, findButtonUnclipped(t, tt, card1Label).Center(), -80)

		// Then neither gesture starts playback, and a second tap resumes the chosen video.
		if len(*calls) != 0 {
			t.Fatalf("unexpected playback while expanding or scrolling: %v", *calls)
		}
		tap(card1Label)
		if !slices.Equal(*calls, []string{card1URL}) {
			t.Fatalf("playback calls after 2nd tap = %v, want [%s]", *calls, card1URL)
		}
	})

	t.Run("touch tap on desktop viewport also expands first then plays on second tap", func(t *testing.T) {
		w, tt, calls := newHarness(t, 1200, 900)
		tap := func(label string) {
			t.Helper()
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("missing %q", label)
			}
			p := r.Center()
			tt.FingerDown(p)
			tt.FingerUp(p)
			tt.Advance(300 * time.Millisecond)
		}

		tap(card1Label)
		if got := w.spotlightIdx.Peek(); got != 1 {
			t.Fatalf("spotlightIdx after 1st tap = %d, want 1", got)
		}
		if len(*calls) != 0 {
			t.Fatalf("expected no playback on 1st tap of collapsed card, got %v", *calls)
		}

		tap(card1Label)
		if !slices.Equal(*calls, []string{card1URL}) {
			t.Fatalf("playback calls after 2nd tap = %v, want [%s]", *calls, card1URL)
		}
	})

	t.Run("desktop hover expands card so click plays immediately", func(t *testing.T) {
		w, tt, calls := newHarness(t, 1200, 900)

		if err := tt.Hover(card1Label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(300 * time.Millisecond)
		if got := w.spotlightIdx.Peek(); got != 1 {
			t.Fatalf("spotlightIdx after hover = %d, want 1", got)
		}
		if err := tt.Click(card1Label); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*calls, []string{card1URL}) {
			t.Fatalf("playback calls after hover+click = %v, want [%s]", *calls, card1URL)
		}
	})

	t.Run("already expanded first card plays immediately on tap and click", func(t *testing.T) {
		_, tt, calls := newHarness(t, 402, 874)
		r, ok := tt.Find(card0Label)
		if !ok {
			t.Fatalf("missing %q", card0Label)
		}
		p := r.Center()
		tt.FingerDown(p)
		tt.FingerUp(p)
		if !slices.Equal(*calls, []string{card0URL}) {
			t.Fatalf("playback calls on expanded card 0 tap = %v, want [%s]", *calls, card0URL)
		}
	})

	t.Run("keyboard focus expands card and Enter plays immediately", func(t *testing.T) {
		w, tt, calls := newHarness(t, 1200, 900)

		if err := tt.Focus(card1Label); err != nil {
			t.Fatal(err)
		}
		if got := w.spotlightIdx.Peek(); got != 1 {
			t.Fatalf("spotlightIdx after focus = %d, want 1", got)
		}
		tt.Key(0, ui.KeyEnter)
		if !slices.Equal(*calls, []string{card1URL}) {
			t.Fatalf("playback calls after focus+Enter = %v, want [%s]", *calls, card1URL)
		}
	})
}
