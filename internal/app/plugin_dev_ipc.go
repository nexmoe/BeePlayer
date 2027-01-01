package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

const pluginDeveloperMode = config.KeyPluginDeveloperMode

func (a *Application) registerDevIPC() error {
	update := func() {
		a.IPC.SetDevAuthPolicy(ipc.DevAuthPolicy{
			DevModeEnabled:   a.Config.Bool(pluginDeveloperMode),
			MCPServerEnabled: func() bool { return a.Config.Bool(config.KeyMCPServerEnabled) },
			IsDevLinkedPlugin: func(id string) bool {
				p := a.pluginHosts.managed(id)
				return p != nil && p.IsExternal
			},
		})
	}
	a.devPrefOff = a.Config.Subscribe(pluginDeveloperMode, func(config.Key, any) { update() })
	update()
	return a.IPC.SetDevHandler(a.handleDev)
}

func devError(code string, err error) ipc.DevResponse {
	return ipc.DevResponse{Code: code, Error: err.Error(), Hint: plugin.Hint(code)}
}

func devResponse(data any, err error) ipc.DevResponse {
	if err != nil {
		code, _, _ := strings.Cut(err.Error(), ":")
		if !strings.HasPrefix(code, "ERR_") {
			code = "ERR_PLUGIN"
		}
		return devError(code, err)
	}
	b, e := json.Marshal(data)
	if e != nil {
		return devError("ERR_INTERNAL", e)
	}
	return ipc.DevResponse{OK: true, Data: b}
}

func (a *Application) handleDev(ctx context.Context, req ipc.DevRequest) (ipc.DevResponse, ipc.DevStreamHandler) {
	if req.Follow && req.Method != "logs" {
		return devError("ERR_INVALID_REQUEST", errors.New("only logs supports follow")), nil
	}
	if len(req.Params) == 0 {
		req.Params = json.RawMessage("{}")
	}
	if ipc.IsDesktopMethod(req.Method) {
		data, err := a.desktopCall(ctx, req)
		return desktopDevResponse(req.Method, data, err), nil
	}
	if req.Method == "logs" {
		var p ipc.DevLogsParams
		if e := json.Unmarshal(req.Params, &p); e != nil {
			return devError("ERR_INVALID_REQUEST", e), nil
		}
		if p.Limit < 0 || p.Limit > 100 {
			return devError("ERR_INVALID_REQUEST", errors.New("invalid log limit (maximum 100)")), nil
		}
		f := plugin.DiagFilter{PluginID: req.PluginID, Instance: p.Instance, Limit: p.Limit, MinLevel: p.Level, Source: p.Source, TraceID: p.TraceID}
		if p.Since != "" {
			if d, e := time.ParseDuration(p.Since); e == nil && d >= 0 {
				f.Since = time.Now().Add(-d)
			} else {
				t, e := time.Parse(time.RFC3339Nano, p.Since)
				if e != nil {
					return devError("ERR_INVALID_REQUEST", errors.New("since must be a duration or RFC3339 timestamp")), nil
				}
				f.Since = t
			}
		}
		if !req.Follow {
			return devResponse(a.Plugins.QueryDiag(f), nil), nil
		}
		// Wake rather than writing from the logger. Querying after subscribing and
		// advancing by sequence eliminates the history/follow gap and duplicates.
		return ipc.DevResponse{OK: true}, func(ctx context.Context, out *ipc.DevStreamWriter) error {
			wake := make(chan struct{}, 1)
			off := a.Plugins.SubscribeDiag(func(r plugin.DiagRecord) {
				if f.PluginID == "" || r.PluginID == f.PluginID {
					select {
					case wake <- struct{}{}:
					default:
					}
				}
			})
			defer off()
			for {
				for _, r := range a.Plugins.QueryDiag(f) {
					data, e := json.Marshal(r)
					if e != nil {
						return e
					}
					if e = out.Send(ipc.DevEvent{Type: "log", Data: data}); e != nil {
						return e
					}
					f.AfterSeq = r.Seq
				}
				f.Limit = 0 // Limit historical records only, never drop live events.
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-wake:
				}
			}
		}
	}
	return devResponse(a.devCall(ctx, req)), nil
}

func desktopDevResponse(method string, data any, err error) ipc.DevResponse {
	if err == nil {
		return devResponse(data, nil)
	}
	r := devResponse(nil, err)
	if r.Code == "ERR_PLUGIN" {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			r.Code = "ERR_TIMEOUT"
		case errors.Is(err, context.Canceled):
			r.Code = "ERR_CANCELLED"
		case errors.Is(err, fs.ErrNotExist):
			r.Code = "ERR_NOT_FOUND"
		case errors.Is(err, fs.ErrInvalid):
			r.Code = "ERR_INVALID_REQUEST"
		case errors.Is(err, fs.ErrClosed):
			r.Code = "ERR_UNAVAILABLE"
		}
	}
	if r.Code == "ERR_PLUGIN" && (method == "player_capture" || method == "player_clip") {
		r.Code, r.Error = "ERR_EXPORT_FAILED", "Could not export from the current media."
		r.Hint = "Verify the media is still playing, the range is available, and the configured recording folder is writable."
	}
	switch r.Code {
	case "ERR_NOT_FOUND":
		r.Hint = "Refresh the corresponding search or list and use a returned identifier."
		if strings.HasPrefix(method, "source_") || strings.HasPrefix(method, "catalog_") {
			r.Hint = "Check source_list or catalog_list and verify the source is connected."
		}
	case "ERR_NO_PLAYER":
		r.Hint = "Check player_list or start playback first."
	case "ERR_PLAYBACK_OPEN":
		r.Hint = "Check the local file or source connection. Use player_list to verify the player state."
	case "ERR_NO_MEDIA":
		r.Hint = "Open a video in the requested player."
	case "ERR_NO_TRANSCRIPT":
		r.Hint = "Select a text subtitle track or load a subtitle in the player."
	case "ERR_TIMEOUT":
		r.Hint = "Read the current state before retrying. For long scans use source_scan_start."
	case "ERR_MEDIA_CHANGED":
		r.Hint = "Read the active player again before retrying."
	case "ERR_INVALID_REQUEST":
		r.Hint = "Check the tool's parameter schema and use the identifiers returned by BeePlayer."
	case "ERR_UNAVAILABLE":
		r.Hint = "Open BeePlayer and check beeplayer_status before retrying."
	case "ERR_EXTERNAL_ONLY":
		r.Hint = "Open the catalog detail link and choose the service's playback action."
	}
	return r
}

func (a *Application) devCall(ctx context.Context, req ipc.DevRequest) (any, error) {
	id := req.PluginID
	var p struct {
		ipc.DevReloadParams
		ipc.DevEvalParams
		ipc.DevUIInspectParams
		Dir      string         `json:"dir"`
		Target   string         `json:"target"`
		Window   string         `json:"window"`
		Out      string         `json:"out"`
		Action   string         `json:"action"`
		Payload  map[string]any `json:"payload"`
		Category string         `json:"category"`

		Query          string `json:"query"`
		IncludeBuiltin *bool  `json:"includeBuiltin"`
	}
	if e := json.Unmarshal(req.Params, &p); e != nil {
		return nil, fmt.Errorf("ERR_INVALID_REQUEST: %w", e)
	}
	switch req.Method {
	case "dev_status":
		status := map[string]any{
			"version": buildVersion(), "mcpEnabled": a.Config.Bool(config.KeyMCPServerEnabled),
			"devMode": a.Config.Bool(pluginDeveloperMode), "safeMode": a.Plugins.SafeMode, "uiReady": a.uiReady,
		}
		// dev_status is also the MCP connectivity probe when desktop access
		// is disabled. Do not disclose the plugin inventory on that path.
		if !req.MCP || a.Config.Bool(config.KeyMCPServerEnabled) {
			status["hostProfile"] = a.Plugins.TargetProfile()
		}
		if id != "" && p.Dir != "" {
			pl := a.pluginHosts.managed(id)
			status["watching"] = pl != nil && pl.Available() && pl.IsExternal && filepath.Clean(p.Dir) == pl.Root
		}
		return status, nil
	case "ps":
		wantCat := plugin.NormalizeCategory(p.Category)
		if p.Category != "" && wantCat == "" {
			return nil, fmt.Errorf("ERR_INVALID_REQUEST: category must be one of %s", strings.Join(plugin.CategoryFilters(), ", "))
		}
		includeBuiltin := p.IncludeBuiltin == nil || *p.IncludeBuiltin
		locale := i18n.Locale()
		list := a.Plugins.Plugins()
		slices.SortFunc(list, func(x, y *plugin.ManagedPlugin) int {
			return strings.Compare(x.Manifest.Identifier, y.Manifest.Identifier)
		})
		rows := make([]map[string]any, 0, len(list))
		for _, pl := range list {
			key := pl.Manifest.Identifier
			if id != "" && key != id {
				continue
			}
			if !includeBuiltin && pl.Builtin {
				continue
			}
			if !pl.EffectiveCategory().MatchesFilter(wantCat) {
				continue
			}
			if p.Query != "" {
				haystack := strings.Join([]string{
					key,
					pl.Text(locale, pl.Manifest.Name),
					pl.Text(locale, pl.Manifest.Description),
					pl.Manifest.Author.Name,
					string(pl.EffectiveCategory()),
				}, " ")
				if !storeEntryMatchesQuery(p.Query, haystack) {
					continue
				}
			}
			rows = append(rows, a.pluginSummaryRow(pl, locale))
		}
		return rows, nil
	case "slots":
		return a.devSlots(id, p.Window), nil
	case "ui_inspect":
		if id == "" || p.SurfaceID == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: pluginId and surfaceId required")
		}
		return a.inspectPluginUI(id, p.DevUIInspectParams)
	case "eval":
		if p.Expr == "" {
			return nil, errors.New("ERR_INVALID_REQUEST: expression required")
		}
		return a.evalPlugin(id, p.Instance, p.Expr)
	case "reload":
		if p.WatchedDir != "" {
			pl := a.pluginHosts.managed(id)
			if pl == nil || !pl.IsExternal || pl.Root != p.WatchedDir {
				return nil, errors.New("watched development folder is no longer loaded")
			}
		}
		mode := plugin.ReloadSoft
		switch strings.ToLower(p.Mode) {
		case "soft":
		case "cold", "manifest":
			mode = plugin.ReloadManifest
		case "", "auto":
			pl := a.pluginHosts.managed(id)
			if pl == nil {
				return nil, errors.New("unknown plugin")
			}
			raw, e := a.pluginHosts.asset(id, "Info.json")
			if e != nil {
				return nil, e
			}
			m, e := plugin.ParseManifest(strings.NewReader(string(raw)))
			if e != nil || !reflect.DeepEqual(m, pl.Manifest) {
				mode = plugin.ReloadManifest
			}
		default:
			return nil, errors.New("ERR_INVALID_REQUEST: expected soft, cold or auto")
		}
		if e := a.Plugins.HotReload(id, mode); e != nil {
			return nil, e
		}
		if a.uiReady {
			mygo.App.WhenReady(a.pluginsChanged)
		}
		return map[string]any{"state": a.Plugins.State(id), "mode": []string{"soft", "cold"}[mode]}, nil
	case "dispatch":
		trace := plugin.NewTraceID()
		v, e := a.pluginHosts.dispatch(ctx, pluginui.ActionEvent{PluginID: id, SurfaceID: p.SurfaceID, Action: p.Action, TraceID: trace, Payload: p.Payload}, "global")
		if e != nil {
			return nil, e
		}
		logs := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, TraceID: trace})
		return map[string]any{"traceId": trace, "result": v, "logs": logs, "logCount": len(logs)}, nil
	case "open":
		e := a.devOpen(ctx, id, p.Target)
		return map[string]string{"target": p.Target}, e
	case "screenshot":
		foreign := strings.HasPrefix(p.Window, "plugin:") && !strings.HasPrefix(p.Window, "plugin:"+id+":") ||
			strings.HasPrefix(p.Window, "devtool:") && p.Window != "devtool:"+id
		if foreign && !a.Config.Bool(pluginDeveloperMode) {
			return nil, errors.New("ERR_PERMISSION_MISSING: different plugin window")
		}
		w := a.pluginHosts.window(p.Window)
		if !a.uiReady || w == nil || w.IsDestroyed() || !w.IsVisible() {
			return nil, fmt.Errorf("ERR_WINDOW_CLOSED: window %q is not open", p.Window)
		}
		png, e := w.CapturePage()
		if e != nil {
			return nil, e
		}
		if e = writeScreenshot(p.Out, png); e != nil {
			return nil, e
		}
		return map[string]any{"out": p.Out, "bytes": len(png)}, nil
	}
	return nil, errors.New("ERR_UNKNOWN_METHOD: unsupported operation")
}

func writeScreenshot(path string, png []byte) error {
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return errors.New("ERR_INVALID_REQUEST: expected .png output path")
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".beeplayer-*.png")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, err := f.Write(png)
	if e = f.Close(); e != nil || err != nil {
		return errors.Join(err, e)
	}
	return os.Rename(f.Name(), path)
}

func (a *Application) devSlots(id, window string) pluginui.RegistrySnapshot {
	s := a.PluginSlots.Snapshot()
	keep := map[string]bool{}
	s.Specs = slices.DeleteFunc(s.Specs, func(sp pluginui.SlotSpec) bool {
		if window != "" && sp.Window != window && !strings.HasPrefix(sp.ID, window+".") {
			return true
		}
		keep[sp.ID] = true
		return false
	})
	s.Mutations = slices.DeleteFunc(s.Mutations, func(m pluginui.SlotMutation) bool { return !keep[m.SlotID] || id != "" && m.PluginID != id })
	maps.DeleteFunc(s.Overrides, func(slot, owner string) bool { return !keep[slot] || id != "" && owner != id })
	maps.DeleteFunc(s.Conflicts, func(slot string, c pluginui.SlotConflict) bool {
		return !keep[slot] || id != "" && c.WinnerPluginID != id && !slices.Contains(c.Contenders, id)
	})
	return s
}

func (a *Application) inspectPluginUI(id string, p ipc.DevUIInspectParams) (any, error) {
	out := map[string]any{"pluginId": id, "surfaceId": p.SurfaceID}
	snap, ok := a.PluginSDUI.SurfaceSnapshot(id, p.SurfaceID)
	host, web := a.PluginSurfaces.Get(id, p.SurfaceID)
	if !ok && !web {
		return nil, errors.New("ERR_SURFACE_UNKNOWN: no such surface for plugin")
	}
	if ok {
		if p.Tree {
			out["tree"] = snap.Tree
		}
		out["revision"] = snap.Revision
		out["nodeCount"] = snap.NodeCount
		out["lastError"] = snap.LastError
	}
	if web {
		out["webview"] = host.State()
	}
	if p.State {
		state := map[string]any{}
		if web {
			state = host.StateSnapshot()
		}
		if hub := a.Plugins.StateHub(id); hub != nil {
			// Use the state file only for namespace discovery. Live values
			// (including writes since the last save) come from the hub.
			namespaces := []string{"default", "main", "app", "state", p.SurfaceID}
			var persisted map[string]json.RawMessage
			path := filepath.Join(a.dataDir, "plugin-data", id, "state.json")
			if raw, e := os.ReadFile(path); e == nil && json.Unmarshal(raw, &persisted) == nil {
				namespaces = slices.AppendSeq(namespaces, maps.Keys(persisted))
			}
			for _, key := range namespaces {
				if v := hub.Get(key, ""); v != nil {
					state[key] = v
				}
			}
		}
		out["state"] = state
	}
	return out, nil
}

func (a *Application) devOpen(ctx context.Context, id, target string) error {
	kind, value, _ := strings.Cut(target, ":")
	if kind == "detail" {
		if !a.Config.Bool(pluginDeveloperMode) {
			return errors.New("ERR_PERMISSION_MISSING: library details require developer mode")
		}
		if err := a.ensureMediaPlatform(); err != nil {
			return err
		}
		if _, err := a.LibraryDB.GetMediaItem(ctx, value); err != nil {
			return err
		}
	}
	run := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch kind {
		case "detail":
			if a.WelcomeWindow == nil {
				a.WelcomeWindow = a.newWelcomeWindow(Version)
			}
			a.showWelcome()
			a.WelcomeWindow.OpenDetail(value)
		case "welcome":
			if a.WelcomeWindow == nil {
				a.WelcomeWindow = a.newWelcomeWindow(Version)
			}
			if value != "" {
				for _, m := range a.PluginSlots.Snapshot().Mutations {
					if m.Surface.Route == value && id != m.PluginID && !a.Config.Bool(pluginDeveloperMode) {
						return errors.New("ERR_PERMISSION_MISSING: different plugin route")
					}
				}
			}
			a.showWelcome()
			if value != "" {
				a.WelcomeWindow.NavigatePluginRoute(value)
			}
		case "settings":
			if value != "" && !a.Config.Bool(pluginDeveloperMode) {
				for _, pl := range a.Plugins.Plugins() {
					if pl.Manifest.Identifier == id {
						continue
					}
					c := pl.Manifest.Contributes
					schema := pl.Manifest.SettingsSchema
					if schema != nil && schema.Page.ID == value || slices.ContainsFunc(c.SettingsPages, func(p plugin.Contribution) bool { return p.ID == value || p.Route == value }) {
						return errors.New("ERR_PERMISSION_MISSING: different plugin settings")
					}
				}
			}
			a.showSettings(value)
		case "devtool":
			if value == "" {
				value = id
			}
			if value != id && !a.Config.Bool(pluginDeveloperMode) {
				return errors.New("ERR_PERMISSION_MISSING: different plugin devtool")
			}
			if a.pluginHosts.managed(value) == nil {
				return errors.New("unknown plugin")
			}
			a.openPluginDevTool(value)
		case "main":
			if !a.uiReady {
				return errors.New("ERR_WINDOW_CLOSED: UI is not ready")
			}
			s := a.session(a.coreForOpen(false))
			if platform.IsSingleWindow() {
				a.presentPlayer(s)
			} else {
				s.Main.Show()
				a.pluginHosts.track("main:"+s.Core.Label(), s.Main.Window())
			}
		default:
			return errors.New("ERR_INVALID_REQUEST: unknown window target")
		}
		return nil
	}
	if !a.uiReady {
		a.pluginHosts.headlessMu.Lock()
		defer a.pluginHosts.headlessMu.Unlock()
		return run()
	}
	done := make(chan error, 1)
	mygo.App.WhenReady(func() { done <- run() })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case e := <-done:
		return e
	}
}
