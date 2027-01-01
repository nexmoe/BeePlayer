package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

// A registration is owned by one JS instance (or by a static manifest).
// The manager starts a replacement before retiring the previous generation.
// Release by identity so closing either generation preserves the other.
type pluginBinding struct {
	kind, key string
	call      plugin.HostCall
	data      any
	invoke    plugin.HostCallback
	onRemove  func()
}

type pluginHostsV2 struct {
	a            *Application
	mu           sync.RWMutex
	updates      sync.WaitGroup
	nativeReady  atomic.Bool
	dark         atomic.Bool
	framePending atomic.Bool
	headlessMu   sync.Mutex
	surfaceMu    sync.Mutex
	layerMu      sync.Mutex
	layers       []*pluginLayer
	bindings     []*pluginBinding
	stages       map[string]*pluginui.StageState
	native       map[string]*mygo.Window
	ctx          context.Context
	cancel       context.CancelFunc
	off          []func()
}

func (a *Application) initPluginUI() {
	a.PluginSlots = pluginui.NewSlotRegistry()
	a.PluginSDUI = pluginui.NewSDUISurfaceStore()
	// No native dispatcher exists during restore or headless operation.
	a.PluginSDUI.SetBatchInterval(0)
	a.PluginSurfaces = pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{})
	a.PluginThemes = pluginui.NewThemeManager()
	a.PluginDevTools = make(map[string]*windows.PluginDevToolWindow)
	ctx, cancel := context.WithCancel(context.Background())
	h := &pluginHostsV2{a: a, stages: map[string]*pluginui.StageState{}, native: map[string]*mygo.Window{}, ctx: ctx, cancel: cancel}
	a.pluginHosts = h
	a.PluginWindows = pluginui.NewWindowManager(h.createWindow)
	h.bindPluginAppearance()
	h.off = append(h.off, a.PluginThemes.Subscribe(h.themeChanged))
}

func (h *pluginHostsV2) stop() {
	h.cancel()
	h.updates.Wait()
	h.a.PluginSDUI.Flush()
	for _, off := range h.off {
		off()
	}
	for _, w := range h.a.PluginDevTools {
		w.Close()
	}
}

func (h *pluginHostsV2) wire(o *plugin.InstanceOptions) {
	o.ExtensionVersions = h.a.extensionInventory()
	o.RequestCapability = h.requestCapability
	o.ReviewPermissions = h.reviewPermissions
	o.Static = h
	o.UI = h
	o.Windows = h
	o.Stage = h
	o.Theme = h
	o.Commands = h
	o.Routes = h
	o.App = h
	o.Playback = h
	o.Secrets = h
	o.LibraryV2 = h
	o.Transcript = h
	o.Downloads = h
	o.Shaders = h
	o.ExtMan = h
	o.Agent = h
	o.VFS = h
}

func (h *pluginHostsV2) register(b *pluginBinding, changed func()) func() {
	h.mu.Lock()
	b.onRemove = changed
	h.bindings = append(h.bindings, b)
	h.mu.Unlock()
	return func() { h.remove(b) }
}

func (h *pluginHostsV2) remove(b *pluginBinding) {
	h.mu.Lock()
	i := slices.Index(h.bindings, b)
	if i >= 0 {
		h.bindings = slices.Delete(h.bindings, i, i+1)
	}
	h.mu.Unlock()
	if i >= 0 && b.onRemove != nil {
		b.onRemove()
	}
}

func (h *pluginHostsV2) list(id, kind string) []*pluginBinding {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*pluginBinding
	for _, b := range h.bindings {
		if (id == "" || b.call.PluginID == id) && b.kind == kind {
			out = append(out, b)
		}
	}
	return out
}

func (h *pluginHostsV2) find(id, kind, key, instance string) *pluginBinding {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var global *pluginBinding
	for _, b := range slices.Backward(h.bindings) {
		if b.call.PluginID != id || b.kind != kind || b.key != key {
			continue
		}
		if b.call.Instance == instance {
			return b
		}
		if b.call.Instance == "global" && global == nil {
			global = b
		}
	}
	return global
}

func (h *pluginHostsV2) managed(id string) *plugin.ManagedPlugin {
	for _, p := range h.a.Plugins.Plugins() {
		if p.Manifest.Identifier == id {
			return p
		}
	}
	return nil
}

func arg(c plugin.HostCall, n int) any {
	if n >= len(c.Args) {
		return nil
	}
	return c.Args[n]
}

func str(v any) string            { s, _ := v.(string); return s }
func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func decode(v, dst any) error {
	if v == nil {
		return fs.ErrInvalid
	}
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, dst)
}

func result(v any, err error) (plugin.HostResult, error) { return plugin.HostResult{Value: v}, err }
func callback(c plugin.HostCall, keys ...string) plugin.HostCallback {
	for _, k := range keys {
		if fn := c.Callbacks[k]; fn != nil {
			return fn
		}
	}
	return nil
}

func (h *pluginHostsV2) bind(c plugin.HostCall, kind, key string, fn plugin.HostCallback, data any) (plugin.HostResult, error) {
	if key == "" || fn == nil {
		return result(nil, fmt.Errorf("%s requires an id and callback", c.Method))
	}
	return plugin.HostResult{Release: h.register(&pluginBinding{kind: kind, key: key, call: c, invoke: fn, data: data}, nil)}, nil
}

func (h *pluginHostsV2) report(c plugin.HostCall, source, code, msg string) {
	level := "error"
	if code == "" {
		level = "debug"
	}
	h.a.Plugins.Record(plugin.DiagRecord{PluginID: c.PluginID, Instance: c.Instance, TraceID: c.TraceID, Level: level, Source: source, Code: code, Msg: msg, Hint: plugin.Hint(code)})
}

func (h *pluginHostsV2) RegisterStatic(m plugin.Manifest) (release func(), err error) {
	id := m.Identifier
	call := plugin.HostCall{PluginID: id, Instance: "static", TraceID: plugin.NewTraceID()}
	var offs []func()
	release = func() {
		for _, off := range slices.Backward(offs) {
			off()
		}
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	// Schema-only plugins have no slot revision to invalidate the page index.
	if m.SettingsSchema != nil {
		refresh := func() {
			h.onUI(func() {
				if !h.a.closing.Load() && h.a.SettingsWindow != nil {
					h.a.SettingsWindow.Plugins().RefreshInstalled()
				}
			})
		}
		refresh()
		offs = append(offs, refresh)
	}
	offs = append(offs, h.register(&pluginBinding{kind: "manifest", key: id, call: call, data: plugin.NewLocalizer(m.I18n, func(name string) ([]byte, error) { return h.asset(id, name) })}, func() {
		if len(h.list(id, "manifest")) == 0 {
			h.cleanup(id)
		}
	}))
	c := m.Contributes
	for _, group := range []struct {
		slot  string
		items []plugin.Contribution
	}{
		{pluginui.SlotWelcomeSidebarNav, c.WelcomeNav}, {pluginui.SlotWelcomeHomeSections, c.WelcomeHomeSections},
		{pluginui.SlotMainSidebarTabs, c.MainSidebarTabs}, {pluginui.SlotMainOSCRight, c.OSCControls},
		{pluginui.SlotMenuPlugin, c.Commands}, {pluginui.SlotSettingsPages, c.SettingsPages}, {"", c.SlotMutations},
	} {
		for _, item := range group.items {
			key := cmp.Or(item.ID, item.Name)
			slot := cmp.Or(item.SlotID, item.Slot, group.slot)
			spec := pluginui.SurfaceSpec{SurfaceID: cmp.Or(item.Surface.ID, key), Mode: pluginui.SurfaceMode(item.Surface.Mode), Entry: item.Surface.Entry, Route: item.Route, Title: cmp.Or(item.Title, item.Label, key), Group: item.Group, Icon: item.Icon, TopLevel: item.TopLevel, Action: item.Command}
			if group.slot == pluginui.SlotMenuPlugin {
				slot = group.slot
				spec.Action = key
				spec.Meta = map[string]any{"accelerator": item.DefaultShortcut}
			}
			if spec.Mode == "" {
				spec.Mode = pluginui.SurfaceModeSDUI
				if spec.Action != "" || group.slot == pluginui.SlotMainOSCRight {
					spec.Mode = pluginui.SurfaceModeAction
				}
			}
			kind := pluginui.MutationInsert
			// Only slotMutations are checked for ui-modify by the manifest validator.
			if group.slot == "" && item.Kind != "" {
				kind = pluginui.MutationKind(item.Kind)
			}
			mut := pluginui.SlotMutation{PluginID: id, ID: key, SlotID: slot, Kind: kind, Surface: spec, When: item.When, OverflowPriority: item.OverflowPriority, TargetAnchor: item.TargetAnchor, Placement: pluginui.Placement{Position: item.Placement.Position, Anchor: cmp.Or(item.Placement.Anchor, item.Anchor), Priority: item.Placement.Priority, Group: item.Placement.Group}}
			if kind == pluginui.MutationHide || kind == pluginui.MutationReorder {
				mut.TargetAnchor = cmp.Or(item.TargetAnchor, item.Anchor)
			}
			off, e := h.addSlot(call, mut)
			if e != nil {
				return release, e
			}
			offs = append(offs, off)
		}
	}
	for _, t := range c.Themes {
		preset := pluginui.ThemePreset{PluginID: id, ID: cmp.Or(t.ID, t.Name), Label: cmp.Or(t.Label, t.Title, t.Name, t.ID), Base: t.Base, Tokens: t.Tokens, Layout: t.Layout}
		if t.File != "" {
			file, e := h.asset(id, t.File)
			if e != nil {
				return release, e
			}
			preset.Tokens, e = pluginui.DecodeThemeTokens(file, t.Tokens)
			if e != nil {
				return release, e
			}
		}
		off, e := h.addTheme(call, preset)
		if e != nil {
			return release, e
		}
		offs = append(offs, off)
	}
	for _, skill := range c.AgentSkills {
		offs = append(offs, h.register(&pluginBinding{kind: "skill", key: cmp.Or(skill.Name, skill.ID), call: call, data: skill}, nil))
	}
	return release, nil
}

func (h *pluginHostsV2) asset(id, name string) ([]byte, error) {
	p := h.managed(id)
	if p == nil {
		return nil, fs.ErrNotExist
	}
	return p.ReadAsset(strings.TrimPrefix(name, "@plugin/"))
}

func (h *pluginHostsV2) cleanup(id string) {
	a := h.a
	a.PluginSlots.UnregisterPlugin(id)
	a.PluginSDUI.UnregisterPlugin(id)
	h.clearSurfaces(id)
	a.PluginThemes.UnregisterPlugin(id)
	a.PluginWindows.UnregisterPlugin(id)
	h.onUI(func() {
		h.mu.RLock()
		for _, stage := range h.stages {
			stage.UnregisterPlugin(id)
		}
		h.mu.RUnlock()
	})
}

func (h *pluginHostsV2) addSlot(c plugin.HostCall, m pluginui.SlotMutation) (func(), error) {
	m.PluginID = c.PluginID
	if err := h.putSlot(m); err != nil {
		return nil, err
	}
	b := &pluginBinding{kind: "slot", key: m.ID, call: c, data: m}
	if m.Kind == pluginui.MutationReplace {
		if _, conflict := h.a.PluginSlots.Snapshot().Conflicts[m.SlotID]; conflict {
			h.report(c, "ui.slot", plugin.ERR_SLOT_CONFLICT, m.SlotID)
		}
	}
	return h.register(b, func() { h.restoreSlot(c.PluginID, m.ID) }), nil
}

func (h *pluginHostsV2) restoreSlot(id, key string) {
	h.a.PluginSlots.UnregisterMutation(id, key)
	for _, b := range h.list(id, "slot") {
		if b.key == key {
			_ = h.putSlot(b.data.(pluginui.SlotMutation))
		}
	}
}

func (h *pluginHostsV2) UI(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	first := arg(c, 0)
	spec := object(first)
	id := cmp.Or(str(first), str(spec["id"]), str(spec["surfaceId"]))
	switch c.Method {
	case "ui.getLayout":
		return result(h.a.PluginThemes.Layout(), nil)
	case "ui.setLayout", "ui.resetLayout":
		var layout pluginui.Layout
		if c.Method == "ui.setLayout" {
			if err := decode(first, &layout); err != nil {
				return result(nil, err)
			}
		}
		return result(nil, h.a.PluginThemes.SetLayout(h.appearanceKey(c), layout))
	case "ui.render", "ui.patch":
		// A sidebar can have one independent instance for each open player.
		// Other surfaces (e.g. Home) remain shared across all windows.
		if c.Instance != "" && c.Instance != "global" && id != "" {
			for _, slot := range h.list(c.PluginID, "slot") {
				m := slot.data.(pluginui.SlotMutation)
				if m.SlotID == pluginui.SlotMainSidebarTabs && m.Surface.SurfaceID == id {
					id = pluginui.PlayerSidebarID(id, c.Instance)
					break
				}
			}
		}
		h.layerMu.Lock()
		defer h.layerMu.Unlock()
		var err error
		if id == "" {
			err = errors.New("surface id required")
		} else if c.Method == "ui.render" {
			var tree pluginui.SDUINode
			if err = decode(arg(c, 1), &tree); err == nil {
				err = h.a.PluginSDUI.Render(c.PluginID, id, &tree)
			}
		} else {
			var ops []pluginui.SDUIPatchOp
			if err = decode(arg(c, 1), &ops); err == nil {
				err = h.a.PluginSDUI.Patch(c.PluginID, id, ops)
			}
		}
		if err != nil {
			return result(nil, fmt.Errorf("%s: %w", plugin.ERR_SDUI_SCHEMA, err))
		}
		if l := h.layer(c); l != nil {
			if s, ok := h.a.PluginSDUI.Get(c.PluginID, id); ok {
				l.trees[id] = s.Tree()
			}
		}
		h.requestFrame()
		h.report(c, "ui.patch", "", c.Method+" "+id)
		return result(nil, nil)
	case "ui.removeSlot":
		if b := h.find(c.PluginID, "slot", id, c.Instance); b != nil {
			h.remove(b)
		} else if b := h.find(c.PluginID, "slot", id, "static"); b != nil {
			h.remove(b)
		}
		return result(nil, nil)
	}
	var offs []func()
	release := func() {
		for _, off := range slices.Backward(offs) {
			off()
		}
	}
	if spec == nil {
		spec = object(arg(c, 1))
	}
	if c.Method == "ui.mount" || c.Method == "ui.modifySlot" {
		var mut pluginui.SlotMutation
		if spec == nil {
			spec = object(arg(c, 2))
		}
		if spec != nil {
			if e := decode(spec, &mut); e != nil {
				return result(nil, e)
			}
		}
		mut.SlotID = cmp.Or(mut.SlotID, str(spec["slot"]), str(first))
		mut.ID = cmp.Or(mut.ID, str(arg(c, 1)), str(spec["surfaceId"]), mut.Surface.SurfaceID, mut.SlotID)
		// The runtime checks the exact JS key "kind" before calling us.
		// encoding/json also accepts case-insensitive keys.
		if string(mut.Kind) != str(spec["kind"]) {
			return result(nil, fmt.Errorf("%s: invalid mutation kind field", plugin.ERR_PERMISSION_MISSING))
		}
		if mut.Kind == "" {
			mut.Kind = pluginui.MutationInsert
		}
		if mut.Surface.Mode == "" {
			mut.Surface.Mode = pluginui.SurfaceMode(cmp.Or(str(spec["mode"]), "sdui"))
		}
		mut.Surface.SurfaceID = cmp.Or(mut.Surface.SurfaceID, str(object(spec["surface"])["id"]), mut.ID)
		mut.Surface.Title = cmp.Or(mut.Surface.Title, str(spec["title"]))
		mut.Surface.Action = cmp.Or(mut.Surface.Action, str(spec["action"]), str(spec["command"]))
		mut.Surface.Entry = cmp.Or(mut.Surface.Entry, str(spec["entry"]))
		mut.TargetAnchor = cmp.Or(mut.TargetAnchor, str(spec["anchor"]))
		id = mut.Surface.SurfaceID
		off, e := h.addSlot(c, mut)
		if e != nil {
			return result(nil, e)
		}
		offs = append(offs, off)
		if mut.Surface.Mode == pluginui.SurfaceModeWebView {
			spec = map[string]any{"entry": mut.Surface.Entry}
		}
	}
	if id == "" {
		release()
		return result(nil, errors.New("surface id required"))
	}
	if fn := callback(c, "0.search", "1.search", "2.search"); fn != nil {
		offs = append(offs, h.register(&pluginBinding{kind: "search", key: id, call: c, invoke: fn}, nil))
	}
	if entry := str(spec["entry"]); entry != "" {
		if h.a.mountPluginWebView(c.PluginID, id, entry) == nil {
			release()
			return result(nil, fmt.Errorf("invalid WebView entry %q", entry))
		}
		offs = append(offs, h.register(&pluginBinding{kind: "web", key: id, call: c, data: entry}, nil))
	}
	fn := callback(c, "0.onAction", "1.onAction", "2.onAction", "1", "2", "3")
	if fn != nil {
		// Queue initialization on the owning loop only after registration. Actions
		// wait for the same initialization, including a dispatch during activation.
		init := sync.OnceValues(func() (any, error) {
			if c.Callbacks["1"] == nil && c.Callbacks["2"] == nil && c.Callbacks["3"] == nil {
				return nil, nil
			}
			return fn(h.ctx, map[string]any{"type": "mount", "surfaceId": id, "pluginId": c.PluginID, "traceId": c.TraceID})
		})
		b := &pluginBinding{kind: "surface", key: id, call: c, invoke: func(ctx context.Context, v ...any) (any, error) {
			if _, err := init(); err != nil {
				return nil, err
			}
			return fn(ctx, v...)
		}}
		offs = append(offs, h.register(b, nil))
		go func() {
			if _, err := init(); err != nil && h.ctx.Err() == nil {
				h.report(c, "ui.slot", plugin.ERR_SDUI_SCHEMA, err.Error())
			}
		}()
	}
	return plugin.HostResult{Release: release}, nil
}

func (h *pluginHostsV2) Command(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	spec := object(arg(c, 0))
	key := cmp.Or(str(arg(c, 0)), str(spec["id"]))
	if key == "" {
		return result(nil, fs.ErrInvalid)
	}
	switch c.Method {
	case "commands.execute":
		// JS cannot block waiting for a callback on its own event loop.
		go h.dispatch(h.ctx, pluginui.ActionEvent{PluginID: c.PluginID, Action: key, TraceID: c.TraceID, Payload: object(arg(c, 1))}, c.Instance)
		return result(nil, nil)
	case "commands.unregister":
		if b := h.find(c.PluginID, "command", key, c.Instance); b != nil && b.call.Instance == c.Instance {
			h.remove(b)
		}
		return result(nil, nil)
	}
	fn := callback(c, "1", "0.execute", "0.handler", "0.run", "2")
	if fn == nil {
		return result(nil, errors.New("command requires a handler"))
	}
	b := &pluginBinding{kind: "command", key: key, call: c, invoke: fn}
	// Manifest menu items live for the entire enabled lifetime. Dynamic
	// commands own their menu entry and release it on unregister.
	for _, slot := range h.list(c.PluginID, "slot") {
		if slot.call.Instance == "static" && slot.key == key && slot.data.(pluginui.SlotMutation).SlotID == pluginui.SlotMenuPlugin {
			return plugin.HostResult{Release: h.register(b, nil)}, nil
		}
	}
	off, err := h.addSlot(c, pluginui.SlotMutation{ID: key, SlotID: pluginui.SlotMenuPlugin, Kind: pluginui.MutationInsert, Surface: pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeAction, Action: key, Title: cmp.Or(str(spec["title"]), key), SurfaceID: key}})
	if err != nil {
		return result(nil, err)
	}
	return plugin.HostResult{Release: h.register(b, off)}, nil
}

func (a *Application) onPluginAction(ev pluginui.ActionEvent) {
	a.pluginActionFor("global")(ev)
}

func (a *Application) pluginActionFor(label string) func(pluginui.ActionEvent) {
	return func(ev pluginui.ActionEvent) {
		ev.TraceID = plugin.NewTraceID()
		go a.pluginHosts.dispatch(plugin.WithUserGesture(a.pluginHosts.ctx), ev, label)
	}
}

func (h *pluginHostsV2) dispatch(ctx context.Context, ev pluginui.ActionEvent, label string) (any, error) {
	id := ev.PluginID
	if id == "" || ev.Action == "" || h.a.Plugins.StateHub(id) == nil {
		return nil, errors.New("plugin or action unavailable")
	}
	slot := str(ev.Payload["slot"])
	if slot == "" {
		for _, b := range h.list(id, "slot") {
			m := b.data.(pluginui.SlotMutation)
			if m.Surface.SurfaceID == ev.SurfaceID || m.ID == ev.SurfaceID {
				slot = m.SlotID
				break
			}
		}
	}
	if h.a.Plugins.State(id) == plugin.StateReadyLazy {
		if slot != "" {
			_ = h.a.Plugins.TriggerActivation("onSlot:" + slot)
		}
		if h.a.Plugins.State(id) == plugin.StateReadyLazy {
			_ = h.a.Plugins.TriggerActivation("onCommand:" + ev.Action)
		}
	}
	call := plugin.HostCall{PluginID: id, Instance: label, TraceID: ev.TraceID}
	h.report(call, "ui.slot", "", ev.Action)
	b := h.find(id, "surface", ev.SurfaceID, label)
	if b == nil {
		b = h.find(id, "command", ev.Action, label)
	}
	if b == nil {
		return nil, fmt.Errorf("no handler for %s", ev.Action)
	}
	return b.invoke(ctx, map[string]any{"pluginId": id, "action": ev.Action, "surfaceId": ev.SurfaceID, "payload": ev.Payload, "traceId": ev.TraceID, "playerLabel": label})
}

// MyGo signals belong to the UI thread. Queue work instead of synchronously
// waiting on a thread that may itself be waiting for a plugin entry to return.
func (h *pluginHostsV2) onUI(fn func()) {
	if h.nativeReady.Load() && h.ctx.Err() == nil {
		mygo.App.WhenReady(fn)
		return
	}
	fn()
}

func (h *pluginHostsV2) enableNative() {
	h.dark.Store(mygo.Theme.IsDark())
	// The store's normal timer flushes on a worker. Drive its pending queue
	// from the application frame timer instead.
	h.a.PluginSDUI.SetBatchInterval(time.Hour)
	h.nativeReady.Store(true)
	for _, w := range h.a.PluginWindows.Windows() {
		if h.window(w.Spec.ID) == nil {
			h.openNative(w.Spec)
		}
	}
}

func (h *pluginHostsV2) requestFrame() {
	if !h.nativeReady.Load() || !h.framePending.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(time.Second/60, func() {
		if h.ctx.Err() == nil {
			mygo.App.WhenReady(func() { h.framePending.Store(false); h.a.PluginSDUI.Flush() })
		}
	})
}
