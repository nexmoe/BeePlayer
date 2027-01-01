package components

import (
	"runtime"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	quickSettingsPopoverWidth = float32(272)
	quickSettingsSlideOffset  = float32(24)
	quickSettingsRowPadX      = float32(10)
	quickSettingsIconSlot     = float32(16)
	quickSettingsRowGap       = float32(9)
)

// QuickSettingsPage identifies the active drill-down level inside QuickSettingsPopover.
type QuickSettingsPage uint8

const (
	QuickSettingsPageRoot QuickSettingsPage = iota
	QuickSettingsPagePrimarySub
	QuickSettingsPageSecondarySub
	QuickSettingsPageAudio
	QuickSettingsPagePlugin
)

var (
	quickSettingsEase = ui.CubicBezier(0.22, 1, 0.36, 1)

	quickSettingsRowTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 115 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}
	quickSettingsSwitchTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}
	quickSettingsStageHeightTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: quickSettingsEase},
		Height:    true,
	}
	quickSettingsPageTransition = &ui.Transition{
		Animation:    ui.Animation{Duration: 210 * time.Millisecond, Ease: quickSettingsEase},
		ExitDuration: 160 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Opacity:      true,
		Pose:         true,
	}
)

func quickSettingsPageDepth(page QuickSettingsPage) int {
	switch page {
	case QuickSettingsPagePrimarySub, QuickSettingsPageSecondarySub, QuickSettingsPageAudio, QuickSettingsPagePlugin:
		return 1
	default:
		return 0
	}
}

func quickSettingsNavDirection(from, to QuickSettingsPage) float32 {
	if from == to {
		return 0
	}
	fromDepth, toDepth := quickSettingsPageDepth(from), quickSettingsPageDepth(to)
	if toDepth > fromDepth {
		return 1
	}
	if toDepth < fromDepth {
		return -1
	}
	if to > from {
		return 1
	}
	return -1
}

// QuickSettingsPopoverProps configures the compact frosted macOS Quick Settings Popover
// anchored above the bottom control bar's Settings gear button, including cascading
// Primary and Secondary Subtitle submenus.
type QuickSettingsPopoverProps struct {
	TVButton       func(btn ui.Element, action func(), selected bool)
	Page           *ui.Signal[QuickSettingsPage]
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	OnHover        func(bool)
	MaxWidth       func() float32
	MaxHeight      func() float32
	Embedded       bool // hosted inside an existing mobile right-side glass drawer (skip outer surface)
	Touch          bool // use touch-friendly row heights and hide desktop keyboard shortcuts

	AudioSummary        func() string
	SubSummary          func() string // legacy alias for PrimarySubSummary
	PrimarySubSummary   func() string
	SecondarySubSummary func() string
	LoopFile            func() bool
	HWDecEnabled        func() bool
	VideoFill           func() bool
	ShortcutLabel       string // e.g. "⌘," on macOS or "Ctrl+," elsewhere

	// Live subtitle track lists & active selection state for cascading submenus.
	SubTracks        func() []model.Track
	SecondSubTracks  func() []model.Track
	SID              func() int
	SecondSID        func() int
	SubVisible       func() bool
	SecondSubVisible func() bool

	// Live audio track list & active selection state for cascading Audio Track submenu.
	AudioTracks         func() []model.Track
	ActiveAudioID       func() int
	OnSelectAudio       func(trackID int) // 0 disables audio
	OnLoadExternalAudio func()

	OnOpenVideo          func()
	OnOpenAudio          func()
	OnToggleLoop         func()
	OnToggleHWDec        func()
	OnToggleVideoFill    func()
	OnOpenPreference     func()
	OnSelectPrimarySub   func(trackID int) // 0 disables primary subtitle
	OnSelectSecondarySub func(trackID int) // 0 disables secondary subtitle
	OnLoadExternalSub    func()
	OnSearchOnlineSub    func()
	HasOnlineSubResults  func() bool

	// Optional PluginUI slot integration for main.osc.quickSettings rows & drill-down subpages.
	PluginRegistry *pluginui.SlotRegistry
	SDUIStore      *pluginui.SDUISurfaceStore
	OnPluginAction func(pluginui.ActionEvent)
	PluginSubpage  *ui.Signal[string]
	PluginRevision func() uint64
	EvalContext    func() map[string]any
}

type quickTrackItem struct {
	ID    int
	Label string
	Badge string
}

type quickMenuAction struct {
	icon         string
	title        string
	dynamicTitle func() string
	onClick      func()
}

func buildQuickTrackItems(tracks []model.Track) []quickTrackItem {
	if len(tracks) == 0 {
		return nil
	}
	items := make([]quickTrackItem, len(tracks))
	for i, tr := range tracks {
		items[i] = quickTrackItem{
			ID:    tr.ID,
			Label: formatQuickTrackTitle(tr),
			Badge: formatQuickTrackBadge(tr),
		}
	}
	return items
}

func quickTrackLangName(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if i := strings.IndexAny(code, "-_"); i >= 0 {
		code = code[:i]
	}
	switch code {
	case "en", "eng":
		return i18n.T("player.trackLang.en")
	case "ja", "jpn":
		return i18n.T("player.trackLang.ja")
	case "zh", "zho", "chi":
		return i18n.T("player.trackLang.zh")
	case "ko", "kor":
		return i18n.T("player.trackLang.ko")
	case "fr", "fra", "fre":
		return i18n.T("player.trackLang.fr")
	case "de", "deu", "ger":
		return i18n.T("player.trackLang.de")
	case "es", "spa":
		return i18n.T("player.trackLang.es")
	case "it", "ita":
		return i18n.T("player.trackLang.it")
	case "pt", "por":
		return i18n.T("player.trackLang.pt")
	case "ru", "rus":
		return i18n.T("player.trackLang.ru")
	case "ar", "ara":
		return i18n.T("player.trackLang.ar")
	case "hi", "hin":
		return i18n.T("player.trackLang.hi")
	case "th", "tha":
		return i18n.T("player.trackLang.th")
	case "vi", "vie":
		return i18n.T("player.trackLang.vi")
	default:
		return ""
	}
}

// FormatQuickTrackTitle formats a concise human-readable track title for menus and sheets.
func FormatQuickTrackTitle(tr model.Track) string {
	return formatQuickTrackTitle(tr)
}

// FormatQuickTrackBadge formats the uppercase language badge for a track when distinct from its title.
func FormatQuickTrackBadge(tr model.Track) string {
	return formatQuickTrackBadge(tr)
}

func formatQuickTrackTitle(tr model.Track) string {
	if title := strings.TrimSpace(tr.Title); title != "" {
		return title
	}
	if lang := strings.TrimSpace(tr.Lang); lang != "" {
		if name := quickTrackLangName(lang); name != "" {
			return name
		}
		return strings.ToUpper(lang)
	}
	return i18n.Tf("player.trackNumber", map[string]any{"id": tr.ID})
}

func formatQuickTrackBadge(tr model.Track) string {
	title := strings.TrimSpace(tr.Title)
	lang := strings.TrimSpace(tr.Lang)
	if lang == "" {
		return ""
	}
	if title == "" && quickTrackLangName(lang) == "" {
		return ""
	}
	return strings.ToUpper(lang)
}

// QuickSettingsPopoverContent populates a ui.PopoverBase panel with BeePlayer's
// cascading frosted macOS Quick Settings menu (Root + Primary/Secondary Subtitle submenus).
func QuickSettingsPopoverContent(panel ui.Element, props QuickSettingsPopoverProps) {
	if !props.Embedded {
		StyleCinemaPopoverSurface(panel, CinemaPopoverRadius, props.UseLiquidGlass)
	}

	if props.OnHover != nil {
		panel.OnHover(props.OnHover)
	}

	pageSig := props.Page
	if pageSig == nil {
		pageSig = ui.NewSignal(QuickSettingsPageRoot)
	}
	pluginSubpageSig := props.PluginSubpage
	if pluginSubpageSig == nil {
		pluginSubpageSig = ui.NewSignal("")
	}
	initPluginRev := uint64(0)
	if props.PluginRegistry != nil {
		initPluginRev = props.PluginRegistry.Revision()
	}
	localPluginRev := ui.NewSignal(initPluginRev)
	if props.PluginRegistry != nil {
		ctx := ui.Current()
		unsub := props.PluginRegistry.Subscribe(func() {
			rev := props.PluginRegistry.Revision()
			if ctx != nil {
				ctx.Post(func() { localPluginRev.Set(rev) })
			} else {
				localPluginRev.Set(rev)
			}
		})
		ui.OnCleanup(unsub)
	}
	resolvePluginQuickSettings := func() []pluginui.ResolvedItem {
		if props.PluginRegistry == nil {
			return nil
		}
		_ = localPluginRev.Get()
		if props.PluginRevision != nil {
			_ = props.PluginRevision()
		}
		var evalCtx map[string]any
		if props.EvalContext != nil {
			evalCtx = props.EvalContext()
		}
		resolved := props.PluginRegistry.ResolveSlot(pluginui.SlotMainOSCQuickSettings, nil, evalCtx)
		out := make([]pluginui.ResolvedItem, 0, len(resolved.Items))
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				out = append(out, it)
			}
		}
		return out
	}
	pluginRenderCtx := func() pluginui.RenderContext {
		return pluginui.RenderContext{
			VisualStyle:   pluginui.SurfaceStyleCinema,
			CinemaPalette: props.Palette,
			OnAction:      props.OnPluginAction,
		}
	}

	resolveAccent := func() s.Color {
		if props.Palette != nil {
			return props.Palette().Accent
		}
		return theme.Dark.Accent
	}

	primarySummaryFn := props.PrimarySubSummary
	if primarySummaryFn == nil {
		primarySummaryFn = props.SubSummary
	}

	// Memoize every snapshot-derived scalar so 10Hz Position ticks during playback
	// never invalidate or rebuild any popover subtree or row style.
	primarySummary := ui.NewMemo(func() string {
		if primarySummaryFn != nil {
			return primarySummaryFn()
		}
		return ""
	})
	secondarySummary := ui.NewMemo(func() string {
		if props.SecondarySubSummary != nil {
			return props.SecondarySubSummary()
		}
		return ""
	})
	audioSummary := ui.NewMemo(func() string {
		if props.AudioSummary != nil {
			return props.AudioSummary()
		}
		return ""
	})
	loopFile := ui.NewMemo(func() bool {
		if props.LoopFile != nil {
			return props.LoopFile()
		}
		return false
	})
	hwdecEnabled := ui.NewMemo(func() bool {
		if props.HWDecEnabled != nil {
			return props.HWDecEnabled()
		}
		return false
	})
	videoFillEnabled := ui.NewMemo(func() bool {
		if props.VideoFill != nil {
			return props.VideoFill()
		}
		return false
	})

	rowH := float32(34)
	subRowH := float32(32)
	rowFontSize := float32(12.5)
	headerFontSize := float32(13)
	detailFontSize := float32(11.5)
	rowPadX := quickSettingsRowPadX
	if props.Touch {
		rowH = 44
		subRowH = 44
		rowFontSize = 14
		headerFontSize = 14.5
		detailFontSize = 12.5
		rowPadX = 12
	}

	if props.TVButton != nil {
		rowH, subRowH = 52, 52
		rowFontSize, headerFontSize, detailFontSize = 20, 21, 17
		rowPadX = 16
	}
	rowButton := func(action func(), selected bool) ui.Element {
		btn := ui.ButtonBase().OnClick(action)
		if props.TVButton != nil {
			props.TVButton(btn, action, selected)
			btn.FocusRing(false).Style(s.Focused(s.Background(s.RGBA(255, 255, 255, .22)), s.BorderWidth(3), s.BorderColor(s.Hex("#FFFFFF"))))
		}
		return btn
	}
	resolvedListMaxH := func(fallback float32) float32 {
		if props.MaxHeight != nil {
			if mh := props.MaxHeight(); mh > 120 {
				return max(float32(120), mh-110)
			}
		}
		return fallback
	}

	iconSlot := func(child func()) {
		ui.Box().Style(s.Of(
			s.Width(quickSettingsIconSlot),
			s.Height(quickSettingsIconSlot),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
		)).Children(child)
	}

	resolvedPanelW := func() float32 {
		w := quickSettingsPopoverWidth
		if props.TVButton != nil {
			w = 460
		}
		if props.MaxWidth != nil {
			if mw := props.MaxWidth(); mw > 0 && mw < w {
				w = mw
			}
		}
		return w
	}

	var returningFrom QuickSettingsPage
	navRow := func(target QuickSettingsPage, iconName, title string, detailFn func() string, onClick func()) {
		rowButton(onClick, target != QuickSettingsPageRoot && returningFrom == target).
			Label(title).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(rowH),
				s.Padding(0, rowPadX),
				s.Radius(8),
				s.Gap(quickSettingsRowGap),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			Children(func() {
				iconSlot(func() {
					ui.Icon(theme.Icon(iconName)).Style(s.Of(
						s.Width(15),
						s.Height(15),
						s.NoShrink(true),
						s.TextColor(s.RGBA(255, 255, 255, 0.84)),
					))
				})
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(rowFontSize),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					s.SingleLine(true),
					s.Ellipsis("…"),
				))
				if detailFn != nil {
					ui.Text(detailFn).Style(s.Dynamic(func() s.Attr {
						detailMaxW := float32(84)
						if pw := resolvedPanelW(); pw < 260 {
							detailMaxW = max(float32(48), pw*0.28)
						}
						return s.Of(
							s.MaxWidth(detailMaxW),
							s.FontSize(detailFontSize),
							s.TextColor(s.RGBA(255, 255, 255, 0.56)),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.End),
						)
					}))
				}
				ui.Icon(theme.Icon("chevron-right")).Style(s.Of(
					s.Width(12),
					s.Height(12),
					s.NoShrink(true),
					s.TextColor(s.RGBA(255, 255, 255, 0.48)),
				))
			})
	}

	actionRowText := func(iconName string, title func() string, onClick func()) {
		rowButton(onClick, false).
			Label(title).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(subRowH),
				s.Padding(0, rowPadX),
				s.Radius(8),
				s.Gap(quickSettingsRowGap),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			Children(func() {
				iconSlot(func() {
					ui.Icon(theme.Icon(iconName)).Style(s.Of(
						s.Width(15),
						s.Height(15),
						s.NoShrink(true),
						s.TextColor(s.RGBA(255, 255, 255, 0.78)),
					))
				})
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(rowFontSize),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.92)),
					s.SingleLine(true),
				))
			})
	}
	actionRow := func(iconName, title string, onClick func()) {
		actionRowText(iconName, func() string { return title }, onClick)
	}

	toggleRow := func(iconName, title string, activeFn func() bool, onToggle func()) {
		rowButton(onToggle, false).
			Label(title).
			Role(ui.RoleSwitch).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(rowH),
				s.Padding(0, rowPadX),
				s.Radius(8),
				s.Gap(quickSettingsRowGap),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			Children(func() {
				iconSlot(func() {
					ui.Icon(theme.Icon(iconName)).Style(s.Of(
						s.Width(15),
						s.Height(15),
						s.NoShrink(true),
						s.TextColor(s.RGBA(255, 255, 255, 0.84)),
					))
				})
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(rowFontSize),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					s.SingleLine(true),
				))

				// Compact macOS capsule switch (32x18)
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Relative),
						s.Width(32),
						s.Height(18),
						s.Radius(9),
						s.NoShrink(true),
						ui.Animate(quickSettingsSwitchTransition),
						s.Dynamic(func() s.Attr {
							if activeFn != nil && activeFn() {
								return s.Background(resolveAccent())
							}
							return s.Background(s.RGBA(255, 255, 255, 0.22))
						}),
					).
					Children(func() {
						ui.Box().
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Top(2),
								s.Left(2),
								s.Width(14),
								s.Height(14),
								s.Radius(7),
								s.Background(s.RGB(255, 255, 255)),
								s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.32)}),
								ui.Animate(quickSettingsSwitchTransition),
								s.Dynamic(func() s.Attr {
									if activeFn != nil && activeFn() {
										return s.X(14)
									}
									return s.X(0)
								}),
							)
					})
			})
	}

	divider := func() {
		ui.Box().Style(s.Of(
			s.Width(s.Fill),
			s.Height(1),
			s.Margin(5, 8),
			s.Background(s.RGBA(255, 255, 255, 0.10)),
		))
	}

	submenuHeader := func(title string) {
		rowButton(func() { pageSig.Set(QuickSettingsPageRoot) }, false).
			Label(i18n.T("common.back")).
			Tooltip(i18n.T("osc.quick.backTooltip")).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(rowH),
				s.Padding(0, rowPadX),
				s.Radius(8),
				s.Gap(quickSettingsRowGap),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			Children(func() {
				iconSlot(func() {
					ui.Icon(theme.Icon("chevron-left")).Style(s.Of(
						s.Width(14),
						s.Height(14),
						s.NoShrink(true),
						s.TextColor(s.RGBA(255, 255, 255, 0.80)),
					))
				})
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(headerFontSize),
					s.FontWeight(s.Semibold),
					s.TextColor(s.RGBA(255, 255, 255, 0.96)),
					s.SingleLine(true),
				))
			})
	}

	renderSubtitleTrackRow := func(label, badge string, isActive func() bool, onClick func()) {
		rowButton(onClick, props.TVButton != nil && ui.Untrack(isActive)).
			Label(label).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(subRowH),
				s.Padding(0, rowPadX),
				s.Radius(8),
				s.Gap(quickSettingsRowGap),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			Children(func() {
				iconSlot(func() {
					ui.Icon(theme.Icon("check")).Style(
						s.Width(14),
						s.Height(14),
						s.Dynamic(func() s.Attr {
							if isActive() {
								return s.Of(s.Opacity(1), s.TextColor(resolveAccent()))
							}
							return s.Of(s.Opacity(0), s.TextColor(s.Transparent))
						}),
					)
				})
				ui.Text(label).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(rowFontSize),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						if isActive() {
							return s.Of(s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)))
						}
						return s.Of(s.FontWeight(s.Regular), s.TextColor(s.RGBA(255, 255, 255, 0.88)))
					}),
				))
				if badge != "" {
					ui.Box().Style(s.Of(
						s.Padding(1, 5),
						s.Radius(4),
						s.Background(s.RGBA(255, 255, 255, 0.12)),
						s.NoShrink(true),
					)).Children(func() {
						ui.Text(badge).Style(s.Of(
							s.FontSize(10.5),
							s.FontWeight(s.Medium),
							s.TextColor(s.RGBA(255, 255, 255, 0.70)),
						))
					})
				}
			})
	}

	pageStyle := func(enterDir float32) s.Attr {
		base := s.Of(
			s.Width(s.Fill),
			s.Gap(2),
			s.Align(s.Stretch),
			ui.Animate(quickSettingsPageTransition),
			s.Exit(s.Opacity(0), s.X(-quickSettingsSlideOffset)),
		)
		if enterDir != 0 {
			return s.Of(base, s.Enter(s.Opacity(0), s.X(quickSettingsSlideOffset*enterDir)))
		}
		return base
	}

	renderTrackSubmenu := func(titleKey string, enterDir float32, tracksFn func() []model.Track, activeIDFn func() int, visibleFn func() bool, onSelect func(int), actions []quickMenuAction) {
		title := i18n.T(titleKey)
		// Decouple structural track list from high-frequency playback snapshot updates
		// (Position, Duration, CacheUsed) and from active-track selection changes so
		// row buttons stay mounted continuously across playback ticks and clicks.
		trackItems := ui.NewMemoFunc(func() []quickTrackItem {
			if tracksFn == nil {
				return nil
			}
			return buildQuickTrackItems(tracksFn())
		}, slices.Equal[[]quickTrackItem])

		activeID := ui.NewMemo(func() int {
			if activeIDFn == nil {
				return 0
			}
			return activeIDFn()
		})
		visible := ui.NewMemo(func() bool {
			if visibleFn == nil {
				return true
			}
			return visibleFn()
		})

		ui.Column().
			Style(pageStyle(enterDir)).
			Children(func() {
				submenuHeader(title)
				divider()

				ui.ScrollView().
					Label(func() string {
						return i18n.Tf("osc.quick.tracks", map[string]any{"title": i18n.T(titleKey)})
					}).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(resolvedListMaxH(220)))
					})).
					Children(func() {
						ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch))).Children(func() {
							renderSubtitleTrackRow(i18n.T("common.off"), "", func() bool {
								return !visible.Get() || activeID.Get() <= 0
							}, func() {
								if onSelect != nil {
									onSelect(0)
								}
							})

							ui.Dynamic(func() {
								for _, item := range trackItems.Get() {
									it := item
									renderSubtitleTrackRow(
										it.Label,
										it.Badge,
										func() bool {
											return visible.Get() && activeID.Get() == it.ID
										},
										func() {
											if onSelect != nil {
												onSelect(it.ID)
											}
										},
									)
								}
							})
						})
					})

				if len(actions) > 0 {
					divider()
					for _, act := range actions {
						if act.dynamicTitle != nil {
							actionRowText(act.icon, act.dynamicTitle, act.onClick)
						} else {
							actionRow(act.icon, act.title, act.onClick)
						}
					}
				}
			})
	}

	shortcut := props.ShortcutLabel
	if shortcut == "" {
		if runtime.GOOS == "darwin" {
			shortcut = "⌘,"
		} else {
			shortcut = "Ctrl+,"
		}
	}

	var (
		mounted  bool
		prevPage QuickSettingsPage
		exitDir  float32
	)

	panel.
		Label("Quick Settings Popover").
		Style(s.Dynamic(func() s.Attr {
			if props.Embedded {
				return s.Of(
					s.Width(s.Fill),
					s.Padding(10, 8),
					s.Align(s.Stretch),
					s.Overflow(s.Clip),
				)
			}
			w := resolvedPanelW()
			return s.Of(
				s.Width(w),
				s.MaxWidth(w),
				s.Padding(8, 6),
				s.Align(s.Stretch),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			// Clipped ZStack stage smoothly morphs height while cross-sliding outgoing
			// and incoming pages in lockstep. Aligning to the anchored edge (End when
			// opened above the gear button) keeps incoming rows vertically stationary
			// while the top edge glides smoothly up/down.
			ui.ZStack().
				Style(
					s.Of(
						s.Width(s.Fill),
						s.Justify(s.Stretch),
						s.Overflow(s.Clip),
						ui.Animate(quickSettingsStageHeightTransition),
					),
					s.Dynamic(func() s.Attr {
						if !props.Embedded && panel.AttachedPlacement().Side == ui.SideTop {
							return s.Align(s.End)
						}
						return s.Align(s.Start)
					}),
				).
				ChildExit(s.Dynamic(func() s.Attr {
					if exitDir == 0 {
						return s.Of(s.Opacity(0))
					}
					return s.Of(s.Opacity(0), s.X(-quickSettingsSlideOffset*exitDir))
				})).
				Children(func() {
					ui.DynamicOn(pageSig.Get, func(page QuickSettingsPage) {
						var enterDir float32
						if mounted {
							enterDir = quickSettingsNavDirection(prevPage, page)
							exitDir = enterDir
						} else {
							mounted = true
							exitDir = 0
						}
						returningFrom, prevPage = prevPage, page

						switch page {
						case QuickSettingsPagePrimarySub:
							var actions []quickMenuAction
							if props.OnLoadExternalSub != nil {
								actions = append(actions, quickMenuAction{icon: "folder", title: i18n.T("osc.quick.loadExternalSub"), onClick: props.OnLoadExternalSub})
							}
							if props.OnSearchOnlineSub != nil {
								actions = append(actions, quickMenuAction{icon: "search", dynamicTitle: func() string {
									if props.HasOnlineSubResults != nil && props.HasOnlineSubResults() {
										return i18n.T("sidebar.onlineSubtitles.found")
									}
									return i18n.T("osc.quick.searchOnlineSub")
								}, onClick: props.OnSearchOnlineSub})
							}
							renderTrackSubmenu(
								"osc.quick.primarySub",
								enterDir,
								props.SubTracks,
								props.SID,
								props.SubVisible,
								props.OnSelectPrimarySub,
								actions,
							)
						case QuickSettingsPageSecondarySub:
							tracksFn := func() []model.Track {
								if props.SecondSubTracks != nil {
									if list := props.SecondSubTracks(); len(list) > 0 {
										return list
									}
								}
								if props.SubTracks != nil {
									return props.SubTracks()
								}
								return nil
							}
							renderTrackSubmenu(
								"osc.quick.secondarySub",
								enterDir,
								tracksFn,
								props.SecondSID,
								props.SecondSubVisible,
								props.OnSelectSecondarySub,
								nil,
							)
						case QuickSettingsPageAudio:
							var actions []quickMenuAction
							if props.OnLoadExternalAudio != nil {
								actions = append(actions, quickMenuAction{icon: "folder", title: i18n.T("osc.quick.loadExternalAudio"), onClick: props.OnLoadExternalAudio})
							}
							renderTrackSubmenu(
								"osc.quick.audioTrack",
								enterDir,
								props.AudioTracks,
								props.ActiveAudioID,
								nil,
								props.OnSelectAudio,
								actions,
							)
						case QuickSettingsPagePlugin:
							ui.Column().
								Label("Quick Settings Plugin Subpage").
								Style(pageStyle(enterDir)).
								Children(func() {
									ui.Dynamic(func() {
										targetKey := pluginSubpageSig.Get()
										items := resolvePluginQuickSettings()
										var selected *pluginui.SlotMutation
										for _, it := range items {
											key := it.Mutation.PluginID + ":" + it.Mutation.ID
											if key == targetKey || it.Mutation.Surface.SurfaceID == targetKey {
												m := *it.Mutation
												selected = &m
												break
											}
										}
										title := "Plugin"
										if selected != nil && strings.TrimSpace(selected.Surface.Title) != "" {
											title = selected.Surface.Title
										}
										submenuHeader(title)
										divider()
										ui.ScrollView().
											Style(s.Dynamic(func() s.Attr {
												return s.Of(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(resolvedListMaxH(260)))
											})).
											Children(func() {
												ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(4, 6), s.Gap(6), s.Align(s.Stretch))).Children(func() {
													if selected != nil && props.SDUIStore != nil {
														surfID := selected.Surface.SurfaceID
														if surfID == "" {
															surfID = selected.ID
														}
														surf := props.SDUIStore.GetOrCreate(selected.PluginID, surfID)
														pluginui.RenderSDUI(surf, pluginRenderCtx())
													} else {
														ui.Text(i18n.T("osc.quick.emptyPlugin")).Style(
															s.FontSize(12),
															s.TextColor(s.RGBA(255, 255, 255, 0.56)),
														)
													}
												})
											})
									})
								})
						default:
							ui.Column().
								Style(pageStyle(enterDir)).
								Children(func() {
									// Cascading Subtitle & Audio Track Navigation
									navRow(QuickSettingsPagePrimarySub, "cinema-subtitles", i18n.T("osc.quick.primarySub"), primarySummary.Get, func() {
										pageSig.Set(QuickSettingsPagePrimarySub)
									})
									navRow(QuickSettingsPageSecondarySub, "cinema-subtitles", i18n.T("osc.quick.secondarySub"), secondarySummary.Get, func() {
										pageSig.Set(QuickSettingsPageSecondarySub)
									})
									navRow(QuickSettingsPageRoot, "video", i18n.T("osc.quick.videoSettings"), nil, props.OnOpenVideo)
									navRow(QuickSettingsPageAudio, "cinema-audio", i18n.T("osc.quick.audioTrack"), audioSummary.Get, func() {
										if props.OnSelectAudio != nil || props.AudioTracks != nil {
											pageSig.Set(QuickSettingsPageAudio)
											return
										}
										if props.OnOpenAudio != nil {
											props.OnOpenAudio()
										}
									})

									divider()

									// Compact inline toggle switches
									if props.OnToggleVideoFill != nil {
										toggleRow("maximize", i18n.T("osc.quick.videoFill"), videoFillEnabled.Get, props.OnToggleVideoFill)
									}
									toggleRow("loop", i18n.T("osc.quick.loopFile"), loopFile.Get, props.OnToggleLoop)
									toggleRow("cpu", i18n.T("osc.quick.hwdec"), hwdecEnabled.Get, props.OnToggleHWDec)

									// Plugin rows & drill-down subpages from main.osc.quickSettings
									ui.Dynamic(func() {
										pluginItems := resolvePluginQuickSettings()
										if len(pluginItems) == 0 {
											return
										}
										divider()
										for _, pit := range pluginItems {
											mut := *pit.Mutation
											title := strings.TrimSpace(mut.Surface.Title)
											if title == "" {
												title = mut.ID
											}
											iconName := strings.TrimSpace(mut.Surface.Icon)
											if iconName == "" {
												iconName = "plugins"
											}
											if !theme.HasIcon(iconName) {
												iconName = "plugins"
											}
											detail := strings.TrimSpace(mut.Surface.Badge)
											if detail == "" {
												detail = strings.TrimSpace(mut.Surface.Subtitle)
											}
											var detailFn func() string
											if detail != "" {
												d := detail
												detailFn = func() string { return d }
											}
											isInline, _ := mut.Surface.Meta["inline"].(bool)
											if isInline && mut.Surface.Mode == pluginui.SurfaceModeSDUI && props.SDUIStore != nil {
												surfID := mut.Surface.SurfaceID
												if surfID == "" {
													surfID = mut.ID
												}
												surf := props.SDUIStore.GetOrCreate(mut.PluginID, surfID)
												ui.Box().Style(s.Width(s.Fill), s.Padding(2, 4)).Children(func() {
													pluginui.RenderSDUI(surf, pluginRenderCtx())
												})
												continue
											}
											isSubpage := mut.Surface.Mode == pluginui.SurfaceModeSDUI || mut.Surface.SurfaceID != ""
											if isSubpage {
												subKey := mut.PluginID + ":" + mut.ID
												navRow(QuickSettingsPageRoot, iconName, title, detailFn, func() {
													pluginSubpageSig.Set(subKey)
													pageSig.Set(QuickSettingsPagePlugin)
												})
											} else {
												actionName := mut.Surface.Action
												if actionName == "" {
													actionName = mut.ID
												}
												actionRow(iconName, title, func() {
													if props.OnPluginAction != nil {
														props.OnPluginAction(pluginui.ActionEvent{
															PluginID:  mut.PluginID,
															SurfaceID: mut.Surface.SurfaceID,
															Action:    actionName,
															Payload:   map[string]any{"slot": pluginui.SlotMainOSCQuickSettings, "mutationId": mut.ID},
														})
													}
												})
											}
										}
									})

									divider()

									// Full Preferences window action
									rowButton(props.OnOpenPreference, false).
										Label(i18n.T("osc.quick.preferences")).
										Style(s.Of(
											s.Width(s.Fill),
											s.Height(rowH),
											s.Padding(0, rowPadX),
											s.Radius(8),
											s.Gap(quickSettingsRowGap),
											s.Align(s.Center),
											s.Background(s.Transparent),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
											s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
											ui.Animate(quickSettingsRowTransition),
										)).
										Children(func() {
											iconSlot(func() {
												ui.Icon(theme.Icon("cinema-settings")).Style(s.Of(
													s.Width(15),
													s.Height(15),
													s.NoShrink(true),
													s.TextColor(s.RGBA(255, 255, 255, 0.84)),
												))
											})
											ui.Text(i18n.T("osc.quick.preferences")).Style(s.Of(
												s.Grow(1),
												s.MinWidth(0),
												s.FontSize(rowFontSize),
												s.FontWeight(s.Medium),
												s.TextColor(s.RGBA(255, 255, 255, 0.94)),
												s.SingleLine(true),
											))
											if !props.Touch && props.TVButton == nil {
												ui.Text(shortcut).Style(s.Of(
													s.FontSize(detailFontSize),
													s.TextColor(s.RGBA(255, 255, 255, 0.46)),
													s.NoWrap(true),
												))
											}
										})
								})
						}
					})
				})
		})
}
