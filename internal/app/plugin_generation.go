package app

import (
	"cmp"
	"maps"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Render, patch and stage updates are not disposable JS registrations. Track
// their latest values per live instance instead of retaining one callback per
// frame. The factory's overlay is disposed exactly once on instance close.
type pluginLayer struct {
	id, label, appearanceKey string
	trees                    map[string]*pluginui.SDUINode
	stages                   map[*pluginui.StageState]*stageLayer
}

type stageLayer struct {
	setters  map[string]func()
	comments []pluginui.DanmakuComment
}

func (h *pluginHostsV2) newLayer(id, label string) func() {
	layer := &pluginLayer{appearanceKey: id + "/" + plugin.NewTraceID(), id: id, label: cmp.Or(label, "global"), trees: map[string]*pluginui.SDUINode{}, stages: map[*pluginui.StageState]*stageLayer{}}
	h.layerMu.Lock()
	h.layers = append(h.layers, layer)
	h.layerMu.Unlock()
	return func() { h.onUI(func() { h.retire(layer) }) }
}

func (h *pluginHostsV2) layer(c plugin.HostCall) *pluginLayer {
	for _, l := range slices.Backward(h.layers) {
		if l.id == c.PluginID && l.label == c.Instance {
			return l
		}
	}
	return nil
}

func (h *pluginHostsV2) stageLayer(c plugin.HostCall, st *pluginui.StageState) *stageLayer {
	l := h.layer(c)
	if l == nil {
		return nil
	}
	if l.stages[st] == nil {
		l.stages[st] = &stageLayer{setters: map[string]func(){}}
	}
	return l.stages[st]
}

func (h *pluginHostsV2) rememberStage(c plugin.HostCall, st *pluginui.StageState, key string, apply func()) {
	h.layerMu.Lock()
	defer h.layerMu.Unlock()
	if l := h.stageLayer(c, st); l != nil {
		l.setters[key] = apply
	}
	h.onUI(apply)
}

func (h *pluginHostsV2) rememberComments(c plugin.HostCall, st *pluginui.StageState, comments []pluginui.DanmakuComment, replace bool) {
	h.layerMu.Lock()
	defer h.layerMu.Unlock()
	if l := h.stageLayer(c, st); l != nil {
		if replace {
			l.comments = comments
		} else {
			l.comments = append(l.comments, comments...)
		}
	}
	if replace {
		st.Danmaku().LoadTrack(c.PluginID, comments)
	} else {
		st.Danmaku().Push(c.PluginID, comments)
	}
	// A paused player emits no new snapshots to redraw the overlay.
	h.onUI(st.InvalidateDanmaku)
}

func (h *pluginHostsV2) retire(old *pluginLayer) {
	h.layerMu.Lock()
	next := h.layer(plugin.HostCall{PluginID: old.id, Instance: old.label})
	if old.label == "global" && next != nil && next != old {
		// The new manifest (including its WebView permissions) is now
		// published. Rollbacks leave the previous native pages in place.
		defer h.refreshWebViews(old.id)
	}
	defer h.layerMu.Unlock()
	h.layers = slices.DeleteFunc(h.layers, func(l *pluginLayer) bool { return l == old })
	// Different player instances and hot reload generations may overlap.
	h.a.PluginThemes.UnregisterPlugin(old.appearanceKey)
	// Keep the same reactive surface when another generation renders it.
	// Closing one player must not detach surfaces used in other windows.
	trees := make(map[string]*pluginui.SDUINode)
	for _, l := range h.layers {
		if l.id == old.id {
			maps.Copy(trees, l.trees)
		}
	}
	for id := range old.trees {
		if trees[id] == nil {
			h.a.PluginSDUI.UnregisterSurface(old.id, id)
		}
	}
	if len(old.trees) > 0 {
		for id, t := range trees {
			_ = h.a.PluginSDUI.Render(old.id, id, t)
		}
		h.requestFrame()
	}
	for st, prev := range old.stages {
		st.UnregisterPlugin(old.id)
		if prev.setters["danmaku.setConfig:default"] != nil {
			st.Danmaku().SetConfig(pluginui.DefaultDanmakuConfig())
		}
	}
	for _, l := range h.layers {
		if l.id != old.id {
			continue
		}
		for st := range old.stages {
			if curr := l.stages[st]; curr != nil {
				for _, apply := range curr.setters {
					apply()
				}
				st.Danmaku().Push(l.id, curr.comments)
			}
		}
	}
}
