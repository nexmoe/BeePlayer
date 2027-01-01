package welcome

import (
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/tvsound"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var tvStickScrollAnimation = ui.Animation{
	Duration: 90 * time.Millisecond,
	Ease:     ui.EaseOut,
}

const (
	railScope       = "rail"
	cardMenuScope   = "card-menu"
	popupScope      = "tv-popup"
	agentModalScope = "agent-modal"
)

type gamepadTarget struct {
	ui.Element
	scope, key      string
	shelf           string     // Associates Home cards with their own View All action.
	chart           ui.Element // Enclosing chart for Home preview rows.
	spotlightActive func() bool
	activate        func()
	selected        func() bool
	step            func(delta int) bool
	primary         bool
}

// MyGo can see the full-height scroll view, but not the floating legend
// above it. Include the space below the focused item in the reveal request.
func (t gamepadTarget) focusTV(keepScroll bool) {
	t.Focus(ui.FocusOptions{FocusVisible: true, PreventScroll: keepScroll})
	if t.scope == railScope || t.scope == popupScope || t.scope == cardMenuScope || strings.HasPrefix(t.key, "category:") {
		return
	}
	r := t.LayoutBounds()
	if r.Empty() {
		return
	}
	inset := studio.TVPromptInset()
	if r.Y+r.H+inset > viewportSizePeek().Height {
		t.Reveal(ui.Rect{W: r.W, H: r.H + inset})
	}
}

// bindTVMenu is called while the popup is mounted. A detached menu must
// never intercept input aimed at a new route or a newer popup.
func (w *WelcomeWindow) bindTVMenu(open *ui.Signal[bool]) func(string, ui.Element, func()) {
	return w.bindTVMenuAt(open, "")
}

func (w *WelcomeWindow) bindTVMenuAt(open *ui.Signal[bool], initial string) func(string, ui.Element, func()) {
	if !w.isBigScreenPeek() {
		return nil
	}
	w.tvPopup.Set(open)
	ui.OnCleanup(func() {
		if w.tvPopup.Peek() == open {
			w.tvPopup.Set(nil)
		}
	})
	first := true
	return func(key string, el ui.Element, activate func()) {
		// Select already focuses its checked option. Other menus need a
		// first row even when opened without a native key event.
		if initial == key || initial == "" && first && !strings.HasPrefix(key, "option:") {
			el.AutoFocus(ui.FocusOptions{FocusVisible: true})
			initial = ""
		}
		first = false
		el.OnKey(w.tvKey)
		w.registerFocusElement(popupScope, key, el, false, func() {
			open.Set(false)
			if activate != nil {
				activate()
			}
		})
	}
}

func (w *WelcomeWindow) activeTVMenu() *ui.Signal[bool] {
	if w.tvPopup != nil {
		if open := w.tvPopup.Peek(); open != nil && open.Peek() {
			return open
		}
	}
	return nil
}

// Route the secondary button, Menu, and long press to the visible action.
func (w *WelcomeWindow) openTVRowActions() bool {
	if !w.isBigScreenPeek() {
		return false
	}
	scope := w.tvScope()
	cur := w.tvFocused(scope)
	if cur.scope == railScope {
		return false
	}
	if strings.HasPrefix(scope, "nav:"+NavSourcePrefix) {
		return w.activateTVControl("header:actions")
	}
	if scope != "nav:"+NavMe && scope != "nav:"+NavAllMedia && scope != sourcesTVScope {
		return false
	}
	key := strings.TrimPrefix(cur.key, "more:")
	if !strings.HasPrefix(key, "media:") && !strings.HasPrefix(key, "source:") {
		return false
	}
	return w.activateTVControl("more:" + key)
}

func (w *WelcomeWindow) focusTVControl(key string) bool {
	return w.focusTVTarget(key).Valid()
}

// Restoring focus after clearing a query must not activate the editor.
func (w *WelcomeWindow) focusTVTarget(key string) gamepadTarget {
	w.focusElMu.Lock()
	t := w.focusEls[w.currentFocusScope()+"|"+key]
	w.focusElMu.Unlock()
	if !t.Valid() || t.LayoutBounds().Empty() {
		return gamepadTarget{}
	}
	t.focusTV(false)
	w.rememberFocus(t.scope, t.key)
	return t
}

func (w *WelcomeWindow) activateTVControl(key string) bool {
	t := w.focusTVTarget(key)
	if t.activate == nil {
		return false
	}
	t.activate()
	return true
}

func (w *WelcomeWindow) tvScope() string {
	if w.tvKeyboard != nil && w.tvKeyboard.Peek() != nil {
		return ""
	}
	if w.activeTVMenu() != nil {
		return popupScope
	}
	if w.HasCardContextMenu() {
		return cardMenuScope
	}
	if w.openURLModalOpen != nil && w.openURLModalOpen.Peek() {
		return urlDialogScope
	}
	if w.tvSourceDialogOpen() {
		return sourceDialogScope
	}
	if w.homeAgentOpen() {
		return agentModalScope
	}
	if w.hasBlockingOverlayPeek() {
		return ""
	}
	return w.currentFocusScope()
}

func (w *WelcomeWindow) activeRailID() string {
	id := w.CurrentNav()
	if isLibraryNav(id) {
		return NavAllMedia
	}
	if isMeNav(id) {
		return NavMe
	}
	if _, ok := ParseSourceNavID(id); ok {
		return NavSources
	}
	if id == NavAbout {
		return NavSettings
	}
	return id
}

func (w *WelcomeWindow) tvFocused(scope string) gamepadTarget {
	w.focusElMu.Lock()
	defer w.focusElMu.Unlock()
	for _, t := range w.focusEls {
		if (t.scope == scope || t.scope == railScope && strings.HasPrefix(scope, "nav:")) && t.Valid() && t.Focused() {
			return t
		}
	}
	return gamepadTarget{}
}

func (w *WelcomeWindow) focusRail() bool {
	w.focusElMu.Lock()
	t := w.focusEls[railScope+"|"+w.activeRailID()]
	if !t.Valid() {
		t = w.focusEls[railScope+"|"+NavHome]
	}
	w.focusElMu.Unlock()
	if !t.Valid() {
		return false
	}
	t.Focus(ui.FocusOptions{FocusVisible: true})
	return true
}

// Preserve the browsing position across the sidebar, detail and player.
// Prefer an actual card over header tabs, even when the card is below a hero.
func (w *WelcomeWindow) enterTVContent() bool {
	return w.focusTVPane(false)
}

func (w *WelcomeWindow) focusTVPane(settingsContent bool) bool {
	scope := w.tvScope()
	if scope == "" || !w.isBigScreenPeek() {
		return false
	}
	remembered, _ := w.focusMemory.Restore(scope)
	// A chart's heading is mounted while its preview is reloading after
	// returning from Detail. Don't let a fallback hero replace the saved key.
	var pendingChart string
	if scope == homeTVScope {
		pendingChart = homeChartHeading(remembered)
	}
	if scope == "nav:"+NavSettings && !settingsContent {
		if host, ok := w.settingsHost().(tvSettingsHost); ok {
			remembered = "category:" + host.SelectedPage()
		}
	}
	var best gamepadTarget
	var pos ui.Rect
	rank := 100
	w.focusElMu.Lock()
	for _, t := range w.focusEls {
		if t.scope != scope || !t.Valid() || strings.HasPrefix(t.key, "setting:") != settingsContent {
			continue
		}
		r := t.Bounds()
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		priority := 3
		switch {
		case remembered == t.key:
			priority = 0
		case t.key == pendingChart:
			priority = 1
		case t.primary:
			priority = 2
		case scope == sourcesTVScope && (strings.HasPrefix(t.key, "source:") || strings.HasPrefix(t.key, "empty:")):
			priority = 2
		case t.selected != nil && t.selected():
			priority = 4
		case tvSectionFor(t.key) != tvResults:
			priority = 5
		}
		if priority < rank || priority == rank && (r.Y < pos.Y || r.Y == pos.Y && (r.X < pos.X || r.X == pos.X && t.key < best.key)) {
			best, pos, rank = t, r, priority
		}
	}
	w.focusElMu.Unlock()
	if !best.Valid() {
		return false
	}
	best.focusTV(rank == 0 && scope != homeTVScope)
	return true
}

func (w *WelcomeWindow) activateRail(id string, activate func()) {
	if activate == nil {
		return
	}
	if !w.isBigScreenPeek() || id == "studio" || id == "bigscreen" || id == "agent" {
		activate()
		return
	}
	if id != w.activeRailID() || w.detailID.Peek() != "" {
		activate()
	}
	if w.activeRailID() == id {
		w.restoreRememberedFocus()
	}
}

// A row is traversed horizontally only while the vertical spans overlap.
// Vertically, prefer the next row, then the column nearest the current center.
// This prevents the sidebar or a diagonally adjacent shelf stealing an arrow.
func tvDistance(from, to ui.Rect, action gamepad.Action) (float32, bool) {
	if action == gamepad.ActionUp || action == gamepad.ActionDown {
		from.X, from.Y, from.W, from.H = from.Y, from.X, from.H, from.W
		to.X, to.Y, to.W, to.H = to.Y, to.X, to.H, to.W
	}
	if action == gamepad.ActionUp || action == gamepad.ActionLeft {
		from, to = to, from
	}
	if to.X < from.X+from.W-min(from.W, to.W)*.25 {
		return 0, false
	}
	cross := to.Y + to.H/2 - from.Y - from.H/2
	gap := max(float32(0), to.X-from.X-from.W)
	overlap := min(from.Y+from.H, to.Y+to.H) - max(from.Y, to.Y)
	if action == gamepad.ActionLeft || action == gamepad.ActionRight {
		if overlap < min(from.H, to.H)*.35 {
			return 0, false
		}
	} else if overlap <= 0 {
		gap += min(from.W, to.W) * .5
	}
	return 13*gap*gap + cross*cross, true
}

// A fixed toolbar can overlap items scrolled out of view. Keep moving in
// the current list until its actual edge, then enter the adjacent section.
type tvSection int

const (
	tvToolbar tvSection = iota
	tvFilters
	tvResults
)

func tvSectionFor(key string) tvSection {
	switch {
	case strings.HasPrefix(key, "tab:"), strings.HasPrefix(key, "header:"):
		return tvToolbar
	case strings.HasPrefix(key, "filter:"):
		return tvFilters
	default:
		return tvResults
	}
}

func (w *WelcomeWindow) resultsScope(scope string) string {
	switch scope {
	case homeTVScope:
		return scope + "/feed"
	case "nav:" + NavAllMedia:
		return scope + "/results/" + string(w.libraryCategory.Peek())
	case "nav:" + NavMe:
		return scope + "/results/" + string(w.meTab.Peek())
	case "nav:" + NavSources:
		return scope + "/results"
	}
	if strings.HasPrefix(scope, "nav:"+NavSourcePrefix) {
		return scope + "/results/" + w.browserPath.Peek()
	}
	return ""
}

func (t gamepadTarget) tabGroup() string {
	if t.selected == nil {
		return ""
	}
	group, _, _ := strings.Cut(strings.TrimPrefix(t.key, "tab:"), ":")
	return group
}

// Bumpers act on the selected tab, even when the user has moved the
// highlight to a different tab without confirming it.
func (w *WelcomeWindow) cycleTVTab(delta int) bool {
	if w.hasBlockingOverlayPeek() {
		return false
	}
	scope := w.currentFocusScope()
	cur := w.tvFocused(scope)
	if cur.scope != railScope {
		group := cur.tabGroup()
		var active gamepadTarget
		w.focusElMu.Lock()
		for _, t := range w.focusEls {
			if t.scope != scope || t.selected == nil || !t.Valid() || !t.selected() || (group != "" && t.tabGroup() != group) {
				continue
			}
			// For a series with both season and range tabs, use the row
			// nearest to the episode grid when navigating from an episode.
			if !active.Valid() || (strings.HasPrefix(cur.key, "episode:") && t.Bounds().Y > active.Bounds().Y) ||
				(!strings.HasPrefix(cur.key, "episode:") && t.Bounds().Y < active.Bounds().Y) {
				active = t
			}
		}
		w.focusElMu.Unlock()
		if active.Valid() {
			a := gamepad.ActionRight
			if delta < 0 {
				a = gamepad.ActionLeft
			}
			next := w.nextTVTarget(active, a)
			if !next.Valid() || next.tabGroup() != active.tabGroup() {
				return false
			}
			next.Focus(ui.FocusOptions{FocusVisible: true})
			next.activate()
			return true
		}
	}
	if w.detailID.Peek() != "" {
		return false
	}
	return w.cyclePrimaryTab(delta)
}

func (w *WelcomeWindow) nextTVTarget(cur gamepadTarget, a gamepad.Action) gamepadTarget {
	if cur.scope == homeTVScope {
		return w.nextTVHomeTarget(cur, a)
	}
	origin := cur.Bounds()
	vertical := a == gamepad.ActionUp || a == gamepad.ActionDown
	results := w.resultsScope(cur.scope)
	from := tvSectionFor(cur.key)
	var remembered string
	if vertical && results != "" && from != tvResults {
		remembered, _ = w.focusMemory.Restore(results)
		if cur.scope == sourcesTVScope && cur.key == "header:search" {
			remembered = ""
		}
	}
	var best gamepadTarget
	var score, bestCross float32
	bestRank := 100
	w.focusElMu.Lock()
	defer w.focusElMu.Unlock()
	for _, t := range w.focusEls {
		if t.scope != cur.scope || t.Element == cur.Element || !t.Valid() || strings.HasPrefix(t.key, "setting:") != strings.HasPrefix(cur.key, "setting:") {
			continue
		}
		r := t.Bounds()
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		to := tvSectionFor(t.key)
		rank := 0
		cross := r.X
		d, ok := tvDistance(origin, r, a)
		if vertical && t.selected != nil && !t.selected() {
			continue // Always return to the active tab in a row.
		}
		if a == gamepad.ActionUp && strings.HasPrefix(cur.key, "episode:") {
			// A distant selected range still sits between the episode grid
			// and its toolbar. Finish moving through the grid first.
			switch {
			case strings.HasPrefix(t.key, "episode:"):
				rank = 0
			case t.tabGroup() == "episode-range":
				rank = 1
			default:
				rank = 2
			}
		}
		if a == gamepad.ActionDown && cur.tabGroup() == "episode-range" && strings.HasPrefix(t.key, "episode:") {
			// Enter a new range at its first playable episode, not at the
			// column under the highlighted range number.
			d, ok = r.Y, true
		}
		if results != "" {
			switch {
			case !vertical:
				if from != to {
					continue
				}
				// The tab strip scrolls under the fixed More and Search buttons.
				// Offscreen tab bounds must not intercept arrows between tools.
				if from == tvToolbar && cur.selected == nil && t.selected != nil {
					if a == gamepad.ActionRight || t.Shown().Empty() {
						continue
					}
					rank = 1
				}
				if cur.selected != nil && t.selected == nil {
					rank = 1
				}
			case from == tvToolbar && to == tvToolbar:
				continue
			case from != to:
				step := int(to - from)
				if a == gamepad.ActionUp {
					step = -step
				}
				if step <= 0 {
					continue
				}
				rank = step * 2
				ok = true
				switch to {
				case tvToolbar:
					if t.selected == nil && !(strings.HasPrefix(t.scope, "nav:"+NavSourcePrefix) && t.key == "header:breadcrumb:"+w.browserPath.Peek()) {
						rank++
					}
					d = r.X
				case tvFilters:
					d = r.Y
					if a == gamepad.ActionUp {
						d = -d
					}
					if t.key == "filter:reset" || strings.HasPrefix(t.key, "filter:sort:") {
						rank++
					}
				case tvResults:
					if cur.scope == sourcesTVScope && (t.key == "sources-clear" || strings.HasPrefix(t.key, "more:source:")) {
						continue
					}
					if t.key != remembered {
						rank++
					}
					d = r.Y
				}
			case cur.scope == sourcesTVScope && from == tvResults:
				d, cross, ok = sourceVerticalDistance(cur, t, a)
			case from == tvFilters:
				// A long row may be horizontally scrolled. Its last chip
				// must still enter the very next row, even if it is short.
				d = r.Y - origin.Y
				if a == gamepad.ActionUp {
					d = -d
				}
				ok = d > min(origin.H, r.H)*.5
				x := r.X + r.W/2 - origin.X - origin.W/2
				cross = x * x
			}
		}
		if !ok {
			continue
		}
		if rank < bestRank || rank == bestRank && (d < score || d == score && (cross < bestCross || cross == bestCross && t.key < best.key)) {
			best, score, bestRank, bestCross = t, d, rank, cross
		}
	}
	return best
}

// NavigateGamepadFocus is also used to move focus programmatically.
func (w *WelcomeWindow) NavigateGamepadFocus(a gamepad.Action) {
	w.navigateTV(a, false)
}

// Native and controller events share one feedback path. Consuming a key
// at a boundary must not play the same sound as moving to a new item.
func (w *WelcomeWindow) dispatchTVInput(ev gamepad.Event, native bool) bool {
	handled, sound := w.routeTVInput(ev, native)
	if sound != 0 {
		ev.Action = sound
		tvsound.Play(ev)
	}
	return handled
}

func (w *WelcomeWindow) routeTVInput(ev gamepad.Event, native bool) (bool, gamepad.Action) {
	if !ev.Pressed {
		return false, 0
	}
	if ev.Action == gamepad.ActionScroll {
		return w.handleTVScroll(ev), 0
	}
	if ev.Repeat && ev.Action > gamepad.ActionRight {
		return false, 0
	}
	if w.tvKeyboard != nil {
		if edit := w.tvKeyboard.Peek(); edit != nil {
			return true, edit.handle(ev)
		}
	}
	if w.gallery.open != nil && w.gallery.open.Peek() {
		if !ev.LongPress {
			index := w.gallery.index.Peek()
			w.gallery.handleRemote(ev.Action)
			if !w.gallery.open.Peek() {
				return true, gamepad.ActionBack
			}
			if index != w.gallery.index.Peek() {
				return true, ev.Action
			}
		}
		return true, 0
	}
	if ev.Action <= gamepad.ActionConfirm && !ev.LongPress {
		return w.navigateTV(ev.Action, native)
	}
	if w.handleTVShortcut(ev) {
		return true, ev.Action
	}
	return false, 0
}

// Search results occupy the settings pane while the editor stays above
// the categories. Cross that boundary only for a mounted result or editor.
func (w *WelcomeWindow) focusSettingsSearch(results bool) bool {
	var first gamepadTarget
	w.focusElMu.Lock()
	for _, t := range w.focusEls {
		if t.scope != "nav:"+NavSettings || !t.Valid() {
			continue
		}
		if results && !strings.HasPrefix(t.key, "setting:result:") || !results && t.key != "header:search" {
			continue
		}
		if r := t.Bounds(); r.W > 0 && r.H > 0 && (!first.Valid() || r.Y < first.Bounds().Y) {
			first = t
		}
	}
	w.focusElMu.Unlock()
	if !first.Valid() {
		return false
	}
	first.focusTV(false)
	return true
}

func (w *WelcomeWindow) navigateTV(a gamepad.Action, native bool) (bool, gamepad.Action) {
	if !w.isBigScreenPeek() || a < gamepad.ActionUp || a > gamepad.ActionConfirm {
		return false, 0
	}
	scope := w.tvScope()
	if scope == "" {
		return false, 0
	}
	cur := w.tvFocused(scope)
	scrolled := w.tvScrolled
	w.tvScrolled = false
	if scrolled && a <= gamepad.ActionRight && cur.Valid() && cur.scope != railScope && cur.Shown().Empty() {
		if target := w.visibleTVTarget(scope, a); target.Valid() {
			target.Focus(ui.FocusOptions{FocusVisible: true, PreventScroll: true})
			w.rememberFocus(target.scope, target.key)
			return true, a
		}
	}
	if !cur.Valid() {
		if native || !(w.enterTVContent() || strings.HasPrefix(scope, "nav:") && w.focusRail()) {
			return false, 0
		}
		return true, gamepad.ActionDown
	}
	if cur.scope == "nav:"+NavSettings && cur.key == "header:search" && (a == gamepad.ActionDown || a == gamepad.ActionRight) && w.focusSettingsSearch(true) {
		return true, a
	}
	inResult := strings.HasPrefix(cur.key, "setting:result:")
	if inResult && a == gamepad.ActionLeft && w.focusSettingsSearch(false) {
		return true, a
	}
	if strings.HasPrefix(cur.key, "category:") && (a == gamepad.ActionRight || a == gamepad.ActionConfirm) {
		cur.activate()
		// Category selection replaces the right pane during layout.
		w.tvPending = "settings-pane"
		return true, a
	}
	// A focused slider owns both horizontal directions, including at its
	// limits. Back still returns to the selected settings category.
	if cur.step != nil && (a == gamepad.ActionLeft || a == gamepad.ActionRight) {
		delta := 1
		if a == gamepad.ActionLeft {
			delta = -1
		}
		if cur.step(delta) {
			return true, a
		}
		return true, 0
	}
	if a == gamepad.ActionConfirm {
		if cur.activate == nil || cur.selected != nil && cur.selected() {
			return true, 0
		}
		openFilters := w.tvFiltersOpen.Peek()
		cur.activate()
		if cur.selected != nil {
			return true, gamepad.ActionNextTab
		}
		if cur.key == "filter:toggle" && openFilters {
			return true, gamepad.ActionBack
		}
		return true, a
	}
	if cur.scope == railScope {
		switch a {
		case gamepad.ActionLeft:
			return true, 0
		case gamepad.ActionRight:
			if cur.key == "bigscreen" || cur.key == "studio" || cur.key == "agent" {
				w.enterTVContent()
			} else if cur.activate != nil {
				cur.activate()
			}
			return true, a
		}
	}
	if next := w.nextTVTarget(cur, a); next.Valid() {
		if next.scope == homeTVScope {
			next.Focus(ui.FocusOptions{FocusVisible: true})
			w.revealTVHomeTarget(cur, next)
		} else {
			next.focusTV(false)
		}
		w.rememberFocus(next.scope, next.key)
		return true, a
	}
	if a == gamepad.ActionLeft && strings.HasPrefix(cur.key, "setting:") && w.enterTVContent() {
		return true, a
	}
	if inResult && a == gamepad.ActionUp && w.focusSettingsSearch(false) {
		return true, a
	}
	if cur.scope == railScope || scope == cardMenuScope || scope == popupScope || scope == sourceDialogScope || scope == urlDialogScope || scope == agentModalScope {
		return true, 0
	}
	if tvSectionFor(cur.key) == tvFilters && w.tvFiltersOpen.Peek() {
		return true, 0
	}
	if a == gamepad.ActionLeft && strings.HasPrefix(scope, "nav:") && w.focusRail() {
		return true, a
	}
	if scope == homeTVScope || scope == sourcesTVScope {
		// Native XY fallback would re-enter the fixed toolbar at the feed edge.
		return true, 0
	}
	if w.resultsScope(scope) != "" && tvSectionFor(cur.key) != tvResults {
		return true, 0
	}
	// Let MyGo handle unregistered native controls (text fields, sliders, etc.).
	return !native || a == gamepad.ActionRight || strings.HasPrefix(scope, "detail:") && a == gamepad.ActionLeft, 0
}

func (w *WelcomeWindow) tvBack() bool {
	if !w.isBigScreenPeek() || w.hasBlockingOverlayPeek() {
		return false
	}
	w.tvScrolled = false
	cur := w.tvFocused(w.tvScope())
	if strings.HasPrefix(cur.key, "setting:") {
		return w.enterTVContent()
	}
	if cur.scope != railScope {
		return w.focusRail()
	}
	if w.CurrentNav() != NavHome {
		w.SelectNav(NavHome)
		return w.focusRail()
	}
	// Stay in Big Screen mode on Home: pressing Back while the sidebar is open
	// dismisses the sidebar back to Home content instead of exiting to desktop.
	return w.enterTVContent()
}

func scrollStateBy(sc *ui.ScrollState, dx, dy float32) bool {
	if sc == nil {
		return false
	}
	baseX, baseY := sc.X(), sc.Y()
	if tx, ty, ok := sc.Target(); ok {
		baseX, baseY = tx, ty
	}
	maxX, maxY := sc.MaxX(), sc.MaxY()
	nextX := max(float32(0), min(maxX, baseX+dx))
	nextY := max(float32(0), min(maxY, baseY+dy))
	if nextX == baseX && nextY == baseY {
		return false
	}
	sc.ScrollTo(nextX, nextY, tvStickScrollAnimation)
	return true
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func (w *WelcomeWindow) activeTVScrollState() *ui.ScrollState {
	if w.detailID != nil && w.detailID.Peek() != "" {
		return w.scrollFor("detail")
	}
	nav := w.CurrentNav()
	if route, ok := ParsePluginNavID(nav); ok {
		return w.scrollFor("plugin-route:" + route)
	}
	if _, ok := ParseSourceNavID(nav); ok {
		return w.scrollFor(nav)
	}
	switch {
	case isLibraryNav(nav):
		return w.scrollFor(NavAllMedia)
	case nav == NavSources:
		return w.scrollFor(NavSources)
	case isMeNav(nav):
		return w.scrollFor(NavMe)
	case nav == NavAbout:
		return w.scrollFor(NavAbout)
	default:
		return w.scrollFor(NavHome)
	}
}

func (w *WelcomeWindow) handleTVScroll(ev gamepad.Event) bool {
	if !w.isBigScreenPeek() {
		return false
	}
	dx, dy := float32(ev.ScrollX), float32(ev.ScrollY)
	if dx == 0 && dy == 0 {
		return false
	}
	if w.tvKeyboard != nil {
		if edit := w.tvKeyboard.Peek(); edit != nil {
			if edit.scroll != nil && dy != 0 {
				return scrollStateBy(edit.scroll, 0, dy)
			}
			return true
		}
	}
	if w.reviewOpen != nil && w.reviewOpen.Peek() {
		if dy != 0 {
			return scrollStateBy(w.scrollFor("review-reader"), 0, dy)
		}
		return false
	}
	if w.hasBlockingOverlayPeek() {
		return false
	}
	if w.detailID.Peek() == "" && w.CurrentNav() == NavSettings {
		if scroller, ok := w.settingsHost().(interface{ ScrollTVPage(dy float32) bool }); ok && dy != 0 {
			if scroller.ScrollTVPage(dy) {
				w.tvScrolled = true
				return true
			}
		}
		return false
	}
	if abs32(dx) > abs32(dy) {
		if cur := w.tvFocused(w.currentFocusScope()); cur.shelf != "" {
			if scrollStateBy(w.scrollFor("shelf:"+cur.shelf), dx, 0) {
				w.tvScrolled = true
				return true
			}
		}
	}
	if dy != 0 {
		if scrollStateBy(w.activeTVScrollState(), 0, dy) {
			w.tvScrolled = true
			return true
		}
	}
	return false
}

// visibleTVTarget finds the best on-screen target after right-stick scrolling
// moved the previously focused card out of view, so the next D-pad press
// continues from what the user is looking at instead of yanking scroll back.
func (w *WelcomeWindow) visibleTVTarget(scope string, a gamepad.Action) gamepadTarget {
	var best gamepadTarget
	var bestY, bestX float32
	preferBottom := a == gamepad.ActionUp
	w.focusElMu.Lock()
	defer w.focusElMu.Unlock()
	for _, t := range w.focusEls {
		if t.scope != scope || !t.Valid() || tvSectionFor(t.key) == tvToolbar {
			continue
		}
		shown := t.Shown()
		full := t.Bounds()
		if shown.Empty() || full.W <= 0 || full.H <= 0 {
			continue
		}
		// Prefer targets mostly visible inside the viewport.
		if shown.H < full.H*0.5 || shown.W < full.W*0.5 {
			continue
		}
		if !best.Valid() {
			best, bestY, bestX = t, full.Y, full.X
			continue
		}
		if preferBottom {
			if full.Y > bestY || (full.Y == bestY && full.X < bestX) {
				best, bestY, bestX = t, full.Y, full.X
			}
		} else {
			if full.Y < bestY || (full.Y == bestY && full.X < bestX) {
				best, bestY, bestX = t, full.Y, full.X
			}
		}
	}
	return best
}

func tvKeyboardActionForOS(goos string, ev ui.KeyEvent, inDetail bool) (action gamepad.Action, isBack bool, ok bool) {
	if ev.Mods != 0 {
		if goos == "darwin" {
			switch {
			case ev.Mods == ui.Ctrl && ev.Key == ui.KeyEnter:
				return gamepad.ActionMenu, false, true
			case ev.Mods == ui.Cmd|ui.Shift && ev.Key == ui.KeyBracketLeft:
				return gamepad.ActionPrevTab, false, true
			case ev.Mods == ui.Cmd|ui.Shift && ev.Key == ui.KeyBracketRight:
				return gamepad.ActionNextTab, false, true
			case ev.Mods == ui.Ctrl|ui.Shift && ev.Key == ui.KeyTab:
				return gamepad.ActionPrevTab, false, true
			case ev.Mods == ui.Ctrl && ev.Key == ui.KeyTab:
				return gamepad.ActionNextTab, false, true
			}
			return 0, false, false
		}
		switch {
		case ev.Mods == ui.Shift && ev.Key == ui.KeyF10:
			return gamepad.ActionMenu, false, true
		case ev.Mods == ui.Alt && ev.Key == ui.KeyLeft:
			return 0, true, true
		case ev.Mods == ui.Ctrl && ev.Key == ui.KeyPageUp:
			return gamepad.ActionPrevTab, false, true
		case ev.Mods == ui.Ctrl && ev.Key == ui.KeyPageDown:
			return gamepad.ActionNextTab, false, true
		case ev.Mods == ui.Ctrl|ui.Shift && ev.Key == ui.KeyTab:
			return gamepad.ActionPrevTab, false, true
		case ev.Mods == ui.Ctrl && ev.Key == ui.KeyTab:
			return gamepad.ActionNextTab, false, true
		}
		return 0, false, false
	}
	switch ev.Key {
	case ui.KeyLeft:
		return gamepad.ActionLeft, false, true
	case ui.KeyRight:
		return gamepad.ActionRight, false, true
	case ui.KeyUp:
		return gamepad.ActionUp, false, true
	case ui.KeyDown:
		return gamepad.ActionDown, false, true
	case ui.KeyEnter, ui.KeySpace:
		return gamepad.ActionConfirm, false, true
	case ui.KeyEscape:
		return 0, true, true
	case ui.KeyF:
		if !inDetail {
			return 0, false, false
		}
		return gamepad.ActionSubtitle, false, true
	case ui.KeyPageUp, ui.KeyBracketLeft:
		return gamepad.ActionPrevTab, false, true
	case ui.KeyPageDown, ui.KeyBracketRight:
		return gamepad.ActionNextTab, false, true
	case ui.KeyContextMenu, ui.KeyM:
		return gamepad.ActionMenu, false, true
	default:
		return 0, false, false
	}
}

func (w *WelcomeWindow) tvKey(ev ui.KeyEvent) bool {
	if !w.isBigScreenPeek() || ui.Current().FocusTakesText() {
		return false
	}
	if !w.openURLModalOpen.Peek() && !w.homeAgentOpen() && (w.IsPlayerFullScreen() || ui.Current().FocusInOverlay() && w.activeTVMenu() == nil && !w.tvSourceDialogOpen()) {
		return false
	}
	a, isBack, ok := tvKeyboardActionForOS(runtime.GOOS, ev, w.detailID.Peek() != "")
	if !ok {
		return false
	}
	if isBack {
		// Stop a tooltip's Escape handler consuming the first Back.
		if ev.Key == ui.KeyEscape && !w.tvFocused(w.tvScope()).Valid() && w.activeTVMenu() == nil {
			return false
		}
		if !ev.Repeat {
			w.keyboardBack()
		}
		return true
	}
	if a == gamepad.ActionConfirm && ev.Repeat {
		return true
	}
	return w.dispatchTVInput(gamepad.Event{Device: w.InputDevice(), Action: a, Pressed: true, Repeat: ev.Repeat}, true)
}

func (w *WelcomeWindow) keyboardBack() {
	if w.isBigScreenPeek() && ui.Current().ShortcutRepeated() {
		return
	}
	if w.NavigateBack() {
		tvsound.Play(gamepad.Event{Device: w.InputDevice(), Action: gamepad.ActionBack, Pressed: true})
	}
}

func (w *WelcomeWindow) registerFocusElement(scope, key string, el ui.Element, primary bool, activate func()) {
	w.registerTVTarget(gamepadTarget{Element: el, scope: scope, key: key, activate: activate, primary: primary})
}

func (w *WelcomeWindow) registerTVTarget(t gamepadTarget) {
	scope, key, el := t.scope, t.key, t.Element
	if scope == "" || key == "" || !el.Valid() {
		return
	}
	full := scope + "|" + key
	w.focusElMu.Lock()
	w.focusEls[full] = t
	w.focusElMu.Unlock()
	ui.OnCleanup(func() {
		w.focusElMu.Lock()
		if w.focusEls[full].Element == el {
			delete(w.focusEls, full)
		}
		w.focusElMu.Unlock()
	})
	if scope == railScope || scope == popupScope || scope == sourceDialogScope || scope == urlDialogScope || scope == "nav:"+NavSettings || !w.isBigScreenPeek() {
		return
	}
	remembered, found := w.focusMemory.Restore(scope)
	if scope == cardMenuScope || scope == agentModalScope {
		if t.primary {
			el.AutoFocus(ui.FocusOptions{FocusVisible: true})
		}
		return
	}
	// A refresh remounts the heading before its rows. Keep the saved rank
	// until it loads, with the heading as a usable fallback if it vanished.
	pendingHeading := t.chart.Valid() && key == homeChartHeading(remembered) && key != remembered
	if (found && key != remembered && !pendingHeading) || (!found && !t.primary) {
		return
	}
	w.poster.post(func() {
		if t.chart.Valid() {
			if saved, _ := w.focusMemory.Restore(scope); saved != remembered || (pendingHeading && w.tvFocused(scope).Valid()) {
				return
			}
		}
		if el.Valid() && w.isBigScreenPeek() && w.tvScope() == scope && w.tvFocused(scope).scope != railScope {
			// An episode may have just been located on a different range page.
			keepScroll := found && scope != homeTVScope && tvSectionFor(key) == tvResults && !strings.HasPrefix(key, "episode:")
			t.focusTV(keepScroll)
		}
	})
}

func (w *WelcomeWindow) restoreRememberedFocus() {
	if !w.isBigScreenPeek() {
		return
	}
	w.tvPending = w.tvScope()
	if w.tvPending != "" && w.enterTVContent() {
		w.tvPending = ""
	}
}

// tvButton gives a button and its controller shortcut a single action. The
// element is also registered on desktop to support switching modes in place.
func (w *WelcomeWindow) tvButton(key string, action func()) ui.Element {
	btn := ui.ButtonBase().OnClick(action).Style(s.Dynamic(func() s.Attr {
		if !w.isBigScreen() {
			return s.Attr{}
		}
		sc := studio.LightColors
		if ui.Current().Theme().Dark {
			sc = studio.DarkColors
		}
		return s.Of(
			ui.Animate(studio.BigScreenFocusTransition),
			studio.BigScreenFocusPillAttr(sc, w.layoutTokens()),
		)
	}))
	w.registerFocusElement(w.currentFocusScope(), key, btn, false, action)
	return btn
}

// AfterFrame sees the new route's measured targets, including lazily built grids.
// A pending request is scoped so a later navigation can never steal its focus.
func (w *WelcomeWindow) bindTVFocus() {
	var returnScope, opener string
	ui.Watch(func() bool { return w.playerOpen.Get() && !w.playerMinimized.Get() }, func(open, was bool) {
		if was && !open && w.isBigScreenPeek() {
			// Unmounting the player can briefly focus a header tab. Capture
			// the opener now, then resolve it against the updated history.
			returnScope = w.tvScope()
			opener, _ = w.focusMemory.Restore(returnScope)
			w.tvPending = returnScope
		}
	})
	ui.AfterFrame(func() {
		scope, key := w.tvPending, opener
		w.tvPending, opener = "", ""
		if scope == "" || !w.isBigScreenPeek() {
			return
		}
		if scope == "settings-pane" {
			if w.tvScope() == "nav:"+NavSettings {
				w.focusTVPane(true)
			}
			return
		}
		if w.tvScope() != scope || w.pendingSearchFocus.Load() {
			return
		}
		if w.tvSearchReturn != nil && strings.HasPrefix(scope, "nav:") {
			opened := w.activateTVControl("header:search")
			w.tvSearchReturn = nil
			if opened {
				return
			}
		}
		if key != "" && scope == returnScope {
			w.rememberFocus(scope, key)
		}
		if !w.enterTVContent() && strings.HasPrefix(scope, "nav:") {
			w.focusRail()
		}
	})
}
