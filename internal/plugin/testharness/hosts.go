package testharness

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mockHTTP map[string]any
type mockSettings struct {
	secrets plugin.SecretsHost
	path    string
}

type mockLibrary struct {
	rows     []any
	scrapers library.ScraperRegistry
}

type mockVFS struct {
	rows    []any
	sources vfs.Registry
}

type mockStage struct {
	state    map[string]any
	comments []any
}

type hosts struct {
	locale                  localeHost
	root, tmp               string
	timeout                 time.Duration
	manifest                plugin.Manifest
	logs                    *plugin.DiagLog
	inst, global, perPlayer *plugin.PluginInstance
	hub                     plugin.MessageHub
	state                   *plugin.StateHub
	themes                  *pluginui.ThemeManager
	welcome                 *mockWelcome
	mu                      sync.Mutex
	http                    mockHTTP
	player                  *mockPlayer
	library                 mockLibrary
	vfs                     mockVFS
	settings                mockSettings
	stage                   mockStage
	danmaku                 map[string]plugin.DanmakuProvider
}

func newHosts(dir string, m plugin.Manifest, d time.Duration) *hosts {
	tm := pluginui.NewThemeManager()
	w := &mockWelcome{slots: pluginui.NewSlotRegistry(), store: pluginui.NewSDUISurfaceStore(), themes: tm, callbacks: map[string]plugin.HostCallback{}, mounted: map[string]bool{}, routes: []string{}}
	w.store.SetBatchInterval(0)
	return &hosts{
		locale: localeHost{tag: "en", listeners: make(map[*plugin.HostCallback]struct{})},
		root:   dir, manifest: m, timeout: d, logs: plugin.NewDiagLog(""), state: plugin.NewStateHub(),
		themes: tm, welcome: w, http: mockHTTP{}, player: newPlayer(),
		stage:    mockStage{state: map[string]any{}, comments: []any{}},
		settings: mockSettings{secrets: config.NewMemorySecretsStore()},
		library:  mockLibrary{rows: []any{}}, vfs: mockVFS{rows: []any{}},
	}
}

func (h *hosts) close() {
	if h.perPlayer != nil {
		h.perPlayer.Close()
	}
	if h.global != nil {
		h.global.Close()
	}
	h.welcome.store.UnregisterPlugin(h.manifest.Identifier)
	h.welcome.slots.UnregisterPlugin(h.manifest.Identifier)
	h.themes.UnregisterPlugin(h.manifest.Identifier)
	h.vfs.sources.Close()
	if h.tmp != "" {
		os.RemoveAll(h.tmp)
	}
}

func (h *hosts) activate(event string) error {
	m := h.manifest
	if h.inst == nil {
		for _, mutation := range StaticMutations(m) {
			perm := plugin.PermissionUISlots
			switch mutation.Kind {
			case "hide", "reorder", "replace":
				perm = plugin.PermissionUIModify
			}
			if !m.HasPermission(perm) {
				return fmt.Errorf("%s: %s", plugin.ERR_PERMISSION_MISSING, perm)
			}
			if err := h.welcome.slots.RegisterMutation(mutation); err != nil {
				return err
			}
		}
		if len(m.Contributes.Themes) > 0 {
			if !m.HasPermission(plugin.PermissionThemeOverride) {
				return fmt.Errorf("%s: %s", plugin.ERR_PERMISSION_MISSING, plugin.PermissionThemeOverride)
			}
			root, err := os.OpenRoot(h.root)
			if err != nil {
				return err
			}
			defer root.Close()
			for _, t := range m.Contributes.Themes {
				if t.Layout != (pluginui.Layout{}) && !m.HasPermission(plugin.PermissionUIModify) {
					return fmt.Errorf("%s: %s", plugin.ERR_PERMISSION_MISSING, plugin.PermissionUIModify)
				}
				preset := pluginui.ThemePreset{
					PluginID: m.Identifier,
					ID:       cmp.Or(t.ID, t.Name),
					Label:    cmp.Or(t.Label, t.Title, t.Name, t.ID),
					Base:     t.Base,
					Tokens:   t.Tokens,
					Layout:   t.Layout,
				}
				if t.File != "" {
					file, err := root.ReadFile(strings.TrimPrefix(t.File, "@plugin/"))
					if err != nil {
						return err
					}
					preset.Tokens, err = pluginui.DecodeThemeTokens(file, t.Tokens)
					if err != nil {
						return err
					}
				}
				if _, err := h.themes.RegisterTheme(preset); err != nil {
					return err
				}
			}
		}
		if len(m.ActivationEvents) > 0 {
			match := false
			for _, p := range m.ActivationEvents {
				if p == "onStartup" || p == event || strings.HasSuffix(p, "*") && strings.HasPrefix(event, strings.TrimSuffix(p, "*")) {
					match = true
				}
			}
			if !match {
				return nil
			}
		}
		tmp, e := os.MkdirTemp("", "beeplayer-test-*")
		if e != nil {
			return e
		}
		h.tmp = tmp
		for _, name := range []string{"data", "tmp"} {
			if err := os.Mkdir(filepath.Join(tmp, name), 0700); err != nil {
				return err
			}
		}
		h.settings.path = filepath.Join(tmp, "preferences.json")
	}
	// Run global providers before a player entry and route cross-instance
	// messages through the same hub used by Manager.
	backend := m.BeePlayerAPIVersion == 1 && m.GlobalEntry == "" && (m.HasPermission(plugin.PermissionBeePlayerScraper) || m.HasPermission(plugin.PermissionBeePlayerSource) || m.HasPermission(plugin.PermissionBeePlayerDanmaku) || m.HasPermission(plugin.PermissionBeePlayerLibrary))
	globalEntry := m.GlobalEntry
	if globalEntry == "" && (backend || m.BeePlayerAPIVersion == 2) {
		globalEntry = m.Entry
	}
	if h.global == nil && globalEntry != "" {
		if err := h.start(m, globalEntry, nil); err != nil {
			return err
		}
	}
	if h.perPlayer == nil && !backend && (globalEntry == "" || event == "onPlayerOpen" && m.GlobalEntry != "") {
		if err := h.start(m, m.Entry, h.player); err != nil {
			return err
		}
		h.perPlayer.EmitEvent("beeplayer.window-loaded")
	}
	if h.inst != nil {
		h.inst.EmitEvent(event)
	}
	for _, inst := range []*plugin.Instance{h.perPlayer, h.global} {
		if inst != nil {
			if _, e := inst.Eval("void 0"); e != nil {
				return e
			}
		}
	}
	return nil
}

func (h *hosts) start(m plugin.Manifest, entry string, player plugin.PlayerHost) error {
	opts := plugin.InstanceOptions{
		App: &h.locale, Utility: &h.locale,
		Root: h.root, Manifest: m, State: h.state, Diag: h.logs, TaskTimeout: h.timeout,
		Hub: &h.hub, Player: player, Playback: h.player,
		UI: h.welcome, Theme: h, Routes: h.welcome, Stage: h, Danmaku: h, LibraryV2: h, VFS: h,
		Secrets: h.settings.secrets, Scraper: &h.library.scrapers, Source: &h.vfs.sources,
		DataDir: filepath.Join(h.tmp, "data"), TempDir: filepath.Join(h.tmp, "tmp"), PreferencesPath: h.settings.path,
		Overlay: &mockView{}, Sidebar: &mockView{}, Window: &mockView{}, Menu: &mockMenu{},
	}
	inst, err := plugin.NewInstance(opts)
	if err != nil {
		return err
	}
	h.inst = inst
	if player == nil {
		h.global = inst
	} else {
		h.perPlayer = inst
	}
	if err := h.installHTTP(inst); err != nil {
		return err
	}
	return inst.RunEntry(entry)
}

// The runtime has no transport injection hook. Replace network operations
// before loading any entry, and keep exec and socket listeners offline.
func (h *hosts) installHTTP(inst *plugin.Instance) error {
	data, e := json.Marshal(h.http)
	if e != nil {
		return e
	}
	_, e = inst.Eval(`(()=>{
 const mocks = ` + string(data) + `;
 const offline = () => {throw Error("operation unavailable in headless tests")};
 beeplayer.utils.exec=offline;
 beeplayer.ws.createServer=offline;
 beeplayer.http.xmlrpc=offline;
 beeplayer.http.download=offline;
 for (const method of ["get","post","put","patch","delete"]) {
   beeplayer.http[method] = async (url) => {
     const key = method.toUpperCase()+" "+url;
     const r = mocks[key];
     if (!r) throw Error("unmocked HTTP "+key);
     const statusCode=r.statusCode ?? r.status ?? 200;
     if (statusCode<200||statusCode>=300) throw Error("HTTP "+statusCode);
     const data=r.json ?? r.data ?? null;
     return {...r,statusCode,reason:r.reason||String(statusCode),text:r.text??JSON.stringify(data),data};
   };
 }
 })()`)
	return e
}

func (h *hosts) handle(op string, a []any) (any, error) {
	key := str(a, 0)
	switch op {

	case "setLocale":
		return nil, h.locale.change(key)
	case "activate":
		return nil, h.activate(key)
	case "eval":
		if h.inst != nil {
			return h.inst.Eval(key)
		}
		return nil, fmt.Errorf("activate the plugin first")
	case "slot":
		sp, ok := pluginui.LookupSlotSpec(key)
		if !ok {
			return nil, fmt.Errorf("%s: %s", plugin.ERR_SLOT_UNKNOWN, key)
		}
		var builtins []pluginui.BuiltinItem
		for _, anchor := range sp.BuiltinAnchors {
			builtins = append(builtins, pluginui.BuiltinItem{ID: anchor, AnchorID: anchor, Protected: pluginui.IsProtectedAnchor(anchor)})
		}
		return h.welcome.slots.ResolveSlot(key, builtins, map[string]any{"window": sp.Window, "playback": h.player.snapshot()}), nil
	case "routes":
		h.welcome.mu.Lock()
		defer h.welcome.mu.Unlock()
		return append([]string{}, h.welcome.routes...), nil
	case "render":
		return h.render(key, nil)
	case "click":
		if len(a) > 1 {
			if p, ok := a[1].(map[string]any); ok {
				return h.render(key, p)
			}
		}
	case "logs":
		return append([]plugin.DiagRecord{}, h.logs.QueryDiag(plugin.DiagFilter{Level: key})...), nil
	case "get":
		path := str(a, 1)
		if path == "" {
			key, path, _ = strings.Cut(key, ".")
		}
		return h.state.Get(key, path), nil
	case "set":
		if len(a) == 3 {
			return nil, h.state.Set(key, str(a, 1), a[2])
		}
	case "http":
		if len(a) != 3 || !h.manifest.AllowsNetwork(str(a, 1)) {
			return nil, fmt.Errorf("%s: %s", plugin.ERR_DOMAIN_NOT_ALLOWED, str(a, 1))
		}
		h.http[strings.ToUpper(key)+" "+str(a, 1)] = a[2]
		for _, inst := range []*plugin.Instance{h.global, h.perPlayer} {
			if inst != nil {
				if err := h.installHTTP(inst); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	case "setting", "settingSet":
		if h.inst == nil {
			return nil, fmt.Errorf("activate the plugin first")
		}
		k, _ := json.Marshal(key)
		if op == "setting" {
			return h.inst.Eval("beeplayer.preferences.get(" + string(k) + ")")
		}
		if len(a) != 2 {
			return nil, fmt.Errorf("missing setting value")
		}
		v, e := json.Marshal(a[1])
		if e != nil {
			return nil, e
		}
		for _, inst := range []*plugin.Instance{h.global, h.perPlayer} {
			if inst != nil {
				if _, e = inst.Eval("beeplayer.preferences.set(" + string(k) + "," + string(v) + ");beeplayer.preferences.sync()"); e != nil {
					return nil, e
				}
			}
		}
		return nil, nil
	case "player":
		return h.player.snapshot(), nil
	case "playerSet":
		if len(a) == 2 {
			return nil, h.player.Set(key, a[1])
		}
	case "themeSelect":
		if key == "" {
			return nil, h.themes.SelectTheme("")
		}
		return nil, h.themes.SelectOwnedTheme(h.manifest.Identifier, key)
	case "themeSnapshot":
		return h.themeSnapshot(), nil
	case "themePresets":
		return h.themes.Presets(), nil
	case "themeLayout":
		return h.themes.Layout(), nil
	case "themeEnabled":
		if len(a) == 1 {
			if on, ok := a[0].(bool); ok {
				h.themes.SetOverridesEnabled(on)
				return nil, nil
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch op {
	case "segments":
		return h.stage.state["stage.setTimelineSegments"], nil
	case "comments":
		return append([]any{}, h.stage.comments...), nil
	case "stage":
		var cp map[string]any
		err := convert(h.stage.state, &cp)
		return cp, err
	case "librarySeed":
		if len(a) > 0 {
			return nil, convert(a[0], &h.library.rows)
		}
	case "vfsSeed":
		if len(a) > 0 {
			return nil, convert(a[0], &h.vfs.rows)
		}
	}
	return nil, fmt.Errorf("invalid host request %q", op)
}

func (h *hosts) RegisterProvider(provider plugin.DanmakuProvider) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.danmaku == nil {
		h.danmaku = make(map[string]plugin.DanmakuProvider)
	}
	if _, ok := h.danmaku[provider.ID]; ok {
		return os.ErrExist
	}
	h.danmaku[provider.ID] = provider
	return nil
}

func (h *hosts) UnregisterProvider(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.danmaku, id)
	return nil
}

func (h *hosts) Stage(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(c.Args) == 0 {
		return plugin.HostResult{}, fmt.Errorf("stage requires arguments")
	}
	v := c.Args[len(c.Args)-1]
	if c.Method == "danmaku.push" {
		if options, ok := v.(map[string]any); ok && len(c.Args) == 2 {
			if options["replace"] == true {
				h.stage.comments = nil
			}
			v = c.Args[0]
		}
		if rows, ok := v.([]any); ok {
			h.stage.comments = append(h.stage.comments, rows...)
		}
	} else if strings.HasPrefix(c.Method, "stage.clear") {
		delete(h.stage.state, strings.Replace(c.Method, "clear", "set", 1))
	} else {
		h.stage.state[c.Method] = v
	}
	return plugin.HostResult{}, nil
}

func (h *hosts) Library(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch c.Method {
	case "library.query", "library.listCollections":
		return plugin.HostResult{Value: h.library.rows}, nil
	case "library.getDetail":
		return lookup(h.library.rows, "id", str(c.Args, 0)), nil
	case "library.registerCollection":
		h.library.rows = append(h.library.rows, c.Args...)
	}
	return plugin.HostResult{}, nil
}

func (h *hosts) VFS(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch c.Method {
	case "vfs.list":
		return plugin.HostResult{Value: h.vfs.rows}, nil
	case "vfs.stat", "vfs.resolveStream":
		return lookup(h.vfs.rows, "path", str(c.Args, 0)), nil
	case "vfs.registerSource", "vfs.registerProvider":
		h.vfs.rows = append(h.vfs.rows, c.Args...)
	}
	return plugin.HostResult{}, nil
}

func (h *hosts) themeSnapshot() pluginui.ThemeSnapshot {
	return h.themes.EffectiveThemeSnapshot(pluginui.SurfaceStyleStudio, config.ThemeDark, true, h.locale.PreferredLocalizations()[0])
}

func (h *hosts) Theme(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	switch c.Method {
	case "theme.get":
		return plugin.HostResult{Value: h.themeSnapshot()}, nil
	case "theme.onChange":
		fn := c.Callbacks["0"]
		if fn == nil {
			return plugin.HostResult{}, fmt.Errorf("theme.onChange requires a callback")
		}
		off := h.themes.Subscribe(func() {
			snap := h.themeSnapshot()
			go func() { _, _ = fn(context.Background(), snap) }()
		})
		return plugin.HostResult{Release: off}, nil
	case "theme.register", "theme.registerTheme":
		if len(c.Args) == 0 {
			return plugin.HostResult{}, fmt.Errorf("theme.register requires a preset")
		}
		var preset pluginui.ThemePreset
		raw := c.Args[0]
		if id, ok := raw.(string); ok && id != "" {
			preset.ID = id
			if len(c.Args) < 2 {
				return plugin.HostResult{}, fmt.Errorf("theme.register requires a preset object")
			}
			raw = c.Args[1]
		}
		if err := convert(raw, &preset); err != nil {
			return plugin.HostResult{}, err
		}
		preset.PluginID = c.PluginID
		if preset.Layout != (pluginui.Layout{}) && (c.HasPermission == nil || !c.HasPermission(plugin.PermissionUIModify)) {
			return plugin.HostResult{}, fmt.Errorf("%s: theme layout requires ui-modify", plugin.ERR_PERMISSION_MISSING)
		}
		if _, err := h.themes.RegisterTheme(preset); err != nil {
			return plugin.HostResult{}, err
		}
		return plugin.HostResult{Release: func() { h.themes.UnregisterTheme(c.PluginID, preset.ID) }}, nil
	case "theme.reset":
		h.themes.ClearPatch(c.PluginID)
		return plugin.HostResult{}, nil
	default:
		if len(c.Args) == 0 {
			return plugin.HostResult{}, fmt.Errorf("theme patch requires tokens")
		}
		raw := c.Args[0]
		if m, ok := raw.(map[string]any); ok && m["tokens"] != nil {
			raw = m["tokens"]
		}
		var tokens map[string]string
		if err := convert(raw, &tokens); err != nil {
			return plugin.HostResult{}, err
		}
		warnings, err := h.themes.PatchTokens(c.PluginID, tokens)
		if err != nil {
			return plugin.HostResult{}, err
		}
		return plugin.HostResult{Value: warnings}, nil
	}
}

func lookup(rows []any, key, value string) plugin.HostResult {
	for _, row := range rows {
		if m, ok := row.(map[string]any); ok && m[key] == value {
			return plugin.HostResult{Value: m}
		}
	}
	return plugin.HostResult{}
}
