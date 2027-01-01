package plugin

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
)

//go:embed bridge.js
var bridgeSource string

func (i *PluginInstance) installBridge() error {
	s, err := moejs.CompileScript("builtin:bridge", bridgeSource)
	if err != nil {
		return err
	}
	_, err = i.rt.RunScript(s)
	return err
}

type hostMethod func(context.Context, HostCall) (HostResult, error)
type bridge map[string]map[string]any

func (i *PluginInstance) bind(b bridge, host hostMethod, ns, permission, names string) {
	if b[ns] == nil {
		b[ns] = map[string]any{}
	}
	for _, name := range strings.Fields(names) {
		method := ns + "." + name
		b[ns][name] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if err := i.checkPermission(permission); err != nil {
				return moejs.Undefined(), err
			}
			data, err := i.rt.ToGo(moejs.Arg(args, 0))
			if err != nil {
				return moejs.Undefined(), err
			}
			values, ok := data.([]any)
			if !ok {
				return moejs.Undefined(), errors.New("expected argument array")
			}
			if err = i.validateCall(method, values); err != nil {
				return moejs.Undefined(), err
			}
			if host == nil {
				return moejs.Undefined(), fmt.Errorf("%s host unavailable", ns)
			}
			obj, err := i.readCallbacks(args)
			if err != nil {
				return moejs.Undefined(), err
			}
			if _, ok := obj.methods["0.execute"]; method == "agent.registerTool" && !ok {
				return moejs.Undefined(), errors.New("agent tool requires execute")
			}
			if permission != "" && !i.opts.Manifest.HasPermission(permission) {
				obj.optionalPermission = permission
			}
			call := i.hostCall(method, values, obj)
			i.callbackID++
			id := i.callbackID
			obj.registration = id
			i.callbacks[id] = obj
			// A synchronous host operation shares the task deadline. Plugin
			// shutdown must also release calls waiting on the native UI.
			ctx, cancel := context.WithCancel(i.ctx)
			defer cancel()
			if task := i.loop.TaskContext(); task != nil {
				stop := context.AfterFunc(task, cancel)
				defer stop()
			}
			result, e := host(ctx, call)
			if e != nil {
				delete(i.callbacks, id)
				if result.Release != nil {
					result.Release()
				}
				code, _, _ := strings.Cut(e.Error(), ":")
				if Hint(code) == "" {
					code = ""
				}
				i.diagnose(DiagRecord{Level: "error", Source: "host.rpc", Msg: e.Error(), Code: code, TraceID: call.TraceID})
				return moejs.Undefined(), e
			}
			if result.Release != nil || len(obj.methods) > 0 {
				off := i.disposer(id, result.Release)
				if result.Value == nil {
					return off, nil
				}
			} else {
				delete(i.callbacks, id)
			}
			v, e := jsonCopy(result.Value)
			if e != nil {
				return moejs.Undefined(), e
			}
			return i.rt.FromGo(v)
		})
	}
}

// Only the owner loop touches the callable values. A host can retain
// these adapters, including while another generation starts up.
func (i *PluginInstance) hostCall(method string, values []any, obj *extensionObject) HostCall {
	call := HostCall{AllowsNetwork: i.opts.Manifest.AllowsNetwork, PluginID: i.opts.Manifest.Identifier, Instance: i.opts.Label, Method: method, Args: values, Callbacks: map[string]HostCallback{}, TraceID: NewTraceID()}
	call.HasPermission = i.hasPermission
	if t := i.traceID.Load(); t != nil {
		call.TraceID = *t
	}
	if call.Instance == "" {
		call.Instance = "global"
	}
	for k := range obj.methods {
		call.Callbacks[k] = func(ctx context.Context, v ...any) (any, error) {
			var inputs []any
			if len(v) == 0 {
				inputs = []any{nil}
			} else {
				inputs = make([]any, len(v))
				for idx, raw := range v {
					copied, e := jsonCopy(raw)
					if e != nil {
						return nil, e
					}
					inputs[idx] = copied
				}
			}
			if m, ok := inputs[0].(map[string]any); ok && m["traceId"] == nil {
				m["traceId"] = NewTraceID()
			}
			if method == "agent.registerTool" && k == "0.execute" {
				spec := values[0].(map[string]any)
				if spec["readOnly"] != true {
					approval, ok := i.opts.Agent.(ToolApprovalHost)
					if !ok {
						return nil, fmt.Errorf("%s: write tool approval unavailable", ERR_PERMISSION_MISSING)
					}
					if e := approval.ApproveTool(ctx, call.PluginID, spec["name"].(string), inputs[0]); e != nil {
						return nil, e
					}
				}
			}
			var result any
			start := time.Now()
			e := obj.callArgs(ctx, k, inputs, &result)
			if strings.HasPrefix(method, "vfs.register") {
				level, msg := "debug", strings.TrimPrefix(k, "0.")
				fields := map[string]any{}
				if rows, ok := result.([]any); ok {
					fields["count"] = len(rows)
				}
				if len(inputs) > 0 {
					if instance, ok := inputs[len(inputs)-1].(map[string]any); ok {
						if id, ok := instance["sourceId"].(string); ok {
							fields["sourceId"] = id
						}
					}
				}
				if e != nil {
					level = "error"
					msg += " failed: " + e.Error()
				}
				i.diagnose(DiagRecord{Source: "vfs", Level: level, Msg: msg, Fields: fields, DurationMs: float64(time.Since(start).Microseconds()) / 1000})
			}
			return result, e
		}
	}

	return call
}

func (i *PluginInstance) readCallbacks(args []moejs.Value) (*extensionObject, error) {
	keys, e := i.rt.ToGo(moejs.Arg(args, 1))
	if e != nil {
		return nil, e
	}
	obj := &extensionObject{instance: i, object: moejs.Arg(args, 2), methods: map[string]moejs.Value{}}
	names, ok := keys.([]any)
	if !ok {
		return nil, errors.New("invalid callback list")
	}
	for _, k := range names {
		key, ok := k.(string)
		if !ok {
			return nil, errors.New("invalid callback key")
		}
		fn, e := i.rt.Get(obj.object, key)
		if e != nil || !engine.IsCallable(fn) {
			return nil, fmt.Errorf("%s is not callable", key)
		}
		obj.methods[key] = fn
	}
	return obj, nil
}

func (i *PluginInstance) addV2(api map[string]any) {
	api["capabilities"] = i.capabilitiesAPI()
	api["db"] = i.dbAPI()
	api["state"] = i.stateAPI()
	api["preferences"] = i.preferencesAPI()
	api["secrets"] = i.secretsAPI()
	api["extensions"] = i.extensionAPI()
	b := bridge{}
	var ui, theme hostMethod
	if i.opts.UI != nil {
		ui = i.opts.UI.UI
	}
	if i.opts.Theme != nil {
		theme = i.opts.Theme.Theme
	}
	i.bind(b, ui, "ui", PermissionUISlots, "registerSurface mount render patch")
	i.bind(b, ui, "ui", PermissionUIModify, "modifySlot removeSlot setLayout resetLayout")
	i.bind(b, ui, "ui", "", "getLayout")
	i.bind(b, theme, "theme", "", "get onChange")
	i.bind(b, theme, "theme", PermissionThemeOverride, "register registerTheme patch override reset")
	i.bindWindows(b)
	i.bindStage(b)
	i.bindMedia(b)
	if i.opts.VFS == nil && i.opts.Source != nil {
		delete(b["vfs"], "registerProvider")
		api["vfs"] = map[string]any{"registerProvider": i.extensionRegistration(PermissionBeePlayerSource, i.registerSource)}
	}
	bindings := map[string]any{}
	for k, v := range b {
		bindings[k] = v
	}
	api["_bind"] = bindings
}

func protectedSlot(s string) bool {
	s = strings.ToLower(s)
	for _, v := range []string{"settings.page.plugin", "trafficlight", "windowcontrols", "systembuttons", "titlebar.close", "titlebar.minimize", "titlebar.maximize", "permission", "safemode", "devtool"} {
		if strings.Contains(s, v) {
			return true
		}
	}
	return false
}

func (i *PluginInstance) validateCall(method string, args []any) error {
	deny := func(code, msg string) error {
		i.diagnose(DiagRecord{Level: "error", Source: "host.rpc", Code: code, Msg: msg})
		return fmt.Errorf("%s: %s", code, msg)
	}
	var first any
	if len(args) > 0 {
		first = args[0]
	}
	spec, _ := first.(map[string]any)
	switch method {
	case "theme.register", "theme.registerTheme":
		for _, a := range args {
			if m, ok := a.(map[string]any); ok {
				for k := range m {
					if strings.EqualFold(k, "layout") {
						return i.checkPermission(PermissionUIModify)
					}
				}
			}
		}
	case "ui.modifySlot", "ui.removeSlot", "ui.mount":
		for _, a := range args {
			if s, ok := a.(string); ok && protectedSlot(s) {
				return deny(ERR_SLOT_PROTECTED, "protected slot "+s)
			}
			if m, ok := a.(map[string]any); ok {
				for _, k := range []string{"slot", "slotId", "targetAnchor", "anchor"} {
					if s, _ := m[k].(string); protectedSlot(s) {
						return deny(ERR_SLOT_PROTECTED, "protected anchor "+s)
					}
				}
				if kind, _ := m["kind"].(string); kind == "replace" || kind == "reorder" || kind == "hide" {
					if e := i.checkPermission(PermissionUIModify); e != nil {
						return e
					}
				}
			}
		}
	case "ui.render", "ui.patch":
		if len(args) == 0 {
			return deny(ERR_SDUI_SCHEMA, "missing surface tree")
		}
		if nodeCount(args[len(args)-1]) > 2000 {
			return deny(ERR_SDUI_SCHEMA, "surface exceeds 2,000 nodes")
		}
	case "agent.registerTool":
		name, _ := spec["name"].(string)
		if !extensionID.MatchString(name) {
			return errors.New("invalid tool name")
		}
		spec["name"] = "plugin__" + strings.ReplaceAll(i.opts.Manifest.Identifier, ".", "_") + "__" + name
		spec["readOnly"] = spec["readOnly"] == true
	case "shaders.register":
		file, _ := first.(string)
		if spec != nil {
			file, _ = spec["path"].(string)
		}
		if len(args) > 1 {
			file, _ = args[1].(string)
		}
		if !strings.HasPrefix(file, "@plugin/shaders/") || !strings.HasSuffix(file, ".glsl") || !validShader(i.root, file) {
			return deny(ERR_PERMISSION_MISSING, "shader must be a bundled @plugin/shaders/*.glsl file")
		}
	case "extman.call", "extman.invoke":
		for _, ext := range i.opts.Manifest.RequiredExtensions {
			if ext.ID == first {
				return nil
			}
		}
		return deny(ERR_PERMISSION_MISSING, "extension missing from requiredExtensions")
	}
	return nil
}

func nodeCount(v any) int {
	n := 0
	switch x := v.(type) {
	case []any:
		for _, a := range x {
			n += nodeCount(a)
			if n > 2000 {
				break
			}
		}
	case map[string]any:
		n = 1
		for _, k := range []string{"children", "node", "child"} {
			n += nodeCount(x[k])
		}
	}
	return n
}
