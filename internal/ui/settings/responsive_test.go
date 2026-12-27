package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func newResponsiveTestWindow(t *testing.T) *SettingsWindow {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return New(SettingsDeps{
		Config:      cfg,
		Keybinds:    keybind.NewManager(dir),
		KeybindsDir: dir,
		Extras:      &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})
}

func assertNoHorizontalOverflow(t *testing.T, tt *ui.Tester, width float32, context string) {
	t.Helper()
	const tol float32 = 2.0
	for _, info := range tt.AccessAll() {
		r := info.Bounds
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		if r.X < -tol || r.X+r.W > width+tol {
			t.Errorf("%s: element %q (role=%v) overflows viewport width %.0f: rect={X:%.1f, Y:%.1f, W:%.1f, H:%.1f}",
				context, info.Name, info.Role, width, r.X, r.Y, r.W, r.H)
		}
	}
}

func TestResponsiveCompactNavigationAndBack(t *testing.T) {
	for _, vp := range []struct {
		name string
		w, h float32
	}{
		{"iPhone14_390x844", 390, 844},
		{"iPhoneSE_375x812", 375, 812},
		{"MinWidth_360x800", 360, 800},
	} {
		t.Run(vp.name, func(t *testing.T) {
			w := newResponsiveTestWindow(t)
			tt := ui.NewTester(w.View(), vp.w, vp.h)
			defer tt.Close()
			tt.SetInsets(47, 0, 34, 0)
			tt.Frame()

			// Level 1 (Category Root): compact shell active, no Back button yet,
			// category list spans the full viewport width (dual-pane sidebar collapsed).
			if _, ok := tt.Find("Settings Compact Shell"); !ok {
				t.Fatalf("expected Settings Compact Shell at %.0fx%.0f", vp.w, vp.h)
			}
			if _, ok := tt.Find("Settings Compact Root Title"); !ok {
				t.Fatalf("expected Settings Compact Root Title in Level 1 at %.0fx%.0f", vp.w, vp.h)
			}
			if _, ok := tt.Find("Back"); ok {
				t.Fatalf("did not expect Back button on Level 1 category root")
			}

			// Verify SafeArea top inset is respected (header starts at or below top inset 47).
			headerRect, ok := tt.Find("Settings Compact Header")
			if !ok {
				t.Fatal("missing Settings Compact Header")
			}
			if headerRect.Y < 46 {
				t.Errorf("Settings Compact Header Y=%.1f, expected >= 47 (SafeArea top inset)", headerRect.Y)
			}

			// Category list spans full viewport width (not pinned to 236 DIP sidebar).
			catRect, ok := tt.Find("Settings Categories")
			if !ok {
				t.Fatal("missing Settings Categories scroll view on Level 1")
			}
			if catRect.W < vp.w-2 {
				t.Errorf("Level 1 Settings Categories width=%.1f, want full viewport %.0f", catRect.W, vp.w)
			}

			// Group headers and categories are visible on Level 1.
			for _, label := range []string{"General", "Media & Sync", "Playback", "Video", "Audio"} {
				if !tt.HasText(label) {
					t.Errorf("expected Level 1 to display %q", label)
				}
			}
			assertNoHorizontalOverflow(t, tt, vp.w, vp.name+"/level1")

			// Tap "Video" category -> transitions to Level 2 detail view with Back button + Video title.
			if err := tt.Click("Video"); err != nil {
				t.Fatalf("click Video category on Level 1: %v", err)
			}
			tt.Frame()

			if got := w.selectedPage.Peek(); got != PageVideo {
				t.Fatalf("selectedPage = %q, want %q", got, PageVideo)
			}
			if !w.compactShowingDetail.Peek() {
				t.Fatal("expected compactShowingDetail=true after tapping Video")
			}
			if _, ok := tt.Find("Back"); !ok {
				t.Fatal("expected Back button on Level 2 detail header")
			}
			detailHeader, ok := tt.Find("Settings Header")
			if !ok {
				t.Fatal("expected Settings Header on Level 2 detail view")
			}
			if detailHeader.Y < 46 {
				t.Errorf("Level 2 Settings Header Y=%.1f, expected >= 47 (SafeArea top inset)", detailHeader.Y)
			}
			if !tt.HasText("Tone Mapping") && !tt.HasText("Aspect ratio") && !tt.HasText("Hardware decoder") {
				t.Fatalf("expected Video page settings content on Level 2, texts=%v", tt.Texts())
			}
			assertNoHorizontalOverflow(t, tt, vp.w, vp.name+"/level2-video")

			// Tap Back -> returns to Level 1 category root.
			if err := tt.Click("Back"); err != nil {
				t.Fatalf("click Back on Level 2: %v", err)
			}
			tt.Frame()

			if w.compactShowingDetail.Peek() {
				t.Fatal("expected compactShowingDetail=false after clicking Back")
			}
			if _, ok := tt.Find("Settings Compact Root Title"); !ok {
				t.Fatal("expected Level 1 root title after clicking Back")
			}
			if _, ok := tt.Find("Back"); ok {
				t.Fatal("did not expect Back button after returning to Level 1")
			}

			// Enter Level 2 again and test Escape key returning to Level 1.
			if err := tt.Click("Audio"); err != nil {
				t.Fatalf("click Audio category: %v", err)
			}
			tt.Frame()
			if !w.compactShowingDetail.Peek() {
				t.Fatal("expected Level 2 after tapping Audio")
			}
			tt.KeyPress(0, ui.KeyEscape)
			tt.Frame()
			if w.compactShowingDetail.Peek() {
				t.Fatal("expected Escape in Level 2 to return to Level 1")
			}
		})
	}
}

func TestResponsiveCompactSearchAndProgrammaticNavigation(t *testing.T) {
	w := newResponsiveTestWindow(t)
	tt := ui.NewTester(w.View(), 390, 844)
	defer tt.Close()
	tt.Frame()

	// Search works inline in compact Level 1.
	w.searchQuery.Set("tone mapping")
	tt.Frame()

	if !tt.HasText("Tone mapping") && !tt.HasText("Tone Mapping") {
		if _, ok := tt.Find("Settings Search Results Card"); !ok {
			t.Fatalf("expected inline search results card in compact mode, texts=%v", tt.Texts())
		}
	}
	assertNoHorizontalOverflow(t, tt, 390, "compact-search")

	// Tap first search result -> transitions directly to Level 2 detail view and clears query.
	results := w.Search("tone mapping")
	if len(results) == 0 {
		t.Fatal("expected search results for 'tone mapping'")
	}
	firstLabel := results[0].Title + " — " + results[0].PageTitle
	if err := tt.Click(firstLabel); err != nil {
		t.Fatalf("click compact search result %q: %v", firstLabel, err)
	}
	tt.Frame()

	if !w.compactShowingDetail.Peek() {
		t.Fatal("expected tapping search result in compact mode to enter Level 2 detail view")
	}
	if w.searchQuery.Peek() != "" {
		t.Errorf("expected searchQuery to be cleared after tapping result, got %q", w.searchQuery.Peek())
	}
	if _, ok := tt.Find("Back"); !ok {
		t.Fatal("expected Back button on Level 2 after tapping search result")
	}

	// Return to Level 1, then test programmatic SelectPage lands directly on Level 2.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	tt.Frame()
	if w.compactShowingDetail.Peek() {
		t.Fatal("expected Level 1 after Back")
	}

	w.SelectPage(PageSubtitles)
	tt.Frame()
	if !w.compactShowingDetail.Peek() {
		t.Fatal("expected programmatic SelectPage in compact mode to land directly on Level 2")
	}
	if got := w.selectedPage.Peek(); got != PageSubtitles {
		t.Fatalf("selectedPage = %q, want %q", got, PageSubtitles)
	}
	if _, ok := tt.Find("Back"); !ok {
		t.Fatal("expected Back button available after programmatic SelectPage")
	}
}

func TestResponsiveRepresentativePagesNoOverflow(t *testing.T) {
	pages := []string{
		PageGeneral,
		PageVideo,
		PageAudio,
		PageSubtitles,
		PagePlayback,
		PageLibrary,
		PageSync,
		PagePlugin,
		PageKeyBindings,
		PageStorage,
		PageAssociations,
		PageNetwork,
		PageAI,
		PageAdvanced,
	}

	for _, vp := range []struct {
		name string
		w, h float32
	}{
		{"390x844", 390, 844},
		{"375x812", 375, 812},
		{"360x800", 360, 800},
	} {
		t.Run(vp.name, func(t *testing.T) {
			w := newResponsiveTestWindow(t)
			tt := ui.NewTester(w.View(), vp.w, vp.h)
			defer tt.Close()

			for _, pid := range pages {
				w.SelectPage(pid)
				tt.Frame()

				if _, ok := tt.Find("Back"); !ok {
					t.Errorf("%s/%s: expected Back button on Level 2 detail view", vp.name, pid)
				}
				assertNoHorizontalOverflow(t, tt, vp.w, vp.name+"/"+pid)
			}

			// Verify all 3 Plugin tabs render cleanly with zero horizontal overflow in compact mode.
			w.SelectPage(PagePlugin)
			for tab := 0; tab < 3; tab++ {
				w.pluginState.activeTab.Set(tab)
				tt.Frame()
				assertNoHorizontalOverflow(t, tt, vp.w, vp.name+"/plugin-tab")
			}
		})
	}
}

func TestResponsiveDesktopDualPaneAndLiveResize(t *testing.T) {
	w := newResponsiveTestWindow(t)
	tt := ui.NewTester(w.View(), 940, 640)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Desktop (>= 680 DIP): dual-pane sidebar (236 DIP) + right content canvas side by side.
	if _, ok := tt.Find("Settings Compact Shell"); ok {
		t.Fatal("did not expect compact shell at desktop 940x640")
	}
	if _, ok := tt.Find("Back"); ok {
		t.Fatal("did not expect Back button at desktop 940x640")
	}

	catRect, ok := tt.Find("Settings Categories")
	if !ok {
		t.Fatal("missing left sidebar Settings Categories at desktop 940x640")
	}
	headerRect, ok := tt.Find("Settings Header")
	if !ok {
		t.Fatal("missing right pane Settings Header at desktop 940x640")
	}
	if catRect.W > settingsSidebarWidth+1 {
		t.Errorf("desktop sidebar width=%.1f, want <= %.0f", catRect.W, settingsSidebarWidth)
	}
	if headerRect.X < settingsSidebarWidth-1 {
		t.Errorf("desktop header X=%.1f, want >= %.0f (side by side with sidebar)", headerRect.X, settingsSidebarWidth)
	}
	if headerRect.W < 600 {
		t.Errorf("desktop content header width=%.1f, expected remaining right pane width", headerRect.W)
	}

	// Live resize from desktop (940x640) -> narrow phone (390x844) switches to compact stack.
	tt.Resize(390, 844)
	tt.Frame()
	if _, ok := tt.Find("Settings Compact Shell"); !ok {
		t.Fatal("expected Settings Compact Shell after resizing to 390x844")
	}

	// Tap a category while narrow, then resize back to desktop (940x640) -> restores dual-pane.
	if err := tt.Click("Playback"); err != nil {
		t.Fatalf("click Playback in compact mode: %v", err)
	}
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PagePlayback {
		t.Fatalf("selectedPage = %q, want %q", got, PagePlayback)
	}

	tt.Resize(940, 640)
	tt.Frame()
	if _, ok := tt.Find("Settings Compact Shell"); ok {
		t.Fatal("expected desktop dual-pane restored after resizing back to 940x640")
	}
	if _, ok := tt.Find("Back"); ok {
		t.Fatal("did not expect compact Back button after resizing back to 940x640")
	}
	headerAfter, ok := tt.Find("Settings Header")
	if !ok || headerAfter.X < settingsSidebarWidth-1 {
		t.Fatalf("expected desktop side-by-side header after resize back, got ok=%v rect=%+v", ok, headerAfter)
	}
}
