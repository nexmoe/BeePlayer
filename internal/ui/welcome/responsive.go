package welcome

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	// Responsive viewport breakpoints (in DIPs).
	CompactBreakpoint float32 = 680
	MediumBreakpoint  float32 = 960

	// Compact / phone chrome metrics (in DIPs).
	CompactPagePadX              float32 = 16
	CompactPagePadXWide          float32 = 20
	BottomNavHeight              float32 = 64
	BottomNavHeightFoldableCover float32 = 54
	BottomNavHeightUnfoldedTall  float32 = 58
	DuoUnfoldedRailWidth         float32 = 76

	// Software keyboard bottom safe-area threshold (matching MyGo ui/mobile/bars.go).
	mobileKeyboardInsetThreshold float32 = 120
)

type welcomeLayoutMode int

const (
	layoutWide welcomeLayoutMode = iota
	layoutMedium
	layoutCompact
)

func layoutModeForWidth(width float32) welcomeLayoutMode {
	// Unmeasured frames (width == 0) default to desktop/wide so tests and first-frame
	// builds never regress to mobile chrome.
	if width <= 0 || width >= MediumBreakpoint {
		return layoutWide
	}
	if width < CompactBreakpoint {
		return layoutCompact
	}
	return layoutMedium
}

func viewportSize() ui.Size {
	c := currentUIContextSafe()
	if c == nil {
		return ui.Size{}
	}
	return c.Size().Get()
}

func viewportWidth() float32 {
	return viewportSize().Width
}

func viewportHeight() float32 {
	return viewportSize().Height
}

// safeViewportWidth returns the usable horizontal width for grids, rankings,
// and shelves. On iOS native tabs the browse stage bleeds edge-to-edge behind
// horizontal SafeArea edges, so we return the full viewport width (never
// subtracting iPhone Duo's floating vertical-dock safe.Left/Right) so grids,
// rankings, and shelves span symmetrically from padX to padX.
func safeViewportWidth() float32 {
	vw := viewportWidth()
	if vw <= 0 {
		return 0
	}
	if isNativeTabUIContext() {
		return vw
	}
	safe := viewportSafeArea()
	avail := vw - safe.Left - safe.Right
	if avail < 0 {
		return 0
	}
	return avail
}

func viewportSizePeek() ui.Size {
	c := currentUIContextSafe()
	if c == nil {
		return ui.Size{}
	}
	return c.Size().Peek()
}

func viewportWidthPeek() float32 {
	return viewportSizePeek().Width
}

func viewportSafeArea() ui.Insets {
	c := ui.Current()
	if c == nil {
		return ui.Insets{}
	}
	return c.SafeArea().Get()
}

func viewportTitleBar() ui.TitleBar {
	c := ui.Current()
	if c == nil {
		return ui.TitleBar{}
	}
	return c.TitleBar().Get()
}

func viewportReserved() ui.Reserved {
	c := ui.Current()
	if c == nil {
		return ui.Reserved{}
	}
	return c.Reserved().Get()
}

// fullBleedSafeAreaAttr extends an absolutely-positioned child of ui.Themed
// edge-to-edge across the entire physical screen (behind status bar, Dynamic Island,
// landscape notch, and Home Indicator) by counteracting MyGo root's SafeArea padding.
func fullBleedSafeAreaAttr(safe ui.Insets) s.Attr {
	return s.Of(
		s.Top(-safe.Top),
		s.Right(-safe.Right),
		s.Bottom(-safe.Bottom),
		s.Left(-safe.Left),
	)
}

// isSoftwareKeyboardOpen reports whether the bottom SafeArea inset indicates an
// on-screen software keyboard (> 120 DIP), matching MyGo's mobile.BottomBar behavior.
func isSoftwareKeyboardOpen() bool {
	return viewportSafeArea().Bottom > mobileKeyboardInsetThreshold
}

// effectiveViewportPosture classifies the active viewport across all 4 iPhone Duo
// postures as well as standard phones/desktops. On desktop headless test runs where
// runtime.GOOS != ios/android, a 951×669-class viewport carrying iPhone Duo Reserved
// hints (VerticalBar, Occlusions, or Divisions) is still recognized as PostureFoldableUnfolded.
func effectiveViewportPosture(vw, vh float32, res ui.Reserved) platform.ViewportPosture {
	p := platform.ClassifyPosture(vw, vh)
	if p != platform.PostureDesktop {
		return p
	}
	if vw >= 840 && vw <= 1040 && vh >= 580 && vh <= 730 &&
		(res.VerticalBar != 0 || len(res.Occlusions) > 0 || len(res.Divisions) > 0) {
		return platform.PostureFoldableUnfolded
	}
	return p
}

func currentViewportPosture() platform.ViewportPosture {
	sz := viewportSize()
	return effectiveViewportPosture(sz.Width, sz.Height, viewportReserved())
}

func isFoldableCoverPosture() bool {
	return currentViewportPosture() == platform.PostureFoldableCover
}

func isFoldableUnfoldedLandscape() bool {
	return currentViewportPosture() == platform.PostureFoldableUnfolded
}

func isFoldableUnfoldedPortrait() bool {
	return currentViewportPosture() == platform.PostureFoldableUnfoldedTal
}

// verticalBarEdge returns the iOS 27.1+ iPhone Duo vertical bar edge (SideLeft or SideRight)
// when the system prefers a column navigation bar rather than a bottom bar.
func verticalBarEdge() ui.Side {
	return viewportReserved().VerticalBar
}

// isRightAlignedRail reports whether the Cinema icon rail should dock on the
// trailing (right) edge per iPhone Duo's iOS 27.1+ Reserved.VerticalBar hint.
func isRightAlignedRail() bool {
	return !isCompactLayout() && verticalBarEdge() == ui.SideRight
}

// reservedTopOcclusionInsetsForRegion inspects iPhone Duo's Reserved.Occlusions
// (such as the inner display camera cutout) and returns extra leading/trailing
// padding for a top header starting vertically at contentTopY (in window DIPs)
// and spanning [regionLeft .. winW-regionRight]. Occlusions sitting on a floating
// vertical-dock edge (Reserved.VerticalBar) are skipped so headers never reserve
// a giant blank gap on the dock side.
func reservedTopOcclusionInsetsForRegion(res ui.Reserved, winW, regionLeft, regionRight, contentTopY float32) (extraLeft, extraRight float32) {
	if winW <= 0 {
		return 0, 0
	}
	for _, occ := range res.Occlusions {
		if occ.W <= 0 || occ.H <= 0 || occ.Y > 72 {
			continue
		}
		// If the header starts below the occlusion vertically, there is no collision.
		if contentTopY >= occ.Y+occ.H-2 {
			continue
		}
		if occ.X+occ.W <= winW*0.45 {
			if res.VerticalBar == ui.SideLeft {
				continue
			}
			need := (occ.X + occ.W + 8) - regionLeft
			if need > extraLeft {
				extraLeft = need
			}
		} else if occ.X >= winW*0.55 {
			if res.VerticalBar == ui.SideRight {
				continue
			}
			need := (winW - occ.X + 8) - regionRight
			if need > extraRight {
				extraRight = need
			}
		}
	}
	return extraLeft, extraRight
}

// reservedTopOcclusionInsets inspects iPhone Duo's Reserved.Occlusions (such as the
// inner display camera cutout) and returns extra leading/trailing padding so floating
// header buttons never collide with an occlusion at the same vertical band (contentTopY).
// Inside iOS native tabs, return (0, 0) so search bars and header actions span cleanly
// across with symmetric padX instead of reserving a giant blank gap on iPhone Duo.
func reservedTopOcclusionInsets(vw, contentTopY float32) (extraLeft, extraRight float32) {
	if isNativeTabUIContext() {
		return 0, 0
	}
	safe := viewportSafeArea()
	return reservedTopOcclusionInsetsForRegion(
		viewportReserved(),
		vw,
		safe.Left+currentRailLeftOffset(),
		safe.Right+currentRailRightOffset(),
		contentTopY,
	)
}

// ModalPlacement describes the hinge-safe region (in window DIPs) where a modal or
// bottom sheet should sit so it never straddles a foldable device's physical crease
// (Context.Reserved().Divisions).
type ModalPlacement struct {
	HasDivision bool
	Horizontal  bool    // true for tabletop/horizontal fold; false for book/vertical fold
	Left        float32 // extra inset from left edge of window
	Right       float32 // extra inset from right edge of window
	Top         float32 // extra inset from top edge of window
	Bottom      float32 // extra inset from bottom edge of window
	MaxWidth    float32 // available width in chosen half
	MaxHeight   float32 // available height in chosen half
}

// SplitSafeModalPlacement computes a hinge-safe half of the window when a foldable
// device reports Reserved.Divisions (e.g. half-open tabletop or book posture on iPhone Duo).
// Modals placed inside the returned insets never cross the physical fold crease.
func SplitSafeModalPlacement(res ui.Reserved, winW, winH float32) ModalPlacement {
	base := ModalPlacement{MaxWidth: winW, MaxHeight: winH}
	if len(res.Divisions) == 0 || winW <= 0 || winH <= 0 {
		return base
	}
	var div ui.Rect
	found := false
	for _, r := range res.Divisions {
		if r.W > 0 || r.H > 0 {
			div = r
			found = true
			break
		}
	}
	if !found {
		return base
	}
	if div.W >= div.H {
		// Horizontal crease (tabletop posture): prefer bottom half on symmetric splits for thumb reach.
		topH := max(float32(0), div.Y)
		bottomStart := min(winH, div.Y+div.H)
		bottomH := max(float32(0), winH-bottomStart)
		if bottomH+8 >= topH && bottomH >= 180 {
			return ModalPlacement{
				HasDivision: true,
				Horizontal:  true,
				Top:         bottomStart,
				MaxWidth:    winW,
				MaxHeight:   bottomH,
			}
		}
		if topH >= 180 {
			return ModalPlacement{
				HasDivision: true,
				Horizontal:  true,
				Bottom:      max(float32(0), winH-div.Y),
				MaxWidth:    winW,
				MaxHeight:   topH,
			}
		}
		return base
	}
	// Vertical crease (book/flex posture): prefer right half on symmetric splits so left nav rail stays clear.
	leftW := max(float32(0), div.X)
	rightStart := min(winW, div.X+div.W)
	rightW := max(float32(0), winW-rightStart)
	if rightW+8 >= leftW && rightW >= 220 {
		return ModalPlacement{
			HasDivision: true,
			Horizontal:  false,
			Left:        rightStart,
			MaxWidth:    rightW,
			MaxHeight:   winH,
		}
	}
	if leftW >= 220 {
		return ModalPlacement{
			HasDivision: true,
			Horizontal:  false,
			Right:       max(float32(0), winW-div.X),
			MaxWidth:    leftW,
			MaxHeight:   winH,
		}
	}
	return base
}

func currentLayoutMode() welcomeLayoutMode {
	if isBigScreenActive() {
		return layoutWide
	}
	if verticalBarEdge() != 0 && viewportWidth() >= 560 {
		return layoutMedium
	}
	return layoutModeForWidth(viewportWidth())
}

func isCompactLayout() bool {
	return currentLayoutMode() == layoutCompact
}

func isCompactLayoutPeek() bool {
	if c := currentUIContextSafe(); c != nil {
		if bigScreenCtxCount.Load() > 0 {
			if v, ok := bigScreenCtxSignals.Load(c); ok && v.(*ui.Signal[bool]).Peek() {
				return false
			}
		} else if platform.IsTVOrBigScreen() {
			return false
		}
		vw := c.Size().Peek().Width
		if c.Reserved().Peek().VerticalBar != 0 && vw >= 560 {
			return false
		}
		return layoutModeForWidth(vw) == layoutCompact
	}
	return false
}

func compactPagePadXForSize(vw, vh float32) float32 {
	if platform.ClassifyPosture(vw, vh) == platform.PostureFoldableCover {
		return CompactPagePadX // 16 DIP balanced outer gutter on 466×678 cover display
	}
	if vw >= 600 {
		return 24
	}
	if vw >= 380 {
		return CompactPagePadXWide
	}
	return CompactPagePadX
}

func compactPagePadXForWidth(vw float32) float32 {
	return compactPagePadXForSize(vw, viewportSize().Height)
}

func currentPagePadX() float32 {
	if isBigScreenActive() {
		return currentLayoutTokens().Space.PagePadX
	}
	if isCompactLayout() {
		sz := viewportSize()
		return compactPagePadXForSize(sz.Width, sz.Height)
	}
	if isFoldableUnfoldedLandscape() {
		return 24
	}
	return PagePadX
}

// compactHeaderTopPad returns generous top clearance for compact headers.
// Note: MyGo's root element already insets children by Context.SafeArea(), so
// mobile viewports only need comfortable optical padding (14 DIP) instead of
// double-adding safe.Top; narrow desktop windows clear window controls (tb.Bottom+12).
func compactHeaderTopPad(tb ui.TitleBar) float32 {
	if tb.Bottom > 0 {
		return max(tb.Bottom+12, float32(18))
	}
	if isFoldableCoverPosture() {
		return 12
	}
	if isNativeTabUIContext() || platform.IsMobile() {
		// Root tabs have no UIKit navigation bar above them; SafeArea.Top already
		// clears the status bar / Dynamic Island, so use a calm 14 DIP optical pad.
		return 14
	}
	return 14
}

// compactHeaderRightPad returns right padding for a compact header row.
// When topPad already clears tb.Bottom (e.g. Windows/Linux right-side caption
// buttons at Y=0..32 while topPad >= 32), controls span the full width instead
// of wasting tb.Right (138 DIP) on narrow windows.
func compactHeaderRightPad(tb ui.TitleBar, topPad, padX float32) float32 {
	if tb.Right > 0 && (tb.Bottom <= 0 || topPad < tb.Bottom) {
		return max(tb.Right, padX)
	}
	return padX
}

// compactHeroTopPad returns generous Apple TV+ / Infuse-style top breathing room
// for the Home Spotlight / Continue Hero editorial block in compact mode so full-bleed
// cover artwork shines and the floating search bar never crowds the title, while
// scaling gracefully for short folded cover displays like iPhone Duo (466×678 DIP).
func compactHeroTopPad(tb ui.TitleBar) float32 {
	headerBottom := compactHeaderTopPad(tb) + HeaderRowH
	vh := viewportSize().Height
	var target float32
	switch {
	case isFoldableCoverPosture():
		target = 132
	case platform.IsShortViewport(vh):
		target = 136
	case vh > 0:
		target = min(float32(216), max(float32(168), vh*0.23))
	default:
		target = 184
	}
	return max(target, headerBottom+44)
}

// mobileLandscapeHeroTopPad returns generous top clearance for Home Spotlight /
// Continue Hero on wide short-height mobile viewports (such as iPhone Duo unfolded
// landscape 951×669) so the hero title sits comfortably below the floating search bar.
func mobileLandscapeHeroTopPad() float32 {
	return 136
}

// compactDetailHeroTopPad returns spacious editorial top padding for Detail Hero
// Content in compact mode so the title/poster sits calmly below the 44 DIP floating
// Back button across iPhone 17 & iPhone Duo postures.
func compactDetailHeroTopPad(tb ui.TitleBar) float32 {
	backBottom := compactHeaderTopPad(tb) + 44
	vh := viewportSize().Height
	var target float32
	switch {
	case isFoldableCoverPosture():
		target = 132
	case platform.IsShortViewport(vh):
		target = 136
	case vh > 0:
		target = min(float32(208), max(float32(164), vh*0.22))
	default:
		target = 176
	}
	return max(target, backBottom+48)
}

// mobileLandscapeDetailHeroTopPad returns generous top clearance for Detail Hero
// Content on wide short-height mobile viewports (such as iPhone Duo unfolded
// landscape 951×669) so the hero lockup never crowds the floating Back button.
func mobileLandscapeDetailHeroTopPad() float32 {
	return 132
}

// isMobileShortLandscape reports a wide mobile viewport with constrained height,
// such as iPhone Duo unfolded landscape (951×669 DIP).
func isMobileShortLandscape() bool {
	if isFoldableUnfoldedLandscape() {
		return true
	}
	if !platform.IsMobile() {
		return false
	}
	sz := viewportSize()
	return sz.Width >= CompactBreakpoint && platform.IsShortViewport(sz.Height)
}

func effectiveRailWidth() float32 {
	if isCompactLayout() || isNativeTabUIContext() {
		return 0
	}
	if isBigScreenActive() {
		return currentLayoutTokens().Rail.Width
	}
	if isFoldableUnfoldedLandscape() {
		return DuoUnfoldedRailWidth
	}
	return currentLayoutTokens().Rail.Width
}

func currentRailWidth() float32 {
	return effectiveRailWidth()
}

func currentRailLeftOffset() float32 {
	if isCompactLayout() || isRightAlignedRail() || isNativeTabUIContext() {
		return 0
	}
	return effectiveRailWidth()
}

func currentRailRightOffset() float32 {
	if isRightAlignedRail() && !isNativeTabUIContext() {
		return effectiveRailWidth()
	}
	return 0
}

// compactBottomNavHeight returns the posture-tuned Cupertino bottom navigation bar height:
// 54 DIP on iPhone Duo folded cover (466×678), 58 DIP on unfolded portrait (669×951),
// and 64 DIP on standard phones.
func compactBottomNavHeight() float32 {
	switch currentViewportPosture() {
	case platform.PostureFoldableCover:
		return BottomNavHeightFoldableCover
	case platform.PostureFoldableUnfoldedTal:
		return BottomNavHeightUnfoldedTall
	default:
		return BottomNavHeight
	}
}

func bottomNavTotalHeight() float32 {
	if !isCompactLayout() || isSoftwareKeyboardOpen() || isNativeTabUIContext() {
		return 0
	}
	return compactBottomNavHeight()
}

func bottomNavTotalHeightPeek() float32 {
	if !isCompactLayoutPeek() || isNativeTabUIContext() {
		return 0
	}
	return compactBottomNavHeight()
}

// headerControlHeight returns the unified optical height (in DIPs) for every
// control in the Welcome header row: search pills, sort/filter popovers,
// storage and scan pills, and circular icon buttons.
// Desktop keeps 36 DIP and Big Screen keeps tk.Chrome.CircleBtnSize unchanged;
// compact and mobile / iOS native tab headers unify every control at 44 DIP.
func headerControlHeight(tk studio.LayoutTokens) float32 {
	h := tk.Chrome.CircleBtnSize
	if !tk.BigScreen && (isCompactLayout() || platform.IsMobile() || isNativeTabUIContext()) && h < 44 {
		return 44
	}
	return h
}

// mobileHeaderSearchPillStyle returns unified 44 DIP pill metrics (Height 44,
// Radius 22, FontSize 14, balanced padding) for header search inputs on
// compact/mobile viewports, and an empty Attr on desktop (36 DIP) / Big Screen.
func mobileHeaderSearchPillStyle(tk studio.LayoutTokens) s.Attr {
	if tk.BigScreen {
		return s.Attr{}
	}
	h := headerControlHeight(tk)
	if h <= 36 {
		return s.Attr{}
	}
	return s.Of(
		s.Height(h),
		s.MinHeight(h),
		s.Radius(h/2),
		s.FontSize(14),
		s.Padding(4, 34, 4, 38),
	)
}

// nativeDockScrollBottomInset returns extra bottom padding inside scrollable
// content when running inside iOS native UITabBarController where the browse
// and detail stages bleed underneath the floating Liquid Glass dock.
func nativeDockScrollBottomInset() float32 {
	if !isNativeTabUIContext() {
		return 0
	}
	safe := viewportSafeArea()
	if safe.Bottom > mobileKeyboardInsetThreshold {
		return 0 // keyboard open; don't over-pad
	}
	return safe.Bottom
}

// nativeDockEdgeInsets returns extra inner horizontal padding for hardware
// cutouts (< 60 DIP, e.g. iPhone landscape Dynamic Island) inside an iOS native
// tab full-bleed viewport, while returning (0, 0) for floating side-dock edges
// (iPhone Duo safe.Left >= 60, safe.Right >= 60, or Reserved.VerticalBar != 0)
// so content, headers, grids, shelves, and cards span symmetrically from padX
// to padX directly behind the translucent floating dock with zero blank strip.
func nativeDockEdgeInsets() (left, right float32) {
	if !isNativeTabUIContext() {
		return 0, 0
	}
	if viewportReserved().VerticalBar != 0 {
		return 0, 0
	}
	safe := viewportSafeArea()
	if safe.Left < 60 {
		left = safe.Left
	}
	if safe.Right < 60 {
		right = safe.Right
	}
	return left, right
}

// effectivePagePadLeft returns the inner leading content padding for pages,
// headers, sections, grids, and horizontal shelf rows inside the full-bleed
// native tab viewport.
func effectivePagePadLeft() float32 {
	dockL, _ := nativeDockEdgeInsets()
	return currentPagePadX() + dockL
}

// effectivePagePadRight returns the inner trailing content padding for pages,
// headers, sections, grids, and horizontal shelf rows inside the full-bleed
// native tab viewport.
func effectivePagePadRight() float32 {
	_, dockR := nativeDockEdgeInsets()
	return currentPagePadX() + dockR
}

// homePagePadLeft returns the leading content padding for Home sections,
// headers, and shelves that span underneath the floating desktop sidebar rail.
func homePagePadLeft() float32 {
	return currentRailLeftOffset() + effectivePagePadLeft()
}

// homePagePadRight returns the trailing content padding for Home sections,
// headers, and shelves that span underneath a right-aligned floating rail.
func homePagePadRight() float32 {
	return currentRailRightOffset() + effectivePagePadRight()
}

func clampedModalWidth(desktopWidth float32) float32 {
	sz := viewportSize()
	vw := sz.Width
	if vw <= 0 {
		return desktopWidth
	}
	if pl := SplitSafeModalPlacement(viewportReserved(), sz.Width, sz.Height); pl.HasDivision && pl.MaxWidth > 0 {
		vw = pl.MaxWidth
	}
	maxW := vw - 24
	if maxW < desktopWidth {
		if maxW < 240 {
			return max(vw-16, 200)
		}
		return maxW
	}
	return desktopWidth
}

func clampedModalMaxHeight(desktopMaxH float32) float32 {
	sz := viewportSize()
	vh := sz.Height
	if vh <= 0 {
		return desktopMaxH
	}
	if pl := SplitSafeModalPlacement(viewportReserved(), sz.Width, sz.Height); pl.HasDivision && pl.MaxHeight > 0 {
		vh = pl.MaxHeight
	}
	maxH := vh - 32
	if maxH < desktopMaxH {
		if maxH < 240 {
			return max(vh-16, 200)
		}
		return maxH
	}
	return desktopMaxH
}

// posterRowCardWidthFor returns the 2:3 poster width used by horizontal poster shelves
// on Home so Continue Watching / Spotlight cards and poster-wall rows share the exact
// same cover height (width * 1.5) across desktop, mobile/foldable, and Big Screen modes.
func posterRowCardWidthFor(tk studio.LayoutTokens) float32 {
	if tk.BigScreen {
		return tk.Card.PosterWidth
	}
	if isFoldableUnfoldedPortrait() {
		return 144
	}
	if isCompactLayout() {
		return 124
	}
	return tk.Card.PosterWidth
}

// spotlightCardMetrics returns (activeW, inactiveW, cardH) for Home Hero expanding cards.
// Its height and inactive 2:3 poster width match the Home poster-wall shelves below
// across desktop (148×222 / 395×222), compact phones (124×186), foldable postures,
// and 10-foot Big Screen viewports.
func spotlightCardMetrics() (activeW, inactiveW, cardH float32) {
	tk := currentLayoutTokens()
	if tk.BigScreen {
		return tk.Card.SpotlightActiveW, tk.Card.SpotlightInactiveW, tk.Card.SpotlightH
	}
	posterW := posterRowCardWidthFor(tk)
	cardH = posterW * 1.5
	idealActiveW := float32(math.Round(float64(cardH) * 16.0 / 9.0))
	if !isCompactLayout() {
		return idealActiveW, posterW, cardH
	}
	sz := viewportSize()
	vw, vh := sz.Width, sz.Height
	padX := compactPagePadXForSize(vw, vh)
	avail := vw - 2*padX
	switch effectiveViewportPosture(vw, vh, viewportReserved()) {
	case platform.PostureFoldableUnfoldedTal:
		// iPhone Duo unfolded portrait (669×951 DIP): generous 16:9 wide card + full next-poster peek.
		return min(idealActiveW, max(float32(320), avail-160)), posterW, cardH
	case platform.PostureFoldableCover:
		// iPhone Duo folded cover (466×678 DIP): match 124×186 poster cover height while keeping next-card peek.
		return min(idealActiveW, max(float32(256), avail-64)), posterW, cardH
	default:
		activeW = min(idealActiveW, max(float32(240), avail-48))
		if activeW > avail && avail > 180 {
			activeW = avail
		}
		return activeW, posterW, cardH
	}
}

// spotlightStripHeight returns the fixed container height for the Home Hero expanding
// strip so vertical CLS stays 0.00 DIP across active card transitions without clipping.
func spotlightStripHeight() float32 {
	if isBigScreenActive() {
		return currentLayoutTokens().Card.SpotlightStripH
	}
	_, _, cardH := spotlightCardMetrics()
	return cardH + 10
}

// posterGridColumnsStyle returns posture-tuned grid columns and gaps for poster walls.
// iPhone Duo folded cover (466×678) uses a spacious 2-column grid (12 DIP gap);
// iPhone Duo unfolded portrait (669×951) upgrades to 3 crisp columns (14 DIP gap);
// standard phones and desktop preserve their tuned auto-fill tracks.
func posterGridColumnsStyle(bigScreen bool, tk studio.LayoutTokens, desktopMinW float32) s.Attr {
	if bigScreen {
		return s.Of(
			s.Columns(s.RepeatAutoFill(s.Fr(1).Min(tk.Card.PosterWidth))),
			s.GapX(tk.Space.GridGap),
			s.GapY(tk.Space.GridGap+6),
		)
	}
	switch currentViewportPosture() {
	case platform.PostureFoldableCover:
		return s.Of(
			s.Columns(s.Repeat(2, s.Fr(1))),
			s.GapX(12),
			s.GapY(16),
		)
	case platform.PostureFoldableUnfoldedTal:
		return s.Of(
			s.Columns(s.Repeat(3, s.Fr(1))),
			s.GapX(14),
			s.GapY(20),
		)
	case platform.PostureFoldableUnfolded:
		return s.Of(
			s.Columns(s.RepeatAutoFill(s.Fr(1).Min(148))),
			s.GapX(16),
			s.GapY(22),
		)
	}
	if isCompactLayout() {
		return s.Of(
			s.Columns(s.RepeatAutoFill(s.Fr(1).Min(140))),
			s.GapX(14),
			s.GapY(18),
		)
	}
	return s.Of(
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(desktopMinW))),
		s.GapX(20),
		s.GapY(26),
	)
}

func shelfCardWidth(desktopW, minCompactW, peekMargin float32) float32 {
	if isBigScreenActive() {
		return currentLayoutTokens().Card.VideoWidth
	}
	if !isCompactLayout() {
		return desktopW
	}
	vw := safeViewportWidth()
	padX := compactPagePadXForWidth(viewportWidth())
	avail := vw - 2*padX - peekMargin
	if avail < minCompactW {
		avail = minCompactW
	}
	if avail < desktopW {
		return avail
	}
	return desktopW
}

func effectiveShelfStepPx(desktopStep float32) float32 {
	vw := viewportWidthPeek()
	if layoutModeForWidth(vw) != layoutCompact {
		return desktopStep
	}
	return min(desktopStep, max(float32(200), vw*0.75))
}

// renderWelcomeBottomNavBar renders the compact/phone Cupertino + Kubai 5-item bottom
// navigation bar (Home, Library, Sources, Me, Settings) with safe-area bottom inset,
// reusing the desktop rail icons, active highlight, scan status indicator, and downloads badge.
func (w *WelcomeWindow) renderWelcomeBottomNavBar(
	colors func() studio.Colors,
	isImmersive func() bool,
) {
	palette := func() railPalette {
		sc := colors()
		pal := resolveRailPalette(sc)
		if isImmersive != nil && isImmersive() {
			if sc.Dark {
				pal.bg = sc.Canvas.Alpha(0.94)
				pal.divider = s.RGBA(255, 255, 255, 0.12)
				pal.selectedBg = s.RGBA(255, 255, 255, 0.14)
			} else {
				pal.bg = sc.Canvas.Alpha(0.96)
				pal.divider = s.RGBA(15, 23, 42, 0.10)
				pal.selectedBg = s.RGBA(15, 23, 42, 0.08)
			}
		}
		return pal
	}

	type bottomNavSpec struct {
		id             string
		label          string
		shortLabel     string
		icons          railIconPair
		active         func() bool
		onClick        func()
		indicatorColor func(railPalette) (s.Color, bool)
		indicatorPulse func() bool
		renderBadge    func()
	}

	cleanNavLabel := func(lbl string) string {
		return strings.TrimSpace(strings.TrimRight(lbl, "…."))
	}

	items := []bottomNavSpec{
		{
			id:         NavHome,
			label:      cleanNavLabel(i18n.T("welcome.nav.home")),
			shortLabel: cleanNavLabel(i18n.T("welcome.nav.home")),
			icons:      builtinRailIconPair(NavHome),
			active:     func() bool { return w.isRailNavActive(NavHome) },
			onClick:    func() { w.SelectNav(NavHome) },
		},
		{
			id:         NavAllMedia,
			label:      cleanNavLabel(i18n.T("welcome.group.library")),
			shortLabel: cleanNavLabel(i18n.T("welcome.group.library")),
			icons:      builtinRailIconPair(NavAllMedia),
			active:     func() bool { return w.isRailNavActive(NavAllMedia) },
			onClick:    func() { w.SelectNav(NavAllMedia) },
		},
		{
			id:         NavSources,
			label:      cleanNavLabel(i18n.T("welcome.group.sources")),
			shortLabel: cleanNavLabel(i18n.T("welcome.group.sources")),
			icons:      builtinRailIconPair(NavSources),
			active:     func() bool { return w.isRailNavActive(NavSources) },
			onClick:    func() { w.SelectNav(NavSources) },
			indicatorColor: func(pal railPalette) (s.Color, bool) {
				_ = w.progressRev.Get()
				var hasErr bool
				for _, src := range w.sources() {
					if src.Status == SourceScanning {
						return pal.statusActive, true
					}
					if src.Status == SourceError {
						hasErr = true
					}
				}
				if hasErr {
					return pal.indicatorRed, true
				}
				return s.Color{}, false
			},
			indicatorPulse: func() bool {
				_ = w.progressRev.Get()
				for _, src := range w.sources() {
					if src.Status == SourceScanning {
						return true
					}
				}
				return false
			},
		},
		{
			id:         NavMe,
			label:      cleanNavLabel(i18n.T("welcome.nav.me")),
			shortLabel: cleanNavLabel(i18n.T("welcome.nav.me")),
			icons:      builtinRailIconPair(NavMe),
			active:     func() bool { return w.isRailNavActive(NavMe) },
			onClick:    func() { w.SelectNav(NavMe) },
			renderBadge: func() {
				ui.DynamicOn(func() int {
					_ = w.dataRev.Get()
					_ = w.progressRev.Get()
					if w.deps.Downloads == nil {
						return 0
					}
					return w.deps.Downloads.ActiveCount()
				}, func(active int) {
					if active > 0 {
						renderRailCornerBadge("Active Downloads Badge", fmt.Sprintf("%d", active), "danger", colors)
					}
				})
			},
		},
		{
			id:         NavSettings,
			label:      cleanNavLabel(i18n.T("welcome.footer.settings")),
			shortLabel: cleanNavLabel(i18n.T("welcome.footer.settings")),
			icons:      builtinRailIconPair("settings"),
			active:     func() bool { return w.isRailNavActive(NavSettings) },
			onClick:    w.triggerSettings,
		},
	}

	itemEls := make([]ui.Element, len(items))
	activeNavIdx := func() int {
		for i, it := range items {
			if it.active != nil && ui.Untrack(it.active) {
				return i
			}
		}
		return 0
	}

	navBar := ui.Row().
		Label("Welcome Bottom Nav").
		Hidden(isSoftwareKeyboardOpen).
		Style(
			s.Position(s.Relative),
			s.ZIndex(5),
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.SpaceAround),
			s.Gap(4),
			s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr {
				pal := palette()
				navH := compactBottomNavHeight()
				padY := float32(8)
				if navH <= BottomNavHeightFoldableCover {
					padY = 4
				} else if navH <= BottomNavHeightUnfoldedTall {
					padY = 6
				}
				return s.Of(
					s.Height(navH),
					s.Padding(padY, 12, padY, 12),
					s.Background(pal.bg),
					s.BorderColor(pal.divider),
				)
			}),
		)
	studio.AttachTabBarScrub(
		navBar,
		func() int { return len(items) },
		func(idx int) (ui.Rect, bool) {
			if idx < 0 || idx >= len(itemEls) || !itemEls[idx].Valid() {
				return ui.Rect{}, false
			}
			return itemEls[idx].Bounds(), true
		},
		activeNavIdx,
		func(idx int) {
			if idx >= 0 && idx < len(items) && items[idx].onClick != nil {
				items[idx].onClick()
			}
		},
		nil,
	)
	navBar.Children(func() {
		// Bleed frosted bottom nav surface down under the Home Indicator and horizontal safe areas
		// (matching MyGo ui/mobile/bars.go pattern so there is never a black bar at screen bottom).
		ui.Box().
			Role(ui.RoleNone).
			Label("Welcome Bottom Nav Safe Bleed").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(s.Percent(100)),
				s.Dynamic(func() s.Attr {
					safe := viewportSafeArea()
					pal := palette()
					return s.Of(
						s.Left(-safe.Left),
						s.Right(-safe.Right),
						s.Height(safe.Bottom),
						s.Background(pal.bg),
					)
				}),
			)
		// Horizontal safe-area side bleeds for landscape phone/foldable bars.
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Dynamic(func() s.Attr {
					safe := viewportSafeArea()
					return s.Of(
						s.Left(-safe.Left),
						s.Width(safe.Left),
						s.Background(palette().bg),
					)
				}),
			)
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Dynamic(func() s.Attr {
					safe := viewportSafeArea()
					return s.Of(
						s.Right(-safe.Right),
						s.Width(safe.Right),
						s.Background(palette().bg),
					)
				}),
			)

		for idx, spec := range items {
			i := idx
			it := spec
			isActive := func() bool { return it.active != nil && it.active() }
			hovered := ui.NewSignal(false)
			btn := ui.ButtonBase().
				Label(it.label).
				OnHover(hovered.Set).
				OnClick(func() {
					mobileHapticSelection()
					if it.onClick != nil {
						it.onClick()
					}
				}).
				Style(
					s.Position(s.Relative),
					s.Grow(1),
					s.Width(0),
					s.MinWidth(44),
					s.Direction(s.Vertical),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(3),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
					ui.Animate(railIconColorTransition),
					s.Dynamic(func() s.Attr {
						pal := palette()
						btnH := max(float32(44), compactBottomNavHeight()-10)
						if isActive() {
							return s.Of(s.Height(btnH), s.MinHeight(44), s.TextColor(pal.iconActive))
						}
						return s.Of(
							s.Height(btnH),
							s.MinHeight(44),
							s.TextColor(pal.iconInactive),
							s.Hover(s.TextColor(pal.iconActive)),
						)
					}),
				).Children(func() {
				// Cupertino-style sleek icon-only capsule pill (no chunky outer box behind icon+label)
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Position(s.Relative),
						s.Width(44),
						s.Height(28),
						s.Radius(14),
						s.Align(s.Center),
						s.Justify(s.Center),
						ui.Animate(railIconColorTransition),
						s.Dynamic(func() s.Attr {
							pal := palette()
							if isActive() {
								return s.Background(pal.selectedBg)
							}
							if hovered.Get() {
								return s.Background(pal.hoverBg)
							}
							return s.Background(s.Transparent)
						}),
					).Children(func() {
					ui.Icon(func() *ui.SVG {
						if isActive() {
							return it.icons.active
						}
						return it.icons.inactive
					}).
						Role(ui.RoleNone).
						Label("Bottom Nav Icon "+it.id).
						Style(
							s.Width(19),
							s.Height(19),
							s.NoShrink(true),
						)

					if it.indicatorColor != nil {
						ui.Show(func() bool {
							_, ok := it.indicatorColor(palette())
							return ok
						}, func() {
							ui.Box().
								Role(ui.RoleNone).
								Label("Bottom Nav Indicator "+it.id).
								PassThrough(true).
								Style(
									s.Position(s.Absolute),
									s.Top(3),
									s.Right(7),
									s.Width(7),
									s.Height(7),
									s.Align(s.Center),
									s.Justify(s.Center),
								).Children(func() {
								ui.Show(func() bool {
									return it.indicatorPulse != nil && it.indicatorPulse()
								}, func() {
									renderPulsingDot(7, func() s.Color {
										c, _ := it.indicatorColor(palette())
										return c
									})
								}, func() {
									ui.Box().
										Role(ui.RoleNone).
										Style(
											s.Width(7),
											s.Height(7),
											s.Radius(3.5),
											s.Dynamic(func() s.Attr {
												c, _ := it.indicatorColor(palette())
												return s.Background(c)
											}),
										)
								})
							})
						})
					}

					if it.renderBadge != nil {
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Top(-2),
								s.Right(2),
							).Children(it.renderBadge)
					}
				})

				ui.Text(it.shortLabel).
					Role(ui.RoleNone).
					Label("Bottom Nav Label "+it.id).
					Style(
						s.Width(s.Fill),
						s.Padding(0, 2),
						s.FontSize(10.5),
						s.LineHeight(1.2),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Center),
						s.Dynamic(func() s.Attr {
							if isActive() {
								return s.FontWeight(s.Semibold)
							}
							return s.FontWeight(s.Medium)
						}),
					)
			})
			itemEls[i] = btn
		}
	})
}

func (w *WelcomeWindow) renderCompactAboutHeaderBtn(colors func() studio.Colors, isImmersive func() bool) {
	aboutLabel := i18n.T("settings.about.title")
	if aboutLabel == "" || aboutLabel == "settings.about.title" {
		aboutLabel = welcomeText("About", "关于")
	}
	ui.ButtonBase().
		Label(aboutLabel).
		Tooltip(aboutLabel).
		OnClick(func() { w.SelectNav(NavAbout) }).
		Style(minimalHeaderIconBtnStyle(colors, isImmersive)).
		Children(func() {
			welcomeLineIcon("info", 15, 1.85, func(dark bool) s.Color {
				if isImmersive != nil && isImmersive() && dark {
					return s.RGBA(255, 255, 255, 0.88)
				}
				return studio.MutedIconColor(dark)
			})
		})
}
