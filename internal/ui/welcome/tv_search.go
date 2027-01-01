package welcome

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var tvSearchNavigation = map[ui.Key]gamepad.Action{
	ui.KeyUp: gamepad.ActionUp, ui.KeyDown: gamepad.ActionDown,
	ui.KeyLeft: gamepad.ActionLeft, ui.KeyRight: gamepad.ActionRight,
	ui.KeyEnter: gamepad.ActionConfirm, ui.KeyEscape: gamepad.ActionBack,
}

func tvSearchPlaceholder(scope string) string {
	switch scope {
	case homeTVScope, "nav:" + NavAllMedia:
		return i18n.T("tv.search.mediaPlaceholder")
	case sourcesTVScope:
		return i18n.T("tv.search.sourcesPlaceholder")
	case "nav:" + NavSettings:
		return i18n.T("settings.searchPlaceholder")
	default:
		return i18n.T("tv.search.episodePlaceholder")
	}
}

// A result carries its own activation. Previewing a different query must not
// change the route, the current filter or the search field behind the overlay.
type tvSearchHit struct {
	id, label, title, subtitle string
	media                      *MediaCard
	open                       func()
}

type tvSearchBatch struct {
	query   string
	hits    []tvSearchHit
	loading bool
}

type tvSearchLocation struct {
	query, id string
	key       tvKeyPosition
	mode      tvKeyMode
	offset    float32
}

// The editor remains the real text client while either column is selected.
// Only the list is rebuilt when a local or asynchronous result set changes.
type tvSearchPane struct {
	edit       *tvKeyboardEdit
	editor     *ui.TextInputElement
	draft      *ui.Signal[string]
	position   *ui.Signal[tvKeyPosition]
	mode       *ui.Signal[tvKeyMode]
	active     *ui.Signal[string]
	hasHits    *ui.Signal[bool]
	completion *ui.Signal[string]
	scroll     *ui.ScrollState
	batch      *tvSearchBatch
	last       string
	column     int
	restore    *tvSearchLocation
}

// Offer one exact title for a partial or romanized query. Keep this below
// the keys so async updates never move a key while the viewer is typing.
func (p *tvSearchPane) updateCompletion(batch *tvSearchBatch) {
	var title string
	if batch.query != "" && p.columns() > 1 {
		for _, hit := range batch.hits {
			if strings.HasPrefix(hit.id, "media:") {
				if !strings.EqualFold(hit.title, batch.query) {
					title = hit.title
				}
				break
			}
		}
	}
	if pos := p.position.Peek(); pos.row == tvCompletionRow && title == "" {
		pos.row = len(tvSearchKeys.letters)
		p.position.Set(pos)
	}
	p.completion.Set(title)
}

func (p *tvSearchPane) columns() int {
	if p.edit.scope == homeTVScope || p.edit.scope == "nav:"+NavAllMedia {
		return 4
	}
	return 1
}

func (p *tvSearchPane) selected() bool { return p != nil && p.active.Get() != "" }

func (p *tvSearchPane) leave() bool {
	if p == nil || p.active.Peek() == "" {
		return false
	}
	p.active.Set("")
	return true
}

func (p *tvSearchPane) index(id string) int {
	if p.batch != nil && id != "" {
		for i, h := range p.batch.hits {
			if h.id == id {
				return i
			}
		}
	}
	return -1
}

func (p *tvSearchPane) enter() bool {
	if p == nil || p.batch == nil || len(p.batch.hits) == 0 {
		return false
	}
	i := max(0, p.index(p.last))
	p.column = i % p.columns()
	p.restore = nil
	p.last = p.batch.hits[i].id
	p.active.Set(p.last)
	return true
}

func (w *WelcomeWindow) openTVSearchHit(p *tvSearchPane, h tvSearchHit) {
	if w.tvKeyboard.Peek() != p.edit || h.open == nil {
		return
	}
	// Save only the search location. No live controls, result callbacks or
	// pending provider requests should survive the transition to detail.
	scope := p.edit.scope
	at := &tvSearchLocation{query: p.draft.Peek(), id: h.id, key: p.position.Peek(), mode: p.mode.Peek(), offset: ui.Untrack(p.scroll.Y)}
	w.tvKeyboard.Set(nil)
	h.open()
	if (scope == homeTVScope || scope == "nav:"+NavAllMedia) && w.detailID.Peek() != "" && "nav:"+w.CurrentNav() == scope {
		w.tvSearchReturn = at
	}
}

func (w *WelcomeWindow) tvSearchAction(p *tvSearchPane, ev gamepad.Event) gamepad.Action {
	i := p.index(p.active.Peek())
	if i < 0 {
		return 0
	}
	columns, count := p.columns(), len(p.batch.hits)
	switch ev.Action {
	case gamepad.ActionBack, gamepad.ActionPrevTab:
		p.leave()
	case gamepad.ActionLeft, gamepad.ActionRight:
		if ev.Action == gamepad.ActionLeft {
			if i%columns == 0 {
				if ev.Repeat {
					return 0
				}
				p.leave()
				return ev.Action
			}
			i--
		} else {
			if (i+1)%columns == 0 || i+1 == count {
				return 0
			}
			i++
		}
		p.column = i % columns
		p.last = p.batch.hits[i].id
		p.active.Set(p.last)
	case gamepad.ActionUp, gamepad.ActionDown:
		row := i / columns
		if ev.Action == gamepad.ActionUp {
			row--
		} else {
			row++
		}
		if row < 0 || row*columns >= count {
			return 0
		}
		// A short last row clamps the selection without losing its column.
		i = min(row*columns+p.column, count-1)
		p.last = p.batch.hits[i].id
		p.active.Set(p.last)
	case gamepad.ActionConfirm:
		w.openTVSearchHit(p, p.batch.hits[i])
	default:
		return 0
	}
	return ev.Action
}

func (w *WelcomeWindow) renderTVSearchResults(p *tvSearchPane, colors func() studio.Colors) {
	ui.OnCleanup(p.edit.media.stop)
	ui.Column().Label("TV Search Results").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(4)).Children(func() {
		ui.DynamicOn(func() *tvSearchBatch {
			q := strings.TrimSpace(p.draft.Get())
			batch := &tvSearchBatch{query: q}
			switch p.edit.scope {
			case homeTVScope, "nav:" + NavAllMedia:
				batch.hits, batch.loading = w.tvMediaSearchHits(p.edit.scope, q)
			default:
				batch.hits = w.tvLocalSearchHits(p.edit.scope, q)
			}
			return batch
		}, func(batch *tvSearchBatch) {
			old := p.batch
			p.batch = batch
			p.hasHits.Set(len(batch.hits) > 0)
			p.updateCompletion(batch)
			if old != nil && old.query != batch.query {
				p.last = ""
				p.restore = nil
				p.leave()
				p.scroll.ScrollTo(0, 0)
			}
			if at := p.restore; at != nil && (p.index(at.id) >= 0 || !batch.loading) {
				p.last = at.id
				p.scroll.ScrollTo(0, at.offset)
				p.enter()
				p.restore = nil
			}
			if p.index(p.active.Peek()) < 0 {
				p.leave()
			}
			label := i18n.T("tv.search.results")
			if batch.query == "" {
				label = i18n.T("tv.search.suggested")
			}
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 12), s.Align(s.Center), s.Gap(16), s.Height(52)).Children(func() {
				ui.Text(label).Style(s.FontSize(30), s.FontWeight(s.Bold), s.SingleLine(true), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
				if count := len(batch.hits); count > 0 && batch.hits[count-1].id != "library" {
					ui.Text(strconv.Itoa(count)).Style(s.FontSize(21), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
				}
				if batch.loading {
					artworkSpinner(24)
				}
				if len(batch.hits) > 0 {
					ui.Box().Style(s.Grow(1))
					ui.Dynamic(func() {
						if p.selected() {
							return
						}
						dev := w.inputDevice.Get()
						hint := studio.TVPrompt{Action: gamepad.ActionNextTab, Label: i18n.T("tv.search.browse")}
						switch dev {
						case gamepad.DeviceRemote:
							pos := p.position.Get()
							if tvSearchKeys.move(pos, gamepad.ActionRight) != pos {
								return
							}
							hint.Key = "→"
						case gamepad.DeviceKeyboard:
							hint.Key = "↓"
						}
						studio.RenderTVPromptsOn(colors().Dark, dev, false, 260, hint)
					})
				}
			})
			if len(batch.hits) == 0 {
				ui.Column().Label("TV Search Empty").Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(16)).Children(func() {
					welcomeLineIcon("search", 48, 1.8, studio.SubtleIconColor)
					label := i18n.T("tv.search.empty")
					if batch.query == "" {
						label = i18n.T("tv.search.start")
					}
					if batch.loading {
						label = i18n.T("tv.search.loading")
					}
					ui.Text(label).Style(s.FontSize(24), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
				})
				return
			}
			ui.ScrollView().Label("TV Search Matches").TrackScroll(p.scroll).Style(s.Width(s.Fill), s.MinHeight(0), s.Grow(1), s.Padding(8, 14, 12, 12), s.Gap(10)).Children(func() {
				if p.columns() == 1 {
					for _, hit := range batch.hits {
						w.renderTVSearchHit(p, hit, colors)
					}
					return
				}
				// Equal flex tracks keep an incomplete row aligned with the one above it.
				for start := 0; start < len(batch.hits); start += p.columns() {
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(20)).Children(func() {
						for col := range p.columns() {
							if i := start + col; i < len(batch.hits) {
								w.renderTVSearchHit(p, batch.hits[i], colors)
							} else {
								ui.Box().Role(ui.RoleNone).Style(s.Width(0), s.Grow(1))
							}
						}
					})
				}
			})
		})
	})
}

func (w *WelcomeWindow) renderTVSearchHit(p *tvSearchPane, h tvSearchHit, colors func() studio.Colors) {
	selected := func() bool { return p.active.Get() == h.id }
	tk := studio.BigScreenLayoutTokens(0)
	item := ui.ButtonBase().TabStop(false).FocusRing(false).Label(h.label).OnClick(func() { w.openTVSearchHit(p, h) })
	ui.Effect(func() {
		if selected() {
			p.editor.ActiveDescendant(item)
			item.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
		}
	})
	if p.columns() > 1 {
		item.Style(s.Width(0), s.Grow(1), s.MinWidth(0), s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start),
			s.Gap(8), s.Padding(14, 0, 4, 0), s.Cursor(s.CursorPointer),
		).Children(func() {
			w.renderTVSearchPoster(h, selected, colors)
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Text(h.title).Role(ui.RoleNone).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(tk.Type.Control), s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
				sub := h.subtitle
				if h.media != nil && h.media.Year > 0 {
					year := strconv.Itoa(h.media.Year)
					if sub == "" {
						sub = year
					} else if !strings.Contains(sub, year) {
						sub = year + " · " + sub
					}
				}
				if sub != "" {
					ui.Text(sub).Role(ui.RoleNone).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(tk.Type.Meta), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
				}
			})
		})
		return
	}
	item.Style(
		s.Width(s.Fill), s.Height(82), s.NoShrink(true), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Gap(18),
		s.Radius(tk.Card.Radius), s.Padding(8, 18), s.BorderWidth(tk.Focus.RingWidth), s.BorderColor(s.Transparent),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if selected() {
				return studio.BigScreenFocusPillActiveAttrs(sc, tk)
			}
			return s.Of(s.Background(sc.CardBg), s.Hover(s.Background(sc.HoverBg)), s.TextColor(sc.TextPrimary))
		}),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			ui.Text(h.title).Role(ui.RoleNone).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(24), s.FontWeight(s.Semibold))
			if h.subtitle != "" {
				ui.Text(h.subtitle).Role(ui.RoleNone).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(tk.Type.Meta), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
			}
		})
		welcomeLineIcon("chevron-right", 22, 2, studio.SubtleIconColor)
	})
}

func (w *WelcomeWindow) renderTVSearchPoster(h tvSearchHit, selected func() bool, colors func() studio.Colors) {
	tk := studio.BigScreenLayoutTokens(0)
	radius := tk.Card.Radius
	ui.Box().Role(ui.RoleNone).Label("TV Search Poster "+h.title).Style(
		s.Position(s.Relative), s.Width(s.Fill), s.AspectRatio(2.0/3.0), s.Radius(radius), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center),
		ui.Animate(studio.BigScreenFocusTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if selected() {
				return s.Of(studio.BigScreenFocusCardLiftAttr(tk, true), studio.BigScreenFocusShadow(sc, tk))
			}
			return s.Of(s.Background(sc.TileSurface), s.Hover(s.Y(-3)))
		}),
	).Children(func() {
		var key string
		if h.media != nil {
			key = firstNonEmptyStr(h.media.PosterKey, h.media.BackdropKey)
		}
		slot := w.loadCardArtwork(w.viewCtxOrBackground(), key)
		ui.Show(func() bool { return slot.Get().Ready() }, func() {
			ui.Image(func() ui.ImageSource { return slot.Get().bmp }).Fit(ui.Cover).Style(s.Position(s.Absolute), s.Insets(0))
		}, func() {
			renderCinemaPlaceholderCover(cinemaPlaceholderOpts{title: h.title}, colors)
			icon := "film"
			switch {
			case h.id == "library":
				icon = "search"
			case strings.HasPrefix(h.id, "file:"):
				icon = "folder"
			case strings.HasPrefix(h.id, "recent:"):
				icon = "history"
			case strings.HasPrefix(h.id, "plugin:"):
				icon = "puzzle"
			case h.media != nil && h.media.Kind == MediaSeries:
				icon = "tv"
			}
			welcomeLineIcon(icon, 54, 1.6, studio.SubtleIconColor)
		})
		studio.RenderBigScreenFocusRingOverlay(selected, func() float32 { return radius }, colors)
	})
}
