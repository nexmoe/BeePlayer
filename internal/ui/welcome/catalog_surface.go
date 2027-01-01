package welcome

import (
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type tabSurface func(tvTabOption, func() studio.Colors, func())

func (w *WelcomeWindow) catalogTabSurface(l catalogLayout) tabSurface {
	return func(opt tvTabOption, colors func() studio.Colors, fallback func()) {
		b := l.bindings[opt.id]
		if len(b) == 1 && b[0].tab.Surface != nil && (!l.local || strings.HasPrefix(b[0].tab.Category, "category:")) {
			ui.Dynamic(func() {
				w.pluginRev.Get()
				w.renderCatalogSurface(b[0].source, b[0].tab.Surface.Entry, opt.label, "", nil, func(string) { w.selectLibraryTab(opt.id) }, colors, fallback)
			})
			return
		}
		fallback()
	}
}

// A library surface cannot trigger arbitrary plugin actions, change a different
// field or read options for another subscription. Bind on an isolated clone
// so select widgets for two instances cannot share state in the SDUI store.
func (w *WelcomeWindow) renderCatalogSurface(src CatalogSource, entry, label, selected string, choices []libraryFacetOption, choose func(string), colors func() studio.Colors, fallback func()) {
	encoded, _, _ := strings.Cut(src.Provider, "/")
	id, err := url.PathUnescape(encoded)
	if err != nil || id == "" {
		fallback()
		return
	}
	surf, ok := w.resolveSDUISurface(id, entry)
	if !ok {
		fallback()
		return
	}
	surf.VersionSignal().Get()
	snap := surf.Snapshot()
	if snap.LastError != "" || snap.Tree == nil || treeHasPanicProp(snap.Tree) {
		fallback()
		return
	}

	var bind func(*pluginui.SDUINode)
	bind = func(n *pluginui.SDUINode) {
		if n.Props == nil {
			n.Props = map[string]any{}
		}
		if n.Props["label"] == "$label" {
			n.Props["label"] = label
		}
		if n.Props["text"] == "$label" {
			n.Props["text"] = label
		}
		if (n.Type == "select" || n.Type == "segmented") && choices != nil {
			options := []any{map[string]any{"value": "", "label": i18n.T("welcome.library.filterAll")}}
			for _, o := range choices {
				options = append(options, map[string]any{"label": o.label, "value": o.value})
			}
			n.Props["options"], n.Props["value"], n.Props["onChange"] = options, selected, "setFilter"
		}
		for _, child := range n.Children {
			bind(child)
		}
	}
	bind(snap.Tree)
	if err := pluginui.ValidateSDUITree(snap.Tree, pluginui.MaxSDUINodes); err != nil {
		fallback()
		return
	}

	rctx := w.sduiRenderContext(colors, id, entry, nil)
	rctx.OnError = nil
	rctx.OnAction = func(ev pluginui.ActionEvent) {
		if choices == nil && ev.Action == "selectTab" {
			choose("")
			return
		}
		v, ok := ev.Payload["value"].(string)
		if choices != nil && ev.Action == "setFilter" && ok && (v == "" || slices.ContainsFunc(choices, func(o libraryFacetOption) bool { return o.value == v })) {
			choose(v)
		}
	}
	ui.Errored(func(error, func()) { fallback() }, func() { pluginui.RenderSDUINode(id, entry, snap.Tree, rctx) })
}
