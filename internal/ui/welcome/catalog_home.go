package welcome

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type catalogHomeSection struct {
	source, sourceName, category, title string
	revision                            uint64
	ranking                             bool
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
	for _, src := range w.catalogSources() {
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

// Limit the first read to a single shelf. The shared catalog coordinator handles
// coalescing, timeouts, the per-source cache and global concurrency.
func (w *WelcomeWindow) renderCatalogHomeSection(viewCtx context.Context, key string, row catalogHomeSection, colors func() studio.Colors) {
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
			page, err := lib.CatalogPage(ctx, row.source, vfs.CatalogQueryRequest{Category: row.category, Limit: limit}, refresh)
			if ctx.Err() != nil {
				return
			}
			w.poster.postIfBound(func() {
				if ctx.Err() != nil || !slices.ContainsFunc(lib.CatalogSources(), func(src CatalogSource) bool {
					return src.ID == row.source && src.Revision == row.revision && src.Browse
				}) {
					return
				}
				state.Set(&result{cards: page.Items[:min(limit, len(page.Items))], err: err})
			})
		}()
	}
	load(false)
	ui.Dynamic(func() {
		data := state.Get()
		if data != nil && data.err == nil && len(data.cards) == 0 {
			return
		}
		ui.Column().Label("Home Catalog "+key).Style(s.Width(s.Fill), s.Gap(14),
			s.Dynamic(func() s.Attr { return s.Padding(0, currentPagePadX()) }),
		).Children(func() {
			if data != nil && data.err != nil {
				w.sectionHeader(row.title, 0, welcomeText("Retry", "重试"), func() { load(true) }, colors)
				ui.Text(welcomeText("Could not load this section", "此栏目加载失败")).Style(s.FontSize(13),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
				return
			}
			w.sectionHeader(row.title, 0, "", nil, colors)
			w.renderHorizontalShelf(horizontalShelfOpts{key: key, label: "Home Catalog Row " + key, gap: 16, stepPx: 492, arrowTop: 94}, colors, func() {
				if data == nil {
					for range limit {
						ui.Box().Style(s.NoShrink(true), s.Radius(10), s.Dynamic(func() s.Attr {
							width := float32(148)
							if isCompactLayout() {
								width = 124
							}
							return s.Of(s.Width(width), s.Height(width*1.5), s.Background(colors().HoverBg))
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
