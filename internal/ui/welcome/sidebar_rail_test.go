package welcome

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestWelcomeVidBeeSidebarRailGeometryAndInteractions(t *testing.T) {
	const tol float32 = 1.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	var (
		settingsCalls []string
		aboutWinCalls int
		updateCalls   int
	)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			OpenSettingsWindow: func(page string) { settingsCalls = append(settingsCalls, page) },
			OpenAboutWindow:    func() { aboutWinCalls++ },
			OnCheckForUpdates:  func() { updateCalls++ },
		},
	})

	tt := ui.NewTester(w.View(), 1080, 740)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 14})
	tt.Frame()
	// Second frame settles navScroll.Size()-driven vertical centering.
	tt.Frame()

	// 1. Rail is exactly 80 DIP wide (VidBee w-20), header omits redundant page title labels.
	railRect, ok := tt.Find("Welcome Sidebar Rail")
	if !ok {
		t.Fatal("Welcome Sidebar Rail not found")
	}
	assertDIPNear(t, "rail.X", railRect.X, 0, tol)
	assertDIPNear(t, "rail.W", railRect.W, SidebarRailWidth, tol)

	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect redundant Welcome Page Title on Home")
	}

	// 2. Sidebar uses transparent backdrop over immersive Cinema cover stage and solid palette otherwise.
	lightPal := resolveRailPalette(studio.LightColors)
	darkPal := resolveRailPalette(studio.DarkColors)
	if lightPal.selectedBg.R != lightPal.selectedBg.G || lightPal.selectedBg.G != lightPal.selectedBg.B {
		t.Fatalf("expected neutral light-gray active tile in light mode, got %+v", lightPal.selectedBg)
	}
	if darkPal.selectedBg.R != darkPal.selectedBg.G || darkPal.selectedBg.G != darkPal.selectedBg.B {
		t.Fatalf("expected neutral light-gray active tile in dark mode, got %+v", darkPal.selectedBg)
	}
	if lightPal.bg.A != 255 || darkPal.bg.A != 255 {
		t.Fatalf("expected solid opaque rail background (A=255), got light.A=%d dark.A=%d", lightPal.bg.A, darkPal.bg.A)
	}
	if SidebarRailBorderW != 0 {
		t.Fatalf("SidebarRailBorderW = %v, want 0 (borderless rail)", SidebarRailBorderW)
	}

	// 3. Sidebar rail omits the brand logo and product-name text,
	//    and uses a circular active highlight (radius == tileSize/2).
	if _, exists := tt.Find("BeePlayer Brand Logo"); exists {
		t.Error("sidebar should not render BeePlayer brand logo")
	}
	if _, exists := tt.Find("BeePlayer Brand Name"); exists {
		t.Error("sidebar should not render BeePlayer product-name text")
	}
	if SidebarItemRadius != 9999 {
		t.Fatalf("SidebarItemRadius = %v, want 9999 (full pill/circular active highlight)", SidebarItemRadius)
	}

	// 4. Primary nav items (4 items — Recents lives inside Library, Search lives in the Home header):
	//    48x48 tiles centered horizontally, 20x20 icons, labels underneath, AND vertically centered in middle slot.
	primaryItems := []struct {
		id    string
		label string
	}{
		{NavHome, "Home"},
		{NavAllMedia, "Library"},
		{NavSources, "Sources"},
		{NavMe, "Me"},
	}
	if _, exists := tt.Find("Sidebar Icon search"); exists {
		t.Fatal("Search should live in the Home header search box, not in the sidebar rail")
	}

	var prevY float32 = -1
	for _, it := range primaryItems {
		btn := findButtonUnclipped(t, tt, it.label)
		assertDIPNear(t, it.id+".W", btn.W, SidebarItemTileSize, tol)
		assertDIPNear(t, it.id+".H", btn.H, SidebarItemTileSize, tol)
		assertDIPNear(t, it.id+".Left", btn.X, SidebarNavTileLeft, tol)
		if prevY >= 0 && btn.Y <= prevY {
			t.Errorf("expected %s (Y=%.1f) below previous item (Y=%.1f)", it.id, btn.Y, prevY)
		}
		prevY = btn.Y

		icon := findUnclipped(t, tt, "Sidebar Icon "+it.id)
		assertDIPNear(t, it.id+".icon.W", icon.W, SidebarItemIconSize, tol)
		assertDIPNear(t, it.id+".icon.H", icon.H, SidebarItemIconSize, tol)

		if _, exists := tt.Find("Sidebar Label " + it.id); exists {
			t.Errorf("sidebar nav item %q should be icon-only with no visible text caption", it.id)
		}
	}

	// Verify primary nav group is top-aligned inside Welcome Navigation scroll area and aligns vertically with Home header.
	navScrollRect := findUnclipped(t, tt, "Welcome Navigation")
	navGroupRect := findUnclipped(t, tt, "Sidebar Nav Group primary")
	assertDIPNear(t, "primaryNavGroup.Top == navScroll.Top", navGroupRect.Y, navScrollRect.Y, 2.0)
	homeBtn := findButtonUnclipped(t, tt, "Home")
	letterRect := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	assertDIPNear(t, "lettering.CenterY == homeBtn.CenterY", letterRect.Y+letterRect.H/2, homeBtn.Y+homeBtn.H/2, tol)

	// 5. Inline Search Box lives in the Welcome Header on Home (to the right of the sidebar).
	searchBox := findUnclipped(t, tt, "Search Welcome")
	if searchBox.X < SidebarRailWidth {
		t.Fatalf("expected inline Search Welcome input in right header (X >= %.1f), got %.1f", SidebarRailWidth, searchBox.X)
	}
	if _, ok := tt.Find("Welcome Search Icon"); !ok {
		t.Fatal("expected Welcome Search Icon inside header search box")
	}

	// Typing in searchQuery switches canvas to inline search results while keeping search box mounted.
	w.searchQuery.Set("Dune")
	tt.Frame()
	if !tt.HasText("Dune: Part Two") {
		t.Fatal("expected Dune: Part Two in inline search results")
	}
	if _, ok := tt.Find("Search Welcome"); !ok {
		t.Fatal("expected header Search Welcome input to remain mounted while searching")
	}
	if err := tt.Click("Clear Search"); err != nil {
		t.Fatalf("click Clear Search: %v", err)
	}
	tt.Frame()
	if got := w.searchQuery.Peek(); got != "" {
		t.Fatalf("searchQuery after Clear Search = %q, want empty", got)
	}

	// 6. Active Downloads badge and Sources scanning indicator dot render cleanly on rail tiles.
	if _, ok := tt.Find("Active Downloads Badge"); !ok {
		t.Fatal("expected Active Downloads Badge on Downloads rail tile")
	}
	if _, ok := tt.Find("Sidebar Indicator " + NavSources); !ok {
		t.Fatal("expected scanning indicator dot on Sources rail tile")
	}

	// 7. Click Sources rail item -> opens Sources Hub page listing configured sources.
	//    Minimalist top bar hides Search box & redundant page title on non-Home pages.
	if err := tt.Click("Sources"); err != nil {
		t.Fatalf("click Sources: %v", err)
	}
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavSources {
		t.Fatalf("selectedNav after Sources click = %q, want %q", got, NavSources)
	}
	if _, ok := tt.Find("Welcome Sources Hub"); !ok {
		t.Fatal("expected Welcome Sources Hub page")
	}
	if _, exists := tt.Find("Search Welcome"); exists {
		t.Fatal("did not expect Search Welcome input on Sources page")
	}
	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect redundant Welcome Page Title on Sources page")
	}
	if _, ok := tt.Find("Source Scanning Badge src-nas"); !ok {
		t.Fatal("expected Source Scanning Badge src-nas in Sources Hub")
	}
	if _, ok := tt.Find("Source Status src-r2"); !ok {
		t.Fatal("expected Source Status src-r2 dot in Sources Hub")
	}

	// Click Cloudflare R2 row in Sources Hub -> opens its file browser while keeping Sources active.
	if err := tt.Click("Cloudflare R2"); err != nil {
		t.Fatalf("click Cloudflare R2 in Sources Hub: %v", err)
	}
	tt.Frame()
	if got := w.selectedNav.Peek(); got != SourceNavID("src-r2") {
		t.Fatalf("selectedNav after clicking source row = %q, want %q", got, SourceNavID("src-r2"))
	}
	if !w.isRailNavActive(NavSources) {
		t.Fatal("expected Sources rail item to stay active while browsing an individual source")
	}

	// 8. Bottom icon-only action (Settings): exact same 48x48 tile, 20x20 icon, and UI as nav.
	//    About is now a subpage inside Settings rather than a separate rail button.
	settingsBtn := findButtonUnclipped(t, tt, "Settings…")
	settingsIcon := findUnclipped(t, tt, "Sidebar Icon settings")
	assertDIPNear(t, "settings.X", settingsBtn.X, SidebarNavTileLeft, tol)
	assertDIPNear(t, "settings.W", settingsBtn.W, SidebarItemTileSize, tol)
	assertDIPNear(t, "settings.H", settingsBtn.H, SidebarItemTileSize, tol)
	assertDIPNear(t, "settings.icon.W", settingsIcon.W, SidebarItemIconSize, tol)
	assertDIPNear(t, "settings.icon.H", settingsIcon.H, SidebarItemIconSize, tol)
	if settingsBtn.Y < 580 {
		t.Errorf("expected Settings (Y=%.1f) pinned at bottom of 740px rail", settingsBtn.Y)
	}
	if _, exists := tt.Find("Sidebar Label settings"); exists {
		t.Error("bottom Settings button should not show a caption label")
	}
	if _, exists := tt.Find("Sidebar Icon " + NavAbout); exists {
		t.Error("did not expect separate About icon in bottom rail")
	}
	if aboutWinCalls != 0 {
		t.Fatalf("aboutWinCalls = %d, want 0", aboutWinCalls)
	}
	_ = updateCalls

	if err := tt.Click("Settings…"); err != nil {
		t.Fatalf("click Settings: %v", err)
	}
	if len(settingsCalls) != 1 || settingsCalls[0] != "" {
		t.Fatalf("settingsCalls = %v, want [\"\"]", settingsCalls)
	}

	// 9. Detail Floating Header Back button aligns vertically (same CenterY) with the top-aligned Home rail tile.
	w.SelectNav(NavHome)
	w.OpenDetail("m-dune")
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	homeTile := findButtonUnclipped(t, tt, "Home")
	backBtn := findButtonUnclipped(t, tt, "Back")
	assertDIPNear(t, "detailBack.CenterY == homeTile.CenterY", backBtn.Y+backBtn.H/2, homeTile.Y+homeTile.H/2, tol)
	assertDIPNear(t, "detailBack.W == homeTile.W", backBtn.W, homeTile.W, tol)
	assertDIPNear(t, "detailBack.H == homeTile.H", backBtn.H, homeTile.H, tol)

	assertReactiveClean(t, tt)
}

func TestWelcomeVidBeeSidebarVisualSnapshotDump(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_WELCOME_SIDEBAR_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_WELCOME_SIDEBAR_DIR to export VidBee sidebar PNG previews")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	savePNG := func(name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	artworks := map[string]*ui.Bitmap{
		"art-dune":    makeGradientArtwork(320, 180, color.RGBA{196, 122, 52, 255}, color.RGBA{48, 30, 18, 255}),
		"art-dune-p":  makeGradientArtwork(200, 300, color.RGBA{204, 134, 60, 255}, color.RGBA{40, 24, 14, 255}),
		"art-sev":     makeGradientArtwork(320, 180, color.RGBA{28, 108, 126, 255}, color.RGBA{14, 34, 48, 255}),
		"art-sev-p":   makeGradientArtwork(200, 300, color.RGBA{34, 118, 138, 255}, color.RGBA{16, 36, 52, 255}),
		"art-blade-p": makeGradientArtwork(200, 300, color.RGBA{214, 96, 46, 255}, color.RGBA{28, 42, 68, 255}),
	}

	build := func(theme config.Theme) (*WelcomeWindow, *ui.Tester) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		_ = cfg.Set(config.KeyThemeMaterial, theme)
		now := time.Now()
		for i := range lib.cards {
			if lib.cards[i].ID == "m-dune" {
				lib.cards[i].PosterKey = "art-dune-p"
				lib.cards[i].BackdropKey = "art-dune"
				lib.cards[i].AddedAt = now.Add(-1 * time.Hour)
			} else if lib.cards[i].ID == "s-severance" {
				lib.cards[i].PosterKey = "art-sev-p"
				lib.cards[i].BackdropKey = "art-sev"
				lib.cards[i].AddedAt = now.Add(-2 * time.Hour)
			}
		}
		for i := range lib.cont {
			lib.cont[i].BackdropKey = "art-sev"
			lib.cont[i].PosterKey = "art-sev-p"
		}
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		w.thumbMu.Lock()
		for k, bmp := range artworks {
			w.posters["art:"+k] = posterCacheEntry{bmp: bmp}
		}
		w.thumbMu.Unlock()

		tt := ui.NewTester(w.View(), 1160, 740)
		t.Cleanup(tt.Close)
		tt.SetDark(theme == config.ThemeDark)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 14})
		tt.Frame()
		tt.Frame()
		return w, tt
	}

	dumpAll := func(prefix string, w *WelcomeWindow, tt *ui.Tester) {
		savePNG(prefix+"-home.png", tt)

		for _, tc := range []struct {
			name string
			fn   func()
		}{
			{"library", func() { w.libraryCategory.Set(CategoryAll); w.SelectNav(NavAllMedia) }},
			{"recents", func() { w.SelectNav(NavRecents) }},
			{"sources", func() { w.SelectNav(NavSources) }},
			{"browser", func() { w.OpenSource("src-r2"); w.openSourceDir("src-r2", "Cinema") }},
			{"downloads", func() { w.SelectNav(NavDownloads) }},
			{"about", func() { w.SelectNav(NavAbout) }},
			{"search", func() { w.SelectNav(NavHome); w.searchQuery.Set("Dune") }},
		} {
			tc.fn()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			savePNG(prefix+"-"+tc.name+".png", tt)
		}
	}

	wLight, ttLight := build(config.ThemeLight)
	dumpAll("light", wLight, ttLight)

	wDark, ttDark := build(config.ThemeDark)
	dumpAll("dark", wDark, ttDark)
}

func TestWelcomeWindowsAdaptationLogoAndHeaderGeometry(t *testing.T) {
	const tol float32 = 1.0
	winTB := ui.TitleBar{Height: 32, Left: 0, Right: 138, Bottom: 32}
	macTB := ui.TitleBar{Height: 52, Left: 78, Right: 0, Bottom: 22, ControlsLeft: 14}

	t.Run("desktop_logo_and_header_flush_right", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		tt := ui.NewTester(w.View(), 1080, 740)
		t.Cleanup(tt.Close)

		// Windows: no top-left traffic lights, so the nav scroll starts cleanly at Y=8
		// without a brand logo or macOS traffic-light void above it.
		tt.SetTitleBar(winTB)
		tt.Frame()
		tt.Frame()

		if _, exists := tt.Find("BeePlayer Brand Logo"); exists {
			t.Fatal("did not expect BeePlayer Brand Logo in sidebar rail")
		}
		winNav := findUnclipped(t, tt, "Welcome Navigation")
		assertDIPNear(t, "win.nav.Y", winNav.Y, 36, tol)

		// Header controls sit cleanly below Windows's 32 DIP caption buttons and stay flush-right at W - PagePadX.
		quickOpen := findUnclipped(t, tt, "Quick Open")
		if quickOpen.Y < winTB.Bottom {
			t.Fatalf("expected Quick Open (Y=%.1f) below Windows caption buttons (Bottom=%.1f)", quickOpen.Y, winTB.Bottom)
		}
		assertDIPNear(t, "win.quickOpen.Right", quickOpen.X+quickOpen.W, 1080-PagePadX, tol)

		// macOS: traffic lights on the left keep full clearance above the floating capsule.
		tt.SetTitleBar(macTB)
		tt.Frame()
		tt.Frame()

		if _, exists := tt.Find("BeePlayer Brand Logo"); exists {
			t.Fatal("did not expect BeePlayer Brand Logo in sidebar rail on macOS")
		}
		macNav := findUnclipped(t, tt, "Welcome Navigation")
		if macNav.Y < macTB.Bottom {
			t.Fatalf("expected macOS nav scroll (Y=%.1f) to clear traffic lights (Bottom=%.1f)", macNav.Y, macTB.Bottom)
		}

		assertReactiveClean(t, tt)
	})

	t.Run("compact_windows_header_clears_caption_without_right_void", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		const winW float32 = 520
		tt := ui.NewTester(w.View(), winW, 740)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(winTB)
		tt.Frame()
		tt.Frame()

		quickOpenBtn := findUnclipped(t, tt, "Quick Open")
		if quickOpenBtn.Y < winTB.Bottom {
			t.Fatalf("expected compact header button (Y=%.1f) below Windows caption bar (%.1f)", quickOpenBtn.Y, winTB.Bottom)
		}
		padX := compactPagePadXForWidth(winW)
		assertDIPNear(t, "compact.win.quickOpen.Right", quickOpenBtn.X+quickOpenBtn.W, winW-padX, tol)

		assertReactiveClean(t, tt)
	})

	t.Run("embedded_settings_windows_desktop_and_compact", func(t *testing.T) {
		w, _, _ := newEmbeddedSettingsFixture(t)
		w.OpenSettings("")

		// Desktop (1080x740): Layer 2 search and Settings Header align below Windows caption buttons.
		tt := ui.NewTester(w.View(), 1080, 740)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(winTB)
		tt.Frame()
		tt.Frame()

		secHeader := findUnclipped(t, tt, "Embedded Sidebar Header")
		settingsHeader := findUnclipped(t, tt, "Settings Header")
		settingsTitle := findUnclipped(t, tt, "Settings Page Title")
		homeTile := findButtonUnclipped(t, tt, "Home")
		searchSettings := findUnclipped(t, tt, "Search Settings")
		assertDIPNear(t, "win.layer2TopSpacer.H", secHeader.H, 42, tol)
		assertDIPNear(t, "win.settingsHeader.H", settingsHeader.H, 36+48+36, tol)
		assertDIPNear(t, "win.searchSettings.CenterY == home.CenterY", searchSettings.Y+searchSettings.H/2, homeTile.Y+homeTile.H/2, tol)
		assertDIPNear(t, "win.settingsTitle.CenterY == home.CenterY", settingsTitle.Y+settingsTitle.H/2, homeTile.Y+homeTile.H/2, tol)
		if settingsTitle.Y < winTB.Bottom {
			t.Fatalf("expected Settings Page Title (Y=%.1f) below Windows caption bar (%.1f)", settingsTitle.Y, winTB.Bottom)
		}
		assertReactiveClean(t, tt)

		// Narrow desktop with outer left rail (720x740): compact Settings still clears top-right Windows caption buttons.
		ttNarrow := ui.NewTester(w.View(), 720, 740)
		t.Cleanup(ttNarrow.Close)
		ttNarrow.SetTitleBar(winTB)
		ttNarrow.Frame()
		ttNarrow.Frame()

		compactHdr := findUnclipped(t, ttNarrow, "Settings Compact Header")
		if compactHdr.Y < winTB.Bottom {
			t.Fatalf("expected Settings Compact Header (Y=%.1f) below Windows caption buttons (%.1f)", compactHdr.Y, winTB.Bottom)
		}
		assertReactiveClean(t, ttNarrow)
	})

	t.Run("windows_custom_controls_aligned_with_logo_across_routes", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		w.goos = "windows"

		const winW float32 = 1080
		tt := ui.NewTester(w.View(), winW, 740)
		t.Cleanup(tt.Close)
		// With HideWindowButtons: true on Windows, MyGo reports zero TitleBar.
		tt.SetTitleBar(ui.TitleBar{})
		tt.Frame()
		tt.Frame()

		if _, exists := tt.Find("BeePlayer Brand Logo"); exists {
			t.Fatal("did not expect BeePlayer Brand Logo in sidebar rail")
		}
		wantControlsCenterY := studio.CustomHeaderTopPad + HeaderRowH/2
		homeWinTile := findButtonUnclipped(t, tt, "Home")
		assertDIPNear(t, "winCustom.home.CenterY", homeWinTile.Y+homeWinTile.H/2, wantControlsCenterY, tol)

		checkRoute := func(routeName string) {
			t.Helper()
			minBtn := findUnclipped(t, tt, "Minimize Window")
			maxBtn := findUnclipped(t, tt, "Maximize Window")
			closeBtn := findUnclipped(t, tt, "Close Window")
			if !(minBtn.X < maxBtn.X && maxBtn.X < closeBtn.X) {
				t.Fatalf("%s: expected Minimize -> Maximize -> Close order, got min=%+v max=%+v close=%+v", routeName, minBtn, maxBtn, closeBtn)
			}
			// Custom window controls stay vertically aligned at CenterY == 40
			// and anchored near the top-right edge across every Cinema route with zero jump.
			assertDIPNear(t, routeName+".close.CenterY", closeBtn.Y+closeBtn.H/2, wantControlsCenterY, tol)
			if routeName == "home" || routeName == "library" || routeName == "sources" || routeName == "about" {
				letter := findUnclipped(t, tt, "BeePlayer Brand Lettering")
				assertDIPNear(t, routeName+".lettering.CenterY == home.CenterY", letter.Y+letter.H/2, wantControlsCenterY, tol)
			} else if routeName == "detail" {
				back := findButtonUnclipped(t, tt, "Back")
				assertDIPNear(t, routeName+".back.CenterY == home.CenterY", back.Y+back.H/2, wantControlsCenterY, tol)
			}
			if closeBtn.X+closeBtn.W < winW-studio.CustomHeaderRightPad-6 || closeBtn.X+closeBtn.W > winW-studio.CustomHeaderRightPad+1 {
				t.Fatalf("%s: Close button right=%.2f outside expected top-right band near %.2f", routeName, closeBtn.X+closeBtn.W, winW-studio.CustomHeaderRightPad)
			}
			snapRect := tt.MaximizeButton()
			assertDIPNear(t, routeName+".snap.X", snapRect.X, maxBtn.X, tol)
			assertDIPNear(t, routeName+".snap.Y", snapRect.Y, maxBtn.Y, tol)
		}

		checkRoute("home")

		w.SelectNav(NavAllMedia)
		tt.Frame()
		checkRoute("library")

		w.SelectNav(NavSources)
		tt.Frame()
		checkRoute("sources")

		w.SelectNav(NavAbout)
		tt.Frame()
		checkRoute("about")

		w.SelectNav(NavHome)
		w.OpenDetail("m-dune")
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
		checkRoute("detail")

		// Studio Mode renders Cinema-styled custom window controls in its top command bar.
		w.SetReviewCullHost(&stubReviewCullHost{})
		w.SetWorkspaceMode(review.ModeStudio)
		tt.Frame()
		if _, ok := tt.Find("Minimize Window"); !ok {
			t.Fatal("expected Minimize Window in Studio Mode top command bar")
		}
		if _, ok := tt.Find("Maximize Window"); !ok {
			t.Fatal("expected Maximize Window in Studio Mode top command bar")
		}
		if _, ok := tt.Find("Close Window"); !ok {
			t.Fatal("expected Close Window in Studio Mode top command bar")
		}
		if tt.MaximizeButton().W <= 0 {
			t.Fatal("expected Windows 11 Snap Layout MaximizeButton rect in Studio Mode")
		}

		assertReactiveClean(t, tt)
	})
}
