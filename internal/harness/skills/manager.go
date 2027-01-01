// Adapted from github.com/yetone/alma/server-go/internal/skills and skillspath.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Package skills indexes SKILL.md summaries and loads instructions on demand.
package skills

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

type Source string

const (
	Personal Source = "personal"
	Shared   Source = "shared"
	Embedded Source = "embedded"
)

type Skill struct {
	ID, Name, Description string
	ManualOnly            bool `json:"manualOnly,omitempty"`
	Source                Source
	Error                 string `json:"skillError,omitempty"`
}

type Config struct {
	DataDir, Home string
	Shared        bool
	Embedded      fs.FS
	// ResolvePrompt can bind agent.ResolvePromptUILanguage to the current locale.
	// With no resolver the English default is used.
	ResolvePrompt func(string) string
}

type entry struct {
	Skill
	base, dir string
}

type Manager struct {
	config   Config
	personal string
	mu       sync.RWMutex
	entries  map[string]entry
}

func NewManager(c Config) (*Manager, error) {
	if c.DataDir == "" {
		return nil, errors.New("missing skill data directory")
	}
	if c.Home == "" && c.Shared {
		c.Home, _ = os.UserHomeDir()
	}
	if c.ResolvePrompt == nil {
		c.ResolvePrompt = func(s string) string { return strings.ReplaceAll(s, "{{uiLanguage}}", "English") }
	}
	m := &Manager{config: c, personal: filepath.Join(c.DataDir, "skills")}
	if err := m.Refresh(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Refresh() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refresh()
}

func (m *Manager) refresh() error {
	next := make(map[string]entry)
	scan := func(source Source, base string, root fs.FS) error {
		dirs, err := fs.ReadDir(root, ".")
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, d := range dirs {
			if !d.IsDir() || !validName(d.Name()) {
				continue
			}
			e := entry{Skill: Skill{ID: fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Join(base, d.Name()))))[:16], Name: d.Name(), Source: source}, dir: d.Name(), base: base}
			b, err := m.read(e, "SKILL.md")
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil {
				var name, desc string
				name, desc, _, err = parseSkill(string(b), &e.ManualOnly)
				if err == nil {
					if source == Personal && name != e.dir {
						err = errors.New("personal skill name must match directory")
					} else {
						e.Name, e.Description = name, desc
					}
				}
			}
			if err != nil {
				e.Error = err.Error()
			}
			if _, exists := next[e.Name]; !exists {
				next[e.Name] = e
			}
		}
		return nil
	}
	if err := scan(Personal, m.personal, os.DirFS(m.personal)); err != nil {
		return err
	}
	if m.config.Shared {
		for _, dir := range SharedPaths(m.config.Home) {
			if err := scan(Shared, dir, os.DirFS(dir)); err != nil {
				return err
			}
		}
	}
	if root := m.config.Embedded; root != nil {
		if err := scan(Embedded, "", root); err != nil {
			return err
		}
	}
	m.entries = next
	return nil
}

func (m *Manager) List() []Skill {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Skill, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e.Skill)
	}
	slices.SortFunc(out, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Save replaces just the Markdown file, preserving references and assets.
func (m *Manager) Save(name, content string) error { return m.save(name, content, nil) }

// SaveGenerated checks the version that was shown to the user under the same
// lock that protects manual edits. A suggestion cannot shadow a shared skill.
func (m *Manager) SaveGenerated(name, content, expected string) error {
	return m.save(name, content, &expected)
}

func (m *Manager) GeneratedBase(name string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.generatedBase(name)
}

func (m *Manager) generatedBase(name string) (string, error) {
	e, ok := m.entries[name]
	if !ok {
		return "", nil
	}
	if e.Source != Personal || e.Error != "" {
		return "", fs.ErrExist
	}
	raw, err := m.read(e, "SKILL.md")
	return string(raw), err
}

func ValidateGenerated(name, content string) bool {
	n, _, body, err := parseMarkdown(content)
	return err == nil && validName(name) && n == name && strings.TrimSpace(body) != ""
}

func ValidName(name string) bool { return validName(name) }

func ValidMarkdown(name, content string) bool {
	if !validName(name) {
		return false
	}
	n, _, _, err := parseMarkdown(content)
	return err == nil && n == name
}

func (m *Manager) ReadPersonalMarkdown(name string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.entries[name]
	if !ok || e.Source != Personal || e.Error != "" {
		return "", fs.ErrNotExist
	}
	raw, err := m.read(e, "SKILL.md")
	return string(raw), err
}

func (m *Manager) save(name, content string, expected *string) error {
	n, _, _, err := parseMarkdown(content)
	if err != nil {
		return err
	}
	if !validName(name) || n != name {
		return fs.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if expected != nil {
		if err := m.refresh(); err != nil {
			return err
		}
		cur, err := m.generatedBase(name)
		if err != nil || cur != *expected {
			return fs.ErrExist
		}
	}
	if err = os.MkdirAll(m.personal, 0700); err != nil {
		return err
	}
	parent, err := os.OpenRoot(m.personal)
	if err != nil {
		return err
	}
	defer parent.Close()
	if err = parent.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := parent.Lstat(name)
	if err != nil || !st.IsDir() {
		return fs.ErrInvalid
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp := ".skill-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, err = f.WriteString(content)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = dir.Rename(tmp, "SKILL.md"); err != nil {
		return err
	}
	return m.refresh()
}

// Import accepts a Markdown file or a directory containing SKILL.md.
// Stage the complete directory before publishing it. Never merge two skills.
func (m *Manager) Import(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	doc := path
	if info.IsDir() {
		doc = filepath.Join(path, "SKILL.md")
	}
	st, err := os.Lstat(doc)
	if err != nil || !st.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	b, err := os.ReadFile(doc)
	if err != nil {
		return "", err
	}
	name, _, _, err := parseMarkdown(string(b))
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err = os.MkdirAll(m.personal, 0700); err != nil {
		return "", err
	}
	dest := filepath.Join(m.personal, name)
	if _, err = os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", name, fs.ErrExist)
	}
	tmp, err := os.MkdirTemp(m.personal, ".import-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if info.IsDir() {
		src, err := os.OpenRoot(path)
		if err != nil {
			return "", err
		}
		defer src.Close()
		stage, _ := os.Stat(tmp)
		err = fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			fi, e := d.Info()
			if e != nil {
				return e
			}
			if os.SameFile(fi, stage) || (!fi.Mode().IsRegular() && !d.IsDir()) {
				return fs.ErrInvalid
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		if err = os.CopyFS(tmp, src.FS()); err != nil {
			return "", err
		}
	} else if err = os.WriteFile(filepath.Join(tmp, "SKILL.md"), b, 0600); err != nil {
		return "", err
	}
	if err = os.Rename(tmp, dest); err != nil {
		return "", err
	}
	return name, m.refresh()
}

func (m *Manager) Delete(name string) error {
	if !validName(name) {
		return fs.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, err := os.OpenRoot(m.personal)
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err = dir.Lstat(filepath.Join(name, "SKILL.md")); err != nil {
		return err
	}
	if err = dir.RemoveAll(name); err != nil {
		return err
	}
	return m.refresh()
}

// Reset removes a personal override, revealing the next source in precedence.
func (m *Manager) Reset(name string) error {
	err := m.Delete(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
