package plugin

import (
	"errors"
	"fmt"
	"github.com/MoeForge/moejs"
)

type pluginMenuItem struct {
	id        uint64
	object    moejs.Value
	action    moejs.Value
	separator bool
	children  []*pluginMenuItem
}

func (i *PluginInstance) menuItem(v moejs.Value) (*pluginMenuItem, error) {
	id, e := i.rt.Get(v, "__id")
	if e != nil {
		return nil, e
	}
	x, e := i.rt.ToGo(id)
	if e != nil {
		return nil, e
	}
	n, ok := x.(int64)
	if !ok || i.menuEntries[uint64(n)] == nil {
		return nil, errors.New("invalid menu item")
	}
	return i.menuEntries[uint64(n)], nil
}
func (i *PluginInstance) newMenuItem(title string, action moejs.Value, options moejs.Value, separator bool) (moejs.Value, error) {
	i.menuNext++
	item := &pluginMenuItem{id: i.menuNext, action: action, separator: separator}
	enabled := !separator
	selected := false
	key := ""
	if options.IsObject() {
		if v, e := i.rt.Get(options, "enabled"); e == nil && !v.IsUndefined() {
			x, _ := i.rt.ToGo(v)
			enabled, _ = x.(bool)
		}
		if v, e := i.rt.Get(options, "selected"); e == nil && !v.IsUndefined() {
			x, _ := i.rt.ToGo(v)
			selected, _ = x.(bool)
		}
		if v, e := i.rt.Get(options, "keyBinding"); e == nil && !v.IsUndefined() {
			key = v.String()
		}
	}
	var obj moejs.Value
	add := moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		child, e := i.menuItem(moejs.Arg(a, 0))
		if e != nil {
			return moejs.Undefined(), e
		}
		if child == item {
			return moejs.Undefined(), errors.New("recursive menu")
		}
		item.children = append(item.children, child)
		arr, e := i.rt.Get(obj, "items")
		if e != nil {
			return moejs.Undefined(), e
		}
		push, e := i.rt.Get(arr, "push")
		if e != nil {
			return moejs.Undefined(), e
		}
		if _, e = i.rt.CallFunction(push, arr, child.object); e != nil {
			return moejs.Undefined(), e
		}
		return obj, nil
	})
	var e error
	obj, e = i.rt.FromGo(map[string]any{"__id": int64(item.id), "title": title, "selected": selected, "enabled": enabled, "keyBinding": key, "items": []any{}, "addSubMenuItem": add})
	if e != nil {
		return moejs.Undefined(), e
	}
	item.object = obj
	i.menuEntries[item.id] = item
	return obj, nil
}
func (i *PluginInstance) makeHostMenu(item *pluginMenuItem, seen map[uint64]bool) (MenuItem, error) {
	if seen[item.id] {
		return MenuItem{}, errors.New("recursive menu")
	}
	seen[item.id] = true
	defer delete(seen, item.id)
	title, e := i.rt.Get(item.object, "title")
	if e != nil {
		return MenuItem{}, e
	}
	enabled, e := i.rt.Get(item.object, "enabled")
	if e != nil {
		return MenuItem{}, e
	}
	selected, e := i.rt.Get(item.object, "selected")
	if e != nil {
		return MenuItem{}, e
	}
	en, _ := i.rt.ToGo(enabled)
	sel, _ := i.rt.ToGo(selected)
	on, _ := en.(bool)
	checked, _ := sel.(bool)
	out := MenuItem{Title: title.String(), Enabled: on, Checked: checked, Separator: item.separator}
	if !item.action.IsUndefined() && !item.action.IsNull() {
		out.Action = func() {
			i.loop.RunOnLoop(func(rt *moejs.Runtime) {
				if _, err := rt.CallFunction(item.action, moejs.Undefined(), item.object); err != nil {
					i.log("error", err.Error())
				}
			})
		}
	}
	for _, c := range item.children {
		x, e := i.makeHostMenu(c, seen)
		if e != nil {
			return MenuItem{}, e
		}
		out.Children = append(out.Children, x)
	}
	return out, nil
}
func (i *PluginInstance) menuAPI() map[string]any {
	return map[string]any{
		"item": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			return i.newMenuItem(moejs.Arg(a, 0).String(), moejs.Arg(a, 1), moejs.Arg(a, 2), false)
		}),
		"separator": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return i.newMenuItem("", moejs.Undefined(), moejs.Undefined(), true)
		}),
		"addItem": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.opts.Menu == nil {
				return moejs.Undefined(), errors.New("menu host unavailable")
			}
			item, e := i.menuItem(moejs.Arg(a, 0))
			if e != nil {
				return moejs.Undefined(), e
			}
			host, e := i.makeHostMenu(item, map[uint64]bool{})
			if e != nil {
				return moejs.Undefined(), e
			}
			if e = i.opts.Menu.AddItem(host); e != nil {
				return moejs.Undefined(), e
			}
			i.menuItems = append(i.menuItems, item)
			return moejs.Undefined(), nil
		}),
		"items": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			items := make([]moejs.Value, len(i.menuItems))
			for n, v := range i.menuItems {
				items[n] = v.object
			}
			return i.rt.FromGo(items)
		}),
		"removeAt": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return moejs.Undefined(), e
			}
			n, ok := v.(int64)
			if !ok || n < 0 || n >= int64(len(i.menuItems)) {
				return moejs.Bool(false), nil
			}
			if i.opts.Menu == nil {
				return moejs.Undefined(), errors.New("menu host unavailable")
			}
			if e = i.opts.Menu.RemoveAt(int(n)); e != nil {
				return moejs.Undefined(), e
			}
			i.menuItems = append(i.menuItems[:n], i.menuItems[n+1:]...)
			return moejs.Bool(true), nil
		}),
		"removeAllItems": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			if i.opts.Menu == nil {
				return moejs.Undefined(), errors.New("menu host unavailable")
			}
			if e := i.opts.Menu.RemoveAllItems(); e != nil {
				return moejs.Undefined(), e
			}
			i.menuItems = nil
			return moejs.Undefined(), nil
		}),
		"forceUpdate": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			if i.opts.Menu == nil {
				return moejs.Undefined(), fmt.Errorf("menu host unavailable")
			}
			return moejs.Undefined(), i.opts.Menu.ForceUpdate()
		}),
	}
}
