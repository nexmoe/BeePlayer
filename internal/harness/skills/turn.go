// Adapted from github.com/yetone/alma/server-go/internal/skills and skillspath.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package skills

import (
	"bytes"
	"errors"
	"html"
	"io/fs"
	"strings"
	"unicode/utf8"
)

// AvailableSkills lists only summaries. Broken entries remain in List for repair.
func (m *Manager) AvailableSkills() string {
	return m.Catalog(nil)
}

// Catalog optionally filters the progressive skill list using sidebar preferences.
func (m *Manager) Catalog(enabled func(string) bool) string {
	var out strings.Builder
	for _, s := range m.List() {
		if s.ManualOnly || s.Error != "" || enabled != nil && !enabled(s.Name) {
			continue
		}
		if out.Len() == 0 {
			out.WriteString("<available_skills>\n")
		}
		out.WriteString("<skill><name>" + html.EscapeString(s.Name) + "</name><description>" + html.EscapeString(m.config.ResolvePrompt(s.Description)) + "</description></skill>\n")
	}
	if out.Len() > 0 {
		out.WriteString("</available_skills>")
	}
	return out.String()
}

func (m *Manager) read(e entry, rel string) ([]byte, error) {
	if e.Source == Embedded {
		return fs.ReadFile(m.config.Embedded, e.dir+"/"+rel)
	}
	return readDisk(e.base, e.dir, rel)
}

func (m *Manager) load(name, rel string) ([]byte, error) {
	if !validName(name) || !fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\\:\x00") {
		return nil, fs.ErrInvalid
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.entries[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if e.Error != "" {
		return nil, errors.New(e.Error)
	}
	return m.read(e, rel)
}

func (m *Manager) ReadSkill(name string) (string, error) {
	b, err := m.load(name, "SKILL.md")
	if err != nil {
		return "", err
	}
	n, _, body, err := parseMarkdown(string(b))
	if err != nil {
		return "", err
	}
	if n != name {
		return "", errors.New("skill renamed, refresh the library")
	}
	return m.config.ResolvePrompt(body), nil
}

func (m *Manager) ReadResource(name, relPath string) ([]byte, error) {
	b, err := m.load(name, relPath)
	if err == nil && bytes.Contains(b, []byte("{{uiLanguage}}")) && utf8.Valid(b) && !bytes.Contains(b, []byte{0}) {
		b = []byte(m.config.ResolvePrompt(string(b)))
	}
	return b, err
}
