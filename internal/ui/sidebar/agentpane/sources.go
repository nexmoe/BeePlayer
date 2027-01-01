// Adapted from Alma desktop-native/internal/app/{src_sources,src_cite,src_mcpsearch}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"encoding/json"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

type replySources struct {
	id      string
	results []srcResult
	known   map[int]*srcResult
}

func searchOutput(p harness.Part) (web, mcp bool) {
	if p.IsError || p.ParentToolCallID != "" || p.Output == nil || p.Type != harness.PartToolCall && p.Type != harness.PartToolResult {
		return false, false
	}
	name := strings.ReplaceAll(strings.ToLower(p.ToolName), "-", "_")
	if name == "websearch" || name == "web_search" {
		return true, false
	}
	at := strings.LastIndex(name, "__")
	if at < 1 {
		return false, false
	}
	name = name[at+2:]
	return false, name == "tavily_search" || name == "firecrawl_search" || strings.Contains(name, "web_search") || strings.Contains(name, "websearch")
}

func sourcesFor(msg harness.Message) *replySources {
	var found, pages []srcResult
	for _, p := range msg.Parts {
		web, mcp := searchOutput(p)
		if !web && !mcp {
			continue
		}
		raw, err := json.Marshal(p.Output)
		if err != nil {
			continue
		}
		if web {
			if text, ok := p.Output.(string); ok {
				raw = []byte(strings.TrimSpace(text))
			}
			if _, items, ok := srcParseOutput(raw); ok {
				found = append(found, items...)
				continue
			}
		}
		pages = append(pages, srcMCPPages(raw)...)
	}
	if len(found)+len(pages) == 0 {
		return nil
	}
	out := &replySources{id: msg.ID, known: make(map[int]*srcResult)}
	for i, r := range append(found, pages...) {
		parsed, err := url.Parse(r.URL)
		if !r.linked() || err != nil || parsed.Hostname() == "" {
			continue
		}
		if i < len(found) {
			n := i + 1
			if r.CitationIndex != nil {
				n = *r.CitationIndex
			}
			out.known[n] = &r
		}
		out.results = append(out.results, r)
	}
	if len(out.results) == 0 {
		return nil
	}
	return out
}
func (o replyOptions) cite(text string) string {
	if o.sources != nil && strings.Contains(text, "[") {
		if src := o.sources.Get(); src != nil && len(src.known) > 0 {
			return srcRewriteCites(text, src.id, src.known)
		}
	}
	return text
}

func (o replyOptions) sourceAt(dest string) *srcResult {
	if o.sources == nil || !strings.HasPrefix(dest, srcCiteScheme) {
		return nil
	}
	id, n := srcCiteRef(dest)
	if src := ui.Untrack(o.sources.Get); src != nil && src.id == id {
		return src.known[n]
	}
	return nil
}

func renderSources(src *replySources, opts replyOptions) {
	if src == nil {
		return
	}
	ctx, tk := ui.Current(), opts.palette()
	open := ui.NewSignal(false)
	label := i18n.Tf("sidebar.agent.sources.used", map[string]any{"count": len(src.results)})
	ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
		ui.ButtonBase().Label(label).OnClick(func() { open.Set(!open.Peek()) }).Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.TextColor(tk.TextMuted))
			ui.Icon(agentIcon("chevron-down")).Style(s.Width(12), s.Height(12), s.TextColor(tk.TextMuted))
		})
		ui.Show(open.Get, func() {
			for _, r := range src.results {
				ui.ButtonBase().Label(r.Title).Tooltip(r.URL).OnClick(func() { ctx.OpenURL(r.URL) }).Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					ui.Text(r.Title+" · "+srcHostname(r.URL)).Style(s.FontSize(12), s.TextColor(tk.Accent), s.MinWidth(0))
				})
			}
		})
	})
}
