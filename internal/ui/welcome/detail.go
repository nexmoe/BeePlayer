package welcome

import (
	"context"
	"errors"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *WelcomeWindow) renderDetailView(viewCtx context.Context, mediaID string, colors func() studio.Colors) {
	ui.ScrollView().
		Label("Media Detail View").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 36, studio.ContentPadX),
			s.Gap(20),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			if w.deps.Library == nil {
				return
			}
			det, ok := w.deps.Library.GetDetail(mediaID)
			if !ok || det == nil {
				studio.StudioCard("Detail Missing Card", colors, s.Of(s.Padding(40, 20), s.Align(s.Center), s.Gap(8)), func() {
					ui.Text(i18n.T("welcome.detail.notFound")).Style(
						s.FontSize(14),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				return
			}

			// Hero Backdrop + Poster / Video Preview Header Card
			studio.StudioCard("Detail Hero Card", colors, s.Attr{}, func() {
				// Optional backdrop banner strip
				ui.Box().Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.Height(156),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Dynamic(func() s.Attr {
						return s.Background(colors().TileSurface)
					}),
				).Children(func() {
					backBmp, backResolved := w.peekPoster("art:" + det.BackdropKey)
					backSig := ui.NewSignal(backBmp)
					if !backResolved && det.BackdropKey != "" && w.deps.ArtworkLoader != nil {
						disposed := false
						ui.OnCleanup(func() { disposed = true })
						w.requestArtwork(viewCtx, det.BackdropKey, func(bmp *ui.Bitmap) {
							w.poster.post(func() {
								if !disposed && bmp != nil {
									backSig.Set(bmp)
								}
							})
						})
					}
					ui.Show(func() bool { return backSig.Get() != nil }, func() {
						ui.Image(func() ui.ImageSource { return backSig.Get() }).
							Fit(ui.Cover).
							Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
					}, func() {
						welcomeLineIcon("film", 36, 1.3, studio.SubtleIconColor)
					})
				})

				// Poster (2:3) or Video Preview (16:9) + Title + Specs + Primary Action Row
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(18, studio.CardPadX),
					s.Gap(20),
					s.Align(s.Start),
				).Children(func() {
					heroArtKey := det.PosterKey
					if det.Kind == MediaVideo && det.BackdropKey != "" {
						heroArtKey = det.BackdropKey
					}
					posterBmp, posterResolved := w.peekPoster("art:" + heroArtKey)
					posterSig := ui.NewSignal(posterBmp)
					if !posterResolved && heroArtKey != "" && w.deps.ArtworkLoader != nil {
						disposed := false
						ui.OnCleanup(func() { disposed = true })
						w.requestArtwork(viewCtx, heroArtKey, func(bmp *ui.Bitmap) {
							w.poster.post(func() {
								if !disposed && bmp != nil {
									posterSig.Set(bmp)
								}
							})
						})
					}
					if det.Kind == MediaVideo {
						// 16:9 Web Video Thumbnail Preview
						ui.Box().
							Role(ui.RoleNone).
							Label("Detail Video Preview").
							Style(
								s.Position(s.Relative),
								s.Width(240),
								s.AspectRatio(16.0/9.0),
								s.Radius(10),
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
									Label("Detail Video Image").
									Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
							}, func() {
								welcomeLineIcon("play", 28, 1.5, studio.SubtleIconColor)
							})
						})
					} else {
						// 2:3 Poster thumbnail
						ui.Box().Style(
							s.Position(s.Relative),
							s.Width(132),
							s.AspectRatio(2.0/3.0),
							s.Radius(10),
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
									Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
							}, func() {
								welcomeLineIcon("film", 28, 1.5, studio.SubtleIconColor)
							})
						})
					}

					// Title, Metadata Specs, Action Buttons, Version Selector
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Align(s.Start), s.Gap(3)).Children(func() {
							ui.Text(det.Title).Style(
								s.FontSize(20),
								s.FontWeight(s.Bold),
								s.LetterSpacing(-0.3),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
							if det.OriginalTitle != "" && det.OriginalTitle != det.Title {
								ui.Text(det.OriginalTitle).Style(
									s.FontSize(12.5),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
							}
						})

						// Metadata line: Creator + Platform + Year + Runtime for Web Videos; Year, Rating, Runtime, Genres for Movies/Series
						if det.Kind == MediaVideo {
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
							plat := platformDisplayName(det.Platform)
							if plat != "" || len(meta) > 0 {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.Wrap(true)).Children(func() {
									if plat != "" {
										ui.Badge(plat).Style(studio.BadgeStyle(colors, "brand"))
									}
									if len(meta) > 0 {
										ui.Text(strings.Join(meta, "  ·  ")).Style(
											s.FontSize(12.5),
											s.FontFeatures("tnum"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
										)
									}
								})
							}
						} else {
							var meta []string
							if det.Year > 0 {
								meta = append(meta, fmt.Sprintf("%d", det.Year))
							}
							if det.Rating > 0 {
								meta = append(meta, fmt.Sprintf("★ %.1f", det.Rating))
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

						// Technical spec pills (4K, DV, HDR10+, Audio, Offline, Locked)
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
							for _, tag := range det.Tags {
								ui.Badge(tag).Style(studio.BadgeStyle(colors, ""))
							}
							if det.CodecSummary != "" {
								ui.Badge(det.CodecSummary).Style(studio.BadgeStyle(colors, ""))
							}
							if det.IsOffline {
								ui.Badge(i18n.T("welcome.badge.offline")).Style(studio.BadgeStyle(colors, "positive"))
							}
							if det.ScrapeLocked {
								ui.Badge(i18n.T("welcome.detail.matchLocked")).Style(studio.BadgeStyle(colors, "brand"))
							}
						})

						// Action buttons row
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.Wrap(true), s.Padding(4, 0, 0, 0)).Children(func() {
							playLabel := i18n.T("welcome.detail.play")
							if det.Position > 0 {
								playLabel = i18n.Tf("welcome.detail.resumeAt", map[string]any{
									"time": model.FormatVideoTime(det.Position.Seconds(), false),
								})
							}
							ui.ButtonBase().
								Label(playLabel).
								OnClick(func() { w.playDetailMedia(det) }).
								Style(studio.PrimaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Start)).
								Children(func() {
									ui.Text(playLabel).Style(s.FontSize(12.5), s.FontWeight(s.Semibold))
								})

							if det.SourceURL != "" && w.deps.Actions.OpenExternalURL != nil {
								sourceURL := det.SourceURL
								ui.ButtonBase().
									Label(i18n.T("welcome.detail.openSourceURL")).
									OnClick(func() { w.deps.Actions.OpenExternalURL(sourceURL) }).
									Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Start)).
									Children(func() {
										welcomeLineIcon("external", 13, 1.75, studio.MutedIconColor)
										ui.Text(i18n.T("welcome.detail.openSourceURL")).Style(s.FontSize(12), s.FontWeight(s.Medium))
									})
							}

							if w.deps.Downloads != nil && det.SourceID != "" && det.RemotePath != "" {
								ui.ButtonBase().
									Label(i18n.T("welcome.detail.download")).
									OnClick(func() {
										_ = w.deps.Downloads.Enqueue(det.SourceID, det.RemotePath, det.Title)
										w.Refresh()
									}).
									Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
									Children(func() {
										welcomeLineIcon("download", 13, 1.75, studio.MutedIconColor)
										ui.Text(i18n.T("welcome.detail.download")).Style(s.FontSize(12), s.FontWeight(s.Medium))
									})
							}

							favLabel := i18n.T("welcome.detail.favorite")
							if det.Favorite {
								favLabel = i18n.T("welcome.detail.favorited")
							}
							ui.ButtonBase().
								Label(favLabel).
								OnClick(func() {
									_, _ = w.deps.Library.ToggleFavorite(det.ID)
									w.Refresh()
								}).
								Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
								Children(func() {
									welcomeLineIcon("star", 13, 1.75, studio.MutedIconColor)
									ui.Text(favLabel).Style(s.FontSize(12), s.FontWeight(s.Medium))
								})

							ui.ButtonBase().
								Label(i18n.T("welcome.detail.rematch")).
								OnClick(func() {
									w.openRematchDialog(viewCtx, det.ID, det.Title)
								}).
								Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
								Children(func() {
									ui.Text(i18n.T("welcome.detail.rematch")).Style(s.FontSize(12), s.FontWeight(s.Medium))
								})

							lockLabel := i18n.T("welcome.detail.lockMatch")
							if det.ScrapeLocked {
								lockLabel = i18n.T("welcome.detail.unlockMatch")
							}
							ui.ButtonBase().
								Label(lockLabel).
								OnClick(func() {
									_ = w.deps.Library.SetScrapeLocked(det.ID, !det.ScrapeLocked)
									w.Refresh()
								}).
								Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
								Children(func() {
									ui.Text(lockLabel).Style(s.FontSize(12), s.FontWeight(s.Medium))
								})
						})

						// Multi-version selector when > 1 version exists
						if len(det.Versions) > 1 {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
								ui.Text(i18n.T("welcome.detail.version")).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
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
								}).Label(i18n.T("welcome.detail.version")).Style(s.MinWidth(200), studio.SelectStyle(colors))
							})
						}
					})
				})
			})

			// Overview Card
			if det.Overview != "" {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					w.sectionHeader(i18n.T("welcome.detail.overview"), 0, "", nil, colors)
					studio.StudioCard("Detail Overview Card", colors, s.Padding(16, studio.CardPadX), func() {
						ui.Text(det.Overview).Style(
							s.Width(s.Fill),
							s.FontSize(13),
							s.LineHeight(1.55),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					})
				})
			}

			// Seasons & Episodes (for TV Series)
			if len(det.Seasons) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.detail.episodes"), 0, "", nil, colors)

					// Season tabs
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
						for _, season := range det.Seasons {
							sn := season.Number
							title := season.Title
							if title == "" {
								title = i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": sn})
							}
							ui.ButtonBase().
								Label(title).
								OnClick(func() { w.detailSeason.Set(sn) }).
								Style(studio.PillBtnStyle(colors, func() bool { return w.detailSeason.Get() == sn })).
								Children(func() {
									ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Medium))
								})
						}
					})

					// Selected season episodes list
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
						studio.StudioCard("Season Episodes Card", colors, s.Attr{}, func() {
							for i, ep := range activeSeason.Episodes {
								if i > 0 {
									w.cardDivider(colors)
								}
								w.renderEpisodeRow(det, ep, colors)
							}
						})
					})
				})
			}

			if w.deps.DetailSections != nil {
				for _, section := range w.deps.DetailSections(det) {
					w.renderPluginDetail(viewCtx, section, colors)
				}
			}

			// Stills Gallery
			if len(det.Stills) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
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
		})
	})
}

func (w *WelcomeWindow) renderEpisodeRow(det *MediaDetail, ep Episode, colors func() studio.Colors) {
	epCode := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(12, studio.CardPadX),
		s.Align(s.Center),
		s.Gap(14),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(colors().HoverBg))
		}),
	).Children(func() {
		ui.ButtonBase().
			Label(epCode+" "+ep.Title).
			OnClick(func() {
				if ep.PlayURL != "" {
					w.playURL(ep.PlayURL)
				}
			}).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(12),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Episode Icon "+epCode).
				Style(
					s.Width(32),
					s.Height(32),
					s.Radius(8),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.Background(colors().MutedBg)
					}),
				).Children(func() {
				welcomeLineIcon("play", 13, 1.8, studio.PrimaryIconColor)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
					ui.Text(epCode).
						Role(ui.RoleNone).
						Label("Episode Code " + epCode).
						Style(
							s.FontSize(11.5),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.NoShrink(true),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }),
						)
					ui.Text(ep.Title).
						Role(ui.RoleNone).
						Label("Episode Title " + epCode).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
				})
				if ep.Overview != "" {
					ui.Text(ep.Overview).Style(
						s.Width(s.Fill),
						s.FontSize(11.5),
						s.LineHeight(1.38),
						s.MaxLines(2),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			})
		})

		if ep.Runtime > 0 {
			ui.Text(fmt.Sprintf("%dm", int(ep.Runtime.Minutes()))).Style(
				s.FontSize(11.5),
				s.FontFeatures("tnum"),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
			)
		}
		if ep.Watched {
			ui.Badge(i18n.T("welcome.detail.watched")).Style(studio.BadgeStyle(colors, "positive"), s.Height(20), s.FontSize(10.5))
		}
		if ep.IsOffline {
			ui.Badge(i18n.T("welcome.badge.offline")).Style(studio.BadgeStyle(colors, "brand"), s.Height(20), s.FontSize(10.5))
		}
		if w.deps.Downloads != nil && ep.SourceID != "" && ep.RemotePath != "" && !ep.IsOffline {
			ui.ButtonBase().
				Label(i18n.T("welcome.detail.download")+" "+epCode).
				OnClick(func() {
					_ = w.deps.Downloads.Enqueue(ep.SourceID, ep.RemotePath, det.Title+" "+epCode)
					w.Refresh()
				}).
				Style(
					s.Width(26),
					s.Height(26),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
				).Children(func() {
				welcomeLineIcon("download", 13, 1.75, studio.MutedIconColor)
			})
		}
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
	for _, ssn := range det.Seasons {
		for _, ep := range ssn.Episodes {
			if !ep.Watched && ep.PlayURL != "" {
				w.playURL(ep.PlayURL)
				return
			}
		}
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
