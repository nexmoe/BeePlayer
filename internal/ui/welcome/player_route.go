package welcome

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type playerLaunchOrigin struct {
	rect     ui.Rect
	winSize  ui.Size
	radius   float32
	captured time.Time
}

const playerOriginFreshWindow = 2500 * time.Millisecond

var playerRouteTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 260 * time.Millisecond,
		Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
		Oklab:    true,
	},
	ExitDuration: 180 * time.Millisecond,
	ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
	Opacity:      true,
	Pose:         true,
}

var mobilePlayerRouteTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  360 * time.Millisecond,
			Bounce:    0.08,
			Precision: 0.008,
		},
		Oklab: true,
	},
	Opacity: true,
	Pose:    true,
	Radius:  true,
}

// mobilePlayerCardExpandTransition uses Apple-style non-linear spring physics
// (fast initial impulse with silky deceleration and crisp Precision=0.008 so
// the exit layer unmounts promptly at ~380ms instead of lingering sub-pixel)
// for both card-to-fullscreen expand and fullscreen-to-card collapse.
var mobilePlayerCardExpandTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  360 * time.Millisecond,
			Bounce:    0.08,
			Precision: 0.008,
		},
		Oklab: true,
	},
	ClipInset: true,
	Opacity:   true,
	Pose:      true,
}

type playerCardExpandPose struct {
	clip  s.Inset
	dx    float32
	dy    float32
	scale float32
}

// capturePlayerLaunchOrigin records the screen-space bounds of the tapped card/button
// so the embedded player expands directly out of that card and collapses back into it.
func (w *WelcomeWindow) capturePlayerLaunchOrigin(el ui.Element, radius float32) {
	if w == nil || !el.Valid() {
		return
	}
	w.capturePlayerLaunchRect(el.Bounds(), viewportSizePeek(), radius)
}

func (w *WelcomeWindow) capturePlayerLaunchRect(rect ui.Rect, winSize ui.Size, radius float32) {
	if w == nil || rect.W <= 4 || rect.H <= 4 || winSize.Width <= 0 || winSize.Height <= 0 {
		return
	}
	if radius <= 0 {
		radius = 12
	}
	w.playerMu.Lock()
	w.pendingPlayerOrigin = playerLaunchOrigin{
		rect:     rect,
		winSize:  winSize,
		radius:   radius,
		captured: time.Now(),
	}
	w.playerMu.Unlock()
}

func (w *WelcomeWindow) activePlayerOriginSnapshot() playerLaunchOrigin {
	w.playerMu.RLock()
	defer w.playerMu.RUnlock()
	return w.activePlayerOrigin
}

func computePlayerCardExpandPose(origin playerLaunchOrigin, curSize ui.Size) (playerCardExpandPose, bool) {
	if origin.rect.W <= 4 || origin.rect.H <= 4 || curSize.Width <= 0 || curSize.Height <= 0 {
		return playerCardExpandPose{}, false
	}
	origW := origin.winSize.Width
	origH := origin.winSize.Height
	if origW <= 0 || origH <= 0 {
		origW, origH = curSize.Width, curSize.Height
	}
	// If orientation flipped between open and close (e.g. portrait -> landscape),
	// fall back to a centered transition rather than collapsing to a mismatched corner.
	if (origW >= origH) != (curSize.Width >= curSize.Height) {
		return playerCardExpandPose{}, false
	}

	sx := curSize.Width / origW
	sy := curSize.Height / origH
	x1 := origin.rect.X * sx
	y1 := origin.rect.Y * sy
	x2 := (origin.rect.X + origin.rect.W) * sx
	y2 := (origin.rect.Y + origin.rect.H) * sy

	x1 = max(float32(0), min(curSize.Width-16, x1))
	y1 = max(float32(0), min(curSize.Height-16, y1))
	x2 = max(x1+16, min(curSize.Width, x2))
	y2 = max(y1+16, min(curSize.Height, y2))

	cardW := x2 - x1
	cardH := y2 - y1
	cx := (x1 + x2) / 2
	cy := (y1 + y2) / 2

	// Choose a natural zoom scale >= max(cardW/curW, cardH/curH) so the pre-scale
	// centered clip rect stays strictly inside the viewport while the scaled &
	// translated frame aligns pixel-exact with the tapped card on all 4 edges.
	minScale := max(cardW/curSize.Width, cardH/curSize.Height)
	scale0 := max(float32(0.68), min(float32(0.86), max(minScale, float32(0.72))))
	if scale0 < minScale {
		scale0 = min(float32(1), minScale)
	}

	unscaledW := min(curSize.Width, cardW/scale0)
	unscaledH := min(curSize.Height, cardH/scale0)
	insetX := max(float32(0), (curSize.Width-unscaledW)/2)
	insetY := max(float32(0), (curSize.Height-unscaledH)/2)

	rad := origin.radius
	if rad <= 0 {
		rad = 12
	}

	return playerCardExpandPose{
		clip: s.Inset{
			Top:    insetY,
			Bottom: insetY,
			Left:   insetX,
			Right:  insetX,
			Radius: rad / scale0,
		},
		dx:    cx - curSize.Width/2,
		dy:    cy - curSize.Height/2,
		scale: scale0,
	}, true
}

func playerRouteMotion(mobile bool) (tr *ui.Transition, enterAttr, exitAttr s.Attr) {
	if mobile {
		return mobilePlayerRouteTransition,
			s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(48), s.Radius(24)),
			s.Exit(s.Opacity(0), s.Scale(0.94), s.Y(48), s.Radius(24))
	}
	return playerRouteTransition,
		s.Enter(s.Opacity(0), s.Y(18)),
		s.Exit(s.Opacity(0), s.Y(18))
}

func playerRouteMotionWithOrigin(mobile bool, origin playerLaunchOrigin, curSize ui.Size) (tr *ui.Transition, enterAttr, exitAttr s.Attr, usedOrigin bool) {
	if mobile {
		if pose, ok := computePlayerCardExpandPose(origin, curSize); ok {
			edge := s.Of(
				s.X(pose.dx),
				s.Y(pose.dy),
				s.Scale(pose.scale),
				s.ClipInset(pose.clip),
				s.Opacity(0),
			)
			return mobilePlayerCardExpandTransition,
				s.Enter(edge),
				s.Exit(edge),
				true
		}
	}
	tr, enterAttr, exitAttr = playerRouteMotion(mobile)
	return tr, enterAttr, exitAttr, false
}

// ActivePlayerRoute returns the current route owner, including while minimized.
// Closing releases ownership immediately, before the view finishes animating.
func (w *WelcomeWindow) ActivePlayerRoute() PlayerRouteHost {
	w.playerMu.RLock()
	defer w.playerMu.RUnlock()
	return w.playerHost
}

// OpenPlayer mounts host as the full-screen embedded Player Route inside WelcomeWindow.
// On iOS native tabs, it renders directly in-tab at ZIndex(20) covering the full screen
// while hiding UIKit's native UITabBar via mobilebridge.SetTabBarHidden.
func (w *WelcomeWindow) OpenPlayer(host PlayerRouteHost) {
	if host == nil {
		return
	}
	w.playerMu.Lock()
	w.playerHost = host
	if !w.pendingPlayerOrigin.captured.IsZero() && time.Since(w.pendingPlayerOrigin.captured) <= playerOriginFreshWindow {
		w.activePlayerOrigin = w.pendingPlayerOrigin
	} else {
		w.activePlayerOrigin = playerLaunchOrigin{}
	}
	w.pendingPlayerOrigin = playerLaunchOrigin{}
	w.playerMu.Unlock()
	w.pushNativePlayerWindow(host)
	w.poster.post(func() {
		w.playerOpen.Set(true)
		w.playerMinimized.Set(false)
		w.playerRev.Set(w.playerRev.Peek() + 1)
	})
}

// MinimizePlayer collapses the full-screen embedded Player Route into the
// persistent Cupertino MiniPlayer bar while keeping playback active.
func (w *WelcomeWindow) MinimizePlayer() {
	if w.ActivePlayerRoute() == nil {
		return
	}
	w.popNativePlayerWindow(true)
	w.poster.post(func() {
		if w.playerOpen.Peek() {
			w.playerMinimized.Set(true)
		}
	})
}

// RestorePlayer expands a minimized embedded player back to full-screen route.
func (w *WelcomeWindow) RestorePlayer() {
	host := w.ActivePlayerRoute()
	if host == nil {
		return
	}
	w.pushNativePlayerWindow(host)
	w.poster.post(func() {
		if w.playerOpen.Peek() {
			w.playerMinimized.Set(false)
		}
	})
}

// ClosePlayer dismisses the embedded Player Route and notifies the host to shut down playback.
func (w *WelcomeWindow) ClosePlayer() {
	w.playerMu.Lock()
	host := w.playerHost
	w.playerHost = nil
	w.playerMu.Unlock()
	w.popNativePlayerWindow(false)
	w.poster.post(func() {
		// Do not bump playerRev on close so the mounted player view stays intact
		// while ui.Show plays its exit transition instead of flashing blank black.
		w.playerOpen.Set(false)
		w.playerMinimized.Set(false)
	})
	if host != nil {
		host.ClosePlayerRoute()
	}
}

// DetachPlayer clears an embedded player route without triggering ClosePlayerRoute
// (used when playback closes externally or shuts down on its own).
func (w *WelcomeWindow) DetachPlayer(host PlayerRouteHost) {
	w.playerMu.Lock()
	if host != nil && w.playerHost != host {
		w.playerMu.Unlock()
		return
	}
	w.playerHost = nil
	w.playerMu.Unlock()
	w.popNativePlayerWindow(false)
	w.poster.post(func() {
		w.playerOpen.Set(false)
		w.playerMinimized.Set(false)
	})
}

// HasActivePlayer reports whether an embedded player session is open (full-screen or minimized).
func (w *WelcomeWindow) HasActivePlayer() bool {
	return w.playerOpen != nil && w.playerOpen.Peek() && w.ActivePlayerRoute() != nil
}

// IsPlayerFullScreen reports whether the embedded Player Route currently covers the window.
func (w *WelcomeWindow) IsPlayerFullScreen() bool {
	return w.HasActivePlayer() && w.playerMinimized != nil && !w.playerMinimized.Peek()
}

// IsPlayerMinimized reports whether the embedded Player Route is collapsed into the MiniPlayer bar.
func (w *WelcomeWindow) IsPlayerMinimized() bool {
	return w.HasActivePlayer() && w.playerMinimized != nil && w.playerMinimized.Peek()
}

const urlDialogScope = "tv-url-dialog"

// OpenInlineURLDialog opens an in-window URL playback sheet for single-window platforms.
func (w *WelcomeWindow) OpenInlineURLDialog(onOpen func(rawURL string, enqueue bool)) {
	w.playerMu.Lock()
	w.openURLCallback = onOpen
	w.playerMu.Unlock()
	w.poster.post(func() {
		w.openURLInput.Set("")
		w.openURLModalOpen.Set(true)
	})
}

func (w *WelcomeWindow) closeInlineURLDialog() {
	w.openURLModalOpen.Set(false)
}

func (w *WelcomeWindow) submitInlineURL(enqueue bool) {
	raw := strings.TrimSpace(w.openURLInput.Peek())
	if raw == "" {
		return
	}
	w.closeInlineURLDialog()
	w.playerMu.RLock()
	cb := w.openURLCallback
	w.playerMu.RUnlock()
	if cb != nil {
		cb(raw, enqueue)
		return
	}
	if w.OnOpenURL != nil {
		w.OnOpenURL(raw)
	}
}

func formatMiniPlayerClock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	total := int(sec + 0.5)
	h := total / 3600
	m := (total % 3600) / 60
	ss := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, ss)
	}
	return fmt.Sprintf("%d:%02d", m, ss)
}

func (w *WelcomeWindow) renderPlayerRouteOverlay() {
	ui.Show(func() bool {
		return w.playerOpen.Get() && !w.playerMinimized.Get()
	}, func() {
		mobile := platform.IsMobile() || isCompactLayoutPeek()
		origin := w.activePlayerOriginSnapshot()
		tr, enterAttr, exitAttr, usedOrigin := playerRouteMotionWithOrigin(mobile, origin, viewportSizePeek())
		mountedHost := w.ActivePlayerRoute()
		boxStyle := []s.Attr{
			s.Position(s.Absolute),
			s.ZIndex(20),
			s.Background(s.RGB(0, 0, 0)),
			s.Radius(0),
			s.Overflow(s.Clip),
			ui.Animate(tr),
			enterAttr,
			exitAttr,
			s.Dynamic(func() s.Attr {
				return fullBleedSafeAreaAttr(viewportSafeArea())
			}),
		}
		if usedOrigin {
			boxStyle = append(boxStyle, s.ClipInset(s.Inset{}))
		}
		ui.Box().
			Label("Welcome Player Route").
			Style(boxStyle...).Children(func() {
			ui.Dynamic(func() {
				_ = w.playerRev.Get()
				host := w.ActivePlayerRoute()
				if host != nil {
					mountedHost = host
				} else {
					host = mountedHost
				}
				if host == nil {
					return
				}
				host.EmbeddedView()()
			})
		})
	})
}

func (w *WelcomeWindow) renderMiniPlayerBar(colors func() studio.Colors) {
	if platform.IsMobile() {
		return
	}
	ui.Show(func() bool {
		return w.playerOpen.Get() && w.playerMinimized.Get()
	}, func() {
		ui.Dynamic(func() {
			_ = w.playerRev.Get()
			host := w.ActivePlayerRoute()
			if host == nil {
				return
			}
			snapSig := ui.NewSignal(host.PlayerSnapshot())
			unsub := host.WatchSnapshot(func() {
				snap := host.PlayerSnapshot()
				w.poster.post(func() {
					snapSig.Set(snap)
				})
			})
			ui.OnCleanup(unsub)

			dragY := ui.NewSignal(float32(0))
			dragging := ui.NewSignal(false)

			pill := ui.Box().
				Label("Welcome MiniPlayer Bar").
				Style(
					s.Position(s.Absolute),
					s.ZIndex(14),
					s.Overflow(s.Clip),
					s.Radius(16),
					s.BorderWidth(1),
					ui.Animate(playerRouteTransition),
					s.Enter(s.Opacity(0), s.Y(14)),
					s.Exit(s.Opacity(0), s.Y(14)),
					s.Dynamic(func() s.Attr {
						sc := colors()
						bg := s.RGBA(24, 26, 32, 0.94)
						border := s.RGBA(255, 255, 255, 0.14)
						shadow := s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.42)}
						if !sc.Dark {
							bg = s.RGBA(255, 255, 255, 0.96)
							border = s.RGBA(15, 23, 42, 0.10)
							shadow = s.BoxShadow{Y: 8, Blur: 22, Color: s.RGBA(15, 23, 42, 0.14)}
						}
						var attrs []s.Attr
						if isCompactLayout() {
							vw := viewportWidth()
							padX := compactPagePadXForWidth(vw)
							if isFoldableUnfoldedPortrait() && vw > 560 {
								// iPhone Duo unfolded portrait (669×951): sleek centered floating MiniPlayer pill.
								padX = max(padX, (vw-520)/2)
							}
							attrs = append(attrs,
								s.Left(padX),
								s.Right(padX),
								s.Bottom(bottomNavTotalHeight()+10),
								s.Height(62),
								s.Background(bg),
								s.BorderColor(border),
								s.Shadow(shadow),
							)
						} else {
							rightOff := currentRailRightOffset() + 20
							attrs = append(attrs,
								s.Right(rightOff),
								s.Bottom(bottomNavTotalHeight()+20),
								s.Width(352),
								s.Height(62),
								s.Background(bg),
								s.BorderColor(border),
								s.Shadow(shadow),
							)
						}
						if dy := dragY.Get(); dy != 0 {
							attrs = append(attrs, s.Y(dy))
						}
						return s.Of(attrs...)
					}),
				)
			attachMiniPlayerSwipe(pill, dragY, dragging, w.RestorePlayer, w.ClosePlayer)
			pill.Children(func() {
				ui.Column().
					Style(s.Width(s.Fill), s.Height(s.Fill)).
					Children(func() {
						ui.Row().
							Style(
								s.Grow(1),
								s.Width(s.Fill),
								s.Padding(0, 6, 0, 10),
								s.Align(s.Center),
								s.Gap(8),
							).Children(func() {
							// Crisp artwork / playback-mode icon tile on leading edge.
							ui.Box().
								Role(ui.RoleNone).
								Label("MiniPlayer Art Tile").
								Style(
									s.Width(38),
									s.Height(38),
									s.Radius(10),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Dynamic(func() s.Attr {
										sc := colors()
										return s.Background(sc.Brand.Alpha(0.14))
									}),
								).Children(func() {
								ui.DynamicOn(func() bool { return snapSig.Get().AudioOnly }, func(audioOnly bool) {
									iconName := "film"
									if audioOnly {
										iconName = "music"
									}
									welcomeLineIcon(iconName, 17, 1.85, func(bool) s.Color { return colors().Brand })
								})
							})

							// Tapping the track title area restores the full-screen Player Route.
							ui.ButtonBase().
								Label("Restore Player").
								OnClick(w.RestorePlayer).
								Style(
									s.Grow(1),
									s.MinWidth(0),
									s.Height(s.Fill),
									s.Direction(s.Vertical),
									s.Align(s.Start),
									s.Justify(s.Center),
									s.Gap(2),
									s.Background(s.Transparent),
									s.Cursor(s.CursorPointer),
								).Children(func() {
								ui.Text(func() string {
									title := strings.TrimSpace(snapSig.Get().Title)
									if title == "" {
										return "BeePlayer"
									}
									return title
								}).Style(
									s.FontSize(13.5),
									s.FontWeight(s.Semibold),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
								)
								ui.Text(func() string {
									st := snapSig.Get()
									if st.Duration > 0 {
										return fmt.Sprintf("%s / %s", formatMiniPlayerClock(st.Position), formatMiniPlayerClock(st.Duration))
									}
									if st.Subtitle != "" {
										return st.Subtitle
									}
									if st.Playing {
										return i18n.T("welcome.badge.playing")
									}
									return i18n.T("win.inspector.state.paused")
								}).Style(
									s.FontSize(11.5),
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
							})

							// Play / Pause control button (full 44×44 DIP touch hit target).
							ui.ButtonBase().
								Label("MiniPlayer Play Pause").
								OnClick(func() {
									mobileHapticSelection()
									host.TogglePlayPause()
								}).
								Style(
									s.Width(44),
									s.Height(44),
									s.Radius(22),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										sc := colors()
										return s.Of(
											s.Background(sc.Brand.Alpha(0.16)),
											s.TextColor(sc.Brand),
										)
									}),
								).Children(func() {
								ui.DynamicOn(func() bool { return snapSig.Get().Playing }, func(playing bool) {
									name := "play"
									if playing {
										name = "pause"
									}
									welcomeLineIcon(name, 17, 2.0, func(bool) s.Color { return colors().Brand })
								})
							})

							// Close player button (44×44 touch target on compact/mobile).
							ui.ButtonBase().
								Label("MiniPlayer Close").
								OnClick(w.ClosePlayer).
								Style(
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
									s.Background(s.Transparent),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										sz := float32(36)
										if isCompactLayout() || platform.IsMobile() {
											sz = 44
										}
										return s.Of(s.Width(sz), s.Height(sz), s.Radius(sz/2))
									}),
								).Children(func() {
								welcomeLineIcon("x", 15, 1.9, func(dark bool) s.Color { return studio.MutedIconColor(dark) })
							})
						})

						// Subtle hairline progress bar along bottom edge.
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.Height(2.5),
								s.Dynamic(func() s.Attr {
									return s.Background(colors().TextMuted.Alpha(0.20))
								}),
							).Children(func() {
							ui.Box().
								Role(ui.RoleNone).
								Style(
									s.Height(s.Fill),
									s.Dynamic(func() s.Attr {
										st := snapSig.Get()
										pct := float32(0)
										if st.Duration > 0 && st.Position > 0 {
											pct = min(float32(100), float32(st.Position/st.Duration*100))
										}
										return s.Of(
											s.Width(s.Percent(pct)),
											s.Background(colors().Brand),
										)
									}),
								)
						})
					})
			})
		})
	})
}

func (w *WelcomeWindow) bindTVURLInput(inp *ui.TextInputElement, colors func() studio.Colors) {
	if !w.isBigScreenPeek() {
		return
	}
	w.registerTVInput(urlDialogScope, "url", inp, w.openURLInput, false, nil)
	inp.Element.AutoFocus(ui.FocusOptions{FocusVisible: true})
	inp.Style(s.Dynamic(func() s.Attr {
		tk := w.layoutTokens()
		return s.Of(s.Height(tk.Chrome.SearchHeight), s.FontSize(tk.Type.Body),
			s.Focused(s.BorderWidth(tk.Focus.RingWidth), s.BorderColor(bigScreenFocusRingColor(colors()))))
	}))
	w.bindTVControlArrows(inp.Element)
	inp.OnTextKey(func(k ui.TextKey) bool {
		if k.Mods != 0 || !w.isBigScreenPeek() {
			return false
		}
		switch k.Key {
		case ui.KeyEscape:
			w.keyboardBack()
			return true
		case ui.KeyDown:
			return w.dispatchTVInput(gamepad.Event{Action: gamepad.ActionDown, Device: w.InputDevice(), Pressed: true}, true)
		}
		return false
	})
}

func (w *WelcomeWindow) renderInlineOpenURLModal(colors func() studio.Colors) {
	sheet := func() {
		dragY := ui.NewSignal(float32(0))
		draggingY := ui.NewSignal(false)

		backdrop := ui.Box().
			Label("Inline Open URL Backdrop").
			OnClick(w.closeInlineURLDialog).
			Style(
				s.Position(s.Absolute),
				s.ZIndex(25),
				s.Background(s.RGBA(0, 0, 0, 0.52)),
				s.Dynamic(func() s.Attr {
					safe := viewportSafeArea()
					sz := viewportSize()
					pl := SplitSafeModalPlacement(viewportReserved(), sz.Width, sz.Height)
					bleed := fullBleedSafeAreaAttr(safe)
					compact := !w.isBigScreen() && isCompactLayout()
					if compact {
						topPad := max(safe.Top+24, pl.Top+12)
						bottomPad := pl.Bottom
						leftPad := max(safe.Left, pl.Left)
						rightPad := max(safe.Right, pl.Right)
						return s.Of(
							bleed,
							s.Align(s.Stretch),
							s.Justify(s.End),
							s.Padding(topPad, rightPad, bottomPad, leftPad),
						)
					}
					padTop := max(safe.Top+16, pl.Top+16)
					padBottom := max(safe.Bottom+16, pl.Bottom+16)
					padLeft := max(safe.Left+16, pl.Left+16)
					padRight := max(safe.Right+16, pl.Right+16)
					return s.Of(
						bleed,
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Padding(padTop, padRight, padBottom, padLeft),
					)
				}),
			)
		if w.isBigScreenPeek() {
			backdrop.Modal()
		}
		backdrop.Children(func() {
			dialog := ui.Column().
				Label("Inline Open URL Dialog").
				OnClick(func() {}).
				Style(
					s.BorderWidth(1),
					s.Gap(16),
					s.Dynamic(func() s.Attr {
						sc := colors()
						safe := viewportSafeArea()
						compact := !w.isBigScreen() && isCompactLayout()
						var attrs []s.Attr
						if compact {
							attrs = append(attrs,
								s.Width(s.Fill),
								s.Radius(20, 20, 0, 0),
								s.Padding(4, 20, max(float32(20), safe.Bottom+16), 20),
								s.Background(sc.CardBg),
								s.BorderColor(sc.CardBorder),
							)
						} else if w.isBigScreen() {
							attrs = append(attrs,
								s.Width(clampedModalWidth(680)), s.Radius(24), s.Padding(32), s.Gap(24),
								s.Background(sc.CardBg), s.BorderColor(sc.CardBorder),
							)
						} else {
							attrs = append(attrs,
								s.Width(clampedModalWidth(440)),
								s.Radius(18),
								s.Padding(20),
								s.Background(sc.CardBg),
								s.BorderColor(sc.CardBorder),
							)
						}
						if dy := dragY.Get(); dy != 0 {
							attrs = append(attrs, s.Y(dy))
						}
						return s.Of(attrs...)
					}),
				)
			dialog.Children(func() {
				// Cupertino drag grabber pill on compact/mobile OpenURL bottom sheet.
				ui.Show(func() bool { return !w.isBigScreen() && (isCompactLayout() || platform.IsMobile()) }, func() {
					renderSheetGrabber("Open URL Grabber", colors, dragY, draggingY, w.closeInlineURLDialog)
				})

				titleRow := ui.Box().Style(s.Width(s.Fill)).Children(func() {
					ui.Text(i18n.T("welcome.action.openURL")).Style(
						s.FontSize(17),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr {
							if tk := w.layoutTokens(); tk.BigScreen {
								return s.Of(s.FontSize(tk.Type.SectionTitle), s.TextColor(colors().TextPrimary))
							}
							return s.TextColor(colors().TextPrimary)
						}),
					)
				})
				attachSheetSwipeDown(titleRow, dragY, draggingY, w.closeInlineURLDialog)

				ui.Text(i18n.T("welcome.openURL.hint")).Style(
					s.FontSize(13),
					s.LineHeight(1.45),
					s.Dynamic(func() s.Attr {
						if tk := w.layoutTokens(); tk.BigScreen {
							return s.Of(s.FontSize(tk.Type.Body), s.TextColor(colors().TextSecondary))
						}
						return s.TextColor(colors().TextSecondary)
					}),
				)

				inp := ui.TextInput(w.openURLInput)
				inp.Label("Open URL Input").
					Placeholder("https://example.com/stream.m3u8").
					OnKey(func(ev ui.KeyEvent) bool {
						if ev.Key == ui.KeyEnter {
							w.submitInlineURL(false)
							return true
						}
						return false
					}).
					Style(
						s.Width(s.Fill),
						s.Height(44),
						studio.InputStyle(colors),
					)
				w.bindTVURLInput(inp, colors)

				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Justify(s.End),
						s.Align(s.Center),
						s.Gap(10),
					).Children(func() {
					labelSize := s.Dynamic(func() s.Attr {
						if tk := w.layoutTokens(); tk.BigScreen {
							return s.FontSize(tk.Type.Control)
						}
						return s.FontSize(13.5)
					})
					cancel := ui.ButtonBase().
						Label("Cancel Open URL").
						OnClick(w.closeInlineURLDialog).
						Style(
							s.Padding(0, 16),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								sc := colors()
								h := float32(38)
								if isCompactLayout() || platform.IsMobile() {
									h = 44
								}
								return s.Of(
									s.Height(h),
									s.MinWidth(44),
									s.Background(sc.HoverBg),
									s.TextColor(sc.TextPrimary),
								)
							}),
						).Children(func() {
						ui.Text(i18n.T("common.cancel")).Style(labelSize, s.FontWeight(s.Medium))
					})

					play := ui.ButtonBase().
						Label("Play URL").
						OnClick(func() { w.submitInlineURL(false) }).
						Style(
							s.Padding(0, 18),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								h := float32(38)
								if isCompactLayout() || platform.IsMobile() {
									h = 44
								}
								return s.Of(
									s.Height(h),
									s.MinWidth(44),
									s.Background(colors().Brand),
									s.TextColor(s.RGB(255, 255, 255)),
								)
							}),
						).Children(func() {
						ui.Text(i18n.T("common.play")).Style(labelSize, s.FontWeight(s.Semibold))
					})
					if w.isBigScreenPeek() {
						w.registerFocusElement(urlDialogScope, "cancel", cancel, false, w.closeInlineURLDialog)
						w.registerFocusElement(urlDialogScope, "play", play, false, func() { w.submitInlineURL(false) })
						for _, button := range []ui.Element{cancel, play} {
							button.OnKey(w.tvKey).Style(s.Dynamic(func() s.Attr {
								tk := w.layoutTokens()
								return s.Of(s.Height(tk.Chrome.SearchHeight), s.MinWidth(160),
									studio.BigScreenFocusPillAttr(colors(), tk))
							}))
						}
						// Keep Play below the center of the input for a single Down press.
						play.Style(s.Grow(1))
					}
				})
			})
		})
	}
	ui.Show(w.openURLModalOpen.Get, func() {
		// A modal layer traps keyboard focus and returns it to the exact
		// opener, including a sidebar button or an active player control.
		if w.isBigScreenPeek() {
			ui.Overlay(sheet)
		} else {
			sheet()
		}
	})
}
