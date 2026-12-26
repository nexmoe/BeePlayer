package welcome

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func detailFavoriteStarColor(dark bool) s.Color {
	if dark {
		return s.Hex("#FBBF24")
	}
	return s.Hex("#F59E0B")
}

func detailBrandIconColor(dark bool) s.Color {
	if dark {
		return studio.DarkColors.Brand
	}
	return studio.LightColors.Brand
}

func detailPositiveIconColor(dark bool) s.Color {
	if dark {
		return studio.DarkColors.Positive
	}
	return studio.LightColors.Positive
}

func detailDangerIconColor(dark bool) s.Color {
	if dark {
		return studio.DarkColors.Danger
	}
	return studio.LightColors.Danger
}

func detailFavoriteBtnStyle(active bool, colors func() studio.Colors) s.Attr {
	if !active {
		return s.Of(
			studio.SecondaryBtnStyle(colors),
			s.Grow(1),
			s.MinWidth(0),
			s.Height(34),
			s.MinHeight(34),
			s.Padding(0, 12),
			s.Radius(9),
			s.Gap(6),
			s.Align(s.Center),
			s.Justify(s.Center),
		)
	}
	return s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 12),
		s.Radius(9),
		s.BorderWidth(1),
		s.Gap(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			amber := s.Hex("#F59E0B")
			if colors().Dark {
				return s.Of(
					s.Background(amber.Alpha(0.18)),
					s.BorderColor(amber.Alpha(0.45)),
					s.TextColor(s.Hex("#FCD34D")),
					s.Hover(s.Background(amber.Alpha(0.26)), s.BorderColor(amber.Alpha(0.60))),
				)
			}
			return s.Of(
				s.Background(amber.Alpha(0.12)),
				s.BorderColor(amber.Alpha(0.38)),
				s.TextColor(s.Hex("#B45309")),
				s.Hover(s.Background(amber.Alpha(0.18)), s.BorderColor(amber.Alpha(0.52))),
			)
		}),
	)
}

func detailPlayCTAColor(dark bool) s.Color {
	if dark {
		return s.Hex("#111827")
	}
	return s.Hex("#FFFFFF")
}

func detailSmartTargetEpisode(det *MediaDetail) (*Episode, bool) {
	if det == nil || det.Kind != MediaSeries || len(det.Seasons) == 0 {
		return nil, false
	}
	// Prefer an in-progress unwatched episode first.
	for si := range det.Seasons {
		for ei := range det.Seasons[si].Episodes {
			ep := &det.Seasons[si].Episodes[ei]
			if ep.Progress > 0 && !ep.Watched {
				return ep, true
			}
		}
	}
	// Next prefer the first unwatched episode.
	for si := range det.Seasons {
		for ei := range det.Seasons[si].Episodes {
			ep := &det.Seasons[si].Episodes[ei]
			if !ep.Watched {
				return ep, true
			}
		}
	}
	// Fallback to the first episode.
	for si := range det.Seasons {
		if len(det.Seasons[si].Episodes) > 0 {
			return &det.Seasons[si].Episodes[0], true
		}
	}
	return nil, false
}

func detailPlayCTALabel(det *MediaDetail) string {
	if det == nil {
		return i18n.T("welcome.detail.play")
	}
	if ep, ok := detailSmartTargetEpisode(det); ok {
		if ep.Progress > 0 {
			return i18n.Tf("welcome.detail.resumeEpisode", map[string]any{
				"season":  ep.SeasonNum,
				"episode": ep.EpisodeNum,
				"time":    model.FormatVideoTime(ep.Progress.Seconds(), false),
			})
		}
		return i18n.Tf("welcome.detail.playEpisode", map[string]any{
			"season":  ep.SeasonNum,
			"episode": ep.EpisodeNum,
		})
	}
	if det.Position > 0 {
		return i18n.Tf("welcome.detail.resumeAt", map[string]any{
			"time": model.FormatVideoTime(det.Position.Seconds(), false),
		})
	}
	return i18n.T("welcome.detail.play")
}

func detailTotalEpisodeCount(det *MediaDetail) int {
	if det == nil {
		return 0
	}
	total := 0
	for _, ssn := range det.Seasons {
		total += len(ssn.Episodes)
	}
	return total
}

func detailMonogram(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "?"
	}
	for _, r := range trimmed {
		return string(unicode.ToUpper(r))
	}
	return "?"
}

var detailCastTintPalette = []s.Color{
	studio.AccentBlue,
	studio.AccentViolet,
	studio.AccentPink,
	studio.AccentOrange,
	studio.AccentGreen,
	studio.AccentCyan,
}

func detailCastTint(name string) s.Color {
	var h uint32
	for _, r := range name {
		h = h*31 + uint32(r)
	}
	return detailCastTintPalette[int(h)%len(detailCastTintPalette)]
}

func (w *WelcomeWindow) detailEvalCtx(det *MediaDetail) map[string]any {
	ctx := w.slotEvalCtx()
	if det != nil {
		ctx["mediaId"] = det.ID
		ctx["mediaKind"] = string(det.Kind)
		ctx["title"] = det.Title
		ctx["year"] = det.Year
		ctx["favorite"] = det.Favorite
		ctx["isOffline"] = det.IsOffline
		ctx["sourceId"] = det.SourceID
	}
	return ctx
}

func (w *WelcomeWindow) renderDetailView(viewCtx context.Context, mediaID string, colors func() studio.Colors) {
	ui.ScrollView().
		Label("Media Detail View").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(0, 0, 36, 0),
			s.Gap(20),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			if w.deps.Library == nil {
				return
			}
			det, ok := w.deps.Library.GetDetail(mediaID)
			if !ok || det == nil {
				ui.Box().Style(s.Width(s.Fill), s.Padding(12, studio.ContentPadX, 0, studio.ContentPadX)).Children(func() {
					studio.StudioCard("Detail Missing Card", colors, s.Of(s.Padding(40, 20), s.Align(s.Center), s.Gap(8)), func() {
						ui.Text(i18n.T("welcome.detail.notFound")).Style(
							s.FontSize(14),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
				})
				return
			}

			evalCtx := w.detailEvalCtx(det)
			slots := w.pluginSlots()

			// 1. Full-Bleed Edge-to-Edge Cinematic Hero Stage (replaceable via welcome.detail.hero)
			renderBuiltinHero := func(extraOverlays []pluginui.SlotMutation) {
				heroArtKey := det.BackdropKey
				if heroArtKey == "" {
					heroArtKey = det.PosterKey
				}
				heroHeight := float32(330)
				if heroArtKey == "" {
					heroHeight = 260
				}
				heroBmp, heroResolved := w.peekPoster("art:" + heroArtKey)
				heroSig := ui.NewSignal(heroBmp)
				if !heroResolved && heroArtKey != "" && w.deps.ArtworkLoader != nil {
					disposed := false
					ui.OnCleanup(func() { disposed = true })
					w.requestArtwork(viewCtx, heroArtKey, func(bmp *ui.Bitmap) {
						w.poster.post(func() {
							if !disposed && bmp != nil {
								heroSig.Set(bmp)
							}
						})
					})
				}

				ui.Box().
					Role(ui.RoleNone).
					Label("Detail Hero Stage").
					Style(
						s.Position(s.Relative),
						s.Width(s.Fill),
						s.Height(heroHeight),
						s.Overflow(s.Clip),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.Background(colors().TileSurface) }),
					).Children(func() {
					artBox := ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Position(s.Absolute),
							s.Insets(0),
							s.ZIndex(0),
							s.Align(s.Center),
							s.Justify(s.Center),
						)
					if det.Kind == MediaVideo {
						artBox.Label("Detail Video Preview")
					}
					artBox.Children(func() {
						ui.Show(func() bool { return heroSig.Get() != nil }, func() {
							img := ui.Image(func() ui.ImageSource { return heroSig.Get() }).
								Fit(ui.Cover).
								Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
							if det.Kind == MediaVideo {
								img.Label("Detail Video Image")
							} else {
								img.Label("Detail Hero Image")
							}
						}, func() {
							iconName := "film"
							if det.Kind == MediaVideo {
								iconName = "play"
							}
							welcomeLineIcon(iconName, 36, 1.3, studio.SubtleIconColor)
						})
					})

					// Seamless bottom canvas dissolve gradient overlay
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(175),
							s.ZIndex(1),
							s.Dynamic(func() s.Attr {
								c := colors().Canvas
								return ui.GradientFill(ui.LinearGradient{
									Angle: 180,
									Stops: []ui.GradientStop{
										{Color: c.Alpha(0.0), At: 0.0},
										{Color: c.Alpha(0.45), At: 0.45},
										{Color: c.Alpha(0.88), At: 0.78},
										{Color: c, At: 1.0},
									},
								})
							}),
						)

					// Title lockup anchored cleanly at dissolved bottom-left
					ui.Column().
						Role(ui.RoleNone).
						Label("Detail Title Lockup").
						Style(
							s.Position(s.Absolute),
							s.Left(studio.ContentPadX),
							s.Right(studio.ContentPadX),
							s.Bottom(12),
							s.ZIndex(2),
							s.Align(s.Start),
							s.Gap(3),
						).Children(func() {
						ui.Text(det.Title).
							Role(ui.RoleNone).
							Label("Detail Hero Title").
							Style(
								s.Width(s.Fill),
								s.FontSize(24),
								s.FontWeight(s.Bold),
								s.LetterSpacing(-0.4),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
						if det.OriginalTitle != "" && det.OriginalTitle != det.Title {
							ui.Text(det.OriginalTitle).Style(
								s.Width(s.Fill),
								s.FontSize(12.5),
								s.FontWeight(s.Medium),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						}
					})

					if len(extraOverlays) > 0 {
						ui.Row().
							Style(
								s.Position(s.Absolute),
								s.Right(studio.ContentPadX),
								s.Bottom(16),
								s.ZIndex(3),
								s.Gap(8),
							).Children(func() {
							for _, mut := range extraOverlays {
								mt := mut
								if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
									if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
										pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{"mediaId": det.ID}))
										continue
									}
								}
								if txt := firstNonEmptyStr(mt.Surface.Badge, mt.Surface.Title); txt != "" {
									ui.Badge(txt).Style(studio.BadgeStyle(colors, mutationBadgeTone(mt)))
								}
							}
						})
					}
				})
			}

			if slots != nil {
				heroRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailHero, []pluginui.BuiltinItem{
					{ID: "hero", AnchorID: "builtin:welcome.detail.hero"},
				}, evalCtx)
				if heroRes.ReplacedBy != nil {
					rep := *heroRes.ReplacedBy
					if rep.Surface.Mode == pluginui.SurfaceModeWebView {
						surfID := firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID, "welcome.detail.hero")
						if host := w.resolveWebViewHost(rep.PluginID, surfID, rep.Surface.Entry); host != nil {
							ui.Box().Label("Plugin Detail Hero").Style(s.Width(s.Fill), s.Padding(8, studio.ContentPadX, 0, studio.ContentPadX)).Children(func() {
								studio.StudioCard("Plugin Detail Hero Card", colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
									w.renderWelcomeWebView(host, "Plugin Detail Hero WebView", 280, colors)
								})
							})
						} else {
							renderBuiltinHero(nil)
						}
					} else if surf, ok := w.resolveSDUISurface(rep.PluginID, firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID)); ok {
						w.renderSDUIWithFallback(surf, w.sduiRenderContext(colors, rep.PluginID, surf.SurfaceID, map[string]any{
							"mediaId": det.ID,
						}), func() {
							renderBuiltinHero(nil)
						})
					} else {
						renderBuiltinHero(nil)
					}
				} else {
					var overlays []pluginui.SlotMutation
					for _, it := range heroRes.Items {
						if it.Mutation != nil {
							overlays = append(overlays, *it.Mutation)
						}
						overlays = append(overlays, it.Augments...)
					}
					overlays = append(overlays, heroRes.SlotAugments...)
					renderBuiltinHero(overlays)
				}
			} else {
				renderBuiltinHero(nil)
			}

			// 2. Signature 2-Column Action + Metadata/Synopsis Band
			ui.Row().
				Role(ui.RoleNone).
				Label("Detail Info Band").
				Style(
					s.Width(s.Fill),
					s.Padding(4, studio.ContentPadX, 0, studio.ContentPadX),
					s.Align(s.Start),
					s.Gap(24),
				).Children(func() {
				// Left Column: Bold Full-Width Play CTA + Secondary Actions + Version Selector
				ui.Column().Style(
					s.Width(236),
					s.NoShrink(true),
					s.Align(s.Stretch),
					s.Gap(10),
				).Children(func() {
					playLabel := detailPlayCTALabel(det)
					ui.ButtonBase().
						Label(playLabel).
						OnClick(func() { w.playDetailMedia(det) }).
						Style(
							s.Width(s.Fill),
							s.Height(40),
							s.MinHeight(40),
							s.Padding(0, 14),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(8),
							s.Cursor(s.CursorPointer),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if colors().Dark {
									return s.Of(
										s.Background(s.Hex("#F9FAFB")),
										s.TextColor(s.Hex("#111827")),
										s.Hover(s.Background(s.Hex("#E5E7EB"))),
										s.Pressed(s.Background(s.Hex("#D1D5DB"))),
									)
								}
								return s.Of(
									s.Background(s.Hex("#111827")),
									s.TextColor(s.Hex("#FFFFFF")),
									s.Hover(s.Background(s.Hex("#1F2937"))),
									s.Pressed(s.Background(s.Hex("#030712"))),
								)
							}),
						).Children(func() {
						welcomeFilledPlayIcon(13, detailPlayCTAColor)
						ui.Text(playLabel).Style(
							s.FontSize(13.5),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.Ellipsis("…"),
						)
					})

					// Single crisp secondary action row beneath Play CTA: Favorite + More Actions (⋯) popover
					moreOpen := ui.NewSignal(false)
					ui.Row().Style(
						s.Width(s.Fill),
						s.Gap(8),
						s.Align(s.Center),
					).Children(func() {
						favLabel := i18n.T("welcome.detail.favorite")
						favWeight := s.Medium
						if det.Favorite {
							favLabel = i18n.T("welcome.detail.favorited")
							favWeight = s.Semibold
						}
						ui.ButtonBase().
							Label(favLabel).
							OnClick(func() {
								_, _ = w.deps.Library.ToggleFavorite(det.ID)
								w.Refresh()
							}).
							Style(detailFavoriteBtnStyle(det.Favorite, colors)).
							Children(func() {
								if det.Favorite {
									welcomeFilledStarIcon(14, detailFavoriteStarColor)
								} else {
									welcomeLineIcon("star", 13.5, 1.75, studio.MutedIconColor)
								}
								ui.Text(favLabel).Style(s.FontSize(12.5), s.FontWeight(favWeight), s.SingleLine(true))
							})

						moreLabel := i18n.T("welcome.detail.moreActions")
						moreBtn := ui.ButtonBase().
							Label(moreLabel).
							Tooltip(moreLabel).
							OnClick(func() {
								moreOpen.Set(!moreOpen.Peek())
							}).
							Style(
								studio.SecondaryBtnStyle(colors),
								s.Width(36),
								s.MinWidth(36),
								s.Height(34),
								s.MinHeight(34),
								s.Padding(0),
								s.Radius(9),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
							).
							Children(func() {
								welcomeMoreDotsIcon(16, studio.MutedIconColor)
							})

						ui.PopoverBase(moreBtn, moreOpen, func(panel ui.Element) {
							panel.Label("Detail More Actions Menu")
							panel.Style(
								s.Width(220),
								s.Padding(6),
								s.Radius(11),
								s.BorderWidth(1),
								ui.Animate(studio.OverlayTransition),
								s.Enter(s.Opacity(0), s.Y(-4), s.Scale(0.97)),
								s.Exit(s.Opacity(0), s.Y(-4), s.Scale(0.97)),
								s.Dynamic(func() s.Attr {
									sc := colors()
									return s.Of(
										s.Background(sc.CardBg),
										s.BorderColor(sc.CardBorder),
										s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: sc.Shadow}),
									)
								}),
							)
							panel.Children(func() {
								menuItemStyle := func(activeBrand, danger bool) s.Attr {
									return s.Of(
										s.Width(s.Fill),
										s.Height(32),
										s.Padding(0, 10),
										s.Radius(7),
										s.Align(s.Center),
										s.Justify(s.Start),
										s.Gap(8),
										s.Cursor(s.CursorPointer),
										ui.Animate(studio.RowTransition),
										s.Dynamic(func() s.Attr {
											sc := colors()
											if danger {
												return s.Of(
													s.Background(s.Transparent),
													s.TextColor(sc.Danger),
													s.Hover(s.Background(sc.Danger.Alpha(0.10))),
												)
											}
											if activeBrand {
												return s.Of(
													s.Background(s.Transparent),
													s.TextColor(sc.Brand),
													s.Hover(s.Background(sc.HoverBg)),
												)
											}
											return s.Of(
												s.Background(s.Transparent),
												s.TextColor(sc.TextPrimary),
												s.Hover(s.Background(sc.HoverBg)),
											)
										}),
									)
								}

								showDownload := !det.IsOffline && !det.IsDownloading && w.deps.Downloads != nil && det.SourceID != "" && det.RemotePath != ""
								showOfflineSection := det.IsOffline || det.IsDownloading || showDownload
								showSourceURL := det.SourceURL != "" && w.deps.Actions.OpenExternalURL != nil

								ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
									if det.IsOffline {
										ui.ButtonBase().
											Label(i18n.T("welcome.detail.viewDownloads")).
											OnClick(func() {
												moreOpen.Set(false)
												w.SelectNav(NavDownloads)
											}).
											Style(menuItemStyle(false, false)).
											Children(func() {
												welcomeLineIcon("check", 14, 2.0, detailPositiveIconColor)
												ui.Text(i18n.T("welcome.detail.viewDownloads")).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.FontSize(12.5),
													s.FontWeight(s.Medium),
													s.SingleLine(true),
													s.Ellipsis("…"),
													s.TextAlign(s.Start),
												)
											})
										if det.OfflineTaskID != "" && w.deps.Downloads != nil {
											taskID := det.OfflineTaskID
											ui.ButtonBase().
												Label(i18n.T("welcome.detail.removeOffline")).
												OnClick(func() {
													moreOpen.Set(false)
													_ = w.deps.Downloads.Delete(taskID)
													w.Refresh()
												}).
												Style(menuItemStyle(false, true)).
												Children(func() {
													welcomeLineIcon("trash", 14, 1.75, detailDangerIconColor)
													ui.Text(i18n.T("welcome.detail.removeOffline")).Style(
														s.Grow(1),
														s.MinWidth(0),
														s.FontSize(12.5),
														s.FontWeight(s.Medium),
														s.SingleLine(true),
														s.Ellipsis("…"),
														s.TextAlign(s.Start),
													)
												})
										}
									} else if det.IsDownloading {
										ui.ButtonBase().
											Label(i18n.T("welcome.detail.downloadingProgress")).
											OnClick(func() {
												moreOpen.Set(false)
												w.SelectNav(NavDownloads)
											}).
											Style(menuItemStyle(true, false)).
											Children(func() {
												welcomeLineIcon("download", 14, 1.85, detailBrandIconColor)
												ui.Text(i18n.T("welcome.detail.downloadingProgress")).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.FontSize(12.5),
													s.FontWeight(s.Medium),
													s.SingleLine(true),
													s.Ellipsis("…"),
													s.TextAlign(s.Start),
												)
											})
									} else if showDownload {
										ui.ButtonBase().
											Label(i18n.T("welcome.detail.download")).
											OnClick(func() {
												moreOpen.Set(false)
												_ = w.deps.Downloads.Enqueue(det.SourceID, det.RemotePath, det.Title)
												w.Refresh()
											}).
											Style(menuItemStyle(false, false)).
											Children(func() {
												welcomeLineIcon("download", 14, 1.75, studio.MutedIconColor)
												ui.Text(i18n.T("welcome.detail.download")).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.FontSize(12.5),
													s.FontWeight(s.Medium),
													s.SingleLine(true),
													s.TextAlign(s.Start),
												)
											})
									}

									if showSourceURL {
										sourceURL := det.SourceURL
										ui.ButtonBase().
											Label(i18n.T("welcome.detail.openSourceURL")).
											OnClick(func() {
												moreOpen.Set(false)
												w.deps.Actions.OpenExternalURL(sourceURL)
											}).
											Style(menuItemStyle(false, false)).
											Children(func() {
												welcomeLineIcon("external", 14, 1.75, studio.MutedIconColor)
												ui.Text(i18n.T("welcome.detail.openSourceURL")).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.FontSize(12.5),
													s.FontWeight(s.Medium),
													s.SingleLine(true),
													s.TextAlign(s.Start),
												)
											})
									}

									if showOfflineSection || showSourceURL {
										ui.Box().
											Role(ui.RoleNone).
											Style(s.Width(s.Fill), s.Padding(3, 6)).
											Children(func() {
												ui.Box().
													Role(ui.RoleNone).
													Style(
														s.Width(s.Fill),
														s.Height(1),
														s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
													)
											})
									}

									ui.ButtonBase().
										Label(i18n.T("welcome.detail.rematch")).
										OnClick(func() {
											moreOpen.Set(false)
											w.openRematchDialog(viewCtx, det.ID, det.Title)
										}).
										Style(menuItemStyle(false, false)).
										Children(func() {
											welcomeLineIcon("refresh", 14, 1.75, studio.MutedIconColor)
											ui.Text(i18n.T("welcome.detail.rematch")).Style(
												s.Grow(1),
												s.MinWidth(0),
												s.FontSize(12.5),
												s.FontWeight(s.Medium),
												s.SingleLine(true),
												s.TextAlign(s.Start),
											)
										})

									lockLabel := i18n.T("welcome.detail.lockMatch")
									lockWeight := s.Medium
									if det.ScrapeLocked {
										lockLabel = i18n.T("welcome.detail.unlockMatch")
										lockWeight = s.Semibold
									}
									ui.ButtonBase().
										Label(lockLabel).
										OnClick(func() {
											moreOpen.Set(false)
											_ = w.deps.Library.SetScrapeLocked(det.ID, !det.ScrapeLocked)
											w.Refresh()
										}).
										Style(menuItemStyle(det.ScrapeLocked, false)).
										Children(func() {
											if det.ScrapeLocked {
												welcomeLineIcon("unlock", 14, 1.75, detailBrandIconColor)
											} else {
												welcomeLineIcon("lock", 14, 1.75, studio.MutedIconColor)
											}
											ui.Text(lockLabel).Style(
												s.Grow(1),
												s.MinWidth(0),
												s.FontSize(12.5),
												s.FontWeight(lockWeight),
												s.SingleLine(true),
												s.TextAlign(s.Start),
											)
											if det.ScrapeLocked {
												welcomeLineIcon("check", 13.5, 2.0, detailBrandIconColor)
											}
										})
								})
							})
						}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6, SwallowOutside: true})
					})

					// Multi-version selector when > 1 version exists
					if len(det.Versions) > 1 {
						vals := make([]string, len(det.Versions))
						lbls := make(map[string]string, len(det.Versions))
						for i, v := range det.Versions {
							vals[i] = v.ID
							lbl := v.Label
							if lbl == "" {
								lbl = v.Resolution + " " + v.VideoCodec
							}
							if v.IsLocalCopy {
								lbl += " (" + i18n.T("welcome.badge.offline") + ")"
							}
							lbls[v.ID] = strings.TrimSpace(lbl)
						}
						ui.SelectNamed(w.detailVersion, vals, func(id string) string {
							if lbl, ok := lbls[id]; ok {
								return lbl
							}
							return id
						}).Label(i18n.T("welcome.detail.version")).Style(s.Width(s.Fill), studio.SelectStyle(colors))
					}

					// Plugin-contributed action buttons (welcome.detail.actions)
					if slots != nil {
						actRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailActions, []pluginui.BuiltinItem{
							{ID: "play", AnchorID: pluginui.AnchorWelcomeDetailPlay},
							{ID: "favorite", AnchorID: pluginui.AnchorWelcomeDetailFavorite},
						}, evalCtx)
						var actMuts []pluginui.SlotMutation
						for _, it := range actRes.Items {
							if it.Mutation != nil {
								actMuts = append(actMuts, *it.Mutation)
							}
							actMuts = append(actMuts, it.Augments...)
						}
						actMuts = append(actMuts, actRes.SlotAugments...)
						for _, mut := range actMuts {
							mt := mut
							if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
								if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
									pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
										"mediaId": det.ID,
									}))
									continue
								}
							}
							lbl := firstNonEmptyStr(mt.Surface.Title, mt.ID)
							icon := firstNonEmptyStr(mt.Surface.Icon, "sparkles")
							ui.ButtonBase().
								Label(lbl).
								Tooltip(mt.Surface.Tooltip).
								OnClick(func() {
									payload := map[string]any{
										"mediaId":   det.ID,
										"mediaKind": string(det.Kind),
										"title":     det.Title,
									}
									for k, v := range mt.Surface.Meta {
										if _, exists := payload[k]; !exists {
											payload[k] = v
										}
									}
									w.emitPluginAction(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, pluginui.SlotWelcomeDetailActions), firstNonEmptyStr(mt.Surface.Action, mt.ID), payload)
									if mt.Surface.Route != "" && mt.Surface.Action == "" {
										w.NavigatePluginRoute(mt.Surface.Route)
									}
								}).
								Style(
									studio.SecondaryBtnStyle(colors),
									s.Width(s.Fill),
									s.Height(32),
									s.MinHeight(32),
									s.Padding(0, 12),
									s.Radius(9),
									s.Gap(6),
									s.Align(s.Center),
									s.Justify(s.Center),
								).Children(func() {
								welcomeLineIcon(icon, 13.5, 1.75, studio.MutedIconColor)
								ui.Text(lbl).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
							})
						}
					}
				})

				// Right Column: Compact Inline Metadata + Spec Strip + Expandable Synopsis
				ui.Column().Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Align(s.Start),
					s.Gap(8),
				).Children(func() {
					// Inline Metadata & Spec Strip
					ui.Row().Style(
						s.Width(s.Fill),
						s.Wrap(true),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Gap(8),
					).Children(func() {
						if det.Rating > 0 {
							ui.Badge(fmt.Sprintf("★ %.1f", det.Rating)).
								Style(studio.BadgeStyle(colors, "warning"))
						}

						if det.Kind == MediaVideo {
							if plat := platformDisplayName(det.Platform); plat != "" {
								ui.Badge(plat).Style(studio.BadgeStyle(colors, "brand"))
							}
							var meta []string
							if creator := strings.TrimSpace(det.Creator); creator != "" {
								meta = append(meta, creator)
							}
							if det.Year > 0 {
								meta = append(meta, fmt.Sprintf("%d", det.Year))
							}
							dur := det.Runtime
							if dur <= 0 {
								dur = det.Duration
							}
							if dur > 0 {
								meta = append(meta, model.FormatVideoTime(dur.Seconds(), false))
							}
							if len(det.Genres) > 0 {
								meta = append(meta, strings.Join(det.Genres, " / "))
							}
							if len(meta) > 0 {
								ui.Text(strings.Join(meta, "  ·  ")).Style(
									s.FontSize(12.5),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
							}
						} else {
							var meta []string
							if det.Year > 0 {
								meta = append(meta, fmt.Sprintf("%d", det.Year))
							}
							if totalEps := detailTotalEpisodeCount(det); totalEps > 0 {
								meta = append(meta, i18n.Tf("welcome.detail.episodeCount", map[string]any{"count": totalEps}))
							}
							if det.Runtime > 0 {
								meta = append(meta, fmt.Sprintf("%dm", int(det.Runtime.Minutes())))
							}
							if len(det.Genres) > 0 {
								meta = append(meta, strings.Join(det.Genres, " / "))
							}
							if len(meta) > 0 {
								ui.Text(strings.Join(meta, "  ·  ")).Style(
									s.FontSize(12.5),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
							}
						}

						for _, tag := range det.Tags {
							ui.Badge(tag).Style(studio.BadgeStyle(colors, ""))
						}
						if det.CodecSummary != "" {
							ui.Badge(det.CodecSummary).Style(studio.BadgeStyle(colors, ""))
						}
						if det.IsOffline {
							offlineLabel := "✓ " + i18n.T("welcome.badge.offline")
							if det.EpisodeCount > 0 && det.OfflineCount > 0 && det.OfflineCount < det.EpisodeCount {
								offlineLabel = fmt.Sprintf("✓ %d/%d %s", det.OfflineCount, det.EpisodeCount, i18n.T("welcome.badge.offline"))
							}
							ui.Badge(offlineLabel).
								Label("Detail Offline Badge").
								Style(studio.BadgeStyle(colors, "positive"), s.FontFeatures("tnum"))
						}
						if det.IsDownloading {
							ui.Badge(i18n.T("welcome.badge.downloading")).
								Label("Detail Downloading Badge").
								Style(studio.BadgeStyle(colors, "brand"))
						}
						if det.ScrapeLocked {
							ui.Badge(i18n.T("welcome.detail.matchLocked")).Style(studio.BadgeStyle(colors, "brand"))
						}

						// Plugin-contributed metadata pills (welcome.detail.meta)
						if slots != nil {
							metaRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailMeta, nil, evalCtx)
							var metaMuts []pluginui.SlotMutation
							for _, it := range metaRes.Items {
								if it.Mutation != nil {
									metaMuts = append(metaMuts, *it.Mutation)
								}
							}
							metaMuts = append(metaMuts, metaRes.SlotAugments...)
							for _, mut := range metaMuts {
								mt := mut
								if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
									if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
										pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
											"mediaId": det.ID,
										}))
										continue
									}
								}
								txt := firstNonEmptyStr(mt.Surface.Badge, mt.Surface.Title)
								if txt == "" {
									continue
								}
								ui.Badge(txt).
									Label("Detail Plugin Meta " + txt).
									Style(studio.BadgeStyle(colors, mutationBadgeTone(mt)))
							}
						}
					})

					// Expandable Synopsis / Overview (3 lines collapsed with More/Less toggle)
					if det.Overview != "" {
						needsExpand := len([]rune(det.Overview)) > 110 || strings.Contains(det.Overview, "\n")
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(4)).Children(func() {
							ui.Dynamic(func() {
								expanded := w.detailOverviewExpanded.Get()
								attrs := []s.Attr{
									s.Width(s.Fill),
									s.FontSize(13),
									s.LineHeight(1.6),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								}
								if !expanded && needsExpand {
									attrs = append(attrs, s.MaxLines(3), s.Ellipsis("…"))
								}
								ui.Text(det.Overview).
									Role(ui.RoleNone).
									Label("Detail Overview Text").
									Style(attrs...)

								if needsExpand {
									toggleLabel := i18n.T("welcome.detail.more")
									if expanded {
										toggleLabel = i18n.T("welcome.detail.less")
									}
									ui.ButtonBase().
										Label(toggleLabel).
										OnClick(func() { w.detailOverviewExpanded.Set(!expanded) }).
										Style(
											s.Padding(1, 0),
											s.Cursor(s.CursorPointer),
											ui.Animate(studio.RowTransition),
											s.Dynamic(func() s.Attr {
												sc := colors()
												return s.Of(
													s.TextColor(sc.Brand),
													s.Hover(s.TextColor(sc.TextPrimary)),
												)
											}),
										).Children(func() {
										ui.Text(toggleLabel).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
									})
								}
							})
						})
					}
				})
			})

			// 3. Compact Inline TMDB Setup Hint (when no movie/TV scraper is configured)
			if det.Kind == MediaMovie || det.Kind == MediaSeries {
				st := w.deps.Library.ScraperStatus()
				if !st.HasMovieSeriesScraper && len(det.ExternalIDs) == 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(0, studio.ContentPadX)).Children(func() {
						w.renderTMDBSetupHint("Detail TMDB Setup Hint", 0, false, colors)
					})
				}
			}

			// 4. Horizontal 16:9 Episode Card Shelf (Seasons & Episodes)
			if len(det.Seasons) > 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, studio.ContentPadX),
					s.Gap(12),
				).Children(func() {
					// Clean underline-accent Season header row flush-left at 28 DIP
					ui.Row().
						Role(ui.RoleNone).
						Label("Detail Season Tabs").
						Style(
							s.Width(s.Fill),
							s.Gap(18),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.BorderWidth(0, 0, 1, 0),
							s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
						).Children(func() {
						for _, season := range det.Seasons {
							sn := season.Number
							title := season.Title
							if title == "" {
								title = i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": sn})
							}
							ui.ButtonBase().
								Label(title).
								OnClick(func() { w.detailSeason.Set(sn) }).
								Style(
									s.Direction(s.Vertical),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Padding(4, 0, 0, 0),
									s.Gap(6),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										sc := colors()
										if w.detailSeason.Get() == sn {
											return s.TextColor(sc.TextPrimary)
										}
										return s.Of(
											s.TextColor(sc.TextSecondary),
											s.Hover(s.TextColor(sc.TextPrimary)),
										)
									}),
								).Children(func() {
								ui.Text(title).Style(
									s.FontSize(14),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										if w.detailSeason.Get() == sn {
											return s.FontWeight(s.Semibold)
										}
										return s.FontWeight(s.Medium)
									}),
								)
								ui.Box().
									Role(ui.RoleNone).
									Style(
										s.Width(s.Fill),
										s.Height(2),
										s.Radius(1),
										ui.Animate(studio.RowTransition),
										s.Dynamic(func() s.Attr {
											if w.detailSeason.Get() == sn {
												return s.Background(colors().TextPrimary)
											}
											return s.Background(s.Transparent)
										}),
									)
							})
						}
					})

					// Selected season horizontal 16:9 episode card shelf
					ui.Dynamic(func() {
						curNum := w.detailSeason.Get()
						var activeSeason *Season
						for i := range det.Seasons {
							if det.Seasons[i].Number == curNum {
								activeSeason = &det.Seasons[i]
								break
							}
						}
						if activeSeason == nil && len(det.Seasons) > 0 {
							activeSeason = &det.Seasons[0]
						}
						if activeSeason == nil {
							return
						}
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:      fmt.Sprintf("detail:episodes:%s:s%d", det.ID, activeSeason.Number),
							label:    "Detail Episodes Row",
							gap:      14,
							stepPx:   444,
							arrowTop: 42,
						}, colors, func() {
							for _, ep := range activeSeason.Episodes {
								w.renderEpisodeCard(viewCtx, det, ep, colors)
							}
						})
					})
				})
			}

			// 5. Cast & Crew Horizontal Strip
			if len(det.Directors) > 0 || len(det.Cast) > 0 {
				type creditItem struct {
					name string
					role string
				}
				credits := make([]creditItem, 0, len(det.Directors)+len(det.Cast))
				for _, d := range det.Directors {
					if name := strings.TrimSpace(d); name != "" {
						credits = append(credits, creditItem{name: name, role: i18n.T("welcome.detail.roleDirector")})
					}
				}
				for _, actor := range det.Cast {
					if name := strings.TrimSpace(actor); name != "" {
						credits = append(credits, creditItem{name: name, role: i18n.T("welcome.detail.roleCast")})
					}
				}
				if len(credits) > 0 {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(0, studio.ContentPadX),
						s.Gap(10),
					).Children(func() {
						w.sectionHeader(i18n.T("welcome.detail.castAndCrew"), len(credits), "", nil, colors)
						w.renderHorizontalShelf(horizontalShelfOpts{
							key:      "detail:cast:" + det.ID,
							label:    "Detail Cast Row",
							gap:      14,
							stepPx:   360,
							arrowTop: 18,
						}, colors, func() {
							for _, cr := range credits {
								tint := detailCastTint(cr.name)
								monogram := detailMonogram(cr.name)
								ui.Column().
									Role(ui.RoleNone).
									Label("Cast Member " + cr.name).
									Style(
										s.Width(76),
										s.NoShrink(true),
										s.Align(s.Center),
										s.Gap(6),
									).Children(func() {
									ui.Box().
										Role(ui.RoleNone).
										Style(
											s.Width(56),
											s.Height(56),
											s.Radius(28),
											s.BorderWidth(1),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Dynamic(func() s.Attr {
												if colors().Dark {
													return s.Of(
														s.Background(tint.Alpha(0.18)),
														s.BorderColor(tint.Alpha(0.32)),
													)
												}
												return s.Of(
													s.Background(tint.Alpha(0.12)),
													s.BorderColor(tint.Alpha(0.24)),
												)
											}),
										).Children(func() {
										ui.Text(monogram).Style(
											s.FontSize(18),
											s.FontWeight(s.Semibold),
											s.Dynamic(func() s.Attr { return s.TextColor(tint) }),
										)
									})
									ui.Text(cr.name).Style(
										s.Width(s.Fill),
										s.FontSize(12),
										s.FontWeight(s.Medium),
										s.MaxLines(2),
										s.Ellipsis("…"),
										s.TextAlign(s.Center),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
									)
									ui.Text(cr.role).Style(
										s.Width(s.Fill),
										s.FontSize(10.5),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.TextAlign(s.Center),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
									)
								})
							}
						})
					})
				}
			}

			// 6. Plugin Detail Sections & Stills Gallery
			var sections []DetailSection
			if w.deps.DetailSections != nil {
				sections = append(sections, w.deps.DetailSections(det)...)
			}
			if slots != nil {
				secRes := slots.ResolveSlot(pluginui.SlotWelcomeDetailSections, nil, evalCtx)
				for _, it := range secRes.Items {
					if it.Mutation == nil {
						continue
					}
					m := *it.Mutation
					mode := string(m.Surface.Mode)
					if mode == "" {
						mode = string(pluginui.SurfaceModeSDUI)
					}
					sections = append(sections, DetailSection{
						ID:        m.ID,
						Title:     firstNonEmptyStr(m.Surface.Title, m.ID),
						PluginID:  m.PluginID,
						SurfaceID: firstNonEmptyStr(m.Surface.SurfaceID, m.ID),
						Mode:      mode,
						Entry:     m.Surface.Entry,
					})
				}
			}
			if len(sections) > 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, studio.ContentPadX),
					s.Gap(12),
				).Children(func() {
					for _, section := range sections {
						w.renderPluginDetail(viewCtx, section, colors)
					}
				})
			}

			if len(det.Stills) > 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, studio.ContentPadX),
					s.Gap(10),
				).Children(func() {
					w.sectionHeader(i18n.T("welcome.detail.stills"), len(det.Stills), "", nil, colors)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "detail:stills:" + det.ID,
						label:    "Detail Stills Row",
						gap:      12,
						stepPx:   444,
						arrowTop: 42,
					}, colors, func() {
						for idx, key := range det.Stills {
							stBmp, stResolved := w.peekPoster("art:" + key)
							stSig := ui.NewSignal(stBmp)
							if !stResolved && w.deps.ArtworkLoader != nil {
								disposed := false
								ui.OnCleanup(func() { disposed = true })
								w.requestArtwork(viewCtx, key, func(bmp *ui.Bitmap) {
									w.poster.post(func() {
										if !disposed && bmp != nil {
											stSig.Set(bmp)
										}
									})
								})
							}
							ui.Box().
								Label(fmt.Sprintf("Still %d", idx+1)).
								Style(
									s.Position(s.Relative),
									s.Width(210),
									s.AspectRatio(16.0/9.0),
									s.Radius(8),
									s.BorderWidth(1),
									s.Overflow(s.Clip),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Dynamic(func() s.Attr {
										sc := colors()
										return s.Of(s.Background(sc.TileSurface), s.BorderColor(sc.CardBorder))
									}),
								).Children(func() {
								ui.Show(func() bool { return stSig.Get() != nil }, func() {
									ui.Image(func() ui.ImageSource { return stSig.Get() }).
										Fit(ui.Cover).
										Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
								}, func() {
									welcomeLineIcon("film", 20, 1.5, studio.SubtleIconColor)
								})
							})
						}
					})
				})
			}

			// 7. Subtle File Path / Technical Info Footer
			w.renderDetailFileFooter(det, colors)
		})
	})
}

func (w *WelcomeWindow) renderDetailFileFooter(det *MediaDetail, colors func() studio.Colors) {
	ui.Dynamic(func() {
		selVerID := w.detailVersion.Get()
		var selVer *MediaVersion
		for i := range det.Versions {
			if det.Versions[i].ID == selVerID {
				selVer = &det.Versions[i]
				break
			}
		}
		if selVer == nil && len(det.Versions) > 0 {
			selVer = &det.Versions[0]
		}

		var parts []string
		if selVer != nil {
			fileLabel := strings.TrimSpace(selVer.Path)
			if fileLabel == "" {
				fileLabel = strings.TrimSpace(selVer.Label)
			} else {
				fileLabel = path.Base(strings.ReplaceAll(fileLabel, "\\", "/"))
			}
			if fileLabel != "" {
				parts = append(parts, fileLabel)
			}
			if selVer.Size > 0 {
				parts = append(parts, formatBytes(selVer.Size))
			}
			if selVer.Resolution != "" {
				parts = append(parts, selVer.Resolution)
			}
			if selVer.VideoCodec != "" {
				parts = append(parts, selVer.VideoCodec)
			}
			if selVer.HDRFormat != "" {
				parts = append(parts, selVer.HDRFormat)
			}
		} else {
			if rp := strings.TrimSpace(det.RemotePath); rp != "" {
				parts = append(parts, path.Base(strings.ReplaceAll(rp, "\\", "/")))
			}
			if det.Resolution != "" {
				parts = append(parts, det.Resolution)
			}
			if det.CodecSummary != "" {
				parts = append(parts, det.CodecSummary)
			}
		}
		if len(parts) == 0 {
			return
		}

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(8, studio.ContentPadX, 0, studio.ContentPadX),
			s.Gap(10),
		).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(s.Fill),
					s.Height(1),
					s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
				)
			ui.Text(strings.Join(parts, "  ·  ")).
				Role(ui.RoleNone).
				Label("Detail File Footer").
				Style(
					s.Width(s.Fill),
					s.FontSize(11),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
				)
		})
	})
}

func (w *WelcomeWindow) renderEpisodeCard(viewCtx context.Context, det *MediaDetail, ep Episode, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	epCode := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
	epTitle := strings.TrimSpace(ep.Title)
	if epTitle == "" {
		epTitle = epCode
	}
	artKey := ep.StillKey
	if artKey == "" {
		artKey = det.BackdropKey
	}

	stillBmp, stillResolved := w.peekPoster("art:" + artKey)
	stillSig := ui.NewSignal(stillBmp)
	if !stillResolved && artKey != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, artKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					stillSig.Set(bmp)
				}
			})
		})
	}

	var progressPct float32
	if ep.Progress > 0 && ep.Runtime > 0 {
		progressPct = float32(ep.Progress) / float32(ep.Runtime) * 100
		if progressPct < 3 {
			progressPct = 3
		} else if progressPct > 100 {
			progressPct = 100
		}
	}

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(208),
			s.NoShrink(true),
		).Children(func() {
		ui.ButtonBase().
			Label(epCode+" "+epTitle).
			OnClick(func() {
				if ep.PlayURL != "" {
					w.playURL(ep.PlayURL)
				}
			}).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.Gap(6),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			// 16:9 Still Thumbnail Box
			ui.Box().
				Role(ui.RoleNone).
				Label("Episode Thumb "+epCode).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(9),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if hovered.Get() {
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 10, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return stillSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return stillSig.Get() }).
						Fit(ui.Cover).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					welcomeLineIcon("film", 22, 1.5, studio.SubtleIconColor)
				})

				// Top-left offline / downloading pill
				if ep.IsOffline {
					renderOfflineMicroBadge(
						"Episode Offline Badge "+epCode,
						i18n.T("welcome.badge.offline"),
						s.Position(s.Absolute),
						s.Top(6),
						s.Left(6),
						s.ZIndex(2),
					)
				} else if ep.IsDownloading {
					renderDownloadingMicroBadge(
						"Episode Downloading Badge "+epCode,
						i18n.T("welcome.badge.downloading"),
						s.Position(s.Absolute),
						s.Top(6),
						s.Left(6),
						s.ZIndex(2),
					)
				}

				// Top-right watched check badge (hidden while hover actions are visible)
				if ep.Watched {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Top(6),
							s.Right(6),
							s.ZIndex(2),
							s.Width(20),
							s.Height(20),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(studio.LightColors.Positive.Alpha(0.90)),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Opacity(0)
								}
								return s.Opacity(1)
							}),
						).Children(func() {
						welcomeLineIcon("check", 11, 2.2, func(bool) s.Color { return s.Hex("#FFFFFF") })
					})
				}

				// Bottom-right runtime pill
				if ep.Runtime > 0 {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(6),
							s.Bottom(7),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.62)),
						).Children(func() {
						ui.Text(model.FormatVideoTime(ep.Runtime.Seconds(), false)).Style(
							s.FontSize(10),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
					})
				}

				// Bottom 3px progress bar when partially watched
				if progressPct > 0 {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.ZIndex(3),
							s.Height(3),
							s.Background(s.RGBA(0, 0, 0, 0.35)),
						).Children(func() {
						ui.Box().Style(
							s.Width(s.Percent(progressPct)),
							s.Height(3),
							s.Background(studio.AccentBlue),
						)
					})
				}
			})

			// Title below thumbnail: "1. Episode Title"
			ui.Text(fmt.Sprintf("%d. %s", ep.EpisodeNum, epTitle)).
				Role(ui.RoleNone).
				Label("Episode Title " + epCode).
				Style(
					s.Width(s.Fill),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
		})

		// Hover action buttons neatly tucked at top-right of thumbnail
		ui.Show(func() bool { return hovered.Get() }, func() {
			ui.Row().
				Style(
					s.Position(s.Absolute),
					s.Top(6),
					s.Right(6),
					s.ZIndex(3),
					s.Gap(4),
					s.Align(s.Center),
				).Children(func() {
				watchLabel := i18n.T("welcome.detail.markWatched")
				if ep.Watched {
					watchLabel = i18n.T("welcome.detail.markUnwatched")
				}
				ui.ButtonBase().
					Label(watchLabel+" "+epCode).
					Tooltip(watchLabel).
					OnClick(func() {
						if w.deps.Library != nil {
							_ = w.deps.Library.MarkWatched(det.ID, ep.ID, !ep.Watched)
							w.Refresh()
						}
					}).
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(6),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(0, 0, 0, 0.68)),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(0, 0, 0, 0.84))),
					).Children(func() {
					welcomeLineIcon("check", 12, 2.0, func(bool) s.Color {
						if ep.Watched {
							return studio.LightColors.Positive
						}
						return s.Hex("#FFFFFF")
					})
				})

				if w.deps.Downloads != nil && ep.SourceID != "" && ep.RemotePath != "" && !ep.IsOffline && !ep.IsDownloading {
					ui.ButtonBase().
						Label(i18n.T("welcome.detail.download")+" "+epCode).
						Tooltip(i18n.T("welcome.detail.download")).
						OnClick(func() {
							_ = w.deps.Downloads.Enqueue(ep.SourceID, ep.RemotePath, det.Title+" "+epCode)
							w.Refresh()
						}).
						Style(
							s.Width(24),
							s.Height(24),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(0, 0, 0, 0.84))),
						).Children(func() {
						welcomeLineIcon("download", 12, 1.9, func(bool) s.Color { return s.Hex("#FFFFFF") })
					})
				}
			})
		})
	})
}

func (w *WelcomeWindow) playDetailMedia(det *MediaDetail) {
	if det == nil {
		return
	}
	selVer := w.detailVersion.Peek()
	for _, v := range det.Versions {
		if v.ID == selVer && v.PlayURL != "" {
			w.playURL(v.PlayURL)
			return
		}
	}
	if det.PlayURL != "" {
		w.playURL(det.PlayURL)
		return
	}
	if ep, ok := detailSmartTargetEpisode(det); ok && ep.PlayURL != "" {
		w.playURL(ep.PlayURL)
		return
	}
	if len(det.Seasons) > 0 && len(det.Seasons[0].Episodes) > 0 {
		w.playURL(det.Seasons[0].Episodes[0].PlayURL)
	}
}

func (w *WelcomeWindow) closeRematchDialog() {
	w.rematchSeq.Add(1)
	w.rematchOpen.Set(false)
	w.rematchLoading.Set(false)
	w.rematchApplying.Set("")
}

func (w *WelcomeWindow) openRematchDialog(viewCtx context.Context, mediaID, initialTitle string) {
	w.rematchMediaID.Set(mediaID)
	w.rematchQuery.Set(initialTitle)
	w.rematchLock.Set(true)
	w.rematchCandidates.Set(nil)
	w.rematchError.Set("")
	w.rematchNoScrapers.Set(false)
	w.rematchApplying.Set("")
	w.rematchSearched.Set(false)
	w.rematchOpen.Set(true)
	w.searchRematch(viewCtx)
}

func (w *WelcomeWindow) searchRematch(viewCtx context.Context) {
	if w.deps.Library == nil {
		return
	}
	mediaID := w.rematchMediaID.Peek()
	if mediaID == "" {
		return
	}
	query := strings.TrimSpace(w.rematchQuery.Peek())
	seq := w.rematchSeq.Add(1)
	w.rematchLoading.Set(true)
	w.rematchError.Set("")
	w.rematchNoScrapers.Set(false)
	w.rematchSearched.Set(false)

	go func() {
		ctx := viewCtx
		if ctx == nil {
			ctx = context.Background()
		}
		candidates, err := w.deps.Library.SearchRematch(ctx, mediaID, query)
		w.poster.post(func() {
			if w.rematchSeq.Load() != seq || !w.rematchOpen.Peek() {
				return
			}
			w.rematchLoading.Set(false)
			w.rematchSearched.Set(true)
			if err != nil {
				w.rematchCandidates.Set(nil)
				if errors.Is(err, ErrNoScrapers) {
					w.rematchNoScrapers.Set(true)
					return
				}
				w.rematchError.Set(err.Error())
				return
			}
			w.rematchNoScrapers.Set(false)
			w.rematchError.Set("")
			w.rematchCandidates.Set(candidates)
		})
	}()
}

func (w *WelcomeWindow) applyRematchCandidate(viewCtx context.Context, cand RematchCandidate) {
	if w.deps.Library == nil || w.rematchApplying.Peek() != "" {
		return
	}
	mediaID := w.rematchMediaID.Peek()
	if mediaID == "" {
		return
	}
	lock := w.rematchLock.Peek()
	candKey := cand.ProviderID + ":" + cand.ExternalID
	seq := w.rematchSeq.Add(1)
	w.rematchApplying.Set(candKey)
	w.rematchError.Set("")

	go func() {
		ctx := viewCtx
		if ctx == nil {
			ctx = context.Background()
		}
		err := w.deps.Library.ApplyRematch(ctx, mediaID, cand.ProviderID, cand.ExternalID, lock)
		w.poster.post(func() {
			if w.rematchSeq.Load() != seq {
				return
			}
			w.rematchApplying.Set("")
			if err != nil {
				if errors.Is(err, ErrNoScrapers) {
					w.rematchNoScrapers.Set(true)
					return
				}
				w.rematchError.Set(err.Error())
				return
			}
			w.closeRematchDialog()
			w.Refresh()
		})
	}()
}

func (w *WelcomeWindow) renderRematchDialog(viewCtx context.Context, colors func() studio.Colors) {
	studio.Dialog(w.rematchOpen, colors, func(panel ui.Element) {
		panel.Label("Rematch Dialog").Style(
			s.Width(560),
			s.MaxHeight(620),
		)

		// Modal Header
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(16, 20),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(10),
			s.BorderWidth(0, 0, 1, 0),
			s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
		).Children(func() {
			ui.Text(i18n.T("welcome.rematch.title")).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(15),
				s.FontWeight(s.Semibold),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			ui.ButtonBase().
				Label(i18n.T("welcome.rematch.close")).
				OnClick(func() { w.closeRematchDialog() }).
				Style(
					s.Width(26),
					s.Height(26),
					s.Radius(7),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
				).Children(func() {
				welcomeLineIcon("x", 14, 1.8, studio.MutedIconColor)
			})
		})

		// Search Bar
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(14, 20, 12, 20),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(8),
			s.BorderWidth(0, 0, 1, 0),
			s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
		).Children(func() {
			ui.TextInput(w.rematchQuery).
				Placeholder(i18n.T("welcome.detail.rematchPlaceholder")).
				OnSubmit(func() { w.searchRematch(viewCtx) }).
				Label(i18n.T("welcome.detail.rematchPlaceholder")).
				Style(s.Grow(1), s.MinWidth(0), studio.InputStyle(colors))
			ui.ButtonBase().
				Label(i18n.T("welcome.rematch.searchBtn")).
				OnClick(func() { w.searchRematch(viewCtx) }).
				Style(studio.PrimaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
				Children(func() {
					ui.Text(i18n.T("welcome.rematch.searchBtn")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
				})
		})

		// Scrollable Candidate Results & State Feedback
		ui.ScrollView().
			Label("Rematch Results").
			Style(
				s.Grow(1),
				s.MinHeight(180),
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Padding(14, 20),
				s.Gap(10),
			).Children(func() {
			ui.Dynamic(func() {
				if w.rematchLoading.Get() {
					studio.StudioCard("Rematch Loading Card", colors, s.Of(s.Padding(28, 20), s.Align(s.Center), s.Gap(8)), func() {
						welcomeLineIcon("search", 20, 1.65, studio.SubtleIconColor)
						ui.Text(i18n.T("welcome.rematch.searching")).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
					return
				}

				if w.rematchNoScrapers.Get() {
					studio.StudioCard("Rematch No Scrapers Card", colors, s.Of(s.Padding(20, studio.CardPadX), s.Align(s.Start), s.Gap(10)), func() {
						ui.Text(i18n.T("welcome.rematch.noScrapersTitle")).Style(
							s.Width(s.Fill),
							s.FontSize(13.5),
							s.FontWeight(s.Semibold),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
						ui.Text(i18n.T("welcome.rematch.noScrapersDesc")).Style(
							s.Width(s.Fill),
							s.FontSize(12),
							s.LineHeight(1.48),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Padding(4, 0, 0, 0)).Children(func() {
							ui.ButtonBase().
								Label(i18n.T("welcome.rematch.openLibrarySettings")).
								OnClick(func() {
									w.closeRematchDialog()
									if w.deps.Actions.OpenSettingsWindow != nil {
										w.deps.Actions.OpenSettingsWindow("library")
									}
								}).
								Style(studio.PrimaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
								Children(func() {
									ui.Text(i18n.T("welcome.rematch.openLibrarySettings")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
								})
						})
					})
					return
				}

				if errStr := w.rematchError.Get(); errStr != "" {
					ui.Row().
						Label("Rematch Error Banner").
						Style(
							s.Width(s.Fill),
							s.Padding(10, 14),
							s.Radius(10),
							s.BorderWidth(1),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Dynamic(func() s.Attr {
								sc := colors()
								return s.Of(
									s.Background(sc.Danger.Alpha(0.10)),
									s.BorderColor(sc.Danger.Alpha(0.32)),
								)
							}),
						).Children(func() {
						ui.Text(errStr).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
						)
					})
				}

				candidates := w.rematchCandidates.Get()
				if len(candidates) == 0 {
					if w.rematchSearched.Get() && w.rematchError.Get() == "" {
						studio.StudioCard("Rematch Empty Card", colors, s.Of(s.Padding(30, 20), s.Align(s.Center), s.Gap(6)), func() {
							welcomeLineIcon("search", 22, 1.6, studio.SubtleIconColor)
							ui.Text(i18n.T("welcome.rematch.noResultsTitle")).Style(
								s.FontSize(13.5),
								s.FontWeight(s.Semibold),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
							ui.Text(i18n.T("welcome.rematch.noResultsHint")).Style(
								s.FontSize(12),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						})
					}
					return
				}

				studio.StudioCard("Rematch Candidates Card", colors, s.Attr{}, func() {
					for i, cand := range candidates {
						if i > 0 {
							w.cardDivider(colors)
						}
						w.renderRematchCandidateRow(viewCtx, cand, colors)
					}
				})
			})
		})

		// Modal Footer: Lock Toggle + Cancel
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 20),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(12),
			s.BorderWidth(1, 0, 0, 0),
			s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
		).Children(func() {
			ui.Checkbox(w.rematchLock, i18n.T("welcome.rematch.lockAfterApply")).
				Label(i18n.T("welcome.rematch.lockAfterApply"))
			ui.Box().Style(s.Grow(1))
			ui.ButtonBase().
				Label(i18n.T("common.cancel")).
				OnClick(func() { w.closeRematchDialog() }).
				Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
				Children(func() {
					ui.Text(i18n.T("common.cancel")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
				})
		})
	})
}

func (w *WelcomeWindow) renderRematchCandidateRow(viewCtx context.Context, cand RematchCandidate, colors func() studio.Colors) {
	candKey := cand.ProviderID + ":" + cand.ExternalID
	providerLabel := cand.ProviderName
	if providerLabel == "" {
		providerLabel = cand.ProviderID
	}

	posterBmp, posterResolved := w.peekPoster("art:" + cand.PosterURL)
	posterSig := ui.NewSignal(posterBmp)
	if !posterResolved && cand.PosterURL != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, cand.PosterURL, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					posterSig.Set(bmp)
				}
			})
		})
	}

	ui.Row().
		Label("Rematch Candidate " + cand.Title).
		Style(
			s.Width(s.Fill),
			s.Padding(12, studio.CardPadX),
			s.Align(s.Start),
			s.Justify(s.Start),
			s.Gap(12),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
		).Children(func() {
		// 46x68 2:3 Poster Thumbnail
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(46),
				s.Height(68),
				s.Radius(6),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.TileSurface), s.BorderColor(sc.CardBorder))
				}),
			).Children(func() {
			ui.Show(func() bool { return posterSig.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return posterSig.Get() }).
					Fit(ui.Cover).
					Style(s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				welcomeLineIcon("film", 18, 1.5, studio.SubtleIconColor)
			})
		})

		// Candidate Metadata Column
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Text(cand.Title).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Semibold),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				if cand.Year > 0 {
					ui.Text(fmt.Sprintf("%d", cand.Year)).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
				if providerLabel != "" {
					ui.Badge(providerLabel).Style(
						studio.BadgeStyle(colors, "brand"),
						s.Height(18),
						s.Padding(0, 6),
						s.FontSize(10),
						s.NoShrink(true),
					)
				}
			})
			if cand.OriginalTitle != "" && cand.OriginalTitle != cand.Title {
				ui.Text(cand.OriginalTitle).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
			if cand.Overview != "" {
				ui.Text(cand.Overview).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.LineHeight(1.4),
					s.MaxLines(2),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
				)
			}
		})

		// Right-aligned Apply Button
		ui.ButtonBase().
			Label(i18n.T("welcome.detail.rematchApply") + " " + cand.Title).
			OnClick(func() { w.applyRematchCandidate(viewCtx, cand) }).
			Style(
				studio.SecondaryBtnStyle(colors),
				s.Height(28),
				s.MinHeight(28),
				s.Padding(0, 12),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).Children(func() {
			ui.Text(func() string {
				if w.rematchApplying.Get() == candKey {
					return i18n.T("welcome.rematch.applying")
				}
				return i18n.T("welcome.detail.rematchApply")
			}).Style(s.FontSize(12), s.FontWeight(s.Medium))
		})
	})
}
