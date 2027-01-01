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
			for _, btnName := range []string{"Home", "Library", "Sources", "Downloads", "Settings"} {
				r := findButtonUnclipped(t, tt, btnName)
				assertWithinViewportX(t, "bottomNav."+btnName, r, vp.w)
				if r.Y < bottomNav.Y-tol {
					t.Errorf("expected %q inside bottom nav (Y >= %.1f), got Y=%.1f", btnName, bottomNav.Y, r.Y)
				}
			}

			// Home view checks: hero spotlight full width (X=0), header search & active continue card within bounds
			headerRect := findUnclipped(t, tt, "Welcome Header")
			assertWithinViewportX(t, "Home Welcome Header", headerRect, vp.w)

			searchRect := findUnclipped(t, tt, "Search Welcome")
			assertWithinViewportX(t, "Home Search Welcome", searchRect, vp.w)

			heroRect := findUnclipped(t, tt, "Home Hero Spotlight")
			assertDIPNear(t, "Home Hero Spotlight.X", heroRect.X, 0, tol)
			assertDIPNear(t, "Home Hero Spotlight.W", heroRect.W, vp.w, tol)

			activeContinue := findButtonUnclipped(t, tt, "Continue Severance")
			assertDIPNear(t, "Home Active Continue Card.X", activeContinue.X, vp.pageInset, tol)
			assertWithinViewportX(t, "Home Active Continue Card", activeContinue, vp.w)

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

			// Tap Downloads in bottom nav
			if err := tt.Click("Downloads"); err != nil {
				t.Fatalf("click bottom nav Downloads: %v", err)
			}
			tt.Frame()
			tt.Frame()
			if got := w.selectedNav.Peek(); got != NavDownloads {
				t.Fatalf("selectedNav after Downloads tap = %q, want %q", got, NavDownloads)
			}
			dlCard := findUnclipped(t, tt, "Downloads Active Card")
			assertWithinViewportX(t, "Downloads Active Card", dlCard, vp.w)

			// Tap Settings in bottom nav
			if err := tt.Click("Settings"); err != nil {
				t.Fatalf("click bottom nav Settings: %v", err)
			}
			tt.Frame()
			if settingsCalls != 1 {
				t.Fatalf("settingsCalls = %d, want 1", settingsCalls)
			}

			// Open About view (accessible via compact header button on Home/Sources)
			if err := tt.Click("Home"); err != nil {
				t.Fatalf("click bottom nav Home: %v", err)
			}
			tt.Frame()
			if err := tt.Click("About"); err != nil {
				t.Fatalf("click compact header About button: %v", err)
			}
			tt.Frame()
			tt.Frame()
			if got := w.selectedNav.Peek(); got != NavAbout {
				t.Fatalf("selectedNav after About tap = %q, want %q", got, NavAbout)
			}
			aboutHero := findUnclipped(t, tt, "Welcome About Hero Section")
			assertWithinViewportX(t, "Welcome About Hero Section", aboutHero, vp.w)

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

			// Modals clamp width cleanly to viewportWidth - 24 on phone
			w.openAddSourceModal()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			sourceSheet := findUnclipped(t, tt, "Add Source Sheet")
			if sourceSheet.W > vp.w-24+tol {
				t.Errorf("Add Source Sheet width %.1f exceeds viewport-24 (%.1f)", sourceSheet.W, vp.w-24)
			}
			assertWithinViewportX(t, "Add Source Sheet", sourceSheet, vp.w)
			w.closeSourceModal()
			tt.Frame()

			w.openRematchDialog(nil, "s-severance", "Severance")
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			rematchSheet := findUnclipped(t, tt, "Rematch Dialog")
			if rematchSheet.W > vp.w-24+tol {
				t.Errorf("Rematch Dialog width %.1f exceeds viewport-24 (%.1f)", rematchSheet.W, vp.w-24)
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
