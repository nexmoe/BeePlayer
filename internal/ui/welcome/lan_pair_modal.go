package welcome

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// SetLANPairCallbacks configures the handlers invoked by the LAN phone pairing
// web companion (AddSource, Cast, DiagnosticLogs).
func (w *WelcomeWindow) SetLANPairCallbacks(cb tvcontrol.LANPairCallbacks) {
	w.lanPairMu.Lock()
	w.lanPairCallbacks = cb
	w.lanPairMu.Unlock()
}

func (w *WelcomeWindow) resolveLANPairCallbacks() tvcontrol.LANPairCallbacks {
	if w.OnLANPairCallbacks != nil {
		return w.OnLANPairCallbacks()
	}
	w.lanPairMu.Lock()
	cb := w.lanPairCallbacks
	w.lanPairMu.Unlock()
	return cb
}

// OpenLANPairModal starts a LANPairServer session and opens the QR pairing modal.
// If a phone adds a source, casts a URL, or downloads logs, the modal shows live feedback.
func (w *WelcomeWindow) OpenLANPairModal() (tvcontrol.PairingInfo, error) {
	w.stopLANPairServer()

	base := w.resolveLANPairCallbacks()
	wrapped := tvcontrol.LANPairCallbacks{
		AddSource: func(ctx context.Context, src tvcontrol.MediaSource) error {
			if base.AddSource == nil {
				err := fmt.Errorf("source handler unavailable")
				w.recordLANPairEvent(welcomeText("Source failed: handler unavailable", "添加片源失败：未配置处理器"))
				return err
			}
			if err := base.AddSource(ctx, src); err != nil {
				w.recordLANPairEvent(welcomeText("Failed to add source: "+err.Error(), "添加片源失败："+err.Error()))
				return err
			}
			name := strings.TrimSpace(src.Name)
			if name == "" {
				name = string(src.Protocol)
			}
			w.recordLANPairEvent(welcomeText("Added source: "+name, "已添加片源："+name))
			w.Refresh()
			return nil
		},
		Cast: func(ctx context.Context, rawURL string) error {
			if base.Cast != nil {
				if err := base.Cast(ctx, rawURL); err != nil {
					w.recordLANPairEvent(welcomeText("Cast failed: "+err.Error(), "投送播放失败："+err.Error()))
					return err
				}
			} else {
				w.poster.post(func() { w.playURL(rawURL) })
			}
			w.recordLANPairEvent(welcomeText("Cast URL received: "+rawURL, "已收到投送链接："+rawURL))
			return nil
		},
		DiagnosticLogs: func(ctx context.Context) (io.ReadCloser, error) {
			if base.DiagnosticLogs == nil {
				return nil, fmt.Errorf("diagnostic logs unavailable")
			}
			rc, err := base.DiagnosticLogs(ctx)
			if err != nil {
				w.recordLANPairEvent(welcomeText("Log export failed: "+err.Error(), "导出日志失败："+err.Error()))
				return nil, err
			}
			w.recordLANPairEvent(welcomeText("Diagnostic logs downloaded by phone", "手机已下载诊断日志"))
			return rc, nil
		},
	}

	factory := w.lanPairServerFactory
	if factory == nil {
		factory = tvcontrol.NewLANPairServer
	}
	srv := factory(wrapped)
	info, err := srv.Start()
	if err != nil {
		_ = srv.Close()
		w.poster.post(func() {
			w.lanPairInfo.Set(tvcontrol.PairingInfo{})
			w.lanPairErr.Set(err.Error())
			w.lanPairStatus.Set("")
			w.lanPairEvents.Set(nil)
			w.lanPairOpen.Set(true)
		})
		return tvcontrol.PairingInfo{}, err
	}

	w.lanPairMu.Lock()
	w.lanPairServer = srv
	w.lanPairMu.Unlock()

	w.poster.post(func() {
		w.lanPairInfo.Set(info)
		w.lanPairErr.Set("")
		w.lanPairStatus.Set(welcomeText("Waiting for phone on the same Wi-Fi…", "等待同一局域网下的手机扫码连接…"))
		w.lanPairEvents.Set(nil)
		w.lanPairOpen.Set(true)
	})
	return info, nil
}

// CloseLANPairModal stops the LAN pairing server and closes the modal.
func (w *WelcomeWindow) CloseLANPairModal() {
	w.stopLANPairServer()
	w.poster.post(func() {
		if w.lanPairOpen != nil && w.lanPairOpen.Peek() {
			w.lanPairOpen.Set(false)
			w.restoreRememberedFocus()
		}
	})
}

func (w *WelcomeWindow) stopLANPairServer() {
	w.lanPairMu.Lock()
	srv := w.lanPairServer
	w.lanPairServer = nil
	w.lanPairMu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// IsLANPairModalOpen reports whether the LAN Phone Pairing modal is open.
func (w *WelcomeWindow) IsLANPairModalOpen() bool {
	return w.lanPairOpen != nil && w.lanPairOpen.Peek()
}

// LANPairInfo returns the active pairing snapshot when a pairing session is live.
func (w *WelcomeWindow) LANPairInfo() (tvcontrol.PairingInfo, bool) {
	if w.lanPairInfo == nil {
		return tvcontrol.PairingInfo{}, false
	}
	info := w.lanPairInfo.Peek()
	return info, info.URL != ""
}

func (w *WelcomeWindow) recordLANPairEvent(msg string) {
	w.poster.post(func() {
		if w.lanPairStatus != nil {
			w.lanPairStatus.Set(msg)
		}
		if w.lanPairEvents != nil {
			prev := w.lanPairEvents.Peek()
			next := append([]string{msg}, prev...)
			if len(next) > 5 {
				next = next[:5]
			}
			w.lanPairEvents.Set(next)
		}
	})
}

// lanPairPIN derives a short, human-scannable 6-character session verification PIN
// from the ephemeral pairing URL token (e.g. "A1B-2C3").
func lanPairPIN(pairURL string) string {
	idx := strings.Index(pairURL, "/pair/")
	if idx < 0 {
		return ""
	}
	rest := strings.Trim(pairURL[idx+len("/pair/"):], "/")
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		rest = rest[:slash]
	}
	if len(rest) < 6 {
		return strings.ToUpper(rest)
	}
	code := strings.ToUpper(rest[:6])
	return code[:3] + "-" + code[3:]
}

func (w *WelcomeWindow) renderLANPairModal(colors func() studio.Colors) {
	ui.Show(func() bool {
		return w.lanPairOpen != nil && w.lanPairOpen.Get()
	}, func() {
		ui.Box().
			Label("LAN Pair Modal Backdrop").
			OnClick(w.CloseLANPairModal).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(27),
				s.Align(s.Center),
				s.Justify(s.Center),
				ui.Animate(auxSheetTransition),
				s.Enter(s.Opacity(0)),
				s.Exit(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					backdrop := s.RGBA(0, 0, 0, 0.64)
					if w.isBigScreen() || w.isReducedGlass() {
						backdrop = s.RGBA(8, 10, 14, 0.82)
					}
					padX := float32(20)
					padY := float32(20)
					if w.isBigScreen() {
						tk := w.scaleTokens()
						padX, padY = tk.OverscanPadX, tk.OverscanPadY
					}
					return s.Of(s.Background(backdrop), s.Padding(padY, padX, padY, padX))
				}),
			).Children(func() {
			ui.Column().
				Label("LAN Pair Modal").
				OnClick(func() {}).
				Style(
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					ui.Animate(auxSheetTransition),
					s.Enter(s.Opacity(0), s.Scale(0.96)),
					s.Exit(s.Opacity(0), s.Scale(0.96)),
					s.Dynamic(func() s.Attr {
						sc := colors()
						big := w.isBigScreen()
						bg := sc.CardBg
						if w.isReducedGlass() && sc.Dark {
							bg = s.RGBA(18, 20, 26, 0.98)
						}
						modalW := clampedModalWidth(640)
						pad := float32(24)
						gap := float32(18)
						if big {
							modalW = clampedModalWidth(820)
							pad = 32
							gap = 24
						}
						return s.Of(
							s.Width(modalW),
							s.Radius(20),
							s.Padding(pad),
							s.Gap(gap),
							s.Background(bg),
							s.BorderColor(sc.CardBorder),
							s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, 0.56)}),
						)
					}),
				).Children(func() {
				// Header
				ui.Row().
					Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).
					Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Text(welcomeText("Pair Phone over Wi-Fi", "手机扫码局域网配对")).
								Label("LAN Pair Title").
								Style(
									s.FontWeight(s.Bold),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										fs := float32(20)
										if w.isBigScreen() {
											fs = 26
										}
										return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
									}),
								)
							ui.Text(welcomeText(
								"Scan with your phone to add SMB/WebDAV/S3/Emby/Jellyfin/Plex sources, cast a URL, or download logs.",
								"手机扫码即可便捷添加 SMB/WebDAV/S3/Emby/Jellyfin/Plex 片源、投送播放链接或下载诊断日志。",
							)).Style(
								s.LineHeight(1.4),
								s.Dynamic(func() s.Attr {
									fs := float32(13)
									if w.isBigScreen() {
										fs = w.scaleTokens().SecondaryFontSize
									}
									return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
								}),
							)
						})

						ui.ButtonBase().
							Label("Close LAN Pair Modal").
							OnClick(w.CloseLANPairModal).
							Style(
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									sc := colors()
									if w.isBigScreen() {
										tk := w.scaleTokens()
										return s.Of(
											s.Height(tk.RowMinHeight),
											s.Padding(0, 22),
											s.Radius(14),
											s.Background(sc.HoverBg),
											s.TextColor(sc.TextPrimary),
											s.BorderWidth(1),
											s.BorderColor(sc.CardBorder),
											bigScreenFocusAttr(sc, tk),
										)
									}
									return s.Of(
										s.Width(34),
										s.Height(34),
										s.Radius(17),
										s.Background(sc.HoverBg),
										s.TextColor(sc.TextPrimary),
									)
								}),
							).Children(func() {
							ui.Show(w.isBigScreen, func() {
								ui.Text(welcomeText("Close", "关闭")).Style(s.FontSize(18), s.FontWeight(s.Semibold))
							}, func() {
								welcomeLineIcon("x", 16, 1.9, studio.PrimaryIconColor)
							})
						})
					})

				// Body: QR code + URL / PIN + live status
				ui.Dynamic(func() {
					errMsg := w.lanPairErr.Get()
					info := w.lanPairInfo.Get()
					if errMsg != "" {
						ui.Column().
							Label("LAN Pair Error").
							Style(
								s.Width(s.Fill),
								s.Padding(16),
								s.Radius(12),
								s.Gap(12),
								s.Dynamic(func() s.Attr {
									sc := colors()
									return s.Of(
										s.Background(sc.Danger.Alpha(0.14)),
										s.BorderWidth(1),
										s.BorderColor(sc.Danger.Alpha(0.35)),
									)
								}),
							).Children(func() {
							ui.Text(errMsg).Style(
								s.Dynamic(func() s.Attr {
									fs := float32(13.5)
									if w.isBigScreen() {
										fs = w.scaleTokens().BodyFontSize
									}
									return s.Of(s.FontSize(fs), s.TextColor(colors().Danger))
								}),
							)
							ui.ButtonBase().
								Label("Retry LAN Pair").
								OnClick(func() { _, _ = w.OpenLANPairModal() }).
								Style(
									s.Padding(0, 20),
									s.Radius(10),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										sc := colors()
										h := float32(38)
										if w.isBigScreen() {
											h = w.scaleTokens().RowMinHeight
										}
										return s.Of(
											s.Height(h),
											s.Background(sc.Brand),
											s.TextColor(s.Hex("#FFFFFF")),
											bigScreenFocusAttr(sc, w.scaleTokens()),
										)
									}),
								).Children(func() {
								ui.Text(welcomeText("Retry", "重试")).Style(
									s.FontWeight(s.Semibold),
									s.Dynamic(func() s.Attr {
										fs := float32(13.5)
										if w.isBigScreen() {
											fs = w.scaleTokens().BodyFontSize
										}
										return s.FontSize(fs)
									}),
								)
							})
						})
						return
					}

					compact := !w.isBigScreen() && isCompactLayout()
					dir := s.Horizontal
					if compact {
						dir = s.Vertical
					}
					ui.Box().
						Style(
							s.Width(s.Fill),
							s.Direction(dir),
							s.Align(s.Center),
							s.Gap(24),
						).Children(func() {
						// Pure-Go MyGo QR matrix
						cellSize := float32(5)
						if w.isBigScreen() {
							cellSize = 6
						}
						renderLANPairQRMatrix(info.QR, cellSize)

						// Pairing URL, PIN, expiry, and live feedback
						ui.Column().
							Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(12)).
							Children(func() {
								if pin := lanPairPIN(info.URL); pin != "" {
									ui.Column().Style(s.Gap(4)).Children(func() {
										ui.Text(welcomeText("SESSION PIN", "配对码")).Style(
											s.FontWeight(s.Semibold),
											s.LetterSpacing(0.8),
											s.Dynamic(func() s.Attr {
												fs := float32(11.5)
												if w.isBigScreen() {
													fs = w.scaleTokens().SecondaryFontSize
												}
												return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
											}),
										)
										ui.Text(pin).
											Label("LAN Pair PIN").
											Style(
												s.FontWeight(s.Bold),
												s.FontFeatures("tnum"),
												s.LetterSpacing(2.0),
												s.Dynamic(func() s.Attr {
													fs := float32(26)
													if w.isBigScreen() {
														fs = 34
													}
													return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
												}),
											)
									})
								}

								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(welcomeText("PAIRING URL", "配对地址")).Style(
										s.FontWeight(s.Semibold),
										s.LetterSpacing(0.8),
										s.Dynamic(func() s.Attr {
											fs := float32(11.5)
											if w.isBigScreen() {
												fs = w.scaleTokens().SecondaryFontSize
											}
											return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
										}),
									)
									ui.Box().
										Style(
											s.Width(s.Fill),
											s.Padding(10, 12),
											s.Radius(10),
											s.BorderWidth(1),
											s.Dynamic(func() s.Attr {
												sc := colors()
												return s.Of(
													s.Background(sc.HoverBg),
													s.BorderColor(sc.CardBorder),
												)
											}),
										).Children(func() {
										ui.Text(info.URL).
											Label("LAN Pair URL").
											Style(
												s.Width(s.Fill),
												s.FontFeatures("tnum"),
												s.Dynamic(func() s.Attr {
													fs := float32(12.5)
													if w.isBigScreen() {
														fs = w.scaleTokens().SecondaryFontSize
													}
													return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
												}),
											)
									})
								})

								if !info.ExpiresAt.IsZero() {
									mins := max(1, int(time.Until(info.ExpiresAt).Minutes()+0.5))
									ui.Text(welcomeText(
										fmt.Sprintf("Valid for ~%d min · Local Wi-Fi only", mins),
										fmt.Sprintf("约 %d 分钟内有效 · 仅限当前局域网", mins),
									)).Style(
										s.Dynamic(func() s.Attr {
											fs := float32(12)
											if w.isBigScreen() {
												fs = w.scaleTokens().SecondaryFontSize
											}
											return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
										}),
									)
								}

								// Live connection / activity status
								ui.Dynamic(func() {
									status := w.lanPairStatus.Get()
									events := w.lanPairEvents.Get()
									if status == "" && len(events) == 0 {
										return
									}
									ui.Column().
										Label("LAN Pair Live Feedback").
										Style(
											s.Width(s.Fill),
											s.Padding(10, 12),
											s.Radius(10),
											s.Gap(4),
											s.Dynamic(func() s.Attr {
												sc := colors()
												return s.Of(
													s.Background(sc.Brand.Alpha(0.12)),
													s.BorderWidth(1),
													s.BorderColor(sc.Brand.Alpha(0.30)),
												)
											}),
										).Children(func() {
										if status != "" {
											ui.Text(status).Style(
												s.FontWeight(s.Medium),
												s.Dynamic(func() s.Attr {
													fs := float32(12.5)
													if w.isBigScreen() {
														fs = w.scaleTokens().SecondaryFontSize
													}
													return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
												}),
											)
										}
										for _, ev := range events {
											if ev == status {
												continue
											}
											ui.Text("• " + ev).Style(
												s.Dynamic(func() s.Attr {
													fs := float32(11.5)
													if w.isBigScreen() {
														fs = w.scaleTokens().SecondaryFontSize
													}
													return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
												}),
											)
										}
									})
								})
							})
					})
				})
			})
		})
	})
}

// renderLANPairQRMatrix renders a pure-Go boolean QR matrix directly as crisp
// MyGo boxes using horizontal run-length merging per row for sharp alignment and
// minimal layout overhead.
func renderLANPairQRMatrix(qr [][]bool, cellSize float32) {
	n := len(qr)
	if n == 0 || cellSize <= 0 {
		return
	}
	side := float32(n) * cellSize
	ui.Box().
		Label("LAN Pair QR Matrix").
		Style(
			s.Position(s.Relative),
			s.Width(side),
			s.Height(side),
			s.NoShrink(true),
			s.Radius(14),
			s.Overflow(s.Clip),
			s.Background(s.Hex("#FFFFFF")),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(15, 23, 42, 0.14)),
		).Children(func() {
		dark := s.Hex("#0B0D12")
		for y, row := range qr {
			x := 0
			for x < len(row) {
				if !row[x] {
					x++
					continue
				}
				start := x
				for x < len(row) && row[x] {
					x++
				}
				runLen := x - start
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Position(s.Absolute),
						s.Left(float32(start)*cellSize),
						s.Top(float32(y)*cellSize),
						s.Width(float32(runLen)*cellSize),
						s.Height(cellSize),
						s.Background(dark),
					)
			}
		}
	})
}
