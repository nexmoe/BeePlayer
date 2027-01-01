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
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/compat"
)

const (
	keyPreferencesSchemaVersion     Key = "_preferencesSchemaVersion"
	currentPreferencesSchemaVersion     = 5
	legacyScreenshotTemplate            = "%F-%n"
)

// Store persists preference overrides. A Store is safe for concurrent use.
// Open a single Store per file and share it with the consumers of those preferences.
type Store struct {
	mu          sync.Mutex
	path        string
	values      map[Key]json.RawMessage
	snapshot    atomic.Pointer[storeSnapshot]
	listeners   map[Key]map[uint64]func(Key, any)
	nextID      uint64
	pending     []notification
	dispatching bool
}

// raw contains only overrides. The typed maps contain effective values so a
// scalar read needs just one map lookup. All five maps are immutable once published.
type storeSnapshot struct {
	raw     map[Key]json.RawMessage
	bools   map[Key]bool
	ints    map[Key]int
	floats  map[Key]float64
	strings map[Key]string
}

var defaultSnapshot = storeSnapshot{
	bools:   make(map[Key]bool),
	ints:    make(map[Key]int),
	floats:  make(map[Key]float64),
	strings: make(map[Key]string),
}

func init() {
	for key, raw := range preferenceDefaults {
		defaultSnapshot.decode(key, raw)
	}
}

// Input is already validated and compacted by OpenStore or json.Marshal.
// A number may be readable as both int and float64. Fractions and exponent
// notation, like out-of-range integers, must still yield zero from Int.
func (v *storeSnapshot) decode(key Key, raw json.RawMessage) {
	switch raw[0] {
	case 't', 'f':
		v.bools[key] = raw[0] == 't'
	case '"':
		var value string
		_ = json.Unmarshal(raw, &value)
		v.strings[key] = value
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if i, err := strconv.Atoi(string(raw)); err == nil {
			v.ints[key] = i
		}
		if f, err := strconv.ParseFloat(string(raw), 64); err == nil {
			v.floats[key] = f
		}
	}
}

func newStoreSnapshot(overrides map[Key]json.RawMessage) *storeSnapshot {
	if len(overrides) == 0 {
		return &defaultSnapshot
	}
	v := &storeSnapshot{
		raw:     overrides,
		bools:   maps.Clone(defaultSnapshot.bools),
		ints:    maps.Clone(defaultSnapshot.ints),
		floats:  maps.Clone(defaultSnapshot.floats),
		strings: maps.Clone(defaultSnapshot.strings),
	}
	for key, raw := range overrides {
		// Even null or a mismatched type shadows the registered default.
		delete(v.bools, key)
		delete(v.ints, key)
		delete(v.floats, key)
		delete(v.strings, key)
		v.decode(key, raw)
	}
	return v
}

func (s *Store) current() *storeSnapshot {
	if s != nil {
		if v := s.snapshot.Load(); v != nil {
			return v
		}
	}
	return &defaultSnapshot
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
	if migratedDefaults := migrateLegacyDefaults(s.values); migrateRenamedPreferences(s.values) || migratedDefaults {
		_ = writeJSON(path, s.values)
	}
	s.snapshot.Store(newStoreSnapshot(s.values))
	return s, nil
}

func migrateRenamedPreferences(values map[Key]json.RawMessage) bool {
	changed := false
	oldKey := Key(compat.LegacySubtitlePreference)
	if raw, exists := values[oldKey]; exists {
		if _, exists := values[KeySubtitleMatching]; !exists {
			values[KeySubtitleMatching] = raw
		}
		delete(values, oldKey)
		changed = true
	}
	if _, exists := values[Key(compat.LegacyPluginToggle)]; exists {
		delete(values, Key(compat.LegacyPluginToggle))
		changed = true
	}
	for _, key := range []Key{KeySubtitleMatching, KeyCurrentInputConfigName} {
		if raw := values[key]; len(raw) > 0 {
			canonical := canonicalPreferenceValue(key, raw)
			if !bytes.Equal(raw, canonical) {
				values[key] = canonical
				changed = true
			}
		}
	}
	return changed
}

func canonicalPreferenceValue(key Key, data json.RawMessage) json.RawMessage {
	if len(data) == 0 || data[0] != '"' {
		return data
	}
	var code string
	_ = json.Unmarshal(data, &code)
	switch {
	case key == KeySubtitleMatching && strings.EqualFold(code, compat.LegacyNamespace):
		return json.RawMessage(strconv.Itoa(int(SubtitleMatchingBeePlayer)))
	case key == KeyCurrentInputConfigName && strings.EqualFold(code, compat.LegacyDefaultProfile):
		return preferenceDefaults[KeyCurrentInputConfigName]
	default:
		return data
	}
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
	// Earlier Settings windows persisted the entire original cache preset.
	// Migrate only that exact preset. Keep individually customized limits.
	legacyCache := version < 3 && string(values[KeyDefaultCacheSize]) == "153600" && string(values[KeyCachePauseWait]) == "1"
	// Version 3 already cleared the old byte and restart limits.
	legacyInitial := version == 3 && values[KeyDefaultCacheSize] == nil && values[KeyCachePauseWait] == nil
	if (legacyCache || legacyInitial) && string(values[KeyEnableCache]) == "true" &&
		string(values[KeySecPrefech]) == "36000" && string(values[KeyCachePauseInitial]) == "false" {
		delete(values, KeyCachePauseInitial)
		delete(values, KeyDefaultCacheSize)
		delete(values, KeyCachePauseWait)
		delete(values, KeySecPrefech)
		changed = true
	}
	// Version 4 left the original read-ahead override in the migrated preset.
	if version == 4 && string(values[KeyEnableCache]) == "true" && string(values[KeySecPrefech]) == "36000" &&
		values[KeyDefaultCacheSize] == nil && values[KeyCachePauseInitial] == nil && values[KeyCachePauseWait] == nil {
		delete(values, KeySecPrefech)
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
	return effective(s.current().raw, key)
}

func effective(values map[Key]json.RawMessage, key Key) json.RawMessage {
	if value, ok := values[key]; ok {
		return value
	}
	return preferenceDefaults[key]
}

// HasOverride reports whether the preference has a saved value.
func (s *Store) HasOverride(key Key) bool {
	_, ok := s.current().raw[key]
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

func (s *Store) Bool(key Key) bool        { return s.current().bools[key] }
func (s *Store) Int(key Key) int          { return s.current().ints[key] }
func (s *Store) Float(key Key) float64    { return s.current().floats[key] }
func (s *Store) String(key Key) string    { return s.current().strings[key] }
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
		data = canonicalPreferenceValue(key, data)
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
			if (key == KeySingleClickAction || key == KeyDoubleClickAction || key == KeyRightClickAction || key == KeyScreenshotTemplate ||
				key == KeyCachePauseInitial || key == KeyCachePauseWait || key == KeyDefaultCacheSize || key == KeySecPrefech || key == KeyEnableCache) &&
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
	s.snapshot.Store(newStoreSnapshot(next))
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
	return writeJSONData(path, data)
}

func writeJSONData(path string, data []byte) error {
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
