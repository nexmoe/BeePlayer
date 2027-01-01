package welcome

import (
	"errors"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const defaultPlayerSuccessHideDelay = 2400 * time.Millisecond

func (w *WelcomeWindow) clearDefaultPlayerTimer() {
	w.defaultPlayerCheckSeq.Add(1)
	w.defaultPlayerTimerMu.Lock()
	t := w.defaultPlayerHideTimer
	w.defaultPlayerHideTimer = nil
	w.defaultPlayerTimerMu.Unlock()
	if t != nil {
		t.Stop()
	}
}

func (w *WelcomeWindow) refreshDefaultPlayerStatus() {
	provider := w.deps.DefaultPlayer
	if provider == nil {
		return
	}
	if w.deps.Config != nil && w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
		w.poster.postIfBound(func() {
			w.defaultPlayerDismissed.Set(true)
		})
		return
	}
	if w.defaultPlayerDismissed.Peek() {
		return
	}
	seq := w.defaultPlayerCheckSeq.Add(1)
	go func() {
		isDefault := provider.IsDefaultVideoPlayer()
		w.poster.postIfBound(func() {
			if w.defaultPlayerCheckSeq.Load() != seq {
				return
			}
			w.defaultPlayerIsDefault.Set(isDefault)
			w.defaultPlayerChecked.Set(true)
			if isDefault && w.defaultPlayerTone.Peek() != "positive" {
				w.defaultPlayerFeedback.Set("")
				w.defaultPlayerTone.Set("")
			}
		})
	}()
}

func (w *WelcomeWindow) shouldShowDefaultPlayerBanner() bool {
	if platform.IsMobile() || w.isBigScreen() {
		return false
	}
	if w.deps.DefaultPlayer == nil {
		return false
	}
	if w.defaultPlayerDismissed.Get() {
		return false
	}
	if !w.defaultPlayerChecked.Get() {
		return false
	}
	if w.defaultPlayerIsDefault.Get() && w.defaultPlayerTone.Get() != "positive" {
		return false
	}
	return true
}

func (w *WelcomeWindow) dismissDefaultPlayerBanner() {
	w.clearDefaultPlayerTimer()
	w.defaultPlayerDismissed.Set(true)
	w.defaultPlayerFeedback.Set("")
	w.defaultPlayerTone.Set("")
	if w.deps.Config != nil {
		_ = w.deps.Config.Set(config.KeyDismissDefaultPlayerPrompt, true)
	}
}

func (w *WelcomeWindow) applyDefaultVideoPlayer() {
	provider := w.deps.DefaultPlayer
	if provider == nil || w.defaultPlayerBusy.Peek() {
		return
	}
	w.defaultPlayerBusy.Set(true)
	w.defaultPlayerFeedback.Set("")
	w.defaultPlayerTone.Set("")
	seq := w.defaultPlayerCheckSeq.Add(1)

	go func() {
		err := provider.SetAsDefaultVideoPlayer()
		isDefault := err == nil
		if !isDefault {
			isDefault = provider.IsDefaultVideoPlayer()
		}
		w.poster.postIfBound(func() {
			if w.defaultPlayerCheckSeq.Load() != seq {
				return
			}
			w.defaultPlayerBusy.Set(false)
			w.defaultPlayerChecked.Set(true)
			w.defaultPlayerIsDefault.Set(isDefault)
			if err != nil {
				switch {
				case errors.Is(err, platform.ErrUserActionRequired):
					w.defaultPlayerTone.Set("info")
					w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.actionRequired"))
				case errors.Is(err, platform.ErrUnsupported):
					w.defaultPlayerTone.Set("info")
					w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.unsupported"))
				default:
					w.defaultPlayerTone.Set("error")
					w.defaultPlayerFeedback.Set(err.Error())
				}
				return
			}
			w.defaultPlayerTone.Set("positive")
			w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.successTitle"))
			if w.deps.Config != nil {
				_ = w.deps.Config.Set(config.KeyDismissDefaultPlayerPrompt, true)
			}
			w.defaultPlayerTimerMu.Lock()
			if w.defaultPlayerHideTimer != nil {
				w.defaultPlayerHideTimer.Stop()
			}
			w.defaultPlayerHideTimer = time.AfterFunc(defaultPlayerSuccessHideDelay, func() {
				w.poster.postIfBound(func() {
					if w.defaultPlayerCheckSeq.Load() == seq && w.defaultPlayerTone.Peek() == "positive" {
						w.defaultPlayerDismissed.Set(true)
						w.defaultPlayerTone.Set("")
						w.defaultPlayerFeedback.Set("")
					}
				})
			})
			w.defaultPlayerTimerMu.Unlock()
		})
	}()
}

func (w *WelcomeWindow) renderDefaultPlayerBannerSlot(colors func() studio.Colors) {
	ui.Show(w.shouldShowDefaultPlayerBanner, func() {
		w.renderDefaultPlayerBanner(colors)
	})
}

func (w *WelcomeWindow) renderDefaultPlayerBanner(colors func() studio.Colors) {
	studio.StudioCard("Home Default Player Banner", colors, s.Of(
		s.Padding(9, 12, 9, 14),
		s.Radius(12),
		ui.Animate(studio.OverlayTransition),
		s.Enter(s.Opacity(0), s.Y(-4)),
		s.Exit(s.Opacity(0), s.Y(-4)),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if w.defaultPlayerTone.Get() == "positive" {
				return s.Of(
					s.Background(sc.Positive.Alpha(0.08)),
					s.BorderColor(sc.Positive.Alpha(0.28)),
				)
			}
			return s.Of(
				s.Background(sc.CardBg),
				s.BorderColor(sc.CardBorder),
			)
		}),
	), func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Wrap(true)
				}
				return s.Attr{}
			}),
		).Children(func() {
			ui.Show(func() bool { return w.defaultPlayerTone.Get() == "positive" }, func() {
				welcomeLineIcon("check", 15, 2.0, func(dark bool) s.Color {
					if dark {
						return studio.DarkColors.Positive
					}
					return studio.LightColors.Positive
				})
			}, func() {
				welcomeLineIcon("film", 15, 1.75, studio.SubtleIconColor)
			})

			ui.Text(func() string {
				if msg := strings.TrimSpace(w.defaultPlayerFeedback.Get()); msg != "" {
					return msg
				}
				return i18n.T("welcome.defaultPlayer.title")
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr {
					sc := colors()
					switch w.defaultPlayerTone.Get() {
					case "positive":
						return s.TextColor(sc.Positive)
					case "error":
						return s.TextColor(sc.Danger)
					default:
						return s.TextColor(sc.TextSecondary)
					}
				}),
			)

			ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(4), s.NoShrink(true)).Children(func() {
				ui.Show(func() bool { return w.defaultPlayerTone.Get() != "positive" }, func() {
					ui.ButtonBase().
						Label(i18n.T("welcome.defaultPlayer.action")).
						Disabled(w.defaultPlayerBusy).
						OnClick(w.applyDefaultVideoPlayer).
						Style(
							studio.SecondaryBtnStyle(colors),
							s.Height(26),
							s.MinHeight(26),
							s.Radius(999),
							s.Padding(0, 11),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
						).Children(func() {
						ui.Text(func() string {
							if w.defaultPlayerBusy.Get() {
								return i18n.T("welcome.defaultPlayer.applying")
							}
							return i18n.T("welcome.defaultPlayer.action")
						}).Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
						)
					})
				})

				ui.ButtonBase().
					Label(i18n.T("welcome.defaultPlayer.dismiss")).
					Tooltip(i18n.T("welcome.defaultPlayer.dismiss")).
					OnClick(w.dismissDefaultPlayerBanner).
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(6),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(colors().HoverBg))
						}),
					).Children(func() {
					welcomeLineIcon("x", 12, 1.75, studio.SubtleIconColor)
				})
			})
		})
	})
}
