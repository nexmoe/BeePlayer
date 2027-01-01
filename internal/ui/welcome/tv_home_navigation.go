package welcome

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const homeTVScope = "nav:" + NavHome

func (w *WelcomeWindow) restoringSpotlightAction() bool {
	if w.tvPending != homeTVScope {
		return false
	}
	key, _ := w.focusMemory.Restore(homeTVScope)
	return strings.HasPrefix(key, "hero:")
}

func homeChartHeading(key string) string {
	if !strings.HasPrefix(key, "ranking:") {
		return ""
	}
	return key[:strings.LastIndexByte(key, ':')+1] + "0"
}

func (w *WelcomeWindow) homeShelfButton(shelf string, action func()) ui.Element {
	btn := ui.ButtonBase().OnClick(action)
	w.registerHomeShelfAction(shelf, btn, action)
	return btn
}

func (w *WelcomeWindow) homeShelfHeader(shelf, title string, count int, label string, action func(), colors func() studio.Colors) {
	btn := w.renderSectionHeader(title, count, count > 0, label, action, colors)
	w.registerHomeShelfAction(shelf, btn, action)
}

func (w *WelcomeWindow) registerHomeShelfAction(shelf string, btn ui.Element, action func()) {
	w.registerTVTarget(gamepadTarget{Element: btn, scope: homeTVScope, key: "header:more:" + shelf, shelf: shelf, activate: action})
}

// A failed shelf has no cards. Its Retry button is the entire row.
func (w *WelcomeWindow) homeRetryHeader(shelf, title string, retry func(), colors func() studio.Colors) {
	btn := w.renderSectionHeader(title, 0, false, i18n.T("common.retry"), retry, colors)
	w.registerFocusElement(homeTVScope, "retry:"+shelf, btn, false, retry)
}

func (t gamepadTarget) homeToolbar() bool {
	return t.key == "header:search" || t.key == "header:open"
}

func (t gamepadTarget) homeShelfAction() bool {
	return strings.HasPrefix(t.key, "header:more:")
}

// Home has a fixed toolbar above a single scrolling feed. Cards can scroll
// behind the toolbar, so comparing screen distances across the two would
// make Up jump out of the feed. Layout bounds keep each row aligned even
// while its focused card is lifted and scaled.
func (w *WelcomeWindow) nextTVHomeTarget(cur gamepadTarget, a gamepad.Action) gamepadTarget {
	vertical := a == gamepad.ActionUp || a == gamepad.ActionDown
	toolbar := cur.homeToolbar()
	if toolbar && a == gamepad.ActionUp {
		return gamepadTarget{}
	}
	origin := cur.LayoutBounds()
	fromHeroActions := a == gamepad.ActionDown && strings.HasPrefix(cur.key, "hero:")
	var remembered string
	if toolbar && a == gamepad.ActionDown {
		remembered, _ = w.focusMemory.Restore(w.resultsScope(homeTVScope))
	}

	w.focusElMu.Lock()
	defer w.focusElMu.Unlock()
	// Several columns can lead to the same card on a short shelf. A
	// reversal should retrace that column, but never skip a closer row.
	var returning ui.Element
	if vertical && cur.key == w.tvChartExit.card {
		returning = w.focusEls[homeTVScope+"|"+w.tvChartExit.heading].chart
	}
	var best, fallback gamepadTarget
	var distance, cross, entry float32
	for _, t := range w.focusEls {
		if t.scope != homeTVScope || t.Element == cur.Element || !t.Valid() {
			continue
		}
		r := t.LayoutBounds()
		if r.Empty() {
			continue
		}
		if fromHeroActions && t.spotlightActive != nil && t.spotlightActive() {
			return t
		}
		// View All follows the last card on the right. It should never
		// insert an extra Up or Down stop between two shelves.
		if t.homeShelfAction() {
			if a == gamepad.ActionRight && t.shelf == cur.shelf {
				fallback = t
			}
			continue
		}
		// Outside a chart, compare entire columns first. A shorter chart
		// must still be reachable from below and must not spill into the
		// next column when the user presses Down on its last item.
		var d, x, row float32
		if t.chart.Valid() && t.chart != cur.chart {
			row = r.Y
			r = t.chart.LayoutBounds()
			if a == gamepad.ActionUp {
				row = -row
				if r.Y+r.H > origin.Y {
					continue
				}
			}
		}
		switch {
		case !vertical:
			if toolbar != t.homeToolbar() {
				continue
			}
			if cur.homeShelfAction() {
				if t.shelf != cur.shelf || a != gamepad.ActionLeft {
					continue
				}
				d = -r.X
			} else if cur.chart.Valid() && t.chart.Valid() {
				var ok bool
				d, ok = tvDistance(cur.chart.LayoutBounds(), r, a)
				if !ok {
					continue
				}
				dy := row - origin.Y
				x = dy * dy
			} else {
				var ok bool
				d, ok = tvDistance(origin, r, a)
				if !ok {
					continue
				}
			}
		case t.homeToolbar():
			if a == gamepad.ActionUp && t.key == "header:search" {
				fallback = t
			}
			continue
		case toolbar:
			if t.key == remembered {
				return t
			}
			d, x = r.Y, r.X
		default:
			// Row order wins even for short rows far from this column.
			d = r.Y - origin.Y
			if a == gamepad.ActionUp {
				d = -d
			}
			if d <= min(origin.H, r.H)*.5 {
				continue
			}
			dx := r.X + r.W/2 - origin.X - origin.W/2
			x = dx * dx
			if returning.Valid() && t.chart == returning {
				x = -1
			}
		}
		if !best.Valid() || cmp.Or(
			cmp.Compare(d, distance), cmp.Compare(x, cross),
			cmp.Compare(row, entry), cmp.Compare(t.key, best.key),
		) < 0 {
			best, distance, cross, entry = t, d, x, row
		}
	}
	if best.Valid() {
		return best
	}
	return fallback
}

// Reveal enough of the row to include its title and the lifted focus ring.
// MyGo's default reveal runs before the focus scale animation has finished.
func (w *WelcomeWindow) revealTVHomeTarget(from, t gamepadTarget) {
	// Only a direct return keeps the outgoing column. Moving along the
	// poster shelf gives the next vertical move a new horizontal anchor.
	w.tvChartExit.card, w.tvChartExit.heading = "", ""
	if t.homeToolbar() {
		return
	}
	if from.chart.Valid() && !t.chart.Valid() {
		w.tvChartExit.card, w.tvChartExit.heading = t.key, homeChartHeading(from.key)
	}
	r := t.LayoutBounds()
	if r.Empty() {
		return
	}
	tk := studio.BigScreenLayoutTokens(viewportWidthPeek())
	inset := studio.TVPromptInset()
	top := tk.Space.ShelfBleedTop
	if t.chart.Valid() {
		// Reveal the whole preview once. On short displays also reveal
		// the individual row below, so the active entry always wins.
		panel := t.chart.LayoutBounds()
		t.chart.Reveal(ui.Rect{W: panel.W, H: panel.H + inset})
	}
	if t.shelf != "" && !t.homeShelfAction() {
		top += tk.Chrome.RowMinHeight
	}
	left, right := tk.Space.PagePadX+tk.Rail.Width, tk.Space.PagePadX
	t.Reveal(ui.Rect{X: -left, Y: -top, W: r.W + left + right, H: r.H + top + tk.Space.ShelfBleedTop + inset})
	if strings.HasPrefix(t.key, "continue:") || strings.HasPrefix(t.key, "spotlight:") {
		w.scrollFor(NavHome).ScrollTo(0, 0)
	}
}
