package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) loadPreferences() error {
	return loadPreferenceStore(i.opts.prefs, i.opts.PreferencesPath)
}

func loadPreferenceStore(h *StateHub, file string) error {
	h.mu.RLock()
	loaded := h.stores["preferences"] != nil
	h.mu.RUnlock()
	if loaded {
		return nil
	}
	data := map[string]any{}
	if file != "" {
		raw, err := os.ReadFile(file)
		if err == nil {
			if err = json.Unmarshal(raw, &data); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return h.CreateStore("preferences", data, false)
}

func (i *PluginInstance) syncPreferences() error {
	if i.opts.PreferencesPath == "" {
		return errors.New("preferences path not configured")
	}
	h := i.opts.prefs
	h.mu.Lock()
	if h.staging {
		h.syncPath = i.opts.PreferencesPath
		h.mu.Unlock()
		return nil
	}
	err := writeJSON(i.opts.PreferencesPath, h.stores["preferences"])
	h.mu.Unlock()
	if err == nil && i.opts.OnPreferencesSaved != nil {
		i.opts.OnPreferencesSaved()
	}
	return err
}

func (i *PluginInstance) validatePreference(key string, val any) error {
	schema := i.opts.Manifest.SettingsSchema
	if schema == nil || i.opts.Manifest.BeePlayerAPIVersion != BeePlayerAPIVersionV2 {
		return nil
	}
	if item, ok := schema.item(key); ok {
		return item.validateValue(val)
	}
	return nil
}

func (schema *SettingsSchema) item(key string) (SettingsItem, bool) {
	if schema != nil && key != "" {
		for _, section := range schema.Sections {
			for _, item := range section.Items {
				if item.Key == key {
					return item, true
				}
			}
		}
	}
	return SettingsItem{}, false
}

func (item SettingsItem) validateValue(val any) error {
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
	case "input", "textarea", "path", "color", "collection-list":
		_, valid = val.(string)
	}
	if !valid {
		return fmt.Errorf("invalid %s value for %s", item.Type, item.Key)
	}
	return nil
}

// SetSetting commits a native settings control to the same store used by the
// plugin's global and player instances, including preferences.onChange.
func (m *Manager) SetSetting(id, key string, value any) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil || !p.Available() || p.prefs == nil || p.stopping {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	h, schema := p.prefs, p.Manifest.SettingsSchema
	m.mu.Unlock()
	item, ok := schema.item(key)
	if !ok {
		return errors.New("unknown plugin setting")
	}
	value, err := jsonCopy(value)
	if err != nil {
		return err
	}
	if err = item.validateValue(value); err != nil {
		return err
	}
	file := filepath.Join(m.dir, ".preferences", id+".json")
	// A lazy plugin may not have created an instance yet.
	if err := loadPreferenceStore(h, file); err != nil {
		return err
	}
	return h.update("preferences", "", map[string]any{key: value}, true, file)
}

// PreferencesSnapshot returns the effective non-secret preference values for
// an installed plugin by layering manifest defaults, schema defaults, persisted
// disk values, and live in-memory updates.
func (m *Manager) PreferencesSnapshot(id string) (map[string]any, error) {
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil {
		m.mu.Unlock()
		return nil, errors.New("plugin unavailable")
	}
	manifest := p.Manifest
	h := p.prefs
	enabled := p.Available()
	file := filepath.Join(m.dir, ".preferences", id+".json")
	m.mu.Unlock()

	secretKeys := map[string]bool{}
	out := make(map[string]any)
	for k, v := range manifest.PreferenceDefaults {
		out[k] = v
	}
	if manifest.SettingsSchema != nil {
		for _, section := range manifest.SettingsSchema.Sections {
			for _, item := range section.Items {
				if item.Key == "" {
					continue
				}
				if item.Type == "secret" {
					secretKeys[item.Key] = true
					delete(out, item.Key)
					continue
				}
				if item.Default != nil {
					if _, exists := out[item.Key]; !exists {
						out[item.Key] = item.Default
					}
				}
			}
		}
	}

	var stored map[string]any
	if enabled && h != nil {
		h.mu.RLock()
		if s := h.stores["preferences"]; s != nil {
			stored = make(map[string]any, len(s))
			for k, v := range s {
				stored[k] = v
			}
		}
		h.mu.RUnlock()
	}
	if stored == nil {
		if raw, err := os.ReadFile(file); err == nil {
			_ = json.Unmarshal(raw, &stored)
		}
	}
	for k, v := range stored {
		if !secretKeys[k] {
			out[k] = v
		}
	}
	return out, nil
}

// SavedPreferencesSnapshot returns explicit, committed values without filling
// in manifest defaults or reading pending writes from a plugin instance.
func (m *Manager) SavedPreferencesSnapshot(id string) (map[string]any, error) {
	m.mu.Lock()
	installed := !m.closed && m.plugins[id] != nil
	m.mu.Unlock()
	if !installed {
		return nil, errors.New("plugin unavailable")
	}
	file := filepath.Join(m.dir, ".preferences", id+".json")
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var values map[string]any
	err = json.Unmarshal(raw, &values)
	return values, err
}

// SetPreference updates a non-secret preference key for an installed plugin.
// When the plugin declares a v2 SettingsSchema, the key and value are validated
// against the schema; otherwise arbitrary non-empty keys are persisted and
// propagated to any running instances.
func (m *Manager) SetPreference(id, key string, value any) error {
	return m.setPreferences(id, map[string]any{key: value}, true)
}

// SetPagePreferences commits a custom settings page's pending edits together.
// Custom pages may keep their own keys alongside declared schema settings.
func (m *Manager) SetPagePreferences(id string, values map[string]any) error {
	return m.setPreferences(id, values, false)
}

func (m *Manager) setPreferences(id string, values map[string]any, requireDeclared bool) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	p := m.plugins[id]
	if m.closed || p == nil || p.stopping {
		m.mu.Unlock()
		return errors.New("plugin unavailable")
	}
	if p.nativeBuiltin() {
		m.mu.Unlock()
		return errors.New("built-in plugin does not support custom preferences")
	}
	h := p.prefs
	enabled := p.Available()
	schema := p.Manifest.SettingsSchema
	apiVer := p.Manifest.BeePlayerAPIVersion
	file := filepath.Join(m.dir, ".preferences", id+".json")
	m.mu.Unlock()

	patch := make(map[string]any, len(values))
	for key, value := range values {
		if key == "" {
			return errors.New("preference key is required")
		}
		value, err := jsonCopy(value)
		if err != nil {
			return err
		}
		if schema != nil && apiVer == BeePlayerAPIVersionV2 {
			if item, ok := schema.item(key); ok {
				if err := item.validateValue(value); err != nil {
					return err
				}
			} else if requireDeclared {
				return fmt.Errorf("unknown plugin setting %q", key)
			}
		}
		patch[key] = value
	}
	if enabled && h != nil {
		if err := loadPreferenceStore(h, file); err != nil {
			return err
		}
		return h.update("preferences", "", patch, true, file)
	}
	data := map[string]any{}
	if raw, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(raw, &data); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if data == nil {
		data = make(map[string]any, len(patch))
	}
	for key, value := range patch {
		data[key] = value
	}
	return writeJSON(file, data)
}

// LayoutSettings only exposes declared toggles and string choices. Other
// preferences, including credentials, are never copied into a layout.
func (m *Manager) LayoutSettings(id string) map[string]any {
	m.mu.Lock()
	p := m.plugins[id]
	if p == nil || !p.Available() || p.prefs == nil || p.Manifest.SettingsSchema == nil {
		m.mu.Unlock()
		return nil
	}
	h, manifest := p.prefs, p.Manifest
	m.mu.Unlock()
	h.mu.RLock()
	values := h.stores["preferences"] // immutable snapshot
	h.mu.RUnlock()
	out := make(map[string]any)
	for _, section := range manifest.SettingsSchema.Sections {
		for _, item := range section.Items {
			if item.Type != "toggle" && item.Type != "select" {
				continue
			}
			value, ok := values[item.Key]
			if !ok {
				value, ok = manifest.PreferenceDefaults[item.Key]
				if !ok {
					value = item.Default
				}
			}
			if item.Type == "toggle" {
				if flag, ok := value.(bool); ok {
					out[item.Key] = flag
				}
			} else if choice, ok := value.(string); ok && item.validateValue(choice) == nil {
				out[item.Key] = choice
			}
		}
	}
	return out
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
