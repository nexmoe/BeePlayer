package welcome

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type reviewProvider interface {
	ReviewLanguage() string
	DetailReviews(context.Context, MediaKind, string, string, string, bool) ([]model.MediaReview, error)
	OrderReviews(string, []model.MediaReview)
}

type reviewQuery struct {
	kind                 MediaKind
	douban, tmdb, locale string
}

type reviewPage struct {
	items  []model.MediaReview
	failed bool
}

// Keep a request through progress and artwork refreshes. A change of work,
// season-specific IDs or language discards all results from the old request.
type detailReviews struct {
	query             reviewQuery
	cancel            context.CancelFunc
	short, long, tmdb *ui.Signal[*reviewPage]
}

func (r *detailReviews) stop() {
	if r.cancel != nil {
		r.cancel()
	}
}

func (r *detailReviews) render(w *WelcomeWindow, ctx context.Context, det *MediaDetail, colors func() studio.Colors) {
	lib, ok := w.deps.Library.(reviewProvider)
	if !ok || det.Live || det.ReviewsDisabled || det.Kind != MediaMovie && det.Kind != MediaSeries {
		return
	}
	ids := effectiveExternalIDs(det)
	q := reviewQuery{det.Kind, numericExternalID(ids["douban"]), numericExternalID(ids["tmdb"]), lib.ReviewLanguage()}
	load := func() {
		r.stop()
		parent, cancel := context.WithCancel(ctx)
		r.cancel, r.query = cancel, q
		fetch := func(source, id string, short bool, result *ui.Signal[*reviewPage]) {
			if id == "" {
				return
			}
			if page := result.Peek(); page != nil {
				if !page.failed {
					return
				}
				result.Set(nil)
			}
			go func() {
				request, done := context.WithTimeout(parent, 12*time.Second)
				defer done()
				items, err := lib.DetailReviews(request, q.kind, source, id, q.locale, short)
				w.poster.postIfBound(func() {
					if parent.Err() == nil {
						result.Set(&reviewPage{items: items, failed: err != nil})
					}
				})
			}()
		}
		fetch("douban", q.douban, true, r.short)
		fetch("douban", q.douban, false, r.long)
		fetch("tmdb", q.tmdb, false, r.tmdb)
	}
	if r.query != q {
		r.short, r.long, r.tmdb = ui.NewSignal[*reviewPage](nil), ui.NewSignal[*reviewPage](nil), ui.NewSignal[*reviewPage](nil)
		load()
	}
	if q.douban == "" && q.tmdb == "" {
		return
	}
	shelf := func(section string, pages ...*ui.Signal[*reviewPage]) {
		ui.Dynamic(func() {
			var items []model.MediaReview
			for _, page := range pages {
				if p := page.Get(); p != nil {
					items = append(items, p.items...)
				}
			}
			if len(items) > 0 {
				lib.OrderReviews(q.locale, items)
				w.renderReviewShelf(det.ID, section, items, colors)
			}
		})
	}
	shelf("shortReviews", r.short)
	shelf("reviews", r.long, r.tmdb)
	ui.Show(func() bool {
		for _, page := range []*ui.Signal[*reviewPage]{r.short, r.long, r.tmdb} {
			if p := page.Get(); p != nil && p.failed {
				return true
			}
		}
		return false
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Dynamic(func() s.Attr {
			return s.Padding(0, homePagePadRight(), 0, homePagePadLeft())
		})).Children(func() {
			ui.Text(i18n.T("welcome.detail.reviewFailed")).Style(s.MinWidth(0), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
			w.tvButton("retry-reviews", load).Label(i18n.T("common.retry")).Style(s.NoShrink(true), s.MinHeight(44), s.Padding(0, 8), s.Cursor(s.CursorPointer)).Children(func() {
				ui.Text(i18n.T("common.retry")).Style(s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }))
			})
		})
	})
}

func reviewScore(item model.MediaReview) string {
	if item.Rating <= 0 {
		return ""
	}
	return fmt.Sprintf("★ %g/%g", item.Rating, item.Scale)
}

func (w *WelcomeWindow) renderReviewShelf(id, section string, items []model.MediaReview, colors func() studio.Colors) {
	title := i18n.T("welcome.detail." + section)
	key := "detail:" + section + ":" + id
	ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		return s.Of(s.Gap(w.layoutTokens().Space.ShelfHeaderGap), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
	})).Children(func() {
		w.sectionHeader(title, len(items), "", nil, colors)
		w.renderHorizontalShelf(horizontalShelfOpts{key: key, label: "Detail " + section + " Row", gap: 14, stepPx: 360, arrowTop: 64, bleedUnderRail: true}, w.scrollFor("detail"), colors, func() {
			for i, item := range items {
				head := firstNonEmptyStr(item.Title, item.Author, title)
				meta := ratingPlatformName(item.Source)
				if item.Title != "" && item.Author != "" {
					meta += " · " + item.Author
				}
				if item.Date != "" {
					meta += " · " + item.Date
				}
				body := strings.Join(strings.Fields(item.Body), " ")
				if item.Spoiler {
					body = i18n.T("welcome.detail.reviewSpoiler")
				}
				openReview := func() {
					w.selectedReview = item
					w.scrollFor("review-reader").ScrollTo(0, 0)
					w.reviewOpen.Set(true)
				}
				card := ui.ButtonBase().FocusRing(false).Label(head).OnClick(openReview)
				w.registerFocusElement(w.currentFocusScope(), fmt.Sprintf("%s:%d", section, i), card, false, openReview)
				card.Style(
					s.NoShrink(true), s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start),
					s.Padding(16), s.Radius(14), s.Gap(8), s.Cursor(s.CursorPointer),
					ui.Animate(detailCardTransition), s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						width, h := shelfCardWidth(346, 230, 22), float32(162)
						if tk.BigScreen {
							width, h = max(width, tk.Type.Body*19), tk.Type.Body*7+52
						}
						return s.Of(s.Width(width), s.Height(h), s.Background(sc.TileSurface),
							s.Hover(s.Background(sc.HoverBg), s.Y(-2)),
							s.FocusVisible(s.Background(sc.PressedBg), s.Y(-2)))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
						ui.Text(head).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(max(15, w.layoutTokens().Type.CardTitle)), s.TextColor(colors().TextPrimary))
						}))
						if score := reviewScore(item); score != "" {
							ui.Text(score).Style(s.NoShrink(true), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
								return s.Of(s.FontSize(max(13, w.layoutTokens().Type.Meta)), s.TextColor(detailFavoriteStarColor(colors().Dark)))
							}))
						}
					})
					ui.Text(body).Style(s.Width(s.Fill), s.TextAlign(s.Start), s.MaxLines(3), s.Ellipsis("…"), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(max(14, w.layoutTokens().Type.Body)), s.TextColor(colors().TextSecondary))
					}))
					ui.Box().Style(s.Grow(1))
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(meta).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(max(12, w.layoutTokens().Type.Meta)), s.TextColor(colors().TextMuted))
						}))
						welcomeLineIcon("chevron-right", 14, 1.8, studio.SubtleIconColor)
					})
				})
			}
		})
	})
}

func (w *WelcomeWindow) renderReviewReader(colors func() studio.Colors) {
	studio.ModalDialog(w.reviewOpen, colors, studio.DialogOptions{
		Label: "Detail Review Reader", Width: 620, MaxHeight: 660, ScrollBody: true, ScrollState: w.scrollFor("review-reader"), ShowClose: true, CloseLabel: i18n.T("common.close"),
		TitleFn: func() string {
			return firstNonEmptyStr(w.selectedReview.Title, w.selectedReview.Author, ratingPlatformName(w.selectedReview.Source))
		},
		SubtitleFn: func() string {
			item := w.selectedReview
			fields := []string{ratingPlatformName(item.Source)}
			if item.Title != "" && item.Author != "" {
				fields = append(fields, item.Author)
			}
			if item.Date != "" {
				fields = append(fields, item.Date)
			}
			if score := reviewScore(item); score != "" {
				fields = append(fields, score)
			}
			return strings.Join(fields, " · ")
		},
		Body: func() {
			item := w.selectedReview
			ui.Text(item.Body).Style(s.Width(s.Fill), s.LineHeight(1.55), s.Dynamic(func() s.Attr {
				return s.Of(s.FontSize(max(15, w.layoutTokens().Type.Body)), s.TextColor(colors().TextPrimary))
			}))
			if open := w.deps.Actions.OpenExternalURL; item.URL != "" && open != nil {
				studio.Button(i18n.T("welcome.detail.readOriginal"), studio.ButtonPrimary, colors, func() { open(item.URL) })
			}
		},
	})
}
