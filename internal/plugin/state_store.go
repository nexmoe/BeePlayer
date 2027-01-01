package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// StateHub owns immutable JSON trees. Only replacement branches are copied on
// writes. No callback runs while the store lock is held.
type StateHub struct {
	mu        sync.RWMutex
	path      string
	stateFile os.FileInfo
	stores    map[string]map[string]any
	persisted map[string]bool
	subs      map[uint64]stateListener
	next      uint64
	staging   bool
	syncPath  string
}

type stateListener struct {
	ns, path string
	fn       func(any)
	literal  bool
}

func NewStateHub(path ...string) *StateHub {
	h := &StateHub{stores: map[string]map[string]any{}, persisted: map[string]bool{}, subs: map[uint64]stateListener{}}
	if len(path) > 0 {
		h.path = path[0]
	}
	return h
}

func jsonCopy(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, bool:
		return v, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, fmt.Errorf("json: unsupported value: %v", x)
		}
		return x, nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case int32:
		return float64(x), nil
	case int16:
		return float64(x), nil
	case int8:
		return float64(x), nil
	case uint:
		return float64(x), nil
	case uint64:
		return float64(x), nil
	case uint32:
		return float64(x), nil
	case uint16:
		return float64(x), nil
	case uint8:
		return float64(x), nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("json: unsupported value: %v", x)
		}
		return f, nil
	case map[string]any:
		if x == nil {
			return nil, nil
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			cp, err := jsonCopy(val)
			if err != nil {
				return nil, err
			}
			out[k] = cp
		}
		return out, nil
	case []any:
		if x == nil {
			return nil, nil
		}
		out := make([]any, len(x))
		for i, val := range x {
			cp, err := jsonCopy(val)
			if err != nil {
				return nil, err
			}
			out[i] = cp
		}
		return out, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(raw, &out)
	return out, err
}

func (h *StateHub) CreateStore(ns string, initial map[string]any, persist bool) error {
	if ns == "" {
		return errors.New("store namespace required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stores == nil {
		h.stores = map[string]map[string]any{}
		h.persisted = map[string]bool{}
	}
	if h.stores[ns] != nil {
		return nil
	}
	if initial == nil {
		initial = map[string]any{}
	}
	v, err := jsonCopy(initial)
	if err != nil {
		return err
	}
	if persist && h.path != "" {
		if err := h.loadPersistedLocked(); err != nil {
			return err
		}
		if h.stores[ns] != nil {
			return nil
		}
	}
	h.stores[ns] = v.(map[string]any)
	h.persisted[ns] = persist
	if persist {
		if err = h.saveLocked(); err != nil {
			delete(h.stores, ns)
			delete(h.persisted, ns)
		}
	}
	return err
}

func (h *StateHub) loadPersistedLocked() error {
	info, err := os.Stat(h.path)
	if errors.Is(err, os.ErrNotExist) {
		h.stateFile = nil
		return nil
	}
	if err != nil {
		return err
	}
	if old := h.stateFile; old != nil && os.SameFile(old, info) && old.Size() == info.Size() && old.ModTime().Equal(info.ModTime()) {
		return nil
	}
	raw, err := os.ReadFile(h.path)
	if errors.Is(err, os.ErrNotExist) {
		h.stateFile = nil
		return nil
	}
	if err != nil {
		return err
	}
	var stores map[string]map[string]any
	if err := json.Unmarshal(raw, &stores); err != nil {
		return err
	}
	for ns, state := range stores {
		if h.stores[ns] == nil && state != nil {
			h.stores[ns] = state
			h.persisted[ns] = true
		}
	}
	h.stateFile = info
	return nil
}

func (h *StateHub) saveLocked() error {
	if h.staging || h.path == "" {
		return nil
	}
	out := map[string]any{}
	for ns, v := range h.stores {
		if h.persisted[ns] {
			out[ns] = v
		}
	}
	if err := writeJSON(h.path, out); err != nil {
		return err
	}
	h.stateFile, _ = os.Stat(h.path)
	return nil
}

func writeJSON(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(name)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".plugin-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(b); err == nil {
		err = file.Sync()
	}
	ce := file.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return os.Rename(file.Name(), name)
}

func stateValue(tree map[string]any, path string) any {
	var v any = tree
	for path != "" {
		key, rest, _ := strings.Cut(path, ".")
		m, _ := v.(map[string]any)
		v = m[key]
		path = rest
	}
	return v
}

func (h *StateHub) Get(ns, path string) any {
	h.mu.RLock()
	v := stateValue(h.stores[ns], path)
	h.mu.RUnlock()
	snapshot, _ := jsonCopy(v)
	return snapshot
}

func (h *StateHub) Set(ns, path string, val any) error { return h.update(ns, path, val, false, "") }
func (h *StateHub) Patch(ns string, patch map[string]any) error {
	return h.update(ns, "", patch, true, "")
}
func (h *StateHub) update(ns, path string, val any, patch bool, syncFile string) error {
	val, err := jsonCopy(val)
	if err != nil {
		return err
	}
	if patch && val == nil {
		return errors.New("empty patch")
	}
	h.mu.Lock()
	old := h.stores[ns]
	if old == nil {
		h.mu.Unlock()
		return fmt.Errorf("unknown state store %q", ns)
	}
	var root map[string]any
	if path == "" && !patch {
		root, _ = val.(map[string]any)
		if root == nil {
			h.mu.Unlock()
			return errors.New("store root must be an object")
		}
	} else {
		root = cloneMap(old)
		if patch {
			for k, v := range val.(map[string]any) {
				root[k] = v
			}
		} else {
			branch := root
			rem := path
			for {
				key, rest, hasDot := strings.Cut(rem, ".")
				if !hasDot {
					branch[key] = val
					break
				}
				nested, _ := branch[key].(map[string]any)
				child := cloneMap(nested)
				branch[key] = child
				branch = child
				rem = rest
			}
		}
	}
	// Native preferences persist before publishing. A failed write must not
	// notify listeners or leak a rejected value into the running plugin.
	if syncFile != "" {
		if err = writeJSON(syncFile, root); err != nil {
			h.mu.Unlock()
			return err
		}
	}
	h.stores[ns] = root
	if h.persisted[ns] {
		if err = h.saveLocked(); err != nil {
			h.stores[ns] = old
			h.mu.Unlock()
			return err
		}
	}
	var pending []stateListener
	for _, s := range h.subs {
		if s.ns != ns {
			continue
		}
		if s.literal {
			if _, ok := val.(map[string]any)[s.path]; ok {
				pending = append(pending, s)
			}
			continue
		}
		if patch && s.path != "" {
			key, _, _ := strings.Cut(s.path, ".")
			if _, ok := val.(map[string]any)[key]; !ok {
				continue
			}
		}
		if s.path == "" || path == "" || strings.HasPrefix(s.path+".", path+".") || strings.HasPrefix(path+".", s.path+".") {
			pending = append(pending, s)
		}
	}
	h.mu.Unlock()
	for _, s := range pending {
		v := stateValue(root, s.path)
		if s.literal {
			v = root[s.path]
		}
		snapshot, _ := jsonCopy(v)
		s.fn(snapshot)
	}
	return nil
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (h *StateHub) Subscribe(ns, path string, fn func(any)) func() {
	return h.subscribe(ns, path, fn, false)
}

func (h *StateHub) subscribe(ns, path string, fn func(any), literal bool) func() {
	if fn == nil {
		return func() {}
	}
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[uint64]stateListener{}
	}
	h.next++
	n := h.next
	h.subs[n] = stateListener{ns, path, fn, literal}
	h.mu.Unlock()
	return func() { h.mu.Lock(); delete(h.subs, n); h.mu.Unlock() }
}

// A reload shares immutable branches but never observers or mutable
// namespace maps. Failed entry scripts cannot corrupt the running state.
func (h *StateHub) fork() *StateHub {
	if h == nil {
		return NewStateHub()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := NewStateHub(h.path)
	out.staging = true
	out.stateFile = h.stateFile
	out.stores = maps.Clone(h.stores)
	out.persisted = maps.Clone(h.persisted)
	return out
}

func (h *StateHub) commit() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.staging = false
	if h.syncPath != "" {
		return writeJSON(h.syncPath, h.stores["preferences"])
	}
	for _, persistent := range h.persisted {
		if persistent {
			return h.saveLocked()
		}
	}
	return nil
}
