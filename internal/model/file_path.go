package model

import (
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// NormalizeFilePath decodes local file URLs once and leaves other URLs intact.
// The second result distinguishes local paths from remote resources.
func NormalizeFilePath(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" || filepath.IsAbs(p) {
		return p, p != ""
	}
	u, err := url.Parse(p)
	if err != nil {
		return p, !strings.Contains(p, "://")
	}
	if u.Scheme == "" || (len(u.Scheme) == 1 && !strings.Contains(p, "://")) { // includes Windows drive letters
		return p, true
	}
	if u.Scheme != "file" || u.User != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) || u.Path == "" {
		return p, false
	}
	// url.Parse has already unescaped Path, including any literal percent signs.
	local := filepath.FromSlash(u.Path)
	if runtime.GOOS == "windows" && len(local) > 2 && local[0] == '\\' && local[2] == ':' {
		local = local[1:]
	}
	return local, true
}

// PluginPackagePath recognizes local plugin archives for both open and drop events.
func PluginPackagePath(raw string) (string, bool) {
	p, local := NormalizeFilePath(raw)
	if !local || !slices.Contains(PluginExtensions, strings.ToLower(strings.TrimPrefix(filepath.Ext(p), "."))) {
		return "", false
	}
	return p, true
}
