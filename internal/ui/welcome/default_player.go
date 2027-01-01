package welcome

import (
	"errors"
	"slices"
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
	if provider == nil || w.defaultPlayerBusy.Peek() {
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
		active, total := provider.DefaultVideoFormats()
		w.poster.postIfBound(func() {
			if w.defaultPlayerCheckSeq.Load() != seq {
				return
			}
			w.defaultPlayerFormats.Set(active)
			w.defaultPlayerChecked.Set(true)
			if w.windowOS() == "windows" && w.defaultPlayerPending.Peek() {
				w.showWindowsRegistration(len(active), total, seq, false)
			} else if len(active) > 0 && (w.windowOS() != "windows" || len(active) == total) {
				w.defaultPlayerDismissed.Set(true)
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
	return true
}

func (w *WelcomeWindow) dismissDefaultPlayerBanner() {
	w.clearDefaultPlayerTimer()
	w.defaultPlayerPending.Set(false)
	w.defaultPlayerDismissed.Set(true)
	w.defaultPlayerFeedback.Set("")
	w.defaultPlayerTone.Set("")
	if w.deps.Config != nil {
		_ = w.deps.Config.Set(config.KeyDismissDefaultPlayerPrompt, true)
	}
}

func (w *WelcomeWindow) applyDefaultVideoPlayer(ext string, openSettings bool) {
	provider := w.deps.DefaultPlayer
	if provider == nil || w.defaultPlayerBusy.Peek() {
		return
	}
	w.defaultPlayerBusy.Set(true)
	registered := w.defaultPlayerPending.Peek()
	w.defaultPlayerFeedback.Set("")
	w.defaultPlayerTone.Set("")
	seq := w.defaultPlayerCheckSeq.Add(1)

	go func() {
		var err error
		if !registered {
			err = provider.SetAsDefaultVideoPlayer(ext)
		}
		if openSettings && (err == nil || errors.Is(err, platform.ErrUserActionRequired)) {
			err = provider.OpenDefaultAppsSettings()
		}
		active, total := provider.DefaultVideoFormats()
		w.poster.postIfBound(func() {
			if w.defaultPlayerCheckSeq.Load() != seq {
				return
			}
			w.defaultPlayerBusy.Set(false)
			w.defaultPlayerFormats.Set(active)
			if w.windowOS() == "windows" {
				if err == nil || errors.Is(err, platform.ErrUserActionRequired) {
					w.showWindowsRegistration(len(active), total, seq, openSettings)
					return
				}
			} else if (ext == "" && len(active) > 0) || slices.Contains(active, ext) {
				w.confirmDefaultVideoPlayer(ext, seq)
				return
			}
			w.defaultPlayerTone.Set("info")
			switch {
			case errors.Is(err, platform.ErrUnsupported):
				w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.unsupported"))
			case err == nil || errors.Is(err, platform.ErrAssociationCancelled):
				w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.unchanged"))
			default:
				w.defaultPlayerTone.Set("error")
				w.defaultPlayerFeedback.Set(err.Error())
			}
		})
	}()
}

func (w *WelcomeWindow) showWindowsRegistration(active, total int, seq uint64, openedSettings bool) {
	if total > 0 && active == total {
		w.confirmDefaultVideoPlayer("", seq)
		return
	}
	w.defaultPlayerPending.Set(true)
	w.defaultPlayerTone.Set("info")
	if openedSettings {
		w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.actionRequired"))
		return
	}
	w.defaultPlayerFeedback.Set(i18n.Tf("settings.associations.statusRegistered", map[string]any{
		"active": active, "total": total,
	}))
}

func (w *WelcomeWindow) confirmDefaultVideoPlayer(ext string, seq uint64) {
	w.defaultPlayerPending.Set(false)
	w.defaultPlayerTone.Set("positive")
	formats := w.defaultPlayerFormats.Peek()
	if ext != "" || len(formats) == 1 {
		if ext == "" {
			ext = formats[0]
		}
		w.defaultPlayerFeedback.Set(i18n.Tf("welcome.defaultPlayer.formatSuccess", map[string]any{"format": strings.ToUpper(ext)}))
	} else {
		w.defaultPlayerFeedback.Set(i18n.T("welcome.defaultPlayer.successTitle"))
	}
	if w.deps.Config != nil {
		_ = w.deps.Config.Set(config.KeyDismissDefaultPlayerPrompt, true)
	}
	// Leave the other formats available for the rest of this Home visit.
	if w.windowOS() == "darwin" && len(formats) < len(QuickVideoFormats) {
		return
	}
	w.defaultPlayerTimerMu.Lock()
	defer w.defaultPlayerTimerMu.Unlock()
	if w.defaultPlayerHideTimer != nil {
		w.defaultPlayerHideTimer.Stop()
	}
	w.defaultPlayerHideTimer = time.AfterFunc(defaultPlayerSuccessHideDelay, func() {
		w.poster.postIfBound(func() {
			if w.defaultPlayerCheckSeq.Load() == seq {
				w.defaultPlayerDismissed.Set(true)
			}
		})
	})
}

func (w *WelcomeWindow) renderDefaultPlayerBannerSlot(colors func() studio.Colors) {
	ui.Show(w.shouldShowDefaultPlayerBanner, func() {
		w.renderDefaultPlayerBanner(colors)
	})
}

func (w *WelcomeWindow) renderDefaultPlayerBanner(colors func() studio.Colors) {
	os := w.windowOS()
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
				if w.defaultPlayerBusy.Get() {
					return i18n.T("welcome.defaultPlayer.applying")
				}
				if os == "darwin" {
					return i18n.T("welcome.defaultPlayer.chooseFormat")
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

			ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(4), s.NoShrink(true),
				s.MaxWidth(s.Percent(100)), s.Wrap(true)).Children(func() {
				action := func(label string, onClick func()) {
					ui.Button(label).
						Disabled(w.defaultPlayerBusy).
						OnClick(onClick).
						Style(studio.SecondaryBtnStyle(colors), s.Height(26), s.MinHeight(26),
							s.Radius(999), s.Padding(0, 9), s.FontSize(11.5), s.NoShrink(true))
				}
				if os == "darwin" {
					for _, ext := range QuickVideoFormats {
						ui.Show(func() bool { return !slices.Contains(w.defaultPlayerFormats.Get(), ext) }, func() {
							action(strings.ToUpper(ext), func() { w.applyDefaultVideoPlayer(ext, false) })
						})
					}
					action(i18n.T("welcome.defaultPlayer.customize"), func() { w.OpenSettings("associations") })
				} else {
					ui.Show(func() bool { return w.defaultPlayerTone.Get() != "positive" }, func() {
						if os == "windows" {
							ui.Show(func() bool { return !w.defaultPlayerPending.Get() }, func() {
								action(i18n.T("welcome.defaultPlayer.windowsRegister"), func() { w.applyDefaultVideoPlayer("", false) })
							})
							action(i18n.T("welcome.defaultPlayer.windowsAction"), func() { w.applyDefaultVideoPlayer("", true) })
							return
						}
						action(i18n.T("welcome.defaultPlayer.action"), func() { w.applyDefaultVideoPlayer("", false) })
					})
				}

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
