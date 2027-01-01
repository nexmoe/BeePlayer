package plugincmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/MoeForge/moejs/syntax"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/plugin/testharness"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Use the runtime parser. Only evaluate literal data. Never execute the
// plugin, import its dependencies or substitute values for unknown calls.
type jsAudit struct {
	*audit
	aliases map[*syntax.Binding]string
}

func (a *audit) javascript() {
	j := &jsAudit{audit: a, aliases: map[*syntax.Binding]string{}}
	s, err := syntax.ParseScript(a.file, a.source, syntax.Options{})
	var root syntax.Node = s
	var file *syntax.File
	if err != nil {
		mod, e := syntax.ParseModule(a.file, a.source, syntax.Options{})
		if e != nil {
			line := 1
			if parse, ok := e.(*syntax.Error); ok {
				line = parse.Line
			}
			a.issue(line, plugin.ERR_MANIFEST_INVALID, e.Error(), "Check JavaScript syntax with moejs.")
			return
		}
		root = mod
		file = mod.File
	} else {
		file = s.File
	}
	syntax.Inspect(root, func(n syntax.Node) bool {
		pos, _ := n.Range()
		line := file.Line(pos)
		switch x := n.(type) {
		case *syntax.Declarator:
			name := j.name(x.Init)
			j.alias(x.Target, name)
		case *syntax.ImportDecl:
			j.module(line, x.Source.Value)
			for _, s := range x.Specs {
				j.alias(s.Local, x.Source.Value+"."+s.Imported.Name)
			}
			if x.Namespace != nil {
				j.alias(x.Namespace, x.Source.Value)
			}
			if x.Default != nil {
				j.alias(x.Default, x.Source.Value)
			}
		case *syntax.CallExpr:
			j.call(x, line)
		}
		return true
	})
}

func (j *jsAudit) alias(p syntax.Pattern, name string) {
	if name == "" {
		return
	}
	switch x := p.(type) {
	case *syntax.Ident:
		if x.Binding != nil {
			j.aliases[x.Binding] = name
		}
	case *syntax.ObjectPattern:
		for _, prop := range x.Props {
			j.alias(prop.Value, name+"."+key(prop.Key))
		}
	}
}

func key(e syntax.Expr) string {
	switch x := e.(type) {
	case *syntax.Ident:
		return x.Name
	case *syntax.StringLit:
		return x.Value
	}
	return ""
}

func (j *jsAudit) name(e syntax.Expr) string {
	switch x := e.(type) {
	case *syntax.Ident:
		if v := j.aliases[x.Binding]; v != "" {
			return v
		}
		if x.Binding == nil {
			return x.Name
		}
	case *syntax.MemberExpr:
		name := j.name(x.Object)
		if name == "globalThis" {
			return key(x.Prop)
		}
		if name != "" {
			return name + "." + key(x.Prop)
		}
	case *syntax.CallExpr:
		if j.name(x.Callee) == "require" && len(x.Args) > 0 {
			return key(x.Args[0])
		}
	}
	return ""
}

func (j *jsAudit) call(c *syntax.CallExpr, line int) {
	name := j.name(c.Callee)
	arg := func(i int) syntax.Expr {
		if i < 0 || i >= len(c.Args) {
			return nil
		}
		return c.Args[i]
	}
	first, _ := literal(arg(0)).(string)
	if name == "require" {
		j.module(line, first)
		return
	}
	if strings.HasPrefix(name, compat.LegacyNamespace+".") {
		j.issue(line, plugin.ERR_MANIFEST_INVALID, "This legacy plugin API is unsupported", "Use the BeePlayer plugin API.")
		return
	}
	perm := j.perms[name]
	if j.m.BeePlayerAPIVersion < 2 && strings.HasPrefix(name, "beeplayer.") {
		switch perm {
		case plugin.PermissionExec:
			perm = plugin.PermissionFileSystem
		case plugin.PermissionSecrets:
			perm = ""
		}
	}
	j.permission(line, perm, name)
	if strings.HasPrefix(name, "beeplayer.http.") {
		j.network(line, first)
	}
	switch name {
	case "beeplayer.core.open", "beeplayer.playlist.add":
		if strings.HasPrefix(first, "https://") || strings.HasPrefix(first, "http://") {
			j.permission(line, plugin.PermissionNetwork, name)
			j.network(line, first)
		} else if first != "" {
			j.permission(line, plugin.PermissionFileSystem, name)
		}
	case "beeplayer.library.registerDetailSection":
		if obj, ok := literal(arg(0)).(map[string]any); ok {
			if s, ok := obj["loadFile"].(string); ok {
				j.asset(line, s)
			}
		}
	case "beeplayer.overlay.loadFile", "beeplayer.sidebar.loadFile", "beeplayer.standaloneWindow.loadFile":
		j.asset(line, first)
	case "beeplayer.http.download":
		j.permission(line, plugin.PermissionFileSystem, name)
	case "beeplayer.mpv.shaders.register":
		if s, _ := literal(arg(len(c.Args) - 1)).(string); s != "" {
			j.asset(line, s)
		}
	case "beeplayer.ui.setLayout":
		if obj, ok := literal(arg(0)).(map[string]any); ok {
			j.checkLayout(line, obj)
		}
	case "beeplayer.theme.patch", "beeplayer.theme.override":
		if obj, ok := literal(arg(0)).(map[string]any); ok {
			if inner, ok := obj["tokens"].(map[string]any); ok {
				obj = inner
			}
			j.checkTokens(line, obj)
		}
	case "beeplayer.theme.register", "beeplayer.theme.registerTheme":
		presetArg := arg(0)
		if first != "" && len(c.Args) > 1 {
			presetArg = arg(1)
		}
		if lit, ok := presetArg.(*syntax.ObjectLit); ok {
			for _, p := range lit.Props {
				if strings.EqualFold(key(p.Key), "layout") {
					j.permission(line, plugin.PermissionUIModify, name+".layout")
				}
			}
		}
		if obj, ok := literal(presetArg).(map[string]any); ok {
			if base, ok := obj["base"].(string); ok && base != "" && base != "dark" && base != "light" {
				j.issue(line, plugin.ERR_MANIFEST_INVALID, fmt.Sprintf("invalid theme base %q (expected dark or light)", base), "Use \"dark\" or \"light\" for theme base.")
			}
			if rawLayout, ok := obj["layout"]; ok {
				j.permission(line, plugin.PermissionUIModify, name+".layout")
				j.checkLayout(line, rawLayout)
			}
			if rawTokens, ok := obj["tokens"].(map[string]any); ok {
				j.checkTokens(line, rawTokens)
			}
		}
	case "beeplayer.ui.mount", "beeplayer.ui.modifySlot":
		var v plugin.Contribution
		data, _ := json.Marshal(literal(arg(len(c.Args) - 1)))
		_ = json.Unmarshal(data, &v)
		if first != "" {
			v.Slot = first
		}
		if v.Slot == "" && v.SlotID == "" {
			return
		}
		if v.ID == "" {
			v.ID = "dynamic"
		}
		if v.Kind == "" && name == "beeplayer.ui.modifySlot" {
			v.Kind = "hide"
		}
		m := plugin.Manifest{Identifier: j.m.Identifier, Contributes: plugin.Contributes{SlotMutations: []plugin.Contribution{v}}}
		j.mutation(line, testharness.StaticMutations(m)[0])
	}
	var tree any
	if name == "beeplayer.ui.render" || memberName(c.Callee) == "render" {
		root := arg(len(c.Args) - 1)
		if ctor, ok := root.(*syntax.CallExpr); ok && j.name(ctor.Callee) == "Array.from" && len(ctor.Args) > 0 {
			if config, ok := literal(ctor.Args[0]).(map[string]any); ok {
				if n, _ := config["length"].(float64); n > pluginui.MaxSDUINodes {
					j.issue(line, plugin.ERR_SDUI_SCHEMA, fmt.Sprintf("surface exceeds %d nodes", pluginui.MaxSDUINodes), "")
				}
			}
		}
		tree = literal(root)
		if obj, ok := root.(*syntax.ObjectLit); ok {
			for _, p := range obj.Props {
				if key(p.Key) == "type" && literal(p.Value) == nil {
					return
				}
			}
		}
	} else if strings.HasPrefix(name, "beeplayer/ui.") {
		typ := strings.TrimPrefix(name, "beeplayer/ui.")
		props := literal(arg(0))
		if typ == "h" {
			typ = first
			props = literal(arg(1))
		} else if _, ok := props.(string); ok {
			props = literal(arg(1))
		}
		if typ == "" {
			return
		}
		p, _ := props.(map[string]any)
		delete(p, "key")
		tree = map[string]any{"type": typ, "props": p}
		if p == nil {
			tree = map[string]any{"type": typ}
		}
	}
	if tree != nil {
		obj, ok := tree.(map[string]any)
		if !ok {
			return
		}
		if _, ok := obj["type"].(string); !ok && name != "beeplayer.ui.render" {
			return
		}
		var node pluginui.SDUINode
		data, _ := json.Marshal(obj)
		err := json.Unmarshal(data, &node)
		if err == nil {
			err = pluginui.ValidateSDUITree(&node, pluginui.MaxSDUINodes)
		}
		if err != nil {
			j.issue(line, plugin.ERR_SDUI_SCHEMA, err.Error(), "")
		}
	}
}

func (j *jsAudit) checkLayout(line int, raw any) {
	data, err := json.Marshal(raw)
	if err != nil {
		return
	}
	var layout pluginui.Layout
	if err := json.Unmarshal(data, &layout); err != nil {
		j.issue(line, plugin.ERR_MANIFEST_INVALID, err.Error(), "Use valid layout fields and DIP ranges.")
	}
}

func (j *jsAudit) checkTokens(line int, raw map[string]any) {
	tokens := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			j.issue(line, plugin.ERR_MANIFEST_INVALID, fmt.Sprintf("token %q must be a string", k), "Use valid hex colors and string appearance tokens.")
			continue
		}
		tokens[k] = s
	}
	if err := pluginui.ValidateTokens(tokens); err != nil {
		j.issue(line, plugin.ERR_MANIFEST_INVALID, err.Error(), "Use valid hex colors and supported appearance tokens.")
	}
}

func memberName(e syntax.Expr) string {
	if m, ok := e.(*syntax.MemberExpr); ok {
		return key(m.Prop)
	}
	return ""
}

func literal(e syntax.Expr) any {
	switch x := e.(type) {
	case *syntax.StringLit:
		return x.Value
	case *syntax.NumberLit:
		return x.Value
	case *syntax.BoolLit:
		return x.Value
	case *syntax.ObjectLit:
		m := map[string]any{}
		for _, p := range x.Props {
			if k := key(p.Key); k != "" && !p.Computed {
				if v := literal(p.Value); v != nil {
					m[k] = v
				}
			}
		}
		return m
	case *syntax.ArrayLit:
		arr := []any{}
		for _, v := range x.Elems {
			if val := literal(v); val != nil {
				arr = append(arr, val)
			}
		}
		return arr
	}
	return nil
}
