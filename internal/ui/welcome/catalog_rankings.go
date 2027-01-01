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
	rankingPreview    = 5
	rankingGap        = 16
	rankingItemHeight = 62
)

type homeRanking struct {
	row     catalogHomeSection
	key     string
	wall    catalogWall
	page    *catalogPageState
	open    *ui.Signal[bool]
	visible ui.Reader[bool]
	accent  s.Color
}

// Fit as many full charts as possible. When there are more, leave a glimpse of
// the next card instead of squeezing its titles into a narrower column.
func rankingWidth(available float32, count int) float32 {
	if available <= 0 || count < 1 {
		return 340
	}
	columns := min(count, max(1, int((available+rankingGap)/(300+rankingGap))))
	if columns < count {
		available -= min(42, available/10)
	}
	if count == 1 {
		return min(520, available)
	}
	return (available - float32(columns-1)*rankingGap) / float32(columns)
}

func (r *homeRanking) ink(c studio.Colors) s.Color {
	if c.Dark {
		return r.accent.Mix(s.Hex("#ffffff"), 0.27)
	}
	return r.accent.Mix(s.Hex("#000000"), 0.26)
}

func (w *WelcomeWindow) renderHomeRankings(viewCtx context.Context, items []pluginui.ResolvedItem, rows map[string]catalogHomeSection, colors func() studio.Colors) {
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
			wall:   catalogWall{ctx: ctx, pages: []*catalogPageState{p}, rev: ui.NewSignal(uint64(0))},
		}
		r.wall.loadPage(w, p, false)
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
			key: key, label: "Home Rankings " + charts[0].key, usePagePadX: true,
			gap: rankingGap, stepPx: 340, arrowTop: 164,
		}, colors, func() {
			for _, r := range visible {
				w.rankingCard(r, len(visible), colors)
			}
		})
	})
}

func (w *WelcomeWindow) rankingCard(r *homeRanking, count int, colors func() studio.Colors) {
	ui.Column().Label("Home Ranking "+r.key).Style(
		s.NoShrink(true), s.Radius(18), s.Padding(8), s.MinHeight(16+48+rankingItemHeight*rankingPreview),
		s.Dynamic(func() s.Attr {
			c := colors()
			width := rankingWidth(viewportWidth()-currentRailWidth()-currentPagePadX()*2, count)
			return s.Of(s.Width(width), ui.GradientFill(ui.LinearGradient{Angle: 165, Stops: []ui.GradientStop{
				{Color: c.CardBg.Mix(r.accent, 0.16), At: 0},
				{Color: c.CardBg, At: 0.47},
			}}))
		}),
	).Children(func() {
		ui.ButtonBase().Label(i18n.T("welcome.action.viewAll")+" "+r.row.title).
			OnClick(func() {
				r.open.Set(true)
				if len(r.wall.items) <= rankingPreview && r.page.err == nil && !r.page.done {
					r.wall.loadPage(w, r.page, false)
				}
			}).Style(s.Width(s.Fill), s.Height(48), s.Padding(0, 12), s.Radius(10), s.Align(s.Center), s.Gap(10),
			s.Cursor(s.CursorPointer), ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
		).Children(func() {
			ui.Row().Style(s.Gap(3), s.Align(s.End), s.NoShrink(true)).Children(func() {
				for _, h := range []float32{9, 15, 20} {
					ui.Box().Style(s.Width(4), s.Height(h), s.Radius(2), s.Dynamic(func() s.Attr { return s.Background(r.ink(colors())) }))
				}
			})
			ui.Text(r.row.title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(18), s.FontWeight(s.Bold),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
			welcomeLineIcon("chevron-right", 16, 2, studio.SubtleIconColor)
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
					ui.Text(welcomeText("Could not load this chart", "榜单加载失败")).Style(s.FontSize(13), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
					w.rankingMore(r, colors)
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
				w.rankingItem(r, card, i+1, colors)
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

func (w *WelcomeWindow) rankingItem(r *homeRanking, card MediaCard, rank int, colors func() studio.Colors) {
	bmp, _ := w.loadCardArtwork(r.wall.ctx, card.PosterKey)
	ui.ButtonBase().Label(card.Title).Tooltip(card.Title).OnClick(func() {
		r.open.Set(false)
		w.openHomeCard(card, "")
	}).Style(s.Width(s.Fill), s.Height(rankingItemHeight), s.NoShrink(true), s.Align(s.Center), s.Radius(10), s.Padding(0, 12, 0, 6), s.Gap(10),
		s.Cursor(s.CursorPointer), ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
	).Children(func() {
		ui.Text(strconv.Itoa(rank)).Style(s.Width(26), s.NoShrink(true), s.TextAlign(s.Center), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if rank <= 3 {
					return s.Of(s.TextColor(r.ink(colors())), s.FontSize(20))
				}
				return s.Of(s.TextColor(colors().TextMuted), s.FontSize(16))
			}))
		ui.Box().Style(s.Width(35), s.Height(50), s.NoShrink(true), s.Radius(6), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr { return s.Background(colors().TileSurface) }),
		).Children(func() {
			ui.Show(func() bool { return bmp.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return bmp.Get() }).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				welcomeLineIcon("film", 16, 1.6, studio.SubtleIconColor)
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(card.Title).Role(ui.RoleNone).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true), s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
			if subtitle := rankingSubtitle(card); subtitle != "" {
				ui.Text(subtitle).Style(s.SingleLine(true), s.Ellipsis("…"), s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
			}
		})
		if card.Rating > 0 {
			ui.Text(fmt.Sprintf("★ %.1f", card.Rating)).Style(s.NoShrink(true), s.FontFeatures("tnum"), s.SingleLine(true), s.FontSize(12), s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().Warning) }))
		}
	})
}

func (w *WelcomeWindow) rankingMore(r *homeRanking, colors func() studio.Colors) {
	text := welcomeText("Load more", "加载更多")
	if r.page.err != nil {
		text = welcomeText("Retry", "重试")
	}
	ui.ButtonBase().Label(text + " " + r.row.title).OnClick(func() {
		r.wall.loadPage(w, r.page, r.page.err != nil)
		r.wall.rev.Set(r.wall.rev.Peek() + 1)
	}).Style(studio.SecondaryBtnStyle(colors)).Children(func() { ui.Text(text) })
}

func (w *WelcomeWindow) rankingDialog(r *homeRanking, colors func() studio.Colors) {
	studio.ModalDialog(r.open, colors, studio.DialogOptions{
		Label: "Home Chart " + r.key, Title: r.row.title, ShowClose: true, CloseLabel: welcomeText("Close", "关闭"),
		Width: 480, MaxHeight: 710, ScrollBody: true, BodyGap: 2, BodyLabel: "Chart Entries " + r.key,
		Body: func() {
			// Pages are append-only. Keep previously mounted thumbnails and focus.
			ui.For(func() []int {
				r.wall.rev.Get()
				indices := make([]int, len(r.wall.items))
				for i := range indices {
					indices[i] = i
				}
				return indices
			}, func(i int) int { return i }, func(i int) {
				w.rankingItem(r, r.wall.items[i], i+1, colors)
			})
			ui.Dynamic(func() {
				r.wall.rev.Get()
				if r.page.done && len(r.wall.items) == 0 {
					ui.Text(welcomeText("No entries yet", "暂无上榜作品"))
					return
				}
				if r.page.busy || !r.page.done {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8)).Children(func() {
						if r.page.busy {
							ui.Spinner().Label(i18n.T("player.loading")).Style(s.Width(20), s.Height(20))
							return
						}
						w.rankingMore(r, colors)
					})
				}
			})
		},
	})
}
