package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

const (
	keyPreferencesSchemaVersion     Key = "_preferencesSchemaVersion"
	currentPreferencesSchemaVersion     = 2
	legacyScreenshotTemplate            = "%F-%n"
)

// Store persists preference overrides. A Store is safe for concurrent use.
// Open a single Store per file and share it with the consumers of those preferences.
type Store struct {
	mu          sync.Mutex
	path        string
	values      map[Key]json.RawMessage
	listeners   map[Key]map[uint64]func(Key, any)
	nextID      uint64
	pending     []notification
	dispatching bool
}

type notification struct {
	key       Key
	data      json.RawMessage
	listeners []func(Key, any)
}

// OpenStore loads existing overrides. An empty path creates an in-memory store.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	if err := readJSON(path, &s.values); err != nil {
		return nil, err
	}
	for key, value := range s.values {
		var compact bytes.Buffer
		if err := json.Compact(&compact, value); err != nil {
			return nil, fmt.Errorf("read preference %q: %w", key, err)
		}
		s.values[key] = compact.Bytes()
	}
	// Older files may only contain one spelling of the aspect lock.
	if lock := s.values[KeyLockViewportToVideoSize]; len(lock) != 0 {
		s.values[KeyUnlockWindowAspectRatio] = inverseBool(lock)
	} else if unlock := s.values[KeyUnlockWindowAspectRatio]; len(unlock) != 0 {
		s.values[KeyLockViewportToVideoSize] = inverseBool(unlock)
	}
	if migrateLegacyDefaults(s.values) {
		_ = writeJSON(path, s.values)
	}
	return s, nil
}

func preferencesSchemaVersion(values map[Key]json.RawMessage) int {
	var version int
	if raw, ok := values[keyPreferencesSchemaVersion]; ok {
		_ = json.Unmarshal(raw, &version)
	}
	return version
}

func migrateLegacyDefaults(values map[Key]json.RawMessage) bool {
	if len(values) == 0 {
		return false
	}
	version := preferencesSchemaVersion(values)
	if version >= currentPreferencesSchemaVersion {
		return false
	}
	changed := false
	if version < 1 && migrateLegacyClickDefaults(values) {
		changed = true
	}
	if version < 2 && migrateLegacyScreenshotTemplate(values) {
		changed = true
	}
	if !changed {
		return false
	}
	values[keyPreferencesSchemaVersion] = json.RawMessage(strconv.Itoa(currentPreferencesSchemaVersion))
	return true
}

func migrateLegacyClickDefaults(values map[Key]json.RawMessage) bool {
	single, okSingle := decodeMouseClickAction(values[KeySingleClickAction])
	double, okDouble := decodeMouseClickAction(values[KeyDoubleClickAction])
	if !okSingle || !okDouble {
		return false
	}
	// Earlier builds persisted every Settings control's default value on initial
	// mount, freezing old click defaults in preferences.json as overrides.
	switch {
	case single == MouseClickActionHideOSC && double == MouseClickActionPause:
		delete(values, KeySingleClickAction)
		delete(values, KeyDoubleClickAction)
	default:
		right, okRight := decodeMouseClickAction(values[KeyRightClickAction])
		if !okRight || single != MouseClickActionHideOSC || double != MouseClickActionFullscreen || right != MouseClickActionPause {
			return false
		}
		delete(values, KeySingleClickAction)
		delete(values, KeyDoubleClickAction)
		delete(values, KeyRightClickAction)
	}
	return true
}

func migrateLegacyScreenshotTemplate(values map[Key]json.RawMessage) bool {
	raw, ok := values[KeyScreenshotTemplate]
	if !ok {
		return false
	}
	var template string
	if err := json.Unmarshal(raw, &template); err != nil || template != legacyScreenshotTemplate {
		return false
	}
	delete(values, KeyScreenshotTemplate)
	return true
}

func decodeMouseClickAction(raw json.RawMessage) (MouseClickAction, bool) {
	if len(raw) == 0 {
		return MouseClickActionNone, false
	}
	var v MouseClickAction
	if err := json.Unmarshal(raw, &v); err != nil {
		return MouseClickActionNone, false
	}
	return v, true
}

func inverseBool(raw json.RawMessage) json.RawMessage {
	if bytes.Equal(raw, []byte("true")) {
		return json.RawMessage("false")
	}
	return json.RawMessage("true")
}

func (s *Store) raw(key Key) json.RawMessage {
	if s == nil {
		return preferenceDefaults[key]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return effective(s.values, key)
}

func effective(values map[Key]json.RawMessage, key Key) json.RawMessage {
	if value, ok := values[key]; ok {
		return value
	}
	return preferenceDefaults[key]
}

// HasOverride reports whether the preference has a saved value.
func (s *Store) HasOverride(key Key) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.values[key]
	return ok
}

// Get returns a detached JSON value. Numbers are returned as json.Number.
func (s *Store) Get(key Key) any { return decodedValue(s.raw(key)) }

func decodedValue(data json.RawMessage) any {
	var value any
	if len(data) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		_ = decoder.Decode(&value)
	}
	return value
}

func (s *Store) Bool(key Key) bool        { return readValue[bool](s, key) }
func (s *Store) Int(key Key) int          { return readValue[int](s, key) }
func (s *Store) Float(key Key) float64    { return readValue[float64](s, key) }
func (s *Store) String(key Key) string    { return readValue[string](s, key) }
func (s *Store) Strings(key Key) []string { return readValue[[]string](s, key) }

func readValue[T any](s *Store, key Key) T {
	var value T
	_ = s.JSON(key, &value)
	return value
}

// JSON decodes the current value into dst. A missing preference returns fs.ErrNotExist.
func (s *Store) JSON(key Key, dst any) error {
	data := s.raw(key)
	if len(data) == 0 {
		return fs.ErrNotExist
	}
	return json.Unmarshal(data, dst)
}

// Set publishes a value only after it has been saved. A nil value clears the override.
func (s *Store) Set(key Key, value any) error {
	var data json.RawMessage
	if value != nil {
		var err error
		data, err = json.Marshal(value)
		if err != nil {
			return err
		}
	}
	return s.commit(func(old map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key) {
		if bytes.Equal(old[key], data) {
			return old, nil
		}
		next := maps.Clone(old)
		if data == nil {
			delete(next, key)
		} else {
			if next == nil {
				next = make(map[Key]json.RawMessage)
			}
			next[key] = data
			if (key == KeySingleClickAction || key == KeyDoubleClickAction || key == KeyRightClickAction || key == KeyScreenshotTemplate) &&
				preferencesSchemaVersion(next) < currentPreferencesSchemaVersion {
				next[keyPreferencesSchemaVersion] = json.RawMessage(strconv.Itoa(currentPreferencesSchemaVersion))
			}
		}
		var alias Key
		switch key {
		case KeyLockViewportToVideoSize:
			alias = KeyUnlockWindowAspectRatio
		case KeyUnlockWindowAspectRatio:
			alias = KeyLockViewportToVideoSize
		default:
			return next, []Key{key}
		}
		if data == nil {
			delete(next, alias)
		} else {
			next[alias] = inverseBool(data)
		}
		return next, []Key{key, alias}
	})
}

// ResetDefaults clears saved overrides in one write.
func (s *Store) ResetDefaults() error {
	return s.commit(func(old map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key) {
		keys := make([]Key, 0, len(old))
		for key := range old {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		return nil, keys
	})
}

func (s *Store) commit(change func(map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key)) error {
	s.mu.Lock()
	next, keys := change(s.values)
	if len(keys) == 0 {
		s.mu.Unlock()
		return nil
	}
	if next == nil {
		next = make(map[Key]json.RawMessage)
	}
	if err := writeJSON(s.path, next); err != nil {
		s.mu.Unlock()
		return err
	}
	for _, key := range keys {
		data := effective(next, key)
		if bytes.Equal(effective(s.values, key), data) {
			continue
		}
		event := notification{key: key, data: data}
		for _, listener := range s.listeners[key] {
			event.listeners = append(event.listeners, listener)
		}
		if len(event.listeners) > 0 {
			s.pending = append(s.pending, event)
		}
	}
	s.values = next
	drain := len(s.pending) > 0 && !s.dispatching
	if drain {
		s.dispatching = true
	}
	s.mu.Unlock()
	if drain {
		s.notify()
	}
	return nil
}

func (s *Store) notify() {
	finished := false
	defer func() {
		if !finished {
			s.mu.Lock()
			s.dispatching = false
			s.mu.Unlock()
		}
	}()
	for {
		s.mu.Lock()
		if len(s.pending) == 0 {
			s.pending = nil
			s.dispatching = false
			finished = true
			s.mu.Unlock()
			return
		}
		event := s.pending[0]
		s.pending[0] = notification{}
		s.pending = s.pending[1:]
		s.mu.Unlock()
		for _, fn := range event.listeners {
			fn(event.key, decodedValue(event.data))
		}
	}
}

// Subscribe observes effective changes in commit order. The callback can read or
// write the store. Unsubscribing stops future notifications from being queued.
func (s *Store) Subscribe(key Key, fn func(Key, any)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subscribe(key, fn)
}

// subscribe requires the store lock.
func (s *Store) subscribe(key Key, fn func(Key, any)) func() {
	if fn == nil {
		return func() {}
	}
	if s.listeners == nil {
		s.listeners = make(map[Key]map[uint64]func(Key, any))
	}
	if s.listeners[key] == nil {
		s.listeners[key] = make(map[uint64]func(Key, any))
	}
	id := s.nextID
	s.nextID++
	s.listeners[key][id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners[key], id)
		if len(s.listeners[key]) == 0 {
			delete(s.listeners, key)
		}
	}
}

// Signal mirrors a preference in a MyGo signal. Create and read it on the UI
// thread and pass a UI dispatcher (such as mygo.RunOnMain) when preferences can
// be written by other goroutines. With a nil dispatcher, updates run inline.
// Call the returned cleanup function when the signal is no longer in use.
func Signal[T comparable](s *Store, key Key, dispatch ...func(func())) (*ui.Signal[T], func()) {
	return SignalFunc(s, key, func(a, b T) bool { return a == b }, dispatch...)
}

// SignalFunc mirrors a preference with a custom equality function, for
// example slices.Equal for a list of toolbar buttons.
func SignalFunc[T any](s *Store, key Key, equal func(T, T) bool, dispatch ...func(func())) (*ui.Signal[T], func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	read := func(data json.RawMessage) T {
		var value T
		_ = json.Unmarshal(data, &value)
		return value
	}
	signal := ui.NewSignalFunc(read(effective(s.values, key)), equal)
	var stopped atomic.Bool
	unsubscribe := s.subscribe(key, func(Key, any) {
		update := func() {
			if !stopped.Load() {
				signal.Set(read(s.raw(key)))
			}
		}
		if len(dispatch) > 0 && dispatch[0] != nil {
			dispatch[0](update)
		} else {
			update()
		}
	})
	return signal, func() {
		stopped.Store(true)
		unsubscribe()
	}
}

func readJSON(path string, dst any) error {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".beeplayer-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
