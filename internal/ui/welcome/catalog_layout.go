package welcome

import (
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Parsed independently for each subscription. Mutations never enter the window's
// global registry: a hide in A must not erase the same preset item in B.
func resolveLibrarySlot(src CatalogSource, slot, tab string, preset []vfs.LibraryMutation) []vfs.LibraryMutation {
	if src.Schema.Layout == nil {
		return preset
	}
	registry := pluginui.NewSlotRegistry()
	builtins := make([]pluginui.BuiltinItem, 0, len(preset))
	values := map[string]vfs.LibraryMutation{}
	for _, m := range preset {
		values[m.ID] = m
		builtins = append(builtins, pluginui.BuiltinItem{ID: m.ID, AnchorID: "builtin:" + slot + "." + m.ID, Label: m.Label})
	}
	for _, m := range src.Schema.Layout.Slots[slot] {
		if len(m.Tabs) > 0 && !slices.Contains(m.Tabs, tab) {
			continue
		}
		if m.Placement.Position == "start" {
			m.Placement.Position = "first"
		}
		if m.Kind == "insert" {
			if _, exists := values[m.ID]; exists {
				continue
			}
			values[m.ID] = m
		}
		if m.Kind == "reorder" && (m.Placement.Position == "before" || m.Placement.Position == "after") && !slices.ContainsFunc(builtins, func(b pluginui.BuiltinItem) bool { return b.AnchorID == m.Placement.Anchor }) {
			continue
		}
		_ = registry.RegisterMutation(pluginui.SlotMutation{ID: m.ID, SlotID: slot, PluginID: src.Provider, Kind: pluginui.MutationKind(m.Kind), TargetAnchor: m.TargetAnchor, Placement: pluginui.Placement(m.Placement), OverflowPriority: m.OverflowPriority})
	}
	var out []vfs.LibraryMutation
	for _, r := range registry.ResolveSlot(slot, builtins, nil).Items {
		out = append(out, values[r.ID])
	}
	return out
}

func sourcePreset(src CatalogSource) string {
	if l := src.Schema.Layout; l != nil && l.Preset != "" {
		return l.Preset
	}
	return "media"
}

func sourceTabs(src CatalogSource) []vfs.LibraryMutation {
	var tabs []vfs.LibraryMutation
	preset := sourcePreset(src)
	for _, opt := range nativeLibraryTabs() {
		if preset == "empty" || opt.id != "all" && (preset == "minimal" || src.Schema.Catalog != nil && !slices.Contains(src.Schema.Catalog.Categories, opt.id)) {
			continue
		}
		tabs = append(tabs, vfs.LibraryMutation{ID: opt.id, Category: opt.id, Label: opt.label})
	}
	if src.Schema.Layout == nil {
		for _, c := range src.Schema.Categories {
			tabs = append(tabs, vfs.LibraryMutation{ID: c.ID, Category: "category:" + c.ID, Label: c.Label})
		}
	}
	tabs = resolveLibrarySlot(src, pluginui.SlotWelcomeLibraryTabs, "", tabs)
	return slices.DeleteFunc(tabs, func(tab vfs.LibraryMutation) bool {
		category, custom := strings.CutPrefix(tab.Category, "category:")
		return custom && hiddenDemoLibraryCategory(src.Provider, category)
	})
}

func sourceControls(src CatalogSource, tab string) []vfs.LibraryMutation {
	var fields []vfs.LibraryMutation
	preset := sourcePreset(src)
	if preset != "empty" {
		fields = append(fields, vfs.LibraryMutation{ID: "source", Field: "source", Label: i18n.T("welcome.catalog.source")})
	}
	if preset == "media" {
		controls := []string{"genre", "region", "decade", "year", "rating", "sort"}
		if src.ExternalOnly {
			controls = []string{"decade", "year", "sort"}
		}
		for _, id := range controls {
			fields = append(fields, vfs.LibraryMutation{ID: id, Field: id})
		}
	}
	if src.Schema.Layout == nil {
		for _, f := range src.Schema.Filters {
			fields = append(fields, vfs.LibraryMutation{ID: f.ID, Field: "filter:" + f.ID, Label: f.Label})
		}
	}
	return resolveLibrarySlot(src, pluginui.SlotWelcomeLibraryFilters, tab, fields)
}

func catalogTabKey(src CatalogSource, t vfs.LibraryMutation) string {
	if !strings.HasPrefix(t.Category, "category:") {
		return t.Category
	}
	if t.SharedKey != "" {
		return "shared:" + t.SharedKey
	}
	return pluginCategoryPrefix + src.Provider + "/" + t.ID
}

const indexScope = ":indexed"

type catalogBinding struct {
	source CatalogSource
	tab    vfs.LibraryMutation
}
type catalogLayout struct {
	options  []tvTabOption
	bindings map[string][]catalogBinding
	managed  map[string]bool
	local    bool
}

// Home-only providers are available to Home and detail sessions. They should
// never switch a local library into online mode or appear as a source facet.
func (w *WelcomeWindow) catalogSources() []CatalogSource {
	sources := w.allCatalogSources()
	homeOnly := func(s CatalogSource) bool { return s.Schema.Catalog != nil && s.Schema.Catalog.HomeOnly }
	if !slices.ContainsFunc(sources, homeOnly) {
		return sources
	}
	return slices.DeleteFunc(slices.Clone(sources), homeOnly)
}

func (w *WelcomeWindow) allCatalogSources() []CatalogSource {
	lib, ok := w.deps.Library.(CatalogLibrary)
	if !ok {
		return nil
	}
	w.pluginRev.Get()
	w.dataRev.Get()
	return lib.CatalogSources()
}

func sourceHasTabReorder(src CatalogSource) bool {
	if src.Schema.Layout == nil {
		return false
	}
	return slices.ContainsFunc(src.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryTabs], func(m vfs.LibraryMutation) bool {
		return m.Kind == "reorder"
	})
}

// Retain distinct raw category IDs in each shared tab. A display label is
// never a query key. Index-only sources without a layout keep their old tabs.
func buildCatalogLayout(sources []CatalogSource, all []MediaCard, configured []SourceItem, scope string) catalogLayout {
	out := catalogLayout{bindings: make(map[string][]catalogBinding), managed: map[string]bool{}}
	for _, src := range sources {
		out.managed[src.ID] = true
	}
	includeLocal := scope == "" || scope == indexScope || !out.managed[scope]
	var legacy []MediaCard
	if includeLocal {
		for i := range all {
			card := &all[i]
			if out.managed[card.SourceID] || (scope != "" && scope != indexScope && card.SourceID != scope) {
				continue
			}
			out.local = true
			if card.PluginLibrary != nil {
				legacy = append(legacy, *card)
			}
		}
		for _, src := range configured {
			if !out.managed[src.ID] && (scope == "" || scope == indexScope || src.ID == scope) {
				out.local = true
				break
			}
		}
	}
	native := nativeLibraryTabs()
	nativeMedia := native
	names := map[string]string{}
	// Prefer the configured source order, with the host snapshot as a
	// deterministic fallback for a subscription that was just enabled.
	if len(configured) > 0 && len(sources) > 1 {
		rank := make(map[string]int, len(configured))
		for i, item := range configured {
			rank[item.ID] = len(configured) - i
		}
		sources = slices.Clone(sources)
		slices.SortStableFunc(sources, func(a, b CatalogSource) int { return rank[b.ID] - rank[a.ID] })
	}
	hasReorder := false
	for _, src := range sources {
		if scope != "" && scope != src.ID && scope != indexScope {
			continue
		}
		if sourceHasTabReorder(src) {
			hasReorder = true
			break
		}
	}
	if !hasReorder {
		presentNative := make(map[string]bool, len(nativeMedia))
		var pluginOpts []tvTabOption
		if out.local || scope == indexScope {
			for _, o := range nativeMedia {
				presentNative[o.id] = true
			}
			pluginOpts = append(pluginOpts, pluginCategoryTabs(legacy, native)...)
		}
		for _, src := range sources {
			if scope != "" && scope != src.ID && scope != indexScope {
				continue
			}
			for _, t := range sourceTabs(src) {
				key := catalogTabKey(src, t)
				if slices.ContainsFunc(nativeMedia, func(o tvTabOption) bool { return o.id == key }) {
					presentNative[key] = true
				} else if !slices.ContainsFunc(pluginOpts, func(o tvTabOption) bool { return o.id == key }) {
					pluginOpts = append(pluginOpts, tvTabOption{id: key, label: t.Label})
					names[key] = src.Name
				}
				if !slices.ContainsFunc(out.bindings[key], func(b catalogBinding) bool { return b.source.ID == src.ID }) {
					out.bindings[key] = append(out.bindings[key], catalogBinding{src, t})
				}
			}
			// The library's aggregate entry can still reach a source without its own All tab.
			if !slices.ContainsFunc(out.bindings["all"], func(b catalogBinding) bool { return b.source.ID == src.ID }) {
				out.bindings["all"] = append(out.bindings["all"], catalogBinding{src, vfs.LibraryMutation{ID: "all", Category: "all"}})
			}
		}
		for _, o := range nativeMedia {
			if presentNative[o.id] {
				out.options = append(out.options, o)
			}
		}
		out.options = append(out.options, pluginOpts...)
	} else {
		if out.local || scope == indexScope {
			out.options = append(slices.Clone(nativeMedia), pluginCategoryTabs(legacy, native)...)
		}
		for _, src := range sources {
			if scope != "" && scope != src.ID && scope != indexScope {
				continue
			}
			tabs := sourceTabs(src)
			for index, t := range tabs {
				key := catalogTabKey(src, t)
				if !slices.ContainsFunc(out.options, func(o tvTabOption) bool { return o.id == key }) {
					// A later source contributes new controls between existing anchors.
					// It cannot reorder an earlier source's already visible controls.
					at := len(out.options)
					for _, next := range tabs[index+1:] {
						following := catalogTabKey(src, next)
						if j := slices.IndexFunc(out.options, func(o tvTabOption) bool { return o.id == following }); j >= 0 {
							at = j
							break
						}
					}
					if at == len(out.options) && t.Placement.Position == "after" {
						after := strings.TrimPrefix(t.Placement.Anchor, "builtin:welcome.library.tabs.")
						if j := slices.IndexFunc(out.options, func(o tvTabOption) bool { return o.id == after }); j >= 0 {
							for k := j + 1; k < len(out.options); k++ {
								if slices.ContainsFunc(native, func(o tvTabOption) bool { return o.id == out.options[k].id }) {
									at = k
									break
								}
							}
						}
					}
					out.options = slices.Insert(out.options, at, tvTabOption{id: key, label: t.Label})
					names[key] = src.Name
				}
				if !slices.ContainsFunc(out.bindings[key], func(b catalogBinding) bool { return b.source.ID == src.ID }) {
					out.bindings[key] = append(out.bindings[key], catalogBinding{src, t})
				}
			}
			// The library's aggregate entry can still reach a source without its own All tab.
			if !slices.ContainsFunc(out.bindings["all"], func(b catalogBinding) bool { return b.source.ID == src.ID }) {
				out.bindings["all"] = append(out.bindings["all"], catalogBinding{src, vfs.LibraryMutation{ID: "all", Category: "all"}})
			}
		}
	}
	if len(out.options) == 0 {
		out.options = append(out.options, native[0])
	}
	counts := map[string]int{}
	for _, o := range out.options {
		counts[o.label]++
	}
	for i, o := range out.options {
		if counts[o.label] > 1 && names[o.id] != "" {
			out.options[i].label += " · " + names[o.id]
		}
	}
	return out
}

func (w *WelcomeWindow) libraryTabs() catalogLayout {
	all := w.cachedCategoryMedia(w.dataRev.Get(), CategoryAll)
	if src := w.catalogSources(); len(src) != 0 || w.catalogScope.Get() != "" {
		return buildCatalogLayout(src, all, w.sources(), w.catalogScope.Get())
	}
	native := nativeLibraryTabs()
	opts := slices.Clone(native)
	opts = append(opts, pluginCategoryTabs(all, native)...)
	return catalogLayout{options: opts}
}

func (w *WelcomeWindow) selectLibraryTab(id string) {
	w.resetLibraryFilters()
	w.catalogOrder.Set("")
	w.libraryFacetExpanded.Set(nil)
	w.libraryCategory.Set(LibraryCategory(id))
}

type catalogControl struct {
	vfs.LibraryMutation
	key, owner string
}

func privateControlKey(src, raw string) string { return src + "\x00" + raw }

func (l catalogLayout) controls(cat LibraryCategory) []catalogControl {
	var out []catalogControl
	seen := map[string]bool{}
	add := func(src CatalogSource, m vfs.LibraryMutation) {
		key := m.Field
		if raw, ok := strings.CutPrefix(key, "filter:"); ok {
			key = privateControlKey(src.ID, raw)
			if len(l.bindings[string(cat)]) > 1 || l.local {
				m.Label += " · " + src.Name
			}
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, catalogControl{m, key, src.ID})
		}
	}
	if l.local && !strings.HasPrefix(string(cat), "shared:") && (!strings.HasPrefix(string(cat), pluginCategoryPrefix) || len(l.bindings[string(cat)]) == 0) {
		for _, m := range sourceControls(CatalogSource{}, string(cat)) {
			add(CatalogSource{}, m)
		}
	}
	for _, b := range l.bindings[string(cat)] {
		for _, m := range sourceControls(b.source, b.tab.ID) {
			add(b.source, m)
		}
	}
	return out
}

func (w *WelcomeWindow) sourceOptions(sources []CatalogSource) []libraryFacetOption {
	opts := []libraryFacetOption{{indexScope, i18n.T("welcome.catalog.indexedOnly")}}
	seen := map[string]bool{}
	for _, src := range w.sources() {
		seen[src.ID] = true
		name := src.Name
		if src.Kind.IsStreaming() {
			name += " ↗"
		}
		opts = append(opts, libraryFacetOption{src.ID, name})
	}
	for _, src := range sources {
		if !seen[src.ID] {
			opts = append(opts, libraryFacetOption{src.ID, src.Name})
		}
	}
	return opts
}

func catalogSortOptions(sources []catalogBinding, scope string) []libraryFacetOption {
	opts := []libraryFacetOption{{string(SortRecentlyAdded), i18n.T("welcome.library.sortAdded")}, {string(SortYear), i18n.T("welcome.library.sortYear")}, {string(SortRating), i18n.T("welcome.library.sortRating")}, {string(SortTitle), i18n.T("welcome.library.sortTitle")}}
	for _, src := range sources {
		if scope == src.source.ID && src.source.Schema.Catalog != nil {
			if src.source.ExternalOnly {
				opts = slices.DeleteFunc(opts, func(o libraryFacetOption) bool {
					return o.value == string(SortRecentlyAdded) || o.value == string(SortRating)
				})
			}
			for _, s := range src.source.Schema.Catalog.Sorts {
				if strings.HasPrefix(s.ID, "sort:") {
					opts = append(opts, libraryFacetOption{s.ID, firstNonEmptyStr(s.Label, s.ID)})
				}
			}
		}
	}
	return opts
}

// Legacy declarations are materialized by the scanner. Keep their filters when
// a separate, catalog-capable plugin is enabled in the same library.
func (l catalogLayout) legacyControls(cards []MediaCard) []catalogControl {
	if !l.local {
		return nil
	}
	var out []catalogControl
	seen := map[string]bool{}
	for i := range cards {
		c := &cards[i]
		if c.PluginLibrary == nil || l.managed[c.SourceID] {
			continue
		}
		for _, f := range c.PluginLibrary.Filters {
			key := privateControlKey(c.SourceID, f.ID)
			if seen[key] || isHiddenTechnicalFacet(libraryFacet{key: f.ID, label: f.Label}) {
				continue
			}
			seen[key] = true
			label := f.Label
			if name := firstNonEmptyStr(c.SourceName, c.PluginLibrary.Name); name != "" {
				label += " · " + name
			}
			out = append(out, catalogControl{LibraryMutation: vfs.LibraryMutation{ID: f.ID, Field: "filter:" + f.ID, Label: label}, key: key, owner: c.SourceID})
		}
	}
	return out
}
