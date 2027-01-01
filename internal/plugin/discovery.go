package plugin

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

// DiscoveryIssue describes a broken bundle without exposing an external path.
// Key is local to the current registry; a caller cannot supply a removal path.
type DiscoveryIssue struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type discoveryProblem struct {
	DiscoveryIssue
	file os.FileInfo
}

func (m *Manager) discoverPackages() error {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	duplicates := make(map[string]bool)
	first := make(map[string]os.DirEntry)
	for _, entry := range entries {
		name := entry.Name()
		legacy := strings.HasSuffix(name, compat.LegacyBundleExtension)
		external := strings.HasSuffix(name, DevelopmentLinkSuffix)
		if external {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
		} else if !entry.IsDir() || !legacy && !strings.HasSuffix(name, installedBundleSuffix) {
			continue
		}
		root := filepath.Join(m.dir, name)
		if external {
			root, err = filepath.EvalSymlinks(root)
			if err != nil {
				m.noteDiscoveryIssue(entry, ERR_MANIFEST_INVALID, "Development folder unavailable")
				continue
			}
		}
		manifest, err := readBundleManifest(root)
		if legacy && errors.Is(err, errUnsupportedAPI) {
			continue
		}
		if err != nil {
			code, reason := ERR_MANIFEST_INVALID, "Invalid or unreadable plugin manifest"
			if errors.Is(err, errUnsupportedAPI) {
				code, reason = "ERR_API_UNSUPPORTED", "Unsupported plugin API"
			}
			m.noteDiscoveryIssue(entry, code, reason)
			continue
		}
		id := manifest.Identifier
		if _, failed := m.issues["recovery-"+id]; failed {
			continue
		}
		p := m.plugins[id]
		if p != nil || duplicates[id] {
			if p != nil && !p.Builtin {
				delete(m.plugins, id)
				duplicates[id] = true
				m.noteDiscoveryIssue(first[id], "ERR_PLUGIN_DUPLICATE", "Duplicate plugin identifier")
			}
			m.noteDiscoveryIssue(entry, "ERR_PLUGIN_DUPLICATE", "Duplicate plugin identifier")
			continue
		}
		p = m.managed(manifest, root, external)
		if external {
			p.linkPath = filepath.Join(m.dir, name)
		} else {
			p.Origin = m.origins[id]
		}
		m.plugins[id] = p
		first[id] = entry
	}
	return nil
}

func readBundleManifest(root string) (Manifest, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return Manifest{}, err
	}
	defer dir.Close()
	f, err := dir.Open("Info.json")
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	return ParseManifest(f)
}

func (m *Manager) noteDiscoveryIssue(entry os.DirEntry, code, msg string) {
	key := entry.Name()
	file, _ := entry.Info()
	m.issues[key] = discoveryProblem{DiscoveryIssue{key, key, code, msg}, file}
	m.Record(DiagRecord{Source: "discovery", Instance: "host", Level: "error", Code: code, Msg: msg, Fields: map[string]any{"bundle": key}})
}

func (m *Manager) DiscoveryIssues() []DiscoveryIssue {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DiscoveryIssue
	for _, key := range slices.Sorted(maps.Keys(m.issues)) {
		out = append(out, m.issues[key].DiscoveryIssue)
	}
	return out
}

func (m *Manager) RemoveDiscoveryIssue(key string) error {
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	problem, ok := m.issues[key]
	if m.closed || !ok || problem.file == nil || !filepath.IsLocal(key) || filepath.Base(key) != key {
		return errors.New("unavailable discovery issue")
	}
	name := filepath.Join(m.dir, key)
	current, err := os.Lstat(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if !os.SameFile(problem.file, current) {
			return errors.New("bundle changed since discovery")
		}
		// Only unlink a development shortcut, never its target.
		if err = os.RemoveAll(name); err != nil {
			return err
		}
	}
	delete(m.issues, key)
	return nil
}
