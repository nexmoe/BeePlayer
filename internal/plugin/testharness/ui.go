package testharness

import (
	"context"
	"fmt"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// StaticMutations supplies the same normalization to the offline checker and
// the test host. Slot validity, protected chrome and ordering belong to the registry.
func StaticMutations(m plugin.Manifest) []pluginui.SlotMutation {
	c := m.Contributes
	var out []pluginui.SlotMutation
	add := func(slot string, items []plugin.Contribution) {
		for _, v := range items {
			id := v.ID
			if id == "" {
				id = v.Name
			}
			target := v.Slot
			if target == "" {
				target = v.SlotID
			}
			if target == "" {
				target = slot
			}
			kind := pluginui.MutationKind(v.Kind)
			if kind == "" {
				kind = pluginui.MutationInsert
			}
			p := pluginui.Placement{Position: v.Placement.Position, Anchor: v.Placement.Anchor, Priority: v.Placement.Priority, Group: v.Placement.Group}
			if p.Anchor == "" {
				p.Anchor = v.Anchor
			}
			if v.TargetAnchor == "" && (kind == pluginui.MutationHide || kind == pluginui.MutationAugment || kind == pluginui.MutationReplace) {
				v.TargetAnchor = p.Anchor
			}
			out = append(out, pluginui.SlotMutation{
				PluginID: m.Identifier, ID: id, SlotID: target, Kind: kind, Placement: p,
				TargetAnchor: v.TargetAnchor, OverflowPriority: v.OverflowPriority, When: v.When,
				Surface: pluginui.SurfaceSpec{
					Mode: pluginui.SurfaceMode(v.Surface.Mode), SurfaceID: v.Surface.ID, Entry: v.Surface.Entry,
					Title: v.Title, Icon: v.Icon, Route: v.Route, Action: v.Command, Group: v.Group, TopLevel: v.TopLevel,
				},
			})
		}
	}
	add(pluginui.SlotWelcomeSidebarNav, c.WelcomeNav)
	add(pluginui.SlotWelcomeHomeSections, c.WelcomeHomeSections)
	add(pluginui.SlotMainSidebarTabs, c.MainSidebarTabs)
	add(pluginui.SlotMainOSCRight, c.OSCControls)
	add(pluginui.SlotSettingsPages, c.SettingsPages)
	add("", c.SlotMutations)
	return out
}

type mockWelcome struct {
	slots     *pluginui.SlotRegistry
	store     *pluginui.SDUISurfaceStore
	themes    *pluginui.ThemeManager
	mu        sync.Mutex
	callbacks map[string]plugin.HostCallback
	mounted   map[string]bool
	routes    []string
}

func (w *mockWelcome) Route(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch c.Method {
	case "routes.pop", "routes.popRoute":
		if len(w.routes) > 0 {
			w.routes = w.routes[:len(w.routes)-1]
		}
	case "routes.navigate", "routes.push", "routes.pushRoute":
		w.routes = append(w.routes, str(c.Args, 0))
	}
	return plugin.HostResult{}, nil
}

func (w *mockWelcome) UI(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	a := c.Args
	var result plugin.HostResult
	switch c.Method {
	case "ui.getLayout":
		if w.themes == nil {
			return plugin.HostResult{Value: pluginui.Layout{}}, nil
		}
		return plugin.HostResult{Value: w.themes.Layout()}, nil
	case "ui.setLayout":
		if len(a) == 0 {
			return result, fmt.Errorf("missing layout argument")
		}
		var layout pluginui.Layout
		if e := convert(a[0], &layout); e != nil {
			return result, e
		}
		return result, w.themes.SetLayout(c.PluginID, layout)
	case "ui.resetLayout":
		if w.themes != nil {
			w.themes.ClearLayout(c.PluginID)
		}
		return result, nil
	}
	id := str(a, 0)
	if len(a) == 0 {
		return result, fmt.Errorf("missing UI arguments")
	}
	switch c.Method {
	case "ui.render":
		var root pluginui.SDUINode
		if e := convert(a[len(a)-1], &root); e != nil {
			return result, e
		}
		if spec, ok := pluginui.LookupSlotSpec(id); ok && spec.AllowsKind(pluginui.MutationInsert) {
			if err := w.slots.RegisterMutation(pluginui.SlotMutation{PluginID: c.PluginID, SlotID: id, ID: id, Kind: pluginui.MutationInsert, Surface: pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeSDUI, SurfaceID: id}}); err != nil {
				return result, err
			}
		}
		return result, w.store.Render(c.PluginID, id, &root)
	case "ui.patch":
		var ops []pluginui.SDUIPatchOp
		if e := convert(a[len(a)-1], &ops); e != nil {
			return result, e
		}
		return result, w.store.Patch(c.PluginID, id, ops)
	case "ui.removeSlot":
		w.slots.UnregisterMutation(c.PluginID, id)
	case "ui.registerSurface", "ui.mount", "ui.modifySlot":
		if c.Method != "ui.registerSurface" {
			var v plugin.Contribution
			if _, ok := a[len(a)-1].(map[string]any); ok {
				if e := convert(a[len(a)-1], &v); e != nil {
					return result, e
				}
			}
			if v.ID == "" {
				v.ID = str(a, 1)
			}
			if v.ID == "" {
				v.ID = id
			}
			if id != "" {
				v.Slot = id
			}
			mutation := StaticMutations(plugin.Manifest{Identifier: c.PluginID, Contributes: plugin.Contributes{SlotMutations: []plugin.Contribution{v}}})[0]
			if err := w.slots.RegisterMutation(mutation); err != nil {
				return result, err
			}
			id = mutation.ID
			if node, ok := a[len(a)-1].(map[string]any); ok && node["type"] != nil {
				var tree pluginui.SDUINode
				if err := convert(node, &tree); err != nil {
					return result, err
				}
				if err := w.store.Render(c.PluginID, id, &tree); err != nil {
					return result, err
				}
			}
		}
		cb := c.Callbacks[fmt.Sprint(len(a)-1)]
		w.mu.Lock()
		w.callbacks[id] = cb
		w.mu.Unlock()
		result.Release = func() {
			w.mu.Lock()
			delete(w.callbacks, id)
			delete(w.mounted, id)
			w.mu.Unlock()
			if c.Method != "ui.registerSurface" {
				w.slots.UnregisterMutation(c.PluginID, id)
			}
		}
	}
	return result, nil
}

// MyGo's tester owns process-wide frame state. Run one frame at a time,
// releasing the lock before entering a plugin callback on its own event loop.
var frameMu sync.Mutex

func draw(surface *pluginui.SDUISurface, id string, action string) (text string, ev pluginui.ActionEvent, err error) {
	frameMu.Lock()
	defer frameMu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("SDUI frame: %v", r)
		}
	}()
	style := pluginui.SurfaceStyleCinema
	if strings.HasPrefix(id, "welcome") || strings.HasPrefix(id, "settings") {
		style = pluginui.SurfaceStyleStudio
	}
	ctx := pluginui.RenderContext{VisualStyle: style, OnAction: func(e pluginui.ActionEvent) { ev = e }, OnError: func(e error, _, _ string) { err = e }}
	tt := ui.NewTester(func() {
		ui.Themed(studio.DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { pluginui.RenderSDUI(surface, ctx) })
	}, 900, 720)
	defer tt.Close()
	tt.Frame()
	if err != nil {
		return
	}
	if action != "" {
		label := actionLabel(surface.Tree(), action)
		if label == "" {
			return "", ev, fmt.Errorf("no clickable control for %q", action)
		}
		if e := tt.Click(label); e != nil {
			return "", ev, e
		}
		tt.Frame()
		if ev.Action != action {
			return "", ev, fmt.Errorf("click %q emitted %q, expected %q", label, ev.Action, action)
		}
	}
	text = strings.Join(tt.Texts(), "\n")
	return
}

func actionLabel(n *pluginui.SDUINode, action string) string {
	if n == nil {
		return ""
	}
	for _, key := range []string{"onClick", "onChange", "onSubmit"} {
		a := n.Props[key]
		if m, ok := a.(map[string]any); ok {
			a = m["action"]
		}
		if a == action {
			for _, k := range []string{"label", "text", "title", "name", "icon", "tooltip"} {
				if label, _ := n.Props[k].(string); label != "" {
					return label
				}
			}
			return n.Key
		}
	}
	for _, ch := range n.Children {
		if label := actionLabel(ch, action); label != "" {
			return label
		}
	}
	return ""
}

func (h *hosts) render(id string, click map[string]any) (any, error) {
	w := h.welcome
	w.mu.Lock()
	cb := w.callbacks[id]
	mounted := w.mounted[id]
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), h.timeout)
	defer cancel()
	if !mounted && cb != nil {
		if _, err := cb(ctx, map[string]any{"type": "mount"}); err != nil {
			return nil, err
		}
		w.mu.Lock()
		w.mounted[id] = true
		w.mu.Unlock()
	}
	surface, ok := w.store.Get(h.manifest.Identifier, id)
	if !ok {
		return nil, fmt.Errorf("surface %q was not rendered", id)
	}
	action, _ := click["action"].(string)
	if click != nil && action == "" {
		return nil, fmt.Errorf("click requires an action")
	}
	text, ev, err := draw(surface, id, action)
	if err != nil {
		return nil, err
	}
	if action != "" {
		if cb == nil {
			return nil, fmt.Errorf("no action handler for %q", id)
		}
		for k, v := range ev.Payload {
			click[k] = v
		}
		click["traceId"] = ev.TraceID
		if _, err = cb(ctx, click); err != nil {
			return nil, err
		}
		if _, err = h.inst.Eval("void 0"); err != nil {
			return nil, err
		}
		text, _, err = draw(surface, id, "")
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"root": surface.Tree(), "text": text, "event": ev}, nil
}
