package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) loadPreferences() error {
	i.preferences = make(map[string]any)
	if i.opts.PreferencesPath == "" {
		return nil
	}
	b, err := os.ReadFile(i.opts.PreferencesPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &i.preferences); err != nil {
		return err
	}
	if i.preferences == nil {
		i.preferences = make(map[string]any)
	}
	return nil
}
func (i *PluginInstance) syncPreferences() error {
	if i.opts.PreferencesPath == "" {
		return errors.New("preferences path not configured")
	}
	b, err := json.Marshal(i.preferences)
	if err != nil {
		return err
	}
	dir := filepath.Dir(i.opts.PreferencesPath)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".preferences-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), i.opts.PreferencesPath)
}
func (i *PluginInstance) preferencesAPI() map[string]any {
	return map[string]any{
		"get": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			key := moejs.Arg(args, 0).String()
			v, ok := i.preferences[key]
			if !ok {
				v, ok = i.opts.Manifest.PreferenceDefaults[key]
			}
			if !ok {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}),
		"set": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			v, err := i.rt.ToGo(moejs.Arg(args, 1))
			if err != nil {
				return moejs.Undefined(), err
			}
			if _, err = json.Marshal(v); err != nil {
				return moejs.Undefined(), err
			}
			i.preferences[moejs.Arg(args, 0).String()] = v
			return moejs.Undefined(), nil
		}),
		"sync": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return moejs.Undefined(), i.syncPreferences()
		}),
	}
}
