package settings

import (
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
	aboutWebsiteURL     = "https://beeplayer.org"
	aboutGitHubURL      = "https://github.com/nexmoe/BeePlayer"
	aboutIssuesURL      = "https://github.com/nexmoe/BeePlayer/issues"
	aboutLicenseURL            = "https://github.com/nexmoe/BeePlayer/blob/main/LICENSE"
	aboutThirdPartyLicensesURL = "https://github.com/nexmoe/BeePlayer/blob/main/THIRD_PARTY_LICENSES.md"
	aboutVidBeeURL      = "https://vidbee.org"
	aboutLMSpeedURL     = "https://lmspeed.net"
	aboutShareXURL      = "https://x.com/intent/tweet?text=Check%20out%20BeePlayer%20%E2%80%94%20a%20fast%2C%20modern%2C%20open-source%20media%20player&url=https%3A%2F%2Fbeeplayer.org"
	aboutShareFBURL     = "https://www.facebook.com/sharer/sharer.php?u=https%3A%2F%2Fbeeplayer.org"
	aboutFollowXURL     = "https://x.com/nexmoe"
	aboutFeedbackMailTo = "mailto:team@beeplayer.org?subject=BeePlayer%20Feedback"
	aboutSupportMailTo  = "mailto:team@beeplayer.org"
)

var aboutGitHubSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">
  <path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2Z"/>
</svg>`))

// AboutPageState tracks transient copy-link and update-check state for the About settings page.
type AboutPageState struct {
	w             *SettingsWindow
	copied        *ui.Signal[bool]
	updateChecked *ui.Signal[bool]

	mu          sync.Mutex
	copiedTimer *time.Timer
}

func newAboutPageState(w *SettingsWindow) *AboutPageState {
	return &AboutPageState{
		w:             w,
		copied:        ui.NewSignal(false),
		updateChecked: ui.NewSignal(false),
	}
}

func (as *AboutPageState) stopTimers() {
	if as == nil {
		return
	}
	as.mu.Lock()
	if as.copiedTimer != nil {
		as.copiedTimer.Stop()
		as.copiedTimer = nil
	}
	as.mu.Unlock()
}

func (w *SettingsWindow) aboutVersionLabel() string {
	v := strings.TrimSpace(w.deps.Version)
	if v == "" {
		return "v0.2.0"
	}
	if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "V") {
		v = "v" + v
	}
	return v
}

func (w *SettingsWindow) openAboutExternalURL(rawURL string) {
	if rawURL == "" {
		return
	}
	if w.deps.OpenExternalURL != nil {
		w.deps.OpenExternalURL(rawURL)
		return
	}
	go func() { _ = mygo.Shell.OpenExternal(rawURL) }()
}

func (w *SettingsWindow) triggerAboutCheckUpdates() {
	if w.deps.OnCheckForUpdates != nil {
		w.deps.OnCheckForUpdates()
	}
	if w.aboutState != nil {
		w.aboutState.updateChecked.Set(true)
	}
}

func (w *SettingsWindow) copyAboutWebsiteLink() {
	if ctx := ui.Current(); ctx != nil {
		ctx.WriteClipboard(aboutWebsiteURL)
	} else if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(aboutWebsiteURL)
	}
	if w.aboutState == nil {
		return
	}
	w.aboutState.copied.Set(true)

	w.aboutState.mu.Lock()
	if w.aboutState.copiedTimer != nil {
		w.aboutState.copiedTimer.Stop()
	}
	w.aboutState.copiedTimer = time.AfterFunc(2*time.Second, func() {
		w.postMain(func() {
			w.aboutState.copied.Set(false)
		})
	})
	w.aboutState.mu.Unlock()
}

func (w *SettingsWindow) buildPageAbout() *Page {
	return &Page{
		ID:              PageAbout,
		Title:           i18n.T("settings.about.title"),
		Icon:            "about",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:        sectionID(PageAbout, "About"),
				Frameless: true,
				Items: []*Item{
					{
						Title:       "BeePlayer",
						Description: i18n.T("settings.about.tagline"),
						Keywords: []string{
							"about", "version", "update", "check for updates", "automatic updates",
							"vidbee", "lmspeed", "share", "feedback", "github", "email", "website", "license", "mpl",
							i18n.T("settings.about.checkUpdates"),
							i18n.T("settings.about.autoUpdates"),
							i18n.T("settings.about.licenseTitle"),
							i18n.T("settings.about.thirdPartyLicenses"),
						},
						Render: func(rc *renderCtx) {
							w.renderAboutPageBody(rc)
						},
					},
				},
			},
		},
	}
}

func aboutPillBg(sc kubaiColors) s.Color {
	if sc.dark {
		return s.RGBA(255, 255, 255, 0.08)
	}
	return s.RGBA(0, 0, 0, 0.06)
}

func aboutPillHoverBg(sc kubaiColors) s.Color {
	if sc.dark {
		return s.RGBA(255, 255, 255, 0.14)
	}
	return s.RGBA(0, 0, 0, 0.11)
}

func aboutPrimaryPillStyle(colors func() kubaiColors) s.Attr {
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
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.primaryBg),
				s.TextColor(sc.primaryText),
				s.Hover(s.Background(sc.primaryHover)),
				s.Pressed(s.Background(sc.primaryPressed)),
			)
		}),
	)
}

func aboutQuietPillStyle(colors func() kubaiColors, height float32) s.Attr {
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
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(aboutPillBg(sc)),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(aboutPillHoverBg(sc))),
			)
		}),
	)
}

func aboutCardContainer(rc *renderCtx, label string, body func()) {
	scFn := func() studio.Colors { return toStudioColors(rc.sc()) }
	if rc != nil && rc.embedded {
		studio.SoftCard(label, scFn, s.Attr{}, body)
		return
	}
	studio.StudioCard(label, scFn, studioCardLightShadowAttr(rc.sc), body)
}

func (w *SettingsWindow) renderAboutPageBody(rc *renderCtx) {
	ui.OnCleanup(w.aboutState.stopTimers)
	ui.Column().
		Label("Settings About Page").
		Style(s.Width(s.Fill), s.Gap(16)).
		Children(func() {
			w.renderAboutHeroCard(rc)
			w.renderAboutCompanionCards(rc)
			w.renderAboutShareCard(rc)
			w.renderAboutSupportCard(rc)
		})
}

func (w *SettingsWindow) renderAboutHeroCard(rc *renderCtx) {
	cfg := w.deps.Config
	autoUpdateSig := bindPref(cfg, config.KeyAutoCheckUpdates,
		func() bool { return cfg.Bool(config.KeyAutoCheckUpdates) },
		func(v bool) {
			_ = cfg.Set(config.KeyAutoCheckUpdates, v)
			_ = cfg.Set(config.KeyAutoDownloadUpdates, v)
		},
	)

	aboutCardContainer(rc, "Settings About Hero Section", func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(16),
			s.Dynamic(func() s.Attr {
				if rc.isCompact() {
					return s.Of(s.Padding(16, 16), s.Wrap(true))
				}
				return s.Padding(18, 20)
			}),
		).Children(func() {
			w.deps.Actions.LogoButton(func() {
				studio.BrandAppIcon(54).Label("About BeePlayer Logo").Style(s.Radius(14))
			})

			ui.Column().Style(
				s.Grow(1),
				s.Align(s.Start),
				s.Gap(4),
				s.Dynamic(func() s.Attr {
					if rc.isCompact() {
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
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					ui.Text(w.aboutVersionLabel()).
						Label("Settings About Version").
						Style(
							s.FontSize(12.5),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
				})

				ui.Text(i18n.T("settings.about.tagline")).Style(
					s.FontSize(12.5),
					s.LineHeight(1.45),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})

			ui.Column().Style(
				s.Gap(5),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if rc.isCompact() {
						return s.Align(s.Start)
					}
					return s.Align(s.End)
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
					ui.ButtonBase().
						Label("BeePlayer GitHub").
						Tooltip(i18n.T("settings.about.githubTooltip")).
						OnClick(func() { w.openAboutExternalURL(aboutGitHubURL) }).
						Style(
							aboutQuietPillStyle(rc.sc, 32),
							s.Width(32),
							s.Padding(0),
						).Children(func() {
						ui.Icon(aboutGitHubSVG).Style(
							s.Width(15),
							s.Height(15),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
					})

					checkLabel := i18n.T("settings.about.checkUpdates")
					ui.ButtonBase().
						Label(checkLabel).
						OnClick(func() { w.triggerAboutCheckUpdates() }).
						Style(aboutPrimaryPillStyle(rc.sc)).
						Children(func() {
							kubaiLineIconView("rotate-cw", 13, 2.0, func(dark bool) s.Color {
								if dark {
									return kubaiDarkColors.primaryText
								}
								return kubaiLightColors.primaryText
							})
							ui.Text(checkLabel).Role(ui.RoleNone).Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().primaryText) }),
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
							s.Dynamic(func() s.Attr { return s.Background(rc.sc().positive) }),
						)
						ui.Text(i18n.T("settings.about.upToDate")).
							Label("Settings Update Status").
							Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
					})
				})
			})
		})

		renderInsetHairline(rc, rc.cardPadX(), i18n.T("settings.about.autoUpdates"))

		autoTitle := i18n.T("settings.about.autoUpdates")
		renderCompactInlineRowShell(rc, "", autoTitle, i18n.T("settings.about.autoUpdatesDesc"), config.KeyAutoCheckUpdates, func() {
			settingsSwitch(rc, autoUpdateSig, "").Label(autoTitle)
		})
	})
}

func (w *SettingsWindow) renderAboutCompanionCards(rc *renderCtx) {
	promos := []struct {
		name   string
		desc   string
		url    string
		bitmap *ui.Bitmap
	}{
		{
			name:   "VidBee",
			desc:   i18n.T("settings.about.vidbeeDesc"),
			url:    aboutVidBeeURL,
			bitmap: studio.CompanionVidBeeBitmap(),
		},
		{
			name:   "LMSpeed",
			desc:   i18n.T("settings.about.lmspeedDesc"),
			url:    aboutLMSpeedURL,
			bitmap: studio.CompanionLMSpeedBitmap(),
		},
	}

	visitText := i18n.T("settings.about.visit")
	ui.Row().Style(
		s.Width(s.Fill),
		s.Gap(14),
		s.Align(s.Stretch),
		s.Dynamic(func() s.Attr {
			if rc.isCompact() {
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
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						sizeAttr := s.Of(s.Grow(1), s.Width(0))
						if rc.isCompact() {
							sizeAttr = s.Width(s.Fill)
						}
						bg := sc.cardBg
						if rc.embedded {
							bg = studio.SoftCardBg(toStudioColors(sc))
						}
						return s.Of(
							sizeAttr,
							s.Background(bg),
							s.Hover(s.Background(rc.rowHoverBg(sc))),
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
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
						ui.ButtonBase().
							Label(visitLabel).
							OnClick(func() { w.openAboutExternalURL(p.url) }).
							Style(aboutQuietPillStyle(rc.sc, 26), s.Padding(0, 10)).
							Children(func() {
								kubaiLineIconView("external-link", 12, 1.8, kubaiMutedIconColor)
								ui.Text(visitText).Role(ui.RoleNone).Style(
									s.FontSize(11.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
								)
							})
					})

					ui.Text(p.desc).Style(
						s.FontSize(12),
						s.LineHeight(1.45),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})
			})
		}
	})
}

func (w *SettingsWindow) renderAboutShareCard(rc *renderCtx) {
	copyLinkText := i18n.T("settings.about.copyLink")
	copiedText := i18n.T("common.copied")

	actionBtn := func(text, iconName string, onClick func()) {
		ui.ButtonBase().
			Label(text).
			OnClick(onClick).
			Style(aboutQuietPillStyle(rc.sc, 28)).
			Children(func() {
				if iconName != "" {
					kubaiLineIconView(iconName, 12.5, 1.75, kubaiMutedIconColor)
				}
				ui.Text(text).Role(ui.RoleNone).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
			})
	}

	aboutCardContainer(rc, "Settings About Share Section", func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(14),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				if rc.isCompact() {
					return s.Of(
						s.Padding(13, 16),
						s.Wrap(true),
						s.Hover(s.Background(rc.rowHoverBg(rc.sc()))),
					)
				}
				return s.Of(
					s.Padding(13, 20),
					s.Hover(s.Background(rc.rowHoverBg(rc.sc()))),
				)
			}),
		).Children(func() {
			ui.Column().Style(
				s.Grow(1),
				s.Align(s.Start),
				s.Gap(2),
				s.Dynamic(func() s.Attr {
					if rc.isCompact() {
						return s.MinWidth(180)
					}
					return s.MinWidth(0)
				}),
			).Children(func() {
				ui.Text(i18n.T("settings.about.shareTitle")).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				ui.Text(i18n.T("settings.about.shareRecommend")).Style(
					s.FontSize(12),
					s.LineHeight(1.4),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})
			ui.Row().Style(
				s.Align(s.Center),
				s.Gap(6),
				s.Dynamic(func() s.Attr {
					if rc.isCompact() {
						return s.Wrap(true)
					}
					return s.NoShrink(true)
				}),
			).Children(func() {
				actionBtn(i18n.T("settings.about.shareX"), "share-2", func() { w.openAboutExternalURL(aboutShareXURL) })
				actionBtn(i18n.T("settings.about.shareFacebook"), "globe", func() { w.openAboutExternalURL(aboutShareFBURL) })

				ui.ButtonBase().
					Label(copyLinkText).
					OnClick(func() { w.copyAboutWebsiteLink() }).
					Style(
						aboutQuietPillStyle(rc.sc, 28),
						s.Dynamic(func() s.Attr {
							if w.aboutState.copied.Get() {
								return s.Background(rc.sc().positive.Alpha(0.16))
							}
							return s.Attr{}
						}),
					).Children(func() {
					ui.Show(func() bool { return !w.aboutState.copied.Get() }, func() {
						kubaiLineIconView("copy", 12.5, 1.8, kubaiMutedIconColor)
					})
					ui.Show(func() bool { return w.aboutState.copied.Get() }, func() {
						kubaiLineIconView("check", 12.5, 2.2, func(bool) s.Color {
							return rc.sc().positive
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
								return s.TextColor(rc.sc().positive)
							}
							return s.TextColor(rc.sc().textPrimary)
						}),
					)
				})
			})
		})

		renderInsetHairline(rc, rc.cardPadX(), i18n.T("settings.about.followHandle"))

		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(14),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				if rc.isCompact() {
					return s.Of(
						s.Padding(12, 16),
						s.Wrap(true),
						s.Hover(s.Background(rc.rowHoverBg(rc.sc()))),
					)
				}
				return s.Of(
					s.Padding(12, 20),
					s.Hover(s.Background(rc.rowHoverBg(rc.sc()))),
				)
			}),
		).Children(func() {
			ui.Text(i18n.T("settings.about.followDev")).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
			actionBtn(i18n.T("settings.about.followHandle"), "external-link", func() { w.openAboutExternalURL(aboutFollowXURL) })
		})
	})
}

func (w *SettingsWindow) renderAboutSupportRow(rc *renderCtx, title, desc string, controls func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(14),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			if rc.isCompact() {
				return s.Of(
					s.Padding(12, 16),
					s.Wrap(true),
					s.Hover(s.Background(rc.rowHoverBg(rc.sc()))),
				)
			}
			return s.Of(
				s.Padding(12, 20),
				s.Hover(s.Background(rc.rowHoverBg(rc.sc()))),
			)
		}),
	).Children(func() {
		ui.Column().Style(
			s.Grow(1),
			s.Align(s.Start),
			s.Gap(2),
			s.Dynamic(func() s.Attr {
				if rc.isCompact() {
					return s.MinWidth(160)
				}
				return s.MinWidth(0)
			}),
		).Children(func() {
			ui.Text(title).Style(
				s.FontSize(13.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
			)
			ui.Text(desc).Style(
				s.FontSize(12),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		})

		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if rc.isCompact() {
					return s.Wrap(true)
				}
				return s.NoShrink(true)
			}),
		).Children(controls)
	})
}

func (w *SettingsWindow) renderAboutSupportCard(rc *renderCtx) {
	supportBtn := func(label, a11yLabel, iconName string, onClick func()) {
		if a11yLabel == "" {
			a11yLabel = label
		}
		ui.ButtonBase().
			Label(a11yLabel).
			OnClick(onClick).
			Style(aboutQuietPillStyle(rc.sc, 28)).
			Children(func() {
				if iconName == "github" {
					ui.Icon(aboutGitHubSVG).Style(
						s.Width(13),
						s.Height(13),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
				} else if iconName != "" {
					kubaiLineIconView(iconName, 12.5, 1.75, kubaiMutedIconColor)
				}
				ui.Text(label).Role(ui.RoleNone).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
			})
	}

	aboutCardContainer(rc, "Settings About Support Section", func() {
		w.renderAboutSupportRow(rc,
			i18n.T("settings.about.feedbackTitle"),
			i18n.T("settings.about.feedbackDesc"),
			func() {
				supportBtn("GitHub", "GitHub", "github", func() { w.openAboutExternalURL(aboutIssuesURL) })
				supportBtn(i18n.T("settings.about.emailBtn"), i18n.T("settings.about.emailFeedbackLabel"), "mail", func() { w.openAboutExternalURL(aboutFeedbackMailTo) })
			},
		)

		renderInsetHairline(rc, rc.cardPadX(), i18n.T("settings.about.emailSupportTitle"))

		w.renderAboutSupportRow(rc,
			i18n.T("settings.about.emailSupportTitle"),
			i18n.T("settings.about.emailSupportDesc"),
			func() {
				supportBtn("team@beeplayer.org", "", "", func() { w.openAboutExternalURL(aboutSupportMailTo) })
			},
		)

		renderInsetHairline(rc, rc.cardPadX(), i18n.T("settings.about.websiteTitle"))

		w.renderAboutSupportRow(rc,
			i18n.T("settings.about.websiteTitle"),
			i18n.T("settings.about.websiteDesc"),
			func() {
				supportBtn(i18n.T("settings.about.visit"), i18n.T("settings.about.visitWebsiteLabel"), "external-link", func() { w.openAboutExternalURL(aboutWebsiteURL) })
			},
		)

		renderInsetHairline(rc, rc.cardPadX(), i18n.T("settings.about.licenseTitle"))

		w.renderAboutSupportRow(rc,
			i18n.T("settings.about.licenseTitle"),
			i18n.T("settings.about.licenseDesc"),
			func() {
				supportBtn("MPL-2.0", "", "", func() { w.openAboutExternalURL(aboutLicenseURL) })
				supportBtn(i18n.T("settings.about.thirdPartyLicenses"), "", "external-link", func() { w.openAboutExternalURL(aboutThirdPartyLicensesURL) })
			},
		)
	})
}
