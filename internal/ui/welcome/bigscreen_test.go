package welcome

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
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
		if tk.SecondaryFontSize < 15 || tk.SecondaryFontSize > 16 {
			t.Fatalf("vw=%v: SecondaryFontSize = %v, want 15..16", vw, tk.SecondaryFontSize)
		}
		if tk.BodyFontSize < 18 || tk.BodyFontSize > 20 {
			t.Fatalf("vw=%v: BodyFontSize = %v, want 18..20", vw, tk.BodyFontSize)
		}
		if tk.CardTitleFontSize < 18 || tk.CardTitleFontSize > 22 {
			t.Fatalf("vw=%v: CardTitleFontSize = %v, want 18..22", vw, tk.CardTitleFontSize)
		}
		if tk.HeroTitleFontSize < 36 || tk.HeroTitleFontSize > 48 {
			t.Fatalf("vw=%v: HeroTitleFontSize = %v, want 36..48", vw, tk.HeroTitleFontSize)
		}
		if tk.MinFontSize < 14 {
			t.Fatalf("vw=%v: MinFontSize = %v, must be >= 14", vw, tk.MinFontSize)
		}
		if tk.RailWidth < 104 {
			t.Fatalf("vw=%v: RailWidth = %v, want >= 104 DIP", vw, tk.RailWidth)
		}
		if tk.RowMinHeight < 54 {
			t.Fatalf("vw=%v: RowMinHeight = %v, want >= 54 DIP", vw, tk.RowMinHeight)
		}
		if tk.OverscanPadX < 48 || tk.OverscanPadY < 27 {
			t.Fatalf("vw=%v: Overscan = %vx%v, want >= 48x27", vw, tk.OverscanPadX, tk.OverscanPadY)
		}
		if tk.FocusRingWidth < 2.5 || tk.FocusRingWidth > 3.5 {
			t.Fatalf("vw=%v: FocusRingWidth = %v, want 2.5..3", vw, tk.FocusRingWidth)
		}
		if tk.FocusScale < 1.05 {
			t.Fatalf("vw=%v: FocusScale = %v, want >= 1.07", vw, tk.FocusScale)
		}
		if !tk.HideHoverMicro {
			t.Fatalf("vw=%v: expected HideHoverMicro=true in Big Screen mode", vw)
		}

		// Verify horizontal poster shelf converges to 4–5 visible cards per row.
		avail := vw - tk.RailWidth - 2*tk.OverscanPadX
		visible := avail / (tk.PosterCardWidth + tk.ShelfGap)
		if visible < 3.8 || visible > 5.3 {
			t.Fatalf("vw=%v: visible poster cards = %.2f (cardW=%v, gap=%v), want ~4..5", vw, visible, tk.PosterCardWidth, tk.ShelfGap)
		}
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

	tt := ui.NewTester(w.View(), 1280, 720)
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

	// Rail reactively widens to 108 DIP without restart; bottom Input Glyph Legend Bar appears.
	bigRail, ok := tt.Find("Welcome Sidebar Rail")
	if !ok {
		t.Fatal("Welcome Sidebar Rail missing in Big Screen mode")
	}
	if bigRail.W < 104 {
		t.Fatalf("Big Screen rail width = %v, want >= 104 DIP", bigRail.W)
	}
	if _, ok := tt.Find("Input Glyph Legend Bar"); !ok {
		t.Fatal("expected Input Glyph Legend Bar in Big Screen mode")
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
	w.setFocusedCard(CardContextTarget{
		MediaID:    "m1",
		ContinueID: "c1",
		Title:      "Dune: Part Two",
		Watched:    false,
		IsContinue: true,
		Scope:      "nav:" + NavHome,
		FocusKey:   "continue:c1",
	})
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
	if !tt.HasText("Mark Watched") || !tt.HasText("Switch Version") || !tt.HasText("Fix Match") || !tt.HasText("Remove from Continue Watching") {
		t.Fatal("expected all 4 TV context menu actions rendered")
	}

	// ActionBack dismisses context menu cleanly.
	if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote}) {
		t.Fatal("expected ActionBack to dismiss TV card context menu")
	}
	tt.Frame()
	if w.HasCardContextMenu() {
		t.Fatal("expected HasCardContextMenu=false after ActionBack")
	}

	// 4. ActionMenu opens Settings and toggles back to Home.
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

func TestLANPairModalLifecycleQRAndCallbacks(t *testing.T) {
	resetBigScreenPlatform(t)
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	var (
		mu          sync.Mutex
		addedSource tvcontrol.MediaSource
		castURL     string
	)
	w.OnLANPairCallbacks = func() tvcontrol.LANPairCallbacks {
		return tvcontrol.LANPairCallbacks{
			AddSource: func(_ context.Context, src tvcontrol.MediaSource) error {
				mu.Lock()
				addedSource = src
				mu.Unlock()
				return nil
			},
			Cast: func(_ context.Context, rawURL string) error {
				mu.Lock()
				castURL = rawURL
				mu.Unlock()
				return nil
			},
			DiagnosticLogs: func(_ context.Context) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("beeplayer diagnostics\n")), nil
			},
		}
	}

	tt := ui.NewTester(w.View(), 1280, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Navigate to Sources and verify Pair Phone (QR) button is accessible.
	w.SelectNav(NavSources)
	tt.Frame()
	if _, ok := tt.Find("Pair Phone (QR)"); !ok {
		t.Fatal("expected Pair Phone (QR) button in Sources view")
	}

	info, err := w.OpenLANPairModal()
	if err != nil {
		// In restricted sandboxes with no non-loopback IPv4, verify modal error state & clean close.
		tt.Frame()
		if !w.IsLANPairModalOpen() {
			t.Fatal("expected modal open even on start error to show diagnostic message")
		}
		w.CloseLANPairModal()
		tt.Frame()
		if w.IsLANPairModalOpen() {
			t.Fatal("expected modal closed after CloseLANPairModal")
		}
		t.Skipf("skipping live LAN HTTP assertion (no LAN IPv4 available): %v", err)
	}
	tt.Frame()

	if !w.IsLANPairModalOpen() {
		t.Fatal("expected IsLANPairModalOpen=true")
	}
	if len(info.QR) == 0 || info.URL == "" {
		t.Fatalf("expected non-empty QR matrix and URL, got len=%d url=%q", len(info.QR), info.URL)
	}
	if pin := lanPairPIN(info.URL); len(pin) != 7 || pin[3] != '-' {
		t.Fatalf("unexpected PIN format %q from %q", pin, info.URL)
	}
	if _, ok := tt.Find("LAN Pair QR Matrix"); !ok {
		t.Fatal("expected LAN Pair QR Matrix rendered as MyGo boxes")
	}
	if _, ok := tt.Find("LAN Pair PIN"); !ok {
		t.Fatal("expected LAN Pair PIN rendered")
	}

	// Simulate phone submitting a new source and casting a URL over HTTP.
	form := url.Values{
		"protocol": {"webdav"},
		"name":     {"Living Room NAS"},
		"url":      {"https://nas.local/movies"},
	}
	resp, err := http.PostForm(info.URL+"source", form)
	if err != nil {
		t.Fatalf("POST /source failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /source status = %d, want 200", resp.StatusCode)
	}

	castResp, err := http.PostForm(info.URL+"cast", url.Values{"url": {"https://example.com/movie.m3u8"}})
	if err != nil {
		t.Fatalf("POST /cast failed: %v", err)
	}
	_ = castResp.Body.Close()
	if castResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /cast status = %d, want 200", castResp.StatusCode)
	}

	mu.Lock()
	gotSrc := addedSource
	gotCast := castURL
	mu.Unlock()
	if gotSrc.Name != "Living Room NAS" || gotSrc.Protocol != tvcontrol.SourceWebDAV {
		t.Fatalf("AddSource callback got %+v, want Living Room NAS (webdav)", gotSrc)
	}
	if gotCast != "https://example.com/movie.m3u8" {
		t.Fatalf("Cast callback got %q, want https://example.com/movie.m3u8", gotCast)
	}

	tt.Frame()
	if _, ok := tt.Find("LAN Pair Live Feedback"); !ok {
		t.Fatal("expected live feedback panel after phone activity")
	}

	// Close modal -> server must stop listening cleanly.
	w.CloseLANPairModal()
	tt.Frame()
	if w.IsLANPairModalOpen() {
		t.Fatal("expected IsLANPairModalOpen=false after CloseLANPairModal")
	}
	if _, err := http.Get(info.URL); err == nil {
		t.Fatal("expected pairing HTTP server to be closed after CloseLANPairModal")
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
