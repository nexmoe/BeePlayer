package settings

import (
	"bytes"
	_ "embed"
	"image/png"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

//go:embed assets/beeplayer.png
var aboutBeePlayerPNG []byte

//go:embed assets/vidbee.png
var aboutVidBeePNG []byte

//go:embed assets/lmspeed.png
var aboutLMSpeedPNG []byte

var (
	aboutLogosOnce   sync.Once
	aboutBeePlayerBm *ui.Bitmap
	aboutVidBeeBm    *ui.Bitmap
	aboutLMSpeedBm   *ui.Bitmap
)

func decodeAboutPNG(data []byte) *ui.Bitmap {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

func loadAboutLogos() {
	aboutLogosOnce.Do(func() {
		aboutBeePlayerBm = decodeAboutPNG(aboutBeePlayerPNG)
		aboutVidBeeBm = decodeAboutPNG(aboutVidBeePNG)
		aboutLMSpeedBm = decodeAboutPNG(aboutLMSpeedPNG)
	})
}

const (
	aboutWebsiteURL     = "https://beeplayer.org"
	aboutGitHubURL      = "https://github.com/nexmoe/BeePlayer"
	aboutIssuesURL      = "https://github.com/nexmoe/BeePlayer/issues"
	aboutLicenseURL     = "https://github.com/nexmoe/BeePlayer/blob/main/LICENSE"
	aboutVidBeeURL      = "https://vidbee.org"
	aboutLMSpeedURL     = "https://lmspeed.net"
	aboutShareXURL      = "https://x.com/intent/tweet?text=Check%20out%20BeePlayer%20%E2%80%94%20a%20fast%2C%20modern%2C%20open-source%20media%20player&url=https%3A%2F%2Fbeeplayer.org"
	aboutShareFBURL     = "https://www.facebook.com/sharer/sharer.php?u=https%3A%2F%2Fbeeplayer.org"
	aboutFollowXURL     = "https://x.com/nexmoe"
	aboutFeedbackMailTo = "mailto:team@beeplayer.org?subject=BeePlayer%20Feedback"
	aboutSupportMailTo  = "mailto:team@beeplayer.org"
)

// AboutPageState manages interactive state for the About settings page.
type AboutPageState struct {
	w *SettingsWindow

	copied        *ui.Signal[bool]
	updateChecked *ui.Signal[bool]

	mu           sync.Mutex
	copiedTimer  *time.Timer
	openExternal func(url string)
}

func newAboutPageState(w *SettingsWindow) *AboutPageState {
	return &AboutPageState{
		w:             w,
		copied:        ui.NewSignal(false),
		updateChecked: ui.NewSignal(false),
		openExternal: func(url string) {
			go func() { _ = mygo.Shell.OpenExternal(url) }()
		},
	}
}

func (as *AboutPageState) openURL(url string) {
	if url == "" {
		return
	}
	as.mu.Lock()
	fn := as.openExternal
	as.mu.Unlock()
	if fn != nil {
		fn(url)
	}
}

func (as *AboutPageState) versionLabel() string {
	v := strings.TrimSpace(as.w.deps.Version)
	if v == "" {
		return "v0.1.0"
	}
	if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "V") {
		v = "v" + v
	}
	return v
}

// CheckForUpdates invokes the host update callback if configured and displays the status text.
func (as *AboutPageState) CheckForUpdates() {
	if as.w.deps.OnCheckForUpdates != nil {
		as.w.deps.OnCheckForUpdates()
	}
	as.updateChecked.Set(true)
}

func (as *AboutPageState) stopTimers() {
	as.mu.Lock()
	if as.copiedTimer != nil {
		as.copiedTimer.Stop()
		as.copiedTimer = nil
	}
	as.mu.Unlock()
}

// CopyLink copies https://beeplayer.org to the system clipboard and flips the button to Copied for 2s.
func (as *AboutPageState) CopyLink() {
	if ctx := ui.Current(); ctx != nil {
		ctx.WriteClipboard(aboutWebsiteURL)
	} else if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(aboutWebsiteURL)
	}
	as.copied.Set(true)

	dispatch := uiDispatcher()
	as.mu.Lock()
	if as.copiedTimer != nil {
		as.copiedTimer.Stop()
	}
	as.copiedTimer = time.AfterFunc(2*time.Second, func() {
		dispatch(func() {
			as.copied.Set(false)
		})
	})
	as.mu.Unlock()
}

func aboutHoneyBtnStyle() s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 12),
		s.Radius(8),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(6),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Background(s.Hex("#F59E0B")),
		s.BorderColor(s.Hex("#D97706")),
		s.TextColor(s.Hex("#FFFFFF")),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(217, 119, 6, 0.24)}),
		s.Hover(s.Background(s.Hex("#D97706"))),
		s.Pressed(s.Background(s.Hex("#B45309"))),
	)
}

func aboutTileIconColor(dark bool) s.Color {
	if dark {
		return s.Hex("#D4D4D4")
	}
	return s.Hex("#404040")
}

func aboutBtnIconColor(dark bool) s.Color {
	if dark {
		return kubaiDarkColors.textPrimary
	}
	return kubaiLightColors.textPrimary
}

func aboutIconActionBtn(rc *renderCtx, text, a11yLabel, iconName string, onClick func()) ui.Element {
	if a11yLabel == "" {
		a11yLabel = text
	}
	return ui.ButtonBase().
		Label(a11yLabel).
		OnClick(onClick).
		Style(
			kubaiSecondaryBtnStyle(rc.sc),
			s.Padding(0, 10),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(5),
			s.NoShrink(true),
		).Children(func() {
		if iconName == "github" {
			githubMarkIconView(13, s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textPrimary)
			}))
		} else if iconName != "" {
			kubaiLineIconView(iconName, 13, 1.75, aboutBtnIconColor)
		}
		ui.Text(text).Role(ui.RoleNone).Style(
			s.FontSize(12),
			s.FontWeight(s.Medium),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)
	})
}

func aboutCardShell(rc *renderCtx) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Radius(12),
		s.BorderWidth(1),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			return s.Of(
				s.Background(sc.cardBg),
				s.BorderColor(sc.cardBorder),
			)
		}),
	)
}

func aboutFullHairline(rc *renderCtx) {
	ui.Divider().Role(ui.RoleNone).Style(
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			return s.Background(rc.sc().hairline)
		}),
	)
}

func (w *SettingsWindow) buildPageAbout() *Page {
	as := w.aboutState
	secID := sectionID(PageAbout, "BeePlayer")

	return &Page{
		ID:              PageAbout,
		Title:           i18n.T("settings.about.title"),
		Icon:            "about",
		Group:           i18n.T("settings.group.extensionsTools"),
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:        secID,
				Frameless: true,
				Items: []*Item{
					{
						Title:       "BeePlayer",
						Description: i18n.T("settings.about.tagline"),
						Keywords:    []string{"beeplayer", "version", "about", "check for updates", "github", "updates"},
						Children: []*Item{
							{
								Title:       i18n.T("settings.about.autoUpdates"),
								Description: i18n.T("settings.about.autoUpdatesDesc"),
								PrefKey:     config.KeyAutoCheckUpdates,
								Keywords:    []string{"updates", "automatic", "auto update", "check", "download"},
							},
							{
								Title:       "VidBee",
								Description: i18n.T("settings.about.vidbeeDesc"),
								Keywords:    []string{"vidbee", "ecosystem", "companion", "download", "ai"},
							},
							{
								Title:       "LMSpeed",
								Description: i18n.T("settings.about.lmspeedDesc"),
								Keywords:    []string{"lmspeed", "ecosystem", "companion", "llm", "api"},
							},
							{
								Title:       i18n.T("settings.about.shareTitle"),
								Description: i18n.T("settings.about.shareRecommend"),
								Keywords:    []string{"share", "copy link", "twitter", "x", "facebook", "follow", "nexmoe"},
							},
							{
								Title:       i18n.T("settings.about.feedbackTitle"),
								Description: i18n.T("settings.about.feedbackDesc"),
								Keywords:    []string{"feedback", "issues", "bugs", "github", "email"},
							},
							{
								Title:       i18n.T("settings.about.emailSupportTitle"),
								Description: i18n.T("settings.about.emailSupportDesc"),
								Keywords:    []string{"email", "support", "contact", "team@beeplayer.org"},
							},
							{
								Title:       i18n.T("settings.about.websiteTitle"),
								Description: i18n.T("settings.about.websiteDesc"),
								Keywords:    []string{"website", "homepage", "beeplayer.org", "roadmap"},
							},
							{
								Title:       i18n.T("settings.about.licenseTitle"),
								Description: i18n.T("settings.about.licenseDesc"),
								Keywords:    []string{"license", "open-source", "mpl", "mpl-2.0", "mozilla"},
							},
						},
						Render: func(rc *renderCtx) {
							loadAboutLogos()
							ui.OnCleanup(as.stopTimers)
							ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
								w.renderAboutMainCard(rc, as, secID)
								w.renderAboutEcosystemCards(rc, as)
								w.renderAboutShareCard(rc, as)
								w.renderAboutSupportCard(rc, as)
							})
						},
					},
				},
			},
		},
	}
}

func (w *SettingsWindow) renderAboutMainCard(rc *renderCtx, as *AboutPageState, secID string) {
	cfg := w.deps.Config
	autoUpdateSig := bindPref(cfg, config.KeyAutoCheckUpdates,
		func() bool { return cfg.Bool(config.KeyAutoCheckUpdates) },
		func(v bool) {
			_ = cfg.Set(config.KeyAutoCheckUpdates, v)
			_ = cfg.Set(config.KeyAutoDownloadUpdates, v)
		},
	)

	ui.Column().
		Role(ui.RoleNone).
		Label("Settings Card " + secID + " 0").
		Style(aboutCardShell(rc)).
		Children(func() {
			// Row 1: Hero (52x52 real BeePlayer logo + title/version/tagline + GitHub & Check for Updates)
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Gap(16),
				s.Padding(16, 18),
			).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					Label("BeePlayer Logo").
					Style(
						s.Width(52),
						s.Height(52),
						s.Radius(12),
						s.Overflow(s.Clip),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					if aboutBeePlayerBm != nil {
						ui.Image(aboutBeePlayerBm).
							Fit(ui.Contain).
							Style(s.Width(52), s.Height(52), s.Radius(12))
					}
				})

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8), s.Padding(2, 0, 0, 0)).Children(func() {
							ui.Text("BeePlayer").Style(
								s.FontSize(18),
								s.FontWeight(s.Bold),
								s.LetterSpacing(-0.25),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
							)
							ui.Badge(as.versionLabel()).
								Label("BeePlayer Version").
								Style(
									s.Height(20),
									s.Padding(0, 8),
									s.Radius(999),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.FontSize(11),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										sc := rc.sc()
										return s.Of(
											s.Background(sc.primaryBg),
											s.TextColor(sc.primaryText),
										)
									}),
								)
						})

						// Right actions: GitHub square button + warm honey Check for Updates CTA + live status text if checked
						ui.Column().Style(s.Align(s.End), s.Gap(4), s.NoShrink(true)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
								ui.ButtonBase().
									Label("BeePlayer GitHub").
									Tooltip(i18n.T("settings.about.githubTooltip")).
									OnClick(func() { as.openURL(aboutGitHubURL) }).
									Style(
										kubaiSecondaryBtnStyle(rc.sc),
										s.Width(32),
										s.Padding(0),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
									).Children(func() {
									githubMarkIconView(15, s.Dynamic(func() s.Attr {
										return s.TextColor(rc.sc().textPrimary)
									}))
								})

								checkLabel := i18n.T("settings.about.checkUpdates")
								ui.ButtonBase().
									Label(checkLabel).
									OnClick(func() { as.CheckForUpdates() }).
									Style(aboutHoneyBtnStyle(), s.NoShrink(true)).
									Children(func() {
										kubaiLineIconView("rotate-cw", 13, 2.0, func(bool) s.Color {
											return s.Hex("#FFFFFF")
										})
										ui.Text(checkLabel).Role(ui.RoleNone).Style(
											s.FontSize(12),
											s.FontWeight(s.Semibold),
											s.SingleLine(true),
											s.TextColor(s.Hex("#FFFFFF")),
										)
									})
							})

							ui.Show(func() bool { return as.updateChecked.Get() }, func() {
								ui.Text(func() string {
									return i18n.T("settings.about.upToDate")
								}).Label("Update Status").Style(
									s.FontSize(11),
									s.FontWeight(s.Medium),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
								)
							})
						})
					})

					ui.Text(i18n.T("settings.about.tagline")).Style(
						s.FontSize(12.5),
						s.LineHeight(1.5),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})
			})

			aboutFullHairline(rc)

			// Row 2: Automatic Updates
			autoTitle := i18n.T("settings.about.autoUpdates")
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(12),
				s.Padding(15, 18),
				ui.Animate(settingsRowTransition),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					if rc.isHighlighted(autoTitle, config.KeyAutoCheckUpdates) {
						return s.Background(sc.brand.Alpha(0.12))
					}
					return s.Hover(s.Background(sc.hoverBg))
				}),
			).Children(func() {
				ui.Column().Role(ui.RoleNone).Label("Row Text " + autoTitle).Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(autoTitle).Style(
						s.FontSize(13.5),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
					ui.Text(i18n.T("settings.about.autoUpdatesDesc")).Style(
						s.FontSize(12),
						s.LineHeight(1.4),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})

				ui.Switch(autoUpdateSig, "").Label(autoTitle)
			})
		})
}

func (w *SettingsWindow) renderAboutEcosystemCards(rc *renderCtx, as *AboutPageState) {
	promos := []struct {
		name      string
		desc      string
		url       string
		logoLabel string
		bitmap    *ui.Bitmap
	}{
		{
			name:      "VidBee",
			desc:      i18n.T("settings.about.vidbeeDesc"),
			url:       aboutVidBeeURL,
			logoLabel: "VidBee Logo",
			bitmap:    aboutVidBeeBm,
		},
		{
			name:      "LMSpeed",
			desc:      i18n.T("settings.about.lmspeedDesc"),
			url:       aboutLMSpeedURL,
			logoLabel: "LMSpeed Logo",
			bitmap:    aboutLMSpeedBm,
		},
	}

	visitText := i18n.T("settings.about.visit")

	ui.Row().Style(
		s.Width(s.Fill),
		s.Gap(14),
		s.Align(s.Stretch),
	).Children(func() {
		for _, promo := range promos {
			p := promo
			visitLabel := i18n.Tf("settings.about.visitProduct", map[string]any{"name": p.name})
			ui.Column().
				Role(ui.RoleNone).
				Label("Promo Card " + p.name).
				Style(
					s.Grow(1),
					s.Width(0),
					s.MinWidth(0),
					s.Padding(16),
					s.Radius(12),
					s.BorderWidth(1),
					s.Gap(12),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(
							s.Background(sc.cardBg),
							s.BorderColor(sc.cardBorder),
						)
					}),
				).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Start), s.Gap(12)).Children(func() {
					ui.Box().
						Role(ui.RoleNone).
						Label(p.logoLabel).
						Style(
							s.Width(40),
							s.Height(40),
							s.Radius(10),
							s.BorderWidth(1),
							s.Overflow(s.Clip),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								sc := rc.sc()
								return s.Of(
									s.Background(sc.tileSurface),
									s.BorderColor(sc.cardBorder),
								)
							}),
						).Children(func() {
						if p.bitmap != nil {
							ui.Image(p.bitmap).
								Fit(ui.Contain).
								Style(s.Width(36), s.Height(36), s.Radius(8))
						}
					})

					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(p.name).Style(
							s.FontSize(14),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
						ui.Text(p.desc).Style(
							s.FontSize(12),
							s.LineHeight(1.5),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					})
				})

				ui.ButtonBase().
					Label(visitLabel).
					OnClick(func() { as.openURL(p.url) }).
					Style(
						kubaiSecondaryBtnStyle(rc.sc),
						s.Width(s.Fill),
						s.Height(32),
						s.MinHeight(32),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(6),
					).Children(func() {
					kubaiLineIconView("external-link", 13.5, 1.75, aboutBtnIconColor)
					ui.Text(visitText).Role(ui.RoleNone).Style(
						s.FontSize(12.5),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
					)
				})
			})
		}
	})
}

func (w *SettingsWindow) renderAboutShareCard(rc *renderCtx, as *AboutPageState) {
	copyLinkText := i18n.T("settings.about.copyLink")
	copiedText := i18n.T("common.copied")

	ui.Column().
		Role(ui.RoleNone).
		Style(aboutCardShell(rc), s.Padding(16, 18), s.Gap(12)).
		Children(func() {
			ui.Text(i18n.T("settings.about.shareTitle")).Style(
				s.FontSize(14),
				s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
			)

			// Row 1: Recommend BeePlayer + Share on X / Share on Facebook / Copy Link
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14)).Children(func() {
				ui.Text(i18n.T("settings.about.shareRecommend")).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.LineHeight(1.45),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					aboutIconActionBtn(rc, i18n.T("settings.about.shareX"), "", "share-2", func() { as.openURL(aboutShareXURL) })
					aboutIconActionBtn(rc, i18n.T("settings.about.shareFacebook"), "", "globe", func() { as.openURL(aboutShareFBURL) })

					ui.ButtonBase().
						Label(copyLinkText).
						OnClick(func() { as.CopyLink() }).
						Style(
							kubaiPrimaryBtnStyle(rc.sc),
							s.Padding(0, 11),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(5),
							s.NoShrink(true),
						).Children(func() {
						ui.Show(func() bool { return !as.copied.Get() }, func() {
							kubaiLineIconView("copy", 12.5, 1.85, func(dark bool) s.Color {
								if dark {
									return kubaiDarkColors.primaryText
								}
								return kubaiLightColors.primaryText
							})
						})
						ui.Show(func() bool { return as.copied.Get() }, func() {
							kubaiLineIconView("check", 12.5, 2.2, func(dark bool) s.Color {
								if dark {
									return kubaiDarkColors.primaryText
								}
								return kubaiLightColors.primaryText
							})
						})
						ui.Text(func() string {
							if as.copied.Get() {
								return copiedText
							}
							return copyLinkText
						}).Role(ui.RoleNone).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().primaryText) }),
						)
					})
				})
			})

			// Row 2: Follow developer on X
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14)).Children(func() {
				ui.Text(i18n.T("settings.about.followDev")).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.LineHeight(1.45),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				aboutIconActionBtn(rc, i18n.T("settings.about.followHandle"), "", "external-link", func() { as.openURL(aboutFollowXURL) })
			})
		})
}

func (w *SettingsWindow) renderAboutSupportRow(rc *renderCtx, iconName, title, desc string, controls func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(14),
		s.Padding(16, 18),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if rc.isHighlighted(title, "") {
				return s.Background(sc.brand.Alpha(0.12))
			}
			return s.Hover(s.Background(sc.hoverBg))
		}),
	).Children(func() {
		// 34x34 soft rounded neutral icon tile matching VidBee's Feedback & Support rows
		ui.Box().
			Role(ui.RoleNone).
			Label("Support Icon " + iconName).
			Style(
				s.Width(34),
				s.Height(34),
				s.Radius(9),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.Background(rc.sc().mutedBg)
				}),
			).Children(func() {
			kubaiLineIconView(iconName, 16, 1.65, aboutTileIconColor)
		})

		ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(13.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
			)
			ui.Text(desc).Style(
				s.FontSize(12),
				s.LineHeight(1.4),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(controls)
	})
}

func (w *SettingsWindow) renderAboutSupportCard(rc *renderCtx, as *AboutPageState) {
	ui.Column().
		Role(ui.RoleNone).
		Style(aboutCardShell(rc)).
		Children(func() {
			// Row 1: Feedback & Issues
			w.renderAboutSupportRow(rc, "message-square",
				i18n.T("settings.about.feedbackTitle"),
				i18n.T("settings.about.feedbackDesc"),
				func() {
					aboutIconActionBtn(rc, "GitHub", "GitHub", "github", func() { as.openURL(aboutIssuesURL) })
					aboutIconActionBtn(rc, i18n.T("settings.about.emailBtn"), i18n.T("settings.about.emailFeedbackLabel"), "mail", func() { as.openURL(aboutFeedbackMailTo) })
				},
			)

			aboutFullHairline(rc)

			// Row 2: Email Support
			w.renderAboutSupportRow(rc, "mail",
				i18n.T("settings.about.emailSupportTitle"),
				i18n.T("settings.about.emailSupportDesc"),
				func() {
					ui.Button("team@beeplayer.org").
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() { as.openURL(aboutSupportMailTo) })
				},
			)

			aboutFullHairline(rc)

			// Row 3: Official Website
			w.renderAboutSupportRow(rc, "link",
				i18n.T("settings.about.websiteTitle"),
				i18n.T("settings.about.websiteDesc"),
				func() {
					ui.Button(i18n.T("settings.about.visit")).
						Label(i18n.T("settings.about.visitWebsiteLabel")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() { as.openURL(aboutWebsiteURL) })
				},
			)

			aboutFullHairline(rc)

			// Row 4: Open-Source License
			w.renderAboutSupportRow(rc, "book-open",
				i18n.T("settings.about.licenseTitle"),
				i18n.T("settings.about.licenseDesc"),
				func() {
					ui.Button("MPL-2.0").
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() { as.openURL(aboutLicenseURL) })
				},
			)
		})
}
