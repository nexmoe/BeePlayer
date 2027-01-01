package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

func resetBigScreenPlatform(t *testing.T) {
	t.Helper()
	prevBig := platform.IsBigScreen()
	platform.SetBigScreenMode(false)
	platform.SetTVDeviceDetected(false)
	t.Cleanup(func() {
		platform.SetBigScreenMode(prevBig)
		platform.SetTVDeviceDetected(false)
	})
}

func TestBigScreenScaleTokensAndFontFloors(t *testing.T) {
	resetBigScreenPlatform(t)

	desktop := ScaleTokensFor(false, 1280)
	if desktop.BigScreen {
		t.Fatal("expected desktop tokens to have BigScreen=false")
	}
	if desktop.RailWidth != SidebarRailWidth {
		t.Fatalf("desktop RailWidth = %v, want %v", desktop.RailWidth, SidebarRailWidth)
	}

	for _, vw := range []float32{1280, 1440, 1920} {
		tk := ScaleTokensFor(true, vw)
		if !tk.BigScreen {
			t.Fatalf("vw=%v: expected BigScreen=true", vw)
		}
		if tk.MinFontSize < 14 || tk.SecondaryFontSize < 16 || tk.BodyFontSize < 18 || tk.CardTitleFontSize < 20 || tk.SectionTitleSize < 26 || tk.HeroTitleFontSize < 56 {
			t.Fatalf("vw=%v: typography below TV reading floors: %+v", vw, tk)
		}
		if tk.RailWidth != BigScreenRailWidth {
			t.Fatalf("vw=%v: RailWidth = %v, want %v DIP", vw, tk.RailWidth, BigScreenRailWidth)
		}
		if tk.RailTileSize != BigScreenRailTileSize || tk.RailIconSize != BigScreenRailIconSize {
			t.Fatalf("vw=%v: Rail tile/icon = %v/%v, want %v/%v", vw, tk.RailTileSize, tk.RailIconSize, BigScreenRailTileSize, BigScreenRailIconSize)
		}
		if tk.RowMinHeight < 60 || tk.OverscanPadX < 48 {
			t.Fatalf("vw=%v: insufficient TV target height or edge clearance: %+v", vw, tk)
		}
		// Artwork grows around its center and must not reach the neighboring card.
		if tk.FocusRingWidth < 2 || tk.FocusScale <= 1 || (tk.FocusScale-1)*tk.PosterCardWidth/2+tk.FocusRingWidth >= tk.ShelfGap {
			t.Fatalf("vw=%v: missing or overlapping TV focus treatment: %+v", vw, tk)
		}
		if tk.ShelfGap != 24 {
			t.Fatalf("vw=%v: ShelfGap = %v, want 24", vw, tk.ShelfGap)
		}
		if !tk.HideHoverMicro {
			t.Fatalf("vw=%v: expected HideHoverMicro=true in Big Screen mode", vw)
		}
	}

	// Verify TV hardware uses the same 48 DIP single alignment axis.
	platform.SetTVDeviceDetected(true)
	tvTk := ScaleTokensFor(true, 1920)
	if tvTk.OverscanPadX != BigScreenTVOverscanPadX {
		t.Fatalf("TV hardware OverscanPadX = %v, want %v", tvTk.OverscanPadX, BigScreenTVOverscanPadX)
	}
	platform.SetTVDeviceDetected(false)

	// Verify 10-foot spotlight & wide video shelf card metrics (Continue Watching height matches 2:3 poster cover).
	platform.SetBigScreenMode(true)
	actW, inactW, cardH := spotlightCardMetrics()
	if actW < cardH*16/9-1 || actW > cardH*16/9+1 || cardH != inactW*1.5 {
		t.Fatalf("spotlightCardMetrics = (%v, %v, %v), want 16:9 and 2:3 covers", actW, inactW, cardH)
	}
	if vidW := shelfCardWidth(246, 208, 28); vidW < 340 {
		t.Fatalf("Big Screen video shelfCardWidth = %v, want >= 340", vidW)
	}
}

func TestBigScreenReactiveToggleRailGlyphsAndReducedGlass(t *testing.T) {
	resetBigScreenPlatform(t)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	toggled := 0
	w.OnToggleBigScreen = func() {
		toggled++
		platform.SetBigScreenMode(!platform.IsBigScreen())
	}

	tt := ui.NewTester(w.View(), 1440, 810)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Desktop baseline: 80 DIP rail, no Input Glyph Legend Bar.
	railRect, ok := tt.Find("Welcome Sidebar Rail")
	if !ok {
		t.Fatal("Welcome Sidebar Rail not found")
	}
	assertDIPNear(t, "desktop rail width", railRect.W, SidebarRailWidth, 1.0)
	if _, exists := tt.Find("Input Glyph Legend Bar"); exists {
		t.Fatal("did not expect Input Glyph Legend Bar in desktop mode")
	}

	// Click desktop Big Screen Mode entry point button in left icon rail.
	if err := tt.Click("Big Screen Mode"); err != nil {
		t.Fatalf("click Big Screen Mode button: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if toggled != 1 || !platform.IsBigScreen() {
		t.Fatalf("toggled=%d IsBigScreen=%v, want 1 and true", toggled, platform.IsBigScreen())
	}

	// Return to the shelf before checking the collapsed rail.
	if err := tt.Focus("Continue Severance"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	title := findUnclipped(t, tt, "Spotlight Title")
	bigRail, ok := tt.Find("Welcome Sidebar Rail")
	if !ok {
		t.Fatal("Welcome Sidebar Rail missing in Big Screen mode")
	}
	assertDIPNear(t, "Big Screen rail width", bigRail.W, BigScreenRailWidth, 1.0)
	if _, ok := tt.Find("Sidebar Selected Highlight primary"); !ok {
		t.Fatal("expected Sidebar Selected Highlight preserved in Big Screen mode")
	}
	if _, exists := tt.Find("Sidebar Selected Highlight bottom"); exists {
		t.Fatal("bottom Big Screen toggle icon must not render a competing Layer 1 selected highlight circle")
	}
	w.NavigateBack()
	tt.Frame()
	focusedRail := findUnclipped(t, tt, "Welcome Sidebar Rail")
	if !tt.Focused("Home") || focusedRail.W <= bigRail.W {
		t.Fatal("expected Back to expand the sidebar on Home")
	}
	if _, ok := tt.Find("TV Navigation " + NavHome); !ok {
		t.Fatal("expected Home label in the expanded sidebar")
	}
	assertDIPNear(t, "expanded rail does not shift Home", findUnclipped(t, tt, "Spotlight Title").X, title.X, 1)
	glyphBar, ok := tt.Find("Input Glyph Legend Bar")
	if !ok {
		t.Fatal("expected Input Glyph Legend Bar in Big Screen mode")
	}
	assertDIPNear(t, "floating glyph pill height", glyphBar.H, BigScreenGlyphBarHeight, 1.0)
	if glyphBar.W >= 900 {
		t.Fatalf("expected compact floating glyph pill, got full-width bar W=%v", glyphBar.W)
	}
	if _, ok := tt.Find("Exit Big Screen"); !ok {
		t.Fatal("expected Exit Big Screen rail button when in Big Screen mode")
	}

	// Dynamic input device glyph switching (Xbox -> PlayStation -> Remote).
	w.SetInputDevice(gamepad.DeviceXbox)
	tt.Frame()
	if _, ok := tt.Find("Glyph Button LB"); !ok {
		t.Fatal("expected Xbox LB glyph hint")
	}
	w.SetInputDevice(gamepad.DevicePlayStation)
	tt.Frame()
	if _, ok := tt.Find("Glyph Button ×"); !ok {
		t.Fatal("expected PlayStation × glyph hint")
	}
	w.SetInputDevice(gamepad.DeviceRemote)
	tt.Frame()
	if _, ok := tt.Find("Glyph Button OK"); !ok {
		t.Fatal("expected Remote OK glyph hint")
	}

	// Low-end TV glass downgrade hook.
	if w.ReducedGlass() {
		t.Fatal("expected ReducedGlass=false by default")
	}
	w.SetReducedGlass(true)
	tt.Frame()
	if !w.ReducedGlass() {
		t.Fatal("expected ReducedGlass=true after SetReducedGlass(true)")
	}

	// Exit Big Screen live: rail restores to 80 DIP and glyph bar disappears.
	platform.SetBigScreenMode(false)
	tt.Frame()
	tt.Frame()
	restoredRail, ok := tt.Find("Welcome Sidebar Rail")
	if !ok {
		t.Fatal("Welcome Sidebar Rail missing after exiting Big Screen")
	}
	assertDIPNear(t, "restored desktop rail width", restoredRail.W, SidebarRailWidth, 1.0)
	if _, exists := tt.Find("Input Glyph Legend Bar"); exists {
		t.Fatal("expected Input Glyph Legend Bar hidden after exiting Big Screen")
	}
	assertReactiveClean(t, tt)
}

func TestWelcomeAuxSheetWithAllEmbeddedWindows(t *testing.T) {
	resetBigScreenPlatform(t)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	core := player.NewCore(1, player.CoreDeps{Config: cfg})

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	if w.HasAuxSheet() {
		t.Fatal("expected HasAuxSheet=false initially")
	}

	// Mount all 5 embedded auxiliary windows through OpenAuxSheet.
	subWin := windows.NewSubChooseWindow(core, nil, cfg, t.TempDir())
	filterWin := windows.NewFilterWindow(config.VideoFilters, core, config.NewFilterStore(cfg), cfg)
	inspWin := windows.NewInspectorWindow(core, cfg)
	lg := logger.New(100)
	lg.SetWriter(nil)
	lg.SetLevel(logger.LevelVerbose)
	lg.Log(logger.MakeSubsystem("app", ""), logger.LevelDebug, "Aux sheet log test")
	logWin := windows.NewLogWindow(lg, cfg)
	t.Cleanup(logWin.Close)
	guideWin := windows.NewGuideWindow(cfg)

	cases := []struct {
		title string
		view  func()
		check func(t *testing.T)
	}{
		{
			title: "Online Subtitles",
			view:  subWin.EmbeddedView(w.CloseAuxSheet),
			check: func(t *testing.T) {
				if subWin.IsOpen() {
					t.Fatal("SubChooseWindow should remain embedded without OS window")
				}
			},
		},
		{
			title: "Video Filters",
			view:  filterWin.EmbeddedView(w.CloseAuxSheet),
			check: func(t *testing.T) {
				if filterWin.IsOpen() {
					t.Fatal("FilterWindow should remain embedded without OS window")
				}
			},
		},
		{
			title: "Media Inspector",
			view:  inspWin.EmbeddedView(w.CloseAuxSheet),
			check: func(t *testing.T) {
				if inspWin.IsOpen() {
					t.Fatal("InspectorWindow should remain embedded without OS window")
				}
				if _, ok := tt.Find("Inspector Tabs"); !ok {
					t.Fatal("expected Inspector Tabs mounted inside Aux Sheet")
				}
			},
		},
		{
			title: "Log Viewer",
			view:  logWin.EmbeddedView(w.CloseAuxSheet),
			check: func(t *testing.T) {
				if !tt.HasText("Aux sheet log test") {
					t.Fatal("expected live log entry inside Aux Sheet")
				}
			},
		},
		{
			title: "Quick Guide",
			view:  guideWin.EmbeddedView(w.CloseAuxSheet),
			check: func(t *testing.T) {
				if !tt.HasText("Welcome to BeePlayer") {
					t.Fatal("expected Guide title inside Aux Sheet")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			w.OpenAuxSheet(tc.title, tc.view)
			tt.Frame()
			if !w.HasAuxSheet() {
				t.Fatalf("expected HasAuxSheet=true for %s", tc.title)
			}
			if _, ok := tt.Find("Welcome Aux Sheet"); !ok {
				t.Fatalf("expected Welcome Aux Sheet overlay for %s", tc.title)
			}
			if !tt.HasText(tc.title) {
				t.Fatalf("expected Aux Sheet header title %q", tc.title)
			}
			tc.check(t)

			// Dismiss via ActionBack / NavigateBack.
			if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceXbox}) {
				t.Fatalf("expected ActionBack to dismiss Aux Sheet %s", tc.title)
			}
			tt.Frame()
			if w.HasAuxSheet() {
				t.Fatalf("expected HasAuxSheet=false after ActionBack for %s", tc.title)
			}
		})
	}

	// Verify Close button click also dismisses Aux Sheet in Big Screen mode.
	platform.SetBigScreenMode(true)
	w.OpenAuxSheet("Big Screen Guide", guideWin.EmbeddedView(w.CloseAuxSheet))
	tt.Frame()
	if err := tt.Click("Close Aux Sheet"); err != nil {
		t.Fatalf("click Close Aux Sheet: %v", err)
	}
	tt.Frame()
	if w.HasAuxSheet() {
		t.Fatal("expected Aux Sheet closed after clicking Close button")
	}
	assertReactiveClean(t, tt)
}

func TestFocusMemoryGamepadActionsAndLongPressContextMenu(t *testing.T) {
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1280, 720)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// 1. CurrentNav accessor & ActionNextTab / ActionPrevTab cycling.
	if got := w.CurrentNav(); got != NavHome {
		t.Fatalf("initial CurrentNav() = %q, want %q", got, NavHome)
	}
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionNextTab, Pressed: true, Device: gamepad.DeviceXbox}) {
		t.Fatal("expected ActionNextTab to be handled")
	}
	tt.Frame()
	if got := w.CurrentNav(); got != NavAllMedia {
		t.Fatalf("CurrentNav() after NextTab = %q, want %q", got, NavAllMedia)
	}
	if got := w.InputDevice(); got != gamepad.DeviceXbox {
		t.Fatalf("InputDevice() = %v, want DeviceXbox", got)
	}
	// Shoulders switch primary destinations when the sidebar owns focus.
	if !w.NavigateBack() || !tt.Focused("Library") {
		t.Fatal("Back did not move from library content into the sidebar")
	}
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionPrevTab, Pressed: true, Device: gamepad.DevicePlayStation}) {
		t.Fatal("expected ActionPrevTab to be handled")
	}
	tt.Frame()
	if got := w.CurrentNav(); got != NavHome {
		t.Fatalf("CurrentNav() after PrevTab = %q, want %q", got, NavHome)
	}
	if got := w.InputDevice(); got != gamepad.DevicePlayStation {
		t.Fatalf("InputDevice() = %v, want DevicePlayStation", got)
	}

	// 2. FocusMemory stores & restores per-route focus keys.
	w.rememberFocus("nav:"+NavHome, "poster:home:movies:m1")
	w.OpenDetail("m1")
	tt.Frame()
	w.rememberFocus("detail:m1", "play-cta")
	if key, ok := w.FocusMemory().Restore("nav:" + NavHome); !ok || key != "poster:home:movies:m1" {
		t.Fatalf("FocusMemory Restore(home) = (%q, %v), want poster:home:movies:m1", key, ok)
	}
	// ActionBack closes Detail and returns to Home.
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote}) {
		t.Fatal("expected ActionBack to close Detail")
	}
	tt.Frame()
	if w.detailID.Peek() != "" {
		t.Fatal("expected Detail closed after ActionBack")
	}

	// 3. Long-press Confirm opens inline TV Card Context Menu on focused/active card.
	if err := tt.Focus("Continue Severance"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !w.HandleGamepadAction(gamepad.Event{
		Action:    gamepad.ActionConfirm,
		Pressed:   true,
		LongPress: true,
		Device:    gamepad.DeviceRemote,
	}) {
		t.Fatal("expected long-press ActionConfirm to open TV card context menu")
	}
	tt.Frame()
	if !w.HasCardContextMenu() {
		t.Fatal("expected HasCardContextMenu=true")
	}
	if _, ok := tt.Find("TV Card Context Menu"); !ok {
		t.Fatal("expected TV Card Context Menu overlay")
	}
	if !tt.HasText("Mark Watched") || !tt.HasText("Favorited") || tt.HasText("Switch Version") || !tt.HasText("Fix Match") || !tt.HasText("Remove from Continue Watching") {
		t.Fatal("expected available actions only, with no version picker for a single source")
	}

	// ActionBack dismisses context menu cleanly.
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote}) {
		t.Fatal("expected ActionBack to dismiss TV card context menu")
	}
	tt.Frame()
	if w.HasCardContextMenu() {
		t.Fatal("expected HasCardContextMenu=false after ActionBack")
	}

	// 4. Menu is contextual on cards. Back dismisses it, then enters the sidebar.
	if !tt.Focused("Continue Severance") {
		t.Fatal("Back should restore the card that opened the menu")
	}
	w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionMenu, Pressed: true, Device: gamepad.DeviceXbox})
	tt.Frame()
	if _, ok := tt.Find("TV Card Context Menu"); !ok || w.CurrentNav() != NavHome {
		t.Fatal("Menu on Continue Watching should open the card menu over Home")
	}
	w.NavigateBack()
	tt.Frame()
	w.NavigateBack()
	tt.Frame()
	if !tt.Focused("Home") {
		t.Fatal("Back did not reach the sidebar")
	}
	// Menu on the sidebar opens Settings and toggles back to Home.
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionMenu, Pressed: true, Device: gamepad.DeviceXbox}) {
		t.Fatal("expected ActionMenu to open Settings")
	}
	tt.Frame()
	if got := w.CurrentNav(); got != NavSettings {
		t.Fatalf("CurrentNav() after ActionMenu = %q, want %q", got, NavSettings)
	}
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionMenu, Pressed: true, Device: gamepad.DeviceXbox}) {
		t.Fatal("expected second ActionMenu to return Home")
	}
	tt.Frame()
	if got := w.CurrentNav(); got != NavHome {
		t.Fatalf("CurrentNav() after toggling ActionMenu = %q, want %q", got, NavHome)
	}

	// 5. ClearPosterCache evicts in-memory posters safely.
	w.thumbMu.Lock()
	w.putPosterLocked("test-key", nil)
	w.thumbMu.Unlock()
	w.ClearPosterCache()
	if _, found := w.peekPoster("test-key"); found {
		t.Fatal("expected ClearPosterCache to evict cached entries")
	}
	assertReactiveClean(t, tt)
}

func TestBigScreenDesktopDPad(t *testing.T) {
	t.Run("user navigates the library rail after the Android TV probe completes", func(t *testing.T) {
		// Given a mounted library that starts before the host reports TV capability.
		resetBigScreenPlatform(t)
		w := New(WelcomeDeps{})
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Frame()
		platform.SetTVDeviceDetected(true)
		tt.Frame()
		tt.Frame()
		home := w.focusEls["rail|"+NavHome]
		if !home.Valid() || platform.IsBigScreen() {
			t.Fatal("TV detection did not mount the rail independently of the desktop preference")
		}
		// When a controller moves down one item and confirms.
		home.Focus()
		tt.Frame()
		w.NavigateGamepadFocus(gamepad.ActionDown)
		tt.Frame()
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Frame()
		// Then the library opens and the controller can return home.
		if got := w.CurrentNav(); got != NavAllMedia {
			t.Fatalf("after Down + Confirm: %s", got)
		}
		w.NavigateBack()
		tt.Frame()
		if !tt.Focused("Library") {
			t.Fatal("Back did not return to Library in the sidebar")
		}
		w.NavigateGamepadFocus(gamepad.ActionUp)
		tt.Frame()
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Frame()
		if got := w.CurrentNav(); got != NavHome {
			t.Fatalf("after Up + Confirm: %s", got)
		}
		assertReactiveClean(t, tt)
	})
}

func TestBigScreenLeftAlignmentAndUniformLiveScaling(t *testing.T) {
	resetBigScreenPlatform(t)
	const tol float32 = 1.0

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1440, 1200)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()
	tt.Frame()

	// Start in desktop mode, then toggle Big Screen Mode LIVE to verify every
	// layout padding, header control, tab bar, hero, shelf, grid, and detail view
	// reactively re-aligns to the exact same vertical left axis and scales uniformly.
	platform.SetBigScreenMode(true)
	tt.Frame()
	tt.Frame()

	wantX := BigScreenRailWidth + BigScreenOverscanPadX

	// 1. Home: Hero Editorial, Continue Watching, Recently Added, and Sources all share wantX.
	spotTitle := findUnclipped(t, tt, "Spotlight Title")
	contHdr := findUnclipped(t, tt, "Section Title Continue Watching")
	contCard := findButtonUnclipped(t, tt, "Continue Severance")
	contThumb := findUnclipped(t, tt, "Continue Thumb Severance")
	addedHdr := findUnclipped(t, tt, "Section Title Recently Added")
	posterCard := findButtonUnclipped(t, tt, "Dune: Part Two")
	posterThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
	posterTitle := findUnclipped(t, tt, "Poster Title Dune: Part Two")
	srcHdr := findUnclipped(t, tt, "Section Title My Sources")
	srcTile := findButtonUnclipped(t, tt, "Source Overview Cloudflare R2")

	assertDIPNear(t, "bigScreen.spotlightTitle.X", spotTitle.X, wantX, tol)
	assertDIPNear(t, "bigScreen.continueHeader.X", contHdr.X, wantX, tol)
	assertDIPNear(t, "bigScreen.continueCard.X", contCard.X, wantX, tol)
	assertDIPNear(t, "bigScreen.continueThumb.X", contThumb.X, wantX, tol)
	assertDIPNear(t, "bigScreen.continueThumb.H==posterThumb.H", contThumb.H, posterThumb.H, tol)
	assertDIPNear(t, "bigScreen.recentlyAddedHeader.X", addedHdr.X, wantX, tol)
	assertDIPNear(t, "bigScreen.firstPosterCard.X", posterCard.X, wantX, tol)
	assertDIPNear(t, "bigScreen.firstPosterThumb.X", posterThumb.X, wantX, tol)
	assertDIPNear(t, "bigScreen.firstPosterTitle.X", posterTitle.X, wantX, tol)
	assertDIPNear(t, "bigScreen.sourcesHeader.X", srcHdr.X, wantX, tol)
	assertDIPNear(t, "bigScreen.sourceTile.X", srcTile.X, wantX, tol)

	// Focus grows around the center and stays clear of the rail.
	if err := tt.Focus("Dune: Part Two"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	focusedThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
	assertDIPNear(t, "focused poster center", focusedThumb.X+focusedThumb.W/2, posterThumb.X+posterThumb.W/2, tol)
	if focusedThumb.X <= BigScreenRailWidth || focusedThumb.W <= posterThumb.W {
		t.Fatalf("focused poster not enlarged within the shelf: %+v", focusedThumb)
	}

	// Header controls share a common height and align to the page margins.
	letterRect := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	assertDIPNear(t, "bigScreen.lettering.X", letterRect.X, wantX, tol)
	assertDIPNear(t, "bigScreen.lettering.H", letterRect.H, 32, tol)

	quickOpen := findUnclipped(t, tt, "Quick Open")
	assertDIPNear(t, "bigScreen.quickOpen.W", quickOpen.W, quickOpen.H, tol)
	if quickOpen.H < 50 || quickOpen.H > 64 {
		t.Errorf("Quick Open height = %v", quickOpen.H)
	}
	assertDIPNear(t, "bigScreen.quickOpen.Right", quickOpen.X+quickOpen.W, 1440-BigScreenOverscanPadX, tol)

	searchBox := findUnclipped(t, tt, "Search Welcome")
	if searchBox.W < 300 || searchBox.X+searchBox.W > quickOpen.X {
		t.Errorf("Search box too narrow or overlapping Quick Open: %+v", searchBox)
	}
	assertDIPNear(t, "bigScreen.search.H", searchBox.H, quickOpen.H, tol)

	// Poster card width scaled cleanly in 212..248 DIP range.
	if posterCard.W < 212 || posterCard.W > 248 {
		t.Fatalf("bigScreen.posterCard.W = %.1f, want 212..248", posterCard.W)
	}

	// 2. Library Grid: header lettering aligns to wantX, category tabs sit right of lettering, and posters share wantX.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()
	libLettering := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	libTabs := findUnclipped(t, tt, "Library Category Tabs")
	libPoster := findButtonUnclipped(t, tt, "Dune: Part Two")
	assertDIPNear(t, "bigScreen.libraryLettering.X", libLettering.X, wantX, tol)
	assertDIPNear(t, "bigScreen.libraryTabs.X", libTabs.X, libLettering.X+libLettering.W+36, tol)
	assertDIPNear(t, "bigScreen.libraryPoster.X", libPoster.X, wantX, tol)
	if libPoster.W < 212 {
		t.Fatalf("bigScreen.libraryPoster.W = %.1f, want >= 212 DIP", libPoster.W)
	}

	// 3. Detail View: floating Back button, Hero Title, Overview, and Stills share wantX.
	w.OpenDetail("m-dune")
	tt.Advance(500 * time.Millisecond)
	detailBack := findButtonUnclipped(t, tt, "Back")
	detailTitle := findUnclipped(t, tt, "Detail Hero Title")
	detailOverview := findUnclipped(t, tt, "Detail Overview Text")
	stillsHdr := findUnclipped(t, tt, "Section Title Stills")

	assertDIPNear(t, "bigScreen.detailBack.X", detailBack.X, wantX, tol)
	assertDIPNear(t, "bigScreen.detailBack.W", detailBack.W, BigScreenRailTileSize, tol)
	assertDIPNear(t, "bigScreen.detailBack.H", detailBack.H, BigScreenRailTileSize, tol)
	assertDIPNear(t, "bigScreen.detailBack.CenterY", detailBack.Center().Y, quickOpen.Center().Y, tol)
	assertDIPNear(t, "bigScreen.detailTitle.X", detailTitle.X, wantX, tol)
	assertDIPNear(t, "bigScreen.detailOverview.X", detailOverview.X, wantX, tol)
	assertDIPNear(t, "bigScreen.stillsHeader.X", stillsHdr.X, wantX, tol)

	// 4. Exit Big Screen live: everything snaps back cleanly to desktop axis (80 + 28 = 108 DIP).
	w.PopDetail()
	w.SelectNav(NavHome)
	platform.SetBigScreenMode(false)
	tt.Frame()
	tt.Frame()

	desktopX := SidebarRailWidth + PagePadX
	assertDIPNear(t, "restoredDesktop.spotlightTitle.X", findUnclipped(t, tt, "Spotlight Title").X, desktopX, tol)
	assertDIPNear(t, "restoredDesktop.continueHeader.X", findUnclipped(t, tt, "Section Title Continue Watching").X, desktopX, tol)
	assertDIPNear(t, "restoredDesktop.firstPoster.X", findButtonUnclipped(t, tt, "Dune: Part Two").X, desktopX, tol)
	assertDIPNear(t, "restoredDesktop.quickOpen.W", findUnclipped(t, tt, "Quick Open").W, 36, tol)
	assertReactiveClean(t, tt)
}

func TestBigScreenSingleFocusRingOverlayInLightMode(t *testing.T) {
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, int(config.ThemeLight))

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1440, 1200)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Focusing Continue Watching card renders one PassThrough focus ring overlay flush with Continue Thumb.
	if err := tt.Focus("Continue Severance"); err != nil {
		t.Fatalf("focus Continue Severance: %v", err)
	}
	tt.Frame()
	tt.Frame()

	contThumb := findUnclipped(t, tt, "Continue Thumb Severance")
	ring := findUnclipped(t, tt, "BigScreen Focus Ring Overlay")
	assertDIPNear(t, "continue.ring.X", ring.X, contThumb.X, 0.5)
	assertDIPNear(t, "continue.ring.Y", ring.Y, contThumb.Y, 0.5)
	assertDIPNear(t, "continue.ring.W", ring.W, contThumb.W, 0.5)
	assertDIPNear(t, "continue.ring.H", ring.H, contThumb.H, 0.5)

	// Moving focus to a Poster card moves the single overlay ring cleanly to Poster Thumb.
	if err := tt.Focus("Dune: Part Two"); err != nil {
		t.Fatalf("focus Dune: Part Two: %v", err)
	}
	tt.Frame()
	tt.Frame()

	posterThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
	posterRing := findUnclipped(t, tt, "BigScreen Focus Ring Overlay")
	assertDIPNear(t, "poster.ring.X", posterRing.X, posterThumb.X, 0.5)
	assertDIPNear(t, "poster.ring.Y", posterRing.Y, posterThumb.Y, 0.5)
	assertDIPNear(t, "poster.ring.W", posterRing.W, posterThumb.W, 0.5)
	assertDIPNear(t, "poster.ring.H", posterRing.H, posterThumb.H, 0.5)

	assertReactiveClean(t, tt)
}
