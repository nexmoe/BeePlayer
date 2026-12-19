package plugin

import (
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
	return i.loadModule(base, moejs.Arg(args, 0).String())
}
func (i *PluginInstance) loadModule(base, spec string) (moejs.Value, error) {
	name, err := modulePath(base, spec)
	if err != nil {
		return moejs.Undefined(), err
	}
	if m, ok := i.modules[name]; ok {
		return i.rt.Get(m, "exports")
	}
	source, err := i.root.ReadFile(name)
	if err != nil {
		return moejs.Undefined(), err
	}
	script, err := moejs.CompileFunction(name, "module, exports", string(source), moejs.FunctionOptions{})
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
	source, err := i.root.ReadFile(name)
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
