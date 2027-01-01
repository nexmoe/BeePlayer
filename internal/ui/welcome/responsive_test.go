package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func assertWithinViewportX(t *testing.T, label string, r ui.Rect, viewportW float32) {
	t.Helper()
	const tol float32 = 1.5
	if r.W <= 0 {
		t.Errorf("%s has non-positive width %.1f", label, r.W)
		return
	}
	if r.X < -tol {
		t.Errorf("%s overflows left viewport edge: X=%.1f (viewportW=%.1f)", label, r.X, viewportW)
	}
	if r.X+r.W > viewportW+tol {
		t.Errorf("%s overflows right viewport edge: X=%.1f W=%.1f right=%.1f > viewportW=%.1f",
			label, r.X, r.W, r.X+r.W, viewportW)
	}
}

func TestWelcomeResponsiveMinWindowAndBreakpoints(t *testing.T) {
	if MinWindowWidth != 360 {
		t.Fatalf("MinWindowWidth = %d, want 360", MinWindowWidth)
	}
	if DefaultWindowWidth != 1080 || DefaultWindowHeight != 720 {
		t.Fatalf("default window size = %dx%d, want 1080x720", DefaultWindowWidth, DefaultWindowHeight)
	}

	cases := []struct {
		width float32
		want  welcomeLayoutMode
	}{
		{0, layoutWide},
		{360, layoutCompact},
		{375, layoutCompact},
		{390, layoutCompact},
		{679, layoutCompact},
		{680, layoutMedium},
		{760, layoutMedium},
		{959, layoutMedium},
		{960, layoutWide},
		{1080, layoutWide},
	}
	for _, tc := range cases {
		if got := layoutModeForWidth(tc.width); got != tc.want {
			t.Errorf("layoutModeForWidth(%.0f) = %v, want %v", tc.width, got, tc.want)
		}
	}
}

func TestWelcomeResponsiveDesktopVsPhoneChromeAndSafeArea(t *testing.T) {
	const tol float32 = 1.5
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	// 1. Desktop (1080x720): left 80 DIP sidebar rail is rendered; bottom nav bar is absent.
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	railRect, hasRail := tt.Find("Welcome Sidebar Rail")
	if !hasRail {
		t.Fatal("expected Welcome Sidebar Rail at 1080x720")
	}
	assertDIPNear(t, "desktop rail.W", railRect.W, SidebarRailWidth, tol)
	if _, hasBottom := tt.Find("Welcome Bottom Nav"); hasBottom {
		t.Fatal("did not expect Welcome Bottom Nav at 1080x720")
	}

	// 2. Resize to phone (390x844): bottom nav bar replaces left sidebar rail.
	tt.Resize(390, 844)
	tt.Frame()
	tt.Frame()

	if _, hasRail := tt.Find("Welcome Sidebar Rail"); hasRail {
		t.Fatal("did not expect Welcome Sidebar Rail at 390x844")
	}
	bottomRect, hasBottom := tt.Find("Welcome Bottom Nav")
	if !hasBottom {
		t.Fatal("expected Welcome Bottom Nav at 390x844")
	}
	assertDIPNear(t, "phone bottomNav.X", bottomRect.X, 0, tol)
	assertDIPNear(t, "phone bottomNav.W", bottomRect.W, 390, tol)
	assertDIPNear(t, "phone bottomNav.Bottom", bottomRect.Y+bottomRect.H, 844, tol)

	// 3. Bottom SafeArea inset shifts bottom nav above the home indicator without double-padding.
	tt.SetInsets(0, 0, 34, 0)
	tt.Frame()
	bottomSafe, hasBottomSafe := tt.Find("Welcome Bottom Nav")
	if !hasBottomSafe {
		t.Fatal("expected Welcome Bottom Nav with safe area inset")
	}
	assertDIPNear(t, "phone bottomNav.H with safe area", bottomSafe.H, BottomNavHeight, tol)
	if bottomSafe.Y+bottomSafe.H > 844-34+tol {
		t.Errorf("expected bottom nav to clear 34 DIP bottom safe area (max Y %.1f), got %.1f", float32(844-34), bottomSafe.Y+bottomSafe.H)
	}

	// 3b. iPhone Duo iOS 27.1+ Reserved.VerticalBar == SideRight moves the 80 DIP Cinema rail to the right edge.
	tt.SetInsets(0, 0, 0, 0)
	tt.Resize(669, 951)
	tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	tt.Frame()
	tt.Frame()
	rightRail, hasRightRail := tt.Find("Welcome Sidebar Rail")
	if !hasRightRail {
		t.Fatal("expected Welcome Sidebar Rail when iPhone Duo reports VerticalBar == SideRight")
	}
	assertDIPNear(t, "iPhone Duo right rail X", rightRail.X, 669-SidebarRailWidth, tol)
	tt.SetReserved(ui.Reserved{})

	// 4. Resize back to desktop (1080x720): sidebar rail returns and bottom nav disappears.
	tt.SetInsets(0, 0, 0, 0)
	tt.Resize(1080, 720)
	tt.Frame()
	tt.Frame()

	railBack, hasRailBack := tt.Find("Welcome Sidebar Rail")
	if !hasRailBack {
		t.Fatal("expected Welcome Sidebar Rail restored after resizing back to 1080x720")
	}
	assertDIPNear(t, "restored rail.W", railBack.W, SidebarRailWidth, tol)
	if _, hasBottomBack := tt.Find("Welcome Bottom Nav"); hasBottomBack {
		t.Fatal("did not expect Welcome Bottom Nav after resizing back to 1080x720")
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeResponsivePhoneNavigationAndViews(t *testing.T) {
	viewports := []struct {
		name            string
		w, h, pageInset float32
	}{
		{"iPhone_390x844", 390, 844, 20},
		{"iPhone_375x812", 375, 812, 16},
	}

	for _, vp := range viewports {
		t.Run(vp.name, func(t *testing.T) {
			const tol float32 = 1.5
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			var settingsCalls int

			w := New(WelcomeDeps{
				Config:    cfg,
				History:   hist,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
				Actions: WelcomeActions{
					OpenSettingsWindow: func(string) { settingsCalls++ },
				},
			})

			tt := ui.NewTester(w.View(), vp.w, vp.h)
			t.Cleanup(tt.Close)
			tt.Frame()
			tt.Frame()

			// Bottom nav bar replaces left sidebar rail
			if _, hasRail := tt.Find("Welcome Sidebar Rail"); hasRail {
				t.Fatal("left sidebar rail should not render in compact mode")
			}
			bottomNav, ok := tt.Find("Welcome Bottom Nav")
			if !ok {
				t.Fatal("expected Welcome Bottom Nav in compact mode")
			}
			assertWithinViewportX(t, "Welcome Bottom Nav", bottomNav, vp.w)

			// Verify all 5 bottom nav buttons fit inside viewport width
			for _, btnName := range []string{"Home", "Library", "Sources", "Me", "Settings"} {
				r := findButtonUnclipped(t, tt, btnName)
				assertWithinViewportX(t, "bottomNav."+btnName, r, vp.w)
				if r.Y < bottomNav.Y-tol {
					t.Errorf("expected %q inside bottom nav (Y >= %.1f), got Y=%.1f", btnName, bottomNav.Y, r.Y)
				}
			}

			// Home view checks: hero spotlight full width (X=0), header lettering, search & active continue card within bounds
			headerRect := findUnclipped(t, tt, "Welcome Header")
			assertWithinViewportX(t, "Home Welcome Header", headerRect, vp.w)

			letterRect := findUnclipped(t, tt, "BeePlayer Brand Lettering")
			assertDIPNear(t, "Home Lettering.X", letterRect.X, vp.pageInset, tol)
			assertDIPNear(t, "Home Lettering.H", letterRect.H, 20, tol)
			assertWithinViewportX(t, "Home Lettering", letterRect, vp.w)

			searchRect := findUnclipped(t, tt, "Search Welcome")
			assertWithinViewportX(t, "Home Search Welcome", searchRect, vp.w)
			if searchRect.X < letterRect.X+letterRect.W {
				t.Errorf("expected Home Search Welcome (X=%.1f) to the right of Home Lettering (Right=%.1f)", searchRect.X, letterRect.X+letterRect.W)
			}

			heroRect := findUnclipped(t, tt, "Home Hero Spotlight")
			assertDIPNear(t, "Home Hero Spotlight.X", heroRect.X, 0, tol)
			assertDIPNear(t, "Home Hero Spotlight.W", heroRect.W, vp.w, tol)

			activeContinue := findButtonUnclipped(t, tt, "Continue Severance")
			assertDIPNear(t, "Home Active Continue Card.X", activeContinue.X, vp.pageInset, tol)
			assertWithinViewportX(t, "Home Active Continue Card", activeContinue, vp.w)
			homePosterThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
			assertDIPNear(t, "Home Continue Card.H == Poster Thumb.H", activeContinue.H, homePosterThumb.H, tol)

			// Tap Library in bottom nav
			if err := tt.Click("Library"); err != nil {
				t.Fatalf("click bottom nav Library: %v", err)
			}
			tt.Frame()
			tt.Frame()
			if got := w.selectedNav.Peek(); got != NavAllMedia {
				t.Fatalf("selectedNav after Library tap = %q, want %q", got, NavAllMedia)
			}

			libHeader := findUnclipped(t, tt, "Welcome Header")
			assertWithinViewportX(t, "Library Welcome Header", libHeader, vp.w)

			posterGrid := findUnclipped(t, tt, "Poster Wall Grid")
			assertDIPNear(t, "Library Poster Grid.X", posterGrid.X, vp.pageInset, tol)
			assertWithinViewportX(t, "Library Poster Grid", posterGrid, vp.w)

			// Verify 2-column layout on phone (375–390 DIP): first two posters sit side-by-side on the same row
			p1 := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
			p2 := findUnclipped(t, tt, "Poster Thumb Severance")
			assertWithinViewportX(t, "Poster 1", p1, vp.w)
			assertWithinViewportX(t, "Poster 2", p2, vp.w)
			assertDIPNear(t, "2-col poster row Y parity", p1.Y, p2.Y, 2.0)
			if p2.X <= p1.X+p1.W {
				t.Errorf("expected 2nd poster (X=%.1f) to the right of 1st poster (Right=%.1f)", p2.X, p1.X+p1.W)
			}

			// Tap Sources in bottom nav
			if err := tt.Click("Sources"); err != nil {
				t.Fatalf("click bottom nav Sources: %v", err)
			}
			tt.Frame()
			tt.Frame()
			if got := w.selectedNav.Peek(); got != NavSources {
				t.Fatalf("selectedNav after Sources tap = %q, want %q", got, NavSources)
			}
			srcGrid := findUnclipped(t, tt, "Sources Connected Grid")
			assertWithinViewportX(t, "Sources Connected Grid", srcGrid, vp.w)
			srcRow := findUnclipped(t, tt, "Source Row src-r2")
			assertWithinViewportX(t, "Source Row src-r2", srcRow, vp.w)

			// Open Source Browser on phone
			w.OpenSource("src-r2")
			tt.Frame()
			tt.Frame()
			browserCard := findUnclipped(t, tt, "Browser Entries Card")
			assertWithinViewportX(t, "Browser Entries Card", browserCard, vp.w)

			// Tap Me in bottom nav and switch to Downloads tab
			if err := tt.Click("Me"); err != nil {
				t.Fatalf("click bottom nav Me: %v", err)
			}
			tt.Frame()
			tt.Frame()
			if got := w.selectedNav.Peek(); got != NavMe {
				t.Fatalf("selectedNav after Me tap = %q, want %q", got, NavMe)
			}
			if err := tt.Click("Downloads"); err != nil {
				t.Fatalf("click Me Downloads tab: %v", err)
			}
			tt.Frame()
			tt.Frame()
			dlGrid := findUnclipped(t, tt, "Downloads Active Grid")
			assertWithinViewportX(t, "Downloads Active Grid", dlGrid, vp.w)

			// Tap Settings in bottom nav
			if err := tt.Click("Settings"); err != nil {
				t.Fatalf("click bottom nav Settings: %v", err)
			}
			tt.Frame()
			if settingsCalls != 1 {
				t.Fatalf("settingsCalls = %d, want 1", settingsCalls)
			}

			// About is now a subpage of Settings rather than a compact header button.
			if _, hasAbout := tt.Find("About"); hasAbout {
				t.Fatalf("did not expect standalone compact header About button")
			}

			// Open Series Detail View on phone: starts at X=0 (not SidebarRailWidth), sits above bottom nav
			w.SelectNav(NavAllMedia)
			tt.Frame()
			w.OpenDetail("s-severance")
			tt.Frame()
			tt.Advance(600 * time.Millisecond)
			tt.Frame()

			detailStage := findUnclipped(t, tt, "Welcome Detail Stage")
			assertDIPNear(t, "Detail Stage.X", detailStage.X, 0, tol)
			assertDIPNear(t, "Detail Stage.W", detailStage.W, vp.w, tol)
			if detailStage.Y+detailStage.H > bottomNav.Y+tol {
				t.Errorf("expected Detail Stage bottom (%.1f) <= Bottom Nav top (%.1f)",
					detailStage.Y+detailStage.H, bottomNav.Y)
			}

			detailFloatHdr := findUnclipped(t, tt, "Detail Floating Header")
			assertDIPNear(t, "Detail Floating Header.X", detailFloatHdr.X, 0, tol)
			assertWithinViewportX(t, "Detail Floating Header", detailFloatHdr, vp.w)

			detailTitle := findUnclipped(t, tt, "Detail Hero Title")
			assertWithinViewportX(t, "Detail Hero Title", detailTitle, vp.w)

			detailActions := findUnclipped(t, tt, "Detail Hero Actions")
			assertWithinViewportX(t, "Detail Hero Actions", detailActions, vp.w)

			epThumb := findUnclipped(t, tt, "Episode Thumb S01E01")
			assertWithinViewportX(t, "Episode Thumb S01E01", epThumb, vp.w)
			if epThumb.W < 200 {
				t.Errorf("expected legible Episode Thumb width >= 200 on phone, got %.1f", epThumb.W)
			}

			// Modals adapt into edge-to-edge bottom drawers on compact phone viewports.
			w.openAddSourceModalForKind(SourceLocal)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			sourceSheet := findUnclipped(t, tt, "Add Source Sheet")
			if sourceSheet.W > vp.w+tol {
				t.Errorf("Add Source Sheet width %.1f exceeds viewport %.1f", sourceSheet.W, vp.w)
			}
			if sourceSheet.Y+sourceSheet.H < vp.h-2 {
				t.Errorf("expected Add Source Sheet bottom drawer anchored to viewport bottom %.1f, got bottom %.1f", vp.h, sourceSheet.Y+sourceSheet.H)
			}
			assertWithinViewportX(t, "Add Source Sheet", sourceSheet, vp.w)
			w.closeSourceModal()
			tt.Frame()

			w.openRematchDialog(nil, "s-severance", "Severance")
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			rematchSheet := findUnclipped(t, tt, "Rematch Dialog")
			if rematchSheet.W > vp.w+tol {
				t.Errorf("Rematch Dialog width %.1f exceeds viewport %.1f", rematchSheet.W, vp.w)
			}
			if rematchSheet.Y+rematchSheet.H < vp.h-2 {
				t.Errorf("expected Rematch Dialog bottom drawer anchored to viewport bottom %.1f, got bottom %.1f", vp.h, rematchSheet.Y+rematchSheet.H)
			}
			assertWithinViewportX(t, "Rematch Dialog", rematchSheet, vp.w)
			w.closeRematchDialog()
			tt.Frame()

			assertReactiveClean(t, tt)
		})
	}
}

func TestWelcomeResponsivePureLocalAndEmptyOnboardingPhone(t *testing.T) {
	const vpW, vpH float32 = 375, 812

	t.Run("quick_open_card_stacks_cleanly", func(t *testing.T) {
		cfg, hist, _, _, _ := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: hist})
		tt := ui.NewTester(w.View(), vpW, vpH)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		quickCard := findUnclipped(t, tt, "Quick Open Card")
		assertWithinViewportX(t, "Quick Open Card", quickCard, vpW)
		assertDIPNear(t, "Quick Open Card.X", quickCard.X, CompactPagePadX, 1.5)
		assertReactiveClean(t, tt)
	})

	t.Run("empty_onboarding_fits_360px", func(t *testing.T) {
		cfg, _, _, _, _ := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg})
		tt := ui.NewTester(w.View(), 360, 640)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		onb := findUnclipped(t, tt, "Empty Home Onboarding")
		assertWithinViewportX(t, "Empty Home Onboarding", onb, 360)
		assertReactiveClean(t, tt)
	})
}

func TestReservedTopOcclusionVerticalOverlapCheck(t *testing.T) {
	res := ui.Reserved{
		Occlusions: []ui.Rect{
			{X: 520, Y: 0, W: 140, H: 46}, // iPhone Duo top-right cutout (Y=0..46)
		},
	}

	// Header sits below SafeArea.Top (52 DIP) + topPad (10 DIP) = 62 DIP >= 46-2 -> zero extra inset!
	leftBelow, rightBelow := reservedTopOcclusionInsetsForRegion(res, 669, 0, 0, 62)
	if leftBelow != 0 || rightBelow != 0 {
		t.Fatalf("expected (0, 0) when header starts below occlusion (contentTopY=62 >= 44), got (%.1f, %.1f)", leftBelow, rightBelow)
	}

	// Boundary check: contentTopY == occ.Y + occ.H - 2 (44) -> zero extra inset.
	leftEdge, rightEdge := reservedTopOcclusionInsetsForRegion(res, 669, 0, 0, 44)
	if leftEdge != 0 || rightEdge != 0 {
		t.Fatalf("expected (0, 0) at boundary contentTopY=44, got (%.1f, %.1f)", leftEdge, rightEdge)
	}

	// Full-bleed header at contentTopY=0 (or overlapping at contentTopY=20 < 44) MUST dodge the cutout.
	leftOverlap, rightOverlap := reservedTopOcclusionInsetsForRegion(res, 669, 0, 0, 0)
	wantRight := float32(669 - 520 + 8)
	if leftOverlap != 0 || rightOverlap != wantRight {
		t.Fatalf("expected (0, %.1f) when full-bleed header overlaps top-right cutout, got (%.1f, %.1f)", wantRight, leftOverlap, rightOverlap)
	}

	// Leading (top-left) overlapping cutout also dodged on left only.
	resLeft := ui.Reserved{
		Occlusions: []ui.Rect{{X: 16, Y: 10, W: 36, H: 36}},
	}
	leftLead, rightLead := reservedTopOcclusionInsetsForRegion(resLeft, 951, 0, 0, 28)
	if leftLead != 60 || rightLead != 0 {
		t.Fatalf("expected (60, 0) when header overlaps top-left cutout, got (%.1f, %.1f)", leftLead, rightLead)
	}

	// Occlusions sitting on a floating vertical-dock edge are skipped so headers never leave a giant blank strip.
	duoRightDockRes := ui.Reserved{
		VerticalBar: ui.SideRight,
		Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
	}
	if l, r := reservedTopOcclusionInsetsForRegion(duoRightDockRes, 951, 0, 0, 20); l != 0 || r != 0 {
		t.Fatalf("expected (0, 0) when occlusion sits on SideRight floating dock edge, got (%.1f, %.1f)", l, r)
	}
	duoLeftDockRes := ui.Reserved{
		VerticalBar: ui.SideLeft,
		Occlusions:  []ui.Rect{{X: 64, Y: 20, W: 36, H: 36}},
	}
	if l, r := reservedTopOcclusionInsetsForRegion(duoLeftDockRes, 951, 0, 0, 20); l != 0 || r != 0 {
		t.Fatalf("expected (0, 0) when occlusion sits on SideLeft floating dock edge, got (%.1f, %.1f)", l, r)
	}

	// Inside iOS native tab UI context, reservedTopOcclusionInsets returns (0, 0) so search bars
	// and action buttons span cleanly with symmetric padX across iPhone Duo.
	var gotL, gotR float32
	tt := ui.NewTester(func() {
		unreg := registerNativeTabContext(ui.Current())
		ui.OnCleanup(unreg)
		ui.Dynamic(func() {
			gotL, gotR = reservedTopOcclusionInsets(viewportWidth(), viewportSafeArea().Top+20)
		})
	}, 951, 669)
	defer tt.Close()

	tt.SetInsets(12, 88, 20, 0)
	tt.SetReserved(ui.Reserved{
		VerticalBar: ui.SideRight,
		Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
	})
	tt.Frame()
	if gotL != 0 || gotR != 0 {
		t.Fatalf("expected (0, 0) inside native tab context on 951x669 right dock, got (%.1f, %.1f)", gotL, gotR)
	}

	tt.SetInsets(12, 0, 20, 88)
	tt.SetReserved(ui.Reserved{
		VerticalBar: ui.SideLeft,
		Occlusions:  []ui.Rect{{X: 64, Y: 20, W: 36, H: 36}},
	})
	tt.Frame()
	if gotL != 0 || gotR != 0 {
		t.Fatalf("expected (0, 0) inside native tab context on 951x669 left dock, got (%.1f, %.1f)", gotL, gotR)
	}
}

func TestMobileHomeAndDetailGenerousTopBreathingRoom(t *testing.T) {
	cases := []struct {
		name              string
		w, h              float32
		safeTop           float32
		res               ui.Reserved
		minHeroTopPad     float32
		maxHeroTopPad     float32
		minDetailTopPad   float32
		maxDetailTopPad   float32
		minHeaderClearGap float32
	}{
		{
			name:              "iPhone17_Portrait_402x874",
			w:                 402,
			h:                 874,
			safeTop:           59,
			minHeroTopPad:     168,
			maxHeroTopPad:     216,
			minDetailTopPad:   164,
			maxDetailTopPad:   208,
			minHeaderClearGap: 100,
		},
		{
			name:              "DuoCover_466x678",
			w:                 466,
			h:                 678,
			safeTop:           52,
			minHeroTopPad:     124,
			maxHeroTopPad:     144,
			minDetailTopPad:   124,
			maxDetailTopPad:   144,
			minHeaderClearGap: 64,
		},
		{
			name:              "DuoUnfoldedPortrait_669x951",
			w:                 669,
			h:                 951,
			safeTop:           52,
			minHeroTopPad:     180,
			maxHeroTopPad:     224,
			minDetailTopPad:   176,
			maxDetailTopPad:   216,
			minHeaderClearGap: 100,
		},
		{
			name:              "DuoUnfoldedLandscape_951x669",
			w:                 951,
			h:                 669,
			safeTop:           24,
			res:               ui.Reserved{VerticalBar: ui.SideRight},
			minHeroTopPad:     128,
			maxHeroTopPad:     148,
			minDetailTopPad:   124,
			maxDetailTopPad:   144,
			minHeaderClearGap: 56,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			w := New(WelcomeDeps{
				Config:    cfg,
				History:   hist,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
			})
			w.goos = "ios"

			tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), tc.w, tc.h)
			t.Cleanup(tt.Close)
			tt.SetInsets(tc.safeTop, 0, 34, 0)
			tt.SetReserved(tc.res)
			tt.Frame()
			tt.Frame()

			// 1. Home Continue Hero Spotlight: generous top whitespace above hero title and below search header.
			searchRect := findUnclipped(t, tt, "Search Welcome")
			editorialBox := findUnclipped(t, tt, "Spotlight Editorial Box")
			homeTopPad := editorialBox.Y - tc.safeTop
			if homeTopPad < tc.minHeroTopPad || homeTopPad > tc.maxHeroTopPad {
				t.Errorf("%s: Continue Hero topPad=%.1f DIP (editorialY=%.1f, safeTop=%.1f), want [%.0f..%.0f]",
					tc.name, homeTopPad, editorialBox.Y, tc.safeTop, tc.minHeroTopPad, tc.maxHeroTopPad)
			}
			if gap := editorialBox.Y - (searchRect.Y + searchRect.H); gap < tc.minHeaderClearGap {
				t.Errorf("%s: Home hero title gap below search bar = %.1f DIP, want >= %.1f DIP",
					tc.name, gap, tc.minHeaderClearGap)
			}

			// 1b. Home Showcase Spotlight (no Continue Watching items): equally generous top breathing room.
			wSpotlight := New(WelcomeDeps{
				Config:    cfg,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
			})
			wSpotlight.goos = "ios"
			ttSpot := ui.NewTester(wSpotlight.viewForNativeTab(nativeTabHome, NavHome), tc.w, tc.h)
			t.Cleanup(ttSpot.Close)
			ttSpot.SetInsets(tc.safeTop, 0, 34, 0)
			ttSpot.SetReserved(tc.res)
			ttSpot.Frame()
			ttSpot.Frame()
			spotEditorial := findUnclipped(t, ttSpot, "Spotlight Editorial Box")
			spotTopPad := spotEditorial.Y - tc.safeTop
			if spotTopPad < tc.minHeroTopPad || spotTopPad > tc.maxHeroTopPad {
				t.Errorf("%s: Home Spotlight topPad=%.1f DIP (editorialY=%.1f, safeTop=%.1f), want [%.0f..%.0f]",
					tc.name, spotTopPad, spotEditorial.Y, tc.safeTop, tc.minHeroTopPad, tc.maxHeroTopPad)
			}

			// 2. Detail Hero Content: generous top breathing room below floating Back button.
			w.OpenDetail("s-severance")
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			tt.Frame()

			backBtn := findButtonUnclipped(t, tt, "Back")
			detailTitle := findUnclipped(t, tt, "Detail Hero Title")
			detailTopOffset := detailTitle.Y - tc.safeTop
			if detailTopOffset < tc.minDetailTopPad {
				t.Errorf("%s: Detail Hero Title offset from safeTop=%.1f DIP (titleY=%.1f, safeTop=%.1f), want >= %.0f DIP",
					tc.name, detailTopOffset, detailTitle.Y, tc.safeTop, tc.minDetailTopPad)
			}
			if gap := detailTitle.Y - (backBtn.Y + backBtn.H); gap < tc.minHeaderClearGap {
				t.Errorf("%s: Detail Hero Title gap below floating Back button = %.1f DIP, want >= %.1f DIP",
					tc.name, gap, tc.minHeaderClearGap)
			}
		})
	}
}

func TestCompactEmptySourcesAndDownloadsHaveNoRootTitleAndSpaciousChips(t *testing.T) {
	cfg, _, _, _, _ := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config: cfg,
		BuiltinSourceKinds: func() []SourceKind {
			return []SourceKind{SourceLocal, SourceWebDAV, SourceSMB, SourceNFS, SourceSFTP, SourceFTP}
		},
	})

	// iPhone Duo unfolded portrait (669x951) with SafeArea.Top=54 and top-right cutout Y=0..46.
	tt := ui.NewTester(w.View(), 669, 951)
	t.Cleanup(tt.Close)
	tt.SetInsets(54, 0, 34, 0)
	tt.SetReserved(ui.Reserved{
		Occlusions: []ui.Rect{{X: 520, Y: 0, W: 140, H: 46}},
	})
	w.SelectNav(NavSources)
	tt.Frame()
	tt.Frame()

	// 1. No redundant root "Welcome Page Title" ("片源") on compact Sources empty state.
	if _, hasTitle := tt.Find("Welcome Page Title"); hasTitle {
		t.Fatal("did not expect redundant Welcome Page Title on compact Sources empty state")
	}

	// 2. Trailing header button spans cleanly to the right padX edge (NOT pushed 157 DIP left by top cutout!).
	addBtn := findButtonUnclipped(t, tt, "Add Source")
	if addBtn.X+addBtn.W < 669-30 {
		t.Errorf("expected Sources trailing header button near right edge (right >= 639), got right=%.1f (wasted occlusion margin)", addBtn.X+addBtn.W)
	}

	// 3. Quick-add protocol chip ("本地文件夹") has generous width (>= 180 DIP in 3-col row, not cramped 4-col).
	localChip := findButtonUnclipped(t, tt, "Quick Connect local")
	if localChip.W < 180 {
		t.Errorf("expected Quick Connect local chip width >= 180 DIP at 669 DIP viewport, got %.1f", localChip.W)
	}

	// 4. No redundant root "Welcome Page Title" on compact Downloads empty state either.
	w.SelectNav(NavDownloads)
	tt.Frame()
	tt.Frame()
	if _, hasTitle := tt.Find("Welcome Page Title"); hasTitle {
		t.Fatal("did not expect redundant Welcome Page Title on compact Downloads empty state")
	}

	assertReactiveClean(t, tt)
}

func TestNativeDockEdgeInsetsAndEffectivePagePads(t *testing.T) {
	// 1. Inside native iOS tab context: floating vertical-dock edges (>= 60 DIP or VerticalBar != 0)
	// return (0, 0) so content spans symmetrically from padX to padX behind the translucent dock,
	// and safeViewportWidth() returns full viewport width (951 DIP).
	var dockL, dockR, padL, padR, safeW float32
	ttNative := ui.NewTester(func() {
		unreg := registerNativeTabContext(ui.Current())
		ui.OnCleanup(unreg)
		ui.Dynamic(func() {
			dockL, dockR = nativeDockEdgeInsets()
			padL = effectivePagePadLeft()
			padR = effectivePagePadRight()
			safeW = safeViewportWidth()
		})
	}, 951, 669)
	defer ttNative.Close()

	// iPhone Duo unfolded landscape with right-docked vertical Liquid Glass dock (safe.Right=84).
	ttNative.SetInsets(12, 84, 21, 0)
	ttNative.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	ttNative.Frame()
	if dockL != 0 || dockR != 0 {
		t.Fatalf("right-docked nativeDockEdgeInsets() = (%.1f, %.1f), want (0, 0)", dockL, dockR)
	}
	if padL != 24 || padR != 24 {
		t.Fatalf("right-docked effectivePagePad = (%.1f, %.1f), want (24, 24)", padL, padR)
	}
	if safeW != 951 {
		t.Fatalf("native tab safeViewportWidth() = %.1f, want 951", safeW)
	}

	// iPhone Duo floating dock (>= 60 DIP) even when VerticalBar is unset still returns (0, 0).
	ttNative.SetReserved(ui.Reserved{})
	ttNative.Frame()
	if dockL != 0 || dockR != 0 {
		t.Fatalf("safe.Right=84 without VerticalBar nativeDockEdgeInsets() = (%.1f, %.1f), want (0, 0)", dockL, dockR)
	}

	// iPhone Duo unfolded landscape with left-docked vertical Liquid Glass dock (safe.Left=84).
	ttNative.SetInsets(12, 0, 21, 84)
	ttNative.SetReserved(ui.Reserved{VerticalBar: ui.SideLeft})
	ttNative.Frame()
	if dockL != 0 || dockR != 0 {
		t.Fatalf("left-docked nativeDockEdgeInsets() = (%.1f, %.1f), want (0, 0)", dockL, dockR)
	}
	if padL != 24 || padR != 24 {
		t.Fatalf("left-docked effectivePagePad = (%.1f, %.1f), want (24, 24)", padL, padR)
	}

	// Standard iPhone landscape hardware Dynamic Island (< 60 DIP, VerticalBar == 0) preserves notch padding.
	ttNative.SetInsets(0, 44, 21, 44)
	ttNative.SetReserved(ui.Reserved{})
	ttNative.Frame()
	if dockL != 44 || dockR != 44 {
		t.Fatalf("iPhone landscape notch nativeDockEdgeInsets() = (%.1f, %.1f), want (44, 44)", dockL, dockR)
	}

	// 2. Outside native tab context: dock edge insets are always (0, 0) and safeViewportWidth subtracts SafeArea.
	var plainL, plainR, plainPadL, plainPadR, plainSafeW float32
	ttPlain := ui.NewTester(func() {
		ui.Dynamic(func() {
			plainL, plainR = nativeDockEdgeInsets()
			plainPadL = effectivePagePadLeft()
			plainPadR = effectivePagePadRight()
			plainSafeW = safeViewportWidth()
		})
	}, 951, 669)
	defer ttPlain.Close()

	ttPlain.SetInsets(12, 84, 21, 0)
	ttPlain.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	ttPlain.Frame()
	if plainL != 0 || plainR != 0 {
		t.Fatalf("outside native tab nativeDockEdgeInsets() = (%.1f, %.1f), want (0, 0)", plainL, plainR)
	}
	if plainPadL != 24 || plainPadR != 24 {
		t.Fatalf("outside native tab effectivePagePad = (%.1f, %.1f), want (24, 24)", plainPadL, plainPadR)
	}
	if plainSafeW != 951-84 {
		t.Fatalf("outside native tab safeViewportWidth() = %.1f, want %.1f", plainSafeW, float32(951-84))
	}
}

func TestMobileHeaderControlsUnified44DIPHeight(t *testing.T) {
	const tol float32 = 1.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	// 1. Compact phone (402x874): ALL header controls share exact 44 DIP optical height.
	tt := ui.NewTester(w.View(), 402, 874)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Home header: Search pill and Quick Open (+) == 44 DIP.
	homeSearch := findUnclipped(t, tt, "Search Welcome")
	homeQuickOpen := findUnclipped(t, tt, "Quick Open")
	assertDIPNear(t, "compact Home Search.H", homeSearch.H, 44, tol)
	assertDIPNear(t, "compact Home QuickOpen.H", homeQuickOpen.H, 44, tol)

	// Library header: Search pill, Sort dropdown, Add Source (+) all == 44 DIP.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()
	libSearch := findUnclipped(t, tt, "Search Welcome")
	libSort := findUnclipped(t, tt, "Sort Library")
	libAdd := findButtonUnclipped(t, tt, "Add Source")
	assertDIPNear(t, "compact Library Search.H", libSearch.H, 44, tol)
	assertDIPNear(t, "compact Library Sort.H", libSort.H, 44, tol)
	assertDIPNear(t, "compact Library AddSource.H", libAdd.H, 44, tol)

	// Sources header: Search Sources and Add Source (+) == 44 DIP.
	w.SelectNav(NavSources)
	tt.Frame()
	tt.Frame()
	srcSearch := findUnclipped(t, tt, "Search Sources")
	srcAdd := findButtonUnclipped(t, tt, "Add Source")
	assertDIPNear(t, "compact Sources Search.H", srcSearch.H, 44, tol)
	assertDIPNear(t, "compact Sources AddSource.H", srcAdd.H, 44, tol)

	// 2. Desktop (1280x900): preserves crisp 36 DIP header controls unchanged.
	w.SelectNav(NavHome)
	tt.Resize(1280, 900)
	tt.Frame()
	tt.Frame()
	deskSearch := findUnclipped(t, tt, "Search Welcome")
	deskQuickOpen := findUnclipped(t, tt, "Quick Open")
	assertDIPNear(t, "desktop Home Search.H", deskSearch.H, 36, tol)
	assertDIPNear(t, "desktop Home QuickOpen.H", deskQuickOpen.H, 36, tol)

	w.SelectNav(NavSources)
	tt.Frame()
	tt.Frame()
	deskSrcSearch := findUnclipped(t, tt, "Search Sources")
	assertDIPNear(t, "desktop Sources Search.H", deskSrcSearch.H, 36, tol)

	assertReactiveClean(t, tt)
}

func TestHeroMetadataWrappingAndCJKSynopsisNoHorizontalSlice(t *testing.T) {
	cfg, hist, _, srcs, dls := makeFullFixture(t)
	now := time.Now()
	const cjkOverview = "孤儿哈利·波特在11岁生日那天突然收到一封来自霍格沃茨魔法学校的录取通知书，从此踏上了充满奇迹、友情与挑战的魔法冒险旅程，揭开尘封已久的身世之谜。"

	hpCard := MediaCard{
		ID:         "s-hp",
		Kind:       MediaSeries,
		Title:      "哈利·波特与魔法石：霍格沃茨奇幻冒险典藏版",
		Year:       2026,
		Rating:     8.9,
		Overview:   cjkOverview,
		SourceID:   "src-nas",
		SourceName: "Home NAS",
		AddedAt:    now,
		Ratings: []MediaRating{
			{Source: "douban", Value: 8.9, Scale: 10},
			{Source: "bangumi", Value: 8.4, Scale: 10},
		},
	}
	lib := &stubLibrary{
		cont: []ContinueItem{
			{
				ID:          "c-hp",
				MediaID:     "s-hp",
				EpisodeID:   "ep-hp-1",
				Title:       hpCard.Title,
				EpisodeCode: "S01E01",
				SeasonNum:   1,
				EpisodeNum:  1,
				URL:         "http://127.0.0.1:9999/hp-s01e01.mkv",
				Position:    20 * time.Minute,
				Duration:    100 * time.Minute,
				Remaining:   80 * time.Minute,
				LastPlayedAt: now,
			},
		},
		cards: []MediaCard{hpCard},
		details: map[string]*MediaDetail{
			"s-hp": {
				MediaCard: hpCard,
				Overview:  cjkOverview,
				Genres:    []string{"奇幻", "冒险", "家庭"},
				Countries: []string{"英国"},
				Runtime:   100 * time.Minute,
				Status:    "Returning Series",
				Seasons: []Season{
					{
						Number: 1,
						Title:  "第 1 季",
						Episodes: []Episode{
							{ID: "ep-hp-1", SeasonNum: 1, EpisodeNum: 1, Title: "大难不死的男孩", Runtime: 100 * time.Minute},
						},
					},
				},
			},
		},
	}

	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	w.goos = "ios"

	// 1. Narrow phone (iPhone 17: 402x874): metadata wraps cleanly with zero right-edge clipping,
	// and the 2-line CJK synopsis fits completely inside Spotlight Editorial Box without vertical slicing.
	tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 402, 874)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.SetInsets(59, 0, 83, 0)
	tt.Frame()
	tt.Frame()

	editorial := findUnclipped(t, tt, "Spotlight Editorial Box")
	metaRow := findUnclipped(t, tt, "Spotlight Meta Row")
	synopsis := findUnclipped(t, tt, "Spotlight Synopsis")

	if metaRow.H <= 26 {
		t.Errorf("expected long metadata row on 402px phone to wrap onto 2+ lines (H > 26), got H=%.1f", metaRow.H)
	}
	for _, want := range []string{"豆瓣", "8.9", "Spotlight Episode", "剩余 1 小时 20 分钟"} {
		r, ok := tt.Find(want)
		if !ok {
			t.Fatalf("missing wrapped metadata token %q (texts=%v)", want, tt.Texts())
		}
		if r.X < metaRow.X-1 || r.X+r.W > metaRow.X+metaRow.W+1 {
			t.Errorf("metadata token %q overflows row horizontally: token=(%.1f..%.1f) row=(%.1f..%.1f)",
				want, r.X, r.X+r.W, metaRow.X, metaRow.X+metaRow.W)
		}
		if r.Y+r.H > metaRow.Y+metaRow.H+1 {
			t.Errorf("metadata token %q clipped vertically inside metaRow: tokenBottom=%.1f > rowBottom=%.1f",
				want, r.Y+r.H, metaRow.Y+metaRow.H)
		}
	}

	if synopsis.H < 44 {
		t.Errorf("expected unclipped 2-line CJK synopsis height >= 44 DIP, got %.1f", synopsis.H)
	}
	if synopsis.Y+synopsis.H > editorial.Y+editorial.H+1 {
		t.Errorf("Spotlight Synopsis bottom (%.1f) clipped by Spotlight Editorial Box bottom (%.1f)",
			synopsis.Y+synopsis.H, editorial.Y+editorial.H)
	}

	// 2. iPhone Duo unfolded landscape (951x669): Spotlight Editorial Box must expand cleanly
	// so 2-line CJK synopsis is NEVER sliced by the old fixed Height(128).
	tt.Resize(951, 669)
	tt.SetInsets(12, 84, 21, 0)
	tt.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	tt.Frame()
	tt.Frame()

	duoEditorial := findUnclipped(t, tt, "Spotlight Editorial Box")
	duoSynopsis := findUnclipped(t, tt, "Spotlight Synopsis")
	if duoSynopsis.Y+duoSynopsis.H > duoEditorial.Y+duoEditorial.H+1 {
		t.Errorf("Duo landscape Spotlight Synopsis bottom (%.1f) clipped by Spotlight Editorial Box bottom (%.1f)",
			duoSynopsis.Y+duoSynopsis.H, duoEditorial.Y+duoEditorial.H)
	}

	assertReactiveClean(t, tt)
}
