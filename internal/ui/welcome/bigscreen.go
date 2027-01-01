package welcome

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// NavTab identifies a primary navigation route in WelcomeWindow (e.g. NavHome, NavAllMedia, NavSources).
type NavTab = string

// BigScreen 10-foot UI baseline metrics (in DIPs / pt), derived from studio.BigScreenLayoutTokens.
const (
	BigScreenRailWidth      float32 = 120
	BigScreenRailTileSize   float32 = 72
	BigScreenRailIconSize   float32 = 36
	BigScreenRowMinHeight   float32 = 72
	BigScreenOverscanPadX   float32 = 48
	BigScreenTVOverscanPadX float32 = 48
	BigScreenOverscanPadY   float32 = 24
	BigScreenFocusRingWidth float32 = 3
	BigScreenFocusScale     float32 = studio.BigScreenFocusScale
	BigScreenShelfGap       float32 = 24
	BigScreenGlyphBarHeight float32 = 50
)

// Free layout helpers run inside the mounted MyGo context. Key both the TV
// signal and the desktop overrides by the view, so a second window never
// inherits this window's plugin preferences.
type welcomeLayoutContext struct {
	bigScreen *ui.Signal[bool]
	desktop   *ui.Memo[pluginui.Layout]
	style     *ui.Memo[appearance.Style]
}

var (
	welcomeContexts     sync.Map // map[*ui.Context]welcomeLayoutContext
	welcomeContextCount atomic.Int32
)

func (w *WelcomeWindow) bindLayoutContext(c *ui.Context, colors func() studio.Colors) {
	desktop := ui.NewMemo(func() pluginui.Layout {
		if w.isBigScreen() || w.isStudioModeTracked() || w.windowOS() == "ios" || w.windowOS() == "android" {
			return pluginui.Layout{}
		}
		// A plugin cannot displace system navigation or compact touch controls.
		r := c.Reserved().Get()
		if c.Size().Get().Width < CompactBreakpoint || r.VerticalBar != 0 || len(r.Divisions) != 0 || len(r.Occlusions) != 0 {
			return pluginui.Layout{}
		}
		_ = w.pluginRev.Get()
		if tm := w.pluginThemes(); tm != nil {
			return tm.Layout()
		}
		return pluginui.Layout{}
	})
	style := ui.NewMemo(func() appearance.Style {
		a := colors().Appearance
		if w.isBigScreen() {
			return a.ForTV()
		}
		return a
	})
	welcomeContexts.Store(c, welcomeLayoutContext{bigScreen: w.bigScreen, desktop: desktop, style: style})
	welcomeContextCount.Add(1)
	ui.OnCleanup(func() {
		welcomeContexts.Delete(c)
		welcomeContextCount.Add(-1)
	})
}

func currentWelcomeLayout() welcomeLayoutContext {
	if welcomeContextCount.Load() > 0 {
		if c := currentUIContextSafe(); c != nil {
			if v, ok := welcomeContexts.Load(c); ok {
				return v.(welcomeLayoutContext)
			}
		}
	}
	return welcomeLayoutContext{}
}

func desktopPluginLayout() pluginui.Layout {
	if m := currentWelcomeLayout().desktop; m != nil {
		return m.Get()
	}
	return pluginui.Layout{}
}

func currentWelcomeAppearance() appearance.Style {
	if m := currentWelcomeLayout().style; m != nil {
		return m.Get()
	}
	return appearance.Style{}
}

func currentUIContextSafe() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

// isBigScreenActive reactively reports whether TV / Big Screen mode is active
// for the current mounted UI context, falling back to platform state when called
// outside a mounted view.
func isBigScreenActive() bool {
	if sig := currentWelcomeLayout().bigScreen; sig != nil {
		return sig.Get() || platform.IsTVOrBigScreen()
	}
	return platform.IsTVOrBigScreen()
}

func bigScreenOverscanPadX() float32 {
	return studio.BigScreenLayoutTokens(viewportWidth()).Space.PagePadX
}

var bigScreenFocusTransition = studio.BigScreenFocusTransition

// ScaleTokens holds typography, spacing, sizing, and focus tokens for either
// standard desktop/mobile mode or 10-foot TV / Big Screen mode.
// It delegates directly to studio.ResolveLayoutTokens as the single source of truth.
type ScaleTokens struct {
	BigScreen         bool
	HeroTitleFontSize float32
	SectionTitleSize  float32
	CardTitleFontSize float32
	BodyFontSize      float32
	SecondaryFontSize float32
	MinFontSize       float32
	RailWidth         float32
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

// ScaleTokensFor computes the active UI scale tokens for bigScreen mode and viewportW
// by delegating to studio.ResolveLayoutTokens.
func ScaleTokensFor(bigScreen bool, viewportW float32) ScaleTokens {
	tk := studio.ResolveLayoutTokens(bigScreen, viewportW)
	focusScale := float32(1)
	if bigScreen {
		focusScale = BigScreenFocusScale
	}
	return ScaleTokens{
		BigScreen:         tk.BigScreen,
		HeroTitleFontSize: tk.Type.DisplayHero,
		SectionTitleSize:  tk.Type.SectionTitle,
		CardTitleFontSize: tk.Type.CardTitle,
		BodyFontSize:      tk.Type.Body,
		SecondaryFontSize: tk.Type.Meta,
		MinFontSize:       tk.Type.Badge,
		RailWidth:         tk.Rail.Width,
		RailTileSize:      tk.Rail.TileSize,
		RailIconSize:      tk.Rail.IconSize,
		RowMinHeight:      tk.Chrome.RowMinHeight,
		OverscanPadX:      tk.Space.PagePadX,
		OverscanPadY:      tk.Space.OverscanPadY,
		PosterCardWidth:   tk.Card.PosterWidth,
		ShelfGap:          tk.Space.CardGap,
		FocusRingWidth:    tk.Focus.RingWidth,
		FocusScale:        focusScale,
		HideHoverMicro:    tk.BigScreen,
	}
}

// CurrentScaleTokens returns the active ScaleTokens using current platform state and viewport width.
func CurrentScaleTokens() ScaleTokens {
	return ScaleTokensFor(platform.IsTVOrBigScreen(), viewportWidth())
}

// currentLayoutTokens reactively resolves studio.LayoutTokens for the mounted UI context.
func currentLayoutTokens() studio.LayoutTokens {
	return welcomeLayoutTokens(isBigScreenActive())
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

func (w *WelcomeWindow) layoutTokens() studio.LayoutTokens {
	return welcomeLayoutTokens(w.isBigScreen())
}

func welcomeLayoutTokens(big bool) studio.LayoutTokens {
	tk := studio.ResolveLayoutTokens(big, viewportWidth())
	a := currentWelcomeAppearance()
	if a == (appearance.Style{}) {
		return tk
	}
	tk.Rail.IconSize = a.IconSize(tk.Rail.IconSize)
	tk.Rail.Gap = a.Padding("sidebar", tk.Rail.Gap)
	tk.Rail.Radius = a.Radius("sidebar", min(tk.Rail.Radius, tk.Rail.TileSize/2))
	tk.Space.ShelfHeaderGap = a.Spacing(tk.Space.ShelfHeaderGap)
	tk.Space.CardGap = a.Spacing(tk.Space.CardGap)
	tk.Space.GridGap = a.Spacing(tk.Space.GridGap)
	tk.Chrome.UnderlineTabHeight = a.Height(tk.Chrome.UnderlineTabHeight)
	tk.Chrome.UnderlineTabGap = a.Spacing(tk.Chrome.UnderlineTabGap)
	tk.Chrome.TabPillPadX = a.Spacing(tk.Chrome.TabPillPadX)
	return tk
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

// ClearPosterCache resets decoded artwork and retry backoff.
func (w *WelcomeWindow) ClearPosterCache() {
	w.clearPosters(false)
}

// PrunePosterCache releases decoded artwork when the system is low on memory.
func (w *WelcomeWindow) PrunePosterCache() {
	w.clearPosters(true)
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
	actions     *posterActions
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
	if results := w.resultsScope(scope); results != "" && tvSectionFor(key) == tvResults {
		w.focusMemory.Remember(results, key)
	}
}

func (w *WelcomeWindow) focusCard(el ui.Element, target CardContextTarget) {
	previous, _ := w.focusMemory.Restore(target.Scope)
	w.tvCard.Set(target)
	w.rememberFocus(target.Scope, target.FocusKey)
	// Refocusing the same card must not recenter it after its focus lift.
	if previous != target.FocusKey {
		w.scrollFocusedIntoView(el)
	}
}

func (w *WelcomeWindow) clearFocusedCard(focusKey string) {
	if focusKey == "" || w.tvCard.Peek().FocusKey == focusKey {
		w.tvCard.Set(CardContextTarget{})
	}
}

func (w *WelcomeWindow) activeFocusedCard() (CardContextTarget, bool) {
	card := w.tvCard.Peek()
	return card, card.FocusKey != "" && card.Scope == w.currentFocusScope()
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
	if host, ok := w.settingsHost().(interface{ IsPluginDialogOpen() bool }); ok && host.IsPluginDialogOpen() {
		return true
	}
	return (w.tvKeyboard != nil && w.tvKeyboard.Peek() != nil) || w.activeTVMenu() != nil || w.HasCardContextMenu() ||
		w.HasAuxSheet() ||
		(w.homeAgent.open != nil && w.homeAgent.open.Peek()) ||
		(w.sourceSetup.open != nil && w.sourceSetup.open.Peek()) ||
		(w.openURLModalOpen != nil && w.openURLModalOpen.Peek()) ||
		(w.sourceModalOpen != nil && w.sourceModalOpen.Peek()) ||
		(w.deleteSourceOpen != nil && w.deleteSourceOpen.Peek()) ||
		(w.reviewOpen != nil && w.reviewOpen.Peek()) ||
		(w.gallery.open != nil && w.gallery.open.Peek()) ||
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
	NavMe,
	NavSettings,
}

func (w *WelcomeWindow) cyclePrimaryTab(delta int) bool {
	onRail := w.tvRail.Peek() != ""
	cur := w.activeRailID()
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
	if onRail {
		return w.focusRail()
	}
	w.restoreRememberedFocus()
	return true
}

func (w *WelcomeWindow) mediaCardContextTarget(card MediaCard, scope, key string) CardContextTarget {
	hasVersions := false
	actions := &posterActions{targets: card.ExternalTargets}
	if card.ID != "" && w.deps.Library != nil {
		if det, ok := w.deps.Library.GetDetail(card.ID); ok && det != nil {
			hasVersions = len(det.Versions) > 1
			actions.includeDetail(det)
		}
	}
	if len(actions.targets) == 0 {
		actions = nil
	}
	return CardContextTarget{
		actions:     actions,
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
//   - ActionPrevTab / ActionNextTab: switches local tabs, or pages from the sidebar
//   - ActionBack: closes card menu / aux sheet / LAN modal / detail / overlays
//   - ActionConfirm (LongPress): opens inline TV card context menu in browse mode
//   - ActionMenu: opens the current item's actions, or Settings on the sidebar
func (w *WelcomeWindow) HandleGamepadAction(ev gamepad.Event) bool {
	if ev.Pressed {
		w.SetInputDevice(ev.Device)
	}
	return w.dispatchTVInput(ev, false)
}

func (w *WelcomeWindow) handleTVShortcut(ev gamepad.Event) bool {
	if id := w.detailID.Peek(); id != "" && !w.hasBlockingOverlayPeek() && w.isBigScreenPeek() {
		switch ev.Action {
		case gamepad.ActionMenu:
			return w.activateTVControl("more")
		case gamepad.ActionSubtitle:
			return w.activateTVControl("favorite")
		}
	}

	switch ev.Action {
	case gamepad.ActionBack:
		return w.NavigateBack()

	case gamepad.ActionPrevTab:
		return w.cycleTVTab(-1)
	case gamepad.ActionNextTab:
		return w.cycleTVTab(1)

	case gamepad.ActionAudio:
		if !w.hasBlockingOverlayPeek() && w.detailID.Peek() == "" {
			if w.CurrentNav() == NavSources {
				return w.focusTVControl("header:search")
			}
			w.OpenLibrarySearch()
			return true
		}
		return false
	case gamepad.ActionConfirm, gamepad.ActionSubtitle:
		if ev.Action == gamepad.ActionConfirm && !ev.LongPress {
			return false
		}
		if w.hasBlockingOverlayPeek() || (w.detailID != nil && w.detailID.Peek() != "") {
			return false
		}
		if w.openTVRowActions() {
			return true
		}
		if target, ok := w.activeFocusedCard(); ok {
			w.OpenCardContextMenu(target)
			return true
		}
		return false

	case gamepad.ActionMenu:
		if w.HasCardContextMenu() {
			w.CloseCardContextMenu()
			return true
		}
		if w.hasBlockingOverlayPeek() || w.detailID.Peek() != "" {
			return false
		}
		if w.openTVRowActions() {
			return true
		}
		if target, ok := w.activeFocusedCard(); ok {
			w.OpenCardContextMenu(target)
			return true
		}
		if w.CurrentNav() == NavSources || strings.HasPrefix(w.CurrentNav(), NavSourcePrefix) {
			return false
		}
		if w.CurrentNav() == NavSettings {
			w.SelectNav(NavHome)
			return true
		}
		w.OpenSettings("")
		w.restoreRememberedFocus()
		return true
	}

	return false
}

func bigScreenFocusRingColor(sc studio.Colors) s.Color {
	return studio.BigScreenFocusRingColor(sc)
}

func bigScreenFocusShadowAttr(sc studio.Colors) s.Attr {
	return studio.BigScreenFocusShadow(sc, studio.BigScreenLayoutTokens(0))
}

// bigScreenFocusAttr uses the shared TV ring and shadow.
func bigScreenFocusAttr(sc studio.Colors, tk ScaleTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	return studio.BigScreenFocusCardAttr(sc, studio.BigScreenLayoutTokens(0))
}

func bigScreenFocusCardActiveAttrs(sc studio.Colors, tk studio.LayoutTokens) s.Attr {
	return studio.BigScreenFocusCardActiveAttrs(sc, tk)
}

func bigScreenFocusPillAttr(sc studio.Colors, tk studio.LayoutTokens) s.Attr {
	return studio.BigScreenFocusPillAttr(sc, tk)
}

func bigScreenFocusPrimaryCTAAttr(sc studio.Colors, tk studio.LayoutTokens) s.Attr {
	return studio.BigScreenFocusPrimaryCTAAttr(sc, tk)
}

func (w *WelcomeWindow) scrollFocusedIntoView(el ui.Element) {
	if !w.isBigScreenPeek() || !el.Valid() {
		return
	}
	// A focus restore must not center an already visible card a second time.
	// Its focus lift changes the visual bounds even when the scroll is correct.
	if visible, full := el.Shown(), el.Bounds(); !visible.Empty() && visible.W+1 >= full.W && visible.H+1 >= full.H {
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
				s.Dynamic(func() s.Attr {
					opacity := float32(0.46)
					if w.isReducedGlass() {
						opacity = 0.78
					}
					return s.Background(s.RGBA(8, 10, 14, opacity))
				}),
			).Children(func() {
			ui.Dynamic(func() {
				target := w.cardMenuTarget.Get()
				ui.Column().
					Label("TV Card Context Menu").
					OnClick(func() {}).
					MaterialFunc(func() ui.Material {
						if w.isReducedGlass() {
							return nil
						}
						sc := colors()
						return theme.PopupGlassMaterial(sc.CardBg.Alpha(0.62))
					}).
					Style(
						s.Width(clampedModalWidth(560)),
						s.MaxHeight(s.Fill), s.Overflow(s.Scroll),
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
							border := s.Transparent
							if w.isReducedGlass() {
								border = sc.CardBorder
							}
							return s.Of(
								s.Background(bg),
								s.BorderColor(border),
								s.Shadow(s.BoxShadow{Y: 16, Blur: 42, Color: s.RGBA(0, 0, 0, 0.58)}),
							)
						}),
					).Children(func() {
					ui.Text(target.Title).
						Label("TV Card Context Menu Title").
						Style(
							s.FontWeight(s.Bold),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr {
								tk := w.layoutTokens()
								return s.Of(s.FontSize(tk.Type.SectionTitle), s.TextColor(colors().TextPrimary))
							}),
						)

					firstRow := true
					renderRow := func(label, icon string, danger bool, onClick func()) {
						btn := ui.ButtonBase().
							FocusRing(false).
							Label(label).
							OnClick(onClick).
							Style(
								s.Width(s.Fill),
								s.Padding(0, 20),
								s.Radius(14),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(14),
								s.BorderWidth(1),
								s.Cursor(s.CursorPointer),
								ui.Animate(bigScreenFocusTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									tk := studio.BigScreenLayoutTokens(viewportWidth())
									txt := sc.TextPrimary
									bg := sc.HoverBg
									if danger {
										txt = sc.Danger
										bg = sc.Danger.Alpha(0.12)
									}
									return s.Of(
										s.MinHeight(tk.Chrome.RowMinHeight),
										s.Background(bg),
										s.BorderColor(sc.CardBorder),
										s.TextColor(txt),
										bigScreenFocusPillAttr(sc, tk),
									)
								}),
							)
						w.registerFocusElement(cardMenuScope, label, btn, firstRow, onClick)
						firstRow = false
						btn.Children(func() {
							welcomeLineIcon(icon, 28, 1.9, func(dark bool) s.Color {
								if danger {
									return colors().Danger
								}
								return studio.PrimaryIconColor(dark)
							})
							ui.Text(label).Style(
								s.FontSize(studio.BigScreenLayoutTokens(0).Type.Control),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
							)
						})
					}

					if actions := target.actions; actions != nil {
						for _, ref := range actions.targets {
							renderRow(externalLabel(ref), "external", false, func() {
								w.CloseCardContextMenu()
								w.openExternalCatalog(ref)
							})
						}
						if actions.internal != "" {
							renderRow(i18n.T("welcome.spotlight.playNow"), "play", false, func() {
								w.CloseCardContextMenu()
								w.playURL(actions.internal)
							})
						}
					}
					if target.MediaID != "" && w.deps.Library != nil {
						watchLabel := i18n.T("welcome.detail.markWatched")
						if target.Watched {
							watchLabel = i18n.T("welcome.detail.markUnwatched")
						}
						renderRow(watchLabel, "check", false, func() {
							_ = w.deps.Library.MarkWatched(target.MediaID, "", !target.Watched)
							w.Refresh()
							w.CloseCardContextMenu()
						})

						favLabel := i18n.T("welcome.detail.favorite")
						if det, ok := w.deps.Library.GetDetail(target.MediaID); ok && det != nil && det.Favorite {
							favLabel = i18n.T("welcome.detail.favorited")
						}
						renderRow(favLabel, "star", false, func() {
							_, _ = w.deps.Library.ToggleFavorite(target.MediaID)
							w.Refresh()
							w.CloseCardContextMenu()
						})
						if target.HasVersions {
							renderRow(i18n.T("welcome.detail.switchVersion"), "layers", false, func() {
								w.CloseCardContextMenu()
								w.OpenDetail(target.MediaID)
							})
						}

						renderRow(i18n.T("welcome.detail.fixMatch"), "sparkles", false, func() {
							w.CloseCardContextMenu()
							w.OpenDetail(target.MediaID)
							w.openRematchDialog(w.viewCtxOrBackground(), target.MediaID, target.Title)
						})
					}

					if target.IsContinue && target.ContinueID != "" {
						renderRow(i18n.T("welcome.continue.remove"), "trash", true, func() {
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

func (w *WelcomeWindow) renderInputGlyphLegendBar(colors func() studio.Colors) {
	ui.Show(func() bool {
		return w.isBigScreen() && w.tvKeyboard.Get() == nil && !(w.playerOpen.Get() && !w.playerMinimized.Get()) && !(w.homeAgent.open != nil && w.homeAgent.open.Get()) && !w.cardMenuOpen.Get() && !w.auxSheetOpen.Get() && !w.sourceModalOpen.Get() && !w.openURLModalOpen.Get() && !w.reviewOpen.Get() && !w.gallery.open.Get() && !w.rematchOpen.Get() && !w.deleteSourceOpen.Get() && !w.sourceSetup.open.Get()
	}, func() {
		gp := studio.BigScreenLayoutTokens(0).GlyphPill
		swapped := studio.TVButtonSwap(w.deps.Config)
		ui.Row().Label("Input Glyph Legend Bar").IgnoreInput(true).MaterialFunc(func() ui.Material {
			if w.isReducedGlass() {
				return nil
			}
			tint := s.RGBA(14, 15, 20, 0.76)
			if !colors().Dark {
				tint = s.RGBA(250, 251, 254, 0.84)
			}
			return glass.Glass{
				Interactive: true,
				Native:      true,
				Style:       glass.Regular,
				Tint:        tint,
				Clarity:     0.10,
			}
		}).Style(
			s.Position(s.Absolute), s.Right(gp.Right), s.Bottom(gp.Bottom), s.ZIndex(11),
			s.Height(gp.Height), s.Padding(0, gp.PadX), s.Radius(gp.Height/2), s.Align(s.Center), s.Gap(studio.TVPromptItemGap),
			ui.Animate(studio.BigScreenOverlayTransition),
			s.Enter(s.Opacity(0), s.Y(10)),
			s.Exit(s.Opacity(0), s.Y(10)),
			s.Dynamic(func() s.Attr {
				dark := colors().Dark
				drop := s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.44)}
				if !dark {
					drop = s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(15, 23, 42, 0.12)}
				}
				if w.isReducedGlass() {
					bg := s.RGBA(16, 17, 22, 0.92)
					rim := s.BoxShadow{Spread: 1, Color: s.RGBA(255, 255, 255, 0.12), Inset: true}
					if !dark {
						bg = s.RGBA(248, 249, 252, 0.95)
						rim = s.BoxShadow{Spread: 1, Color: s.RGBA(15, 23, 42, 0.10), Inset: true}
					}
					return s.Of(s.Background(bg), s.Shadow(drop, rim))
				}
				return s.Shadow(drop)
			}),
		).Children(func() {
			ui.Dynamic(func() {
				dark := colors().Dark
				dev := w.inputDevice.Get()
				detail := w.detailID.Get() != ""
				rail := w.tvRail.Get()
				card := w.tvCard.Get()
				nav := w.selectedNav.Get()
				inBrowser := strings.HasPrefix(nav, NavSourcePrefix)
				sourceKey := ""
				if nav == NavSources && rail == "" && !detail {
					sourceKey = w.tvFocused(sourcesTVScope).key
				}
				sourceRow := strings.HasPrefix(sourceKey, "source:")
				confirm, back := i18n.T("tv.select"), i18n.T("common.back")
				open := w.tvPopup.Get()
				if open != nil && open.Get() {
					studio.RenderTVPromptsOn(dark, dev, swapped(), viewportWidth()-w.layoutTokens().Rail.Width-gp.Right-2*gp.PadX-24,
						studio.TVPrompt{Action: gamepad.ActionConfirm, Label: confirm},
						studio.TVPrompt{Action: gamepad.ActionBack, Label: back})
					return
				}
				if rail != "" {
					confirm = i18n.T("tv.open")
				} else if !detail {
					switch {
					case inBrowser, sourceKey == "header:search" && w.sourcesSearchQuery.Get() == "", strings.HasPrefix(sourceKey, "more:source:"):
						back = i18n.T("common.back")
					case nav == NavSources && w.sourcesSearchQuery.Get() != "":
						back = i18n.T("welcome.clearSearch")
					case w.tvFiltersOpen.Get():
						back = i18n.T("tv.closeFilters")
					case strings.TrimSpace(w.searchQuery.Get()) != "":
						back = i18n.T("welcome.clearSearch")
					default:
						back = i18n.T("tv.sidebar")
					}
					if sourceRow {
						confirm = i18n.T("tv.open")
					} else if strings.HasPrefix(sourceKey, "more:source:") {
						confirm = i18n.T("tv.more")
					} else if card.IsContinue {
						confirm = i18n.T("common.play")
					} else if card.MediaID != "" {
						confirm = i18n.T("tv.details")
					}
				}
				items := []studio.TVPrompt{{Action: gamepad.ActionConfirm, Label: confirm}, {Action: gamepad.ActionBack, Label: back}}
				if detail {
					if dev.IsController() {
						items = append(items, studio.TVPrompt{Action: gamepad.ActionSubtitle, Label: i18n.T("welcome.detail.favorite")})
					} else if dev == gamepad.DeviceKeyboard {
						items = append(items, studio.TVPrompt{Key: "F", Label: i18n.T("welcome.detail.favorite")})
					}
				}
				if !detail {
					if rail == "" && (card.FocusKey != "" || sourceRow || inBrowser) {
						prompt := studio.TVPrompt{Action: gamepad.ActionSubtitle, Label: i18n.T("tv.more")}
						if dev == gamepad.DeviceRemote {
							prompt = studio.TVPrompt{Action: gamepad.ActionConfirm, Label: i18n.T("tv.hold") + " · " + i18n.T("tv.more")}
						}
						if dev == gamepad.DeviceKeyboard {
							prompt.Action = gamepad.ActionMenu
						}
						items = append(items, prompt)
					}
					if dev != gamepad.DeviceRemote {
						label := i18n.T("tv.pages")
						if rail == "" && (nav == NavAllMedia || nav == NavMe) {
							label = i18n.T("tv.tabs")
						}
						items = append(items, studio.TVPrompt{Action: gamepad.ActionPrevTab, Pair: gamepad.ActionNextTab, Label: label})
					}
					if dev.IsController() && !inBrowser && (nav != NavSources || len(w.sources()) > 0) {
						items = append(items, studio.TVPrompt{Action: gamepad.ActionAudio, Label: i18n.T("tv.search")})
					} else if dev == gamepad.DeviceKeyboard {
						items = append(items, studio.TVPrompt{Key: studio.FormatShortcut(true, false, "K"), Label: i18n.T("tv.search")})
					}
				}
				reserved := w.layoutTokens().Rail.Width
				if rail != "" {
					reserved = tvDrawerWidth
				}
				studio.RenderTVPromptsOn(dark, dev, swapped(), viewportWidth()-reserved-gp.Right-2*gp.PadX-24, items...)
			})
		})
	})
}
