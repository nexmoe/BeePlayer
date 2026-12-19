package config

import (
	"errors"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// HistoryStore records the most recently played item first.
type HistoryStore struct {
	mu       sync.RWMutex
	path     string
	entries  []model.HistoryEntry
	disabled bool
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
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disabled {
		return nil
	}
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
	identity := historyLocation(entry.URL).String()
	next := make([]model.HistoryEntry, 1, len(h.entries)+1)
	next[0] = entry
	for _, old := range h.entries {
		if historyLocation(old.URL).String() != identity {
			next = append(next, old)
		}
	}
	return h.save(next)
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
	h.mu.Lock()
	defer h.mu.Unlock()
	remove := make(map[string]bool, len(locations))
	for _, location := range locations {
		remove[historyLocation(location).String()] = true
	}
	next := slices.DeleteFunc(slices.Clone(h.entries), func(entry model.HistoryEntry) bool {
		return remove[historyLocation(entry.URL).String()]
	})
	if len(next) == len(h.entries) {
		return nil
	}
	return h.save(next)
}

func (h *HistoryStore) Clear() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.save([]model.HistoryEntry{})
}

func (h *HistoryStore) save(next []model.HistoryEntry) error {
	if err := writeJSON(h.path, next); err != nil {
		return err
	}
	h.entries = next
	return nil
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
