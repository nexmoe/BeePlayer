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

	// 2. Sidebar uses solid opaque background, no border, and light-gray active highlight.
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

	// 3. Centered BeePlayer brand logo (40x40) with no product-name text underneath,
	//    and circular active highlight (radius == tileSize/2).
	logoRect := findUnclipped(t, tt, "BeePlayer Brand Logo")
	assertDIPNear(t, "brandLogo.W", logoRect.W, SidebarBrandLogoSize, tol)
	assertDIPNear(t, "brandLogo.H", logoRect.H, SidebarBrandLogoSize, tol)
	assertDIPNear(t, "brandLogo.CenterX", logoRect.X+logoRect.W/2, (SidebarRailWidth-SidebarRailBorderW)/2, tol)
	if _, exists := tt.Find("BeePlayer Brand Name"); exists {
		t.Error("sidebar should not render BeePlayer product-name text under the logo")
	}
	if SidebarItemRadius != SidebarItemTileSize/2 {
		t.Fatalf("SidebarItemRadius = %v, want %v (circular active pill)", SidebarItemRadius, SidebarItemTileSize/2)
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
		{NavDownloads, "Downloads"},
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

	// Verify primary nav group is vertically centered inside Welcome Navigation scroll area.
	navScrollRect := findUnclipped(t, tt, "Welcome Navigation")
	navGroupRect := findUnclipped(t, tt, "Sidebar Nav Group primary")
	navScrollCenterY := navScrollRect.Y + navScrollRect.H/2
	navGroupCenterY := navGroupRect.Y + navGroupRect.H/2
	assertDIPNear(t, "primaryNavGroup.CenterY == navScroll.CenterY", navGroupCenterY, navScrollCenterY, 2.0)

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

	// 8. Bottom icon-only actions (Settings & About): exact same 48x48 tile, 20x20 icon, gap, and UI as nav.
	//    Clicking About navigates INLINE to NavAbout (NO separate About window!).
	settingsBtn := findButtonUnclipped(t, tt, "Settings…")
	aboutBtn := findButtonUnclipped(t, tt, "About")
	settingsIcon := findUnclipped(t, tt, "Sidebar Icon settings")
	aboutIcon := findUnclipped(t, tt, "Sidebar Icon "+NavAbout)
	assertDIPNear(t, "settings.X", settingsBtn.X, SidebarNavTileLeft, tol)
	assertDIPNear(t, "settings.W", settingsBtn.W, SidebarItemTileSize, tol)
	assertDIPNear(t, "settings.H", settingsBtn.H, SidebarItemTileSize, tol)
	assertDIPNear(t, "settings.icon.W", settingsIcon.W, SidebarItemIconSize, tol)
	assertDIPNear(t, "settings.icon.H", settingsIcon.H, SidebarItemIconSize, tol)
	assertDIPNear(t, "about.X", aboutBtn.X, SidebarNavTileLeft, tol)
	assertDIPNear(t, "about.W", aboutBtn.W, SidebarItemTileSize, tol)
	assertDIPNear(t, "about.H", aboutBtn.H, SidebarItemTileSize, tol)
	assertDIPNear(t, "about.icon.W", aboutIcon.W, SidebarItemIconSize, tol)
	assertDIPNear(t, "about.icon.H", aboutIcon.H, SidebarItemIconSize, tol)
	assertDIPNear(t, "bottom gap parity", aboutBtn.Y-(settingsBtn.Y+settingsBtn.H), SidebarItemGap, tol)
	if settingsBtn.Y < 580 || aboutBtn.Y <= settingsBtn.Y {
		t.Errorf("expected Settings (Y=%.1f) and About (Y=%.1f) pinned at bottom of 740px rail", settingsBtn.Y, aboutBtn.Y)
	}
	if _, exists := tt.Find("Sidebar Label settings"); exists {
		t.Error("bottom Settings button should not show a caption label")
	}
	if _, exists := tt.Find("Sidebar Label about"); exists {
		t.Error("bottom About button should not show a caption label")
	}

	if err := tt.Click("About"); err != nil {
		t.Fatalf("click About: %v", err)
	}
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavAbout {
		t.Fatalf("selectedNav after About click = %q, want %q", got, NavAbout)
	}
	if _, exists := tt.Find("Search Welcome"); exists {
		t.Fatal("did not expect Search Welcome input on About page")
	}
	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect redundant Welcome Page Title on About page")
	}
	if aboutWinCalls != 0 {
		t.Fatalf("aboutWinCalls = %d, want 0 (About must render inline, never open a separate window)", aboutWinCalls)
	}
	if _, ok := tt.Find("Welcome About Page"); !ok {
		t.Fatal("expected inline Welcome About Page")
	}
	if _, ok := tt.Find("Sidebar Selected Highlight bottom"); !ok {
		t.Fatal("expected bottom group traveling selected highlight when About is active")
	}
	if err := tt.Click("Check for Updates"); err != nil {
		t.Fatalf("click Check for Updates on inline About page: %v", err)
	}
	tt.Frame()
	if updateCalls != 1 {
		t.Fatalf("updateCalls = %d, want 1", updateCalls)
	}
	if !tt.HasText("Up to date") {
		t.Fatal("expected Up to date status after Check for Updates")
	}

	if err := tt.Click("Settings…"); err != nil {
		t.Fatalf("click Settings: %v", err)
	}
	if len(settingsCalls) != 1 || settingsCalls[0] != "" {
		t.Fatalf("settingsCalls = %v, want [\"\"]", settingsCalls)
	}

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

		// Windows: no top-left traffic lights, so the 40x40 logo sits symmetrically at (20, 20)
		// instead of leaving a 54 DIP macOS traffic-light void above it.
		tt.SetTitleBar(winTB)
		tt.Frame()
		tt.Frame()

		winLogo := findUnclipped(t, tt, "BeePlayer Brand Logo")
		assertDIPNear(t, "win.logo.X", winLogo.X, 20, tol)
		assertDIPNear(t, "win.logo.Y", winLogo.Y, 20, tol)

		// Header controls sit cleanly below Windows's 32 DIP caption buttons and stay flush-right at W - PagePadX.
		quickOpen := findUnclipped(t, tt, "Quick Open")
		if quickOpen.Y < winTB.Bottom {
			t.Fatalf("expected Quick Open (Y=%.1f) below Windows caption buttons (Bottom=%.1f)", quickOpen.Y, winTB.Bottom)
		}
		assertDIPNear(t, "win.quickOpen.Right", quickOpen.X+quickOpen.W, 1080-PagePadX, tol)

		// macOS: traffic lights on the left keep full clearance above the logo.
		tt.SetTitleBar(macTB)
		tt.Frame()
		tt.Frame()

		macLogo := findUnclipped(t, tt, "BeePlayer Brand Logo")
		assertDIPNear(t, "mac.logo.Y", macLogo.Y, 44, tol)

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

		aboutBtn := findButtonUnclipped(t, tt, "About")
		if aboutBtn.Y < winTB.Bottom {
			t.Fatalf("expected compact header button (Y=%.1f) below Windows caption bar (%.1f)", aboutBtn.Y, winTB.Bottom)
		}
		padX := compactPagePadXForWidth(winW)
		assertDIPNear(t, "compact.win.about.Right", aboutBtn.X+aboutBtn.W, winW-padX, tol)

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
		assertDIPNear(t, "win.layer2TopSpacer.H", secHeader.H, 36+2, tol)
		assertDIPNear(t, "win.settingsHeader.H", settingsHeader.H, 36+HeaderRowH+HeaderBarGap, tol)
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

		logo := findUnclipped(t, tt, "BeePlayer Brand Logo")
		logoCenterY := logo.Y + logo.H/2
		assertDIPNear(t, "winCustom.logo.Y", logo.Y, 20, tol)
		assertDIPNear(t, "winCustom.logo.CenterY", logoCenterY, 40, tol)

		checkRoute := func(routeName string) {
			t.Helper()
			minBtn := findUnclipped(t, tt, "Minimize Window")
			maxBtn := findUnclipped(t, tt, "Maximize Window")
			closeBtn := findUnclipped(t, tt, "Close Window")
			if !(minBtn.X < maxBtn.X && maxBtn.X < closeBtn.X) {
				t.Fatalf("%s: expected Minimize -> Maximize -> Close order, got min=%+v max=%+v close=%+v", routeName, minBtn, maxBtn, closeBtn)
			}
			// Custom window controls stay vertically aligned with the 40x40 BeePlayer logo (CenterY == 40)
			// and anchored near the top-right edge across every Cinema route with zero jump.
			assertDIPNear(t, routeName+".close.CenterY", closeBtn.Y+closeBtn.H/2, logoCenterY, tol)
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
