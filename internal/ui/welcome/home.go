package welcome

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// mergedContinueItems combines unfinished local/network history entries and library
// Continue Watching / Next Up items sorted by most recently played.
func (w *WelcomeWindow) mergedContinueItems() []ContinueItem {
	seen := make(map[string]struct{})
	var items []ContinueItem

	if w.deps.Library != nil {
		for _, c := range w.deps.Library.ContinueWatching() {
			if c.URL != "" {
				seen[c.URL] = struct{}{}
			}
			items = append(items, c)
		}
	}

	for _, e := range w.recentEntries() {
		if _, dup := seen[e.URL]; dup {
			continue
		}
		if e.Duration <= 0 || e.Progress <= 0 {
			continue
		}
		ratio := float64(e.Progress) / float64(e.Duration)
		if ratio < 0.02 || ratio >= 0.96 {
			continue
		}
		badge := i18n.T("welcome.badge.local")
		kind := SourceLocal
		if e.IsNetwork {
			badge = i18n.T("welcome.badge.network")
			kind = SourceWebDAV
		}
		rem := e.Duration - e.Progress
		if rem < 0 {
			rem = 0
		}
		items = append(items, ContinueItem{
			ID:           "hist:" + e.URL,
			Title:        e.Name,
			Subtitle:     formatRecentHint(e),
			URL:          e.URL,
			SourceKind:   kind,
			SourceBadge:  badge,
			Position:     e.Progress,
			Duration:     e.Duration,
			Remaining:    rem,
			LastPlayedAt: e.Date,
			IsLocal:      !e.IsNetwork,
			IsNetwork:    e.IsNetwork,
		})
	}

	slices.SortStableFunc(items, func(a, b ContinueItem) int {
		if a.LastPlayedAt.After(b.LastPlayedAt) {
			return -1
		}
		if b.LastPlayedAt.After(a.LastPlayedAt) {
			return 1
		}
		return 0
	})
	return items
}

func (w *WelcomeWindow) renderHomeView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavHome)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Home Feed").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(24),
		).Children(func() {
		w.renderProgressBannerSlot("Home Scan Progress Banner", w.activeScanProgress, colors)
		w.renderTMDBSetupHintSlot("Home TMDB Setup Hint", nil, colors)
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			hasSources := w.hasConfiguredSources()
			continueItems := w.mergedContinueItems()

			var recentlyAdded, movies, series, videos []MediaCard
			if w.deps.Library != nil {
				recentlyAdded = w.deps.Library.RecentlyAdded(16)
				movies = w.deps.Library.ListMedia(MediaMovie, false)
				series = w.deps.Library.ListMedia(MediaSeries, false)
				videos = w.deps.Library.ListMedia(MediaVideo, false)
			}
			srcs := w.sources()

			renderContinueSection := func() {
				if len(continueItems) == 0 {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(
						i18n.T("welcome.home.continueWatching"),
						len(continueItems),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavRecents) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:continue",
						label:    "Continue Watching Row",
						gap:      14,
						stepPx:   532,
						arrowTop: 55,
					}, colors, func() {
						for _, ci := range continueItems {
							w.continueWideCard(viewCtx, ci, colors)
						}
					})
				})
			}

			renderQuickOpenSection := func() {
				if !hasSources && !w.quickOpenDismissed.Get() {
					w.renderQuickOpenCard(colors)
				}
			}

			renderRecentlyAddedSection := func() {
				if len(recentlyAdded) == 0 {
					return
				}
				var recentPosters, recentVideos []MediaCard
				for _, card := range recentlyAdded {
					if card.Kind == MediaVideo {
						recentVideos = append(recentVideos, card)
					} else {
						recentPosters = append(recentPosters, card)
					}
				}
				videoOnlyRecent := len(recentPosters) == 0 && len(recentVideos) > 0
				shownRecent := recentPosters
				if videoOnlyRecent {
					shownRecent = recentVideos
				}
				if len(shownRecent) == 0 {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(
						i18n.T("welcome.home.recentlyAdded"),
						len(shownRecent),
						i18n.T("welcome.action.viewAll"),
						func() {
							if videoOnlyRecent {
								w.libraryCategory.Set(CategoryVideos)
							} else {
								w.libraryCategory.Set(CategoryAll)
							}
							w.SelectNav(NavAllMedia)
						},
						colors,
					)
					stepPx := float32(456)
					arrowTop := float32(86)
					if videoOnlyRecent {
						stepPx = 500
						arrowTop = 50
					}
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:recently-added",
						label:    "Recently Added Row",
						gap:      14,
						stepPx:   stepPx,
						arrowTop: arrowTop,
					}, colors, func() {
						for _, card := range shownRecent {
							if videoOnlyRecent {
								w.videoRowItem(viewCtx, card, colors)
							} else {
								w.posterRowItem(viewCtx, card, colors)
							}
						}
					})
				})
			}

			renderMoviesSection := func() {
				if len(movies) == 0 {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(
						i18n.T("welcome.home.moviesFeatured"),
						len(movies),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavMovies) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:movies",
						label:    "Movies Featured Row",
						gap:      14,
						stepPx:   456,
						arrowTop: 86,
					}, colors, func() {
						for _, card := range movies[:min(len(movies), 12)] {
							w.posterRowItem(viewCtx, card, colors)
						}
					})
				})
			}

			renderSeriesSection := func() {
				if len(series) == 0 {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(
						i18n.T("welcome.home.seriesFeatured"),
						len(series),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavSeries) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:series",
						label:    "Series Featured Row",
						gap:      14,
						stepPx:   456,
						arrowTop: 86,
					}, colors, func() {
						for _, card := range series[:min(len(series), 12)] {
							w.posterRowItem(viewCtx, card, colors)
						}
					})
				})
			}

			renderVideosSection := func() {
				if len(videos) == 0 {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(
						i18n.T("welcome.home.videos"),
						len(videos),
						i18n.T("welcome.action.viewAll"),
						func() { w.SelectNav(NavVideos) },
						colors,
					)
					w.renderHorizontalShelf(horizontalShelfOpts{
						key:      "home:videos",
						label:    "Videos Featured Row",
						gap:      14,
						stepPx:   500,
						arrowTop: 50,
					}, colors, func() {
						for _, card := range videos[:min(len(videos), 12)] {
							w.videoRowItem(viewCtx, card, colors)
						}
					})
				})
			}

			renderSourcesOverviewSection := func() {
				if len(srcs) == 0 {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(
						i18n.T("welcome.home.sourcesOverview"),
						len(srcs),
						i18n.T("welcome.action.addSource"),
						func() { w.openAddSourceModal() },
						colors,
					)
					ui.Box().
						Label("Sources Overview Grid").
						Style(
							s.Width(s.Fill),
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(210))),
							s.GapX(12),
							s.GapY(12),
							s.Align(s.Start),
						).Children(func() {
						for _, src := range srcs {
							item := src
							ui.ButtonBase().
								Label("Source Overview "+item.Name).
								Tooltip(sourceRowTooltip(item)).
								OnClick(func() { w.OpenSource(item.ID) }).
								Style(
									s.Position(s.Relative),
									s.Overflow(s.Clip),
									s.Width(s.Fill),
									s.Padding(12, studio.CardPadX),
									s.Radius(12),
									s.BorderWidth(studio.CardBorderWidth),
									s.Align(s.Center),
									s.Justify(s.Start),
									s.Gap(12),
									s.Cursor(s.CursorPointer),
									ui.Animate(studio.RowTransition),
									s.Dynamic(func() s.Attr {
										sc := colors()
										border := sc.CardBorder
										if item.Status == SourceScanning {
											border = sc.Brand.Alpha(0.32)
										} else if item.Status == SourceError {
											border = sc.Danger.Alpha(0.35)
										}
										return s.Of(
											s.Background(sc.CardBg),
											s.BorderColor(border),
											s.Hover(s.Background(sc.HoverBg)),
										)
									}),
								).Children(func() {
								sourceLayeredIcon(item.Kind, 24, nil)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
										ui.Text(item.Name).
											Role(ui.RoleNone).
											Label("Source Overview Title " + item.Name).
											Style(
												s.MinWidth(0),
												s.FontSize(13),
												s.FontWeight(s.Medium),
												s.SingleLine(true),
												s.Ellipsis("…"),
												s.TextAlign(s.Start),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
											)
										if item.Status == SourceScanning {
											renderPulsingDot(5, func() s.Color { return colors().Brand })
										} else if item.Status == SourceError {
											ui.Box().
												Role(ui.RoleNone).
												Style(
													s.Width(6),
													s.Height(6),
													s.Radius(3),
													s.NoShrink(true),
													s.Dynamic(func() s.Attr { return s.Background(colors().Danger) }),
												)
										}
									})
									switch item.Status {
									case SourceScanning:
										prog := effectiveScanProgress(item)
										ui.Text(formatScanProgressText(prog)).Style(
											s.FontSize(11.5),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }),
										)
									case SourceError:
										errText := strings.TrimSpace(item.LastError)
										if errText == "" {
											errText = i18n.T("welcome.sources.statusError")
										} else {
											errText = i18n.T("welcome.sources.statusError") + " · " + errText
										}
										ui.Text(errText).Style(
											s.FontSize(11.5),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
										)
									default:
										meta := sourceKindBadgeLabel(item.Kind)
										if item.ItemCount > 0 {
											meta += " · " + i18n.Tf("welcome.sources.itemCount", map[string]any{"count": item.ItemCount})
										}
										if rel := formatRelativeScanTime(item.LastScanAt); rel != "" {
											meta += " · " + rel
										}
										ui.Text(meta).Style(
											s.FontSize(11.5),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
										)
									}
								})
								welcomeLineIcon("chevron-right", 14, 1.75, studio.SubtleIconColor)

								if item.Status == SourceScanning {
									prog := effectiveScanProgress(item)
									ui.Box().
										Role(ui.RoleNone).
										Label("Source Overview Progress " + item.ID).
										PassThrough(true).
										Style(
											s.Position(s.Absolute),
											s.Left(0),
											s.Right(0),
											s.Bottom(0),
											s.Height(2.5),
											s.Overflow(s.Clip),
											s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
										).Children(func() {
										if prog.ScrapeTotal > 0 {
											ui.Box().
												Role(ui.RoleNone).
												Style(
													s.Height(2.5),
													s.Width(s.Percent(scrapeProgressPercent(prog))),
													s.Dynamic(func() s.Attr { return s.Background(colors().Brand) }),
												)
										} else {
											renderIndeterminateBar(2.5, colors)
										}
									})
								}
							})
						}
					})
				})
			}

			renderBuiltinSection := func(anchorID string) {
				switch anchorID {
				case pluginui.AnchorWelcomeHomeContinueWatching:
					renderContinueSection()
				case "builtin:welcome.home.quickOpen":
					renderQuickOpenSection()
				case "builtin:welcome.home.recents", pluginui.AnchorWelcomeHomeRecentlyPlayed:
					// Reserved anchor for plugin placement relative to recents.
				case pluginui.AnchorWelcomeHomeRecentlyAdded:
					renderRecentlyAddedSection()
				case "builtin:welcome.home.movies":
					renderMoviesSection()
				case "builtin:welcome.home.series":
					renderSeriesSection()
				case "builtin:welcome.home.videos":
					renderVideosSection()
				case "builtin:welcome.home.sources":
					renderSourcesOverviewSection()
				}
			}

			renderAllBuiltinSections := func() {
				renderContinueSection()
				renderQuickOpenSection()
				renderRecentlyAddedSection()
				renderMoviesSection()
				renderSeriesSection()
				renderVideosSection()
				renderSourcesOverviewSection()
			}

			slots := w.pluginSlots()
			if slots == nil {
				renderAllBuiltinSections()
				return
			}

			resolved := slots.ResolveSlot(pluginui.SlotWelcomeHomeSections, []pluginui.BuiltinItem{
				{ID: "continueWatching", AnchorID: pluginui.AnchorWelcomeHomeContinueWatching},
				{ID: "quickOpen", AnchorID: "builtin:welcome.home.quickOpen"},
				{ID: "recents", AnchorID: "builtin:welcome.home.recents"},
				{ID: "recentlyPlayed", AnchorID: pluginui.AnchorWelcomeHomeRecentlyPlayed},
				{ID: "recentlyAdded", AnchorID: pluginui.AnchorWelcomeHomeRecentlyAdded},
				{ID: "movies", AnchorID: "builtin:welcome.home.movies"},
				{ID: "series", AnchorID: "builtin:welcome.home.series"},
				{ID: "videos", AnchorID: "builtin:welcome.home.videos"},
				{ID: "sources", AnchorID: "builtin:welcome.home.sources"},
			}, w.slotEvalCtx())

			if resolved.ReplacedBy != nil {
				rep := *resolved.ReplacedBy
				if rep.Surface.Mode == pluginui.SurfaceModeWebView {
					surfID := firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID, "welcome.home")
					if host := w.resolveWebViewHost(rep.PluginID, surfID, rep.Surface.Entry); host != nil {
						studio.StudioCard("Plugin Home WebView Card", colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
							w.renderWelcomeWebView(host, "Plugin Home WebView", 0, colors)
						})
						return
					}
					renderAllBuiltinSections()
					return
				}
				surf, ok := w.resolveSDUISurface(rep.PluginID, firstNonEmptyStr(rep.Surface.SurfaceID, rep.ID))
				if !ok {
					renderAllBuiltinSections()
					return
				}
				w.renderSDUIWithFallback(surf, w.sduiRenderContext(colors, rep.PluginID, surf.SurfaceID, nil), renderAllBuiltinSections)
				return
			}

			for _, it := range resolved.Items {
				if it.IsBuiltin() {
					renderBuiltinSection(it.AnchorID)
					continue
				}
				if it.Mutation != nil {
					w.renderPluginHomeSection(*it.Mutation, colors)
				}
			}
		})
	})
}

func (w *WelcomeWindow) renderQuickOpenCard(colors func() studio.Colors) {
	studio.StudioCard("Quick Open Card", colors, s.Padding(18, studio.CardPadX), func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(20)).Children(func() {
			// Left: calm local player drop zone & immediate open actions
			ui.Column().Style(s.Grow(1.2), s.MinWidth(0), s.Align(s.Start), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
					welcomeLineIcon("film", 18, 1.65, studio.PrimaryIconColor)
					ui.Text(i18n.T("welcome.quickOpen.title")).Style(
						s.FontSize(14.5),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				})
				ui.Text(i18n.T("welcome.quickOpen.dropHint")).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.LineHeight(1.45),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
				ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.openFile")).
						OnClick(w.triggerOpenFile).
						Style(studio.PrimaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.quickOpen.openFile")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
						})
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.openURL")).
						OnClick(w.triggerOpenURL).
						Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.quickOpen.openURL")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
						})
				})
			})

			// Vertical hairline separator
			ui.Box().Style(
				s.Width(1),
				s.Height(84),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
			)

			// Right: dismissible callout to connect local folders / Cloudflare R2 / S3 / NAS for poster wall
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
					ui.Text(i18n.T("welcome.quickOpen.libraryTitle")).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.dismiss")).
						Tooltip(i18n.T("welcome.quickOpen.dismiss")).
						OnClick(func() { w.quickOpenDismissed.Set(true) }).
						Style(
							s.Width(22),
							s.Height(22),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								return s.Hover(s.Background(colors().HoverBg))
							}),
						).Children(func() {
						welcomeLineIcon("x", 13, 1.75, studio.SubtleIconColor)
					})
				})
				ui.Text(i18n.T("welcome.quickOpen.libraryHint")).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.LineHeight(1.45),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
				ui.Row().Style(s.Align(s.Center), s.Justify(s.Start)).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("welcome.quickOpen.connectSources")).
						OnClick(func() { w.openAddSourceModal() }).
						Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							welcomeLineIcon("plus", 13, 1.8, studio.MutedIconColor)
							ui.Text(i18n.T("welcome.quickOpen.connectSources")).Style(s.FontSize(12), s.FontWeight(s.Medium))
						})
				})
			})
		})
	})
}

func (w *WelcomeWindow) continueWideCard(viewCtx context.Context, item ContinueItem, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	ratio := item.ProgressRatio()

	var initialBmp *ui.Bitmap
	var resolved bool
	if item.BackdropKey != "" {
		initialBmp, resolved = w.peekPoster("art:" + item.BackdropKey)
	} else if item.PosterKey != "" {
		initialBmp, resolved = w.peekPoster("art:" + item.PosterKey)
	} else if item.URL != "" {
		initialBmp, resolved = w.peekPoster("hist:" + item.URL)
	}
	thumbSig := ui.NewSignal(initialBmp)
	if !resolved {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		if item.BackdropKey != "" && w.deps.ArtworkLoader != nil {
			w.requestArtwork(viewCtx, item.BackdropKey, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						thumbSig.Set(bmp)
					}
				})
			})
		} else if item.PosterKey != "" && w.deps.ArtworkLoader != nil {
			w.requestArtwork(viewCtx, item.PosterKey, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						thumbSig.Set(bmp)
					}
				})
			})
		} else if item.URL != "" {
			he := model.HistoryEntry{
				URL:       item.URL,
				Name:      item.Title,
				Progress:  item.Position,
				Duration:  item.Duration,
				IsNetwork: item.IsNetwork,
			}
			if w.canLoadHistoryPoster(he) {
				w.requestHistoryPoster(viewCtx, he, func(bmp *ui.Bitmap) {
					w.poster.post(func() {
						if !disposed && bmp != nil {
							thumbSig.Set(bmp)
						}
					})
				})
			}
		}
	}

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(252),
			s.NoShrink(true),
		).Children(func() {
		ui.ButtonBase().
			Label("Continue "+item.Title).
			OnClick(func() {
				if item.URL != "" {
					w.playURL(item.URL)
				} else if item.MediaID != "" {
					w.OpenDetail(item.MediaID)
				}
			}).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.Gap(8),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			// 16:9 Wide Thumbnail Surface
			ui.Box().
				Role(ui.RoleNone).
				Label("Continue Thumb "+item.Title).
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
								s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return thumbSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return thumbSig.Get() }).
						Fit(ui.Cover).
						Label("Continue Image "+item.Title).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					welcomeLineIcon("film", 24, 1.5, studio.SubtleIconColor)
				})

				// Top-left source & offline badges
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(7), s.Left(7), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						badge := item.SourceBadge
						if badge == "" && item.SourceKind != "" {
							badge = sourceKindBadgeLabel(item.SourceKind)
						}
						if badge != "" {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Background(s.RGBA(0, 0, 0, 0.62)),
							).Children(func() {
								ui.Text(badge).Style(
									s.FontSize(10),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
						if item.IsOffline {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Background(studio.LightColors.Positive.Alpha(0.88)),
							).Children(func() {
								ui.Text(i18n.T("welcome.badge.offline")).Style(
									s.FontSize(10),
									s.FontWeight(s.Semibold),
									s.TextColor(s.Hex("#FFFFFF")),
								)
							})
						}
						if item.IsNextUp {
							ui.Box().Style(
								s.Padding(2, 6),
								s.Radius(5),
								s.Background(studio.AccentBlue.Alpha(0.88)),
							).Children(func() {
								ui.Text(i18n.T("welcome.badge.nextUp")).Style(
									s.FontSize(10),
									s.FontWeight(s.Semibold),
									s.TextColor(s.Hex("#FFFFFF")),
								)
							})
						}
					})

				// Hover center Play button overlay (absolute full-inset wrapper so it never takes flex flow space)
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Box().
						PassThrough(true).
						Style(
							s.Width(38),
							s.Height(38),
							s.Radius(19),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.25)),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Opacity(1)
								}
								return s.Opacity(0)
							}),
						).Children(func() {
						welcomeLineIcon("play", 16, 1.8, func(bool) s.Color { return s.Hex("#FFFFFF") })
					})
				})

				// Bottom-right remaining time pill
				if remStr := formatRemaining(item.Remaining); remStr != "" {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(7),
							s.Bottom(8),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.62)),
						).Children(func() {
						ui.Text(remStr).Style(
							s.FontSize(10),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
					})
				}

				// Bottom progress hairline
				if ratio > 0 {
					pct := max(ratio*100, float32(3))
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
							s.Width(s.Percent(pct)),
							s.Height(3),
							s.Background(studio.AccentBlue),
						)
					})
				}
			})

			// Title + subtitle
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(item.Title).
					Role(ui.RoleNone).
					Label("Continue Title " + item.Title).
					Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				sub := item.Subtitle
				if item.EpisodeCode != "" {
					if sub != "" {
						sub = item.EpisodeCode + " · " + sub
					} else {
						sub = item.EpisodeCode
					}
				}
				if sub != "" {
					ui.Text(sub).Style(
						s.FontSize(11.5),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			})
		})

		// Top-right hover quick actions: Mark Watched & Remove from Continue Watching
		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Top(6),
				s.Right(6),
				s.ZIndex(3),
				s.Gap(4),
				ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					if hovered.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			).Children(func() {
			if item.MediaID != "" && w.deps.Library != nil {
				ui.ButtonBase().
					Label(i18n.T("welcome.continue.markWatched")+" "+item.Title).
					Tooltip(i18n.T("welcome.continue.markWatched")).
					OnClick(func() {
						_ = w.deps.Library.MarkWatched(item.MediaID, item.EpisodeID, true)
						w.Refresh()
					}).
					Style(
						s.Width(22),
						s.Height(22),
						s.Radius(11),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(0, 0, 0, 0.65)),
						s.Cursor(s.CursorPointer),
					).Children(func() {
					welcomeLineIcon("check", 12, 2.0, func(bool) s.Color { return s.Hex("#FFFFFF") })
				})
			}
			ui.ButtonBase().
				Label(i18n.T("welcome.continue.remove")+" "+item.Title).
				Tooltip(i18n.T("welcome.continue.remove")).
				OnClick(func() {
					if strings.HasPrefix(item.ID, "hist:") {
						if w.deps.History != nil {
							_ = w.deps.History.Remove(item.URL)
						}
					} else if w.deps.Library != nil {
						_ = w.deps.Library.RemoveContinue(item.ID)
					}
					w.Refresh()
				}).
				Style(
					s.Width(22),
					s.Height(22),
					s.Radius(11),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.RGBA(0, 0, 0, 0.65)),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				welcomeLineIcon("x", 12, 2.0, func(bool) s.Color { return s.Hex("#FFFFFF") })
			})
		})
	})
}

func whiteIconColor(bool) s.Color { return s.Hex("#FFFFFF") }

func renderOfflineMicroBadge(label, text string, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Padding(2, 6),
		s.Radius(5),
		s.Gap(3),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.RGBA(12, 166, 114, 0.90)),
	}
	attrs = append(attrs, extra...)
	ui.Row().
		PassThrough(true).
		Label(label).
		Style(attrs...).
		Children(func() {
			welcomeLineIcon("check", 10, 2.2, whiteIconColor)
			ui.Text(text).
				Role(ui.RoleNone).
				Style(
					s.FontSize(9.5),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextColor(s.Hex("#FFFFFF")),
				)
		})
}

func renderDownloadingMicroBadge(label, text string, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Padding(2, 6),
		s.Radius(5),
		s.Gap(3),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(studio.AccentBlue.Alpha(0.90)),
	}
	attrs = append(attrs, extra...)
	ui.Row().
		PassThrough(true).
		Label(label).
		Style(attrs...).
		Children(func() {
			welcomeLineIcon("download", 10, 2.0, whiteIconColor)
			ui.Text(text).
				Role(ui.RoleNone).
				Style(
					s.FontSize(9.5),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextColor(s.Hex("#FFFFFF")),
				)
		})
}

func (w *WelcomeWindow) renderPluginHomeSection(m pluginui.SlotMutation, colors func() studio.Colors) {
	ui.Column().
		Label("Plugin Home Section " + m.ID).
		Style(s.Width(s.Fill), s.Gap(10)).
		Children(func() {
			if m.Surface.Title != "" {
				var onAction func()
				actionLabel := ""
				if m.Surface.Route != "" {
					actionLabel = i18n.T("welcome.action.viewAll")
					route := m.Surface.Route
					onAction = func() { w.NavigatePluginRoute(route) }
				}
				w.sectionHeader(m.Surface.Title, 0, actionLabel, onAction, colors)
			}
			if m.Surface.Mode == pluginui.SurfaceModeWebView {
				surfID := firstNonEmptyStr(m.Surface.SurfaceID, m.ID)
				if host := w.resolveWebViewHost(m.PluginID, surfID, m.Surface.Entry); host != nil {
					studio.StudioCard("Plugin Home WebView "+m.ID, colors, s.Of(s.Padding(12), s.Align(s.Stretch)), func() {
						w.renderWelcomeWebView(host, "Plugin Home WebView "+m.ID, 240, colors)
					})
					return
				}
			}
			if surf, ok := w.resolveSDUISurface(m.PluginID, firstNonEmptyStr(m.Surface.SurfaceID, m.ID)); ok {
				pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, m.PluginID, surf.SurfaceID, nil))
			}
		})
}

func (w *WelcomeWindow) posterRowItem(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	ui.Box().Style(s.Width(138), s.NoShrink(true)).Children(func() {
		w.posterCard(viewCtx, card, colors)
	})
}

func (w *WelcomeWindow) cardEvalCtx(card MediaCard) map[string]any {
	ctx := w.slotEvalCtx()
	ctx["mediaId"] = card.ID
	ctx["mediaKind"] = string(card.Kind)
	ctx["title"] = card.Title
	ctx["year"] = card.Year
	ctx["sourceId"] = card.SourceID
	ctx["favorite"] = card.Favorite
	ctx["isOffline"] = card.IsOffline
	return ctx
}

func (w *WelcomeWindow) posterCard(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	initialBmp, resolved := w.peekPoster("art:" + card.PosterKey)
	bmpSig := ui.NewSignal(initialBmp)
	if !resolved && card.PosterKey != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, card.PosterKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					bmpSig.Set(bmp)
				}
			})
		})
	}

	btn := ui.ButtonBase().
		Label(card.Title).
		OnHover(hovered.Set).
		OnClick(func() { w.OpenDetail(card.ID) }).
		Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Gap(7),
			s.Cursor(s.CursorPointer),
		)

	if slots := w.pluginSlots(); slots != nil {
		menuRes := slots.ResolveSlot(pluginui.SlotWelcomeCardContextMenu, nil, w.cardEvalCtx(card))
		var menuMuts []pluginui.SlotMutation
		for _, it := range menuRes.Items {
			if it.Mutation != nil {
				menuMuts = append(menuMuts, *it.Mutation)
			}
		}
		menuMuts = append(menuMuts, menuRes.SlotAugments...)
		if len(menuMuts) > 0 {
			c := card
			btn.ContextMenu(func(m *ui.Menu) {
				for _, mut := range menuMuts {
					mt := mut
					label := firstNonEmptyStr(mt.Surface.Title, mt.ID)
					action := firstNonEmptyStr(mt.Surface.Action, mt.ID)
					m.Item(label).ID(mt.PluginID + ":" + mt.ID).OnClick(func() {
						payload := map[string]any{
							"mediaId":   c.ID,
							"mediaKind": string(c.Kind),
							"title":     c.Title,
							"sourceId":  c.SourceID,
						}
						for k, v := range mt.Surface.Meta {
							if _, exists := payload[k]; !exists {
								payload[k] = v
							}
						}
						w.emitPluginAction(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, pluginui.SlotWelcomeCardContextMenu), action, payload)
						if mt.Surface.Route != "" && mt.Surface.Action == "" {
							w.NavigatePluginRoute(mt.Surface.Route)
						}
					})
				}
			})
		}
	}

	btn.Children(func() {
		// 2:3 Vertical Poster Surface
		ui.Box().
			Role(ui.RoleNone).
			Label("Poster Thumb "+card.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.AspectRatio(2.0/3.0),
				s.Radius(10),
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
							s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
						)
					}
					return s.Of(
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
					Fit(ui.Cover).
					Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
			}, func() {
				placeholderIcon := "film"
				if card.Kind == MediaSeries {
					placeholderIcon = "tv"
				}
				welcomeLineIcon(placeholderIcon, 26, 1.5, studio.SubtleIconColor)
			})

			// Top-left quality micro-badges (4K / DV / HDR10+)
			if len(card.Tags) > 0 {
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, tag := range card.Tags[:min(len(card.Tags), 2)] {
							ui.Box().Style(
								s.Padding(1.5, 5),
								s.Radius(4),
								s.Background(s.RGBA(0, 0, 0, 0.62)),
							).Children(func() {
								ui.Text(tag).Style(
									s.FontSize(9.5),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
					})
			}

			// Top-right unwatched indicator (numeric pill for series, subtle 8x8 dot for movies)
			if card.UnwatchedCount > 0 {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Right(8),
						s.ZIndex(2),
						s.MinWidth(18),
						s.Height(18),
						s.Padding(0, 5),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(studio.AccentBlue),
					).Children(func() {
					ui.Text(fmt.Sprintf("%d", card.UnwatchedCount)).Style(
						s.FontSize(10),
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.TextColor(s.Hex("#FFFFFF")),
					)
				})
			} else if card.Unwatched {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Right(8),
						s.ZIndex(2),
						s.Width(8),
						s.Height(8),
						s.Radius(4),
						s.Background(studio.AccentBlue),
					)
			}

			// Bottom-left offline / downloading status micro-badge
			if card.IsOffline {
				badgeText := i18n.T("welcome.badge.offline")
				if card.EpisodeCount > 0 && card.OfflineCount > 0 && card.OfflineCount < card.EpisodeCount {
					badgeText = fmt.Sprintf("%d/%d", card.OfflineCount, card.EpisodeCount)
				}
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					badgeText,
					s.Position(s.Absolute),
					s.Bottom(8),
					s.Left(8),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(8),
					s.Left(8),
					s.ZIndex(2),
				)
			}

			// Bottom-right plugin-contributed overlay badges (welcome.card.badges)
			ui.Dynamic(func() {
				_ = w.pluginRev.Get()
				slots := w.pluginSlots()
				if slots == nil {
					return
				}
				badgeRes := slots.ResolveSlot(pluginui.SlotWelcomeCardBadges, nil, w.cardEvalCtx(card))
				var badgeMuts []pluginui.SlotMutation
				for _, it := range badgeRes.Items {
					if it.Mutation != nil {
						badgeMuts = append(badgeMuts, *it.Mutation)
					}
				}
				badgeMuts = append(badgeMuts, badgeRes.SlotAugments...)
				if len(badgeMuts) == 0 {
					return
				}
				ui.Row().
					PassThrough(true).
					Label("Plugin Card Badges "+card.ID).
					Style(s.Position(s.Absolute), s.Bottom(8), s.Right(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, mut := range badgeMuts {
							mt := mut
							if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
								if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
									pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
										"mediaId": card.ID,
									}))
									continue
								}
							}
							txt := mutationBadgeText(mt)
							if txt == "" {
								txt = strings.TrimSpace(mt.Surface.Title)
							}
							if txt == "" {
								continue
							}
							bg := s.RGBA(0, 0, 0, 0.70)
							switch mutationBadgeTone(mt) {
							case "brand":
								if mt.Surface.Meta != nil && mt.Surface.Meta["tone"] == "brand" {
									bg = studio.AccentBlue.Alpha(0.90)
								}
							case "positive":
								bg = studio.LightColors.Positive.Alpha(0.90)
							case "warning":
								bg = studio.AccentAmber.Alpha(0.90)
							case "danger":
								bg = studio.LightColors.Danger.Alpha(0.90)
							}
							ui.Box().
								Label("Card Plugin Badge "+card.ID+" "+txt).
								Style(
									s.Padding(1.5, 5.5),
									s.Radius(4),
									s.Background(bg),
								).Children(func() {
								ui.Text(txt).Style(
									s.FontSize(9.5),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
					})
			})
		})

		// Title + Year & Rating
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(card.Title).
				Role(ui.RoleNone).
				Label("Poster Title " + card.Title).
				Style(
					s.FontSize(12.5),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						if hovered.Get() {
							return s.Of(s.FontWeight(s.Semibold), s.TextColor(colors().TextPrimary))
						}
						return s.Of(s.FontWeight(s.Medium), s.TextColor(colors().TextPrimary))
					}),
				)
			var metaParts []string
			if card.Year > 0 {
				metaParts = append(metaParts, fmt.Sprintf("%d", card.Year))
			}
			if card.Rating > 0 {
				metaParts = append(metaParts, fmt.Sprintf("★ %.1f", card.Rating))
			}
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(
					s.FontSize(11),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
		})
	})
}

func (w *WelcomeWindow) videoRowItem(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	ui.Box().Style(s.Width(236), s.NoShrink(true)).Children(func() {
		w.videoWideCard(viewCtx, card, colors)
	})
}

func (w *WelcomeWindow) videoWideCard(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	artKey := card.BackdropKey
	if artKey == "" {
		artKey = card.PosterKey
	}
	initialBmp, resolved := w.peekPoster("art:" + artKey)
	bmpSig := ui.NewSignal(initialBmp)
	if !resolved && artKey != "" && w.deps.ArtworkLoader != nil {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestArtwork(viewCtx, artKey, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && bmp != nil {
					bmpSig.Set(bmp)
				}
			})
		})
	}

	ui.ButtonBase().
		Label(card.Title).
		OnHover(hovered.Set).
		OnClick(func() { w.OpenDetail(card.ID) }).
		Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Justify(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Gap(7),
			s.Cursor(s.CursorPointer),
		).Children(func() {
		// 16:9 Widescreen Video Thumbnail Surface
		ui.Box().
			Role(ui.RoleNone).
			Label("Video Thumb "+card.Title).
			Style(
				s.Position(s.Relative),
				s.Width(s.Fill),
				s.AspectRatio(16.0/9.0),
				s.Radius(10),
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
							s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
						)
					}
					return s.Of(
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
					)
				}),
			).Children(func() {
			ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
					Fit(ui.Cover).
					Label("Video Image "+card.Title).
					Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
			}, func() {
				welcomeLineIcon("play", 24, 1.5, studio.SubtleIconColor)
			})

			// Top-left badges: platform pill + quality micro-badge (max 2 pills total)
			var pills []string
			if plat := platformDisplayName(card.Platform); plat != "" {
				pills = append(pills, plat)
			}
			for _, tag := range card.Tags {
				if len(pills) >= 2 {
					break
				}
				if strings.TrimSpace(tag) != "" {
					pills = append(pills, tag)
				}
			}
			if len(pills) > 0 {
				ui.Row().
					PassThrough(true).
					Style(s.Position(s.Absolute), s.Top(7), s.Left(7), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, pill := range pills {
							ui.Box().Style(
								s.Padding(1.5, 5.5),
								s.Radius(4),
								s.Background(s.RGBA(0, 0, 0, 0.64)),
							).Children(func() {
								ui.Text(pill).Style(
									s.FontSize(9.5),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
					})
			}

			// Bottom-right duration pill
			if card.Duration > 0 {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Right(7),
						s.Bottom(7),
						s.ZIndex(2),
						s.Padding(1.5, 5.5),
						s.Radius(4),
						s.Background(s.RGBA(0, 0, 0, 0.68)),
					).Children(func() {
					ui.Text(model.FormatVideoTime(card.Duration.Seconds(), false)).Style(
						s.FontSize(10),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					)
				})
			}

			// Bottom-left offline / downloading status micro-badge (opposite duration pill)
			if card.IsOffline {
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					i18n.T("welcome.badge.offline"),
					s.Position(s.Absolute),
					s.Bottom(7),
					s.Left(7),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(7),
					s.Left(7),
					s.ZIndex(2),
				)
			}

			// Top-right subtle unwatched dot
			if card.Unwatched {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(8),
						s.Right(8),
						s.ZIndex(2),
						s.Width(8),
						s.Height(8),
						s.Radius(4),
						s.Background(studio.AccentBlue),
					)
			}

			// Bottom-left offline / downloading status micro-badge
			if card.IsOffline {
				badgeText := i18n.T("welcome.badge.offline")
				if card.EpisodeCount > 0 && card.OfflineCount > 0 && card.OfflineCount < card.EpisodeCount {
					badgeText = fmt.Sprintf("%d/%d", card.OfflineCount, card.EpisodeCount)
				}
				renderOfflineMicroBadge(
					"Offline Badge "+card.Title,
					badgeText,
					s.Position(s.Absolute),
					s.Bottom(8),
					s.Left(8),
					s.ZIndex(2),
				)
			} else if card.IsDownloading {
				renderDownloadingMicroBadge(
					"Downloading Badge "+card.Title,
					i18n.T("welcome.badge.downloading"),
					s.Position(s.Absolute),
					s.Bottom(8),
					s.Left(8),
					s.ZIndex(2),
				)
			}

			// Bottom-right plugin-contributed overlay badges (welcome.card.badges)
			ui.Dynamic(func() {
				_ = w.pluginRev.Get()
				slots := w.pluginSlots()
				if slots == nil {
					return
				}
				badgeRes := slots.ResolveSlot(pluginui.SlotWelcomeCardBadges, nil, w.cardEvalCtx(card))
				var badgeMuts []pluginui.SlotMutation
				for _, it := range badgeRes.Items {
					if it.Mutation != nil {
						badgeMuts = append(badgeMuts, *it.Mutation)
					}
				}
				badgeMuts = append(badgeMuts, badgeRes.SlotAugments...)
				if len(badgeMuts) == 0 {
					return
				}
				ui.Row().
					PassThrough(true).
					Label("Plugin Card Badges "+card.ID).
					Style(s.Position(s.Absolute), s.Bottom(8), s.Right(8), s.ZIndex(2), s.Gap(4)).
					Children(func() {
						for _, mut := range badgeMuts {
							mt := mut
							if mt.Surface.Mode == pluginui.SurfaceModeSDUI {
								if surf, ok := w.resolveSDUISurface(mt.PluginID, firstNonEmptyStr(mt.Surface.SurfaceID, mt.ID)); ok {
									pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, mt.PluginID, surf.SurfaceID, map[string]any{
										"mediaId": card.ID,
									}))
									continue
								}
							}
							txt := mutationBadgeText(mt)
							if txt == "" {
								txt = strings.TrimSpace(mt.Surface.Title)
							}
							if txt == "" {
								continue
							}
							bg := s.RGBA(0, 0, 0, 0.70)
							switch mutationBadgeTone(mt) {
							case "brand":
								if mt.Surface.Meta != nil && mt.Surface.Meta["tone"] == "brand" {
									bg = studio.AccentBlue.Alpha(0.90)
								}
							case "positive":
								bg = studio.LightColors.Positive.Alpha(0.90)
							case "warning":
								bg = studio.AccentAmber.Alpha(0.90)
							case "danger":
								bg = studio.LightColors.Danger.Alpha(0.90)
							}
							ui.Box().
								Label("Card Plugin Badge "+card.ID+" "+txt).
								Style(
									s.Padding(1.5, 5.5),
									s.Radius(4),
									s.Background(bg),
								).Children(func() {
								ui.Text(txt).Style(
									s.FontSize(9.5),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								)
							})
						}
					})
			})
		})

		// Title (2-line max) + Creator · Year metadata
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(card.Title).
				Role(ui.RoleNone).
				Label("Video Title " + card.Title).
				Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.LineHeight(1.32),
					s.MaxLines(2),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
			var metaParts []string
			if creator := strings.TrimSpace(card.Creator); creator != "" {
				metaParts = append(metaParts, creator)
			}
			if card.Year > 0 {
				metaParts = append(metaParts, fmt.Sprintf("%d", card.Year))
			}
			if len(metaParts) == 0 {
				if plat := platformDisplayName(card.Platform); plat != "" {
					metaParts = append(metaParts, plat)
				}
			}
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
		})
	})
}
