package welcome

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	homeAgentButtonSize       float32 = 44
	homeAgentDesktopInset     float32 = studio.ContentPadX
	homeAgentLauncherMaxWidth float32 = 272
	homeAgentDockGap          float32 = 8
	homeAgentDockSideGap      float32 = 16
)

type homeAgent struct {
	open                *ui.Signal[bool]
	floating            *agentpane.FloatingWindow
	launcherEl          ui.Element
	launcherRect        ui.Rect
	workspace           *agentpane.Workspace
	pages               map[string]*agentPageReader
	cards               map[ui.Element]agentCard
	minimized, disabled *ui.Signal[bool]
	greetingDismissed   *ui.Signal[bool]
	deferredApproval    string
	mounts              int
	activeView          uiPoster
	colors              func() studio.Colors
	openedFromRail      bool
	onDismiss           func(fromRail bool)
	now                 func() time.Time
}

func snapDIP(v float32) float32 {
	return float32(math.Round(float64(v)))
}

func (w *WelcomeWindow) homeAgentOpen() bool {
	return w != nil && w.homeAgent.open != nil && w.homeAgent.open.Peek()
}

func (w *WelcomeWindow) homeAgentInsets() (right, bottom float32) {
	inset := homeAgentDesktopInset
	if isCompactLayout() {
		inset = 16
	}
	right, bottom = currentRailRightOffset()+inset, inset
	if w.playerOpen.Get() && w.playerMinimized.Get() && !platform.IsMobile() {
		bottom += 62 + 14 // MiniPlayer bar and gap
	}
	return right, bottom
}

func (w *WelcomeWindow) homeAgentLauncherOnMobile() bool {
	os := w.windowOS()
	return os == "ios" || os == "android" || isNativeTabUIContext()
}

type homeAgentPlacement struct {
	side          ui.Side
	inset, bottom float32
	dockSideWidth float32
	aboveDock     float32
}

func (w *WelcomeWindow) homeAgentLauncherPlacement() homeAgentPlacement {
	if isNativeTabUIContext() {
		if placement, ok := w.homeAgentNativeDockPlacement(); ok {
			return placement
		}
	}
	side := ui.SideRight
	inset, bottom := w.homeAgentInsets()
	if w.homeAgentLauncherOnMobile() {
		bottom = homeAgentDockGap
		inset = CompactPagePadX
		switch verticalBarEdge() {
		case ui.SideLeft:
			side = ui.SideLeft
			inset = currentRailLeftOffset() + homeAgentDockSideGap
		case ui.SideRight:
			inset = currentRailRightOffset() + homeAgentDockSideGap
		}
	}
	return homeAgentPlacement{side: side, inset: inset, bottom: bottom + bottomNavTotalHeight()}
}

func (w *WelcomeWindow) homeAgentNativeDockPlacement() (homeAgentPlacement, bool) {
	dock := w.nativeTabs.tabBarGeometry.Get()
	sz, safe := viewportSize(), viewportSafeArea()
	if dock.Width <= 0 || dock.Height <= 0 ||
		math.Abs(float64(dock.ViewportWidth-sz.Width)) > 1 || math.Abs(float64(dock.ViewportHeight-sz.Height)) > 1 {
		return homeAgentPlacement{}, false
	}
	left, right := safe.Left, sz.Width-safe.Right
	dockRight := dock.X + dock.Width
	bottom := sz.Height - safe.Bottom - dock.Y - dock.Height
	if dock.Height > dock.Width {
		if dock.X+dock.Width/2 < sz.Width/2 {
			return homeAgentPlacement{side: ui.SideLeft, inset: dockRight + homeAgentDockSideGap - left, bottom: bottom}, true
		}
		return homeAgentPlacement{side: ui.SideRight, inset: right - dock.X + homeAgentDockSideGap, bottom: bottom}, true
	}
	if dock.Y < sz.Height/2 {
		return homeAgentPlacement{}, false
	}
	// A centered bottom dock can share its baseline if the greeting has room.
	aboveDock := max(homeAgentDockGap, bottom+dock.Height+homeAgentDockGap)
	const minGreetingWidth float32 = 100
	if width := right - dockRight - 2*homeAgentDockSideGap; width >= minGreetingWidth {
		return homeAgentPlacement{side: ui.SideRight, inset: homeAgentDockSideGap, bottom: bottom, dockSideWidth: width, aboveDock: aboveDock}, true
	}
	if width := dock.X - left - 2*homeAgentDockSideGap; width >= minGreetingWidth {
		return homeAgentPlacement{side: ui.SideLeft, inset: homeAgentDockSideGap, bottom: bottom, dockSideWidth: width, aboveDock: aboveDock}, true
	}
	// On narrow screens, keep the whole tab bar tappable and align the
	// launcher's trailing edge with the dock's trailing edge above it.
	return homeAgentPlacement{side: ui.SideRight, inset: max(homeAgentDockSideGap, right-dockRight), bottom: aboveDock}, true
}

func (w *WelcomeWindow) homeAgentLauncherWidthLimit(placement homeAgentPlacement) float32 {
	if placement.dockSideWidth > 0 {
		return min(homeAgentLauncherMaxWidth, placement.dockSideWidth)
	}
	if width := viewportWidth(); w.homeAgentLauncherOnMobile() && width > 0 {
		safe := viewportSafeArea()
		return min(homeAgentLauncherMaxWidth, max(homeAgentButtonSize, width-safe.Left-safe.Right-placement.inset-homeAgentDockSideGap))
	}
	return homeAgentLauncherMaxWidth
}

func (w *WelcomeWindow) homeAgentFallbackLauncherRect(width float32) ui.Rect {
	return ui.Untrack(func() ui.Rect {
		sz, safe := viewportSize(), viewportSafeArea()
		p := w.homeAgentLauncherPlacement()
		width := min(max(width, homeAgentButtonSize), w.homeAgentLauncherWidthLimit(p))
		x := max(0, sz.Width-safe.Right-p.inset-width)
		if p.side == ui.SideLeft {
			x = safe.Left + p.inset
		}
		y := max(0, sz.Height-safe.Bottom-p.bottom-homeAgentButtonSize)
		return ui.Rect{X: x, Y: y, W: width, H: homeAgentButtonSize}
	})
}

func (w *WelcomeWindow) captureLauncherRect() ui.Rect {
	h := &w.homeAgent
	if h.launcherEl.Valid() {
		if b := h.launcherEl.Bounds(); b.W > 0 && b.H > 0 {
			h.launcherRect = b
			return b
		}
	}
	if h.launcherRect.W > 0 && h.launcherRect.H > 0 {
		return h.launcherRect
	}
	return w.homeAgentFallbackLauncherRect(homeAgentButtonSize)
}

func (w *WelcomeWindow) closeTargetLauncherRect() ui.Rect {
	h := &w.homeAgent
	width := h.floating.MorphOrigin().W
	if width <= 0 {
		width = h.launcherRect.W
	}
	compact := ui.Untrack(isCompactLayout)
	mobile := ui.Untrack(w.homeAgentLauncherOnMobile)
	dismissed := h.greetingDismissed != nil && h.greetingDismissed.Peek()
	minimized := h.minimized != nil && h.minimized.Peek()
	if (!mobile && compact) || (mobile && minimized) || (dismissed && !minimized) {
		width = homeAgentButtonSize
	}
	return w.homeAgentFallbackLauncherRect(width)
}

func (w *WelcomeWindow) backHomeAgent() bool {
	h := &w.homeAgent
	if h.open == nil || !h.open.Peek() {
		return false
	}
	switch {
	case h.workspace.DismissOverlays():
	case !w.isBigScreenPeek() && h.floating.Expanded.Peek():
		h.floating.SetExpanded(false)
	default:
		w.dismissHomeAgent()
	}
	return true
}

func (h *homeAgent) dismissImmediate() {
	h.dismissWithAnim(false, ui.Rect{})
}

func (h *homeAgent) dismissWithAnim(animate bool, closeTarget ui.Rect) {
	wasOpen := h.open != nil && h.open.Peek()
	fromRail := h.openedFromRail
	h.openedFromRail = false
	if h.minimized != nil {
		h.minimized.Set(false)
	}
	if h.floating != nil {
		h.floating.Hide(closeTarget, wasOpen && animate && !fromRail, true)
	}
	if h.workspace != nil {
		h.workspace.DismissOverlays()
	}
	if wasOpen && h.onDismiss != nil {
		h.onDismiss(fromRail)
	}
}

func (w *WelcomeWindow) dismissHomeAgent() {
	h := &w.homeAgent
	if w.isBigScreenPeek() {
		h.dismissImmediate()
		return
	}
	target := h.launcherRect
	if currentUIContextSafe() != nil {
		target = w.closeTargetLauncherRect()
	}
	h.dismissWithAnim(true, target)
}

func (w *WelcomeWindow) minimizeHomeAgent() {
	h := &w.homeAgent
	h.minimized.Set(true)
	h.floating.Hide(w.closeTargetLauncherRect(), !w.isBigScreenPeek(), false)
	h.workspace.DismissOverlays()
}

func (w *WelcomeWindow) openHomeAgent() {
	if approvals := w.deps.AgentApprovals; approvals != nil && approvals.Open != nil && approvals.Open("") {
		return
	}
	w.showHomeAgent()
}

// An approval already selected its conversation. Showing it must not
// dispatch the same pending request through the launcher again.
func (w *WelcomeWindow) showHomeAgent() {
	h := &w.homeAgent
	if h.workspace == nil || h.open.Peek() {
		return
	}
	h.openedFromRail = w.isBigScreenPeek() && w.tvRail != nil && w.tvRail.Peek() != ""
	restore := h.minimized != nil && h.minimized.Peek()
	if !restore {
		h.workspace.Activate()
	}
	animate := !w.isBigScreenPeek() && !h.disabled.Peek()
	var anchor ui.Rect
	if animate && !ui.Untrack(h.floating.IsClosing) {
		if h.launcherEl.Valid() || h.launcherRect.W > 0 || currentUIContextSafe() != nil {
			anchor = w.captureLauncherRect()
		} else {
			animate = false
		}
	}
	h.floating.Show(anchor, animate)
	if h.minimized != nil {
		h.minimized.Set(false)
	}
}

func (w *WelcomeWindow) restoreAfterAgentDismiss(fromRail bool) {
	if !w.isBigScreenPeek() {
		return
	}
	if fromRail {
		w.focusElMu.Lock()
		t := w.focusEls[railScope+"|agent"]
		w.focusElMu.Unlock()
		if t.Valid() {
			t.Focus(ui.FocusOptions{FocusVisible: true})
			return
		}
		if w.focusRail() {
			return
		}
	}
	w.restoreRememberedFocus()
}

// Native tabs have separate MyGo roots. Keep one conversation, draft and
// window frame until the last root closes, and render in the active tab only.
func (w *WelcomeWindow) mountHomeAgent() {
	if w.deps.EnsureAgent == nil {
		return
	}
	h := &w.homeAgent
	h.mounts++
	ui.OnCleanup(func() {
		h.mounts--
		if h.mounts == 0 {
			h.onDismiss = nil
			h.dismissImmediate()
			h.workspace.Close()
			h.workspace = nil
		}
	})
	if h.workspace != nil {
		return
	}
	h.minimized = ui.NewSignal(false)
	h.greetingDismissed = ui.NewSignal(false)
	h.disabled = ui.NewSignal(w.deps.Config != nil && w.deps.Config.Bool(config.KeyDisableAnimations))
	h.floating = agentpane.NewFloatingWindow(w.deps.Config, h.disabled, h.open)
	h.floating.Mount()
	h.onDismiss = w.restoreAfterAgentDismiss
	h.workspace = agentpane.New(agentpane.Host{
		Preferences:   w.deps.Config,
		ChatScope:     agentpane.HomeChatScope,
		PageContext:   w.agentPageContext,
		EmptyGreeting: w.agentEmptyGreeting,
		BigScreen:     w.isBigScreen,
		BindTVControl: func(key string, el ui.Element, primary bool, activate func()) {
			w.registerFocusElement(agentModalScope, key, el, primary, activate)
		},
		OpenTVInput:       w.openTVTextKeyboard,
		DisableAnimations: h.disabled,
		Post:              func(fn func()) bool { return h.activeView.postIfBound(fn) || w.poster.postIfBound(fn) },
		Show:              w.showHomeAgent,
		Active:            h.open.Peek,
		OpenMediaLink:     w.deps.AppActions.OpenMediaLink,
		OpenHistoryOrigin: w.openAgentHistoryOrigin,
		OpenSettings: func() {
			h.dismissImmediate()
			w.OpenSettings("ai")
			if w.isBigScreenPeek() {
				w.tvPending = "settings-pane"
			}
		},
		Colors: func() studio.Colors {
			if h.colors != nil {
				return h.colors()
			}
			return studio.DarkColors
		},
		LiquidGlass: func() bool {
			return !w.isReducedGlass()
		},
		FloatingHeaderTopInset: func() float32 {
			if w.isBigScreen() {
				return 62
			}
			return 56
		},
		Morphing: func() bool {
			return h.floating.IsMorphing()
		},
	})
	h.workspace.SetProvider(w.deps.EnsureAgent)
	h.workspace.Mount()
	if id := h.deferredApproval; id != "" {
		h.deferredApproval = ""
		if approvals := w.deps.AgentApprovals; approvals != nil && approvals.Open != nil {
			ui.Current().Post(func() { approvals.Open(id) })
		}
	}
}

var homeAgentLauncherTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  280 * time.Millisecond,
			Bounce:    0.08,
			Precision: 0.004,
		},
		Oklab: true,
	},
	Position: true,
	Size:     true,
	Radius:   true,
	Pose:     true,
	Opacity:  true,
}

func (w *WelcomeWindow) renderHomeAgent(colors func() studio.Colors) {
	h := &w.homeAgent
	workspace := h.workspace
	if workspace == nil {
		return
	}
	h.activeView.bind()
	h.colors = colors
	if cfg := w.deps.Config; cfg != nil {
		ctx := ui.Current()
		ui.OnCleanup(cfg.Subscribe(config.KeyDisableAnimations, func(config.Key, any) {
			ctx.Post(func() { h.disabled.Set(cfg.Bool(config.KeyDisableAnimations)) })
		}))
	}
	canShow := ui.NewMemo(func() bool {
		return !w.playerOpen.Get() || w.playerMinimized.Get()
	})
	ui.Watch(canShow.Get, func(on, _ bool) {
		if !on {
			h.dismissImmediate()
		}
	})
	launcherHovered := ui.NewSignal(false)
	suppressHoverUntilLeave := false
	pending := w.deps.AgentApprovals.bind()
	mobileLauncher := w.homeAgentLauncherOnMobile()
	reverseLauncher := func() bool {
		if !mobileLauncher {
			return false
		}
		return w.homeAgentLauncherPlacement().side == ui.SideRight
	}
	showFloating := ui.NewMemo(func() bool {
		return !w.isBigScreen() && canShow.Get() && !h.open.Get() && !h.floating.IsClosing() &&
			(!mobileLauncher || !isSoftwareKeyboardOpen())
	})
	showGreeting := ui.NewMemo(func() bool {
		if pending() > 0 || h.minimized.Get() || (!mobileLauncher && isCompactLayout()) {
			return false
		}
		return !h.greetingDismissed.Get() || (!mobileLauncher && launcherHovered.Get())
	})
	showDismiss := ui.NewMemo(func() bool {
		return !h.minimized.Get() && showGreeting.Get() && !h.greetingDismissed.Get()
	})
	openFromLauncher := func() {
		launcherHovered.Set(false)
		w.openHomeAgent()
	}
	ui.Show(showFloating.Get, func() {
		// Single unified native MyGo Liquid Glass capsule combining the sparkles icon and contextual greeting.
		launcher := ui.Row().
			Label("Home Agent Launcher").
			MaterialFunc(func() ui.Material {
				return agentpane.LauncherMaterial(w.isReducedGlass())
			}).
			OnHover(func(in bool) {
				if !in {
					suppressHoverUntilLeave = false
					launcherHovered.Set(false)
				}
			}).
			Style(
				s.Position(s.Absolute), s.ZIndex(8),
				s.MinWidth(homeAgentButtonSize), s.Height(homeAgentButtonSize), s.Radius(homeAgentButtonSize/2),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					sc := colors()
					p := w.homeAgentLauncherPlacement()
					anchor := s.Right(p.inset)
					if p.side == ui.SideLeft {
						anchor = s.Left(p.inset)
					}
					reduced := w.isReducedGlass()
					var motion *ui.Transition
					if !h.disabled.Get() {
						motion = homeAgentLauncherTransition
					}
					maxW := w.homeAgentLauncherWidthLimit(p)
					if h.minimized.Get() {
						maxW = min(maxW, 240)
					}
					base := s.Of(
						anchor, s.Bottom(p.bottom), s.Reverse(reverseLauncher()),
						s.MaxWidth(maxW),
						s.TextColor(sc.TextPrimary),
						ui.Animate(motion),
					)
					if reduced {
						return s.Of(
							base,
							s.BorderWidth(1), s.Background(sc.RaisedBg), s.BorderColor(sc.RaisedBorder),
							s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: sc.Shadow}),
						)
					}
					if !sc.Dark {
						return s.Of(base, s.Shadow(
							s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.10)},
							s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.08)},
							s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.10)},
						))
					}
					return s.Of(base, s.Shadow(
						s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.36)},
					))
				}),
			)
		h.launcherEl = launcher
		launcher.Children(func() {
			// Specular glass sheen + breathing luminous rim on the pure Liquid Glass pill
			// while approvals are waiting, catching peripheral vision without tinting the glass.
			ui.Show(func() bool { return pending() > 0 && !h.disabled.Get() }, func() {
				sheen := ui.Keyframes([]ui.Keyframe{
					{At: 0, Value: 0},
					{At: 1100 * time.Millisecond, Value: 1, Ease: ui.EaseInOut},
				}, ui.KeyframeOptions{
					Repeat:      ui.RepeatForever,
					RepeatDelay: 1100 * time.Millisecond,
					NonMotion:   true,
				})
				rimBreath := ui.Keyframes([]ui.Keyframe{
					{At: 0, Value: 0},
					{At: 1100 * time.Millisecond, Value: 1, Ease: ui.EaseInOut},
				}, ui.KeyframeOptions{
					Repeat:    ui.RepeatForever,
					Alternate: true,
					NonMotion: true,
				})
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute), s.Insets(0),
						s.Radius(homeAgentButtonSize/2), s.Overflow(s.Clip),
					).
					Children(func() {
						// Breathing specular glass rim
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute), s.Insets(0),
								s.Radius(homeAgentButtonSize/2),
								s.BorderWidth(1),
								s.Dynamic(func() s.Attr {
									if colors().Dark {
										return s.BorderColor(s.RGBA(255, 255, 255, 0.36))
									}
									return s.BorderColor(s.RGBA(255, 59, 48, 0.28))
								}),
								ui.LiveOpacity(func() float32 {
									return 0.15 + 0.85*rimBreath.Get()
								}),
							)
						// Diagonal crystal specular light sweep (generous transparent margins prevent box-edge seams)
						ui.Box().
							Role(ui.RoleNone).
							PassThrough(true).
							Style(
								s.Position(s.Absolute), s.Top(-12), s.Bottom(-12), s.Left(0), s.Width(156),
								ui.LiveOpacity(func() float32 {
									u := sheen.Get()
									if u <= 0.02 || u >= 0.98 {
										return 0
									}
									if u < 0.22 {
										return u / 0.22
									}
									if u > 0.78 {
										return (1 - u) / 0.22
									}
									return 1
								}),
								ui.LivePose(func() s.Transform {
									u := sheen.Get()
									return s.Transform{
										X: -140 + 360*u,
									}
								}),
								s.Dynamic(func() s.Attr {
									mid := s.RGBA(255, 255, 255, 0.12)
									peak := s.RGBA(255, 255, 255, 0.32)
									if !colors().Dark {
										mid = s.RGBA(255, 255, 255, 0.34)
										peak = s.RGBA(255, 255, 255, 0.76)
									}
									return ui.GradientFill(ui.LinearGradient{
										Angle: 112,
										Stops: []ui.GradientStop{
											{Color: s.Transparent, At: 0.0},
											{Color: s.Transparent, At: 0.20},
											{Color: mid, At: 0.38},
											{Color: peak, At: 0.50},
											{Color: mid, At: 0.62},
											{Color: s.Transparent, At: 0.80},
											{Color: s.Transparent, At: 1.0},
										},
									})
								}),
							)
					})
			})

			labelFn := func() string {
				if n := pending(); n > 0 {
					return i18n.Tf("sidebar.agent.approval.pending", map[string]any{"count": n})
				}
				if h.minimized.Get() {
					return i18n.T("window.restore")
				}
				return i18n.T("settings.ai.title")
			}
			ui.ButtonBase().
				Label(labelFn).
				Tooltip(labelFn).
				OnHover(func(in bool) {
					if in && !suppressHoverUntilLeave {
						launcherHovered.Set(true)
					}
				}).
				OnClick(openFromLauncher).
				Style(
					s.MinWidth(homeAgentButtonSize), s.Height(homeAgentButtonSize),
					s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Dynamic(func() s.Attr {
						sc := colors()
						restore := h.minimized.Get()
						greeting := showGreeting.Get()
						hasDismiss := showDismiss.Get()
						var pad s.Attr
						switch {
						case mobileLauncher && greeting:
							// Keep the icon centered within the same 44px dock-side slot.
							const iconInset = (homeAgentButtonSize - 19) / 2
							pad = s.Of(s.Padding(0, 6, 0, iconInset), s.Gap(7))
							if reverseLauncher() {
								pad = s.Of(s.Padding(0, iconInset, 0, 6), s.Gap(7))
							}
						case mobileLauncher:
							pad = s.Padding(0)
						case pending() > 0:
							pad = s.Of(s.Padding(0, 12, 0, 14), s.Gap(8))
						case restore:
							pad = s.Of(s.Padding(0, 14), s.Gap(8))
						case hasDismiss:
							pad = s.Of(s.Padding(0, 6, 0, 13), s.Gap(7))
						case greeting:
							pad = s.Of(s.Padding(0, 14, 0, 13), s.Gap(7))
						default:
							pad = s.Of(s.Padding(0), s.Gap(0))
						}
						return s.Of(pad, s.Reverse(reverseLauncher()), s.TextColor(sc.TextPrimary))
					}),
				).Children(func() {
				ui.Icon(chrome.Icon("sparkles")).Label("Agent Launcher Icon").Style(s.Width(19), s.Height(19), s.NoShrink(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
				ui.Show(func() bool { return pending() > 0 }, func() {
					renderAgentApprovalBadge(pending, colors, h.disabled.Get, mobileLauncher)
				})
				ui.Show(func() bool { return !mobileLauncher && pending() == 0 && h.minimized.Get() }, func() {
					ui.Text(workspace.ChatTitle).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true), s.MaxWidth(160), s.Ellipsis("…"))
					ui.Icon(chrome.Icon("chevron-up")).Style(s.Width(15), s.Height(15), s.NoShrink(true))
				})
				ui.Show(showGreeting.Get, func() {
					ui.Text(func() string {
						return w.homeAgentGreeting().Bubble
					}).Label("Agent Greeting").Style(
						s.FontSize(13), s.FontWeight(s.Medium),
						s.SingleLine(true), s.MinWidth(0), s.MaxWidth(196), s.Ellipsis("…"),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				})
			})

			ui.Show(showDismiss.Get, func() {
				ui.ButtonBase().
					Label(i18n.T("sidebar.agent.greeting.dismiss")).
					Tooltip(i18n.T("sidebar.agent.greeting.dismiss")).
					OnClick(func() {
						suppressHoverUntilLeave = true
						launcherHovered.Set(false)
						h.greetingDismissed.Set(true)
					}).
					Style(
						s.Width(24), s.Height(24), s.Radius(12), s.NoShrink(true),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							sc := colors()
							margin := s.Margin(0, 7, 0, 0)
							if reverseLauncher() {
								margin = s.Margin(0, 0, 0, 7)
							}
							return s.Of(
								margin,
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
							)
						}),
					).
					Children(func() {
						ui.Icon(chrome.Icon("x")).Style(s.Width(11), s.Height(11))
					})
			})
		})
	})

	h.floating.Render(agentpane.FloatingWindowOptions{
		Workspace: h.workspace, Colors: colors, Area: w.homeAgentArea,
		AlignLeft: func() bool {
			return w.homeAgentLauncherOnMobile() && w.homeAgentLauncherPlacement().side == ui.SideLeft
		},
		SquareWhenExpanded: func() bool {
			return !w.isBigScreen() && isCompactLayout() && !w.homeAgentLauncherOnMobile()
		},
		ReducedGlass: w.isReducedGlass, BigScreen: w.isBigScreen,
		Dismiss: w.dismissHomeAgent, Minimize: w.minimizeHomeAgent,
		Back: w.backHomeAgent, OnTVKey: w.tvKey,
		TVBackdropMotion: auxSheetTransition,
		RenderTVFooter: func(width ui.Reader[float32]) {
			w.renderHomeAgentTVFooter(colors, width)
		},
	})
}

func (w *WelcomeWindow) renderHomeAgentTVFooter(colors func() studio.Colors, width ui.Reader[float32]) {
	swapped := studio.TVButtonSwap(w.deps.Config)
	ui.Row().
		Label("Agent TV Prompt Bar").
		Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(10, 18), s.Gap(studio.TVPromptItemGap),
			s.Align(s.Center), s.Justify(s.End),
			s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr {
				tk := chrome.WindowPalette(colors().Dark)
				return s.Of(s.BorderColor(tk.Hairline), s.Background(tk.InsetBg))
			}),
		).
		Children(func() {
			ui.Dynamic(func() {
				studio.RenderTVPromptsOn(
					colors().Dark, w.inputDevice.Get(), swapped(), max(200, width.Get()-36),
					studio.TVPrompt{Action: gamepad.ActionConfirm, Label: i18n.T("tv.select")},
					studio.TVPrompt{Action: gamepad.ActionBack, Label: i18n.T("common.close")},
				)
			})
		})
}

func (w *WelcomeWindow) homeAgentArea(expanded bool, bar ui.TitleBar) ui.Rect {
	sz, safe := viewportSize(), viewportSafeArea()
	region := SplitSafeModalPlacement(viewportReserved(), sz.Width, sz.Height)
	left := max(safe.Left, region.Left)
	top := max(safe.Top, region.Top)
	right := sz.Width - max(safe.Right, region.Right)
	bottom := sz.Height - max(safe.Bottom, region.Bottom)

	if w.isBigScreen() {
		top = max(top, bar.Bottom)
		availW := max(0, right-left-2*BigScreenOverscanPadX)
		availH := max(0, bottom-top-2*BigScreenOverscanPadY)
		width := min(float32(840), max(min(availW, 540), availW*0.72))
		height := min(float32(760), max(min(availH, 440), availH*0.84))
		return ui.Rect{
			X: left + (right-left-width)/2,
			Y: top + (bottom-top-height)/2,
			W: width,
			H: height,
		}
	}

	if w.homeAgentLauncherOnMobile() {
		p := w.homeAgentLauncherPlacement()
		top = max(top, bar.Bottom) + 12
		left += homeAgentDockSideGap
		right -= homeAgentDockSideGap
		if p.side == ui.SideLeft {
			left = max(region.Left, safe.Left+p.inset)
		} else {
			right = sz.Width - max(region.Right, safe.Right+p.inset)
		}
		if p.dockSideWidth >= agentpane.FloatingWindowMinSize {
			if p.side == ui.SideLeft {
				right = min(right, left+p.dockSideWidth)
			} else {
				left = max(left, right-p.dockSideWidth)
			}
		} else if p.dockSideWidth > 0 {
			p.bottom = p.aboveDock
		}
		if isSoftwareKeyboardOpen() {
			p.bottom = max(p.bottom, homeAgentDockGap)
		}
		bottom = sz.Height - max(region.Bottom, safe.Bottom+p.bottom)
		return ui.Rect{X: left, Y: top, W: max(0, right-left), H: max(0, bottom-top)}
	}

	compact := isCompactLayout()
	if expanded && compact {
		top = max(top, bar.Bottom)
		return ui.Rect{X: left, Y: top, W: max(0, right-left), H: max(0, bottom-top)}
	}

	insetRight, insetBottom := w.homeAgentInsets()
	left += 12
	if compact {
		top = max(top, bar.Bottom) + 12
	} else {
		top += homeAgentDesktopInset
		// Native controls on the right can occupy the full title bar height.
		if bar.Right > 0 {
			top = max(top, bar.Bottom)
		}
	}
	right -= insetRight
	bottom -= bottomNavTotalHeight() + insetBottom
	return ui.Rect{X: left, Y: top, W: max(0, right-left), H: max(0, bottom-top)}
}
