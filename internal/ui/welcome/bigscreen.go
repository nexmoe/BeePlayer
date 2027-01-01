package welcome

import (
	"context"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// NavTab identifies a primary navigation route in WelcomeWindow (e.g. NavHome, NavAllMedia, NavSources).
type NavTab = string

// BigScreen 10-foot UI baseline metrics (in DIPs / pt).
const (
	BigScreenRailWidth         float32 = 108
	BigScreenRailExpandedWidth float32 = 236
	BigScreenRailTileSize      float32 = 58
	BigScreenRailIconSize      float32 = 26
	BigScreenRowMinHeight      float32 = 56
	BigScreenOverscanPadX      float32 = 48
	BigScreenOverscanPadY      float32 = 27
	BigScreenFocusRingWidth    float32 = 3.0
	BigScreenFocusScale        float32 = 1.07
	BigScreenShelfGap          float32 = 28
	BigScreenGlyphBarHeight    float32 = 52
)

var bigScreenFocusTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 220 * time.Millisecond,
			Bounce:   0.08,
		},
		Oklab: true,
	},
	Colors: true,
	Pose:   true,
}

// ScaleTokens holds typography, spacing, sizing, and focus tokens for either
// standard desktop/mobile mode or 10-foot TV / Big Screen mode.
type ScaleTokens struct {
	BigScreen         bool
	HeroTitleFontSize float32
	SectionTitleSize  float32
	CardTitleFontSize float32
	BodyFontSize      float32
	SecondaryFontSize float32
	MinFontSize       float32
	RailWidth         float32
	RailExpandedWidth float32
	RailTileSize      float32
	RailIconSize      float32
	RowMinHeight      float32
	OverscanPadX      float32
	OverscanPadY      float32
	PosterCardWidth   float32
	ShelfGap          float32
	FocusRingWidth    float32
	FocusScale        float32
	HideHoverMicro    bool
}

// ScaleTokensFor computes the active UI scale tokens for bigScreen mode and viewportW.
func ScaleTokensFor(bigScreen bool, viewportW float32) ScaleTokens {
	if !bigScreen {
		return ScaleTokens{
			BigScreen:         false,
			HeroTitleFontSize: 40,
			SectionTitleSize:  13.5,
			CardTitleFontSize: 13,
			BodyFontSize:      13,
			SecondaryFontSize: 11.5,
			MinFontSize:       9.5,
			RailWidth:         SidebarRailWidth,
			RailExpandedWidth: SidebarRailWidth,
			RailTileSize:      SidebarItemTileSize,
			RailIconSize:      SidebarItemIconSize,
			RowMinHeight:      38,
			OverscanPadX:      PagePadX,
			OverscanPadY:      0,
			PosterCardWidth:   148,
			ShelfGap:          16,
			FocusRingWidth:    1,
			FocusScale:        1.0,
			HideHoverMicro:    false,
		}
	}

	// Converge horizontal poster shelves to 4–5 visible cards per row with generous
	// spacing so 1.07x focused card scale-up never clips or overlaps neighbors.
	vw := viewportW
	if vw <= 0 {
		vw = 1280
	}
	avail := vw - BigScreenRailWidth - 2*BigScreenOverscanPadX
	if avail < 640 {
		avail = 640
	}
	cardW := (avail - 4*BigScreenShelfGap) / 4.5
	if cardW < 196 {
		cardW = 196
	} else if cardW > 312 {
		cardW = 312
	}

	return ScaleTokens{
		BigScreen:         true,
		HeroTitleFontSize: 44,
		SectionTitleSize:  22,
		CardTitleFontSize: 20,
		BodyFontSize:      19,
		SecondaryFontSize: 16,
		MinFontSize:       15,
		RailWidth:         BigScreenRailWidth,
		RailExpandedWidth: BigScreenRailExpandedWidth,
		RailTileSize:      BigScreenRailTileSize,
		RailIconSize:      BigScreenRailIconSize,
		RowMinHeight:      BigScreenRowMinHeight,
		OverscanPadX:      BigScreenOverscanPadX,
		OverscanPadY:      BigScreenOverscanPadY,
		PosterCardWidth:   cardW,
		ShelfGap:          BigScreenShelfGap,
		FocusRingWidth:    BigScreenFocusRingWidth,
		FocusScale:        BigScreenFocusScale,
		HideHoverMicro:    true,
	}
}

// CurrentScaleTokens returns the active ScaleTokens using current platform state and viewport width.
func CurrentScaleTokens() ScaleTokens {
	return ScaleTokensFor(platform.IsTVOrBigScreen(), viewportWidth())
}

func (w *WelcomeWindow) isBigScreen() bool {
	if w != nil && w.bigScreen != nil {
		return w.bigScreen.Get() || platform.IsTVOrBigScreen()
	}
	return platform.IsTVOrBigScreen()
}

func (w *WelcomeWindow) isBigScreenPeek() bool {
	if w != nil && w.bigScreen != nil {
		return w.bigScreen.Peek() || platform.IsTVOrBigScreen()
	}
	return platform.IsTVOrBigScreen()
}

func (w *WelcomeWindow) scaleTokens() ScaleTokens {
	return ScaleTokensFor(w.isBigScreen(), viewportWidth())
}

// SetReducedGlass toggles the low-end TV glass downgrade hook, replacing heavy
// glass blur with clean translucent dark backdrops.
func (w *WelcomeWindow) SetReducedGlass(on bool) {
	if w.reducedGlass == nil {
		return
	}
	w.poster.post(func() {
		w.reducedGlass.Set(on)
	})
}

// ReducedGlass reports whether low-end TV glass downgrade is active.
func (w *WelcomeWindow) ReducedGlass() bool {
	return w.reducedGlass != nil && w.reducedGlass.Peek()
}

func (w *WelcomeWindow) isReducedGlass() bool {
	return w.reducedGlass != nil && w.reducedGlass.Get()
}

// ClearPosterCache evicts all in-memory decoded poster bitmaps (for OnMemoryWarning).
func (w *WelcomeWindow) ClearPosterCache() {
	w.clearPosters()
}

// CurrentNav returns the currently active primary navigation route for state preservation.
func (w *WelcomeWindow) CurrentNav() NavTab {
	if w.selectedNav == nil {
		return NavHome
	}
	nav := w.selectedNav.Peek()
	if nav == "" {
		return NavHome
	}
	return nav
}

// SetInputDevice updates the active input device kind driving the Big Screen glyph legend bar.
func (w *WelcomeWindow) SetInputDevice(dev gamepad.InputDeviceKind) {
	if w.inputDevice == nil {
		return
	}
	w.poster.post(func() {
		if w.inputDevice.Peek() != dev {
			w.inputDevice.Set(dev)
		}
	})
}

// InputDevice returns the active input device kind.
func (w *WelcomeWindow) InputDevice() gamepad.InputDeviceKind {
	if w.inputDevice == nil {
		return gamepad.DeviceKeyboard
	}
	return w.inputDevice.Peek()
}

// FocusMemory returns the per-route/shelf focus memory store used in TV/Big Screen mode.
func (w *WelcomeWindow) FocusMemory() *tvcontrol.FocusMemory {
	return w.focusMemory
}

// CardContextTarget describes the card currently targeted by a long-press context menu.
type CardContextTarget struct {
	MediaID     string
	ContinueID  string
	Title       string
	Watched     bool
	HasVersions bool
	IsContinue  bool
	Scope       string
	FocusKey    string
}

func (w *WelcomeWindow) currentFocusScope() string {
	if w.detailID != nil && w.detailID.Peek() != "" {
		return "detail:" + w.detailID.Peek()
	}
	return "nav:" + w.CurrentNav()
}

func (w *WelcomeWindow) rememberFocus(scope, key string) {
	if w.focusMemory == nil || scope == "" || key == "" {
		return
	}
	w.focusMemory.Remember(scope, key)
}

type gamepadTarget struct {
	ui.Element
	activate func()
}

// NavigateGamepadFocus moves desktop focus among registered cards and rail
// buttons. MyGo exposes spatial navigation for native keys but no public
// key injection API. Use the same layout bounds and actions as the UI.
func (w *WelcomeWindow) NavigateGamepadFocus(action gamepad.Action) {
	if action < gamepad.ActionUp || action > gamepad.ActionConfirm || w.hasBlockingOverlayPeek() {
		return
	}
	scope := w.currentFocusScope() + "|"
	var current, best gamepadTarget
	w.focusElMu.Lock()
	for _, target := range w.focusEls {
		if target.Valid() && target.Focused() {
			current = target
			break
		}
	}
	if action == gamepad.ActionConfirm {
		w.focusElMu.Unlock()
		if current.activate != nil {
			current.activate()
		}
		return
	}
	var origin ui.Rect
	if current.Valid() {
		origin = current.Bounds()
	}
	var score float32
	for key, target := range w.focusEls {
		if !target.Valid() || target.Element == current.Element || !(strings.HasPrefix(key, scope) || strings.HasPrefix(key, "rail|")) {
			continue
		}
		r := target.Bounds()
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		dx, dy := r.X-origin.X+(r.W-origin.W)/2, r.Y-origin.Y+(r.H-origin.H)/2
		if current.Valid() {
			if action == gamepad.ActionDown || action == gamepad.ActionUp {
				dx, dy = dy, dx
			}
			if action == gamepad.ActionLeft || action == gamepad.ActionUp {
				dx = -dx
			}
			if dx <= 0 {
				continue
			}
		}
		if d := dx*dx + 4*dy*dy; !best.Valid() || d < score {
			best, score = target, d
		}
	}
	w.focusElMu.Unlock()
	if best.Valid() {
		best.Focus()
	}
}

func (w *WelcomeWindow) registerFocusElement(scope, key string, el ui.Element, autoFocusDefault bool, activate func()) {
	if scope == "" || key == "" || !el.Valid() {
		return
	}
	w.focusElMu.Lock()
	if w.focusEls == nil {
		w.focusEls = make(map[string]gamepadTarget)
	}
	fullKey := scope + "|" + key
	w.focusEls[fullKey] = gamepadTarget{el, activate}
	w.focusElMu.Unlock()

	ui.OnCleanup(func() {
		w.focusElMu.Lock()
		if cur, ok := w.focusEls[fullKey]; ok && cur.Element == el {
			delete(w.focusEls, fullKey)
		}
		w.focusElMu.Unlock()
	})

	if !w.isBigScreenPeek() {
		return
	}
	remembered, hasRem := "", false
	if w.focusMemory != nil {
		remembered, hasRem = w.focusMemory.Restore(scope)
	}
	shouldFocus := (hasRem && remembered == key) || (!hasRem && autoFocusDefault)
	if shouldFocus {
		w.poster.post(func() {
			if el.Valid() && !w.hasBlockingOverlayPeek() {
				el.Focus(ui.FocusOptions{PreventScroll: true})
			}
		})
	}
}

func (w *WelcomeWindow) restoreRememberedFocus() {
	if !w.isBigScreenPeek() || w.focusMemory == nil {
		return
	}
	scope := w.currentFocusScope()
	key, ok := w.focusMemory.Restore(scope)
	if !ok || key == "" {
		return
	}
	w.focusElMu.Lock()
	el, exists := w.focusEls[scope+"|"+key]
	w.focusElMu.Unlock()
	if exists && el.Valid() {
		el.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (w *WelcomeWindow) setFocusedCard(target CardContextTarget) {
	w.focusElMu.Lock()
	w.focusedCard = target
	w.hasFocusedCard = true
	w.focusElMu.Unlock()
	if target.Scope != "" && target.FocusKey != "" {
		w.rememberFocus(target.Scope, target.FocusKey)
	}
}

func (w *WelcomeWindow) clearFocusedCard(focusKey string) {
	w.focusElMu.Lock()
	if w.hasFocusedCard && (focusKey == "" || w.focusedCard.FocusKey == focusKey) {
		w.hasFocusedCard = false
	}
	w.focusElMu.Unlock()
}

func (w *WelcomeWindow) activeFocusedCard() (CardContextTarget, bool) {
	w.focusElMu.Lock()
	defer w.focusElMu.Unlock()
	return w.focusedCard, w.hasFocusedCard
}

// OpenCardContextMenu opens the TV-friendly inline long-press context menu for target.
func (w *WelcomeWindow) OpenCardContextMenu(target CardContextTarget) {
	if target.Title == "" && target.MediaID == "" && target.ContinueID == "" {
		return
	}
	w.poster.post(func() {
		w.cardMenuTarget.Set(target)
		w.cardMenuOpen.Set(true)
	})
}

// CloseCardContextMenu dismisses the inline TV long-press context menu.
func (w *WelcomeWindow) CloseCardContextMenu() {
	w.poster.post(func() {
		if w.cardMenuOpen != nil && w.cardMenuOpen.Peek() {
			w.cardMenuOpen.Set(false)
			w.restoreRememberedFocus()
		}
	})
}

// HasCardContextMenu reports whether the inline TV card context menu is open.
func (w *WelcomeWindow) HasCardContextMenu() bool {
	return w.cardMenuOpen != nil && w.cardMenuOpen.Peek()
}

func (w *WelcomeWindow) hasBlockingOverlayPeek() bool {
	return w.IsPlayerFullScreen() || w.HasModalOverlay()
}

// HasModalOverlay reports when a dialog takes input ahead of the player.
func (w *WelcomeWindow) HasModalOverlay() bool {
	return w.HasCardContextMenu() ||
		w.HasAuxSheet() ||
		w.IsLANPairModalOpen() ||
		(w.openURLModalOpen != nil && w.openURLModalOpen.Peek()) ||
		(w.sourceModalOpen != nil && w.sourceModalOpen.Peek()) ||
		(w.deleteSourceOpen != nil && w.deleteSourceOpen.Peek()) ||
		(w.rematchOpen != nil && w.rematchOpen.Peek())
}

func (w *WelcomeWindow) triggerToggleBigScreen() {
	if w.OnToggleBigScreen != nil {
		w.OnToggleBigScreen()
		return
	}
	platform.SetBigScreenMode(!platform.IsBigScreen())
}

var bigScreenPrimaryTabs = []NavTab{
	NavHome,
	NavAllMedia,
	NavSources,
	NavDownloads,
	NavSettings,
	NavAbout,
}

func (w *WelcomeWindow) cyclePrimaryTab(delta int) bool {
	cur := w.CurrentNav()
	if isLibraryNav(cur) {
		cur = NavAllMedia
	} else if _, ok := ParseSourceNavID(cur); ok {
		cur = NavSources
	}
	idx := 0
	for i, tab := range bigScreenPrimaryTabs {
		if tab == cur {
			idx = i
			break
		}
	}
	nextIdx := (idx + delta + len(bigScreenPrimaryTabs)) % len(bigScreenPrimaryTabs)
	nextTab := bigScreenPrimaryTabs[nextIdx]
	if nextTab == NavSettings {
		w.OpenSettings("")
	} else {
		w.SelectNav(nextTab)
	}
	return true
}

func (w *WelcomeWindow) fallbackBrowseContextTarget() (CardContextTarget, bool) {
	if target, ok := w.activeFocusedCard(); ok {
		return target, true
	}
	// If on Home and no card reported explicit focus yet, fall back to active Continue/Spotlight item.
	if w.CurrentNav() == NavHome && w.deps.Library != nil {
		if cont := w.mergedContinueItems(); len(cont) > 0 {
			idx := 0
			if w.spotlightIdx != nil {
				raw := w.spotlightIdx.Peek()
				idx = ((raw % len(cont)) + len(cont)) % len(cont)
			}
			ci := cont[idx]
			return w.continueContextTarget(ci, "nav:"+NavHome, "continue:"+ci.ID), true
		}
		if recent := w.deps.Library.RecentlyAdded(16); len(recent) > 0 {
			idx := 0
			if w.spotlightIdx != nil {
				raw := w.spotlightIdx.Peek()
				idx = ((raw % len(recent)) + len(recent)) % len(recent)
			}
			card := recent[idx]
			return w.mediaCardContextTarget(card, "nav:"+NavHome, "spotlight:"+card.ID), true
		}
	}
	return CardContextTarget{}, false
}

func (w *WelcomeWindow) mediaCardContextTarget(card MediaCard, scope, key string) CardContextTarget {
	hasVersions := false
	if card.ID != "" && w.deps.Library != nil {
		if det, ok := w.deps.Library.GetDetail(card.ID); ok && det != nil && len(det.Versions) > 1 {
			hasVersions = true
		}
	}
	return CardContextTarget{
		MediaID:     card.ID,
		Title:       card.Title,
		Watched:     card.Watched,
		HasVersions: hasVersions,
		IsContinue:  false,
		Scope:       scope,
		FocusKey:    key,
	}
}

func (w *WelcomeWindow) continueContextTarget(item ContinueItem, scope, key string) CardContextTarget {
	hasVersions := false
	watched := false
	if item.MediaID != "" && w.deps.Library != nil {
		if det, ok := w.deps.Library.GetDetail(item.MediaID); ok && det != nil {
			hasVersions = len(det.Versions) > 1
			watched = det.Watched
		}
	}
	return CardContextTarget{
		MediaID:     item.MediaID,
		ContinueID:  item.ID,
		Title:       item.Title,
		Watched:     watched,
		HasVersions: hasVersions,
		IsContinue:  true,
		Scope:       scope,
		FocusKey:    key,
	}
}

// HandleGamepadAction routes semantic gamepad/remote actions into WelcomeWindow:
//   - Updates active device glyph hints
//   - ActionPrevTab / ActionNextTab: cycles primary tabs
//   - ActionBack: closes card menu / aux sheet / LAN modal / detail / overlays
//   - ActionConfirm (LongPress): opens inline TV card context menu in browse mode
//   - ActionMenu: opens Settings (or returns Home if already on Settings)
func (w *WelcomeWindow) HandleGamepadAction(ev gamepad.Event) bool {
	if ev.Pressed {
		w.SetInputDevice(ev.Device)
	}
	if !ev.Pressed {
		return false
	}

	switch ev.Action {
	case gamepad.ActionBack:
		return w.NavigateBack()

	case gamepad.ActionPrevTab:
		if w.hasBlockingOverlayPeek() || (w.detailID != nil && w.detailID.Peek() != "") {
			return false
		}
		return w.cyclePrimaryTab(-1)

	case gamepad.ActionNextTab:
		if w.hasBlockingOverlayPeek() || (w.detailID != nil && w.detailID.Peek() != "") {
			return false
		}
		return w.cyclePrimaryTab(1)

	case gamepad.ActionConfirm:
		if !ev.LongPress {
			return false
		}
		if w.hasBlockingOverlayPeek() || (w.detailID != nil && w.detailID.Peek() != "") {
			return false
		}
		if target, ok := w.fallbackBrowseContextTarget(); ok {
			w.OpenCardContextMenu(target)
			return true
		}
		return false

	case gamepad.ActionMenu:
		if w.HasCardContextMenu() {
			w.CloseCardContextMenu()
			return true
		}
		if w.IsPlayerFullScreen() || w.HasAuxSheet() || w.IsLANPairModalOpen() {
			return false
		}
		if w.CurrentNav() == NavSettings && (w.detailID == nil || w.detailID.Peek() == "") {
			w.SelectNav(NavHome)
			return true
		}
		w.OpenSettings("")
		return true
	}

	return false
}

// bigScreenFocusAttr returns high-contrast 10-foot focus visuals (bright 3px focus ring +
// 1.07x spring scale) when Big Screen mode is active.
func bigScreenFocusAttr(sc studio.Colors, tk ScaleTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	ring := s.Hex("#FFFFFF")
	if !sc.Dark {
		ring = sc.Brand
	}
	return s.Focused(
		s.BorderWidth(tk.FocusRingWidth),
		s.BorderColor(ring),
		s.Scale(tk.FocusScale),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Color: s.RGBA(0, 0, 0, 0.52)}),
	)
}

func (w *WelcomeWindow) scrollFocusedIntoView(el ui.Element) {
	if !w.isBigScreenPeek() || !el.Valid() {
		return
	}
	el.ScrollIntoView(ui.ScrollIntoViewOptions{
		Align:            s.Center,
		Animation:        &shelfScrollAnimation,
		NearestContainer: true,
	})
}

func (w *WelcomeWindow) renderCardContextMenuOverlay(colors func() studio.Colors) {
	ui.Show(func() bool {
		return w.cardMenuOpen != nil && w.cardMenuOpen.Get()
	}, func() {
		ui.Box().
			Label("Card Context Menu Backdrop").
			OnClick(w.CloseCardContextMenu).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(28),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(27, 48),
				ui.Animate(auxSheetTransition),
				s.Enter(s.Opacity(0)),
				s.Exit(s.Opacity(0)),
				s.Background(s.RGBA(8, 10, 14, 0.78)),
			).Children(func() {
			ui.Dynamic(func() {
				target := w.cardMenuTarget.Get()
				ui.Column().
					Label("TV Card Context Menu").
					OnClick(func() {}).
					Style(
						s.Width(clampedModalWidth(460)),
						s.Radius(20),
						s.BorderWidth(1),
						s.Padding(24),
						s.Gap(12),
						ui.Animate(auxSheetTransition),
						s.Enter(s.Opacity(0), s.Scale(0.95)),
						s.Exit(s.Opacity(0), s.Scale(0.95)),
						s.Dynamic(func() s.Attr {
							sc := colors()
							bg := sc.CardBg
							if w.isReducedGlass() && sc.Dark {
								bg = s.RGBA(18, 20, 26, 0.98)
							}
							return s.Of(
								s.Background(bg),
								s.BorderColor(sc.CardBorder),
								s.Shadow(s.BoxShadow{Y: 16, Blur: 42, Color: s.RGBA(0, 0, 0, 0.58)}),
							)
						}),
					).Children(func() {
					ui.Text(target.Title).
						Label("TV Card Context Menu Title").
						Style(
							s.FontSize(22),
							s.FontWeight(s.Bold),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)

					renderRow := func(label, icon string, danger bool, onClick func()) {
						btn := ui.ButtonBase().
							Label(label).
							OnClick(onClick).
							Style(
								s.Width(s.Fill),
								s.MinHeight(BigScreenRowMinHeight),
								s.Padding(0, 18),
								s.Radius(14),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(14),
								s.BorderWidth(1),
								s.Cursor(s.CursorPointer),
								ui.Animate(bigScreenFocusTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									txt := sc.TextPrimary
									bg := sc.HoverBg
									if danger {
										txt = sc.Danger
										bg = sc.Danger.Alpha(0.12)
									}
									return s.Of(
										s.Background(bg),
										s.BorderColor(sc.CardBorder),
										s.TextColor(txt),
										bigScreenFocusAttr(sc, ScaleTokensFor(true, viewportWidth())),
									)
								}),
							)
						btn.Children(func() {
							welcomeLineIcon(icon, 20, 1.9, func(dark bool) s.Color {
								if danger {
									return colors().Danger
								}
								return studio.PrimaryIconColor(dark)
							})
							ui.Text(label).Style(
								s.FontSize(19),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
							)
						})
					}

					if target.MediaID != "" && w.deps.Library != nil {
						watchLabel := welcomeText("Mark Watched", "标记为已看")
						if target.Watched {
							watchLabel = welcomeText("Mark Unwatched", "标记为未看")
						}
						renderRow(watchLabel, "check", false, func() {
							_ = w.deps.Library.MarkWatched(target.MediaID, "", !target.Watched)
							w.Refresh()
							w.CloseCardContextMenu()
						})

						renderRow(welcomeText("Switch Version", "切换版本"), "layers", false, func() {
							w.CloseCardContextMenu()
							w.OpenDetail(target.MediaID)
						})

						renderRow(welcomeText("Fix Match", "修正刮削匹配"), "sparkles", false, func() {
							w.CloseCardContextMenu()
							w.OpenDetail(target.MediaID)
							w.openRematchDialog(w.viewCtxOrBackground(), target.MediaID, target.Title)
						})
					}

					if target.IsContinue && target.ContinueID != "" {
						renderRow(welcomeText("Remove from Continue Watching", "从继续观看移除"), "trash", true, func() {
							if strings.HasPrefix(target.ContinueID, "hist:") {
								if w.deps.History != nil {
									_ = w.deps.History.Remove(strings.TrimPrefix(target.ContinueID, "hist:"))
								}
							} else if w.deps.Library != nil {
								_ = w.deps.Library.RemoveContinue(target.ContinueID)
							}
							w.Refresh()
							w.CloseCardContextMenu()
						})
					}

					renderRow(i18n.T("common.cancel"), "x", false, w.CloseCardContextMenu)
				})
			})
		})
	})
}

func (w *WelcomeWindow) viewCtxOrBackground() context.Context {
	if w.catalogCtx != nil {
		return w.catalogCtx
	}
	return context.Background()
}

func glyphActionLabel(a gamepad.Action) string {
	switch a {
	case gamepad.ActionConfirm:
		return welcomeText("Select", "确认")
	case gamepad.ActionBack:
		return welcomeText("Back", "返回")
	case gamepad.ActionPrevTab:
		return welcomeText("Prev Tab", "上一页")
	case gamepad.ActionNextTab:
		return welcomeText("Next Tab", "下一页")
	case gamepad.ActionMenu:
		return welcomeText("Menu", "菜单")
	default:
		return ""
	}
}

// renderInputGlyphLegendBar renders the unobtrusive bottom input glyph legend bar
// in Big Screen / TV mode driven by gamepad.GlyphHints(device).
func (w *WelcomeWindow) renderInputGlyphLegendBar(colors func() studio.Colors) {
	ui.Show(func() bool {
		return w.isBigScreen() && !w.IsPlayerFullScreen()
	}, func() {
		ui.Row().
			Label("Input Glyph Legend Bar").
			Style(
				s.Position(s.Absolute),
				s.Left(0),
				s.Right(0),
				s.Bottom(0),
				s.ZIndex(11),
				s.Height(BigScreenGlyphBarHeight),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Gap(20),
				s.Dynamic(func() s.Attr {
					tk := w.scaleTokens()
					sc := colors()
					bg := s.RGBA(10, 12, 18, 0.78)
					if w.isReducedGlass() {
						bg = s.RGBA(12, 14, 20, 0.94)
					} else if !sc.Dark {
						bg = s.RGBA(248, 250, 252, 0.90)
					}
					return s.Of(
						s.Padding(0, tk.OverscanPadX, 0, tk.RailWidth+tk.OverscanPadX),
						s.Background(bg),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			ui.Dynamic(func() {
				dev := gamepad.DeviceKeyboard
				if w.inputDevice != nil {
					dev = w.inputDevice.Get()
				}
				hints := gamepad.GlyphHints(dev)
				shownActions := map[gamepad.Action]bool{
					gamepad.ActionConfirm: true,
					gamepad.ActionBack:    true,
					gamepad.ActionPrevTab: true,
					gamepad.ActionNextTab: true,
					gamepad.ActionMenu:    true,
				}
				for _, hint := range hints {
					if !shownActions[hint.Action] {
						continue
					}
					lbl := glyphActionLabel(hint.Action)
					if lbl == "" {
						continue
					}
					ui.Row().
						Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).
						Children(func() {
							ui.Box().
								Label("Glyph Button "+hint.Button).
								Style(
									s.MinWidth(30),
									s.Height(28),
									s.Padding(0, 9),
									s.Radius(8),
									s.BorderWidth(1),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Dynamic(func() s.Attr {
										sc := colors()
										return s.Of(
											s.Background(sc.HoverBg),
											s.BorderColor(sc.CardBorder),
										)
									}),
								).Children(func() {
								ui.Text(hint.Button).Style(
									s.FontSize(15),
									s.FontWeight(s.Bold),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
								)
							})
							ui.Text(lbl).Style(
								s.FontSize(15),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						})
				}
			})
		})
	})
}
