package config

import (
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
	entries      []model.HistoryEntry
	disabled     bool
	nextListener uint64
	listeners    map[uint64]func(recentChanged bool)
}

func OpenHistoryStore(path string) (*HistoryStore, error) {
	h := &HistoryStore{path: path}
	if err := readJSON(path, &h.entries); err != nil {
		return nil, err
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
	return slices.Clone(h.entries)
}

// Add inserts or replaces the entry for the same media location. The caller
// supplies mpv's watch-later identifier when the playback engine provides it.
func (h *HistoryStore) Add(entry model.HistoryEntry) error {
	if strings.TrimSpace(entry.URL) == "" {
		return errors.New("history entry requires a URL or path")
	}
	if entry.Date.IsZero() {
		entry.Date = time.Now()
	}
	if entry.Name == "" {
		location := historyLocation(entry.URL)
		if location.Scheme == "" {
			entry.Name = filepath.Base(location.Path)
		} else {
			entry.Name = path.Base(location.Path)
			if location.Path == "" || location.Path == "/" {
				entry.Name = location.Host
			}
		}
	}
	identity := historyIdentity(entry.URL)
	return h.change(true, func(entries []model.HistoryEntry) []model.HistoryEntry {
		if h.disabled {
			return nil
		}
		next := make([]model.HistoryEntry, 1, len(entries)+1)
		next[0] = entry
		for _, old := range entries {
			if historyIdentity(old.URL) != identity {
				next = append(next, old)
			} else if !old.AutomaticPlaylistItem {
				next[0].AutomaticPlaylistItem = false
			}
		}
		return next
	})
}

// UpdateProgress updates the same playback session without changing recency.
// A removed entry or a newer playback session must not be overwritten.
func (h *HistoryStore) UpdateProgress(entry model.HistoryEntry) error {
	return h.change(false, func(entries []model.HistoryEntry) []model.HistoryEntry {
		if h.disabled {
			return nil
		}
		for i, old := range entries {
			if old.URL != entry.URL || !old.Date.Equal(entry.Date) {
				continue
			}
			if old.Progress == entry.Progress && old.Duration == entry.Duration {
				return nil
			}
			next := slices.Clone(entries)
			next[i].Progress, next[i].Duration = entry.Progress, entry.Duration
			return next
		}
		return nil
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
	words := strings.Fields(strings.ToLower(query))
	return slices.DeleteFunc(h.Entries(), func(entry model.HistoryEntry) bool {
		text := strings.ToLower(entry.Name + " " + entry.URL)
		for _, word := range words {
			if !strings.Contains(text, word) {
				return true
			}
		}
		return false
	})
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
	result := make(map[string][]model.HistoryEntry)
	for _, entry := range h.Entries() {
		group := key(entry)
		result[group] = append(result[group], entry)
	}
	return result
}

func (h *HistoryStore) Remove(locations ...string) error {
	remove := make(map[string]bool, len(locations))
	for _, location := range locations {
		remove[historyIdentity(location)] = true
	}
	return h.change(true, func(entries []model.HistoryEntry) []model.HistoryEntry {
		next := slices.DeleteFunc(slices.Clone(entries), func(entry model.HistoryEntry) bool {
			return remove[historyIdentity(entry.URL)]
		})
		if len(next) == len(entries) {
			return nil
		}
		return next
	})
}

func (h *HistoryStore) Clear() error {
	return h.change(true, func([]model.HistoryEntry) []model.HistoryEntry {
		return []model.HistoryEntry{}
	})
}

func (h *HistoryStore) change(recentChanged bool, edit func([]model.HistoryEntry) []model.HistoryEntry) error {
	h.mu.Lock()
	next := edit(h.entries)
	if next == nil {
		h.mu.Unlock()
		return nil
	}
	if err := writeJSON(h.path, next); err != nil {
		h.mu.Unlock()
		logger.Default().Logf(logger.General, logger.LevelWarning, "save playback history %s: %v", h.path, err)
		return err
	}
	h.entries = next
	listeners := maps.Clone(h.listeners)
	h.mu.Unlock()
	for _, notify := range listeners {
		notify(recentChanged)
	}
	return nil
}

func historyIdentity(raw string) string {
	location := historyLocation(raw)
	if location.Scheme != "" {
		location.Host = strings.ToLower(location.Host)
		port := location.Port()
		if (location.Scheme == "http" && port == "80") || (location.Scheme == "https" && port == "443") {
			location.Host = strings.TrimSuffix(location.Host, ":"+port)
		}
		return location.String()
	}
	if absolute, err := filepath.Abs(location.Path); err == nil {
		location.Path = absolute
	}
	if resolved, err := filepath.EvalSymlinks(location.Path); err == nil {
		location.Path = resolved
	}
	return location.Path
}

func historyLocation(input string) *url.URL {
	if strings.Contains(input, "://") {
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
