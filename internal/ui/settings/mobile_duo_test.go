package settings

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

// wrapInNativeTabBleedViewport simulates WelcomeWindow's full-bleed
// "Welcome Browse Stage Viewport" on iOS native tabs (bleeding behind
// SafeArea.Left, SafeArea.Right, and SafeArea.Bottom).
func wrapInNativeTabBleedViewport(child func()) func() {
	return func() {
		safeArea := ui.Current().SafeArea()
		ui.Box().
			Style(s.Position(s.Relative), s.Width(s.Fill), s.Height(s.Fill)).
			Children(func() {
				ui.Box().
					Label("Native Tab Bleed Viewport").
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Overflow(s.Clip),
						s.Dynamic(func() s.Attr {
							safe := safeArea.Get()
							return s.Of(
								s.Left(-safe.Left),
								s.Right(-safe.Right),
								s.Bottom(-nativeIOSDockInset(safeArea)),
							)
						}),
					).Children(child)
			})
	}
}

func TestSettingsMobileSafeAreaBleedAndSystemBars(t *testing.T) {
	w := newResponsiveTestWindow(t)
	_ = w.deps.Config.Set(config.KeyThemeMaterial, config.ThemeLight)

	tt := ui.NewTester(w.View(), 402, 874)
	defer tt.Close()
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()

	// 1. Light theme standalone Settings sets BarStyleDark and bleeds Light canvas edge-to-edge.
	if got := w.LastSystemBarStyle(); got != mygo.BarStyleDark {
		t.Fatalf("Light Settings LastSystemBarStyle = %q, want %q", got, mygo.BarStyleDark)
	}
	img := tt.Image()
	topPx := img.RGBAAt(20, 12)
	bottomPx := img.RGBAAt(20, 864)
	if topPx.R < 230 || topPx.G < 230 || topPx.B < 230 {
		t.Fatalf("expected Light canvas behind top SafeArea (y=12), got RGBA=%+v", topPx)
	}
	if bottomPx.R < 215 || bottomPx.G < 215 || bottomPx.B < 215 {
		t.Fatalf("expected Light surface behind bottom SafeArea (y=864), got RGBA=%+v", bottomPx)
	}

	// 2. Switching to Dark theme updates SystemBars reactively to BarStyleLight.
	_ = w.deps.Config.Set(config.KeyThemeMaterial, config.ThemeDark)
	tt.Frame()
	if got := w.LastSystemBarStyle(); got != mygo.BarStyleLight {
		t.Fatalf("Dark Settings LastSystemBarStyle = %q, want %q", got, mygo.BarStyleLight)
	}
}

func TestSettingsCompactLevel2EdgeSwipeBackAndOcclusion(t *testing.T) {
	w := newResponsiveTestWindow(t)
	tt := ui.NewTester(w.View(), 402, 874)
	defer tt.Close()
	tt.SetReserved(ui.Reserved{
		Occlusions: []ui.Rect{{X: 0, Y: 8, W: 44, H: 36}},
	})
	tt.Frame()

	// 1. Top-left camera occlusion shifts Level 1 root title clear of [0..44].
	rootTitle, ok := tt.Find("Settings Compact Root Title")
	if !ok {
		t.Fatal("missing Settings Compact Root Title")
	}
	if rootTitle.X < 44+6 {
		t.Errorf("Settings Compact Root Title X=%.1f collides with top-left camera occlusion [0..44]", rootTitle.X)
	}

	// 2. Navigate to Level 2 detail view: Back button clears occlusion and has >= 44 DIP height.
	w.SelectPage(PageVideo)
	tt.Frame()
	backBtn, ok := tt.Find("Back")
	if !ok {
		t.Fatal("expected Back button on Level 2 detail view")
	}
	if backBtn.H < 43 {
		t.Errorf("Settings compact Back button height=%.1f, want >= 44 DIP", backBtn.H)
	}
	if backBtn.X < 44+6 {
		t.Errorf("Settings Level 2 Back button X=%.1f collides with top-left camera occlusion [0..44]", backBtn.X)
	}

	// 3. Short left-edge drag (< 88 DIP) cancels and stays on Level 2.
	tt.FingerDown(ui.Point{X: 10, Y: 360})
	tt.Advance(150 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 52, Y: 360})
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	tt.FingerUp(ui.Point{X: 52, Y: 360})
	tt.Frame()
	if !w.compactShowingDetail.Peek() {
		t.Fatal("expected short left-edge swipe (< 88 DIP) to stay in Settings Level 2")
	}

	// 4. Full left-edge drag (> 88 DIP) commits back navigation to Level 1 category list.
	tt.FingerDown(ui.Point{X: 10, Y: 360})
	tt.Advance(80 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 130, Y: 360})
	tt.Frame()
	tt.FingerUp(ui.Point{X: 130, Y: 360})
	tt.Frame()
	if w.compactShowingDetail.Peek() {
		t.Fatal("expected > 88 DIP left-edge swipe to return Settings to Level 1")
	}
}

func TestSettingsEmbeddedIOSSuppressesDuplicateRootTitle(t *testing.T) {
	w := newResponsiveTestWindow(t)
	w.goos = "ios"

	tt := ui.NewTester(w.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.SetInsets(103, 0, 83, 0)
	tt.Frame()

	if _, dup := tt.Find("Settings Compact Root Title"); dup {
		t.Fatal("expected embedded iOS Settings tab to suppress duplicate Settings Compact Root Title under UIKit nav bar")
	}
	if _, ok := tt.Find("Settings Categories"); !ok {
		t.Fatal("expected Settings Categories list to render cleanly under UIKit nav bar")
	}
}

func TestSettingsReservedTopOcclusionInsetsVerticalOverlap(t *testing.T) {
	// iPhone Duo: SafeArea.Top (~52 DIP) already clears the top-right status/camera cutout (Y=0..48).
	duoRes := ui.Reserved{
		Occlusions: []ui.Rect{{X: 306, Y: 0, W: 160, H: 48}},
	}
	if l, r := reservedTopOcclusionInsets(duoRes, 466, 0, 0, 52); l != 0 || r != 0 {
		t.Fatalf("expected (0, 0) when contentTopY=52 clears cutout Y=0..48, got (%.1f, %.1f)", l, r)
	}
	// Boundary: contentTopY == occ.Y+occ.H-2 (46) also clears cutout.
	if l, r := reservedTopOcclusionInsets(duoRes, 466, 0, 0, 46); l != 0 || r != 0 {
		t.Fatalf("expected (0, 0) at clearance boundary contentTopY=46, got (%.1f, %.1f)", l, r)
	}
	// Overlapping top-right cutout when contentTopY < occ.Y+occ.H-2 dodges cleanly.
	if l, r := reservedTopOcclusionInsets(duoRes, 466, 0, 0, 12); l != 0 || r < 160 {
		t.Fatalf("expected right dodge >= 160 when overlapping cutout (contentTopY=12), got (%.1f, %.1f)", l, r)
	}
	// Overlapping top-left cutout dodges on leading side.
	leftRes := ui.Reserved{
		Occlusions: []ui.Rect{{X: 0, Y: 8, W: 44, H: 36}},
	}
	if l, r := reservedTopOcclusionInsets(leftRes, 402, 0, 0, 12); l < 52 || r != 0 {
		t.Fatalf("expected left dodge >= 52 when overlapping top-left cutout, got (%.1f, %.1f)", l, r)
	}

	// iPhone Duo unfolded landscape (951x669) with VerticalBar == SideRight and top-right cutout at X=855:
	// occlusion sits on the floating vertical-dock edge, so return (0, 0) (no blank right gap).
	duoLandRes := ui.Reserved{
		VerticalBar: ui.SideRight,
		Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
	}
	if l, r := reservedTopOcclusionInsets(duoLandRes, 951, 0, 88, 32); l != 0 || r != 0 {
		t.Fatalf("expected (0, 0) when occlusion sits on SideRight floating dock edge, got (%.1f, %.1f)", l, r)
	}
	// Opposite-side occlusion (SideLeft dock with top-right cutout) still dodges cleanly.
	duoOppositeRes := ui.Reserved{
		VerticalBar: ui.SideLeft,
		Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
	}
	if l, r := reservedTopOcclusionInsets(duoOppositeRes, 951, 0, 88, 32); l != 0 || r != 16 {
		t.Fatalf("expected (0, 16) for opposite-side cutout on 951x669, got (%.1f, %.1f)", l, r)
	}
}

func TestSettingsIPhoneDuoLandscapeHeaderSubtractsSafeRight(t *testing.T) {
	w := newResponsiveTestWindow(t)
	w.goos = "ios"

	// iPhone Duo unfolded landscape (951x669) inside Welcome's full-bleed native tab viewport
	// with right-docked vertical tab bar (safe.Right=88) and overlapping top-right camera cutout at X=855.
	tt := ui.NewTester(wrapInNativeTabBleedViewport(w.EmbeddedView()), 951, 669)
	defer tt.Close()
	tt.SetInsets(12, 88, 20, 0)
	tt.SetReserved(ui.Reserved{
		VerticalBar: ui.SideRight,
		Occlusions:  []ui.Rect{{X: 855, Y: 20, W: 36, H: 36}},
	})
	tt.Frame()

	vpRect, ok := tt.Find("Native Tab Bleed Viewport")
	if !ok {
		t.Fatal("missing Native Tab Bleed Viewport")
	}
	if vpRect.W < 949 || vpRect.Y+vpRect.H < 667 {
		t.Fatalf("expected full-bleed viewport 951x669, got %+v", vpRect)
	}

	titleRect, ok := tt.Find("Settings Page Title")
	if !ok {
		t.Fatal("missing Settings Page Title")
	}
	// Content spans symmetrically across the full 951 width with padX=28 on both left and right
	// (ZERO 88 DIP right blank margin behind the floating vertical dock): right edge reaches ~923.
	rightEdge := titleRect.X + titleRect.W
	if rightEdge < 918 || rightEdge > 928 {
		t.Errorf("Settings Page Title right=%.1f (expected ~923 = 951 - 28 symmetric padX, zero 88 DIP right blank strip)", rightEdge)
	}
	assertNoHorizontalOverflow(t, tt, 951, "DuoInnerLandscape_951x669_SafeRight")
}

func TestSettingsIPhoneDuoNoRightHeaderBlankSpace(t *testing.T) {
	for _, vp := range []struct {
		name string
		w, h float32
	}{
		{"DuoCover_466x678", 466, 678},
		{"DuoInnerPortrait_669x951", 669, 951},
		{"DuoInnerLandscape_951x669", 951, 669},
	} {
		t.Run(vp.name, func(t *testing.T) {
			w := newResponsiveTestWindow(t)
			w.goos = "ios"
			tt := ui.NewTester(w.EmbeddedView(), vp.w, vp.h)
			defer tt.Close()
			tt.SetInsets(52, 0, 34, 0)
			// Top-right camera cutout ends at Y=48, cleanly above SafeArea.Top=52.
			tt.SetReserved(ui.Reserved{
				Occlusions: []ui.Rect{{X: vp.w - 160, Y: 0, W: 160, H: 48}},
			})
			tt.Frame()

			if vp.w < settingsEmbeddedCompactBreakpoint {
				// Compact view: search input should span nearly full width, NOT leave ~160 DIP right blank space.
				searchRect, ok := tt.Find("Search Settings")
				if !ok {
					t.Fatalf("%s: missing Search Settings input", vp.name)
				}
				rightGap := vp.w - (searchRect.X + searchRect.W)
				if rightGap > 32 {
					t.Errorf("%s: search bar right gap=%.1f DIP (X=%.1f, W=%.1f), expected <= 32 DIP (no 160 DIP occlusion blank space)",
						vp.name, rightGap, searchRect.X, searchRect.W)
				}
			} else {
				// Dual-pane landscape: Settings Page Title should extend near the right edge, not stop 160 DIP short.
				titleRect, ok := tt.Find("Settings Page Title")
				if !ok {
					t.Fatalf("%s: missing Settings Page Title", vp.name)
				}
				rightGap := vp.w - (titleRect.X + titleRect.W)
				if rightGap > 40 {
					t.Errorf("%s: header title right gap=%.1f DIP, expected <= 40 DIP", vp.name, rightGap)
				}
			}
			assertNoHorizontalOverflow(t, tt, vp.w, vp.name)
		})
	}
}

func TestSettingsIPhone17RootCraftAndBadges(t *testing.T) {
	w := newResponsiveTestWindow(t)
	w.goos = "ios"

	tt := ui.NewTester(w.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()

	// 1. No redundant root "Settings" title on mobile compact root.
	if _, dup := tt.Find("Settings Compact Root Title"); dup {
		t.Fatal("expected no redundant Settings Compact Root Title on iPhone 17 iOS")
	}

	// 2. Search bar starts cleanly near top below SafeArea.Top with Height >= 40 DIP.
	searchRect, ok := tt.Find("Search Settings")
	if !ok {
		t.Fatal("expected Search Settings input at top of compact root")
	}
	if searchRect.H < 39.5 {
		t.Errorf("compact search bar height=%.1f, want >= 40 DIP", searchRect.H)
	}
	if searchRect.Y < 59+8 || searchRect.Y > 59+24 {
		t.Errorf("compact search bar Y=%.1f, want calm ~10 DIP breathing room below SafeArea.Top=59", searchRect.Y)
	}

	// 3. Category rows have comfortable >= 52 DIP height and 24x24 Kubai icon slots matching desktop sidebar icons.
	for _, p := range w.Pages()[:min(6, len(w.Pages()))] {
		rowInfo, ok := tt.AccessByRole(ui.RoleButton, p.Title)
		if !ok {
			t.Fatalf("missing category row button %q (id=%s)", p.Title, p.ID)
		}
		if rowInfo.Bounds.H < 52 {
			t.Errorf("category row %q height=%.1f, want >= 52 DIP", p.Title, rowInfo.Bounds.H)
		}
		badgeRect, ok := tt.Find("Compact Category Badge " + p.ID)
		if !ok {
			t.Fatalf("missing compact category icon for %q", p.ID)
		}
		if badgeRect.W < 23.5 || badgeRect.W > 24.5 || badgeRect.H < 23.5 || badgeRect.H > 24.5 {
			t.Errorf("category %q icon slot size=%.1fx%.1f, want 24x24", p.ID, badgeRect.W, badgeRect.H)
		}
	}

	// Verify distinct badge colors exist across key categories in both Light & Dark modes.
	for _, dark := range []bool{false, true} {
		gen := cupertinoCategoryBadgeColor("settings", dark)
		pb := cupertinoCategoryBadgeColor("playback", dark)
		sub := cupertinoCategoryBadgeColor("subtitles", dark)
		aud := cupertinoCategoryBadgeColor("audio", dark)
		lib := cupertinoCategoryBadgeColor("library", dark)
		if gen == pb || pb == sub || sub == aud || aud == lib {
			t.Errorf("expected distinct Cupertino badge colors (dark=%v): gen=%+v pb=%+v sub=%+v aud=%+v lib=%+v",
				dark, gen, pb, sub, aud, lib)
		}
	}

	assertNoHorizontalOverflow(t, tt, 402, "iPhone17-root")

	// 4. Open a detail page (fallback inline because HostWindow is nil) and verify zero overflow.
	if err := tt.Click("Video"); err != nil {
		t.Fatalf("click Video on iPhone 17: %v", err)
	}
	tt.Frame()
	if !w.compactShowingDetail.Peek() || w.selectedPage.Peek() != PageVideo {
		t.Fatalf("expected Video detail open, showing=%v page=%q", w.compactShowingDetail.Peek(), w.selectedPage.Peek())
	}
	assertNoHorizontalOverflow(t, tt, 402, "iPhone17-detail-video")
}

func TestSettingsEdgeSwipeThresholdHysteresis(t *testing.T) {
	var st SettingsEdgeSwipeState
	t0 := time.Now()
	if !st.Begin(12, 12, t0) {
		t.Fatal("expected left-edge press at x=12 to begin swipe")
	}
	if dx, crossed := st.UpdateWithThreshold(60, t0.Add(20*time.Millisecond)); dx != 48 || crossed {
		t.Fatalf("before threshold: got dx=%.1f crossed=%v, want 48 false", dx, crossed)
	}
	if dx, crossed := st.UpdateWithThreshold(104, t0.Add(40*time.Millisecond)); dx != 92 || !crossed {
		t.Fatalf("crossing threshold: got dx=%.1f crossed=%v, want 92 true", dx, crossed)
	}
	// Continuing past threshold must not re-fire threshold haptic.
	if _, crossed := st.UpdateWithThreshold(130, t0.Add(60*time.Millisecond)); crossed {
		t.Fatal("expected threshold haptic not to fire repeatedly above threshold")
	}
	// Dragging back below hysteresis resets it so crossing again can trigger haptic.
	if _, crossed := st.UpdateWithThreshold(80, t0.Add(80*time.Millisecond)); crossed {
		t.Fatal("did not expect threshold crossing while dragging back")
	}
	if _, crossed := st.UpdateWithThreshold(106, t0.Add(100*time.Millisecond)); !crossed {
		t.Fatal("expected threshold crossing again after hysteresis reset")
	}
	if !st.End(106, t0.Add(120*time.Millisecond), false) {
		t.Fatal("expected release past threshold to commit swipe-back")
	}
}

func TestSettingsNativeIOSPushGuardAndMultiContextPreservation(t *testing.T) {
	// 1. Guard must NOT trigger native push on non-iOS or when HostWindow is nil.
	wDesktop := newResponsiveTestWindow(t)
	wDesktop.goos = "darwin"
	ttDesktop := ui.NewTester(wDesktop.EmbeddedView(), 402, 874)
	defer ttDesktop.Close()
	ttDesktop.Frame()
	if wDesktop.pushNativeIOSDetail(wDesktop.Pages()[0]) {
		t.Fatal("expected pushNativeIOSDetail to return false on non-iOS")
	}

	// 2. On iOS embedded compact with HostWindow, native push guard triggers and keeps
	// Level 1 root mounted underneath (no duplicate inline Go Back button on root).
	var fakeHost mygo.Window
	w := newResponsiveTestWindow(t)
	w.goos = "ios"
	w.deps.HostWindow = func() *mygo.Window { return &fakeHost }

	var pushedPages []string
	w.nativePushHook = func(hostWin *mygo.Window, page *Page) bool {
		if hostWin != &fakeHost {
			t.Errorf("unexpected hostWin pointer")
		}
		pushedPages = append(pushedPages, page.ID)
		return true
	}

	ttRoot := ui.NewTester(w.EmbeddedView(), 402, 874)
	defer ttRoot.Close()
	ttRoot.SetInsets(59, 0, 34, 0)
	ttRoot.Frame()

	if !w.IsMounted() {
		t.Fatal("expected root Settings tab to be mounted")
	}

	// Tap "Playback" category -> routes through native iOS push guard.
	if err := ttRoot.Click("Playback"); err != nil {
		t.Fatalf("click Playback: %v", err)
	}
	ttRoot.Frame()

	if len(pushedPages) != 1 || pushedPages[0] != PagePlayback {
		t.Fatalf("pushedPages = %v, want [%s]", pushedPages, PagePlayback)
	}
	if !w.compactShowingDetail.Peek() || !w.nativeDetailOpen.Peek() {
		t.Fatalf("expected compactShowingDetail=true and nativeDetailOpen=true after push")
	}
	// Root tab window must stay on Level 1 (no inline Back button) so UIKit swipe-back reveals Level 1.
	if _, dupBack := ttRoot.Find("Back"); dupBack {
		t.Fatal("root Settings tab must stay on Level 1 while native iOS detail window is pushed")
	}

	// 3. Mount native iOS detail view concurrently in a second Tester, verify zero duplicate Back button,
	// zero overflow, and verify closing detail view leaves root tab's uiCtx completely intact!
	ttDetail := ui.NewTester(w.renderNativeIOSDetailView(nil), 402, 874)
	ttDetail.SetInsets(103, 0, 83, 0)
	ttDetail.Frame()

	if _, dupBack := ttDetail.Find("Back"); dupBack {
		t.Fatal("native iOS pushed detail view must not duplicate Go Back button under UIKit nav bar")
	}
	if _, ok := ttDetail.Find("Settings Native Detail Root"); !ok {
		t.Fatal("expected Settings Native Detail Root in pushed iOS detail view")
	}
	assertNoHorizontalOverflow(t, ttDetail, 402, "iOS-native-detail-playback")

	// Unmount detail view (simulating interactive swipe-back / pop).
	ttDetail.Close()
	if !w.IsMounted() {
		t.Fatal("closing pushed native detail window must NOT clear root Settings tab uiCtx")
	}

	// ResetCompactRoot clears nativeDetailOpen and compactShowingDetail cleanly.
	w.ResetCompactRoot()
	ttRoot.Frame()
	if w.compactShowingDetail.Peek() || w.nativeDetailOpen.Peek() {
		t.Fatalf("expected ResetCompactRoot to reset detail signals")
	}

	// Search result click on compact iOS also routes through native push guard.
	w.searchQuery.Set("tone mapping")
	ttRoot.Frame()
	results := w.Search("tone mapping")
	if len(results) == 0 {
		t.Fatal("expected search results for tone mapping")
	}
	if err := ttRoot.Click(results[0].Title + " — " + results[0].PageTitle); err != nil {
		t.Fatalf("click search result: %v", err)
	}
	ttRoot.Frame()
	if len(pushedPages) != 2 || pushedPages[1] != results[0].PageID {
		t.Fatalf("expected search result tap to push natively, pushedPages=%v", pushedPages)
	}
}

func TestSettingsNativeIOSDockBleedAndScrollPadding(t *testing.T) {
	const tol float32 = 2.0
	w := newResponsiveTestWindow(t)
	w.goos = "ios"
	w.setSelectedPage(PagePlayback)

	// 1. Pushed Level 2 Settings detail view must bleed behind UIKit's floating Liquid Glass
	// dock (safe.Bottom = 83) all the way to physical bottom (874), while lifting cleanly above
	// an open software keyboard (safe.Bottom = 336 > 120).
	ttDetail := ui.NewTester(w.renderNativeIOSDetailView(nil), 402, 874)
	defer ttDetail.Close()
	ttDetail.SetInsets(103, 0, 83, 0)
	ttDetail.Frame()

	bodyRect, ok := ttDetail.Find("Settings Native Detail Body")
	if !ok {
		t.Fatal("missing Settings Native Detail Body")
	}
	if got := bodyRect.Y + bodyRect.H; got < 874-tol || got > 874+tol {
		t.Fatalf("Settings Native Detail Body bottom = %.1f, want 874 (bleed behind safe.Bottom=83)", got)
	}
	scrollRect, ok := ttDetail.Find("Settings Native Detail Scroll")
	if !ok {
		t.Fatal("missing Settings Native Detail Scroll")
	}
	if got := scrollRect.Y + scrollRect.H; got < 874-tol || got > 874+tol {
		t.Fatalf("Settings Native Detail Scroll bottom = %.1f, want 874 (bleed behind safe.Bottom=83)", got)
	}

	// Software keyboard open (safe.Bottom = 336 > 120): stops cleanly above keyboard.
	ttDetail.SetInsets(103, 0, 336, 0)
	ttDetail.Frame()
	bodyKbRect, ok := ttDetail.Find("Settings Native Detail Body")
	if !ok {
		t.Fatal("missing Settings Native Detail Body with keyboard open")
	}
	if got := bodyKbRect.Y + bodyKbRect.H; got < (874-336)-tol || got > (874-336)+tol {
		t.Fatalf("Settings Native Detail Body bottom with keyboard = %.1f, want %.1f", got, float32(874-336))
	}

	// 2. nativeIOSDockInset helper returns safe.Bottom for dock (<=120) and 0 for keyboard (>120).
	var gotInset float32
	ttInset := ui.NewTester(func() {
		sa := ui.Current().SafeArea()
		ui.Dynamic(func() {
			gotInset = nativeIOSDockInset(sa)
		})
	}, 402, 874)
	defer ttInset.Close()

	ttInset.SetInsets(59, 0, 84, 0)
	ttInset.Frame()
	if gotInset != 84 {
		t.Fatalf("nativeIOSDockInset(84) = %.1f, want 84", gotInset)
	}
	ttInset.SetInsets(59, 0, 336, 0)
	ttInset.Frame()
	if gotInset != 0 {
		t.Fatalf("nativeIOSDockInset(336) = %.1f, want 0", gotInset)
	}

	// 3. Pushed Level 2 Settings detail view on iPhone Duo unfolded landscape (951x669, SafeArea{Top:12, Right:84, Bottom:21})
	// bleeds full physical width [0..951] & bottom [..669] with zero hard vertical clip at 951-84=867,
	// AND inner cards use symmetric px=24 padding on both left and right (ZERO 84 DIP right blank strip!).
	ttDuoDetail := ui.NewTester(w.renderNativeIOSDetailView(nil), 951, 669)
	defer ttDuoDetail.Close()
	ttDuoDetail.SetInsets(12, 84, 21, 0)
	ttDuoDetail.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	ttDuoDetail.Frame()

	duoBody, ok := ttDuoDetail.Find("Settings Native Detail Body")
	if !ok {
		t.Fatal("missing Settings Native Detail Body on Duo landscape")
	}
	if duoBody.X < -tol || duoBody.X > tol || duoBody.W < 951-tol || duoBody.W > 951+tol {
		t.Fatalf("Duo Settings Native Detail Body X=%.1f W=%.1f, want X=0 W=951 (full bleed behind safe.Right=84)", duoBody.X, duoBody.W)
	}
	if got := duoBody.Y + duoBody.H; got < 669-tol || got > 669+tol {
		t.Fatalf("Duo Settings Native Detail Body bottom=%.1f, want 669", got)
	}
	duoScroll, ok := ttDuoDetail.Find("Settings Native Detail Scroll")
	if !ok {
		t.Fatal("missing Settings Native Detail Scroll on Duo landscape")
	}
	if duoScroll.W < 951-tol || duoScroll.W > 951+tol {
		t.Fatalf("Duo Settings Native Detail Scroll W=%.1f, want 951", duoScroll.W)
	}
	firstPage := w.Pages()[0]
	for _, p := range w.Pages() {
		if p.ID == PagePlayback {
			firstPage = p
			break
		}
	}
	if len(firstPage.Sections) > 0 {
		detailCardLabel := "Settings Card " + firstPage.Sections[0].ID + " 0"
		if cardRect, ok := ttDuoDetail.Find(detailCardLabel); ok {
			if cardRect.X < 24-tol || cardRect.X > 24+tol {
				t.Fatalf("Duo Level 2 detail card X=%.1f, want 24", cardRect.X)
			}
			if got := cardRect.X + cardRect.W; got < (951-24)-tol || got > (951-24)+tol {
				t.Fatalf("Duo Level 2 detail card right=%.1f, want 927 (951 - 24 symmetric padX, zero 84 DIP right blank strip)", got)
			}
		}
	}

	// 4. Compact embedded iOS Level 1 Settings inside full-bleed native tab viewport with a right vertical dock (safe.Right=84):
	// search bar and category cards span symmetrically from padX=24 to 700-24=676 (ZERO 84 DIP right blank strip!).
	wCompact := newResponsiveTestWindow(t)
	wCompact.goos = "ios"
	ttCompact := ui.NewTester(wrapInNativeTabBleedViewport(wCompact.EmbeddedView()), 700, 669)
	defer ttCompact.Close()
	ttCompact.SetInsets(12, 84, 21, 0)
	ttCompact.SetReserved(ui.Reserved{VerticalBar: ui.SideRight})
	ttCompact.Frame()

	searchRect, ok := ttCompact.Find("Search Settings")
	if !ok {
		t.Fatal("missing Search Settings in compact embedded iOS view")
	}
	// Width=700 >= 600 -> symmetric padX=24 on both left and right -> right edge = 700 - 24 = 676.
	if got := searchRect.X + searchRect.W; got < 676-tol || got > 676+tol {
		t.Fatalf("compact embedded iOS Search Settings right=%.1f, want 676 (700 - 24 symmetric padX, zero 84 DIP right blank strip)", got)
	}
	cardRect, ok := ttCompact.Find("Compact Category Group 0")
	if !ok {
		t.Fatal("missing Compact Category Group 0 in compact embedded iOS view")
	}
	if got := cardRect.X + cardRect.W; got < 676-tol || got > 676+tol {
		t.Fatalf("compact embedded iOS category card right=%.1f, want 676 (700 - 24 symmetric padX, zero 84 DIP right blank strip)", got)
	}
}
