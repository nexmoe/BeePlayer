package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) loadPreferences() error {
	data := map[string]any{}
	if file := i.opts.PreferencesPath; file != "" {
		raw, err := os.ReadFile(file)
		if err == nil {
			if err = json.Unmarshal(raw, &data); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return i.opts.prefs.CreateStore("preferences", data, false)
}

func (i *PluginInstance) syncPreferences() error {
	if i.opts.PreferencesPath == "" {
		return errors.New("preferences path not configured")
	}
	h := i.opts.prefs
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.staging {
		h.syncPath = i.opts.PreferencesPath
		return nil
	}
	return writeJSON(i.opts.PreferencesPath, h.stores["preferences"])
}

func (i *PluginInstance) validatePreference(key string, val any) error {
	schema := i.opts.Manifest.SettingsSchema
	if schema == nil || i.opts.Manifest.BeePlayerAPIVersion != BeePlayerAPIVersionV2 {
		return nil
	}
	for _, section := range schema.Sections {
		for _, item := range section.Items {
			if item.Key != key {
				continue
			}
			valid := false
			switch item.Type {
			case "toggle":
				_, valid = val.(bool)
			case "number", "slider":
				n, ok := val.(float64)
				valid = ok && (item.Min == item.Max || n >= item.Min && n <= item.Max)
			case "select":
				for _, opt := range item.Options {
					if m, ok := opt.(map[string]any); ok {
						opt = m["value"]
					}
					if reflect.DeepEqual(opt, val) {
						valid = true
						break
					}
				}
			case "secret":
				return errors.New("use beeplayer.secrets for secret settings")
			case "input", "path", "color":
				_, valid = val.(string)
			}
			if !valid {
				return fmt.Errorf("invalid %s value for %s", item.Type, key)
			}
		}
	}
	return nil
}

func (i *PluginInstance) preferencesAPI() map[string]any {
	h := i.opts.prefs
	return map[string]any{
		"get": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			key := moejs.Arg(a, 0).String()
			h.mu.RLock()
			v, ok := h.stores["preferences"][key]
			h.mu.RUnlock()
			if !ok {
				v, ok = i.opts.Manifest.PreferenceDefaults[key]
			}
			if schema := i.opts.Manifest.SettingsSchema; !ok && schema != nil {
				for _, section := range schema.Sections {
					for _, item := range section.Items {
						if item.Key == key && item.Type != "secret" && item.Default != nil {
							v = item.Default
							ok = true
						}
					}
				}
			}
			if !ok {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}),
		"set": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			key := moejs.Arg(a, 0).String()
			v, e := i.rt.ToGo(moejs.Arg(a, 1))
			if e != nil {
				return moejs.Undefined(), e
			}
			v, e = jsonCopy(v)
			if e == nil {
				e = i.validatePreference(key, v)
			}
			if e == nil {
				e = h.Patch("preferences", map[string]any{key: v})
			}
			return moejs.Undefined(), e
		}),
		"sync": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return moejs.Undefined(), i.syncPreferences()
		}),
		"onChange": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			return i.subscribeState(h, "preferences", moejs.Arg(a, 0).String(), moejs.Arg(a, 1))
		}),
	}
}

func (i *PluginInstance) secretsAPI() map[string]any {
	api := map[string]any{}
	for _, op := range []string{"set", "get", "delete"} {
		api[op] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if err := i.checkPermission(PermissionSecrets); err != nil {
				return moejs.Undefined(), err
			}
			name := moejs.Arg(a, 0).String()
			if name == "" || strings.ContainsRune(name, 0) {
				return moejs.Undefined(), errors.New("invalid secret key")
			}
			key := "plugin:" + i.opts.Manifest.Identifier + ":" + name
			value := moejs.Arg(a, 1).String()
			if op == "set" {
				i.RegisterSecret(value)
			}
			h := i.opts.Secrets
			if h == nil {
				return moejs.Undefined(), errors.New("secrets host unavailable")
			}
			switch op {
			case "set":
				return moejs.Undefined(), h.Set(key, []byte(value))
			case "get":
				data, e := h.Get(key)
				i.RegisterSecret(string(data))
				return moejs.String(string(data)), e
			default:
				return moejs.Undefined(), h.Delete(key)
			}
		})
	}
	return api
}
