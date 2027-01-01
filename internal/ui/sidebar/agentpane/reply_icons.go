// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// ---- Kubai Line icon cache for Agent reply UI ----

var (
	agentIconMu    sync.RWMutex
	agentIconCache = map[string]*ui.SVG{}
)

// agentIcon returns a cached crisp Kubai Icons Line-style SVG icon tailored for
// BeePlayer's Agent reply body UI (ActivitySegment, Markdown, Mermaid).
func agentIcon(name string) *ui.SVG {
	agentIconMu.RLock()
	if svg, ok := agentIconCache[name]; ok {
		agentIconMu.RUnlock()
		return svg
	}
	agentIconMu.RUnlock()

	var parsed *ui.SVG
	if raw, ok := agentCustomSVGs[name]; ok {
		parsed = ui.MustParseSVG([]byte(raw))
	} else {
		ctor, ok := agentIconCtors[name]
		if !ok {
			ctor = line.Wrench
		}
		parsed = ctor().SVG(line.Options{
			Variant:     line.Outline,
			StrokeWidth: theme.LineStrokeWidth,
		}, false)
	}

	agentIconMu.Lock()
	agentIconCache[name] = parsed
	agentIconMu.Unlock()
	return parsed
}

var agentCustomSVGs = map[string]string{
	"shield-check": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2Q8 5 4 5v7q0 6 8 10 8-4 8-10V5q-4 0-8-3Z M8.5 12l2.5 2.5 4.5-5"/></svg>`,
	"shield-half":  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2Q8 5 4 5v7q0 6 8 10 8-4 8-10V5q-4 0-8-3Z M12 2v20"/></svg>`,
	"shield-off":   `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><path d="M3 3l18 18M5 5H4v7q0 6 8 10 4-2 5.5-4.5M10 3.4 12 2q4 3 8 3v7l-.3 2"/></svg>`,
	"brain":        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 18V5"/><path d="M15 13a4.17 4.17 0 0 1-3-4 4.17 4.17 0 0 1-3 4"/><path d="M17.598 6.5A3 3 0 1 0 12 5a3 3 0 1 0-5.598 1.5"/><path d="M17.997 5.125a4 4 0 0 1 2.526 5.77"/><path d="M18 18a4 4 0 0 0 2-7.464"/><path d="M19.967 17.483A4 4 0 1 1 12 18a4 4 0 1 1-7.967-.517"/><path d="M6 18a4 4 0 0 1-2-7.464"/><path d="M6.003 5.125a4 4 0 0 0-2.526 5.77"/></svg>`,
	"thinking":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 18V5"/><path d="M15 13a4.17 4.17 0 0 1-3-4 4.17 4.17 0 0 1-3 4"/><path d="M17.598 6.5A3 3 0 1 0 12 5a3 3 0 1 0-5.598 1.5"/><path d="M17.997 5.125a4 4 0 0 1 2.526 5.77"/><path d="M18 18a4 4 0 0 0 2-7.464"/><path d="M19.967 17.483A4 4 0 1 1 12 18a4 4 0 1 1-7.967-.517"/><path d="M6 18a4 4 0 0 1-2-7.464"/><path d="M6.003 5.125a4 4 0 0 0-2.526 5.77"/></svg>`,
	"pencil":       `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/></svg>`,
	"making":       `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/></svg>`,
	"list-tree":    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12h-8"/><path d="M21 6H8"/><path d="M21 18h-8"/><path d="M3 6v4c0 1.1.9 2 2 2h3"/><path d="M3 10v6c0 1.1.9 2 2 2h3"/></svg>`,
	"circle-alert": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="12" x2="12" y1="8" y2="12"/><line x1="12" x2="12.01" y1="16" y2="16"/></svg>`,
}

var agentIconCtors = map[string]func() *line.Icon{
	"exploring":     line.Search,
	"search":        line.Search,
	"running":       line.Terminal,
	"terminal":      line.Terminal,
	"generic":       line.Wrench,
	"wrench":        line.Wrench,
	"mcp":           line.Plug,
	"skill":         line.Puzzle,
	"video":         line.Film,
	"transcript":    line.ScanText,
	"check":         line.Check,
	"circle-check":  line.CircleCheck,
	"circle-x":      line.CircleX,
	"shield":        line.Info,
	"clock":         line.Clock,
	"chevron-down":  line.ChevronDown,
	"chevron-right": line.ChevronRight,
	"copy":          line.Copy,
	"download":      line.Download,
	"save":          line.Save,
	"zoom-in":       line.CirclePlus,
	"zoom-out":      line.CircleMinus,
	"reset":         line.RotateCcw,
	"external":      line.ExternalLink,
	"code":          line.FileCode,
	"compact":       line.FoldVertical,
	"question":      line.MessageSquare,
	"sliders":       line.Sliders,
	"play":          line.Play,
	"x":             line.X,
	"book":          line.BookOpen,
	"eye":           line.Eye,
	"settings":      line.Settings,
	"globe":         line.Globe,
}
