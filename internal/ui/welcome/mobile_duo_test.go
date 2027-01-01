package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestMobileEdgeToEdgeSafeAreaBleedAndKeyboardAutoHide(t *testing.T) {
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

	tt := ui.NewTester(w.View(), 402, 874)
	t.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()
	tt.Frame()

	// 1. Immersive Home Hero in Light theme uses BarStyleLight.
	if got := w.LastSystemBarStyle(); got != mygo.BarStyleLight {
		t.Fatalf("immersive Home SystemBarStyle = %q, want %q", got, mygo.BarStyleLight)
	}
	if got := w.LastWindowBgHex(); got != "#FFFFFF" {
		t.Fatalf("Light theme window bg hex = %q, want #FFFFFF", got)
	}

	// 2. Non-immersive Light theme page (Library) uses BarStyleDark AND has zero top/bottom black bars.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()
	if got := w.LastSystemBarStyle(); got != mygo.BarStyleDark {
		t.Fatalf("Light non-immersive Library SystemBarStyle = %q, want %q", got, mygo.BarStyleDark)
	}

	img := tt.Image()
	topPx := img.RGBAAt(20, 12)
	if topPx.R < 230 || topPx.G < 230 || topPx.B < 230 {
		t.Fatalf("expected edge-to-edge Light canvas behind top Dynamic Island (y=12), got RGBA=%+v (black bar regression)", topPx)
	}
	bottomPx := img.RGBAAt(20, 864)
	if bottomPx.R < 200 || bottomPx.G < 200 || bottomPx.B < 200 {
		t.Fatalf("expected edge-to-edge Light bottom nav bleed under Home Indicator (y=864), got RGBA=%+v (black bar regression)", bottomPx)
	}

	// 3. Switch to Dark theme -> SystemBars switches reactively to BarStyleLight and backing hex updates.
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)
	tt.Frame()
	tt.Frame()
	if got := w.LastSystemBarStyle(); got != mygo.BarStyleLight {
		t.Fatalf("Dark theme Library SystemBarStyle = %q, want %q", got, mygo.BarStyleLight)
	}
	if got := w.LastWindowBgHex(); got == "#FFFFFF" || got == "" {
		t.Fatalf("expected dark window bg hex after switching to ThemeDark, got %q", got)
	}

	// 4. Switch back to Light theme, verify Fullscreen Player Route bleeds full-screen and forces BarStyleLight.
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
	tt.Frame()
	host := &stubPlayerRouteHost{
		snap: PlayerRouteSnapshot{Title: "Dune", Playing: true, Position: 30, Duration: 1800},
	}
	w.OpenPlayer(host)
	tt.Frame()
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if got := w.LastSystemBarStyle(); got != mygo.BarStyleLight {
		t.Fatalf("fullscreen player SystemBarStyle = %q, want %q", got, mygo.BarStyleLight)
	}
	playerRect, ok := tt.Find("Welcome Player Route")
	if !ok {
		t.Fatal("expected Welcome Player Route overlay")
	}
	assertDIPNear(t, "playerRoute.X", playerRect.X, 0, tol)
	assertDIPNear(t, "playerRoute.Y", playerRect.Y, 0, tol)
	assertDIPNear(t, "playerRoute.W", playerRect.W, 402, tol)
	assertDIPNear(t, "playerRoute.H", playerRect.H, 874, tol)
	w.ClosePlayer()
	tt.Frame()

	// 5. AuxSheet and OpenURL backdrops bleed edge-to-edge over SafeAreas.
	w.OpenAuxSheet("Inspector", func() {
		ui.Text("Sheet Body").Label("Test Sheet Body")
	})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	auxBackdrop, ok := tt.Find("Welcome Aux Sheet Backdrop")
	if !ok {
		t.Fatal("expected Welcome Aux Sheet Backdrop")
	}
	assertDIPNear(t, "auxBackdrop.Y", auxBackdrop.Y, 0, tol)
	assertDIPNear(t, "auxBackdrop.H", auxBackdrop.H, 874, tol)
	w.CloseAuxSheet()
	tt.Frame()

	w.OpenInlineURLDialog(func(string, bool) {})
	tt.Frame()
	urlBackdrop, ok := tt.Find("Inline Open URL Backdrop")
	if !ok {
		t.Fatal("expected Inline Open URL Backdrop")
	}
	assertDIPNear(t, "urlBackdrop.Y", urlBackdrop.Y, 0, tol)
	assertDIPNear(t, "urlBackdrop.H", urlBackdrop.H, 874, tol)
	w.closeInlineURLDialog()
	tt.Frame()

	// 6. Software keyboard open (safe.Bottom > 120) auto-hides bottom nav bar; closing restores it.
	if _, ok := tt.Find("Welcome Bottom Nav"); !ok {
		t.Fatal("expected Welcome Bottom Nav before keyboard opens")
	}
	tt.SetInsets(59, 0, 300, 0)
	tt.Frame()
	if _, ok := tt.Find("Welcome Bottom Nav"); ok {
		t.Fatal("expected Welcome Bottom Nav hidden while software keyboard is open (safe.Bottom=300)")
	}
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()
	if _, ok := tt.Find("Welcome Bottom Nav"); !ok {
		t.Fatal("expected Welcome Bottom Nav restored when keyboard closes")
	}

	// 7. Landscape notch / horizontal safe area bleed (no left/right black bars in Light mode).
	tt.Resize(874, 402)
	tt.SetInsets(0, 44, 21, 44)
	tt.Frame()
	tt.Frame()
	landImg := tt.Image()
	leftPx := landImg.RGBAAt(10, 200)
	rightPx := landImg.RGBAAt(864, 200)
	if leftPx.R < 230 || leftPx.G < 230 || leftPx.B < 230 {
		t.Fatalf("expected Light canvas bleed into left landscape SafeArea (x=10), got RGBA=%+v", leftPx)
	}
	if rightPx.R < 230 || rightPx.G < 230 || rightPx.B < 230 {
		t.Fatalf("expected Light canvas bleed into right landscape SafeArea (x=864), got RGBA=%+v", rightPx)
	}

	assertReactiveClean(t, tt)
}

func TestResolveSystemBarStyleMatrix(t *testing.T) {
	cases := []struct {
		name             string
		darkTheme        bool
		immersiveHero    bool
		fullscreenPlayer bool
		want             mygo.BarStyle
	}{
		{"light_non_immersive", false, false, false, mygo.BarStyleDark},
		{"light_immersive_hero", false, true, false, mygo.BarStyleLight},
		{"light_fullscreen_player", false, false, true, mygo.BarStyleLight},
		{"dark_non_immersive", true, false, false, mygo.BarStyleLight},
		{"dark_immersive_hero", true, true, false, mygo.BarStyleLight},
		{"dark_fullscreen_player", true, true, true, mygo.BarStyleLight},
	}
	for _, tc := range cases {
		if got := ResolveSystemBarStyle(tc.darkTheme, tc.immersiveHero, tc.fullscreenPlayer); got != tc.want {
			t.Errorf("%s: ResolveSystemBarStyle(%v,%v,%v) = %q, want %q",
				tc.name, tc.darkTheme, tc.immersiveHero, tc.fullscreenPlayer, got, tc.want)
		}
	}
}

func TestIPhoneDuoAllFourPostures(t *testing.T) {
	const tol float32 = 2.0

	t.Run("posture1_folded_cover_466x678", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 466, 678)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		// 1. Tightened 54 DIP bottom nav bar with >= 44 DIP touch targets.
		bottomNav, ok := tt.Find("Welcome Bottom Nav")
		if !ok {
			t.Fatal("expected Welcome Bottom Nav on folded cover 466x678")
		}
		assertDIPNear(t, "folded cover bottomNav.H", bottomNav.H, BottomNavHeightFoldableCover, tol)
		homeBtn := findButtonUnclipped(t, tt, "Home")
		if homeBtn.H < 44-tol {
			t.Errorf("folded cover Home nav target H=%.1f, want >= 44", homeBtn.H)
		}

		// 2. Spotlight card height matches the 2:3 poster-wall cover below (124×186) and still sits cleanly above the fold.
		activeContinue := findButtonUnclipped(t, tt, "Continue Severance")
		posterThumbHome := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
		assertDIPNear(t, "folded cover spotlight cardH==posterThumb.H", activeContinue.H, posterThumbHome.H, tol)
		assertDIPNear(t, "folded cover spotlight cardH", activeContinue.H, 186, tol)
		if activeContinue.Y+activeContinue.H > bottomNav.Y+tol {
			t.Errorf("folded cover spotlight card bottom %.1f overlaps bottom nav top %.1f", activeContinue.Y+activeContinue.H, bottomNav.Y)
		}

		// 3. 2-column spacious poster grid with 16 DIP pad & 12 DIP gap.
		w.SelectNav(NavAllMedia)
		tt.Frame()
		tt.Frame()
		posterGrid := findUnclipped(t, tt, "Poster Wall Grid")
		assertDIPNear(t, "folded cover posterGrid.X", posterGrid.X, 16, tol)
		p1 := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
		p2 := findUnclipped(t, tt, "Poster Thumb Severance")
		assertDIPNear(t, "folded cover 2-col row Y parity", p1.Y, p2.Y, tol)
		assertDIPNear(t, "folded cover 2-col gapX", p2.X-(p1.X+p1.W), 12, tol)

		// 4. Detail view floating Back button has >= 44x44 touch target.
		w.OpenDetail("s-severance")
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
		backBtn := findButtonUnclipped(t, tt, "Back")
		if backBtn.W < 44-tol || backBtn.H < 44-tol {
			t.Errorf("folded cover Detail Back button %.1fx%.1f, want >= 44x44", backBtn.W, backBtn.H)
		}

		assertReactiveClean(t, tt)
	})

	t.Run("posture2_unfolded_landscape_951x669_verticalbar_and_occlusions", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 951, 669)
		t.Cleanup(tt.Close)
		// Inner camera cutout in top-right corner overlapping the header row (Y=28..64) + left vertical bar.
		tt.SetReserved(ui.Reserved{
			VerticalBar: ui.SideLeft,
			Occlusions:  []ui.Rect{{X: 895, Y: 28, W: 36, H: 36}},
		})
		tt.SetInsets(24, 0, 20, 12)
		tt.Frame()
		tt.Frame()

		// 1. Crisp 76 DIP icon rail on the left.
		rail, ok := tt.Find("Welcome Sidebar Rail")
		if !ok {
			t.Fatal("expected Welcome Sidebar Rail on unfolded landscape 951x669")
		}
		assertDIPNear(t, "unfolded landscape rail.W", rail.W, DuoUnfoldedRailWidth, tol)

		// 2. Spotlight card height matches the 2:3 poster-wall cover below (148×222) and remains visible above the fold.
		activeContinue := findButtonUnclipped(t, tt, "Continue Severance")
		posterThumbHome := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
		assertDIPNear(t, "unfolded landscape spotlight cardH==posterThumb.H", activeContinue.H, posterThumbHome.H, tol)
		assertDIPNear(t, "unfolded landscape spotlight cardH", activeContinue.H, 222, tol)
		if activeContinue.Y+activeContinue.H > 669-20+tol {
			t.Errorf("unfolded landscape spotlight card bottom %.1f exceeds visible height %.1f", activeContinue.Y+activeContinue.H, float32(649))
		}

		// 3. Top-right occlusion vertically overlapping header is respected (trailing button clears X=895).
		quickOpen := findUnclipped(t, tt, "Quick Open")
		if quickOpen.X+quickOpen.W > 895-6 {
			t.Errorf("Browse Header trailing button right=%.1f collides with overlapping top-right camera occlusion at X=895", quickOpen.X+quickOpen.W)
		}

		// 3b. When occlusion sits strictly above SafeArea.Top (Y=0..46 vs header at Y=52), header spans cleanly to right edge.
		tt.SetReserved(ui.Reserved{
			VerticalBar: ui.SideLeft,
			Occlusions:  []ui.Rect{{X: 800, Y: 0, W: 140, H: 46}},
		})
		tt.Frame()
		quickOpenFull := findUnclipped(t, tt, "Quick Open")
		if quickOpenFull.X+quickOpenFull.W < 951-30 {
			t.Errorf("Browse Header trailing button right=%.1f unexpectedly dodged non-overlapping top cutout", quickOpenFull.X+quickOpenFull.W)
		}

		// 4. Right-aligned VerticalBar docks 76 DIP rail on right edge without colliding with Detail Floating Header.
		tt.SetInsets(0, 0, 0, 0)
		tt.SetReserved(ui.Reserved{
			VerticalBar: ui.SideRight,
			Occlusions:  []ui.Rect{{X: 16, Y: 10, W: 36, H: 36}},
		})
		tt.Frame()
		tt.Frame()
		rightRail, ok := tt.Find("Welcome Sidebar Rail")
		if !ok {
			t.Fatal("expected right-aligned Welcome Sidebar Rail")
		}
		assertDIPNear(t, "unfolded landscape rightRail.X", rightRail.X, 951-DuoUnfoldedRailWidth, tol)
		assertDIPNear(t, "unfolded landscape rightRail.W", rightRail.W, DuoUnfoldedRailWidth, tol)

		w.OpenDetail("s-severance")
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
		backBtn := findButtonUnclipped(t, tt, "Back")
		if backBtn.X < 16+36+6 {
			t.Errorf("Detail Back button X=%.1f collides with top-left camera occlusion [16..52]", backBtn.X)
		}
		detailHdr := findUnclipped(t, tt, "Detail Floating Header")
		if detailHdr.X+detailHdr.W > rightRail.X+tol {
			t.Errorf("Detail Floating Header right=%.1f overlaps right rail at X=%.1f", detailHdr.X+detailHdr.W, rightRail.X)
		}

		assertReactiveClean(t, tt)
	})

	t.Run("posture3_unfolded_portrait_669x951_3col_grid_and_58dip_nav", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		// Add a 3rd poster item so we can verify 3 posters on row 1.
		lib.cards = append(lib.cards, MediaCard{
			ID: "m-blade", Kind: MediaMovie, Title: "Blade Runner 2049", Year: 2017, Rating: 8.1,
		})
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 669, 951)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Frame()

		// 1. Thumb-reachable 58 DIP Cupertino bottom nav bar.
		bottomNav, ok := tt.Find("Welcome Bottom Nav")
		if !ok {
			t.Fatal("expected Welcome Bottom Nav on unfolded portrait 669x951")
		}
		assertDIPNear(t, "unfolded portrait bottomNav.H", bottomNav.H, BottomNavHeightUnfoldedTall, tol)

		// 1b. Continue Watching cover height matches Home 2:3 poster-wall cover (144×216).
		activeContinue := findButtonUnclipped(t, tt, "Continue Severance")
		posterThumbHome := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
		assertDIPNear(t, "unfolded portrait spotlight cardH==posterThumb.H", activeContinue.H, posterThumbHome.H, tol)
		assertDIPNear(t, "unfolded portrait spotlight cardH", activeContinue.H, 216, tol)

		// 2. Library poster wall upgrades to 3 crisp columns on 669 DIP width.
		w.SelectNav(NavAllMedia)
		tt.Frame()
		tt.Frame()
		p1 := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
		p2 := findUnclipped(t, tt, "Poster Thumb Severance")
		p3 := findUnclipped(t, tt, "Poster Thumb Blade Runner 2049")
		assertDIPNear(t, "3-col poster row Y parity p1==p2", p1.Y, p2.Y, tol)
		assertDIPNear(t, "3-col poster row Y parity p2==p3", p2.Y, p3.Y, tol)
		if !(p1.X < p2.X && p2.X < p3.X) {
			t.Fatalf("expected 3 posters side by side, got X=[%.1f, %.1f, %.1f]", p1.X, p2.X, p3.X)
		}

		// 3. Minimized MiniPlayer renders centered floating pill above 58 DIP bottom nav with 44x44 Play/Pause.
		host := &stubPlayerRouteHost{
			snap: PlayerRouteSnapshot{Title: "Interstellar", Playing: true, Position: 60, Duration: 7200},
		}
		w.OpenPlayer(host)
		w.MinimizePlayer()
		tt.Frame()
		tt.Advance(320 * time.Millisecond)
		tt.Frame()
		miniBar := findUnclipped(t, tt, "Welcome MiniPlayer Bar")
		if miniBar.W > 522 {
			t.Errorf("unfolded portrait MiniPlayer pill width=%.1f, expected sleek centered <= 520 DIP", miniBar.W)
		}
		if miniBar.Y+miniBar.H > bottomNav.Y {
			t.Errorf("MiniPlayer bottom=%.1f overlaps bottom nav top=%.1f", miniBar.Y+miniBar.H, bottomNav.Y)
		}
		playBtn := findButtonUnclipped(t, tt, "MiniPlayer Play Pause")
		if playBtn.W < 44-tol || playBtn.H < 44-tol {
			t.Errorf("MiniPlayer Play/Pause hit target %.1fx%.1f, want >= 44x44", playBtn.W, playBtn.H)
		}

		assertReactiveClean(t, tt)
	})

	t.Run("posture4_half_open_tabletop_and_book_hinge_safe_modals", func(t *testing.T) {
		// Unit-test SplitSafeModalPlacement directly for horizontal and vertical creases.
		hPlace := SplitSafeModalPlacement(ui.Reserved{
			Divisions: []ui.Rect{{X: 0, Y: 460, W: 669, H: 20}},
		}, 669, 951)
		if !hPlace.HasDivision || !hPlace.Horizontal {
			t.Fatalf("expected horizontal division placement, got %+v", hPlace)
		}
		if hPlace.Top < 480 {
			t.Errorf("expected tabletop placement below crease Y=480, got Top=%.1f", hPlace.Top)
		}

		vPlace := SplitSafeModalPlacement(ui.Reserved{
			Divisions: []ui.Rect{{X: 466, Y: 0, W: 20, H: 669}},
		}, 951, 669)
		if !vPlace.HasDivision || vPlace.Horizontal {
			t.Fatalf("expected vertical division placement, got %+v", vPlace)
		}
		if vPlace.Left < 486 {
			t.Errorf("expected book placement to right of crease X=486, got Left=%.1f", vPlace.Left)
		}

		// Render AuxSheet & OpenURL with a tabletop horizontal crease (Y=360..384 on 669x951)
		// and verify neither sheet straddles the physical hinge.
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 669, 951)
		t.Cleanup(tt.Close)
		tt.SetReserved(ui.Reserved{
			Divisions: []ui.Rect{{X: 0, Y: 360, W: 669, H: 24}},
		})
		tt.Frame()

		w.OpenAuxSheet("Tabletop Sheet", func() { ui.Text("Hinge safe") })
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		auxSheet := findUnclipped(t, tt, "Welcome Aux Sheet")
		if auxSheet.Y < 384-tol {
			t.Errorf("AuxSheet Y=%.1f straddles horizontal hinge [360..384]", auxSheet.Y)
		}
		w.CloseAuxSheet()
		tt.Frame()

		w.OpenInlineURLDialog(func(string, bool) {})
		tt.Frame()
		urlDialog := findUnclipped(t, tt, "Inline Open URL Dialog")
		if urlDialog.Y < 384-tol {
			t.Errorf("OpenURL Dialog Y=%.1f straddles horizontal hinge [360..384]", urlDialog.Y)
		}
		w.closeInlineURLDialog()
		tt.Frame()

		// Render AuxSheet with vertical crease (book posture 951x669, crease X=466..486).
		tt.Resize(951, 669)
		tt.SetReserved(ui.Reserved{
			VerticalBar: ui.SideLeft,
			Divisions:   []ui.Rect{{X: 466, Y: 0, W: 20, H: 669}},
		})
		tt.Frame()
		w.OpenAuxSheet("Book Sheet", func() { ui.Text("Right half") })
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		bookSheet := findUnclipped(t, tt, "Welcome Aux Sheet")
		if bookSheet.X < 486-tol {
			t.Errorf("Book posture AuxSheet X=%.1f straddles vertical hinge [466..486]", bookSheet.X)
		}
		w.CloseAuxSheet()
		tt.Frame()

		assertReactiveClean(t, tt)
	})

	// Verify effectiveViewportPosture classifies all 4 postures accurately.
	if got := effectiveViewportPosture(466, 678, ui.Reserved{}); got != platform.PostureFoldableCover {
		t.Errorf("466x678 posture = %v, want PostureFoldableCover", got)
	}
	if got := effectiveViewportPosture(951, 669, ui.Reserved{VerticalBar: ui.SideLeft}); got != platform.PostureFoldableUnfolded {
		t.Errorf("951x669+VerticalBar posture = %v, want PostureFoldableUnfolded", got)
	}
	if got := effectiveViewportPosture(669, 951, ui.Reserved{}); got != platform.PostureFoldableUnfoldedTal {
		t.Errorf("669x951 posture = %v, want PostureFoldableUnfoldedTal", got)
	}
}

func TestMobileGestureStateMachines(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	t.Run("edge_swipe_back_state_machine", func(t *testing.T) {
		var st EdgeSwipeBackState
		// Outside 28 DIP edge zone does not activate.
		if st.Begin(45, 45, t0) {
			t.Fatal("expected localX=45 (> 28 DIP) not to activate edge swipe")
		}
		// Inside 28 DIP zone, slow short drag (< 88 DIP) cancels.
		if !st.Begin(10, 10, t0) {
			t.Fatal("expected localX=10 to activate edge swipe")
		}
		if dx := st.Update(65, t0.Add(200*time.Millisecond)); dx != 55 {
			t.Fatalf("dragX = %.1f, want 55", dx)
		}
		if st.End(65, t0.Add(250*time.Millisecond), false) {
			t.Fatal("expected slow 55 DIP drag (<= 88) to cancel")
		}

		// Drag > 88 DIP commits.
		st.Begin(8, 8, t0)
		st.Update(104, t0.Add(300*time.Millisecond))
		if !st.End(104, t0.Add(350*time.Millisecond), false) {
			t.Fatal("expected 96 DIP drag (> 88) to commit")
		}

		// Fast rightward fling (>= 28 DIP, >= 520 DIP/s) commits.
		st.Begin(8, 8, t0)
		st.Update(48, t0.Add(40*time.Millisecond))
		if !st.End(58, t0.Add(50*time.Millisecond), false) {
			t.Fatal("expected fast rightward fling to commit")
		}

		// System cancel never commits even past distance threshold.
		st.Begin(8, 8, t0)
		st.Update(140, t0.Add(100*time.Millisecond))
		if st.End(140, t0.Add(120*time.Millisecond), true) {
			t.Fatal("expected canceled gesture not to commit")
		}

		// 30% viewport threshold fires one-shot crossing signal for light haptic feedback.
		thresh := EdgeSwipeDismissThreshold(402) // 120.6 DIP
		if thresh < 120 || thresh > 122 {
			t.Fatalf("EdgeSwipeDismissThreshold(402) = %.2f, want ~120.6", thresh)
		}
		st.Begin(10, 10, t0)
		if _, crossed := st.UpdateWithThreshold(100, thresh, t0.Add(100*time.Millisecond)); crossed {
			t.Fatal("expected drag 90 DIP (< 30%) not to cross threshold")
		}
		if _, crossed := st.UpdateWithThreshold(136, thresh, t0.Add(200*time.Millisecond)); !crossed {
			t.Fatal("expected drag 126 DIP (>= 30%) to trigger threshold crossing")
		}
		if _, crossed := st.UpdateWithThreshold(150, thresh, t0.Add(260*time.Millisecond)); crossed {
			t.Fatal("expected threshold crossing to fire once without chatter")
		}
		if committed, already := st.EndWithThreshold(150, thresh, t0.Add(300*time.Millisecond), false); !committed || !already {
			t.Fatalf("expected commit with alreadyHapticked=true, got committed=%v already=%v", committed, already)
		}
	})

	t.Run("sheet_swipe_down_dismiss_state_machine", func(t *testing.T) {
		var st SheetSwipeDismissState
		st.Begin(200, t0)
		if dy := st.Update(250, t0.Add(200*time.Millisecond)); dy != 50 {
			t.Fatalf("dragY = %.1f, want 50", dy)
		}
		if st.End(250, t0.Add(260*time.Millisecond), false) {
			t.Fatal("expected slow 50 DIP downward drag (<= 80) not to dismiss")
		}

		st.Begin(200, t0)
		st.Update(295, t0.Add(200*time.Millisecond))
		if !st.End(295, t0.Add(240*time.Millisecond), false) {
			t.Fatal("expected 95 DIP downward drag (> 80) to dismiss")
		}
	})

	t.Run("miniplayer_swipe_state_machine", func(t *testing.T) {
		var st MiniPlayerSwipeState
		st.Begin(740, t0)
		st.Update(685, t0.Add(150*time.Millisecond))
		if got := st.End(685, t0.Add(180*time.Millisecond), false); got != MiniPlayerSwipeRestore {
			t.Fatalf("swipe up outcome = %v, want MiniPlayerSwipeRestore", got)
		}

		st.Begin(740, t0)
		st.Update(795, t0.Add(150*time.Millisecond))
		if got := st.End(795, t0.Add(180*time.Millisecond), false); got != MiniPlayerSwipeClose {
			t.Fatalf("swipe down outcome = %v, want MiniPlayerSwipeClose", got)
		}

		st.Begin(740, t0)
		st.Update(755, t0.Add(200*time.Millisecond))
		if got := st.End(755, t0.Add(260*time.Millisecond), false); got != MiniPlayerSwipeNone {
			t.Fatalf("small drag outcome = %v, want MiniPlayerSwipeNone", got)
		}
	})
}

func TestMobileInteractiveGesturesEndToEnd(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	tt := ui.NewTester(w.View(), 402, 874)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// 1. Detail View horizontal slide-in on mobile + left-edge interactive swipe-back:
	// short drag cancels & springs back, > 30% width drag commits PopDetail.
	w.OpenDetail("s-severance")
	tt.Frame()
	if w.detailID.Peek() != "s-severance" {
		t.Fatal("expected Detail view open")
	}
	if _, hasScrim := tt.Find("Welcome Detail Scrim"); hasScrim {
		t.Fatal("unexpected Welcome Detail Scrim over Detail backdrop/canvas")
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	// Short slow drag (10 -> 50) cancels and keeps Detail open.
	tt.FingerDown(ui.Point{X: 10, Y: 360})
	tt.Advance(150 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 50, Y: 360})
	tt.Frame()
	if dx := w.detailSwipeDragX.Peek(); dx < 35 {
		t.Errorf("expected live detailSwipeDragX during drag, got %.1f", dx)
	}
	tt.Advance(150 * time.Millisecond)
	tt.FingerUp(ui.Point{X: 50, Y: 360})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if w.detailID.Peek() != "s-severance" {
		t.Fatal("expected short swipe-back drag to cancel and stay in Detail view")
	}
	if w.detailSwipeDragX.Peek() != 0 {
		t.Errorf("expected detailSwipeDragX reset to 0 after cancel, got %.1f", w.detailSwipeDragX.Peek())
	}

	// Full drag past 30% dismiss threshold (10 -> 145 = 135 DIP > 120.6 DIP) commits PopDetail().
	tt.FingerDown(ui.Point{X: 10, Y: 360})
	tt.Advance(80 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 145, Y: 360})
	tt.Frame()
	tt.FingerUp(ui.Point{X: 145, Y: 360})
	tt.Frame()
	if w.detailID.Peek() != "" {
		t.Fatalf("expected > 30%% left-edge swipe to pop Detail, still at %q", w.detailID.Peek())
	}

	// 2. AuxSheet grabber swipe-down dismiss (> 80 DIP).
	w.OpenAuxSheet("Logs", func() { ui.Text("Log lines") })
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	grabber, ok := tt.Find("Aux Sheet Grabber")
	if !ok {
		t.Fatal("expected Aux Sheet Grabber pill on compact mobile")
	}
	gx, gy := grabber.X+grabber.W/2, grabber.Y+grabber.H/2
	tt.FingerDown(ui.Point{X: gx, Y: gy})
	tt.Advance(100 * time.Millisecond)
	tt.FingerMove(ui.Point{X: gx, Y: gy + 110})
	tt.Frame()
	tt.FingerUp(ui.Point{X: gx, Y: gy + 110})
	tt.Frame()
	if w.HasAuxSheet() {
		t.Fatal("expected > 80 DIP swipe-down on Aux Sheet Grabber to dismiss AuxSheet")
	}

	// 3. AuxSheet left-edge swipe-back dismiss.
	w.OpenAuxSheet("Filters", func() { ui.Text("Filter list") })
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	sheetRect := findUnclipped(t, tt, "Welcome Aux Sheet")
	sy := sheetRect.Y + 140
	tt.FingerDown(ui.Point{X: 10, Y: sy})
	tt.Advance(80 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 145, Y: sy})
	tt.Frame()
	tt.FingerUp(ui.Point{X: 145, Y: sy})
	tt.Frame()
	if w.HasAuxSheet() {
		t.Fatal("expected > 30% left-edge swipe on AuxSheet to dismiss AuxSheet")
	}

	// 4. OpenURL bottom sheet grabber swipe-down dismiss.
	w.OpenInlineURLDialog(func(string, bool) {})
	tt.Frame()
	urlGrabber, ok := tt.Find("Open URL Grabber")
	if !ok {
		t.Fatal("expected Open URL Grabber on mobile")
	}
	ugx, ugy := urlGrabber.X+urlGrabber.W/2, urlGrabber.Y+urlGrabber.H/2
	tt.FingerDown(ui.Point{X: ugx, Y: ugy})
	tt.Advance(100 * time.Millisecond)
	tt.FingerMove(ui.Point{X: ugx, Y: ugy + 110})
	tt.Frame()
	tt.FingerUp(ui.Point{X: ugx, Y: ugy + 110})
	tt.Frame()
	if w.openURLModalOpen.Peek() {
		t.Fatal("expected > 80 DIP swipe-down on Open URL Grabber to dismiss OpenURL sheet")
	}

	// 5. MiniPlayer swipe-up restores full-screen player; swipe-down closes player cleanly.
	host := &stubPlayerRouteHost{
		snap: PlayerRouteSnapshot{Title: "Arrival", Playing: true, Position: 120, Duration: 3600},
	}
	w.OpenPlayer(host)
	w.MinimizePlayer()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	miniRect := findUnclipped(t, tt, "Welcome MiniPlayer Bar")
	mx, my := miniRect.X+miniRect.W/2, miniRect.Y+miniRect.H/2
	tt.FingerDown(ui.Point{X: mx, Y: my})
	tt.Advance(80 * time.Millisecond)
	tt.FingerMove(ui.Point{X: mx, Y: my - 64})
	tt.Frame()
	tt.FingerUp(ui.Point{X: mx, Y: my - 64})
	tt.Frame()
	if !w.IsPlayerFullScreen() {
		t.Fatal("expected swipe-up on MiniPlayer to restore full-screen Player Route")
	}

	w.MinimizePlayer()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	miniRect = findUnclipped(t, tt, "Welcome MiniPlayer Bar")
	mx, my = miniRect.X+miniRect.W/2, miniRect.Y+miniRect.H/2
	tt.FingerDown(ui.Point{X: mx, Y: my})
	tt.Advance(80 * time.Millisecond)
	tt.FingerMove(ui.Point{X: mx, Y: my + 64})
	tt.Frame()
	tt.FingerUp(ui.Point{X: mx, Y: my + 64})
	tt.Frame()
	if w.HasActivePlayer() || !host.closed {
		t.Fatalf("expected swipe-down on MiniPlayer to close player cleanly (active=%v closed=%v)", w.HasActivePlayer(), host.closed)
	}

	assertReactiveClean(t, tt)
}
