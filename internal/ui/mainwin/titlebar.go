package mainwin

import (
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var fadeTransition = &ui.Transition{
	Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut},
	Opacity:   true,
	Pose:      true,
}

// TitlebarLayout holds computed safe-area insets for the custom frameless titlebar.
type TitlebarLayout struct {
	Height      float32
	PadLeft     float32
	PadRight    float32
	TopOffset   float32
	ShowMenuBtn bool
	ShowTitle   bool
}

const (
	titlebarButtonSize    float32 = 28
	titlebarItemGap       float32 = 8
	titlebarActionGap     float32 = 4
	titlebarEdgePad       float32 = 12
	titlebarTrailingSlots    float32 = 3
	titlebarTrailingWidth    float32 = titlebarTrailingSlots*titlebarButtonSize + (titlebarTrailingSlots-1)*titlebarActionGap
	titlebarCustomWinCtrlW   float32 = 3*titlebarButtonSize + 2*titlebarActionGap + 1 + 12 + titlebarActionGap
)

var (
	dockedTitlebarBg     = s.Hex("#0A0A0B")
	dockedTitlebarBorder = s.RGBA(255, 255, 255, 0.10)
)

// ComputeTitlebarLayout calculates platform-aware titlebar dimensions from MyGo's
// c.TitleBar() metrics (macOS left traffic lights, Windows right caption buttons,
// Linux left/right/split GTK controls, and fullscreen=0).
func ComputeTitlebarLayout(tb ui.TitleBar, fullScreen bool, goos string) TitlebarLayout {
	return ComputeTitlebarLayoutWithSafeArea(tb, ui.Insets{}, fullScreen, goos)
}

// ComputeTitlebarLayoutWithSafeArea calculates platform- and safe-area-aware
// titlebar dimensions, preserving window control insets and SafeArea margins.
func ComputeTitlebarLayoutWithSafeArea(tb ui.TitleBar, safe ui.Insets, fullScreen bool, goos string) TitlebarLayout {
	const minH = float32(36)
	h := max(tb.Height, minH)
	if goos == "ios" || goos == "android" {
		h = max(h, float32(44))
	}
	if fullScreen {
		h = minH
	}
	topOffset := max(float32(0), safe.Top)
	if (goos == "ios" || goos == "android") && topOffset > 0 {
		topOffset += 4
	}
	padLeft := max(max(float32(0), tb.Left), max(float32(0), safe.Left)) + titlebarEdgePad
	padRight := max(max(float32(0), tb.Right), max(float32(0), safe.Right)) + titlebarEdgePad
	if fullScreen {
		padLeft = max(float32(14), max(float32(0), safe.Left)+8)
		padRight = max(float32(14), max(float32(0), safe.Right)+8)
	}
	return TitlebarLayout{
		Height:      h,
		PadLeft:     padLeft,
		PadRight:    padRight,
		TopOffset:   topOffset,
		ShowMenuBtn: goos != "darwin" && goos != "ios" && goos != "android",
		ShowTitle:   !fullScreen,
	}
}

// TruncateMiddle shortens long filenames in the middle with an ellipsis ("…"),
// matching macOS/IINA's NSLineBreakMode.byTruncatingMiddle titlebar behavior.
func TruncateMiddle(str string, maxRunes int) string {
	if maxRunes < 7 {
		return str
	}
	runes := []rune(str)
	if len(runes) <= maxRunes {
		return str
	}
	// Keep slightly more of the tail so file extension remains readable.
	tail := (maxRunes - 1) / 2
	head := maxRunes - 1 - tail
	if head < 1 {
		head = 1
	}
	if tail < 1 {
		tail = 1
	}
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

// computeTitleAvailableWidth returns the horizontal width available to the
// left-aligned title inside the full-width window header after reserving platform
// window control insets and leading/trailing titlebar controls.
func computeTitleAvailableWidth(layout TitlebarLayout, headerWidth float32) float32 {
	leftReserved := layout.PadLeft
	if layout.ShowMenuBtn {
		leftReserved += titlebarButtonSize + titlebarItemGap
	}
	rightReserved := layout.PadRight + titlebarTrailingWidth + titlebarItemGap
	return max(float32(0), headerWidth-leftReserved-rightReserved)
}

// truncateTitleForWidth applies middle truncation (preserving file extensions)
// when raw is estimated to exceed avail DIPs at 13px Medium titlebar typography.
// MyGo's SingleLine(true) still enforces exact pixel ellipsis as a final guard.
func truncateTitleForWidth(raw string, avail float32) string {
	if avail <= 60 {
		return raw
	}
	runeCount := utf8.RuneCountInString(raw)
	if runeCount <= 7 {
		return raw
	}
	var estWidth float32
	for _, r := range raw {
		if isWideTitleRune(r) {
			estWidth += 13.2
		} else {
			estWidth += 7.4
		}
	}
	if estWidth <= avail {
		return raw
	}
	avgRuneWidth := estWidth / float32(runeCount)
	maxChars := max(7, int(avail/avgRuneWidth))
	if runeCount > maxChars {
		return TruncateMiddle(raw, maxChars)
	}
	return raw
}

func isWideTitleRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x11FF) || // Hangul Jamo
		(r >= 0x2E80 && r <= 0x9FFF) || // CJK Radicals, Ideographs, Hiragana, Katakana
		(r >= 0xAC00 && r <= 0xD7AF) || // Hangul Syllables
		(r >= 0xF900 && r <= 0xFAFF) || // CJK Compatibility Ideographs
		(r >= 0xFE30 && r <= 0xFE6F) || // CJK Compatibility Forms
		(r >= 0xFF00 && r <= 0xFF60) || // Fullwidth Forms
		(r >= 0x20000 && r <= 0x3FFFF) // CJK Unified Ideographs Extensions
}

// cinemaTitlebarButton renders a uniform dark-cinema titlebar icon button using
// kubai Line icons in crisp white (even in macOS Light Mode) and Brand Blue when active.
func cinemaTitlebarButton(iconName, label, tooltip string, activeFn func() bool, onClick func()) ui.Element {
	btn := ui.ButtonBase().
		Label(label).
		Tooltip(tooltip).
		Style(s.Of(
			s.Width(titlebarButtonSize),
			s.Height(titlebarButtonSize),
			s.Radius(7),
			s.HitSlop(4),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.94)),
			ui.Animate(cinemaBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if activeFn != nil && activeFn() {
				accent := theme.BrandBlue // #5393FF Kubai Brand Blue
				return s.Of(
					s.Background(accent.Alpha(0.18)),
					s.TextColor(accent),
					s.Hover(s.Background(accent.Alpha(0.26)), s.TextColor(accent)),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(s.RGBA(255, 255, 255, 0.88)),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(s.RGB(255, 255, 255))),
			)
		}))

	if onClick != nil {
		btn.OnClick(onClick)
	}
	btn.Children(func() {
		ui.Icon(theme.Icon(iconName)).Style(s.Of(
			s.Width(16),
			s.Height(16),
			s.NoShrink(true),
		))
	})
	return btn
}

func (w *MainWindow) renderTitlebar(titleBar ui.Reader[ui.TitleBar], winSize ui.Reader[ui.Size], headerDocked ui.Reader[bool]) {
	titlebarHovered := ui.NewSignal(false)
	c := ui.Current()
	safeArea := c.SafeArea()
	reserved := c.Reserved()
	titleLayout := ui.NewMemo(func() TitlebarLayout {
		safe := safeArea.Get()
		// MyGo's root already insets children by SafeArea on mobile/embedded windows;
		// avoid double-padding top/left/right while still dodging iPhone Duo inner camera occlusions.
		if w.IsEmbedded() || platform.IsMobile() {
			safe = ui.Insets{}
		}
		lay := ComputeTitlebarLayoutWithSafeArea(titleBar.Get(), safe, w.isFullScreenSig.Get(), w.goos)
		if res := reserved.Get(); len(res.Occlusions) > 0 {
			ww := winSize.Get().Width
			for _, occ := range res.Occlusions {
				if occ.W <= 0 || occ.H <= 0 || occ.Y > 72 || ww <= 0 {
					continue
				}
				if occ.X+occ.W <= ww*0.45 {
					lay.PadLeft = max(lay.PadLeft, occ.X+occ.W+8)
				} else if occ.X >= ww*0.55 {
					lay.PadRight = max(lay.PadRight, (ww-occ.X)+8)
				}
			}
		}
		return lay
	})

	showCustomWinControls := func() bool {
		if w.IsEmbedded() || platform.IsMobile() || w.isFullScreenSig.Get() {
			return false
		}
		return studio.ShowCustomWindowControls(w.goos, titleBar.Get())
	}

	isDocked := func() bool {
		return headerDocked != nil && headerDocked.Get()
	}

	isVisible := func() bool {
		if w.cropActiveSig.Get() || w.isFullScreenSig.Get() {
			return false
		}
		if isDocked() {
			return true
		}
		return w.shouldShowFadeableControls()
	}

	wrapper := ui.Box().
		IgnoreInput(func() bool { return !isVisible() }).
		OnHover(func(in bool) {
			titlebarHovered.Set(in)
			w.setControlsHovered(in)
		}).
		OnPointerMove(func(_, _ float32) {
			if !w.cropActiveSig.Peek() {
				w.FadeInControls()
			}
		}).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0), s.Right(0),
			ui.Animate(fadeTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if isVisible() {
				return s.Of(s.Opacity(1), s.Y(0))
			}
			return s.Of(s.Opacity(0), s.Y(-6))
		}))

	// Floating mode paints a translucent top scrim over edge-to-edge video;
	// docked mode (sidebar open) uses a solid dark full-width top bar above both panes.
	wrapper.Draw(func(p *ui.Painter, r ui.Rect) {
		if headerDocked != nil && ui.Untrack(headerDocked.Get) {
			return
		}
		pal := ui.Untrack(w.palette)
		p.FillGradient(r, ui.LinearGradient{
			From:  pal.ScrimTop,
			To:    s.Transparent,
			Angle: 180,
		}, 0)
	})

	wrapper.Children(func() {
		ui.Show(func() bool { return !w.isFullScreenSig.Get() }, func() {
			ui.Row().
				Label("Window Titlebar").
				DragWindow().
				OnWindowDoubleClick(w.toggleTitlebarMaximize).
				Style(s.Dynamic(func() s.Attr {
					layout := titleLayout.Get()
					attrs := []s.Attr{
						s.Width(s.Fill),
						s.Height(layout.Height + layout.TopOffset),
						s.Padding(layout.TopOffset, layout.PadRight, 0, layout.PadLeft),
						s.Align(s.Center),
						s.Gap(titlebarItemGap),
					}
					if isDocked() {
						attrs = append(attrs,
							s.Background(dockedTitlebarBg),
							s.BorderWidth(0, 0, 1, 0),
							s.BorderColor(dockedTitlebarBorder),
						)
					} else {
						attrs = append(attrs,
							s.Background(s.Transparent),
							s.BorderWidth(0),
						)
					}
					return s.Of(attrs...)
				})).
				Children(func() {
					// Leading slot: embedded single-window Back/Minimize controls on mobile/TV, or desktop OS chrome.
					if w.IsEmbedded() {
						cinemaTitlebarButton("chevron-left", i18n.T("common.back"), i18n.T("common.back"), nil, w.requestEmbeddedClose)
						cinemaTitlebarButton("chevron-down", "Minimize Player", "Minimize Player", nil, w.requestEmbeddedMinimize)
					} else if w.goos != "darwin" && w.goos != "ios" && w.goos != "android" {
						cinemaTitlebarButton("menu", i18n.T("osc.titlebar.appMenu"), i18n.T("osc.titlebar.menu"), nil, func() {
							if w.actions.ShowAppContextMenu != nil {
								w.actions.ShowAppContextMenu(w.Window())
							}
						})
					}
					ui.Dynamic(func() {
						_ = w.pluginUISig.Get()
						_ = w.pluginRegRev.Get()
						reg, _, _, _ := w.pluginDeps()
						if reg == nil {
							return
						}
						builtins := []pluginui.BuiltinItem{
							{
								ID:        "windowControls",
								AnchorID:  pluginui.AnchorMainTitlebarWindowControls,
								Protected: true,
							},
						}
						resolved := reg.ResolveSlot(pluginui.SlotMainTitlebarLeading, builtins, w.pluginEvalContext())
						for _, it := range resolved.Items {
							if !it.IsBuiltin() && it.Mutation != nil {
								w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarLeading, *it.Mutation)
							}
						}
					})

					// Left-aligned title filling the safe horizontal band between platform window controls
					// and leading/trailing header buttons across the full window width, plus main.titlebar.title augments/items.
					ui.Row().
						PassThrough(true).
						Style(s.Of(
							s.Grow(1),
							s.Basis(0),
							s.Shrink(1),
							s.MinWidth(0),
							s.Height(s.Fill),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Gap(6),
							s.Overflow(s.Clip),
						)).
						Children(func() {
							ui.Text(func() string {
								raw := titleFromSnapshot(w.snapSig.Get(), w.useMediaTitleSig.Get())
								avail := computeTitleAvailableWidth(titleLayout.Get(), winSize.Get().Width)
								if showCustomWinControls() {
									avail = max(float32(0), avail-titlebarCustomWinCtrlW)
								}
								return truncateTitleForWidth(raw, avail)
							}).
								Label("Window Title").
								Style(s.Of(
									s.Shrink(1),
									s.MinWidth(0),
									s.FontSize(13),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
									s.SingleLine(true),
									s.MaxLines(1),
									s.Ellipsis("…"),
								))

							ui.Dynamic(func() {
								_ = w.pluginUISig.Get()
								_ = w.pluginRegRev.Get()
								reg, _, _, _ := w.pluginDeps()
								if reg == nil {
									return
								}
								builtins := []pluginui.BuiltinItem{
									{ID: "title", AnchorID: pluginui.AnchorMainTitlebarTitle},
								}
								resolved := reg.ResolveSlot(pluginui.SlotMainTitlebarTitle, builtins, w.pluginEvalContext())
								for _, it := range resolved.Items {
									if it.IsBuiltin() {
										for _, aug := range it.Augments {
											w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarTitle, aug)
										}
									} else if it.Mutation != nil {
										w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarTitle, *it.Mutation)
									}
								}
								for _, aug := range resolved.SlotAugments {
									w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarTitle, aug)
								}
							})
						})

					// Trailing action cluster anchored at the far top-right of the full-width header:
					// Supports main.titlebar.trailing (insert/augment/hide) anchored around
					// builtin:main.titlebar.pin, builtin:main.titlebar.screenshot, builtin:main.titlebar.pip.
					ui.Row().
						PassThrough(true).
						Style(s.Of(
							s.NoShrink(true),
							s.Height(titlebarButtonSize),
							s.Align(s.Center),
							s.Justify(s.End),
							s.Gap(titlebarActionGap),
						)).
						Children(func() {
							renderBuiltinPin := func() {
								if w.IsEmbedded() || platform.IsMobile() {
									return
								}
								ui.Box().
									PassThrough(true).
									Style(s.Of(
										s.NoShrink(true),
										s.Width(titlebarButtonSize),
										s.Height(titlebarButtonSize),
										s.Align(s.Center),
										s.Justify(s.Center),
									)).
									Children(func() {
										ui.Show(func() bool {
											return w.isOnTopSig.Get() || w.alwaysShowPinSig.Get() || titlebarHovered.Get()
										}, func() {
											cinemaTitlebarButton("pin", i18n.T("osc.titlebar.floatOnTop"), i18n.T("osc.titlebar.floatOnTop"), w.isOnTopSig.Get, w.ToggleOnTop)
										})
									})
							}
							renderBuiltinScreenshot := func() {
								cinemaTitlebarButton(
									"screenshot",
									i18n.T("enum.toolBarButton.screenshot"),
									i18n.T("enum.toolBarButton.screenshot"),
									nil,
									w.takeScreenshot,
								)
							}
							renderBuiltinPIP := func() {
								if platform.IsMobile() {
									cinemaTitlebarButton(
										"fullscreen",
										"Rotate Screen",
										"Rotate Screen",
										func() bool { return w.embeddedLandscape.Load() },
										w.toggleMobileOrientation,
									)
									return
								}
								cinemaTitlebarButton(
									"cinema-pip",
									i18n.T("osc.pip"),
									i18n.T("osc.pip"),
									func() bool { return w.pipStatusSig.Get() == platform.PIPInPIP },
									w.TogglePIP,
								)
							}

							ui.Dynamic(func() {
								_ = w.pluginUISig.Get()
								_ = w.pluginRegRev.Get()
								reg, _, _, _ := w.pluginDeps()
								if reg == nil {
									renderBuiltinPin()
									renderBuiltinScreenshot()
									renderBuiltinPIP()
									return
								}
								builtins := []pluginui.BuiltinItem{
									{ID: "pin", AnchorID: pluginui.AnchorMainTitlebarPin},
									{ID: "screenshot", AnchorID: anchorMainTitlebarScreenshot},
									{ID: "pip", AnchorID: anchorMainTitlebarPIP},
								}
								resolved := reg.ResolveSlot(pluginui.SlotMainTitlebarTrailing, builtins, w.pluginEvalContext())
								for _, it := range resolved.Items {
									if it.IsBuiltin() {
										switch it.ID {
										case "pin":
											renderBuiltinPin()
										case "screenshot":
											renderBuiltinScreenshot()
										case "pip":
											renderBuiltinPIP()
										}
										for _, aug := range it.Augments {
											w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarTrailing, aug)
										}
									} else if it.Mutation != nil {
										w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarTrailing, *it.Mutation)
									}
								}
								for _, aug := range resolved.SlotAugments {
									w.renderPluginTitlebarItem(pluginui.SlotMainTitlebarTrailing, aug)
								}
							})

							ui.Show(showCustomWinControls, func() {
								studio.WindowControls(studio.WindowControlsOptions{
									Window:      w.Window,
									Variant:     studio.WindowControlsCinema,
									ButtonSize:  titlebarButtonSize,
									Radius:      7,
									IconSize:    12,
									Gap:         titlebarActionGap,
									ShowDivider: true,
									ForceShow:   true,
								})
							})
						})
				})
		})
	})
}
