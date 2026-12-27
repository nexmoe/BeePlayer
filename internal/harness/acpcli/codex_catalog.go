// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package acpcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const CodexAcpPackage = "@agentclientprotocol/codex-acp"
const LegacyCodexAcpPackage = "@zed-industries/codex-acp"

// IsLegacyCodexAcp covers npm launchers, native package paths (including
// Windows) and symlinks, even when a stale symlink's target no longer exists.
func IsLegacyCodexAcp(path string) bool {
	legacy := func(s string) bool {
		return strings.Contains(strings.ToLower(strings.ReplaceAll(s, `\`, "/")), LegacyCodexAcpPackage)
	}
	if legacy(path) {
		return true
	}
	if link, e := os.Readlink(path); e == nil && legacy(link) {
		return true
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil {
		return false
	}
	return legacy(real) || legacy(string(readHead(real)))
}

var tableRE = regexp.MustCompile(`^\[\s*profiles\s*\.\s*("[^"]+"|'[^']+'|[\w-]+)\s*\]\s*(?:#.*)?$`)
var settingRE = regexp.MustCompile(`^(profile|model_catalog_json)\s*=\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*(?:#.*)?$`)

func unquote(s string) string {
	if strings.HasPrefix(s, `"`) {
		v, _ := strconv.Unquote(s)
		return v
	}
	return strings.Trim(s, "'")
}

func expandHome(s, home string) string {
	if strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		return filepath.Join(home, s[2:])
	}
	if s == "~" {
		return home
	}
	return s
}

// CodexCatalogPath reads only the two TOML string keys that govern the
// catalog. An unrelated table or array cannot override a root setting.
func CodexCatalogPath(codexHome, home string) string {
	dir := expandHome(strings.TrimSpace(codexHome), home)
	if dir == "" {
		dir = filepath.Join(home, ".codex")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
	var profile, table string
	paths := make(map[string]string)
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			table = "\x00"
			if m := tableRE.FindStringSubmatch(line); m != nil {
				table = unquote(m[1])
			}
		} else if m := settingRE.FindStringSubmatch(line); m != nil {
			if m[1] == "model_catalog_json" {
				paths[table] = unquote(m[2])
			} else if table == "" {
				profile = unquote(m[2])
			}
		}
	}
	custom := paths[profile]
	if custom == "" {
		custom = paths[""]
	}
	if custom != "" {
		file := expandHome(custom, home)
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		if st, e := os.Stat(file); e == nil && st.Mode().IsRegular() {
			return file
		}
	}
	return filepath.Join(dir, "models_cache.json")
}

func readCatalog(path string) []ModelInfo {
	b, err := os.ReadFile(path)
	var data struct{ Models []json.RawMessage }
	if err != nil || json.Unmarshal(b, &data) != nil {
		return nil
	}
	var models []ModelInfo
	for _, raw := range data.Models {
		var item struct {
			Slug        string
			DisplayName string `json:"display_name"`
			Default     string `json:"default_reasoning_level"`
			Reasoning   []any  `json:"supported_reasoning_levels"`
			Tiers       []any  `json:"service_tiers"`
			Additional  []any  `json:"additional_speed_tiers"`
		}
		if json.Unmarshal(raw, &item) != nil || item.Slug == "" {
			continue
		}
		m := ModelInfo{ID: item.Slug, Name: item.DisplayName, DefaultReasoningEffort: item.Default}
		if m.Name == "" {
			m.Name = m.ID
		}
		for _, v := range item.Reasoning {
			if obj, ok := v.(map[string]any); ok {
				v = obj["effort"]
			}
			if s, ok := v.(string); ok && s != "" {
				m.ThinkingEffort = append(m.ThinkingEffort, s)
			}
		}
		for _, v := range append(item.Tiers, item.Additional...) {
			if obj, ok := v.(map[string]any); ok {
				v = obj["id"]
			}
			switch v {
			case "fast", "priority":
				m.Fast = true
			case "ultrafast":
				m.Ultrafast = true
			}
		}
		m.Ultrafast = m.Fast && m.Ultrafast
		models = append(models, m)
	}
	return models
}

func (h Host) codexCatalogPath() string {
	h = h.defaults()
	return CodexCatalogPath(h.Getenv("CODEX_HOME"), h.Home)
}

// CodexCatalog caches parsed models until the local catalog file changes.
type CodexCatalog struct {
	mu     sync.Mutex
	path   string
	file   os.FileInfo
	models []ModelInfo
}

// Models reads the local catalog without launching the adapter.
func (c *CodexCatalog) Models(h Host) []ModelInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := h.codexCatalogPath()
	file, err := os.Stat(path)
	if err != nil || !file.Mode().IsRegular() {
		c.file, c.models = nil, nil
		return nil
	}
	if c.file == nil || path != c.path || !os.SameFile(file, c.file) ||
		file.Size() != c.file.Size() || file.ModTime() != c.file.ModTime() {
		c.path, c.file, c.models = path, file, readCatalog(path)
	}
	models := slices.Clone(c.models)
	for i := range models {
		models[i].ThinkingEffort = slices.Clone(models[i].ThinkingEffort)
	}
	return models
}

// BackfillCodexCatalog preserves live model ordering and effort choices.
func BackfillCodexCatalog(live, catalog []ModelInfo) []ModelInfo {
	byID := map[string]ModelInfo{}
	for _, m := range catalog {
		byID[m.ID] = m
	}
	out := append([]ModelInfo(nil), live...)
	for i, m := range out {
		c := byID[m.ID]
		if len(m.ThinkingEffort) == 0 {
			out[i].ThinkingEffort = c.ThinkingEffort
		}
		if m.DefaultReasoningEffort == "" {
			out[i].DefaultReasoningEffort = c.DefaultReasoningEffort
		}
		out[i].Fast = m.Fast || c.Fast
		out[i].Ultrafast = m.Ultrafast || c.Ultrafast
	}
	return out
}
