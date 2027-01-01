package welcome

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	detailSkeletonShimmerPeriod = 1650 * time.Millisecond
	detailSkeletonShimmerFPS    = 30
)

func detailSkeletonPalette(sc studio.Colors, heroMode, cardSurface bool) (base, highlight s.Color) {
	if cardSurface {
		if sc.Dark {
			return sc.TileSurface, s.RGBA(255, 255, 255, 0.095)
		}
		return s.RGBA(15, 23, 42, 0.055), s.RGBA(255, 255, 255, 0.72)
	}
	if heroMode && sc.Dark {
		return s.RGBA(255, 255, 255, 0.12), s.RGBA(255, 255, 255, 0.25)
	}
	if sc.Dark {
		return s.RGBA(255, 255, 255, 0.08), s.RGBA(255, 255, 255, 0.17)
	}
	if heroMode {
		return s.RGBA(15, 23, 42, 0.09), s.RGBA(255, 255, 255, 0.72)
	}
	return s.RGBA(15, 23, 42, 0.08), s.RGBA(255, 255, 255, 0.72)
}

// paintDetailShimmerRect paints a rounded skeleton fill plus a synchronized
// window-space diagonal light sweep so sibling skeleton placeholders across
// the detail view glide in unison. Under ReduceMotion it renders a clean
// static fill with zero animation frames.
func paintDetailShimmerRect(pt *ui.Painter, r ui.Rect, radius float32, sc studio.Colors, heroMode, cardSurface bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	rad := min(radius, min(r.W, r.H)/2)
	base, hi := detailSkeletonPalette(sc, heroMode, cardSurface)
	pt.Fill(r, base, rad)
	if pt.ReduceMotion() {
		return
	}
	pt.AnimationFrameRate(detailSkeletonShimmerFPS)
	elapsed := welcomeAnimClockSince(pt.Now()) % detailSkeletonShimmerPeriod
	u := float32(elapsed) / float32(detailSkeletonShimmerPeriod)

	vpW := viewportWidthPeek()
	if vpW < 640 {
		vpW = 960
	}
	bandW := max(float32(220), vpW*0.30)
	sweepCenter := -bandW + (vpW+2*bandW)*u - r.Y*0.16
	bandLeft := sweepCenter - bandW*0.5
	bandRight := bandLeft + bandW
	if bandRight <= r.X || bandLeft >= r.X+r.W {
		return
	}
	edge := s.Color{R: hi.R, G: hi.G, B: hi.B, A: 0}
	pt.Clip(r, rad, func() {
		pt.FillGradient(
			ui.Rect{X: bandLeft, Y: r.Y, W: bandW, H: r.H},
			ui.LinearGradient{
				Angle: 105,
				Stops: []ui.GradientStop{
					{Color: edge, At: 0.0},
					{Color: hi, At: 0.5},
					{Color: edge, At: 1.0},
				},
			},
			0,
		)
	})
}

func detailShimmerBox(label string, radius float32, heroMode, cardSurface bool, colors func() studio.Colors, attrs ...s.Attr) ui.Element {
	sc := studio.DarkColors
	styleAttrs := make([]s.Attr, 0, len(attrs)+2)
	styleAttrs = append(styleAttrs,
		s.Radius(radius),
		s.Dynamic(func() s.Attr {
			if colors != nil {
				sc = colors()
			} else {
				sc = studio.DarkColors
			}
			return s.Attr{}
		}),
	)
	styleAttrs = append(styleAttrs, attrs...)
	box := ui.Box().
		Role(ui.RoleNone).
		Style(styleAttrs...).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			paintDetailShimmerRect(pt, r, radius, sc, heroMode, cardSurface)
		})
	if label != "" {
		box.Label(label)
	}
	return box
}

// renderDetailArtworkShimmerOverlay paints a gentle shimmer inside a thumbnail
// or portrait slot while its network/disk bitmap is still decoding.
func renderDetailArtworkShimmerOverlay(radius float32, colors func() studio.Colors) {
	detailShimmerBox("", radius, false, true, colors,
		s.Position(s.Absolute),
		s.Insets(0),
		s.ZIndex(0),
		s.Align(s.Center), s.Justify(s.Center),
	).PassThrough(true).Children(func() { artworkSpinner(20) })
}

func renderDetailPrimaryMetaSkeleton(heroMode bool, colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Detail Meta Primary Skeleton").
		Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(10), s.NoShrink(true)).
		Children(func() {
			detailShimmerBox("", 5, heroMode, false, colors, s.Width(96), s.Height(17))
			detailShimmerBox("", 5, heroMode, false, colors, s.Width(44), s.Height(17))
			detailShimmerBox("", 5, heroMode, false, colors, s.Width(68), s.Height(18))
		})
}

func renderDetailSecondaryMetaSkeleton(heroMode bool, colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Detail Meta Secondary Skeleton").
		Style(
			s.Width(s.Fill),
			s.MinHeight(28),
			s.Margin(10, 0, 0, 0),
			s.Align(s.Center),
			s.Gap(10),
		).Children(func() {
		detailShimmerBox("", 6, heroMode, false, colors, s.Dynamic(func() s.Attr {
			if isBigScreenActive() {
				return s.Of(s.Width(68), s.Height(36))
			}
			return s.Of(s.Width(58), s.Height(28))
		}))
		detailShimmerBox("", 5, heroMode, false, colors, s.Width(64), s.Height(15))
		detailShimmerBox("", 5, heroMode, false, colors, s.Width(54), s.Height(15))
	})
}

func renderDetailOverviewSkeleton(heroMode bool, colors func() studio.Colors) {
	ui.Column().
		Role(ui.RoleNone).
		Label("Detail Overview Skeleton").
		Style(
			s.Width(s.Fill),
			s.Margin(18, 0, 0, 0),
			s.Align(s.Start),
			s.Gap(10),
		).Children(func() {
		for _, pct := range []float32{100, 92, 66} {
			p := pct
			detailShimmerBox("", 6, heroMode, false, colors,
				s.Width(s.Percent(p)),
				s.Dynamic(func() s.Attr {
					if isBigScreenActive() {
						return s.Height(17)
					}
					return s.Height(14)
				}),
			)
		}
	})
}

func renderDetailActionLoadingSkeleton(det *MediaDetail, heroMode bool, colors func() studio.Colors, label string) {
	// Match the exact capsule dimensions and paired spacing of the Play CTA +
	// route selector so the Favorite button and Hero height stay locked in place.
	sc := studio.DarkColors
	ui.Row().
		Role(ui.RoleNone).
		Style(
			s.Wrap(true),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.MaxWidth(s.Fill),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Gap(6)
				}
				return s.Gap(8)
			}),
		).Children(func() {
		ui.Row().
			Role(ui.RoleNone).
			Label("Detail Play Loading Capsule").
			Style(
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(10),
				s.NoShrink(true),
				s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					if colors != nil {
						sc = colors()
					} else {
						sc = studio.DarkColors
					}
					height := detailActionHeight()
					sizeAttr := s.Of(s.MinWidth(176), s.Padding(0, 28))
					if isCompactLayout() {
						sizeAttr = s.Of(s.MinWidth(140), s.Padding(0, 20))
					} else if isBigScreenActive() {
						sizeAttr = s.Of(s.MinWidth(240), s.Padding(0, 36))
					}
					sizeAttr = s.Of(sizeAttr, s.Height(height), s.MinHeight(height))
					if heroMode && sc.Dark {
						return s.Of(sizeAttr, s.BorderColor(s.RGBA(255, 255, 255, 0.20)))
					}
					return s.Of(sizeAttr, s.BorderColor(sc.Hairline))
				}),
			).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				paintDetailShimmerRect(pt, r, 999, sc, heroMode, false)
			}).
			Children(func() {
				ui.Spinner().PassThrough(true).Style(s.Width(15), s.Height(15))
				ui.Text(label).
					Label("Catalog Detail Status").
					Style(
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							cur := studio.DarkColors
							if colors != nil {
								cur = colors()
							}
							fs := float32(14)
							if tk := currentLayoutTokens(); tk.BigScreen {
								fs = tk.Type.Control
							}
							if heroMode && cur.Dark {
								return s.Of(s.FontSize(fs), s.TextColor(s.RGBA(255, 255, 255, 0.84)))
							}
							return s.Of(s.FontSize(fs), s.TextColor(cur.TextSecondary))
						}),
					)
			})
		if det != nil && (det.Kind == MediaSeries || det.Kind == MediaMovie) && !det.Live {
			// Reserve the route/version selector pill slot alongside the Play CTA.
			detailShimmerBox("Detail Route Loading Pill", 999, heroMode, false, colors,
				s.NoShrink(true),
				s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					cur := studio.DarkColors
					if colors != nil {
						cur = colors()
					}
					height := detailActionHeight()
					wPill := float32(136)
					if isBigScreenActive() {
						wPill = 168
					}
					border := cur.Hairline
					if heroMode && cur.Dark {
						border = s.RGBA(255, 255, 255, 0.14)
					}
					return s.Of(
						s.Width(wPill),
						s.Height(height),
						s.MinHeight(height),
						s.BorderColor(border),
					)
				}),
			)
		}
	})
}

func renderDetailEpisodeCardSkeleton(fillWidth bool, colors func() studio.Colors) {
	widthAttr := s.Of(
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			return s.Width(shelfCardWidth(252, 208, 28))
		}),
	)
	if fillWidth {
		widthAttr = s.Width(s.Fill)
	}
	ui.Column().
		Role(ui.RoleNone).
		Style(
			widthAttr,
			s.Align(s.Stretch),
			s.Gap(8),
		).Children(func() {
		detailShimmerBox("Detail Episode Thumbnail Skeleton", 11, false, true, colors,
			s.Width(s.Fill),
			s.AspectRatio(16.0/9.0),
			s.BorderWidth(1),
			s.Dynamic(func() s.Attr {
				return s.Of(
					s.Radius(currentLayoutTokens().Card.Radius),
					s.BorderColor(colors().CardBorder),
				)
			}),
		)
		// Match renderEpisodeCardSized's exact Title + 34px/48px overview slot geometry.
		ui.Column().
			Role(ui.RoleNone).
			Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(4)).
			Children(func() {
				detailShimmerBox("", 5, false, false, colors,
					s.Width(s.Percent(58)),
					s.Height(16),
				)
				ui.Column().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.Align(s.Start),
						s.Justify(s.Start),
						s.Gap(6),
						s.Padding(2, 0, 0, 0),
						s.Dynamic(func() s.Attr {
							if isBigScreenActive() {
								return s.Height(48)
							}
							return s.Height(34)
						}),
					).Children(func() {
					detailShimmerBox("", 4, false, false, colors, s.Width(s.Percent(92)), s.Height(11))
					detailShimmerBox("", 4, false, false, colors, s.Width(s.Percent(64)), s.Height(11))
				})
			})
	})
}

func renderDetailEpisodeCardsSkeleton(colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Detail Episodes Skeleton").
		Style(
			s.Width(s.Fill),
			s.Overflow(s.Clip),
			s.Align(s.Start),
			s.Justify(s.Start),
			s.Padding(2, 0, 4, 0),
			s.Gap(16),
		).Children(func() {
		for range 5 {
			renderDetailEpisodeCardSkeleton(false, colors)
		}
	})
}

// renderDetailLargeEpisodesSkeleton mirrors the high-density Episode Navigator
// geometry (toolbar + range strip + compact number grid) when switching to an
// unloaded large season (> 24 episodes).
func renderDetailLargeEpisodesSkeleton(colors func() studio.Colors) {
	ui.Column().
		Role(ui.RoleNone).
		Label("Detail Episodes Skeleton").
		Style(s.Width(s.Fill), s.Gap(14)).
		Children(func() {
			// Toolbar skeleton: search field + sort + view mode capsule
			ui.Row().
				Role(ui.RoleNone).
				Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).
				Children(func() {
					detailShimmerBox("", 16, false, false, colors, s.Dynamic(func() s.Attr {
						if isCompactLayout() && !isFoldableUnfoldedPortrait() {
							return s.Of(s.Width(s.Fill), s.Height(32))
						}
						return s.Of(s.Width(204), s.Height(32))
					}))
					ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
						detailShimmerBox("", 16, false, false, colors, s.Width(72), s.Height(32))
						detailShimmerBox("", 16, false, false, colors, s.Width(94), s.Height(32))
					})
				})
			// Range pills strip skeleton
			ui.Row().
				Role(ui.RoleNone).
				Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Align(s.Center), s.Gap(6)).
				Children(func() {
					for _, w := range []float32{62, 68, 76, 76, 76} {
						detailShimmerBox("", 14, false, false, colors, s.Width(w), s.Height(28), s.NoShrink(true))
					}
				})
			// Compact episode tile grid skeleton
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(s.Fill),
					s.Align(s.Start),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.Of(s.Columns(s.RepeatAutoFill(s.Fr(1).Min(62))), s.GapX(7), s.GapY(7))
						}
						return s.Of(s.Columns(s.RepeatAutoFill(s.Fr(1).Min(74))), s.GapX(8), s.GapY(8))
					}),
				).Children(func() {
				for range 20 {
					detailShimmerBox("", 10, false, true, colors,
						s.Width(s.Fill),
						s.Height(44),
						s.BorderWidth(1),
						s.Dynamic(func() s.Attr { return s.BorderColor(colors().CardBorder) }),
					)
				}
			})
		})
}

func renderDetailSeasonEpisodesSkeleton(activeSeason *Season, colors func() studio.Colors) {
	if activeSeason != nil && activeSeason.EpisodeCount > largeEpisodeThreshold {
		renderDetailLargeEpisodesSkeleton(colors)
		return
	}
	renderDetailEpisodeCardsSkeleton(colors)
}

func renderDetailEpisodesSectionSkeleton(colors func() studio.Colors) {
	ui.Column().
		Role(ui.RoleNone).
		Label("Detail Season Section Skeleton").
		Style(
			s.Width(s.Fill),
			s.Gap(18),
			s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
		).Children(func() {
		ui.Row().
			Role(ui.RoleNone).
			Label("Detail Season Tabs Skeleton").
			Style(
				s.Width(s.Fill),
				s.Gap(24),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.BorderWidth(0, 0, 1, 0),
				s.Dynamic(func() s.Attr { return s.BorderColor(colors().Hairline) }),
			).Children(func() {
			widths := []float32{62, 54, 58}
			for i, tabW := range widths {
				active := i == 0
				w := tabW
				ui.Column().
					Role(ui.RoleNone).
					Style(s.Padding(4, 0, 0, 0), s.Gap(7), s.Align(s.Start)).
					Children(func() {
						detailShimmerBox("", 5, false, false, colors, s.Width(w), s.Height(17))
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(w),
								s.Height(2.5),
								s.Radius(1.5),
								s.Dynamic(func() s.Attr {
									if active {
										return s.Background(colors().Hairline)
									}
									return s.Background(s.Transparent)
								}),
							)
					})
			}
		})
		renderDetailEpisodeCardsSkeleton(colors)
	})
}

// renderDetailEpisodesTrailingSkeleton appends compact shimmer cards at the
// end of a visible episode shelf or grid while subsequent batches stream in.
func renderDetailEpisodesTrailingSkeleton(count int, fillWidth bool, colors func() studio.Colors) {
	if count <= 0 {
		return
	}
	for i := range count {
		if i == 0 {
			ui.Box().
				Role(ui.RoleNone).
				Label("Detail Episodes Loading More").
				Style(s.Dynamic(func() s.Attr {
					if fillWidth {
						return s.Width(s.Fill)
					}
					return s.NoShrink(true)
				})).
				Children(func() {
					renderDetailEpisodeCardSkeleton(fillWidth, colors)
				})
			continue
		}
		renderDetailEpisodeCardSkeleton(fillWidth, colors)
	}
}

func renderDetailPaginationBanner(loadedCount int, colors func() studio.Colors) {
	text := i18n.T("welcome.detail.loadingMoreEpisodes")
	if loadedCount > 0 {
		text = i18n.Tf("welcome.detail.loadingMoreEpisodesCount", map[string]any{"count": loadedCount})
	}
	ui.Row().
		Role(ui.RoleNone).
		Label("Detail Episodes Loading More").
		Style(
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(6),
			s.Padding(3, 10),
			s.Radius(999),
			s.BorderWidth(1),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if sc.Dark {
					return s.Of(
						s.Background(s.RGBA(255, 255, 255, 0.07)),
						s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
					)
				}
				return s.Of(
					s.Background(s.RGBA(15, 23, 42, 0.045)),
					s.BorderColor(sc.Hairline),
				)
			}),
		).Children(func() {
		ui.Spinner().PassThrough(true).Style(s.Width(12), s.Height(12))
		ui.Text(text).Style(
			s.FontSize(11.5),
			s.FontWeight(s.Medium),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
		)
	})
}

func renderDetailCastSkeleton(colors func() studio.Colors) {
	ui.Column().
		Role(ui.RoleNone).
		Label("Detail Cast Skeleton").
		Style(
			s.Width(s.Fill),
			s.Gap(16),
			s.Dynamic(func() s.Attr { return s.Padding(0, homePagePadRight(), 0, homePagePadLeft()) }),
		).Children(func() {
		detailShimmerBox("", 6, false, false, colors, s.Width(96), s.Height(20))
		ui.Row().
			Role(ui.RoleNone).
			Style(
				s.Width(s.Fill),
				s.Overflow(s.Clip),
				s.Align(s.Start),
				s.Gap(20),
			).Children(func() {
			for range 6 {
				ui.Column().
					Role(ui.RoleNone).
					Style(s.Width(96), s.NoShrink(true), s.Align(s.Center), s.Gap(10)).
					Children(func() {
						detailShimmerBox("", 44, false, false, colors, s.Width(88), s.Height(88))
						ui.Column().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
							detailShimmerBox("", 4, false, false, colors, s.Width(64), s.Height(13))
							detailShimmerBox("", 4, false, false, colors, s.Width(44), s.Height(11))
						})
					})
			}
		})
	})
}

func renderDetailFooterSkeleton(colors func() studio.Colors) {
	ui.Column().
		Role(ui.RoleNone).
		Label("Detail Footer Skeleton").
		Style(
			s.Width(s.Fill),
			s.Align(s.Start),
			s.Gap(16),
			s.Dynamic(func() s.Attr {
				return s.Padding(4, homePagePadRight(), 0, homePagePadLeft())
			}),
		).Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(s.Fill),
				s.Height(1),
				s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
			)
		ui.Column().
			Role(ui.RoleNone).
			Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).
			Children(func() {
				detailShimmerBox("", 5, false, false, colors, s.Width(72), s.Height(14))
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.Dynamic(func() s.Attr {
							if isBigScreenActive() {
								return s.Of(s.GapX(28), s.GapY(14), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(220))))
							}
							if isCompactLayout() {
								return s.Of(s.GapX(16), s.GapY(10), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(128))))
							}
							return s.Of(s.GapX(24), s.GapY(12), s.Columns(s.RepeatAutoFill(s.Fr(1).Min(180))))
						}),
					).Children(func() {
					for _, valW := range []float32{112, 88, 124, 96} {
						w := valW
						ui.Column().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(5)).Children(func() {
							detailShimmerBox("", 4, false, false, colors, s.Width(44), s.Height(10))
							detailShimmerBox("", 4, false, false, colors, s.Width(w), s.Height(13))
						})
					}
				})
			})
	})
}
