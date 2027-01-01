package studio

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

const (
	// CustomHeaderTopPad aligns a 40 DIP header row (Y=20..60, center=40) with
	// Welcome's 40x40 sidebar rail brand mark (Y=20..60, center=40) on Windows.
	CustomHeaderTopPad float32 = 20
	// CustomHeaderRightPad places custom window controls comfortably near the
	// top-right window corner for natural cursor reach.
	CustomHeaderRightPad float32 = 16
)

var (
	winCtrlMinimizeSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M3 7h8"/></svg>`))
	winCtrlMaximizeSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"><rect x="2.75" y="2.75" width="8.5" height="8.5" rx="2"/></svg>`))
	winCtrlRestoreSVG  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="4.5" width="7" height="7" rx="1.6"/><path d="M5 4.5V3.9A1.4 1.4 0 0 1 6.4 2.5h3.7a1.4 1.4 0 0 1 1.4 1.4v3.7A1.4 1.4 0 0 1 10.1 9H9.5"/></svg>`))
	winCtrlCloseSVG    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M3.25 3.25l7.5 7.5M10.75 3.25l-7.5 7.5"/></svg>`))
)

// UseCustomWindowControls reports whether hidden-titlebar windows should hide
// the OS caption buttons and render BeePlayer's custom window controls.
func UseCustomWindowControls() bool {
	return UseCustomWindowControlsForOS(runtime.GOOS)
}

// UseCustomWindowControlsForOS reports whether custom window controls are used for goos.
func UseCustomWindowControlsForOS(goos string) bool {
	return goos == "windows"
}

// ShowCustomWindowControls reports whether a view should render BeePlayer's custom
// window controls for the current OS and TitleBar metrics. It returns false if the
// platform/host is already providing native window controls (tb.Left > 0 or tb.Right > 0)
// so custom and native buttons can never be double-rendered.
func ShowCustomWindowControls(goos string, tb ui.TitleBar) bool {
	if goos == "" {
		goos = runtime.GOOS
	}
	return UseCustomWindowControlsForOS(goos) && tb.Left <= 0 && tb.Right <= 0
}

// HeaderChromeInsets returns (topPad, rightPad) for a right-pane header bar,
// accounting for custom window controls on Windows or native caption bars elsewhere.
func HeaderChromeInsets(tb ui.TitleBar, customControls bool, baseTop, baseRight float32) (topPad, rightPad float32) {
	if customControls {
		return CustomHeaderTopPad, CustomHeaderRightPad
	}
	return DesktopHeaderInsets(tb, baseTop, baseRight)
}

// EmbeddedRailHeaderMetrics returns the shared (topPad, rowH) for headers and
// embedded secondary sidebars aligned vertically with the 48x48 primary rail tile.
// On Windows with custom window controls it aligns at CenterY=40 (20 + 40/2);
// on macOS and native right-caption Windows/Linux it aligns at CenterY=60 (36 + 48/2);
// on fullscreen/fallback it centers at CenterY=52 (28 + 48/2).
func EmbeddedRailHeaderMetrics(tb ui.TitleBar, customControls bool) (topPad, rowH float32) {
	if customControls {
		return CustomHeaderTopPad, 40
	}
	if tb.Left > 0 {
		return max(float32(36), tb.Bottom+6), 48
	}
	if tb.Right > 0 && tb.Bottom > 0 {
		return max(float32(36), tb.Bottom+4), 48
	}
	return ContentPadX, 48
}

// BigScreenHeaderCenterY aligns the header controls and the taller first rail
// tile. Keep both clear of TV overscan and native title-bar buttons.
func (tk LayoutTokens) BigScreenHeaderCenterY(tb ui.TitleBar, customControls bool) float32 {
	top, _ := HeaderChromeInsets(tb, customControls, ContentPadX, 0)
	clearance := tk.Space.OverscanPadY
	if !customControls && (tb.Left > 0 || tb.Right > 0 && tb.Bottom > 0) {
		nativeTop, _ := EmbeddedRailHeaderMetrics(tb, false)
		clearance = max(clearance, nativeTop)
	}
	rowH := max(tk.Chrome.HeaderHeight, tk.Chrome.CircleBtnSize)
	return max(top+rowH/2, clearance+max(rowH, tk.Rail.TileSize)/2)
}

// WindowControlsVariant selects the visual treatment for custom window controls.
type WindowControlsVariant uint8

const (
	// WindowControlsStudio matches Kubai Studio / Welcome light & dark headers
	// (calm 32x32 circular buttons, frosted translucent capsule over immersive artwork).
	WindowControlsStudio WindowControlsVariant = iota
	// WindowControlsCinema matches dark cinema / Pro NLE headers (MainWindow, Studio
	// Workbench, Inspector, Plugin DevTools) with crisp white glyphs on translucent hover.
	WindowControlsCinema
)

// WindowControlActions decouples window control buttons from *mygo.Window for headless testing.
type WindowControlActions struct {
	Minimize     func()
	Maximize     func()
	Unmaximize   func()
	Close        func()
	IsMaximized  func() bool
	OnMaximize   func(func()) func()
	OnUnmaximize func(func()) func()
}

// WindowControlActionsFromWindow binds WindowControlActions to a lazily resolved *mygo.Window.
func WindowControlActionsFromWindow(winFn func() *mygo.Window) WindowControlActions {
	getWin := func() *mygo.Window {
		if winFn == nil {
			return nil
		}
		w := winFn()
		if w == nil || w.IsDestroyed() {
			return nil
		}
		return w
	}
	return WindowControlActions{
		Minimize: func() {
			if w := getWin(); w != nil {
				w.Minimize()
			}
		},
		Maximize: func() {
			if w := getWin(); w != nil {
				w.Maximize()
			}
		},
		Unmaximize: func() {
			if w := getWin(); w != nil {
				w.Unmaximize()
			}
		},
		Close: func() {
			if w := getWin(); w != nil {
				w.Close()
			}
		},
		IsMaximized: func() bool {
			if w := getWin(); w != nil {
				return w.IsMaximized()
			}
			return false
		},
		OnMaximize: func(fn func()) func() {
			if w := getWin(); w != nil {
				return w.OnMaximize(fn)
			}
			return nil
		},
		OnUnmaximize: func(fn func()) func() {
			if w := getWin(); w != nil {
				return w.OnUnmaximize(fn)
			}
			return nil
		},
	}
}

// WindowControlsOptions configures BeePlayer's custom minimize / maximize-restore / close cluster.
type WindowControlsOptions struct {
	// Actions executes window state changes. When all callbacks are nil and Window
	// is provided, WindowControlActionsFromWindow(Window) is used automatically.
	Actions WindowControlActions
	Window  func() *mygo.Window

	// Colors provides the active Kubai palette for WindowControlsStudio.
	Colors func() Colors
	// Immersive enables the frosted translucent capsule treatment over full-bleed artwork.
	Immersive func() bool
	// Variant chooses Studio vs Cinema visual styling.
	Variant WindowControlsVariant

	// Optional geometry overrides (0 uses variant defaults: 32/16 Studio, 28/7 Cinema).
	ButtonSize float32
	Radius     float32
	IconSize   float32
	Gap        float32

	// ShowDivider renders a quiet vertical hairline before the controls to separate
	// them from adjacent toolbar actions.
	ShowDivider bool
	// HideMinimize / HideMaximize omit those buttons for non-minimizable or fixed-size windows.
	HideMinimize bool
	HideMaximize bool
	// ForceShow overrides UseCustomWindowControls() (primarily for headless tests).
	ForceShow bool
}

// WindowControls renders BeePlayer's custom minimize / maximize-restore / close buttons.
// On macOS (unless ForceShow is true) it is a no-op so native traffic lights remain intact.
// On Windows, the maximize button calls Element.MaximizeButton() so Windows 11 Snap Layouts
// activate natively on hover.
func WindowControls(opts WindowControlsOptions) {
	if !opts.ForceShow && !UseCustomWindowControls() {
		return
	}

	actions := opts.Actions
	if actions.Close == nil && actions.Minimize == nil && actions.Maximize == nil && opts.Window != nil {
		actions = WindowControlActionsFromWindow(opts.Window)
	}
	colors := ensureStudioColors(opts.Colors)

	btnSize := opts.ButtonSize
	radius := opts.Radius
	iconSize := opts.IconSize
	gap := opts.Gap
	if opts.Variant == WindowControlsCinema {
		if btnSize <= 0 {
			btnSize = 28
		}
		if radius <= 0 {
			radius = 7
		}
		if iconSize <= 0 {
			iconSize = 12
		}
		if gap <= 0 {
			gap = 4
		}
	} else {
		if btnSize <= 0 {
			btnSize = 32
		}
		if radius <= 0 {
			radius = btnSize / 2
		}
		if iconSize <= 0 {
			iconSize = 12.5
		}
		if gap <= 0 {
			gap = 2
		}
	}

	c := ui.Current()
	var winActive ui.Reader[bool]
	if c != nil {
		winActive = c.WindowActive()
	}
	isWinActive := func() bool {
		if winActive == nil {
			return true
		}
		return winActive.Get()
	}

	initMax := false
	if actions.IsMaximized != nil {
		initMax = actions.IsMaximized()
	}
	maximized := ui.NewSignal(initMax)
	setMax := func(v bool) {
		if c != nil {
			c.Post(func() { maximized.Set(v) })
		} else {
			maximized.Set(v)
		}
	}
	if actions.OnMaximize != nil {
		if off := actions.OnMaximize(func() { setMax(true) }); off != nil {
			ui.OnCleanup(off)
		}
	}
	if actions.OnUnmaximize != nil {
		if off := actions.OnUnmaximize(func() { setMax(false) }); off != nil {
			ui.OnCleanup(off)
		}
	}

	isImmersive := func() bool {
		return opts.Variant == WindowControlsStudio && opts.Immersive != nil && opts.Immersive()
	}

	closeHoverBg := s.Hex("#E5484D")
	closePressBg := s.Hex("#CC3A3F")
	closeFg := s.Hex("#FFFFFF")

	buttonStyle := func(isClose bool) s.Attr {
		return s.Of(
			s.Width(btnSize),
			s.Height(btnSize),
			s.Radius(radius),
			s.BorderWidth(0),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.93)),
			ui.Animate(RowTransition),
			s.Dynamic(func() s.Attr {
				active := isWinActive()
				if opts.Variant == WindowControlsCinema {
					fg := s.RGBA(255, 255, 255, 0.84)
					if !active {
						fg = s.RGBA(255, 255, 255, 0.44)
					}
					if isClose {
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(fg),
							s.Hover(s.Background(closeHoverBg), s.TextColor(closeFg)),
							s.Pressed(s.Background(closePressBg), s.TextColor(closeFg)),
						)
					}
					return s.Of(
						s.Background(s.Transparent),
						s.TextColor(fg),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(s.Hex("#FFFFFF"))),
						s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.22)), s.TextColor(s.Hex("#FFFFFF"))),
					)
				}

				sc := colors()
				imm := isImmersive()
				var fg, hoverFg, hoverBg, pressBg s.Color
				if imm {
					if sc.Dark {
						fg = s.RGBA(255, 255, 255, 0.86)
						if !active {
							fg = s.RGBA(255, 255, 255, 0.46)
						}
						hoverFg = s.Hex("#FFFFFF")
						hoverBg = s.RGBA(255, 255, 255, 0.16)
						pressBg = s.RGBA(255, 255, 255, 0.24)
					} else {
						fg = s.Hex("#1F2937")
						if !active {
							fg = s.RGBA(17, 24, 39, 0.45)
						}
						hoverFg = s.Hex("#0A0A0A")
						hoverBg = s.RGBA(15, 23, 42, 0.08)
						pressBg = s.RGBA(15, 23, 42, 0.14)
					}
				} else {
					fg = sc.TextSecondary
					if !active {
						fg = sc.TextMuted.Alpha(0.60)
					}
					hoverFg = sc.TextPrimary
					if sc.Dark {
						hoverBg = s.RGBA(255, 255, 255, 0.11)
						pressBg = s.RGBA(255, 255, 255, 0.17)
					} else {
						hoverBg = s.RGBA(0, 0, 0, 0.065)
						pressBg = s.RGBA(0, 0, 0, 0.11)
					}
				}

				if isClose {
					return s.Of(
						s.Background(s.Transparent),
						s.TextColor(fg),
						s.Hover(s.Background(closeHoverBg), s.TextColor(closeFg)),
						s.Pressed(s.Background(closePressBg), s.TextColor(closeFg)),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(fg),
					s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
					s.Pressed(s.Background(pressBg), s.TextColor(hoverFg)),
				)
			}),
		)
	}

	ui.Row().
		Label("Window Controls").
		Style(
			s.Align(s.Center),
			s.NoShrink(true),
			s.Gap(6),
		).
		Children(func() {
			if opts.ShowDivider {
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(1),
						s.Height(16),
						s.Margin(0, 2),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if opts.Variant == WindowControlsCinema {
								return s.Background(s.RGBA(255, 255, 255, 0.16))
							}
							sc := colors()
							if isImmersive() {
								if sc.Dark {
									return s.Background(s.RGBA(255, 255, 255, 0.16))
								}
								return s.Background(s.RGBA(15, 23, 42, 0.12))
							}
							return s.Background(sc.Hairline)
						}),
					)
			}

			ui.Row().
				Style(
					s.Align(s.Center),
					s.NoShrink(true),
					s.Gap(gap),
					s.Dynamic(func() s.Attr {
						if !isImmersive() {
							return s.Attr{}
						}
						sc := colors()
						if sc.Dark {
							return s.Of(
								s.Height(btnSize+4),
								s.Padding(2, 3),
								s.Radius((btnSize+4)/2),
								s.Background(s.RGBA(255, 255, 255, 0.12)),
							)
						}
						return s.Of(
							s.Height(btnSize+4),
							s.Padding(2, 3),
							s.Radius((btnSize+4)/2),
							s.Background(s.RGBA(255, 255, 255, 0.84)),
							s.Shadow(s.BoxShadow{Y: 1, Blur: 6, Color: s.RGBA(15, 23, 42, 0.08)}),
						)
					}),
				).
				Children(func() {
					if !opts.HideMinimize {
						ui.ButtonBase().
							Label("Minimize Window").
							Tooltip(i18n.T("window.minimize")).
							OnClick(func() {
								if actions.Minimize != nil {
									actions.Minimize()
								}
							}).
							Style(buttonStyle(false)).
							Children(func() {
								ui.Icon(winCtrlMinimizeSVG).
									Role(ui.RoleNone).
									Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
							})
					}

					if !opts.HideMaximize {
						maxBtn := ui.ButtonBase().
							Label(func() string {
								if maximized.Get() {
									return "Restore Window"
								}
								return "Maximize Window"
							}).
							Tooltip(func() string {
								if maximized.Get() {
									return i18n.T("window.restore")
								}
								return i18n.T("window.maximize")
							}).
							OnClick(func() {
								currentlyMax := maximized.Peek()
								if actions.IsMaximized != nil {
									currentlyMax = actions.IsMaximized()
								}
								toggle := actions.Maximize
								if currentlyMax {
									toggle = actions.Unmaximize
								}
								if toggle == nil {
									return
								}
								toggle()
								if actions.IsMaximized != nil {
									maximized.Set(actions.IsMaximized())
								} else {
									maximized.Set(!currentlyMax)
								}
							}).
							Style(buttonStyle(false)).
							MaximizeButton()
						maxBtn.Children(func() {
							ui.Icon(func() *ui.SVG {
								if maximized.Get() {
									return winCtrlRestoreSVG
								}
								return winCtrlMaximizeSVG
							}).
								Role(ui.RoleNone).
								Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
						})
					}

					ui.ButtonBase().
						Label("Close Window").
						Tooltip(i18n.T("common.close")).
						OnClick(func() {
							if actions.Close != nil {
								actions.Close()
							}
						}).
						Style(buttonStyle(true)).
						Children(func() {
							ui.Icon(winCtrlCloseSVG).
								Role(ui.RoleNone).
								Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
						})
				})
		})
}
