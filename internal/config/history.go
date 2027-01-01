package config

import (
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// HistoryStore records the most recently played item first.
type HistoryStore struct {
	mu           sync.RWMutex
	path         string
	entries      []historyItem
	disabled     bool
	nextListener uint64
	listeners    map[uint64]func(recentChanged bool)
}

// Only the embedded entry is persisted. Search text and normalized URLs
// stay valid across progress checkpoints and moves within the recent list.
type historyItem struct {
	model.HistoryEntry
	searchText string
	location   historyKey
}

type historyKey struct {
	name  string
	local bool
}

func (item *historyItem) index(location *url.URL) {
	item.searchText = strings.ToLower(item.Name + " " + item.SourceName + " " + item.URL)
	item.location = historyLocationKey(location)
}

func OpenHistoryStore(path string) (*HistoryStore, error) {
	h := &HistoryStore{path: path}
	if err := readJSON(path, &h.entries); err != nil {
		return nil, err
	}
	for i := range h.entries {
		h.entries[i].index(historyLocation(h.entries[i].URL))
	}
	return h, nil
}

func (h *HistoryStore) SetEnabled(enabled bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.disabled = !enabled
}

func (h *HistoryStore) Enabled() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return !h.disabled
}

func (h *HistoryStore) Entries() []model.HistoryEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.entries == nil {
		return nil
	}
	result := make([]model.HistoryEntry, len(h.entries))
	for i := range h.entries {
		result[i] = h.entries[i].HistoryEntry
	}
	return result
}

// Add inserts or replaces an entry for the same media location, including
// older locations that the caller can associate with this media.
func (h *HistoryStore) Add(entry model.HistoryEntry, aliases ...string) error {
	if strings.TrimSpace(entry.URL) == "" {
		return errors.New("history entry requires a URL or path")
	}
	if entry.Date.IsZero() {
		entry.Date = time.Now()
	}
	location := historyLocation(entry.URL)
	if entry.Name == "" {
		if remotePath := location.Query().Get("path"); location.Scheme == "beeplayer-vfs" && remotePath != "" {
			entry.Name = path.Base(remotePath)
		} else if location.Scheme == "" {
			entry.Name = filepath.Base(location.Path)
		} else {
			entry.Name = path.Base(location.Path)
			if location.Path == "" || location.Path == "/" {
				entry.Name = location.Host
			}
		}
	}
	item := historyItem{HistoryEntry: entry}
	item.index(location)
	identity := item.location.identity()
	aliasKeys := make([]historyKey, 0, len(aliases))
	for _, alias := range aliases {
		aliasKeys = append(aliasKeys, historyLocationKey(historyLocation(alias)))
	}
	return h.change(true, func(entries []historyItem) ([]historyItem, func()) {
		if h.disabled {
			return nil, nil
		}
		next := make([]historyItem, 1, len(entries)+1)
		next[0] = item
		for i := range entries {
			old := &entries[i]
			if !old.matchesLocation(item.location, identity, aliasKeys) {
				next = append(next, *old)
			} else if !old.AutomaticPlaylistItem {
				next[0].AutomaticPlaylistItem = false
			}
		}
		return next, nil
	})
}

func (item *historyItem) matchesLocation(location historyKey, identity string, aliases []historyKey) bool {
	return item.location == location || slices.Contains(aliases, item.location) ||
		(item.location.local == location.local && item.location.identity() == identity)
}

// UpdateProgress updates the same playback session without changing recency.
// A removed entry or a newer playback session must not be overwritten.
func (h *HistoryStore) UpdateProgress(entry model.HistoryEntry) error {
	return h.change(false, func(entries []historyItem) ([]historyItem, func()) {
		if h.disabled {
			return nil, nil
		}
		for i := range entries {
			old := &entries[i]
			if old.URL != entry.URL || !old.Date.Equal(entry.Date) {
				continue
			}
			if old.Progress == entry.Progress && old.Duration == entry.Duration {
				return nil, nil
			}
			progress, duration := old.Progress, old.Duration
			old.Progress, old.Duration = entry.Progress, entry.Duration
			return entries, func() { old.Progress, old.Duration = progress, duration }
		}
		return nil, nil
	})
}

// Subscribe observes committed changes. recentChanged indicates a list change,
// while progress-only writes leave the Open Recent menu unchanged.
// Callbacks can read the store and may overlap for concurrent writes.
func (h *HistoryStore) Subscribe(fn func(recentChanged bool)) func() {
	if fn == nil {
		return func() {}
	}
	h.mu.Lock()
	id := h.nextListener
	h.nextListener++
	if h.listeners == nil {
		h.listeners = make(map[uint64]func(bool))
	}
	h.listeners[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

func (h *HistoryStore) Search(query string) []model.HistoryEntry {
	var wordBuf [8]string
	words := wordBuf[:0]
	lower := query
	for i := 0; i < len(query); i++ {
		c := query[i]
		if c >= 0x80 || (c >= 'A' && c <= 'Z') {
			lower = strings.ToLower(query)
			break
		}
	}
	for w := range strings.FieldsSeq(lower) {
		words = append(words, w)
	}
	if len(words) == 0 {
		return h.Entries()
	}
	// Check the longest (most selective) query term first to reject non-matches immediately.
	if len(words) > 1 {
		best := 0
		for i := 1; i < len(words); i++ {
			if len(words[i]) > len(words[best]) {
				best = i
			}
		}
		words[0], words[best] = words[best], words[0]
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.entries == nil {
		return nil
	}
	first := words[0]
	rest := words[1:]
	var idxBuf [64]int
	idxs := idxBuf[:0]
	for i := range h.entries {
		text := h.entries[i].searchText
		if !strings.Contains(text, first) {
			continue
		}
		matched := true
		for _, word := range rest {
			if !strings.Contains(text, word) {
				matched = false
				break
			}
		}
		if matched {
			idxs = append(idxs, i)
		}
	}
	result := make([]model.HistoryEntry, len(idxs))
	for i, idx := range idxs {
		result[i] = h.entries[idx].HistoryEntry
	}
	return result
}

func (h *HistoryStore) GroupByDate(zone *time.Location) map[string][]model.HistoryEntry {
	if zone == nil {
		zone = time.Local
	}
	return h.group(func(entry model.HistoryEntry) string {
		return entry.Date.In(zone).Format(time.DateOnly)
	})
}

func (h *HistoryStore) GroupByFolder() map[string][]model.HistoryEntry {
	return h.group(func(entry model.HistoryEntry) string {
		location := historyLocation(entry.URL)
		if location.Scheme == "" {
			return filepath.Dir(location.Path)
		}
		location.Path = path.Dir(location.Path)
		location.RawPath, location.RawQuery, location.Fragment = "", "", ""
		location.ForceQuery = false
		return location.String()
	})
}

func (h *HistoryStore) group(key func(model.HistoryEntry) string) map[string][]model.HistoryEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	result := make(map[string][]model.HistoryEntry)
	for i := range h.entries {
		entry := h.entries[i].HistoryEntry
		group := key(entry)
		result[group] = append(result[group], entry)
	}
	return result
}

func (h *HistoryStore) Remove(locations ...string) error {
	if len(locations) == 0 {
		return nil
	}
	remove := make(map[string]bool, len(locations))
	local := false
	for _, location := range locations {
		key := historyLocationKey(historyLocation(location))
		local = local || key.local
		remove[key.identity()] = true
	}
	return h.change(true, func(entries []historyItem) ([]historyItem, func()) {
		var next []historyItem
		for i := range entries {
			key := entries[i].location
			if (!key.local || local) && remove[key.identity()] {
				if next == nil {
					next = make([]historyItem, i, len(entries)-1)
					copy(next, entries[:i])
				}
			} else if next != nil {
				next = append(next, entries[i])
			}
		}
		return next, nil
	})
}

func (h *HistoryStore) Clear() error {
	return h.change(true, func([]historyItem) ([]historyItem, func()) {
		return []historyItem{}, nil
	})
}

// An in-place edit supplies an undo function. Readers cannot see the edited
// entry until its replacement file has been synced and renamed.
func (h *HistoryStore) change(recentChanged bool, edit func([]historyItem) ([]historyItem, func())) error {
	h.mu.Lock()
	next, undo := edit(h.entries)
	if next == nil {
		h.mu.Unlock()
		return nil
	}
	if h.path != "" {
		data, err := json.Marshal(next)
		if err == nil {
			err = writeJSONData(h.path, data)
		}
		if err != nil {
			if undo != nil {
				undo()
			}
			h.mu.Unlock()
			logger.Default().Logf(logger.General, logger.LevelWarning, "save playback history %s: %v", h.path, err)
			return err
		}
	}
	h.entries = next
	listeners := maps.Clone(h.listeners)
	h.mu.Unlock()
	for _, notify := range listeners {
		notify(recentChanged)
	}
	return nil
}

func historyLocationKey(location *url.URL) historyKey {
	if location.Scheme != "" {
		location.Host = strings.ToLower(location.Host)
		port := location.Port()
		if (location.Scheme == "http" && port == "80") || (location.Scheme == "https" && port == "443") {
			location.Host = strings.TrimSuffix(location.Host, ":"+port)
		}
		return historyKey{name: location.String()}
	}
	return historyKey{name: location.Path, local: true}
}

func (key historyKey) identity() string {
	if !key.local {
		return key.name
	}
	// Relative paths and symlink targets can change during playback.
	if absolute, err := filepath.Abs(key.name); err == nil {
		key.name = absolute
	}
	if resolved, err := filepath.EvalSymlinks(key.name); err == nil {
		return resolved
	}
	return key.name
}

func historyLocation(input string) *url.URL {
	if strings.Contains(input, "://") || strings.HasPrefix(input, "beeplayer-vfs:") || strings.HasPrefix(input, "beeplayer-file:") {
		if u, err := url.Parse(input); err == nil && u.Scheme != "" {
			if u.Scheme != "file" {
				return u
			}
			input = u.Path
			if runtime.GOOS == "windows" && len(input) >= 3 && input[0] == '/' && input[2] == ':' {
				input = input[1:]
			}
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				input = "//" + u.Host + input
			}
		}
	}
	return &url.URL{Path: filepath.Clean(filepath.FromSlash(input))}
}
