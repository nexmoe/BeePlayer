package welcome

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	rankingPreview         = 5
	rankingPageSize        = 20
	rankingGap             = 16
	rankingItemHeight      = 62
	rankingItemBigHeight   = 84
	rankingListRowGap      = 2
	rankingNearEnd         = 4
	rankingDialogMaxHeight = 710
)

type homeRanking struct {
	row         catalogHomeSection
	key         string
	wall        catalogWall
	page        *catalogPageState
	open        *ui.Signal[bool]
	visible     ui.Reader[bool]
	accent      s.Color
	panel       ui.Element
	restoreRank int
}

// Detail unmounts Home. Keep only the data needed to return to the
// selected entry, without holding the old dialog or its canceled requests.
type rankingReturn struct {
	key   string
	rank  int
	page  catalogPageState
	items []MediaCard
}

// Fit as many full charts as possible. When there are more, leave a glimpse of
// the next card instead of squeezing its titles into a narrower column.
func rankingWidth(available float32, count int) float32 {
	if available <= 0 || count < 1 {
		if isBigScreenActive() {
			return 460
		}
		return 340
	}
	minCol := float32(300)
	maxSingle := float32(520)
	gap := float32(rankingGap)
	if isBigScreenActive() {
		tk := currentLayoutTokens()
		minCol = 420
		maxSingle = 680
		gap = tk.Space.CardGap
	}
	columns := min(count, max(1, int((available+gap)/(minCol+gap))))
	if columns < count {
		available -= min(42, available/10)
	}
	if count == 1 {
		return min(maxSingle, available)
	}
	return (available - float32(columns-1)*gap) / float32(columns)
}

func (r *homeRanking) ink(c studio.Colors) s.Color {
	if c.Dark {
		return r.accent.Mix(s.Hex("#ffffff"), 0.27)
	}
	return r.accent.Mix(s.Hex("#000000"), 0.26)
}

func (w *WelcomeWindow) renderHomeRankings(viewCtx context.Context, items []pluginui.ResolvedItem, rows map[string]catalogHomeSection, requests chan struct{}, saved *rankingReturn, colors func() studio.Colors) {
	ctx, cancel := context.WithCancel(viewCtx)
	ui.OnCleanup(cancel)
	charts := make([]*homeRanking, 0, len(items))
	palette := [...]s.Color{studio.AccentOrange, studio.AccentBlue, studio.AccentViolet, studio.AccentGreen, studio.AccentPink}
	for i, item := range items {
		row := rows[item.AnchorID]
		p := &catalogPageState{
			target: catalogTarget{Source: row.source, Revision: row.revision,
				Request: vfs.CatalogQueryRequest{Category: row.category, Limit: rankingPreview}},
			seen: map[string]bool{}, ids: map[string]bool{},
		}
		r := &homeRanking{
			row: row, key: item.AnchorID, page: p, open: ui.NewSignal(false),
			accent: palette[i%len(palette)],
			wall: catalogWall{
				ctx: ctx, requests: requests, pages: []*catalogPageState{p}, rev: ui.NewSignal(uint64(0)),
				onPageLoaded: func(loaded []MediaCard) {
					if len(loaded) > rankingPreview {
						loaded = loaded[:rankingPreview]
					}
					w.recordSpotlightCatalogCards("ranking:"+item.AnchorID, row.source, row.revision, 2, loaded)
				},
			},
		}
		if saved != nil && w.isBigScreenPeek() && saved.key == r.key && saved.page.target.Revision == row.revision && saved.page.target.Request.Category == row.category {
			*p = saved.page
			p.busy = false
			r.wall.items = saved.items
			r.restoreRank = saved.rank
		} else {
			r.wall.loadPage(w, p, false)
		}
		r.visible = ui.NewMemo(func() bool {
			r.wall.rev.Get()
			return p.busy || p.err != nil || len(r.wall.items) != 0
		})
		charts = append(charts, r)
		w.rankingDialog(r, colors)
	}
	ui.Dynamic(func() {
		var visible []*homeRanking
		for _, r := range charts {
			if r.visible.Get() {
				visible = append(visible, r)
			}
		}
		if len(visible) == 0 {
			return
		}
		key := "rankings:" + charts[0].key
		w.renderHorizontalShelf(horizontalShelfOpts{
			key: key, label: "Home Rankings " + charts[0].key, usePagePadX: true, bleedUnderRail: true,
			gap: rankingGap, stepPx: 340, arrowTop: 164,
		}, w.scrollFor(NavHome), colors, func() {
			for _, r := range visible {
				w.rankingCard(r, len(visible), colors)
			}
		})
	})
}

// Each open chart owns its virtual row bindings. The preview remains
// mounted underneath it, including when a desktop dialog is open.
type rankingDialogFocus struct {
	bind    func(string, ui.Element, func())
	lastRow ui.Element
}

func (r *homeRanking) focusKey(rank int) string {
	return "ranking:" + r.key + ":" + strconv.Itoa(rank)
}

// Rank zero opens the chart. Its preview and dialog can be mounted at the
// same time, so only preview rows belong to the Home focus scope.
func (w *WelcomeWindow) rankingButton(r *homeRanking, rank int, label string, activate func(), dialog *rankingDialogFocus) ui.Element {
	key := r.focusKey(rank)
	btn := ui.ButtonBase().FocusRing(false).Label(label).OnClick(activate)
	if dialog == nil {
		if rank > 0 {
			w.bindAgentCard(btn, label)
		}
		w.registerTVTarget(gamepadTarget{Element: btn, scope: homeTVScope, key: key, chart: r.panel, activate: activate})
		if rank == 0 && r.restoreRank > 0 {
			// Mount the chart after its trigger, so dismissing it restores the trigger.
			w.poster.post(func() {
				if btn.Valid() && w.tvScope() == homeTVScope && w.isBigScreenPeek() {
					btn.Focus(ui.FocusOptions{FocusVisible: true})
					r.open.Set(true)
				}
			})
		}
	} else if dialog.bind != nil {
		dialog.bind(key, btn, activate)
	}
	btn.OnFocus(func(in bool) {
		if in && w.isBigScreenPeek() {
			if dialog != nil {
				dialog.lastRow = btn
				if rank+rankingNearEnd >= len(r.wall.items) {
					// Revealing focused virtual rows can bypass the wheel's EndReached event.
					r.loadMore(w)
				}
			} else if rank > 0 {
				w.rememberFocus(homeTVScope, key)
			}
			w.scrollFocusedIntoView(btn)
		}
	})
	return btn
}

func (w *WelcomeWindow) rankingCard(r *homeRanking, count int, colors func() studio.Colors) {
	r.panel = ui.Column().Label("Home Ranking " + r.key)
	r.panel.Style(
		s.NoShrink(true), s.Radius(18), s.Padding(8),
		s.Dynamic(func() s.Attr {
			c := colors()
			tk := w.layoutTokens()
			width := rankingWidth(safeViewportWidth()-currentRailWidth()-currentPagePadX()*2, count)
			minH := float32(16 + 48 + rankingItemHeight*rankingPreview)
			if tk.BigScreen {
				minH = 24 + 62 + 86*rankingPreview
			}
			return s.Of(s.Width(width), s.MinHeight(minH), ui.GradientFill(ui.LinearGradient{Angle: 165, Stops: []ui.GradientStop{
				{Color: c.CardBg.Mix(r.accent, 0.16), At: 0},
				{Color: c.CardBg, At: 0.47},
			}}))
		}),
	).Children(func() {
		w.rankingButton(r, 0, i18n.T("welcome.action.viewAll")+" "+r.row.title, func() {
			r.open.Set(true)
		}, nil).Style(s.Width(s.Fill), s.Padding(0, 14), s.Radius(12), s.Align(s.Center), s.Gap(12),
			s.Cursor(s.CursorPointer), ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				tk := w.layoutTokens()
				h := float32(48)
				if tk.BigScreen {
					h = tk.Chrome.RowMinHeight
				}
				return s.Of(s.Height(h), s.Hover(s.Background(sc.HoverBg)), bigScreenFocusPillAttr(sc, tk))
			}),
		).Children(func() {
			ui.Row().Style(s.Gap(3), s.Align(s.End), s.NoShrink(true)).Children(func() {
				for _, h := range []float32{9, 15, 20} {
					ui.Box().Style(s.Width(4), s.Height(h), s.Radius(2), s.Dynamic(func() s.Attr { return s.Background(r.ink(colors())) }))
				}
			})
			ui.Text(r.row.title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Bold),
				s.Dynamic(func() s.Attr {
					fs := float32(18)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.SectionTitle
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
				}))
			welcomeLineIcon("chevron-right", 18, 2, studio.SubtleIconColor)
		})
		// The preview stays mounted when the full chart fetches more pages.
		ready := ui.NewMemo(func() int {
			r.wall.rev.Get()
			if len(r.wall.items) > 0 {
				return min(len(r.wall.items), rankingPreview)
			}
			if r.page.err != nil {
				return -1
			}
			return 0
		})
		ui.Dynamic(func() {
			n := ready.Get()
			if n < 0 {
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Gap(14), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					ui.Text(i18n.T("welcome.home.chartError")).Style(s.Dynamic(func() s.Attr {
						fs := float32(13)
						if tk := w.layoutTokens(); tk.BigScreen {
							fs = tk.Type.Body
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
					}))
					w.rankingRetry(r, colors, nil)
				})
				return
			}
			if n == 0 {
				for range rankingPreview {
					ui.Box().Style(s.Height(rankingItemHeight-10), s.Margin(5, 8), s.Radius(9), s.Dynamic(func() s.Attr { return s.Background(colors().HoverBg) }))
				}
				return
			}
			for i, card := range r.wall.items[:n] {
				w.rankingItem(r, card, i+1, colors, nil)
			}
		})
	})
}

// Catalog subtitles may include the full cast. Keep the chart's second line
// compact when the provider supplies structured metadata.
func rankingSubtitle(card MediaCard) string {
	var parts []string
	if card.Year > 0 {
		parts = append(parts, strconv.Itoa(card.Year))
	}
	if len(card.Countries) > 0 {
		parts = append(parts, card.Countries[0])
	}
	if len(card.Genres) > 0 {
		parts = append(parts, strings.Join(card.Genres[:min(2, len(card.Genres))], " / "))
	}
	if len(parts) == 0 {
		return strings.TrimSpace(card.Subtitle)
	}
	return strings.Join(parts, " · ")
}

func (w *WelcomeWindow) rankingItem(r *homeRanking, card MediaCard, rank int, colors func() studio.Colors, dialog *rankingDialogFocus) {
	bmp := w.loadCardArtwork(r.wall.ctx, card.PosterKey)
	w.rankingButton(r, rank, card.Title, func() {
		if dialog != nil && w.isBigScreenPeek() {
			w.tvChartReturn = &rankingReturn{key: r.key, rank: rank, page: *r.page, items: r.wall.items}
			w.rememberFocus(homeTVScope, r.focusKey(0))
		}
		r.open.Set(false)
		w.openHomeCard(card, "")
	}, dialog).Tooltip(card.Title).Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Radius(12), s.Padding(0, 14, 0, 8), s.Gap(12),
		s.Cursor(s.CursorPointer), ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			tk := w.layoutTokens()
			h := float32(rankingItemHeight)
			if tk.BigScreen {
				h = rankingItemBigHeight
			}
			// A virtual row sits against the viewport edge. A lift would clip
			// its top on the first row, so draw the focus outline in place.
			focus := studio.BigScreenFocusCardAttr(sc, tk)
			if tk.BigScreen && dialog != nil {
				focus = s.Of(s.BorderWidth(2), s.BorderColor(s.Transparent),
					s.Focused(s.Background(sc.Brand.Alpha(.22)), s.BorderColor(sc.TextPrimary)))
			}
			return s.Of(s.Height(h), s.Hover(s.Background(sc.HoverBg)), focus)
		}),
	).Children(func() {
		ui.Text(strconv.Itoa(rank)).Style(s.NoShrink(true), s.TextAlign(s.Center), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				wPx := float32(26)
				fsTop, fsRest := float32(20), float32(16)
				if tk.BigScreen {
					wPx, fsTop, fsRest = 36, tk.Type.SectionTitle, tk.Type.CardTitle
				}
				if rank <= 3 {
					return s.Of(s.Width(wPx), s.TextColor(r.ink(colors())), s.FontSize(fsTop))
				}
				return s.Of(s.Width(wPx), s.TextColor(colors().TextMuted), s.FontSize(fsRest))
			}))
		ui.Box().Style(s.NoShrink(true), s.Radius(8), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				wPx, hPx := float32(35), float32(50)
				if w.isBigScreen() {
					wPx, hPx = 48, 68
				}
				return s.Of(s.Width(wPx), s.Height(hPx), s.Background(colors().TileSurface))
			}),
		).Children(func() {
			ui.Show(func() bool { return bmp.Get().Ready() }, func() {
				ui.Image(func() ui.ImageSource { return bmp.Get().bmp }).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				ui.Show(func() bool { return bmp.Get().Loading() }, func() {
					artworkSpinner(16)
				}, func() {
					welcomeLineIcon("film", 18, 1.6, studio.SubtleIconColor)
				})
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(card.Title).Role(ui.RoleNone).Style(s.FontWeight(s.Semibold), s.SingleLine(true), s.Ellipsis("…"),
				s.Dynamic(func() s.Attr {
					fs := float32(14)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.CardTitle
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
				}))
			if subtitle := rankingSubtitle(card); subtitle != "" {
				ui.Text(subtitle).Style(s.SingleLine(true), s.Ellipsis("…"),
					s.Dynamic(func() s.Attr {
						fs := float32(12)
						if tk := w.layoutTokens(); tk.BigScreen {
							fs = tk.Type.Meta
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
					}))
			}
		})
		if card.Rating > 0 {
			ui.Text(fmt.Sprintf("★ %.1f", card.Rating)).Style(s.NoShrink(true), s.FontFeatures("tnum"), s.SingleLine(true), s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr {
					fs := float32(12)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.Meta
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().Warning))
				}))
		}
	})
}

func (r *homeRanking) loadMore(w *WelcomeWindow) {
	if r.page.err != nil || r.page.busy || r.page.done || r.page.empty >= 2 {
		return
	}
	if r.page.target.Request.Limit < rankingPageSize {
		r.page.target.Request.Limit = rankingPageSize
	}
	r.wall.loadPage(w, r.page, false)
	r.wall.rev.Set(r.wall.rev.Peek() + 1)
}

func (w *WelcomeWindow) rankingRowHeight() float32 {
	if w.isBigScreen() {
		return rankingItemBigHeight + rankingListRowGap
	}
	return rankingItemHeight + rankingListRowGap
}

func (w *WelcomeWindow) rankingRowHeightPeek() float32 {
	if w.isBigScreenPeek() {
		return rankingItemBigHeight + rankingListRowGap
	}
	return rankingItemHeight + rankingListRowGap
}

func (w *WelcomeWindow) rankingMinFillCount() int {
	rowH := w.rankingRowHeightPeek()
	maxBodyH := studio.ClampedDialogMaxHeight(rankingDialogMaxHeight) - 88
	if maxBodyH < rowH*2 {
		maxBodyH = rowH * 2
	}
	return int(maxBodyH/rowH) + 2
}

func (w *WelcomeWindow) rankingRetry(r *homeRanking, colors func() studio.Colors, dialog *rankingDialogFocus) {
	text := i18n.T("common.retry")
	scope := homeTVScope
	if dialog != nil {
		scope = popupScope
	}
	retry := func() {
		// A retry replaces the footer with a spinner. Keep the chart open
		// and move focus off the disappearing button before starting it.
		if w.isBigScreenPeek() {
			if dialog != nil && dialog.lastRow.Valid() {
				dialog.lastRow.Focus(ui.FocusOptions{FocusVisible: true})
			} else if dialog == nil {
				w.rememberFocus(homeTVScope, r.focusKey(1))
			}
		}
		r.wall.loadPage(w, r.page, true)
		r.wall.rev.Set(r.wall.rev.Peek() + 1)
	}
	btn := ui.ButtonBase().FocusRing(false).Label(text + " " + r.row.title).OnClick(retry)
	w.registerTVTarget(gamepadTarget{Element: btn, scope: scope, key: r.focusKey(-1), chart: r.panel, activate: retry})
	if dialog != nil && w.isBigScreenPeek() {
		btn.OnKey(w.tvKey)
		if len(r.wall.items) == 0 {
			btn.AutoFocus(ui.FocusOptions{FocusVisible: true})
		} else if dialog.lastRow.Valid() && dialog.lastRow.Focused() {
			// The error footer is taller than the loading indicator.
			row := dialog.lastRow
			w.poster.post(func() {
				if row.Valid() && row.Focused() {
					w.scrollFocusedIntoView(row)
				}
			})
		}
	}
	btn.Style(studio.SecondaryBtnStyle(colors), s.Dynamic(func() s.Attr { return studio.BigScreenFocusPillAttr(colors(), w.layoutTokens()) })).Children(func() { ui.Text(text) })
}

type rankingListEntry struct {
	card MediaCard
	rank int
}

func (w *WelcomeWindow) rankingDialog(r *homeRanking, colors func() studio.Colors) {
	studio.ModalDialog(r.open, colors, studio.DialogOptions{
		Label: "Home Chart " + r.key, Title: r.row.title, ShowClose: true, CloseLabel: i18n.T("common.close"),
		Width: 480, MaxHeight: rankingDialogMaxHeight, FlexBody: true, BodyGap: 6, BodyLabel: "Chart Entries " + r.key,
		Body: func() {
			initial := ""
			if r.restoreRank > 0 {
				initial = r.focusKey(r.restoreRank)
			}
			dialog := &rankingDialogFocus{bind: w.bindTVMenuAt(r.open, initial)}
			// Automatically fill the initial viewport so virtual scrolling can always
			// scroll and trigger EndReached on subsequent pages.
			ui.Watch(func() uint64 {
				if !r.open.Get() {
					return 0
				}
				return r.wall.rev.Get() + 1
			}, func(next, _ uint64) {
				if next == 0 {
					return
				}
				if len(r.wall.items) < w.rankingMinFillCount() {
					r.loadMore(w)
				}
			})

			hasEntries := ui.NewMemo(func() bool {
				r.wall.rev.Get()
				return len(r.wall.items) > 0
			})

			ui.Show(hasEntries.Get, func() {
				list := ui.List(func() []rankingListEntry {
					r.wall.rev.Get()
					out := make([]rankingListEntry, len(r.wall.items))
					for i, card := range r.wall.items {
						out[i] = rankingListEntry{card: card, rank: i + 1}
					}
					return out
				}, func(e rankingListEntry) string {
					return e.card.ID
				}, func(e rankingListEntry, _ ui.ListRow) {
					w.rankingItem(r, e.card, e.rank, colors, dialog)
				}).
					RowHeight(w.rankingRowHeightPeek()).
					RowStyle(s.Padding(0, 0, rankingListRowGap, 0)).
					Overscan(4).
					NearEnd(rankingNearEnd).
					EndReached(func(int) {
						r.loadMore(w)
					}).
					RowLabel(func(e rankingListEntry) string { return e.card.Title }).
					Label("Chart Virtual List " + r.key)
				list.Style(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0))
				if r.restoreRank > 0 {
					list.ScrollTo(r.restoreRank-1, s.Center)
					r.restoreRank = 0
				}
				ui.Watch(w.rankingRowHeight, func(h, _ float32) {
					list.RowHeight(h)
				})
			})

			ui.Dynamic(func() {
				r.wall.rev.Get()
				if r.page.done && len(r.wall.items) == 0 {
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Justify(s.Center), s.Padding(16)).Children(func() {
						ui.Text(i18n.T("welcome.home.chartEmpty")).Style(
							s.FontSize(13),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
					return
				}
				if r.page.busy || r.page.err != nil {
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center), s.Gap(10), s.Padding(8)).Children(func() {
						if r.page.busy {
							ui.Spinner().Label(i18n.T("player.loading")).Style(s.Width(20), s.Height(20))
							return
						}
						ui.Text(i18n.T("welcome.home.moreError")).Style(
							s.FontSize(13),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
						w.rankingRetry(r, colors, dialog)
					})
				}
			})
		},
	})
}
