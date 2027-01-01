package welcome

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type catalogHomeSection struct {
	source, sourceName, category, title, tabID string
	revision                                   uint64
	ranking                                    bool
}

var builtinHomeSections = func() []pluginui.BuiltinItem {
	var items []pluginui.BuiltinItem
	for _, anchor := range vfs.HomeSectionAnchors() {
		items = append(items, pluginui.BuiltinItem{
			ID: strings.TrimPrefix(anchor, "builtin:welcome.home."), AnchorID: anchor,
		})
	}
	return items
}()

// Order preferences permute only their own resolved slots. Even when two
// subscriptions interleave, another provider's cards must stay in place.
func homeOrder(owner string, rows []vfs.LibraryMutation, prefs map[string]any) [][]string {
	type group struct{ setting, position, anchor string }
	members := make(map[group][]string)
	for _, row := range rows {
		if row.Kind == "insert" && row.Settings != nil && row.Settings.Order != "" {
			key := group{row.Settings.Order, row.Placement.Position, row.Placement.Anchor}
			members[key] = append(members[key], row.ID)
		}
	}
	var orders [][]string
	for key, ids := range members {
		raw, ok := prefs[key.setting].(string)
		if !ok || len(ids) < 2 {
			continue
		}
		var anchors []string
		for _, id := range strings.Split(raw, ",") {
			i := slices.Index(ids, id)
			if i < 0 {
				anchors = nil
				break
			}
			anchors = append(anchors, owner+":"+id)
			ids = slices.Delete(ids, i, i+1)
		}
		if len(ids) == 0 && len(anchors) > 0 {
			orders = append(orders, anchors)
		}
	}
	return orders
}

func applyHomeOrder(items []pluginui.ResolvedItem, orders [][]string) {
	if len(orders) == 0 {
		return
	}
	positions := make(map[string]int, len(items))
	for i, it := range items {
		positions[it.AnchorID] = i
	}
	for _, order := range orders {
		var indices []int
		var sorted []pluginui.ResolvedItem
		for _, anchor := range order {
			if i, ok := positions[anchor]; ok {
				indices = append(indices, i)
				sorted = append(sorted, items[i])
			}
		}
		slices.Sort(indices)
		for i, index := range indices {
			items[index] = sorted[i]
		}
	}
}

// Use the same ordered anchors for the hero, native shelves and SDUI/WebView.
// A subscription owns its rows. Removing it must not leave a global mutation.
func (w *WelcomeWindow) homeSections() (pluginui.ResolvedSlot, map[string]catalogHomeSection) {
	const slot = pluginui.SlotWelcomeHomeSections
	var scoped []pluginui.SlotMutation
	rows := make(map[string]catalogHomeSection)
	labels := make(map[string]int)
	shared := make(map[[2]string]bool)
	var orders [][]string
	settings, _ := w.deps.Library.(interface {
		HomeSectionSettings(provider string) map[string]any
	})
	for _, src := range w.allCatalogSources() {
		if src.Schema.Layout == nil {
			continue
		}
		// The private prefix cannot collide with a manifest plugin identifier.
		owner := "@catalog/" + src.ID
		mutations := src.Schema.Layout.Slots[slot]
		var prefs map[string]any
		if settings != nil && slices.ContainsFunc(mutations, func(m vfs.LibraryMutation) bool { return m.Settings != nil }) {
			prefs = settings.HomeSectionSettings(src.Provider)
			orders = append(orders, homeOrder(owner, mutations, prefs)...)
		}
		for _, m := range mutations {
			if m.Kind == "insert" {
				if !src.Browse {
					continue
				}
				if keys := m.Settings; keys != nil {
					if show, ok := prefs[keys.Visible].(bool); ok && !show {
						continue
					}
					if style, _ := prefs[keys.Presentation].(string); style == "ranking" || style == "shelf" {
						m.Presentation = style
					}
				}
				// Public charts may be identical across subscriptions. Only share
				// when requested by the provider, never on a label match alone.
				if m.SharedKey != "" {
					key := [2]string{src.Provider, m.SharedKey}
					if shared[key] {
						continue
					}
					shared[key] = true
				}
				rows[owner+":"+m.ID] = catalogHomeSection{
					source: src.ID, sourceName: src.Name, revision: src.Revision, title: m.Label, category: m.Category,
					ranking: m.Presentation == "ranking",
				}
				labels[m.Label]++
			}
			p := pluginui.Placement(m.Placement)
			switch p.Position {
			case "start":
				p.Position = "first"
			case "end", "":
				p.Position = "last"
			}
			scoped = append(scoped, pluginui.SlotMutation{SlotID: slot, ID: m.ID, PluginID: owner,
				Kind: pluginui.MutationKind(m.Kind), Placement: p, TargetAnchor: m.TargetAnchor})
		}
	}
	for k, row := range rows {
		if labels[row.title] > 1 {
			row.title += " · " + row.sourceName
			rows[k] = row
		}
	}
	slots := w.pluginSlots()
	if slots == nil {
		slots = pluginui.NewSlotRegistry()
	}
	resolved := slots.ResolveSlotWith(slot, builtinHomeSections, w.slotEvalCtx(), scoped)
	applyHomeOrder(resolved.Items, orders)
	return resolved, rows
}

type homeLibraryShelf struct {
	tabID       string
	title       string
	localCards  []MediaCard
	catalog     *catalogHomeSection
	videoLayout bool
	shelfKey    string
	rowLabel    string
	sectionLbl  string
}

func isHomeLibraryTabExcluded(id string) bool {
	switch id {
	case string(CategoryAll), string(CategoryFavorites), string(CategoryRecents), "files", "sources":
		return true
	default:
		return false
	}
}

func (w *WelcomeWindow) homeLibraryLayout(all []MediaCard) catalogLayout {
	if sources := w.catalogSources(); len(sources) != 0 {
		return buildCatalogLayout(sources, all, w.sources(), "")
	}
	native := nativeLibraryTabs()
	opts := slices.Clone(native)
	opts = append(opts, pluginCategoryTabs(all, native)...)
	return catalogLayout{options: opts, local: true}
}

func homeLibraryShelfIdentity(tabID string, cat *catalogHomeSection) (shelfKey, rowLabel, sectionLbl string) {
	switch LibraryCategory(tabID) {
	case CategoryMovies:
		shelfKey, rowLabel = "home:movies", "Movies Featured Row"
	case CategorySeries:
		shelfKey, rowLabel = "home:series", "Series Featured Row"
	case CategoryVideos:
		shelfKey, rowLabel = "home:videos", "Videos Featured Row"
	default:
		if cat != nil {
			key := "@library/" + cat.source + ":" + tabID
			shelfKey, rowLabel = key, "Home Catalog Row "+key
		} else {
			shelfKey, rowLabel = "home:tab:"+tabID, "Home Library Row "+tabID
		}
	}
	if cat != nil {
		sectionLbl = "Home Catalog @library/" + cat.source + ":" + tabID
	} else {
		sectionLbl = "Home Library " + tabID
	}
	return shelfKey, rowLabel, sectionLbl
}

// Align Home media shelves 1:1 with the Media Library tabs (same labels and
// order, excluding all/favorites/recents). Each shelf merges local indexed
// items and the tab's first browseable catalog binding into a single row,
// respecting slot hides and deduplicating against explicit welcome.home.sections.
func (w *WelcomeWindow) homeLibraryShelves(
	resolved pluginui.ResolvedSlot,
	catalogRows map[string]catalogHomeSection,
	all, movies, series, videos []MediaCard,
) (map[LibraryCategory]homeLibraryShelf, []homeLibraryShelf) {
	layout := w.homeLibraryLayout(all)
	hasCatalogSources := len(w.catalogSources()) > 0

	hasBuiltin := func(anchor string) bool {
		return slices.ContainsFunc(resolved.Items, func(it pluginui.ResolvedItem) bool {
			return it.IsBuiltin() && it.AnchorID == anchor
		})
	}
	showMovies := hasBuiltin("builtin:welcome.home.movies")
	showSeries := hasBuiltin("builtin:welcome.home.series")
	showVideos := hasBuiltin("builtin:welcome.home.videos")

	seenPairs := make(map[[2]string]bool, len(catalogRows))
	for _, row := range catalogRows {
		seenPairs[[2]string{row.source, row.category}] = true
	}

	builtins := make(map[LibraryCategory]homeLibraryShelf, 3)
	var extras []homeLibraryShelf

	for _, opt := range layout.options {
		if isHomeLibraryTabExcluded(opt.id) {
			continue
		}
		cat := LibraryCategory(opt.id)
		switch cat {
		case CategoryMovies:
			if !showMovies {
				continue
			}
		case CategorySeries:
			if !showSeries {
				continue
			}
		case CategoryVideos:
			if !showVideos {
				continue
			}
		}

		var localCards []MediaCard
		switch cat {
		case CategoryMovies:
			localCards = movies
		case CategorySeries:
			localCards = series
		case CategoryVideos:
			localCards = videos
		default:
			if hasCatalogSources {
				localCards = layout.indexed(all, cat, "")
			} else if w.deps.Library != nil {
				localCards = w.cachedCategoryMedia(w.dataRev.Get(), cat)
			}
		}

		var catalogSec *catalogHomeSection
		for _, b := range layout.bindings[opt.id] {
			if !b.source.Browse {
				continue
			}
			pair := [2]string{b.source.ID, b.tab.Category}
			if !seenPairs[pair] {
				seenPairs[pair] = true
				catalogSec = &catalogHomeSection{
					source:     b.source.ID,
					sourceName: b.source.Name,
					revision:   b.source.Revision,
					title:      opt.label,
					category:   b.tab.Category,
					tabID:      opt.id,
				}
			}
			break
		}

		if len(localCards) == 0 && catalogSec == nil {
			continue
		}

		shelfKey, rowLabel, sectionLbl := homeLibraryShelfIdentity(opt.id, catalogSec)
		shelf := homeLibraryShelf{
			tabID:       opt.id,
			title:       opt.label,
			localCards:  localCards,
			catalog:     catalogSec,
			videoLayout: cat == CategoryVideos,
			shelfKey:    shelfKey,
			rowLabel:    rowLabel,
			sectionLbl:  sectionLbl,
		}
		switch cat {
		case CategoryMovies, CategorySeries, CategoryVideos:
			builtins[cat] = shelf
		default:
			extras = append(extras, shelf)
		}
	}
	return builtins, extras
}

func mergeHomeShelfCards(localCards, catalogCards []MediaCard, limit int) []MediaCard {
	if len(localCards) == 0 {
		if len(catalogCards) > limit {
			return catalogCards[:limit]
		}
		return catalogCards
	}
	if len(catalogCards) == 0 {
		if len(localCards) > limit {
			return localCards[:limit]
		}
		return localCards
	}
	raw := make([]MediaCard, 0, len(localCards)+len(catalogCards))
	raw = append(raw, localCards...)
	raw = append(raw, catalogCards...)
	merged, _ := mergeCatalogCards(raw)
	if len(merged) > limit {
		return merged[:limit]
	}
	return merged
}

func (w *WelcomeWindow) renderHomeLibraryShelf(viewCtx context.Context, shelf homeLibraryShelf, requests chan struct{}, colors func() studio.Colors) {
	const limit = 12
	onViewAll := func() {
		w.catalogScope.Set("")
		w.selectLibraryTab(shelf.tabID)
		w.SelectNav(NavAllMedia)
	}
	stepPx := float32(492)
	arrowTop := float32(94)
	if shelf.videoLayout {
		stepPx = 520
		arrowTop = 54
	}
	renderItems := func(ctx context.Context, cards []MediaCard) {
		for _, card := range cards {
			if shelf.videoLayout {
				w.videoRowItem(ctx, shelf.shelfKey, card, colors)
			} else {
				w.posterRowItem(ctx, shelf.shelfKey, card, colors)
			}
		}
	}

	if shelf.catalog == nil {
		if len(shelf.localCards) == 0 {
			return
		}
		ui.Column().Label(shelf.sectionLbl).Style(s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				return s.Of(s.Gap(tk.Space.ShelfHeaderGap), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
			}),
		).Children(func() {
			w.homeShelfHeader(shelf.shelfKey, shelf.title, len(shelf.localCards), i18n.T("welcome.action.viewAll"), onViewAll, colors)
			w.renderHorizontalShelf(horizontalShelfOpts{
				key: shelf.shelfKey, label: shelf.rowLabel, gap: 16, stepPx: stepPx, arrowTop: arrowTop, bleedUnderRail: true,
			}, w.scrollFor(NavHome), colors, func() {
				renderItems(viewCtx, shelf.localCards[:min(len(shelf.localCards), limit)])
			})
		})
		return
	}

	row := *shelf.catalog
	lib := w.deps.Library.(CatalogLibrary)
	ctx, cancel := context.WithCancel(viewCtx)
	ui.OnCleanup(cancel)
	type result struct {
		cards []MediaCard
		err   error
	}
	state := ui.NewSignal[*result](nil)
	load := func(refresh bool) {
		if refresh {
			state.Set(nil)
		}
		go func() {
			page, err := requestCatalogPage(ctx, lib, requests, row.source, vfs.CatalogQueryRequest{Category: row.category, Limit: limit}, refresh)
			if ctx.Err() != nil {
				return
			}
			w.poster.postIfBound(func() {
				if ctx.Err() != nil || !slices.ContainsFunc(lib.CatalogSources(), func(src CatalogSource) bool {
					return src.ID == row.source && src.Revision == row.revision && src.Browse
				}) {
					return
				}
				cards := page.Items[:min(limit, len(page.Items))]
				prio := 1
				if shelf.videoLayout {
					prio = 3
				}
				if err == nil {
					w.recordSpotlightCatalogCards("shelf:"+shelf.shelfKey, row.source, row.revision, prio, cards)
				} else {
					w.recordSpotlightCatalogCards("shelf:"+shelf.shelfKey, row.source, row.revision, prio, nil)
				}
				state.Set(&result{cards: cards, err: err})
			})
		}()
	}
	load(false)

	ui.Dynamic(func() {
		data := state.Get()
		hasLocal := len(shelf.localCards) > 0
		if !hasLocal && data != nil && data.err == nil && len(data.cards) == 0 {
			return
		}
		ui.Column().Label(shelf.sectionLbl).Style(s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				gap := float32(14)
				if tk.BigScreen {
					gap = tk.Space.ShelfHeaderGap
				}
				return s.Of(s.Gap(gap), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
			}),
		).Children(func() {
			if !hasLocal && data != nil && data.err != nil {
				w.homeRetryHeader(shelf.shelfKey, shelf.title, func() { load(true) }, colors)
				ui.Text(i18n.T("welcome.home.sectionError")).Style(
					s.Dynamic(func() s.Attr {
						fs := float32(13)
						if tk := w.layoutTokens(); tk.BigScreen {
							fs = tk.Type.Body
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
					}))
				return
			}
			w.homeShelfHeader(shelf.shelfKey, shelf.title, 0, i18n.T("welcome.action.viewAll"), onViewAll, colors)
			w.renderHorizontalShelf(horizontalShelfOpts{
				key: shelf.shelfKey, label: shelf.rowLabel, gap: 16, stepPx: stepPx, arrowTop: arrowTop, bleedUnderRail: true,
			}, w.scrollFor(NavHome), colors, func() {
				if !hasLocal && data == nil {
					for range limit {
						ui.Box().Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
							tk := w.layoutTokens()
							if shelf.videoLayout {
								width := float32(220)
								r := float32(12)
								if tk.BigScreen {
									width = 280
									r = tk.Card.Radius
								} else if isCompactLayout() {
									width = 180
								}
								return s.Of(s.Width(width), s.Height(width*9/16), s.Radius(r), s.Background(colors().HoverBg))
							}
							width := posterRowCardWidthFor(tk)
							r := float32(12)
							if tk.BigScreen {
								r = tk.Card.Radius
							}
							return s.Of(s.Width(width), s.Height(width*1.5), s.Radius(r), s.Background(colors().HoverBg))
						}))
					}
					return
				}
				var catalogCards []MediaCard
				if data != nil && data.err == nil {
					catalogCards = data.cards
				}
				renderItems(ctx, mergeHomeShelfCards(shelf.localCards, catalogCards, limit))
			})
		})
	})
}

// Limit the first read to a single shelf. The shared catalog coordinator handles
// coalescing, timeouts, the per-source cache and global concurrency.
func (w *WelcomeWindow) renderCatalogHomeSection(viewCtx context.Context, key string, row catalogHomeSection, requests chan struct{}, onViewAll func(), colors func() studio.Colors) {
	const limit = 12
	lib := w.deps.Library.(CatalogLibrary)
	ctx, cancel := context.WithCancel(viewCtx)
	ui.OnCleanup(cancel)
	type result struct {
		cards []MediaCard
		err   error
	}
	state := ui.NewSignal[*result](nil)
	load := func(refresh bool) {
		if refresh {
			state.Set(nil)
		}
		go func() {
			page, err := requestCatalogPage(ctx, lib, requests, row.source, vfs.CatalogQueryRequest{Category: row.category, Limit: limit}, refresh)
			if ctx.Err() != nil {
				return
			}
			w.poster.postIfBound(func() {
				if ctx.Err() != nil || !slices.ContainsFunc(lib.CatalogSources(), func(src CatalogSource) bool {
					return src.ID == row.source && src.Revision == row.revision && src.Browse
				}) {
					return
				}
				cards := page.Items[:min(limit, len(page.Items))]
				if err == nil {
					w.recordSpotlightCatalogCards("section:"+key, row.source, row.revision, 0, cards)
				} else {
					w.recordSpotlightCatalogCards("section:"+key, row.source, row.revision, 0, nil)
				}
				state.Set(&result{cards: cards, err: err})
			})
		}()
	}
	load(false)
	ui.Dynamic(func() {
		data := state.Get()
		if data != nil && data.err == nil && len(data.cards) == 0 {
			return
		}
		ui.Column().Label("Home Catalog "+key).Style(s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				gap := float32(14)
				if tk.BigScreen {
					gap = tk.Space.ShelfHeaderGap
				}
				return s.Of(s.Gap(gap), s.Padding(0, homePagePadRight(), 0, homePagePadLeft()))
			}),
		).Children(func() {
			if data != nil && data.err != nil {
				w.homeRetryHeader(key, row.title, func() { load(true) }, colors)
				ui.Text(i18n.T("welcome.home.sectionError")).Style(
					s.Dynamic(func() s.Attr {
						fs := float32(13)
						if tk := w.layoutTokens(); tk.BigScreen {
							fs = tk.Type.Body
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
					}))
				return
			}
			actionLabel := ""
			if onViewAll != nil {
				actionLabel = i18n.T("welcome.action.viewAll")
			}
			w.homeShelfHeader(key, row.title, 0, actionLabel, onViewAll, colors)
			w.renderHorizontalShelf(horizontalShelfOpts{key: key, label: "Home Catalog Row " + key, gap: 16, stepPx: 492, arrowTop: 94, bleedUnderRail: true}, w.scrollFor(NavHome), colors, func() {
				if data == nil {
					for range limit {
						ui.Box().Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
							tk := w.layoutTokens()
							width := posterRowCardWidthFor(tk)
							r := float32(12)
							if tk.BigScreen {
								r = tk.Card.Radius
							}
							return s.Of(s.Width(width), s.Height(width*1.5), s.Radius(r), s.Background(colors().HoverBg))
						}))
					}
					return
				}
				for _, card := range data.cards {
					w.posterRowItem(ctx, key, card, colors)
				}
			})
		})
	})
}

type spotlightCatalogBucket struct {
	sourceID string
	revision uint64
	priority int
	cards    []MediaCard
}

func spotlightCardsSignatureEqual(a, b []MediaCard) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].CatalogID != b[i].CatalogID ||
			a[i].BackdropKey != b[i].BackdropKey ||
			a[i].LogoKey != b[i].LogoKey ||
			a[i].PosterKey != b[i].PosterKey ||
			a[i].Title != b[i].Title {
			return false
		}
	}
	return true
}

func (w *WelcomeWindow) recordSpotlightCatalogCards(bucketKey, sourceID string, revision uint64, priority int, cards []MediaCard) {
	if w == nil || w.spotlightCatalogRev == nil {
		return
	}
	w.spotlightCatalogMu.Lock()
	if w.spotlightCatalogMap == nil {
		w.spotlightCatalogMap = make(map[string]spotlightCatalogBucket, 4)
	}
	prev, had := w.spotlightCatalogMap[bucketKey]
	changed := false
	if len(cards) == 0 {
		if had {
			delete(w.spotlightCatalogMap, bucketKey)
			changed = true
		}
	} else {
		next := spotlightCatalogBucket{
			sourceID: sourceID,
			revision: revision,
			priority: priority,
			cards:    slices.Clone(cards),
		}
		if !had || prev.sourceID != next.sourceID || prev.revision != next.revision || prev.priority != next.priority || !spotlightCardsSignatureEqual(prev.cards, next.cards) {
			w.spotlightCatalogMap[bucketKey] = next
			changed = true
		}
	}
	w.spotlightCatalogMu.Unlock()
	if changed {
		w.spotlightCatalogRev.Set(w.spotlightCatalogRev.Peek() + 1)
	}
}

func (w *WelcomeWindow) spotlightCatalogCards() []MediaCard {
	if w == nil || w.spotlightCatalogRev == nil {
		return nil
	}
	_ = w.spotlightCatalogRev.Get()
	sources := w.allCatalogSources()
	if len(sources) == 0 {
		w.spotlightCatalogMu.Lock()
		if len(w.spotlightCatalogMap) > 0 {
			clear(w.spotlightCatalogMap)
		}
		w.spotlightCatalogMu.Unlock()
		return nil
	}
	active := make(map[string]uint64, len(sources))
	for _, src := range sources {
		if src.Browse {
			active[src.ID] = src.Revision
		}
	}

	type keyedBucket struct {
		key    string
		bucket spotlightCatalogBucket
	}
	w.spotlightCatalogMu.Lock()
	var kept []keyedBucket
	for key, b := range w.spotlightCatalogMap {
		rev, ok := active[b.sourceID]
		if !ok || rev != b.revision {
			delete(w.spotlightCatalogMap, key)
			continue
		}
		if len(b.cards) > 0 {
			kept = append(kept, keyedBucket{key: key, bucket: b})
		}
	}
	w.spotlightCatalogMu.Unlock()

	if len(kept) == 0 {
		return nil
	}
	slices.SortFunc(kept, func(a, b keyedBucket) int {
		if a.bucket.priority != b.bucket.priority {
			return a.bucket.priority - b.bucket.priority
		}
		return strings.Compare(a.key, b.key)
	})
	var out []MediaCard
	for _, kb := range kept {
		out = append(out, kb.bucket.cards...)
	}
	return out
}

// mountSpotlightCatalogFallback fetches a single browseable catalog page when
// a catalog source exposes no Home shelves/sections and local library is empty.
func (w *WelcomeWindow) mountSpotlightCatalogFallback(viewCtx context.Context, requests chan struct{}) {
	lib, ok := w.deps.Library.(CatalogLibrary)
	if !ok {
		return
	}
	var target *CatalogSource
	var category string
	for _, src := range w.catalogSources() {
		if !src.Browse || src.Schema.Catalog == nil || len(src.Schema.Catalog.Categories) == 0 {
			continue
		}
		cat := ""
		for _, want := range []string{"movies", "series", "all"} {
			if slices.Contains(src.Schema.Catalog.Categories, want) {
				cat = want
				break
			}
		}
		if cat == "" {
			cat = src.Schema.Catalog.Categories[0]
		}
		s := src
		target = &s
		category = cat
		break
	}
	if target == nil {
		return
	}
	src := *target
	ctx, cancel := context.WithCancel(viewCtx)
	ui.OnCleanup(cancel)
	go func() {
		page, err := requestCatalogPage(ctx, lib, requests, src.ID, vfs.CatalogQueryRequest{Category: category, Limit: 12}, false)
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if ctx.Err() != nil || !slices.ContainsFunc(lib.CatalogSources(), func(s CatalogSource) bool {
				return s.ID == src.ID && s.Revision == src.Revision && s.Browse
			}) {
				return
			}
			if err == nil {
				w.recordSpotlightCatalogCards("fallback:"+src.ID, src.ID, src.Revision, 2, page.Items[:min(12, len(page.Items))])
			}
		})
	}()
}
