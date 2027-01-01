// File link handling adapted from Alma desktop-native/internal/app/{mx_links,ts_fileref}.go.
// Copyright (c) 2025-2026 yetone (MIT, see THIRD_PARTY_LICENSES.md).
package agentpane

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

var fileLineSuffix = regexp.MustCompile(`:\d+(?::\d+)?$`)

// A reply has no project root. Only an old, relative link needs the original
// conversation's directory. Never resolve against the player's launch directory.
func replyFilePath(dest, dir string) string {
	raw := strings.TrimSpace(dest)
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	// A numeric URI like tel:123 is not a file with a line suffix.
	if i := strings.IndexByte(raw, ':'); i > 0 && !strings.EqualFold(raw[:i], "file") &&
		!filepath.IsAbs(raw) && !strings.ContainsAny(raw[:i], "/\\.") {
		return ""
	}
	raw = fileLineSuffix.ReplaceAllString(raw, "")
	if raw == "" {
		return ""
	}
	var path string
	if strings.HasPrefix(strings.ToLower(raw), "file:") {
		local, ok := model.NormalizeFilePath(raw)
		if !ok || !filepath.IsAbs(local) {
			return ""
		}
		path = local
	} else {
		decoded, err := url.PathUnescape(raw)
		if err != nil {
			return ""
		}
		path = filepath.FromSlash(decoded)
	}
	if strings.IndexFunc(path, unicode.IsControl) >= 0 || strings.HasPrefix(strings.ReplaceAll(path, `\`, "/"), "//") {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	if strings.Contains(path, ":") {
		return ""
	}
	if path == "~" || strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return ""
		}
		dir = home
		path = strings.TrimPrefix(path[1:], string(filepath.Separator))
		if path == "" {
			return dir
		}
	}
	if !filepath.IsAbs(dir) || !filepath.IsLocal(path) {
		return ""
	}
	return filepath.Join(dir, path)
}

func withReplyLinks(md *markdown.Options, opts replyOptions) *markdown.Options {
	md.OnLink = func(dest string) bool {
		if src := opts.sourceAt(dest); src != nil {
			ui.Current().OpenURL(src.URL)
			return true
		}
		if sec, ok := agent.ParseSeekURL(dest); ok {
			if opts.OnSeek != nil {
				opts.OnSeek(sec)
			}
			return true
		}
		if opts.OnMediaLink != nil {
			if u, err := url.Parse(dest); err == nil {
				if link, ok := model.ParseMediaLink(u); ok {
					opts.OnMediaLink(link)
					return true
				}
			}
		}
		if path := replyFilePath(dest, opts.FileDir); path != "" && opts.OnRevealFile != nil {
			opts.OnRevealFile(path)
			return true
		}
		return false
	}
	md.CodeLink = opts.codeLink
	md.Preview = func(dest string) func(ui.Element) {
		if src := opts.sourceAt(dest); src != nil {
			return func(tip ui.Element) {
				tip.Style(s.MaxWidth(340), s.Padding(8), s.Background(s.Palette.Surface))
				ui.Column().Style(s.Gap(5)).Children(func() {
					ui.Text(src.Title+" · "+srcHostname(src.URL)).Style(s.FontSize(13), s.FontWeight(600))
					snippet := src.Snippet
					if snippet == "" {
						snippet = src.Summary
					}
					if runes := []rune(snippet); len(runes) > 260 {
						snippet = string(runes[:260]) + "…"
					}
					if snippet != "" {
						ui.Text(snippet).Style(s.FontSize(12))
					}
				})
			}
		}
		path := replyFilePath(dest, opts.FileDir)
		if path == "" {
			return nil
		}
		return func(tip ui.Element) {
			tip.Style(s.MaxWidth(440), s.Padding(6, 9), s.Radius(7), s.Background(s.Palette.Surface))
			ui.Text(path).Style(s.FontSize(12))
		}
	}
	md.LinkMenu = func(m *ui.Menu, dest string) {
		path := replyFilePath(dest, opts.FileDir)
		if path == "" {
			return
		}
		fileLinkMenu(m, path, opts.OnRevealFile)
	}
	return md
}

func fileLinkMenu(m *ui.Menu, path string, reveal func(string)) {
	ctx := ui.Current()
	m.Item(i18n.T("win.inspector.copyPath")).OnClick(func() { chrome.CopyText(ctx, path) })
	if reveal != nil {
		m.Item(i18n.T("osd.revealInFileManager")).OnClick(func() { reveal(path) })
	}
	m.Separator()
	m.EditItems()
}

// Attachments and generated files already carry native paths. Keep literal
// percent signs, fragments and spaces out of URL parsing on this route.
func fileElement(el ui.Element, path string, reveal func(string)) ui.Element {
	if reveal == nil || !filepath.IsAbs(path) {
		return el
	}
	path = filepath.Clean(path)
	return el.Role(ui.RoleLink).Focusable().Tooltip(path).Style(s.Cursor(s.CursorPointer), s.Hover(s.Underline(true))).
		OnClick(func() { reveal(path) }).
		ContextMenu(func(m *ui.Menu) { fileLinkMenu(m, path, reveal) })
}
