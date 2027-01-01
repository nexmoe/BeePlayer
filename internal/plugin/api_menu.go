package plugin

import (
	"errors"
	"strconv"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
)

type pluginMenuItem struct {
	id        uint64
	object    moejs.Value
	action    moejs.Value
	separator bool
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
	if !ok || i.menuEntries[uint64(n)] == nil || i.menuEntries[uint64(n)].object.AsObject() != v.AsObject() {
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
	key, e := i.rt.Get(item.object, "keyBinding")
	if e != nil {
		return MenuItem{}, e
	}
	out := MenuItem{Title: title.String(), Enabled: on, Checked: checked, Separator: item.separator}
	if !key.IsUndefined() && !key.IsNull() {
		out.KeyBinding = key.String()
	}
	if !item.action.IsUndefined() && !item.action.IsNull() {
		out.Action = func() {
			i.loop.RunOnLoop(func(rt *moejs.Runtime) {
				if _, err := i.invokeCallback(true, item.action, moejs.Undefined(), item.object); err != nil {
					i.log("error", err.Error())
				}
			})
		}
	}
	items, e := i.rt.Get(item.object, "items")
	if e != nil {
		return MenuItem{}, e
	}
	if !engine.IsArray(items) {
		return MenuItem{}, errors.New("menu items must be an array")
	}
	length, e := i.rt.Get(items, "length")
	if e != nil {
		return MenuItem{}, e
	}
	n := int(length.AsNumber())
	for j := 0; j < n; j++ {
		v, e := i.rt.Get(items, strconv.Itoa(j))
		if e != nil {
			return MenuItem{}, e
		}
		child, e := i.menuItem(v)
		if e != nil {
			return MenuItem{}, e
		}
		hostChild, e := i.makeHostMenu(child, seen)
		if e != nil {
			return MenuItem{}, e
		}
		out.Children = append(out.Children, hostChild)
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
			return engine.ObjectValue(i.rt.Realm().NewArrayFromSlice(items)), nil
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
				return moejs.Undefined(), errors.New("menu host unavailable")
			}
			items := make([]MenuItem, 0, len(i.menuItems))
			for _, entry := range i.menuItems {
				item, err := i.makeHostMenu(entry, map[uint64]bool{})
				if err != nil {
					return moejs.Undefined(), err
				}
				items = append(items, item)
			}
			if host, ok := i.opts.Menu.(interface{ ReplaceItems([]MenuItem) error }); ok {
				return moejs.Undefined(), host.ReplaceItems(items)
			}
			if err := i.opts.Menu.RemoveAllItems(); err != nil {
				return moejs.Undefined(), err
			}
			for _, item := range items {
				if err := i.opts.Menu.AddItem(item); err != nil {
					return moejs.Undefined(), err
				}
			}
			return moejs.Undefined(), i.opts.Menu.ForceUpdate()
		}),
	}
}
