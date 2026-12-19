package plugin

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/MoeForge/moejs"
)

// MessageHub routes messages between the global and player instances of one plugin.
type MessageHub struct {
	mu      sync.RWMutex
	global  *PluginInstance
	players map[string]*PluginInstance
}

func (h *MessageHub) attach(i *PluginInstance) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i.opts.Player == nil && i.opts.Label == "" {
		if h.global != nil {
			return errors.New("global instance already registered")
		}
		h.global = i
		return nil
	}
	label := i.opts.Label
	if label == "" {
		label = i.opts.Player.Label()
	}
	if h.players == nil {
		h.players = make(map[string]*PluginInstance)
	}
	if h.players[label] != nil {
		return errors.New("player already registered")
	}
	h.players[label] = i
	i.label = label
	return nil
}
func (h *MessageHub) detach(i *PluginInstance) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.global == i {
		h.global = nil
	}
	if h.players[i.label] == i {
		delete(h.players, i.label)
	}
}
func (h *MessageHub) post(sender *PluginInstance, target, name string, data any) error {
	// Copy data by value: JS values are never shared between runtimes.
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	h.mu.RLock()
	var dest []*PluginInstance
	if sender == h.global {
		if target == "" {
			for _, p := range h.players {
				dest = append(dest, p)
			}
		} else if p := h.players[target]; p != nil {
			dest = append(dest, p)
		}
	} else if h.global != nil {
		dest = append(dest, h.global)
	}
	h.mu.RUnlock()
	for _, p := range dest {
		p := p
		p.loop.RunOnLoop(func(rt *moejs.Runtime) {
			cb, ok := p.messages[name]
			if !ok {
				return
			}
			var value any
			if json.Unmarshal(b, &value) != nil {
				return
			}
			v, e := rt.FromGo(value)
			if e != nil {
				return
			}
			senderLabel := moejs.Null()
			if sender.label != "" {
				senderLabel = moejs.String(sender.label)
			}
			_, _ = rt.CallFunction(cb, moejs.Undefined(), v, senderLabel)
		})
	}
	return nil
}
func (i *PluginInstance) globalAPI() map[string]any {
	return map[string]any{
		"onMessage": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			i.messages[moejs.Arg(a, 0).String()] = moejs.Arg(a, 1)
			return moejs.Undefined(), nil
		}),
		"getLabel": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return moejs.String(i.label), nil
		}),
		"createPlayerInstance": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.opts.Global == nil {
				return moejs.Undefined(), errors.New("global host unavailable")
			}
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return moejs.Undefined(), e
			}
			m, _ := v.(map[string]any)
			label, e := i.opts.Global.CreatePlayerInstance(m)
			return moejs.String(label), e
		}),
		"postMessage": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.opts.Hub == nil {
				return moejs.Undefined(), errors.New("message hub unavailable")
			}
			target := ""
			offset := 0
			if i.opts.Player == nil && i.label == "" {
				if len(a) > 0 && !a[0].IsNull() && !a[0].IsUndefined() {
					target = a[0].String()
				}
				offset = 1
			}
			data, e := i.rt.ToGo(moejs.Arg(a, offset+1))
			if e != nil {
				return moejs.Undefined(), e
			}
			return moejs.Undefined(), i.opts.Hub.post(i, target, moejs.Arg(a, offset).String(), data)
		}),
	}
}
