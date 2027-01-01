// Adapted from Alma desktop-native/internal/app/{w4_userlinks,ts_fileref}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
)

var (
	tsExt        = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]*$`)
	tsBareDomain = regexp.MustCompile(`(?i)^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+(?:com|net|org|cn|edu|gov|io|dev|app|ai|co|me|xyz|top|uk|jp|de|fr|ru|tech|site|tv|now|cloud|online|biz|us|hk|tw|kr|eu|gg|fm|page|link|work|space|shop|store|blog|news|wiki|email|tools)$`)
	// In free prose require a path prefix. Quoting delimits names with spaces.
	pathPrefix  = `(?i:file://(?:localhost)?/|[a-z]:[\\/]|[.~]?/)`
	pathToken   = regexp.MustCompile(`(?m)(?:^|[\s=（(：，、])(?:["'“「](` + pathPrefix + `[^"'”」\r\n]+)["'”」]|(` + pathPrefix + "[^\\s<>\"'`，。；！？）】」』、|]+))")
	escapeLabel = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "<", `\<`, ">", `\>`)
)

func pathDestination(path string) string {
	if strings.HasPrefix(strings.ToLower(path), "file:") {
		return path
	}
	return (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

func (o replyOptions) codeLink(code string) (string, bool) {
	p := strings.TrimSpace(code)
	if len(p) > 1 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	if strings.Contains(p, " -") || strings.ContainsAny(p, "\r\n|<>") || strings.Contains(p, "://") && !strings.HasPrefix(strings.ToLower(p), "file://") {
		return "", false
	}
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(strings.ToLower(p), "file:") {
		clean := fileLineSuffix.ReplaceAllString(p, "")
		if strings.ContainsAny(clean, " \t=;()?*") || tsBareDomain.MatchString(clean) || !strings.ContainsFunc(clean, unicode.IsLetter) ||
			!strings.ContainsAny(clean, `/\`) && !tsExt.MatchString(clean) {
			return "", false
		}
	}
	dest := pathDestination(p)
	return dest, replyFilePath(dest, o.FileDir) != ""
}

// Each range indexes the original string. Leave punctuation and quotes outside
// the clickable text and keep slashes inside network URLs out of the matches.
func pathRanges(text string, visit func(start, end int, dest string)) {
	if !strings.ContainsAny(text, `/\`) {
		return
	}
	for _, m := range pathToken.FindAllStringSubmatchIndex(text, -1) {
		lo, hi := m[2], m[3]
		if lo < 0 {
			lo, hi = m[4], m[5]
			p := strings.TrimRight(text[lo:hi], ".,;:!?，。；：！？）】」』、")
			for extra := strings.Count(p, ")") - strings.Count(p, "("); extra > 0 && strings.HasSuffix(p, ")"); extra-- {
				p = p[:len(p)-1]
			}
			hi = lo + len(p)
		}
		p := text[lo:hi]
		if p == "" || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "<>") {
			continue
		}
		visit(lo, hi, pathDestination(p))
	}
}

// Only transform visible text, preserving existing links, inline code and
// fenced blocks. The table uses the same inline renderer.
func (o replyOptions) linkifyPaths(src string) string {
	if !strings.Contains(src, "![") && !pathToken.MatchString(src) {
		return src
	}
	d := parser.New(parser.Default)
	d.Set(src)
	var out strings.Builder
	pos := 0
	for i := 1; i < d.Len(); i++ {

		in := d.Inlines(i)
		for j := 0; j < len(in); {
			n := in[j]
			if n.Kind == parser.Strong || n.Kind == parser.Emphasis || n.Kind == parser.Strikethrough {
				j++
				continue
			}
			j = n.Next
			if n.Start < pos || n.End > len(src) {
				continue
			}
			if n.Kind == parser.Image && !n.Pending {
				// A local Markdown image is also a file reference. Keep artifact://
				// images on the dedicated frame and clip renderer.
				if path := replyFilePath(n.Dest, o.FileDir); path != "" {
					out.WriteString(src[pos:n.Start])
					if strings.HasPrefix(src[n.Start:n.End], "![]") {
						out.WriteString("[" + escapeLabel.Replace(filepath.Base(path)) + "]")
						out.WriteString(src[n.Start+3 : n.End])
					} else {
						out.WriteString(strings.TrimPrefix(src[n.Start:n.End], "!"))
					}
					pos = n.End
				}
				continue
			}
			if n.Kind != parser.Text {
				continue
			}
			pathRanges(src[n.Start:n.End], func(start, end int, dest string) {
				lo, hi := n.Start+start, n.Start+end
				out.WriteString(src[pos:lo])
				out.WriteString("[" + escapeLabel.Replace(src[lo:hi]) + "](<" + dest + ">)")
				pos = hi
			})
		}
	}
	if pos == 0 {
		return src
	}
	out.WriteString(src[pos:])
	return out.String()
}

// User text and tool results are plain text. Keep them literal, including
// command and JSON syntax, adding only the actions on recognized paths.
func (o replyOptions) pathText(text string) ui.Element {
	if !pathToken.MatchString(text) {
		return ui.Text(text)
	}
	return ui.RichText(func() {
		pos := 0
		pathRanges(text, func(lo, hi int, dest string) {
			path := replyFilePath(dest, o.FileDir)
			if path == "" {
				return
			}
			if lo > pos {
				ui.Text(text[pos:lo])
			}
			fileElement(ui.Text(text[lo:hi]), path, o.OnRevealFile).Style(s.TextColor(o.palette().Accent))
			pos = hi
		})
		if pos < len(text) {
			ui.Text(text[pos:])
		}
	})
}

func (o replyOptions) payloadText(key, value string, limit int) ui.Element {
	label := value
	if limit > 0 {
		label = truncateRunes(value, limit)
	}
	if ui.SafeToOpen(value) && !strings.ContainsAny(value, " \t\r\n") {
		return ui.Link(label, value)
	}
	if isPathKey(key) {
		if path := replyFilePath(pathDestination(value), o.FileDir); path != "" {
			return fileElement(ui.Text(label), path, o.OnRevealFile)
		}
	}
	return o.pathText(label)
}

func isPathKey(key string) bool {
	switch strings.ToLower(key) {
	case "path", "file", "filepath", "file_path", "directory", "dir", "folder", "cwd", "outputpath", "output_path":
		return true
	}
	return false
}
