package welcome

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	welcomeAboutWebsiteURL     = "https://beeplayer.org"
	welcomeAboutGitHubURL      = "https://github.com/nexmoe/BeePlayer"
	welcomeAboutIssuesURL      = "https://github.com/nexmoe/BeePlayer/issues"
	welcomeAboutLicenseURL     = "https://github.com/nexmoe/BeePlayer/blob/main/LICENSE"
	welcomeAboutVidBeeURL      = "https://vidbee.org"
	welcomeAboutLMSpeedURL     = "https://lmspeed.net"
	welcomeAboutShareXURL      = "https://x.com/intent/tweet?text=Check%20out%20BeePlayer%20%E2%80%94%20a%20fast%2C%20modern%2C%20open-source%20media%20player&url=https%3A%2F%2Fbeeplayer.org"
	welcomeAboutShareFBURL     = "https://www.facebook.com/sharer/sharer.php?u=https%3A%2F%2Fbeeplayer.org"
	welcomeAboutFollowXURL     = "https://x.com/nexmoe"
	welcomeAboutFeedbackMailTo = "mailto:team@beeplayer.org?subject=BeePlayer%20Feedback"
	welcomeAboutSupportMailTo  = "mailto:team@beeplayer.org"
)

var aboutGitHubSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">
  <path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2Z"/>
</svg>`))

type welcomeAboutState struct {
	copied        *ui.Signal[bool]
	updateChecked *ui.Signal[bool]

	mu          sync.Mutex
	copiedTimer *time.Timer
}

func newWelcomeAboutState() *welcomeAboutState {
	return &welcomeAboutState{
		copied:        ui.NewSignal(false),
		updateChecked: ui.NewSignal(false),
	}
}

func (as *welcomeAboutState) stopTimers() {
	as.mu.Lock()
	if as.copiedTimer != nil {
		as.copiedTimer.Stop()
		as.copiedTimer = nil
	}
	as.mu.Unlock()
}

func (w *WelcomeWindow) aboutVersionLabel() string {
	v := strings.TrimSpace(w.deps.Version)
	if v == "" {
		return "v0.2.0"
	}
	if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "V") {
		v = "v" + v
	}
	return v
}

func (w *WelcomeWindow) openAboutExternalURL(rawURL string) {
	if rawURL == "" {
		return
	}
	if w.deps.Actions.OpenExternalURL != nil {
		w.deps.Actions.OpenExternalURL(rawURL)
		return
	}
	go func() { _ = mygo.Shell.OpenExternal(rawURL) }()
}

func (w *WelcomeWindow) triggerAboutCheckUpdates() {
	w.mu.Lock()
	fn := w.deps.Actions.OnCheckForUpdates
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
	w.aboutState.updateChecked.Set(true)
}

// SetCheckForUpdates attaches the host auto-updater callback used by the inline About page.
func (w *WelcomeWindow) SetCheckForUpdates(fn func()) {
	w.mu.Lock()
	w.deps.Actions.OnCheckForUpdates = fn
	w.mu.Unlock()
}

func (w *WelcomeWindow) copyAboutWebsiteLink() {
	if ctx := ui.Current(); ctx != nil {
		ctx.WriteClipboard(welcomeAboutWebsiteURL)
	} else if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(welcomeAboutWebsiteURL)
	}
	w.aboutState.copied.Set(true)

	w.aboutState.mu.Lock()
	if w.aboutState.copiedTimer != nil {
		w.aboutState.copiedTimer.Stop()
	}
	w.aboutState.copiedTimer = time.AfterFunc(2*time.Second, func() {
		w.poster.post(func() {
			w.aboutState.copied.Set(false)
		})
	})
	w.aboutState.mu.Unlock()
}

// aboutSoftCardBg returns a calm, borderless card surface matching Welcome's minimal aesthetic.
func aboutSoftCardBg(sc studio.Colors) s.Color {
	if sc.Dark {
		return sc.CardBg // #171717 on #0A0A0A canvas
	}
	return sc.WellBg // #F5F5F5 on #FFFFFF canvas
}

// aboutSoftCard renders a borderless rounded tonal card container.
func aboutSoftCard(label string, colors func() studio.Colors, extra s.Attr, body func()) {
	ui.Column().
		Role(ui.RoleNone).
		Label(label).
		Style(
			s.Width(s.Fill),
			s.Radius(14),
			s.BorderWidth(0),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				return s.Background(aboutSoftCardBg(colors()))
			}),
			extra,
		).Children(body)
}

// aboutSoftPillBg returns a quiet, borderless pill background that works cleanly on soft cards.
func aboutSoftPillBg(sc studio.Colors) s.Color {
	if sc.Dark {
		return s.RGBA(255, 255, 255, 0.08)
	}
	return s.RGBA(0, 0, 0, 0.06)
}

func aboutSoftPillHoverBg(sc studio.Colors) s.Color {
	if sc.Dark {
		return s.RGBA(255, 255, 255, 0.14)
	}
	return s.RGBA(0, 0, 0, 0.11)
}

func aboutPrimaryPillStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Height(32),
		s.MinHeight(32),
		s.Padding(0, 14),
		s.Radius(16),
		s.BorderWidth(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.PrimaryBg),
				s.TextColor(sc.PrimaryText),
				s.Hover(s.Background(sc.PrimaryHover)),
				s.Pressed(s.Background(sc.PrimaryPressed)),
			)
		}),
	)
}

func aboutQuietPillStyle(colors func() studio.Colors, height float32) s.Attr {
	return s.Of(
		s.Height(height),
		s.MinHeight(height),
		s.Padding(0, 12),
		s.Radius(height/2),
		s.BorderWidth(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(aboutSoftPillBg(sc)),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(aboutSoftPillHoverBg(sc))),
			)
		}),
	)
}

func (w *WelcomeWindow) renderAboutView(_ context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavAbout)
	ui.OnCleanup(w.aboutState.stopTimers)

	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome About Page").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Gap(14),
			s.Dynamic(func() s.Attr {
				return s.Padding(PagePadTop, effectivePagePadRight(), PagePadBottom+nativeDockScrollBottomInset(), effectivePagePadLeft())
			}),
		).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			w.renderAboutHeroCard(colors)
			w.renderAboutCompanionCards(colors)
			w.renderAboutShareCard(colors)
			w.renderAboutSupportCard(colors)
		})
	})
}

func (w *WelcomeWindow) renderAboutHeroCard(colors func() studio.Colors) {
	var autoUpdateSig *ui.Signal[bool]
	if w.deps.Config != nil {
		cfg := w.deps.Config
		autoUpdateSig = ui.NewSignal(cfg.Bool(config.KeyAutoCheckUpdates))
		unsub := cfg.Subscribe(config.KeyAutoCheckUpdates, func(config.Key, any) {
			next := cfg.Bool(config.KeyAutoCheckUpdates)
			w.poster.post(func() { autoUpdateSig.Set(next) })
		})
		ui.OnCleanup(unsub)
		ui.Effect(func() {
			v := autoUpdateSig.Get()
			if cfg.Bool(config.KeyAutoCheckUpdates) != v {
				_ = cfg.Set(config.KeyAutoCheckUpdates, v)
				_ = cfg.Set(config.KeyAutoDownloadUpdates, v)
			}
		})
	} else {
		autoUpdateSig = ui.NewSignal(true)
	}

	aboutSoftCard("Welcome About Hero Section", colors, s.Attr{}, func() {
		// Row 1: App mark, title, version pill, tagline, GitHub & Check for Updates
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(16),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Padding(16, 16), s.Wrap(true))
				}
				return s.Padding(18, 20)
			}),
		).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("About BeePlayer Logo").
				Style(
					s.Width(54),
					s.Height(54),
					s.Radius(14),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				if bm := studio.BrandAppIconBitmap(); bm != nil {
					ui.Image(bm).Fit(ui.Contain).Style(s.Width(54), s.Height(54), s.Radius(14))
				}
			})

			ui.Column().Style(
				s.Grow(1),
				s.Align(s.Start),
				s.Gap(4),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.MinWidth(170)
					}
					return s.MinWidth(0)
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text("BeePlayer").Style(
						s.FontSize(22),
						s.FontWeight(s.Bold),
						s.LetterSpacing(-0.35),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Badge(w.aboutVersionLabel()).
						Label("Welcome About Version").
						Style(
							studio.BadgeStyle(colors, ""),
							s.Height(20),
							s.Padding(0, 8),
							s.FontSize(11),
							s.NoShrink(true),
						)
				})

				ui.Text(i18n.T("settings.about.tagline")).Style(
					s.FontSize(12.5),
					s.LineHeight(1.45),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})

			ui.Column().Style(
				s.Gap(5),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Align(s.Start)
					}
					return s.Align(s.End)
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
					ui.ButtonBase().
						Label("BeePlayer GitHub").
						Tooltip(i18n.T("settings.about.githubTooltip")).
						OnClick(func() { w.openAboutExternalURL(welcomeAboutGitHubURL) }).
						Style(
							aboutQuietPillStyle(colors, 32),
							s.Width(32),
							s.Padding(0),
						).Children(func() {
						ui.Icon(aboutGitHubSVG).Style(
							s.Width(15),
							s.Height(15),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					})

					checkLabel := i18n.T("settings.about.checkUpdates")
					ui.ButtonBase().
						Label(checkLabel).
						OnClick(func() { w.triggerAboutCheckUpdates() }).
						Style(aboutPrimaryPillStyle(colors)).
						Children(func() {
							welcomeLineIcon("refresh", 13, 2.0, func(dark bool) s.Color {
								if dark {
									return studio.DarkColors.PrimaryText
								}
								return studio.LightColors.PrimaryText
							})
							ui.Text(checkLabel).Role(ui.RoleNone).Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().PrimaryText) }),
							)
						})
				})

				ui.Show(func() bool { return w.aboutState.updateChecked.Get() }, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
						ui.Box().Role(ui.RoleNone).Style(
							s.Width(6),
							s.Height(6),
							s.Radius(3),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr { return s.Background(colors().Positive) }),
						)
						ui.Text(func() string {
							return i18n.T("settings.about.upToDate")
						}).Label("Welcome Update Status").Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
				})
			})
		})

		ui.Divider().Role(ui.RoleNone).Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
		)

		// Row 2: Automatic Updates switch
		autoTitle := i18n.T("settings.about.autoUpdates")
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(12),
			s.Padding(13, 20),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				return s.Hover(s.Background(colors().HoverBg))
			}),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(autoTitle).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.Text(i18n.T("settings.about.autoUpdatesDesc")).Style(
					s.FontSize(12),
					s.LineHeight(1.4),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})
			studio.Switch(autoUpdateSig, "", colors).Label(autoTitle)
		})
	})
}

func (w *WelcomeWindow) renderAboutCompanionCards(colors func() studio.Colors) {
	promos := []struct {
		name   string
		desc   string
		url    string
		bitmap *ui.Bitmap
	}{
		{
			name:   "VidBee",
			desc:   i18n.T("settings.about.vidbeeDesc"),
			url:    welcomeAboutVidBeeURL,
			bitmap: studio.CompanionVidBeeBitmap(),
		},
		{
			name:   "LMSpeed",
			desc:   i18n.T("settings.about.lmspeedDesc"),
			url:    welcomeAboutLMSpeedURL,
			bitmap: studio.CompanionLMSpeedBitmap(),
		},
	}

	visitText := i18n.T("settings.about.visit")
	ui.Row().Style(
		s.Width(s.Fill),
		s.Gap(14),
		s.Align(s.Stretch),
		s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				return s.Direction(s.Vertical)
			}
			return s.Direction(s.Horizontal)
		}),
	).Children(func() {
		for _, promo := range promos {
			p := promo
			visitLabel := i18n.Tf("settings.about.visitProduct", map[string]any{"name": p.name})
			ui.Row().
				Role(ui.RoleNone).
				Label("About Companion "+p.name).
				Style(
					s.MinWidth(0),
					s.Padding(15, 18),
					s.Radius(14),
					s.BorderWidth(0),
					s.Align(s.Start),
					s.Gap(14),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						sizeAttr := s.Of(s.Grow(1), s.Width(0))
						if isCompactLayout() {
							sizeAttr = s.Width(s.Fill)
						}
						return s.Of(
							sizeAttr,
							s.Background(aboutSoftCardBg(sc)),
							s.Hover(s.Background(sc.HoverBg)),
						)
					}),
				).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					Label("About Logo "+p.name).
					Style(
						s.Width(42),
						s.Height(42),
						s.Radius(10),
						s.Overflow(s.Clip),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					if p.bitmap != nil {
						ui.Image(p.bitmap).Fit(ui.Contain).Style(s.Width(42), s.Height(42), s.Radius(10))
					}
				})

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(5)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
						ui.Text(p.name).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(14),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
						ui.ButtonBase().
							Label(visitLabel).
							OnClick(func() { w.openAboutExternalURL(p.url) }).
							Style(aboutQuietPillStyle(colors, 26), s.Padding(0, 10)).
							Children(func() {
								welcomeLineIcon("external", 12, 1.8, studio.MutedIconColor)
								ui.Text(visitText).Role(ui.RoleNone).Style(
									s.FontSize(11.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
								)
							})
					})

					ui.Text(p.desc).Style(
						s.FontSize(12),
						s.LineHeight(1.45),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
			})
		}
	})
}

func (w *WelcomeWindow) renderAboutShareCard(colors func() studio.Colors) {
	copyLinkText := i18n.T("settings.about.copyLink")
	copiedText := i18n.T("common.copied")

	actionBtn := func(text, iconName string, onClick func()) {
		ui.ButtonBase().
			Label(text).
			OnClick(onClick).
			Style(aboutQuietPillStyle(colors, 28)).
			Children(func() {
				if iconName != "" {
					welcomeLineIcon(iconName, 12.5, 1.75, studio.MutedIconColor)
				}
				ui.Text(text).Role(ui.RoleNone).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
			})
	}

	aboutSoftCard("Welcome About Share Section", colors, s.Attr{}, func() {
		// Row 1: Recommend BeePlayer + Share pills
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(14),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(
						s.Padding(13, 16),
						s.Wrap(true),
						s.Hover(s.Background(colors().HoverBg)),
					)
				}
				return s.Of(
					s.Padding(13, 20),
					s.Hover(s.Background(colors().HoverBg)),
				)
			}),
		).Children(func() {
			ui.Column().Style(
				s.Grow(1),
				s.Align(s.Start),
				s.Gap(2),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.MinWidth(180)
					}
					return s.MinWidth(0)
				}),
			).Children(func() {
				ui.Text(i18n.T("settings.about.shareTitle")).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.Text(i18n.T("settings.about.shareRecommend")).Style(
					s.FontSize(12),
					s.LineHeight(1.4),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})
			ui.Row().Style(
				s.Align(s.Center),
				s.Gap(6),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Wrap(true)
					}
					return s.NoShrink(true)
				}),
			).Children(func() {
				actionBtn(i18n.T("settings.about.shareX"), "share", func() { w.openAboutExternalURL(welcomeAboutShareXURL) })
				actionBtn(i18n.T("settings.about.shareFacebook"), "globe", func() { w.openAboutExternalURL(welcomeAboutShareFBURL) })

				ui.ButtonBase().
					Label(copyLinkText).
					OnClick(func() { w.copyAboutWebsiteLink() }).
					Style(
						aboutQuietPillStyle(colors, 28),
						s.Dynamic(func() s.Attr {
							if w.aboutState.copied.Get() {
								return s.Background(colors().Positive.Alpha(0.16))
							}
							return s.Attr{}
						}),
					).Children(func() {
					ui.Show(func() bool { return !w.aboutState.copied.Get() }, func() {
						welcomeLineIcon("copy", 12.5, 1.8, studio.MutedIconColor)
					})
					ui.Show(func() bool { return w.aboutState.copied.Get() }, func() {
						welcomeLineIcon("check", 12.5, 2.2, func(bool) s.Color {
							return colors().Positive
						})
					})
					ui.Text(func() string {
						if w.aboutState.copied.Get() {
							return copiedText
						}
						return copyLinkText
					}).Role(ui.RoleNone).Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							if w.aboutState.copied.Get() {
								return s.TextColor(colors().Positive)
							}
							return s.TextColor(colors().TextPrimary)
						}),
					)
				})
			})
		})

		ui.Divider().Role(ui.RoleNone).Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
		)

		// Row 2: Follow developer on X
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(14),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(
						s.Padding(12, 16),
						s.Wrap(true),
						s.Hover(s.Background(colors().HoverBg)),
					)
				}
				return s.Of(
					s.Padding(12, 20),
					s.Hover(s.Background(colors().HoverBg)),
				)
			}),
		).Children(func() {
			ui.Text(i18n.T("settings.about.followDev")).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
			actionBtn(i18n.T("settings.about.followHandle"), "external", func() { w.openAboutExternalURL(welcomeAboutFollowXURL) })
		})
	})
}

func (w *WelcomeWindow) renderAboutSupportRow(colors func() studio.Colors, iconName, title, desc string, controls func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(14),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				return s.Of(
					s.Padding(12, 16),
					s.Wrap(true),
					s.Hover(s.Background(colors().HoverBg)),
				)
			}
			return s.Of(
				s.Padding(12, 20),
				s.Hover(s.Background(colors().HoverBg)),
			)
		}),
	).Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("About Support Icon "+iconName).
			Style(
				s.Width(32),
				s.Height(32),
				s.Radius(16),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.Background(aboutSoftPillBg(colors())) }),
			).Children(func() {
			welcomeLineIcon(iconName, 15, 1.65, studio.MutedIconColor)
		})

		ui.Column().Style(
			s.Grow(1),
			s.Align(s.Start),
			s.Gap(2),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.MinWidth(160)
				}
				return s.MinWidth(0)
			}),
		).Children(func() {
			ui.Text(title).Style(
				s.FontSize(13.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			ui.Text(desc).Style(
				s.FontSize(12),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
		})

		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Wrap(true)
				}
				return s.NoShrink(true)
			}),
		).Children(controls)
	})
}

func (w *WelcomeWindow) renderAboutSupportCard(colors func() studio.Colors) {
	divider := func() {
		ui.Divider().Role(ui.RoleNone).Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
		)
	}

	supportBtn := func(label, a11yLabel, iconName string, onClick func()) {
		if a11yLabel == "" {
			a11yLabel = label
		}
		ui.ButtonBase().
			Label(a11yLabel).
			OnClick(onClick).
			Style(aboutQuietPillStyle(colors, 28)).
			Children(func() {
				if iconName == "github" {
					ui.Icon(aboutGitHubSVG).Style(
						s.Width(13),
						s.Height(13),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				} else if iconName != "" {
					welcomeLineIcon(iconName, 12.5, 1.75, studio.MutedIconColor)
				}
				ui.Text(label).Role(ui.RoleNone).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
			})
	}

	aboutSoftCard("Welcome About Support Section", colors, s.Attr{}, func() {
		w.renderAboutSupportRow(colors, "message-square",
			i18n.T("settings.about.feedbackTitle"),
			i18n.T("settings.about.feedbackDesc"),
			func() {
				supportBtn("GitHub", "GitHub", "github", func() { w.openAboutExternalURL(welcomeAboutIssuesURL) })
				supportBtn(i18n.T("settings.about.emailBtn"), i18n.T("settings.about.emailFeedbackLabel"), "mail", func() { w.openAboutExternalURL(welcomeAboutFeedbackMailTo) })
			},
		)

		divider()

		w.renderAboutSupportRow(colors, "mail",
			i18n.T("settings.about.emailSupportTitle"),
			i18n.T("settings.about.emailSupportDesc"),
			func() {
				supportBtn("team@beeplayer.org", "", "", func() { w.openAboutExternalURL(welcomeAboutSupportMailTo) })
			},
		)

		divider()

		w.renderAboutSupportRow(colors, "globe",
			i18n.T("settings.about.websiteTitle"),
			i18n.T("settings.about.websiteDesc"),
			func() {
				supportBtn(i18n.T("settings.about.visit"), i18n.T("settings.about.visitWebsiteLabel"), "external", func() { w.openAboutExternalURL(welcomeAboutWebsiteURL) })
			},
		)

		divider()

		w.renderAboutSupportRow(colors, "book-open",
			i18n.T("settings.about.licenseTitle"),
			i18n.T("settings.about.licenseDesc"),
			func() {
				supportBtn("MPL-2.0", "", "", func() { w.openAboutExternalURL(welcomeAboutLicenseURL) })
			},
		)
	})
}
