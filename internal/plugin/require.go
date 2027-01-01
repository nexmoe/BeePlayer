package plugin

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/MoeForge/moejs"
)

func modulePath(base, spec string) (string, error) {
	if spec == "" || strings.HasPrefix(spec, "/") || strings.Contains(spec, `\`) || strings.Contains(spec, ":") {
		return "", fmt.Errorf("invalid module path %q", spec)
	}
	name := path.Clean(path.Join(path.Dir(base), spec))
	if !fs.ValidPath(name) || name == "." {
		return "", fmt.Errorf("module escapes plugin root: %q", spec)
	}
	return name, nil
}

func (i *PluginInstance) require(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	base := ""
	if len(i.stack) > 0 {
		base = i.stack[len(i.stack)-1]
	}
	return i.loadModule(base, moejs.Arg(args, 0).String(), false)
}

func (i *PluginInstance) loadModule(base, spec string, entry bool) (moejs.Value, error) {
	if !entry && spec == "beeplayer/ui" && i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		if m, ok := i.modules[uiModuleKey]; ok {
			return m, nil
		}
		script, e := moejs.CompileScript(uiModuleKey, "(()=>{"+uiModule(false)+"})()")
		if e != nil {
			return moejs.Undefined(), e
		}
		v, e := i.rt.RunScript(script)
		if e == nil {
			i.modules[uiModuleKey] = v
		}
		return v, e
	}
	name, err := modulePath(base, spec)
	if err != nil {
		return moejs.Undefined(), err
	}
	if m, ok := i.modules[name]; ok {
		return i.rt.Get(m, "exports")
	}
	source, err := fs.ReadFile(i.root, name)
	if err != nil {
		return moejs.Undefined(), err
	}
	script, err := moejs.CompileFunction(name, "module, exports", string(source), moejs.FunctionOptions{})
	// Decide the entry format before executing any user code. CommonJS
	// exceptions must never re-run the script as an ES module.
	if entry && i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && (err != nil || strings.HasSuffix(name, ".mjs")) {
		mod, e := moejs.Compile(name, string(source))
		if e != nil {
			return moejs.Undefined(), e
		}
		i.esm[name] = mod
		linked, e := moejs.Link(mod, i.resolveESM)
		if e != nil {
			return moejs.Undefined(), e
		}
		return moejs.Undefined(), i.rt.Load(linked)
	}
	if err != nil {
		return moejs.Undefined(), err
	}
	module, err := i.rt.FromGo(map[string]any{"exports": map[string]any{}})
	if err != nil {
		return moejs.Undefined(), err
	}
	exports, err := i.rt.Get(module, "exports")
	if err != nil {
		return moejs.Undefined(), err
	}
	i.modules[name] = module
	fn, err := i.rt.RunScript(script)
	if err == nil {
		i.stack = append(i.stack, name)
		_, err = i.rt.CallFunction(fn, moejs.Undefined(), module, exports)
		i.stack = i.stack[:len(i.stack)-1]
	}
	if err != nil {
		delete(i.modules, name)
		return moejs.Undefined(), err
	}
	return i.rt.Get(module, "exports")
}

func (i *PluginInstance) resolveESM(ref moejs.Referrer, spec string) (*moejs.Module, error) {
	if spec == "beeplayer/ui" && i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		if m := i.esm[uiModuleKey]; m != nil {
			return m, nil
		}
		m, e := moejs.Compile(uiModuleKey, uiModule(true))
		if e == nil {
			i.esm[uiModuleKey] = m
		}
		return m, e
	}
	base := ""
	if ref != nil && ref.Name() != "<eval>" {
		base = ref.Name()
	}
	name, err := modulePath(base, spec)
	if err != nil {
		return nil, err
	}
	if m := i.esm[name]; m != nil {
		return m, nil
	}
	source, err := fs.ReadFile(i.root, name)
	if err != nil {
		return nil, err
	}
	m, err := moejs.Compile(name, string(source))
	if err != nil {
		return nil, err
	}
	i.esm[name] = m
	return m, nil
}

//go:embed ui-kit.js
var kitSource string

const uiModuleKey = "builtin:beeplayer/ui"

func uiModule(esm bool) string {
	names := strings.Fields("row column grid card section heading text badge tag icon image markdown kv stat button iconButton toggle checkbox select segmented input textarea slider searchInput form posterCard wideCard episodeRow timePill progressBar list table banner empty divider spacer scroll split tabs accordion avatar code radioGroup numberInput colorPicker filePicker mediaSpecs trackPicker progress skeleton popoverTrigger contextMenu")
	raw, _ := json.Marshal(names)
	src := "const components=" + string(raw) + ";\n" + kitSource + "\n"
	if esm {
		return src + "export {h}; export const {" + strings.Join(names, ",") + "}=kit;export default kit;"
	}
	return src + "return kit;"
}

func (i *PluginInstance) runEntry(entry string) error {
	_, err := i.loadModule("", entry, true)
	return err
}
