package welcome

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestNativeIOSTabSpecsAndRouteMapping(t *testing.T) {
	specs := nativeIOSTabSpecs()
	if len(specs) != 5 {
		t.Fatalf("nativeIOSTabSpecs len = %d, want 5", len(specs))
	}
	wantNavs := []string{
		NavHome,
		NavAllMedia,
		NavSources,
		NavMe,
		NavSettings,
	}
	titles := nativeIOSTabTitles()
	if len(titles) != 5 {
		t.Fatalf("nativeIOSTabTitles len = %d, want 5", len(titles))
	}
	for i, wantNav := range wantNavs {
		if specs[i].nav != wantNav {
			t.Errorf("tab[%d].nav = %q, want %q", i, specs[i].nav, wantNav)
		}
		if specs[i].symbol != "" {
			t.Errorf("tab[%d].symbol = %q, want empty (must use Kubai template PNG icons)", i, specs[i].symbol)
		}
		if titles[i] == "" {
			t.Errorf("nativeIOSTabTitles()[%d] is empty", i)
		}

		item := buildNativeIOSTabItem(specs[i], nil)
		if item.Title != "" {
			t.Errorf("tab[%d] TabItem.Title = %q, want empty so UIKit never shows root large-title nav bar", i, item.Title)
		}
		if item.Symbol != "" {
			t.Errorf("tab[%d] TabItem.Symbol = %q, want empty", i, item.Symbol)
		}
		if len(item.Icon) == 0 {
			t.Fatalf("tab[%d] (%s) TabItem.Icon is empty", i, wantNav)
		}
		img, err := png.Decode(bytes.NewReader(item.Icon))
		if err != nil {
			t.Fatalf("tab[%d] (%s) icon PNG decode failed: %v", i, wantNav, err)
		}
		b := img.Bounds()
		if b.Dx() != 72 || b.Dy() != 72 {
			t.Errorf("tab[%d] (%s) icon bounds = %dx%d, want 72x72", i, wantNav, b.Dx(), b.Dy())
		}
		var opaqueCount, aaCount int
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, a := img.At(x, y).RGBA()
				if a > 0 {
					if r != 0 || g != 0 || bl != 0 {
						t.Fatalf("tab[%d] (%s) pixel (%d,%d) expected black template RGB, got (%d,%d,%d,a=%d)", i, wantNav, x, y, r, g, bl, a)
					}
					if a == 0xffff {
						opaqueCount++
					} else {
						aaCount++
					}
				}
			}
		}
		if opaqueCount < 100 {
			t.Errorf("tab[%d] (%s) icon has too few opaque stroke pixels (%d)", i, wantNav, opaqueCount)
		}
		if aaCount < 40 {
			t.Errorf("tab[%d] (%s) icon has too few anti-aliased edge pixels (%d)", i, wantNav, aaCount)
		}
	}

	navCases := []struct {
		nav  string
		want int
	}{
		{"", nativeTabHome},
		{NavHome, nativeTabHome},
		{NavAbout, nativeTabHome},
		{PluginNavID("discover"), nativeTabHome},
		{NavAllMedia, nativeTabLibrary},
		{NavMovies, nativeTabLibrary},
		{NavSeries, nativeTabLibrary},
		{NavVideos, nativeTabLibrary},
		{NavSources, nativeTabSources},
		{SourceNavID("src-1"), nativeTabSources},
		{NavMe, nativeTabMe},
		{NavRecents, nativeTabMe},
		{NavFavorites, nativeTabMe},
		{NavDownloads, nativeTabMe},
		{NavSettings, nativeTabSettings},
	}
	for _, tc := range navCases {
		if got := nativeTabIndexForNav(tc.nav); got != tc.want {
			t.Errorf("nativeTabIndexForNav(%q) = %d, want %d", tc.nav, got, tc.want)
		}
	}
}

func TestUseNativeIOSTabsGating(t *testing.T) {
	w := New(WelcomeDeps{})
	// Desktop/Android default must be false so desktop & Android keep Go adaptive nav.
	w.goos = "darwin"
	if w.useNativeIOSTabs() {
		t.Fatal("expected useNativeIOSTabs() == false on darwin")
	}
	w.goos = "android"
	if w.useNativeIOSTabs() {
		t.Fatal("expected useNativeIOSTabs() == false on android")
	}
	w.goos = "ios"
	if !w.useNativeIOSTabs() {
		t.Fatal("expected useNativeIOSTabs() == true on ios")
	}
	// Big Screen TV mode disables native phone tabs.
	w.bigScreen.Set(true)
	if w.useNativeIOSTabs() {
		t.Fatal("expected useNativeIOSTabs() == false in Big Screen mode")
	}
}

func TestNativeIOSTabViewsHideGoChromeAndKeepEdgeToEdgeBleed(t *testing.T) {
	const tol float32 = 2.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.goos = "ios"

	// Test across phone (402x874), iPhone Duo cover (466x678), and unfolded landscape (951x669):
	// NONE of them should render Welcome Sidebar Rail or Welcome Bottom Nav because UIKit's
	// native UITabBarController owns the tab bar / vertical bar chrome.
	viewports := []struct {
		name string
		w, h float32
	}{
		{"iPhone_402x874", 402, 874},
		{"iPhoneDuoCover_466x678", 466, 678},
		{"iPhoneDuoUnfolded_951x669", 951, 669},
	}

	for _, vp := range viewports {
		t.Run(vp.name, func(t *testing.T) {
			w.SelectNav(NavAllMedia)
			w.nativeActiveTab.Set(nativeTabLibrary)

			tt := ui.NewTester(w.viewForNativeTab(nativeTabLibrary, NavAllMedia), vp.w, vp.h)
			t.Cleanup(tt.Close)
			// Simulate UIKit native top nav bar + status bar (103pt) and native UITabBar + Home Indicator (83pt).
			tt.SetInsets(103, 0, 83, 0)
			tt.Frame()
			tt.Frame()

			if _, hasRail := tt.Find("Welcome Sidebar Rail"); hasRail {
				t.Fatalf("%s: did not expect Go Welcome Sidebar Rail inside native iOS tab", vp.name)
			}
			if _, hasBottom := tt.Find("Welcome Bottom Nav"); hasBottom {
				t.Fatalf("%s: did not expect Go Welcome Bottom Nav inside native iOS tab", vp.name)
			}

			// Verify Light canvas bleeds cleanly behind UIKit's translucent top nav bar & bottom tab bar (zero black bars).
			// Sample the bottom gutter at x=6 (< CompactPagePadX=16) because scrolling poster cards now
			// intentionally bleed behind the floating Liquid Glass dock inside the content columns.
			img := tt.Image()
			topPx := img.RGBAAt(20, 12)
			bottomPx := img.RGBAAt(6, int(vp.h)-10)
			if topPx.R < 230 || topPx.G < 230 || topPx.B < 230 {
				t.Fatalf("%s: expected Light canvas behind top UIKit bar (y=12), got RGBA=%+v", vp.name, topPx)
			}
			if bottomPx.R < 230 || bottomPx.G < 230 || bottomPx.B < 230 {
				t.Fatalf("%s: expected Light canvas behind bottom UIKit tab bar (y=%d), got RGBA=%+v", vp.name, int(vp.h)-10, bottomPx)
			}
			if got := w.LastSystemBarStyle(); got != mygo.BarStyleDark {
				t.Errorf("%s: Light non-immersive Library SystemBarStyle = %q, want %q", vp.name, got, mygo.BarStyleDark)
			}

			// Primary Browse Stage and its clipping viewport must bleed behind UIKit's
			// floating Liquid Glass dock down to the physical bottom edge (vp.h).
			browseViewport := findUnclipped(t, tt, "Welcome Browse Stage Viewport")
			assertDIPNear(t, "native tab browseViewport.Y+H", browseViewport.Y+browseViewport.H, vp.h, tol)
			browseStage := findUnclipped(t, tt, "Welcome Browse Stage")
			assertDIPNear(t, "native tab browseStage.Y+H", browseStage.Y+browseStage.H, vp.h, tol)

			// Opening Detail on the active native tab spans full width AND full height
			// down to the physical bottom edge behind the floating Liquid Glass dock.
			w.OpenDetail("s-severance")
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			detailStage := findUnclipped(t, tt, "Welcome Detail Stage")
			assertDIPNear(t, "native tab detailStage.X", detailStage.X, 0, tol)
			assertDIPNear(t, "native tab detailStage.W", detailStage.W, vp.w, tol)
			assertDIPNear(t, "native tab detailStage.Y", detailStage.Y, 0, tol)
			assertDIPNear(t, "native tab detailStage.Y+H", detailStage.Y+detailStage.H, vp.h, tol)
			edgeSwipe := findUnclipped(t, tt, "Detail Edge Swipe Back")
			assertDIPNear(t, "native tab Detail Edge Swipe Back Y+H", edgeSwipe.Y+edgeSwipe.H, vp.h, tol)
			w.PopDetail()
			tt.Frame()

			// Minimized MiniPlayer floats cleanly above UIKit's native tab bar (no double BottomNavHeight offset).
			host := &stubPlayerRouteHost{
				snap: PlayerRouteSnapshot{Title: "Dune", Playing: true, Position: 45, Duration: 3600},
			}
			w.OpenPlayer(host)
			w.MinimizePlayer()
			tt.Frame()
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			miniBar := findUnclipped(t, tt, "Welcome MiniPlayer Bar")
			if vp.w < CompactBreakpoint {
				// Sits right above the 83 DIP UIKit tab bar inset (10 DIP gap, NOT 83+64+10!).
				assertDIPNear(t, "native tab MiniPlayer bottom", miniBar.Y+miniBar.H, vp.h-83-10, tol)
			}
			w.ClosePlayer()
			tt.Frame()

			assertReactiveClean(t, tt)
		})
	}
}

func TestMultiContextUIPosterSurvivesSiblingTabUnmount(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	w.goos = "ios"

	// Mount Tab 0 (Home) and Tab 1 (Library) simultaneously as UITabBarController does.
	tt0 := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 402, 874)
	tt1 := ui.NewTester(w.viewForNativeTab(nativeTabLibrary, NavAllMedia), 402, 874)
	tt0.Frame()
	tt1.Frame()

	// Unmount Tab 1: Tab 0's UI poster binding must remain active!
	tt1.Close()
	ran := false
	if !w.poster.postIfBound(func() { ran = true }) {
		t.Fatal("expected uiPoster to remain bound to Tab 0 after Tab 1 unmounted")
	}
	tt0.Frame()
	if !ran {
		t.Fatal("expected posted callback to execute on remaining mounted tab context")
	}
	tt0.Close()
}

func TestNativeDockScrollBottomInset(t *testing.T) {
	// 1. Inside native tab UI context: returns safe.Bottom when <= 120 (dock), 0 when > 120 (keyboard).
	var gotNative float32
	ttNative := ui.NewTester(func() {
		unreg := registerNativeTabContext(ui.Current())
		ui.OnCleanup(unreg)
		ui.Dynamic(func() {
			gotNative = nativeDockScrollBottomInset()
		})
	}, 402, 874)
	defer ttNative.Close()

	ttNative.SetInsets(59, 0, 84, 0)
	ttNative.Frame()
	if gotNative != 84 {
		t.Fatalf("nativeDockScrollBottomInset() inside native tab with safe.Bottom=84 = %.1f, want 84", gotNative)
	}

	ttNative.SetInsets(59, 0, 336, 0)
	ttNative.Frame()
	if gotNative != 0 {
		t.Fatalf("nativeDockScrollBottomInset() with keyboard safe.Bottom=336 = %.1f, want 0", gotNative)
	}

	// 2. Outside native tab UI context: always returns 0 even with non-zero safe.Bottom.
	var gotNonNative float32 = -1
	ttPlain := ui.NewTester(func() {
		ui.Dynamic(func() {
			gotNonNative = nativeDockScrollBottomInset()
		})
	}, 402, 874)
	defer ttPlain.Close()

	ttPlain.SetInsets(59, 0, 84, 0)
	ttPlain.Frame()
	if gotNonNative != 0 {
		t.Fatalf("nativeDockScrollBottomInset() outside native tab = %.1f, want 0", gotNonNative)
	}
}

func TestNativeIOSTabInTabPlayerRouteAndTabBarHidden(t *testing.T) {
	const tol float32 = 2.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.goos = "ios"
	w.nativeActiveTab.Set(nativeTabHome)

	// Simulate active iOS native tabs without creating a real UIKit window.
	var tabBarCalls []bool
	w.nativeTabs.mu.Lock()
	w.nativeTabs.setTabBarFn = func(hidden bool) {
		tabBarCalls = append(tabBarCalls, hidden)
	}
	w.nativeTabs.mu.Unlock()
	if !w.hasNativeTabs() {
		t.Fatal("expected hasNativeTabs() == true in simulated native tab setup")
	}

	tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 402, 874)
	t.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 83, 0)
	tt.Frame()
	tt.Frame()

	host := &stubPlayerRouteHost{
		snap: PlayerRouteSnapshot{Title: "Severance", Playing: true, Position: 12, Duration: 3000},
	}
	w.OpenPlayer(host)
	tt.Frame()
	tt.Advance(320 * time.Millisecond)
	tt.Frame()

	if len(tabBarCalls) != 1 || !tabBarCalls[0] {
		t.Fatalf("OpenPlayer SetTabBarHidden calls = %v, want [true]", tabBarCalls)
	}
	// Player Route renders directly inside the active native tab covering the full physical screen.
	playerRect := findUnclipped(t, tt, "Welcome Player Route")
	assertDIPNear(t, "in-tab playerRoute.X", playerRect.X, 0, tol)
	assertDIPNear(t, "in-tab playerRoute.Y", playerRect.Y, 0, tol)
	assertDIPNear(t, "in-tab playerRoute.W", playerRect.W, 402, tol)
	assertDIPNear(t, "in-tab playerRoute.H", playerRect.H, 874, tol)

	// Closing player restores UIKit's native tab bar and unmounts the in-tab overlay.
	w.ClosePlayer()
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	if len(tabBarCalls) != 2 || tabBarCalls[1] {
		t.Fatalf("ClosePlayer SetTabBarHidden calls = %v, want [true false]", tabBarCalls)
	}
	if _, stillOpen := tt.Find("Welcome Player Route"); stillOpen {
		t.Fatal("expected Welcome Player Route to unmount after ClosePlayer")
	}

	assertReactiveClean(t, tt)
}

func TestNativeIOSTabDuoLandscapeHeaderNoSafeRightDoubleCount(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.goos = "ios"
	w.nativeActiveTab.Set(nativeTabHome)

	// iPhone Duo unfolded landscape (951x669) with right-docked vertical Liquid Glass tab bar
	// reported in SafeArea.Right=88 and top-right camera cutout at X=855..891.
	tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 951, 669)
	t.Cleanup(tt.Close)
	tt.SetInsets(12, 88, 20, 0)
	tt.SetReserved(ui.Reserved{
		VerticalBar: ui.SideRight,
		Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
	})
	tt.Frame()
	tt.Frame()

	quickOpen := findUnclipped(t, tt, "Quick Open")
	// Content spans symmetrically with padX=24 on both left and right (no 88 DIP right blank zone
	// behind the translucent floating vertical dock): trailing button reaches 951 - 24 = 927.
	rightEdge := quickOpen.X + quickOpen.W
	if rightEdge < 920 || rightEdge > 932 {
		t.Fatalf("Duo landscape Quick Open right edge = %.1f, want ~927 (symmetric padX=24, zero right blank strip)", rightEdge)
	}

	assertReactiveClean(t, tt)
}

func TestNativeIOSDuoDetailIsFullBleedOnFirstFrame(t *testing.T) {
	cfg, _, _, _, _ := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
	w, lib, id := makeDetailPerfWindow(t, false, 8, 0, 0)
	w.deps.Config = cfg
	lib.cards = lib.cards[:1]
	lib.details[id].BackdropKey = ""
	lib.details[id].PosterKey = ""
	w.goos = "ios"
	w.SelectNav(NavAllMedia)
	w.nativeActiveTab.Set(nativeTabLibrary)
	defer w.Close()
	for _, size := range []ui.Size{{Width: 466, Height: 678}, {Width: 669, Height: 951}, {Width: 951, Height: 669}} {
		tt := ui.NewTester(w.viewForNativeTab(nativeTabLibrary, NavAllMedia), size.Width, size.Height)
		tt.SetInsets(54, 0, 34, 0)
		if size.Width > size.Height {
			tt.SetInsets(20, 84, 0, 0)
			tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
		}
		tt.Frame()

		if err := tt.Click(lib.details[id].Title); err != nil {
			tt.Close()
			t.Fatalf("Duo at %v: open the library poster: %v", size, err)
		}
		if got := w.detailID.Peek(); got != id || w.detailCoverTag.Peek() == "" {
			t.Errorf("Duo at %v: clicked poster opened %q with cover tag %q", size, got, w.detailCoverTag.Peek())
		}
		rect, ok := tt.Find("Welcome Detail Stage")
		if !ok || rect.X != 0 || rect.Y != 0 || rect.W != size.Width || rect.H != size.Height {
			t.Errorf("Duo at %v: first detail frame covers %v (found=%v)", size, rect, ok)
		}
		if _, ok := tt.Find("Detail Cover Hero Morph"); ok {
			t.Errorf("Duo at %v: first detail frame still morphs the poster", size)
		}
		if _, ok := tt.Find("Welcome Detail Backdrop Surface"); !ok {
			t.Errorf("Duo at %v: first detail frame is missing the full-screen backdrop", size)
		}
		pixel := tt.Image().RGBAAt(int(size.Width)-6, int(size.Height)-6)
		if pixel.R < 220 || pixel.G < 220 || pixel.B < 220 || pixel.A != 255 {
			t.Errorf("Duo at %v: first detail frame leaves a dark or transparent edge: %v", size, pixel)
		}
		w.PopDetail()
		tt.Frame()
		if _, ok := tt.Find("Welcome Browse Stage"); !ok {
			t.Errorf("Duo at %v: returning did not reveal the browse stage", size)
		}
		assertReactiveClean(t, tt)
		tt.Close()
	}
}

func TestNativeIOSTabDuoLandscapeFullBleedShelvesAndDetail(t *testing.T) {
	const (
		winW    float32 = 951
		winH    float32 = 669
		safeTop float32 = 12
		dockW   float32 = 84
		safeBot float32 = 21
		padX    float32 = 24
		tol     float32 = 2.0
	)

	t.Run("right_docked_home_shelves_and_detail", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		lib.details["s-severance"].Cast = []string{"Adam Scott", "Britt Lower", "Zach Cherry"}
		lib.details["s-severance"].Stills = []string{"still-1", "still-2"}
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		w.goos = "ios"
		w.nativeActiveTab.Set(nativeTabHome)

		tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), winW, winH)
		t.Cleanup(tt.Close)
		// iPhone Duo unfolded landscape (951x669) with right-docked vertical Liquid Glass dock (safe.Right=84)
		// and top-right camera cutout at X=855 -> occR = (951-855+8) - 84 = 20 (< padX=24).
		tt.SetInsets(safeTop, dockW, safeBot, 0)
		tt.SetReserved(ui.Reserved{
			VerticalBar: ui.SideRight,
			Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
		})
		tt.Frame()
		tt.Frame()

		// 1. Welcome Browse Stage Viewport bleeds full width [0..951] and full bottom [..669] with zero hard clip at 951-84=867.
		browseViewport := findUnclipped(t, tt, "Welcome Browse Stage Viewport")
		assertDIPNear(t, "browseViewport.X", browseViewport.X, 0, tol)
		assertDIPNear(t, "browseViewport.W", browseViewport.W, winW, tol)
		assertDIPNear(t, "browseViewport.Bottom", browseViewport.Y+browseViewport.H, winH, tol)

		// 2. Header trailing button aligns symmetrically at 951 - 24 = 927 (zero 84 DIP right blank strip).
		quickOpen := findUnclipped(t, tt, "Quick Open")
		assertDIPNear(t, "header Quick Open right", quickOpen.X+quickOpen.W, winW-padX, tol)

		// 3. Home horizontal shelves span full physical width [0..951] while cards start aligned at X=24.
		continueShelf := findUnclipped(t, tt, "Continue Watching Row")
		assertDIPNear(t, "Continue Watching Row.X", continueShelf.X, 0, tol)
		assertDIPNear(t, "Continue Watching Row.W", continueShelf.W, winW, tol)
		firstContinue := findButtonUnclipped(t, tt, "Continue Severance")
		assertDIPNear(t, "Continue Severance.X", firstContinue.X, padX, tol)

		recentShelf := findUnclipped(t, tt, "Recently Added Row")
		assertDIPNear(t, "Recently Added Row.X", recentShelf.X, 0, tol)
		assertDIPNear(t, "Recently Added Row.W", recentShelf.W, winW, tol)

		// 4. Open Detail: stage & floating header bleed full width [0..951]; Detail shelves bleed full width with zero clip at 867!
		w.OpenDetail("s-severance")
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		tt.Frame()

		detailStage := findUnclipped(t, tt, "Welcome Detail Stage")
		assertDIPNear(t, "detailStage.X", detailStage.X, 0, tol)
		assertDIPNear(t, "detailStage.W", detailStage.W, winW, tol)
		assertDIPNear(t, "detailStage.Bottom", detailStage.Y+detailStage.H, winH, tol)

		detailFloatHdr := findUnclipped(t, tt, "Detail Floating Header")
		assertDIPNear(t, "detailFloatHdr.X", detailFloatHdr.X, 0, tol)
		assertDIPNear(t, "detailFloatHdr.W", detailFloatHdr.W, winW, tol)

		backBtn := findButtonUnclipped(t, tt, "Back")
		assertDIPNear(t, "Detail Back.X", backBtn.X, padX, tol)

		detailTitle := findUnclipped(t, tt, "Detail Hero Title")
		assertDIPNear(t, "Detail Hero Title.X", detailTitle.X, padX, tol)

		epShelf := findUnclipped(t, tt, "Detail Episodes Row")
		assertDIPNear(t, "Detail Episodes Row.X", epShelf.X, 0, tol)
		assertDIPNear(t, "Detail Episodes Row.W", epShelf.W, winW, tol)

		castShelf := findUnclipped(t, tt, "Detail Cast Row")
		assertDIPNear(t, "Detail Cast Row.X", castShelf.X, 0, tol)
		assertDIPNear(t, "Detail Cast Row.W", castShelf.W, winW, tol)

		stillsShelf := findUnclipped(t, tt, "Detail Stills Row")
		assertDIPNear(t, "Detail Stills Row.X", stillsShelf.X, 0, tol)
		assertDIPNear(t, "Detail Stills Row.W", stillsShelf.W, winW, tol)

		// 5. Left-docked vertical dock (safe.Left=84): Back button and hero title stay symmetrically at padX = 24 while shelves stay full [0..951]!
		tt.SetInsets(safeTop, 0, safeBot, dockW)
		tt.SetReserved(ui.Reserved{VerticalBar: ui.SideLeft})
		tt.Frame()
		tt.Frame()

		backLeft := findButtonUnclipped(t, tt, "Back")
		assertDIPNear(t, "left-docked Detail Back.X", backLeft.X, padX, tol)
		titleLeft := findUnclipped(t, tt, "Detail Hero Title")
		assertDIPNear(t, "left-docked Detail Hero Title.X", titleLeft.X, padX, tol)
		epShelfLeft := findUnclipped(t, tt, "Detail Episodes Row")
		assertDIPNear(t, "left-docked Detail Episodes Row.X", epShelfLeft.X, 0, tol)
		assertDIPNear(t, "left-docked Detail Episodes Row.W", epShelfLeft.W, winW, tol)

		assertReactiveClean(t, tt)
	})

	t.Run("home_rankings_full_bleed_under_vertical_dock", func(t *testing.T) {
		src := rankingSource("A")
		f := &fixtureCatalog{
			stubLibrary:      &stubLibrary{details: map[string]*MediaDetail{}},
			sources:          []CatalogSource{src},
			requests:         make(chan catalogCall, 32),
			detailsRequested: make(chan catalogDetailCall, 32),
		}
		w := New(WelcomeDeps{Library: f})
		w.goos = "ios"
		w.nativeActiveTab.Set(nativeTabHome)

		tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), winW, winH)
		t.Cleanup(tt.Close)
		t.Cleanup(w.Close)
		tt.SetInsets(safeTop, dockW, safeBot, 0)
		tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
		tt.Frame()
		tt.Frame()

		for range 2 {
			req := nextCatalogCall(t, f.requests)
			req.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:" + req.req.Category, SourceID: "A", Title: "Chart Title"}}}
		}
		waitUntilWelcome(t, tt, func() bool {
			_, ok := tt.Find("Home Rankings @catalog/A:rank")
			return ok
		}, "home rankings shelf visible")

		rankingsShelf := findUnclipped(t, tt, "Home Rankings @catalog/A:rank")
		assertDIPNear(t, "Home Rankings shelf.X", rankingsShelf.X, 0, tol)
		assertDIPNear(t, "Home Rankings shelf.W", rankingsShelf.W, winW, tol)

		firstCard := findUnclipped(t, tt, "Home Ranking @catalog/A:rank")
		assertDIPNear(t, "Home Ranking firstCard.X", firstCard.X, padX, tol)

		assertReactiveClean(t, tt)
	})

	t.Run("library_grid_clears_vertical_dock_while_viewport_bleeds", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		w.goos = "ios"
		w.SelectNav(NavAllMedia)
		w.nativeActiveTab.Set(nativeTabLibrary)

		tt := ui.NewTester(w.viewForNativeTab(nativeTabLibrary, NavAllMedia), winW, winH)
		t.Cleanup(tt.Close)
		tt.SetInsets(safeTop, dockW, safeBot, 0)
		tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
		tt.Frame()
		tt.Frame()

		browseViewport := findUnclipped(t, tt, "Welcome Browse Stage Viewport")
		assertDIPNear(t, "library browseViewport.W", browseViewport.W, winW, tol)

		posterGrid := findUnclipped(t, tt, "Poster Wall Grid")
		assertDIPNear(t, "library posterGrid.X", posterGrid.X, padX, tol)
		assertDIPNear(t, "library posterGrid.Right", posterGrid.X+posterGrid.W, winW-padX, tol)

		assertReactiveClean(t, tt)
	})
}

func TestNativeIOSTabsHomeSearchSwitchesToLibraryTab(t *testing.T) {
	const vpW, vpH, tol float32 = 402, 874, 2.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.goos = "ios"

	var selectedTabs []int
	w.nativeTabs.mu.Lock()
	w.nativeTabs.activeIdx = nativeTabHome
	w.nativeTabs.selectTabFn = func(idx int) {
		selectedTabs = append(selectedTabs, idx)
	}
	w.nativeTabs.mu.Unlock()
	w.nativeActiveTab.Set(nativeTabHome)

	ttHome := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), vpW, vpH)
	t.Cleanup(ttHome.Close)
	ttLib := ui.NewTester(w.viewForNativeTab(nativeTabLibrary, NavAllMedia), vpW, vpH)
	t.Cleanup(ttLib.Close)
	ttHome.Frame()
	ttHome.Frame()
	ttLib.Frame()
	ttLib.Frame()

	if err := ttHome.Click("Search Welcome"); err != nil {
		t.Fatalf("tap Home search on native tab: %v", err)
	}
	ttHome.Frame()
	ttHome.Type("Dune")
	ttHome.Frame()
	if err := ttHome.Click("Search"); err != nil {
		t.Fatalf("submit Home search on native tab: %v", err)
	}
	ttHome.Frame()
	ttHome.Frame()
	ttLib.Frame()
	ttLib.Frame()

	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav after native Home search = %q, want %q", got, NavAllMedia)
	}
	if got := w.nativeActiveTab.Peek(); got != nativeTabLibrary {
		t.Fatalf("nativeActiveTab after native Home search = %d, want %d", got, nativeTabLibrary)
	}
	if len(selectedTabs) == 0 || selectedTabs[len(selectedTabs)-1] != nativeTabLibrary {
		t.Fatalf("expected native tab selection switched to Library (%d), got %v", nativeTabLibrary, selectedTabs)
	}
	if _, dup := ttHome.Find("Library Search Bar"); dup {
		t.Fatal("Home native tab must not render a duplicate Library Search Bar after jumping to Library")
	}
	if !ttLib.HasText("Dune: Part Two") {
		t.Fatal("expected Library native tab to display Dune: Part Two search result")
	}

	// Compact Library header places Search, Sort, and Add Source on one unified row.
	libSearch := findUnclipped(t, ttLib, "Library Search Bar")
	libSort := findUnclipped(t, ttLib, "Sort Library")
	libAdd := findButtonUnclipped(t, ttLib, "Add Source")
	assertWithinViewportX(t, "native Library Search Bar", libSearch, vpW)
	assertWithinViewportX(t, "native Library Sort", libSort, vpW)
	assertWithinViewportX(t, "native Library Add Source", libAdd, vpW)
	assertDIPNear(t, "native Library Sort.Y == Search.Y", libSort.Y, libSearch.Y, tol)
	assertDIPNear(t, "native Library Add.Y == Search.Y", libAdd.Y, libSearch.Y, tol)

	assertReactiveClean(t, ttHome)
	assertReactiveClean(t, ttLib)
}
