package welcome

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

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

func (w *WelcomeWindow) playerRouteHost() PlayerRouteHost {
	w.playerMu.RLock()
	defer w.playerMu.RUnlock()
	return w.playerHost
}

// OpenPlayer mounts host as the full-screen embedded Player Route inside WelcomeWindow.
func (w *WelcomeWindow) OpenPlayer(host PlayerRouteHost) {
	if host == nil {
		return
	}
	w.playerMu.Lock()
	w.playerHost = host
	w.playerMu.Unlock()
	w.poster.post(func() {
		w.playerOpen.Set(true)
		w.playerMinimized.Set(false)
		w.playerRev.Set(w.playerRev.Peek() + 1)
	})
}

// MinimizePlayer collapses the full-screen embedded Player Route into the
// persistent Cupertino MiniPlayer bar while keeping playback active.
func (w *WelcomeWindow) MinimizePlayer() {
	if w.playerRouteHost() == nil {
		return
	}
	w.poster.post(func() {
		if w.playerOpen.Peek() {
			w.playerMinimized.Set(true)
		}
	})
}

// RestorePlayer expands a minimized embedded player back to full-screen route.
func (w *WelcomeWindow) RestorePlayer() {
	if w.playerRouteHost() == nil {
		return
	}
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
	w.poster.post(func() {
		w.playerOpen.Set(false)
		w.playerMinimized.Set(false)
		w.playerRev.Set(w.playerRev.Peek() + 1)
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
	w.poster.post(func() {
		w.playerOpen.Set(false)
		w.playerMinimized.Set(false)
		w.playerRev.Set(w.playerRev.Peek() + 1)
	})
}

// HasActivePlayer reports whether an embedded player session is open (full-screen or minimized).
func (w *WelcomeWindow) HasActivePlayer() bool {
	return w.playerOpen != nil && w.playerOpen.Peek() && w.playerRouteHost() != nil
}

// IsPlayerFullScreen reports whether the embedded Player Route currently covers the window.
func (w *WelcomeWindow) IsPlayerFullScreen() bool {
	return w.HasActivePlayer() && w.playerMinimized != nil && !w.playerMinimized.Peek()
}

// IsPlayerMinimized reports whether the embedded Player Route is collapsed into the MiniPlayer bar.
func (w *WelcomeWindow) IsPlayerMinimized() bool {
	return w.HasActivePlayer() && w.playerMinimized != nil && w.playerMinimized.Peek()
}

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
	w.openURLModalOpen.Set(false)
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
		ui.Box().
			Label("Welcome Player Route").
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(20),
				s.Background(s.RGB(0, 0, 0)),
				s.Overflow(s.Clip),
				ui.Animate(playerRouteTransition),
				s.Enter(s.Opacity(0), s.Y(18)),
				s.Exit(s.Opacity(0), s.Y(18)),
			).Children(func() {
			ui.Dynamic(func() {
				_ = w.playerRev.Get()
				host := w.playerRouteHost()
				if host == nil {
					return
				}
				host.EmbeddedView()()
			})
		})
	})
}

func (w *WelcomeWindow) renderMiniPlayerBar(colors func() studio.Colors) {
	ui.Show(func() bool {
		return w.playerOpen.Get() && w.playerMinimized.Get()
	}, func() {
		ui.Dynamic(func() {
			_ = w.playerRev.Get()
			host := w.playerRouteHost()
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

			ui.Box().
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
						if !sc.Dark {
							bg = s.RGBA(255, 255, 255, 0.95)
							border = s.RGBA(15, 23, 42, 0.10)
						}
						if isCompactLayout() {
							padX := compactPagePadXForWidth(viewportWidth())
							return s.Of(
								s.Left(padX),
								s.Right(padX),
								s.Bottom(bottomNavTotalHeight()+10),
								s.Height(58),
								s.Background(bg),
								s.BorderColor(border),
							)
						}
						return s.Of(
							s.Right(20),
							s.Bottom(20),
							s.Width(340),
							s.Height(60),
							s.Background(bg),
							s.BorderColor(border),
						)
					}),
				).Children(func() {
				ui.Column().
					Style(s.Width(s.Fill), s.Height(s.Fill)).
					Children(func() {
						ui.Row().
							Style(
								s.Grow(1),
								s.Width(s.Fill),
								s.Padding(0, 10, 0, 14),
								s.Align(s.Center),
								s.Gap(10),
							).Children(func() {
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
										return welcomeText("Playing", "正在播放")
									}
									return welcomeText("Paused", "已暂停")
								}).Style(
									s.FontSize(11.5),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
							})

							// Play / Pause control button.
							ui.ButtonBase().
								Label("MiniPlayer Play Pause").
								OnClick(host.TogglePlayPause).
								Style(
									s.Width(36),
									s.Height(36),
									s.Radius(18),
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
									welcomeLineIcon(name, 16, 2.0, func(bool) s.Color { return colors().Brand })
								})
							})

							// Close player button.
							ui.ButtonBase().
								Label("MiniPlayer Close").
								OnClick(w.ClosePlayer).
								Style(
									s.Width(32),
									s.Height(32),
									s.Radius(16),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
									s.Background(s.Transparent),
									s.Cursor(s.CursorPointer),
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

func (w *WelcomeWindow) renderInlineOpenURLModal(colors func() studio.Colors) {
	ui.Show(w.openURLModalOpen.Get, func() {
		ui.Box().
			Label("Inline Open URL Backdrop").
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(25),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Padding(16),
				s.Background(s.RGBA(0, 0, 0, 0.52)),
			).Children(func() {
			ui.Column().
				Label("Inline Open URL Dialog").
				Style(
					s.Radius(18),
					s.BorderWidth(1),
					s.Padding(20),
					s.Gap(16),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.Width(clampedModalWidth(440)),
							s.Background(sc.CardBg),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Text(i18n.T("welcome.action.openURL")).Style(
					s.FontSize(17),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)

				ui.Text(welcomeText(
					"Enter a video or audio stream URL (HTTP, HLS .m3u8, RTSP, WebDAV, SMB).",
					"输入视频或音频链接（支持 HTTP、HLS .m3u8、RTSP、WebDAV、SMB）。",
				)).Style(
					s.FontSize(13),
					s.LineHeight(1.45),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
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
						s.Height(42),
						studio.InputStyle(colors),
					)

				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Justify(s.End),
						s.Align(s.Center),
						s.Gap(10),
					).Children(func() {
					ui.ButtonBase().
						Label("Cancel Open URL").
						OnClick(w.closeInlineURLDialog).
						Style(
							s.Height(38),
							s.Padding(0, 16),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								sc := colors()
								return s.Of(
									s.Background(sc.HoverBg),
									s.TextColor(sc.TextPrimary),
								)
							}),
						).Children(func() {
						ui.Text(welcomeText("Cancel", "取消")).Style(s.FontSize(13.5), s.FontWeight(s.Medium))
					})

					ui.ButtonBase().
						Label("Play URL").
						OnClick(func() { w.submitInlineURL(false) }).
						Style(
							s.Height(38),
							s.Padding(0, 18),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								return s.Of(
									s.Background(colors().Brand),
									s.TextColor(s.RGB(255, 255, 255)),
								)
							}),
						).Children(func() {
						ui.Text(welcomeText("Play", "播放")).Style(s.FontSize(13.5), s.FontWeight(s.Semibold))
					})
				})
			})
		})
	})
}
