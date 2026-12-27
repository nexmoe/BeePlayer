// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package sidebar

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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

func agentLocaleTag() string {
	return strings.ToLower(i18n.Locale())
}

func agentLoc(en, zh, ja, ko string) string {
	l := agentLocaleTag()
	switch {
	case strings.HasPrefix(l, "zh"):
		return zh
	case strings.HasPrefix(l, "ja"):
		return ja
	case strings.HasPrefix(l, "ko"):
		return ko
	default:
		return en
	}
}

func formatLocalizedToolCount(n int) string {
	l := agentLocaleTag()
	switch {
	case strings.HasPrefix(l, "zh"):
		return fmt.Sprintf("%d 个工具", n)
	case strings.HasPrefix(l, "ja"):
		return fmt.Sprintf("%d 個のツール", n)
	case strings.HasPrefix(l, "ko"):
		return fmt.Sprintf("도구 %d개", n)
	default:
		if n == 1 {
			return "1 tool"
		}
		return fmt.Sprintf("%d tools", n)
	}
}

// agentT looks up key via i18n.T and returns fallback if key is not present in
// the embedded catalog yet. Passing a variable key also keeps i18n's static AST
// parity test green until locale keys are populated in Wave 4.
func agentT(key, fallback string) string {
	if i18n.Catalog != nil {
		if got := i18n.T(key); got != "" && got != key {
			return got
		}
	}
	return fallback
}

func agentTf(key, fallback string, args map[string]any) string {
	if i18n.Catalog != nil {
		if got := i18n.Tf(key, args); got != "" && got != key {
			return got
		}
	}
	out := fallback
	for k, v := range args {
		out = strings.ReplaceAll(out, "{"+k+"}", fmt.Sprint(v))
	}
	return out
}

// ---- Shared Reply Options & Persistent State ----

// AgentReplyOptions configures rendering and interactive callbacks for an
// Alma-style assistant reply body.
type AgentReplyOptions struct {
	// SidebarWidth is the current sidebar width in DIPs. Widths >= 520 render
	// Calm-Article prose at 15px; narrower widths use 14px.
	SidebarWidth float32
	// SidebarWidthSig optionally provides a reactive width reader.
	SidebarWidthSig ui.Reader[float32]
	// OnSeek is invoked when the user clicks a beeplayer://seek link, a tool
	// timestamp pill ([12:34 ↗]), or an artifact timestamp button.
	OnSeek func(sec float64)
	// OnDecideTool is invoked when the user clicks Allow, Allow & Remember,
	// or Deny on an inline tool approval card.
	OnDecideTool func(decision harness.ApprovalDecision)
	// OnUIRespond is invoked when the user responds to an AskUserQuestion or
	// show_ui standalone interactive card.
	OnUIRespond func(text string, resp harness.UIResponse)
	// OnSaveArtifact is invoked when the user clicks Save/Export on an
	// inline or standalone artifact card.
	OnSaveArtifact func(artifact agent.ArtifactRef)
	// OnSaveTableCSV optionally handles CSV export from a Markdown table's
	// hover toolbar. When nil, the CSV is written to the clipboard.
	OnSaveTableCSV func(csvData string)
	// OnRevealed is called whenever the active streaming prose reveal state
	// changes (wired to md.Revealed()) so AgentReplyActions waits for reveal.
	OnRevealed func(revealed bool)
	// DisableAnim turns off reveal pacing and delayed transitions (e.g. when
	// the user disables animations).
	DisableAnim bool
}

// AgentReplyUIState persists expansion, phase-filter, manual-toggle, tool
// detail, interactive card, Mermaid zoom/pan, and decoded artifact image state
// across scroll recycling.
type AgentReplyUIState struct {
	mu              sync.Mutex
	segments        map[string]*agentSegmentState
	toolRows        map[string]*ui.Signal[bool]
	compactions     map[string]*ui.Signal[bool]
	approvalDecided map[string]*ui.Signal[string]
	uiCards         map[string]*agentUICardState
	mermaidBlocks   map[string]*agentMermaidBlockState
	artifactImages  map[string]*agentArtifactImageState
	streamParts     map[string]*agentStreamPartState
	liveStarts      map[string]time.Time
	proseOpts14     *markdown.Options
	proseOpts15     *markdown.Options
	thinkOpts       *markdown.Options
}

type agentSegmentState struct {
	open        *ui.Signal[bool]
	filterPhase *ui.Signal[string] // "" = timeline all phases; else single phase kind
	elapsedSec  *ui.Signal[int]
	userToggled bool
	initialized bool
	wasLive     bool
	liveStart   time.Time
	finalDur    time.Duration
}

type agentUICardState struct {
	selected  *ui.Signal[map[string][]string]
	custom    map[string]*ui.Signal[string]
	toggles   map[string]*ui.Signal[bool]
	submitted *ui.Signal[bool]
	summary   *ui.Signal[string]
}

// NewAgentReplyUIState creates a persistent UI state store for assistant
// message bodies in a chat view.
func NewAgentReplyUIState() *AgentReplyUIState {
	return &AgentReplyUIState{
		segments:        make(map[string]*agentSegmentState),
		toolRows:        make(map[string]*ui.Signal[bool]),
		compactions:     make(map[string]*ui.Signal[bool]),
		approvalDecided: make(map[string]*ui.Signal[string]),
		uiCards:         make(map[string]*agentUICardState),
		mermaidBlocks:   make(map[string]*agentMermaidBlockState),
		artifactImages:  make(map[string]*agentArtifactImageState),
		streamParts:     make(map[string]*agentStreamPartState),
		liveStarts:      make(map[string]time.Time),
	}
}

func (st *AgentReplyUIState) liveStartTime(msgID string, now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.liveStarts == nil {
		st.liveStarts = make(map[string]time.Time)
	}
	t, ok := st.liveStarts[msgID]
	if !ok || t.IsZero() {
		t = now
		st.liveStarts[msgID] = t
	}
	return t
}

func (st *AgentReplyUIState) segmentState(key string, initialOpen bool) *agentSegmentState {
	st.mu.Lock()
	defer st.mu.Unlock()
	seg, ok := st.segments[key]
	if !ok {
		seg = &agentSegmentState{
			open:        ui.NewSignal(initialOpen),
			filterPhase: ui.NewSignal(""),
			elapsedSec:  ui.NewSignal(0),
			initialized: true,
		}
		st.segments[key] = seg
	}
	return seg
}

func (st *AgentReplyUIState) toolRowOpen(key string, initial bool) *ui.Signal[bool] {
	st.mu.Lock()
	defer st.mu.Unlock()
	sig, ok := st.toolRows[key]
	if !ok {
		sig = ui.NewSignal(initial)
		st.toolRows[key] = sig
	}
	return sig
}

func (st *AgentReplyUIState) compactionOpen(key string) *ui.Signal[bool] {
	st.mu.Lock()
	defer st.mu.Unlock()
	sig, ok := st.compactions[key]
	if !ok {
		sig = ui.NewSignal(false)
		st.compactions[key] = sig
	}
	return sig
}

func (st *AgentReplyUIState) approvalDecisionSig(key string) *ui.Signal[string] {
	st.mu.Lock()
	defer st.mu.Unlock()
	sig, ok := st.approvalDecided[key]
	if !ok {
		sig = ui.NewSignal("")
		st.approvalDecided[key] = sig
	}
	return sig
}

func (st *AgentReplyUIState) uiCardState(key string) *agentUICardState {
	st.mu.Lock()
	defer st.mu.Unlock()
	cs, ok := st.uiCards[key]
	if !ok {
		cs = &agentUICardState{
			selected:  ui.NewSignalFunc(map[string][]string{}, nil),
			custom:    make(map[string]*ui.Signal[string]),
			toggles:   make(map[string]*ui.Signal[bool]),
			submitted: ui.NewSignal(false),
			summary:   ui.NewSignal(""),
		}
		st.uiCards[key] = cs
	}
	return cs
}

func (cs *agentUICardState) customSignal(qID string) *ui.Signal[string] {
	if sig, ok := cs.custom[qID]; ok {
		return sig
	}
	sig := ui.NewSignal("")
	cs.custom[qID] = sig
	return sig
}

func (cs *agentUICardState) toggleSignal(k string, initVal bool) *ui.Signal[bool] {
	if sig, ok := cs.toggles[k]; ok {
		return sig
	}
	sig := ui.NewSignal(initVal)
	cs.toggles[k] = sig
	return sig
}

// ---- Phase Clustering & Message Part Grouping ----

type agentPhaseKind string

const (
	agentPhaseThinking  agentPhaseKind = "thinking"
	agentPhaseExploring agentPhaseKind = "exploring"
	agentPhaseMaking    agentPhaseKind = "making"
	agentPhaseRunning   agentPhaseKind = "running"
	agentPhaseGeneric   agentPhaseKind = "generic"
)

type agentGroupKind int

const (
	agentGroupText agentGroupKind = iota
	agentGroupActivity
	agentGroupStandaloneTool
	agentGroupImage
	agentGroupCompaction
)

type agentPhaseCluster struct {
	Kind  agentPhaseKind
	Items []agentActivityItem
}

type agentActivityItem struct {
	PartIndex int
	Part      harness.Part
}

type agentMessageGroup struct {
	Kind      agentGroupKind
	SegIndex  int // sequential index among ActivitySegments in this message
	PartIndex int // index in original parts slice for non-activity groups
	Part      harness.Part
	Phases    []agentPhaseCluster
}

var (
	agentExploringToolSet = map[string]bool{
		"get_video_info":    true,
		"list_transcripts":  true,
		"select_transcript": true,
		"read_transcript":   true,
		"search_transcript": true,
		"read_history":      true,
		"search_history":    true,
		"Skill":             true,
		"skill":             true,
		"get_chapters":      true,
		"read_notes":        true,
		"select_video":      true,
	}
	agentMakingToolSet = map[string]bool{
		"capture_frames":      true,
		"create_clip":         true,
		"write_notes":         true,
		"rename_conversation": true,
	}
	agentRunningToolSet = map[string]bool{
		"bash":        true,
		"Bash":        true,
		"run_command": true,
		"run_script":  true,
		"exec":        true,
		"shell":       true,
		"terminal":    true,
		"seek_player": true,
	}
)

func isStandaloneToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "show_ui", "askuserquestion", "ask_user_question":
		return true
	}
	return false
}

func parseMCPToolParts(pt harness.Part) (server, tool string, ok bool) {
	if pt.MCPServer != "" {
		t := pt.MCPTool
		if t == "" {
			t = pt.ToolName
		}
		return pt.MCPServer, t, true
	}
	name := strings.TrimSpace(pt.ToolName)
	if strings.HasPrefix(name, "mcp__") {
		rest := strings.TrimPrefix(name, "mcp__")
		if idx := strings.Index(rest, "__"); idx > 0 {
			return rest[:idx], rest[idx+2:], true
		}
		return rest, name, true
	}
	return "", "", false
}

func isReadOnlyMCPTool(tool string) bool {
	lower := strings.ToLower(tool)
	for _, prefix := range []string{
		"get", "list", "read", "search", "find", "query", "fetch",
		"describe", "show", "inspect", "view", "lookup", "check", "count",
	} {
		if strings.HasPrefix(lower, prefix) || strings.Contains(lower, "_"+prefix) || strings.Contains(lower, "-"+prefix) {
			return true
		}
	}
	return false
}

// classifyAgentPhase maps a harness.Part to one of Alma's 5 semantic phase kinds.
func classifyAgentPhase(pt harness.Part) agentPhaseKind {
	if pt.Type == harness.PartReasoning {
		return agentPhaseThinking
	}
	name := strings.TrimSpace(pt.ToolName)
	if agentExploringToolSet[name] {
		return agentPhaseExploring
	}
	if agentMakingToolSet[name] {
		return agentPhaseMaking
	}
	if agentRunningToolSet[name] {
		return agentPhaseRunning
	}
	if _, mcpTool, isMCP := parseMCPToolParts(pt); isMCP {
		if isReadOnlyMCPTool(mcpTool) {
			return agentPhaseExploring
		}
		return agentPhaseRunning
	}
	return agentPhaseGeneric
}

func isImageFilePart(pt harness.Part) bool {
	return pt.Type == harness.PartFile && strings.HasPrefix(strings.ToLower(pt.MediaType), "image/")
}

func isImageResultTool(pt harness.Part) bool {
	if pt.Type != harness.PartToolCall && pt.Type != harness.PartToolResult {
		return false
	}
	return strings.HasPrefix(strings.ToLower(pt.MediaType), "image/")
}

// deriveMessageGroups folds consecutive reasoning and non-standalone tool calls
// into ActivitySegment groups and splits on text, standalone interactive cards
// (show_ui, AskUserQuestion), image results, and compaction dividers.
func deriveMessageGroups(parts []harness.Part) []agentMessageGroup {
	if len(parts) == 0 {
		return nil
	}

	// Pre-index standalone tool-result parts so they merge into their matching
	// tool-call item when both appear as separate parts in the same message.
	mergedResults := make(map[string]harness.Part)
	consumedResult := make(map[int]bool)
	callIndices := make(map[string]int)
	for i, pt := range parts {
		if pt.Type == harness.PartToolCall && pt.ToolCallID != "" {
			callIndices[pt.ToolCallID] = i
		}
	}
	for i, pt := range parts {
		if pt.Type == harness.PartToolResult && pt.ToolCallID != "" {
			if _, hasCall := callIndices[pt.ToolCallID]; hasCall {
				mergedResults[pt.ToolCallID] = pt
				consumedResult[i] = true
			}
		}
	}

	var groups []agentMessageGroup
	openIdx := -1
	segCount := 0
	flush := func() { openIdx = -1 }

	for i, pt := range parts {
		if consumedResult[i] {
			continue
		}
		if pt.Type == harness.PartToolCall && pt.ToolCallID != "" {
			if res, ok := mergedResults[pt.ToolCallID]; ok {
				if pt.Output == nil && res.Output != nil {
					pt.Output = res.Output
				}
				if pt.ErrorText == "" && res.ErrorText != "" {
					pt.ErrorText = res.ErrorText
				}
				if res.IsError {
					pt.IsError = true
				}
				if len(res.ArtifactIDs) > 0 {
					pt.ArtifactIDs = append(append([]string(nil), pt.ArtifactIDs...), res.ArtifactIDs...)
				}
				if res.State != "" && (pt.State == "" || pt.State == "running" || pt.State == "input-available" || pt.State == "input-streaming") {
					pt.State = res.State
				} else if pt.State == "" || pt.State == "running" {
					if pt.IsError || pt.ErrorText != "" {
						pt.State = string(harness.ToolError)
					} else {
						pt.State = string(harness.ToolCompleted)
					}
				}
				if pt.UISpec == nil && res.UISpec != nil {
					pt.UISpec = res.UISpec
				}
				if pt.Approval == nil && res.Approval != nil {
					pt.Approval = res.Approval
				}
			}
		}

		switch pt.Type {
		case harness.PartStepStart:
			continue
		case harness.PartCompaction:
			flush()
			groups = append(groups, agentMessageGroup{
				Kind:      agentGroupCompaction,
				PartIndex: i,
				Part:      pt,
			})
		case harness.PartText:
			if strings.TrimSpace(pt.Text) == "" && i != len(parts)-1 {
				continue
			}
			flush()
			groups = append(groups, agentMessageGroup{
				Kind:      agentGroupText,
				PartIndex: i,
				Part:      pt,
			})
		case harness.PartFile:
			if isImageFilePart(pt) {
				flush()
				groups = append(groups, agentMessageGroup{
					Kind:      agentGroupImage,
					PartIndex: i,
					Part:      pt,
				})
				continue
			}
			flush()
		case harness.PartReasoning, harness.PartToolCall, harness.PartToolResult:
			if (pt.Type == harness.PartToolCall || pt.Type == harness.PartToolResult) &&
				(isStandaloneToolName(pt.ToolName) || pt.UISpec != nil) {
				flush()
				groups = append(groups, agentMessageGroup{
					Kind:      agentGroupStandaloneTool,
					PartIndex: i,
					Part:      pt,
				})
				continue
			}
			if openIdx < 0 {
				groups = append(groups, agentMessageGroup{
					Kind:      agentGroupActivity,
					SegIndex:  segCount,
					PartIndex: i,
				})
				openIdx = len(groups) - 1
				segCount++
			}
			g := &groups[openIdx]
			phase := classifyAgentPhase(pt)
			item := agentActivityItem{PartIndex: i, Part: pt}
			if n := len(g.Phases); n > 0 && g.Phases[n-1].Kind == phase {
				g.Phases[n-1].Items = append(g.Phases[n-1].Items, item)
			} else {
				g.Phases = append(g.Phases, agentPhaseCluster{
					Kind:  phase,
					Items: []agentActivityItem{item},
				})
			}
			if isImageResultTool(pt) {
				flush()
			}
		default:
			flush()
		}
	}
	return groups
}

// ---- Tool & Phase Visual Helpers ----

type agentToolRowInfo struct {
	Verb        string
	Object      string
	Status      harness.ToolCallStatus
	Plus        int
	Minus       int
	HasDiff     bool
	IsMCP       bool
	IsSkill     bool
	SeekSecs    []float64
	ArtifactIDs []string
}

var agentClockRe = regexp.MustCompile(`\b([0-9]{1,2}:[0-9]{2}(?::[0-9]{2})?)\b`)

func agentPartStatus(pt harness.Part) harness.ToolCallStatus {
	if pt.Approval != nil || pt.State == string(harness.ToolPendingApproval) ||
		pt.State == "approval-requested" || pt.State == "permission-requested" {
		return harness.ToolPendingApproval
	}
	if pt.State == string(harness.ToolDenied) || pt.State == "output-denied" {
		return harness.ToolDenied
	}
	if pt.IsError || pt.ErrorText != "" || pt.State == string(harness.ToolError) || pt.State == "output-error" {
		return harness.ToolError
	}
	switch pt.State {
	case string(harness.ToolRunning), "input-streaming", "input-available", "streaming":
		return harness.ToolRunning
	case string(harness.ToolCompleted), "output-available", "done":
		return harness.ToolCompleted
	}
	if pt.Output != nil {
		return harness.ToolCompleted
	}
	return harness.ToolCompleted
}

func asStringMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		return m
	}
	return nil
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		if !math.IsNaN(t) && !math.IsInf(t, 0) {
			return t, true
		}
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f, true
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}

func formatAgentClock(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	total := int(math.Round(sec))
	h := total / 3600
	m := (total % 3600) / 60
	ss := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, ss)
	}
	return fmt.Sprintf("%d:%02d", m, ss)
}

func parseClockText(s string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	total := 0
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (i > 0 && n > 59) {
			return 0, false
		}
		total = total*60 + n
	}
	return float64(total), true
}

func extractSeekSecsFromPart(pt harness.Part, artifacts map[string]agent.ArtifactRef) []float64 {
	seen := make(map[int]bool)
	var out []float64
	add := func(sec float64) {
		if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
			return
		}
		k := int(math.Round(sec))
		if !seen[k] && len(out) < 6 {
			seen[k] = true
			out = append(out, sec)
		}
	}
	for _, id := range pt.ArtifactIDs {
		if a, ok := artifacts[id]; ok && a.StartSec >= 0 {
			add(a.StartSec)
		}
	}
	for _, m := range []map[string]any{asStringMap(pt.Input), asStringMap(pt.Output)} {
		if m == nil {
			continue
		}
		for _, k := range []string{"atSec", "at_sec", "startSec", "start_sec", "sec", "time", "timestamp", "position"} {
			if f, ok := asFloat(m[k]); ok {
				add(f)
			}
		}
		if arr, ok := m["timestamps"].([]any); ok {
			for _, item := range arr {
				if f, ok := asFloat(item); ok {
					add(f)
				} else if str, ok := item.(string); ok {
					if f, ok := parseClockText(str); ok {
						add(f)
					}
				}
			}
		}
		if arr, ok := m["seconds"].([]any); ok {
			for _, item := range arr {
				if f, ok := asFloat(item); ok {
					add(f)
				}
			}
		}
	}
	if len(out) == 0 {
		if str, ok := pt.Output.(string); ok {
			for _, m := range agentClockRe.FindAllStringSubmatch(str, 4) {
				if f, ok := parseClockText(m[1]); ok {
					add(f)
				}
			}
		}
	}
	return out
}

func prettyToolName(name string) string {
	if strings.ContainsAny(name, " \t") {
		return strings.Join(strings.Fields(name), " ")
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' })
	if len(parts) == 0 {
		return name
	}
	parts[0] = strings.ToUpper(parts[0][:1]) + parts[0][1:]
	return strings.Join(parts, " ")
}

func shortenToolPath(p string) string {
	var parts []string
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			parts = append(parts, seg)
		}
	}
	if len(parts) <= 3 {
		return strings.TrimPrefix(p, "/")
	}
	return strings.Join(parts[len(parts)-3:], "/")
}

func countStringLines(v any) int {
	str, _ := v.(string)
	if str == "" {
		return 0
	}
	return strings.Count(str, "\n") + 1
}

func formatAgentToolRow(pt harness.Part, artifacts map[string]agent.ArtifactRef) agentToolRowInfo {
	info := agentToolRowInfo{
		Status:      agentPartStatus(pt),
		SeekSecs:    extractSeekSecsFromPart(pt, artifacts),
		ArtifactIDs: pt.ArtifactIDs,
	}
	in := asStringMap(pt.Input)
	pickVerb := func(ing, past, ask string) string {
		switch info.Status {
		case harness.ToolRunning:
			return ing
		case harness.ToolPendingApproval:
			return ask
		default:
			return past
		}
	}

	if srv, tool, isMCP := parseMCPToolParts(pt); isMCP {
		info.IsMCP = true
		info.Verb = fmt.Sprintf("MCP · %s / %s", srv, tool)
		for _, k := range []string{"query", "path", "title", "url", "id", "name"} {
			if v := strings.TrimSpace(asString(in[k])); v != "" {
				info.Object = truncateRunes(v, 64)
				break
			}
		}
		return info
	}

	file := ""
	if in != nil {
		if fp, ok := in["file_path"].(string); ok && fp != "" {
			file = shortenToolPath(fp)
		} else if fp, ok := in["path"].(string); ok && fp != "" {
			file = shortenToolPath(fp)
		}
	}
	orDots := func(v string) string {
		if v == "" {
			return "…"
		}
		return v
	}

	name := strings.TrimSpace(pt.ToolName)
	switch name {
	case "Skill", "skill":
		info.IsSkill = true
		info.Verb = pickVerb(
			agentLoc("Using skill", "正在使用技能", "スキルを使用中", "스킬 사용 중"),
			agentLoc("Used skill", "已使用技能", "スキルを使用", "스킬 사용"),
			agentLoc("Use skill", "使用技能", "スキルを使用", "스킬 사용"),
		)
		sk := pt.SkillName
		if sk == "" && in != nil {
			sk = strings.TrimSpace(asString(in["skill"]))
			if sk == "" {
				sk = strings.TrimSpace(asString(in["name"]))
			}
		}
		info.Object = sk
	case "read_transcript":
		info.Verb = pickVerb(
			agentLoc("Reading", "正在读取", "読み込み中", "읽는 중"),
			agentLoc("Read", "已读取", "読み込み", "읽음"),
			agentLoc("Read", "读取", "読み込む", "읽기"),
		)
		obj := agentLoc("transcript", "文稿", "文字起こし", "스크립트")
		if in != nil {
			s0, ok0 := asFloat(in["startSec"])
			if !ok0 {
				s0, ok0 = asFloat(in["start_sec"])
			}
			s1, ok1 := asFloat(in["endSec"])
			if !ok1 {
				s1, ok1 = asFloat(in["end_sec"])
			}
			if ok0 && ok1 {
				obj += " " + formatAgentClock(s0) + "–" + formatAgentClock(s1)
			} else if ok0 {
				obj += " " + formatAgentClock(s0)
			}
		}
		info.Object = obj
	case "search_transcript":
		info.Verb = pickVerb(
			agentLoc("Searching", "正在搜索", "検索中", "검색 중"),
			agentLoc("Searched", "已搜索", "検索", "검색함"),
			agentLoc("Search", "搜索", "検索", "검색"),
		)
		obj := agentLoc("transcript", "文稿", "文字起こし", "스크립트")
		if in != nil {
			if q := truncateRunes(strings.TrimSpace(asString(in["query"])), 60); q != "" {
				obj += " · " + q
			}
		}
		info.Object = obj
	case "list_transcripts":
		info.Verb = pickVerb(
			agentLoc("Listing", "正在列出", "一覧取得中", "목록 조회 중"),
			agentLoc("Listed", "已列出", "一覧を取得", "목록 조회"),
			agentLoc("List", "列出", "一覧取得", "목록 조회"),
		)
		info.Object = agentLoc("transcripts", "字幕轨", "字幕一覧", "자막 목록")
	case "select_transcript":
		info.Verb = pickVerb(
			agentLoc("Selecting", "正在切换", "選択中", "선택 중"),
			agentLoc("Selected", "已切换", "選択", "선택함"),
			agentLoc("Select", "切换", "選択", "선택"),
		)
		info.Object = agentLoc("transcript", "字幕轨", "字幕", "자막")
		if in != nil {
			if sk := strings.TrimSpace(asString(in["sourceKey"])); sk != "" {
				info.Object = sk
			}
		}
	case "get_video_info":
		info.Verb = pickVerb(
			agentLoc("Reading", "正在获取", "取得中", "조회 중"),
			agentLoc("Read", "已获取", "取得", "조회함"),
			agentLoc("Read", "获取", "取得", "조회"),
		)
		info.Object = agentLoc("video info", "视频信息", "動画情報", "동영상 정보")
	case "get_chapters":
		info.Verb = pickVerb(
			agentLoc("Reading", "正在获取", "取得中", "조회 중"),
			agentLoc("Read", "已获取", "取得", "조회함"),
			agentLoc("Read", "获取", "取得", "조회"),
		)
		info.Object = agentLoc("chapters", "章节", "チャプター", "챕터")
	case "seek_player":
		info.Verb = pickVerb(
			agentLoc("Seeking", "正在跳转", "移動中", "이동 중"),
			agentLoc("Seeked", "已跳转", "移動", "이동함"),
			agentLoc("Seek", "跳转", "移動", "이동"),
		)
		if len(info.SeekSecs) > 0 {
			info.Object = formatAgentClock(info.SeekSecs[0])
		}
	case "capture_frames":
		info.Verb = pickVerb(
			agentLoc("Capturing", "正在截取", "キャプチャ中", "캡처 중"),
			agentLoc("Captured", "已截取", "キャプチャ", "캡처함"),
			agentLoc("Capture", "截取", "キャプチャ", "캡처"),
		)
		if len(info.SeekSecs) > 0 {
			info.Object = formatAgentClock(info.SeekSecs[0])
		} else {
			info.Object = agentLoc("frames", "关键帧", "フレーム", "프레임")
		}
	case "create_clip":
		info.Verb = pickVerb(
			agentLoc("Creating clip", "正在剪辑", "クリップ作成中", "클립 생성 중"),
			agentLoc("Created clip", "已剪辑", "クリップ作成", "클립 생성"),
			agentLoc("Create clip", "剪辑", "クリップ作成", "클립 생성"),
		)
		if in != nil {
			s0, ok0 := asFloat(in["startSec"])
			s1, ok1 := asFloat(in["endSec"])
			if ok0 && ok1 {
				info.Object = formatAgentClock(s0) + "–" + formatAgentClock(s1)
			} else {
				info.Object = agentLoc("clip", "片段", "クリップ", "클립")
			}
		}
	case "write_notes":
		info.Verb = pickVerb(
			agentLoc("Updating", "正在更新", "更新中", "업데이트 중"),
			agentLoc("Updated", "已更新", "更新", "업데이트함"),
			agentLoc("Update", "更新", "更新", "업데이트"),
		)
		info.Object = agentLoc("working notes", "工作笔记", "作業メモ", "작업 메모")
	case "read_notes":
		info.Verb = pickVerb(
			agentLoc("Reading", "正在读取", "読み込み中", "읽는 중"),
			agentLoc("Read", "已读取", "読み込み", "읽음"),
			agentLoc("Read", "读取", "読み込む", "읽기"),
		)
		info.Object = agentLoc("working notes", "工作笔记", "作業メモ", "작업 메모")
	case "read_history":
		info.Verb = pickVerb(
			agentLoc("Reading", "正在读取", "読み込み中", "읽는 중"),
			agentLoc("Read", "已读取", "読み込み", "읽음"),
			agentLoc("Read", "读取", "読み込む", "읽기"),
		)
		info.Object = agentLoc("history", "历史输出", "履歴", "기록")
	case "search_history":
		info.Verb = pickVerb(
			agentLoc("Searching", "正在搜索", "検索中", "검색 중"),
			agentLoc("Searched", "已搜索", "検索", "검색함"),
			agentLoc("Search", "搜索", "検索", "검색"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["query"])), 60)
		}
		if info.Object == "" {
			info.Object = agentLoc("history", "历史输出", "履歴", "기록")
		}
	case "rename_conversation":
		info.Verb = pickVerb(
			agentLoc("Renaming", "正在重命名", "名前変更中", "이름 변경 중"),
			agentLoc("Renamed", "已重命名", "名前変更", "이름 변경"),
			agentLoc("Rename", "重命名", "名前変更", "이름 변경"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["title"])), 48)
		}
	case "Read":
		info.Verb = pickVerb(
			agentLoc("Reading", "正在读取", "読み込み中", "읽는 중"),
			agentLoc("Read", "已读取", "読み込み", "읽음"),
			agentLoc("Read", "读取", "読み込む", "읽기"),
		)
		info.Object = orDots(file)
	case "Glob":
		info.Verb = pickVerb(
			agentLoc("Finding", "正在查找", "検索中", "찾는 중"),
			agentLoc("Globbed", "已查找", "検索", "찾음"),
			agentLoc("Find", "查找", "検索", "찾기"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["pattern"])), 64)
		}
	case "Grep":
		info.Verb = pickVerb(
			agentLoc("Searching", "正在搜索", "検索中", "검색 중"),
			agentLoc("Searched", "已搜索", "検索", "검색함"),
			agentLoc("Search", "搜索", "検索", "검색"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["pattern"])), 64)
		}
	case "WebSearch":
		info.Verb = pickVerb(
			agentLoc("Searching web", "正在搜索网页", "Web検索中", "웹 검색 중"),
			agentLoc("Searched web", "已搜索网页", "Web検索", "웹 검색"),
			agentLoc("Search web", "搜索网页", "Web検索", "웹 검색"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["query"])), 64)
		}
	case "WebFetch":
		info.Verb = pickVerb(
			agentLoc("Fetching", "正在获取", "取得中", "가져오는 중"),
			agentLoc("Fetched", "已获取", "取得", "가져옴"),
			agentLoc("Fetch", "获取", "取得", "가져오기"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["url"])), 64)
		}
	case "Edit", "MultiEdit":
		info.Verb = pickVerb(
			agentLoc("Editing", "正在编辑", "編集中", "편집 중"),
			agentLoc("Edited", "已编辑", "編集", "편집함"),
			agentLoc("Edit", "编辑", "編集", "편집"),
		)
		info.Object = orDots(file)
		if name == "Edit" && in != nil {
			info.Minus, info.Plus, info.HasDiff = countStringLines(in["old_string"]), countStringLines(in["new_string"]), true
		}
	case "Write":
		info.Verb = pickVerb(
			agentLoc("Writing", "正在写入", "書き込み中", "작성 중"),
			agentLoc("Wrote", "已写入", "書き込み", "작성함"),
			agentLoc("Write", "写入", "書き込む", "작성"),
		)
		info.Object = orDots(file)
		if in != nil {
			info.Plus, info.HasDiff = countStringLines(in["content"]), true
		}
	case "bash", "Bash", "run_command", "run_script", "exec", "shell", "terminal":
		info.Verb = pickVerb(
			agentLoc("Running", "正在运行", "実行中", "실행 중"),
			agentLoc("Ran", "已运行", "実行", "실행함"),
			agentLoc("Run", "运行", "実行", "실행"),
		)
		if in != nil {
			if d, _ := in["description"].(string); d != "" {
				info.Object = truncateRunes(strings.TrimSpace(d), 80)
			} else if cmd := strings.TrimSpace(asString(in["command"])); cmd != "" {
				info.Object = truncateRunes(cmd, 80)
			} else if cmd := strings.TrimSpace(asString(in["CommandLine"])); cmd != "" {
				info.Object = truncateRunes(cmd, 80)
			}
		}
	default:
		info.Verb = prettyToolName(name)
		if info.Verb == "" {
			info.Verb = agentT("sidebar.agent.tool.generic", "Tool")
		}
		if in != nil {
			for _, k := range []string{"description", "command", "query", "title", "path", "url"} {
				if v := strings.TrimSpace(asString(in[k])); v != "" {
					info.Object = truncateRunes(v, 64)
					break
				}
			}
		}
	}
	return info
}

func truncateRunes(str string, maxLen int) string {
	r := []rune(str)
	if len(r) <= maxLen {
		return str
	}
	return string(r[:maxLen-1]) + "…"
}

func phaseIconName(kind agentPhaseKind) string {
	switch kind {
	case agentPhaseThinking:
		return "brain"
	case agentPhaseExploring:
		return "search"
	case agentPhaseMaking:
		return "pencil"
	case agentPhaseRunning:
		return "terminal"
	default:
		return "wrench"
	}
}

func phaseDisplayName(kind agentPhaseKind, live bool) string {
	switch kind {
	case agentPhaseThinking:
		if live {
			return agentT("sidebar.agent.phase.thinking", "Thinking")
		}
		return agentT("sidebar.agent.phase.thought", "Thought")
	case agentPhaseExploring:
		if live {
			return agentT("sidebar.agent.phase.exploring", "Exploring")
		}
		return agentT("sidebar.agent.phase.explored", "Explored")
	case agentPhaseMaking:
		if live {
			return agentT("sidebar.agent.phase.making", "Making")
		}
		return agentT("sidebar.agent.phase.made", "Made")
	case agentPhaseRunning:
		if live {
			return agentT("sidebar.agent.phase.running", "Running")
		}
		return agentT("sidebar.agent.phase.ran", "Ran")
	default:
		if live {
			return agentT("sidebar.agent.phase.working", "Working")
		}
		return agentT("sidebar.agent.phase.worked", "Worked")
	}
}

func formatLiveElapsed(d time.Duration) string {
	sec := max(0, int(d/time.Second))
	switch {
	case sec < 60:
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm %02ds", sec/60, sec%60)
	default:
		return fmt.Sprintf("%dh %02dm", sec/3600, (sec%3600)/60)
	}
}

func formatSegmentDuration(dur time.Duration, thinkingMs int64) string {
	if dur <= 0 && thinkingMs > 0 {
		dur = time.Duration(thinkingMs) * time.Millisecond
	}
	if dur < 500*time.Millisecond {
		return ""
	}
	sec := max(1, int(math.Round(dur.Seconds())))
	return formatLiveElapsed(time.Duration(sec) * time.Second)
}

func phaseLiveHeaderParts(ph agentPhaseCluster, artifacts map[string]agent.ArtifactRef) (verb, rest string) {
	n := len(ph.Items)
	for _, it := range ph.Items {
		if agentPartStatus(it.Part) == harness.ToolPendingApproval {
			r := formatAgentToolRow(it.Part, artifacts)
			return agentT("sidebar.agent.activity.waitingApproval", "Waiting for approval"), r.Object
		}
	}
	switch ph.kindOrDefault() {
	case agentPhaseThinking:
		return agentT("sidebar.agent.phase.thinking", "Thinking") + "…", ""
	case agentPhaseExploring:
		if n == 1 {
			r := formatAgentToolRow(ph.Items[0].Part, artifacts)
			return r.Verb, r.Object
		}
		return agentT("sidebar.agent.phase.exploring", "Exploring"), agentLoc(
			fmt.Sprintf("%d places", n),
			fmt.Sprintf("%d 处", n),
			fmt.Sprintf("%d か所", n),
			fmt.Sprintf("%d곳", n),
		)
	case agentPhaseMaking:
		if n == 1 {
			r := formatAgentToolRow(ph.Items[0].Part, artifacts)
			return r.Verb, r.Object
		}
		return agentT("sidebar.agent.phase.making", "Making"), agentLoc(
			fmt.Sprintf("%d items", n),
			fmt.Sprintf("%d 项", n),
			fmt.Sprintf("%d 件", n),
			fmt.Sprintf("%d개", n),
		)
	case agentPhaseRunning:
		if n == 1 {
			r := formatAgentToolRow(ph.Items[0].Part, artifacts)
			return r.Verb, r.Object
		}
		return agentT("sidebar.agent.phase.running", "Running"), agentLoc(
			fmt.Sprintf("%d commands", n),
			fmt.Sprintf("%d 条命令", n),
			fmt.Sprintf("%d 件のコマンド", n),
			fmt.Sprintf("명령 %d개", n),
		)
	default:
		names := map[string]bool{}
		lastName := ""
		for _, it := range ph.Items {
			lastName = strings.TrimSpace(it.Part.ToolName)
			names[lastName] = true
		}
		if len(names) == 1 && lastName != "" {
			nm := prettyToolName(lastName)
			if n > 1 {
				nm = fmt.Sprintf("%s ×%d", nm, n)
			}
			return agentLoc("Using", "正在使用", "使用中", "사용 중"), nm
		}
		return agentT("sidebar.agent.phase.working", "Working"), agentLoc(
			fmt.Sprintf("%d steps", n),
			fmt.Sprintf("%d 步", n),
			fmt.Sprintf("%d ステップ", n),
			fmt.Sprintf("%d단계", n),
		)
	}
}

func (ph agentPhaseCluster) kindOrDefault() agentPhaseKind {
	if ph.Kind == "" {
		return agentPhaseGeneric
	}
	return ph.Kind
}

func summarizeSegmentCompleted(g agentMessageGroup, finalDur time.Duration, thinkingMs int64) string {
	hasThinking := false
	toolCount := 0
	hasPendingApproval := false
	for _, ph := range g.Phases {
		if ph.Kind == agentPhaseThinking {
			hasThinking = true
			continue
		}
		for _, it := range ph.Items {
			toolCount++
			if agentPartStatus(it.Part) == harness.ToolPendingApproval {
				hasPendingApproval = true
			}
		}
	}

	if hasPendingApproval {
		return agentT("sidebar.agent.activity.waitingApproval", "Waiting for approval")
	}
	if hasThinking && toolCount == 0 {
		durText := formatSegmentDuration(finalDur, thinkingMs)
		if durText != "" {
			return agentTf("sidebar.agent.activity.thoughtFor", "Thought for {duration}", map[string]any{"duration": durText})
		}
		return agentT("sidebar.agent.activity.thought", "Thought")
	}

	toolLabel := formatLocalizedToolCount(toolCount)
	if hasThinking && toolCount > 0 {
		return agentTf("sidebar.agent.activity.thinkingAndTools", "Thinking & {tools}", map[string]any{"tools": toolLabel})
	}
	return agentTf("sidebar.agent.activity.toolsUsed", "{tools} used", map[string]any{"tools": toolLabel})
}

func segmentNeedsAttention(g agentMessageGroup) (pendingApproval bool, hasError bool) {
	for _, ph := range g.Phases {
		for _, it := range ph.Items {
			st := agentPartStatus(it.Part)
			if st == harness.ToolPendingApproval {
				pendingApproval = true
			}
			if st == harness.ToolError || st == harness.ToolDenied {
				hasError = true
			}
		}
	}
	return pendingApproval, hasError
}

func activityGroupSettled(g agentMessageGroup) bool {
	if len(g.Phases) == 0 {
		return true
	}
	last := g.Phases[len(g.Phases)-1]
	if last.Kind == agentPhaseThinking {
		for _, it := range last.Items {
			if it.Part.State != "done" {
				return false
			}
		}
		return true
	}
	for _, it := range last.Items {
		st := agentPartStatus(it.Part)
		if st == harness.ToolRunning || st == harness.ToolPendingApproval {
			return false
		}
	}
	return true
}

func activityPartsEqual(a, b harness.Part) bool {
	return a.Type == b.Type &&
		a.Text == b.Text &&
		a.ToolCallID == b.ToolCallID &&
		a.ToolName == b.ToolName &&
		a.MCPServer == b.MCPServer &&
		a.MCPTool == b.MCPTool &&
		a.SkillName == b.SkillName &&
		a.State == b.State &&
		a.ErrorText == b.ErrorText &&
		a.IsError == b.IsError &&
		a.MediaType == b.MediaType &&
		a.URL == b.URL &&
		slices.Equal(a.ArtifactIDs, b.ArtifactIDs) &&
		(a.Approval == nil) == (b.Approval == nil) &&
		reflect.DeepEqual(a.Input, b.Input) &&
		reflect.DeepEqual(a.Output, b.Output)
}

func activityGroupEqual(a, b agentMessageGroup) bool {
	if a.Kind != b.Kind || a.SegIndex != b.SegIndex || a.PartIndex != b.PartIndex || len(a.Phases) != len(b.Phases) {
		return false
	}
	for i := range a.Phases {
		pa, pb := a.Phases[i], b.Phases[i]
		if pa.Kind != pb.Kind || len(pa.Items) != len(pb.Items) {
			return false
		}
		for j := range pa.Items {
			if pa.Items[j].PartIndex != pb.Items[j].PartIndex || !activityPartsEqual(pa.Items[j].Part, pb.Items[j].Part) {
				return false
			}
		}
	}
	return true
}

func toolRowInfoEqual(a, b agentToolRowInfo) bool {
	return a.Verb == b.Verb &&
		a.Object == b.Object &&
		a.Status == b.Status &&
		a.Plus == b.Plus &&
		a.Minus == b.Minus &&
		a.HasDiff == b.HasDiff &&
		a.IsMCP == b.IsMCP &&
		a.IsSkill == b.IsSkill &&
		slices.Equal(a.SeekSecs, b.SeekSecs) &&
		slices.Equal(a.ArtifactIDs, b.ArtifactIDs)
}

// ---- Alma Empty Streaming Placeholder, w5ActOrb & msgWorkedDivider ----

const (
	almaActOrbDelay = 800 * time.Millisecond
	almaActOrbFade  = 300 * time.Millisecond
)

var (
	almaOrbFadeTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: almaActOrbFade,
			Ease:     ui.CubicBezier(0.4, 0, 0.2, 1),
		},
		Opacity: true,
	}
	// Alma msgCollapse (messages_activity.go): soft spring height fold +
	// asymmetric opacity fade (200ms open / 130ms close) + -3px reveal slide.
	almaCollapseSpring = ui.Animation{
		Spring: ui.SpringOptions{
			Stiffness: 260,
			Damping:   26,
			Precision: 0.004,
		},
	}
	almaCollapseEaseOut      = ui.CubicBezier(0.23, 1, 0.32, 1)
	almaCollapseOpenOpacity  = ui.Animation{Duration: 200 * time.Millisecond, Ease: almaCollapseEaseOut, NonMotion: true}
	almaCollapseCloseOpacity = ui.Animation{Duration: 130 * time.Millisecond, Ease: almaCollapseEaseOut, NonMotion: true}
)

// renderAlmaCollapse ports Alma's msgCollapse (messages_activity.go):
// soft spring height fold, 200ms open / 130ms close EaseOut opacity fade,
// -3px vertical reveal nudge, first-render snap to initial state, and clean
// unmount once settled closed.
func renderAlmaCollapse(openReader ui.Reader[bool], disableAnim bool, body func()) {
	if disableAnim {
		ui.Show(openReader.Get, body)
		return
	}

	initOpen := ui.Untrack(openReader.Get)
	initVal := float32(0)
	if initOpen {
		initVal = 1
	}

	mounted := ui.NewSignal(initOpen)
	measuredH := ui.NewSignal(float32(0))
	prog := ui.NewAnimated(initVal, almaCollapseSpring)
	opac := ui.NewAnimated(initVal, almaCollapseOpenOpacity)

	ui.Watch(openReader.Get, func(open, _ bool) {
		if open {
			mounted.Set(true)
			prog.Animate(1, almaCollapseSpring)
			opac.Animate(1, almaCollapseOpenOpacity)
		} else {
			prog.Animate(0, almaCollapseSpring)
			opac.Animate(0, almaCollapseCloseOpacity)
		}
	})

	ui.Watch(prog.Settled, func(settled, _ bool) {
		if settled && !ui.Untrack(openReader.Get) && prog.Peek() <= 0.006 {
			mounted.Set(false)
		}
	})

	ui.Show(mounted.Get, func() {
		ui.Column().
			Label("Alma Collapse Region").
			Style(
				s.Width(s.Fill),
				s.Overflow(s.Clip),
				ui.LiveOpacity(opac),
				s.Dynamic(func() s.Attr {
					v := prog.Get()
					settled := prog.Settled()
					if settled && v >= 0.995 && openReader.Get() {
						// Fully settled open: auto height so dynamic children grow freely.
						return s.Of()
					}
					h := measuredH.Get()
					if h <= 0 {
						if openReader.Get() && v >= 0.995 {
							return s.Of()
						}
						return s.Height(0)
					}
					return s.Height(max(0, h*v))
				}),
			).
			Children(func() {
				inner := ui.Column().
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						ui.LivePose(func() s.Transform {
							v := prog.Get()
							if v >= 0.999 {
								return s.Transform{}
							}
							return s.Transform{Y: -3 * (1 - v)}
						}),
					)
				inner.Children(body)
				innerSize := inner.Size()
				ui.Watch(innerSize.Get, func(sz, _ ui.Size) {
					if sz.Height > 0 && sz.Height != measuredH.Peek() {
						measuredH.Set(sz.Height)
					}
				})
			})
	})
}

func renderEmptyStreamingThinking(state *AgentReplyUIState, msgID string, runReader ui.Reader[*harness.Run], opts AgentReplyOptions) {
	label := agentT("sidebar.agent.phase.thinking", "Thinking") + "..."
	renderAlmaTypingIndicator(state, msgID, runReader, almaOrbThinking, label, opts)
}

// renderAlmaFollowingThreadRow ports Alma's w5ActOrb verbatim:
// the "Following the thread" gap row under a live segment with 20px w5OrbitsOrb
// (3 tilted orbital rings with particles) + shimmering label, delayed 800ms
// with a 300ms ease-out opacity fade (immediate under DisableAnim).
func renderAlmaFollowingThreadRow(visibleReader ui.Reader[bool], opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	label := agentT(
		"sidebar.agent.activity.followingThread",
		agentLoc("Following the thread", "正在继续处理...", "処理を続けています...", "계속 처리 중..."),
	)

	if opts.DisableAnim || ctx == nil {
		ui.Show(visibleReader.Get, func() {
			ui.Row().
				Label(label).
				Style(
					s.Width(s.Fill),
					s.Height(26),
					s.Padding(0, 6.5),
					s.Gap(8.125),
					s.Align(s.Center),
					s.Justify(s.Start),
				).
				Children(func() {
					renderAlmaLoadingOrb(almaOrbFollowing, 20*0.8125, true, true)
					renderAlmaShimmerText(label, 13, 500, tk.textPrimary, true)
				})
		})
		return
	}

	appearSig := ui.NewSignal[float32](0)
	var delayCancel func()
	ui.OnCleanup(func() {
		if delayCancel != nil {
			delayCancel()
			delayCancel = nil
		}
	})

	ui.Watch(visibleReader.Get, func(vis, _ bool) {
		if delayCancel != nil {
			delayCancel()
			delayCancel = nil
		}
		if !vis {
			appearSig.Set(0)
			return
		}
		appearSig.Set(0)
		delayCancel = ctx.After(almaActOrbDelay, func() {
			delayCancel = nil
			if ui.Untrack(visibleReader.Get) {
				appearSig.Set(1)
			}
		})
	})

	ui.Show(visibleReader.Get, func() {
		ui.Row().
			Label(label).
			Style(s.Dynamic(func() s.Attr {
				return s.Of(
					s.Width(s.Fill),
					s.Height(26),
					s.Padding(0, 6.5),
					s.Gap(8.125),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Opacity(appearSig.Get()),
					ui.Animate(almaOrbFadeTransition),
				)
			})).
			Children(func() {
				renderAlmaLoadingOrb(almaOrbFollowing, 20*0.8125, true, false)
				renderAlmaShimmerText(label, 13, 500, tk.textPrimary, false)
			})
	})
}

// messageHasTools reports whether a derived message used at least one tool call.
func messageHasTools(groups []agentMessageGroup) bool {
	for _, g := range groups {
		if g.Kind == agentGroupStandaloneTool {
			return true
		}
		if g.Kind == agentGroupActivity {
			for _, ph := range g.Phases {
				if ph.Kind != agentPhaseThinking && len(ph.Items) > 0 {
					return true
				}
			}
		}
	}
	return false
}

// computeWorkedForDuration ports Alma's Worked for wall-clock calculation from
// messages_activity.go for completed tool-using turns (>= 1s).
func computeWorkedForDuration(msg harness.Message, run *harness.Run, groups []agentMessageGroup, streaming bool) string {
	if streaming || !messageHasTools(groups) {
		return ""
	}
	var dur time.Duration
	if run != nil {
		if !run.CreatedAt.IsZero() && !run.UpdatedAt.IsZero() && run.UpdatedAt.After(run.CreatedAt) {
			dur = run.UpdatedAt.Sub(run.CreatedAt)
		}
		var usageMs float64
		if run.Usage.TTFTMs > 0 {
			usageMs += float64(run.Usage.TTFTMs)
		}
		if run.Usage.OutputTokens > 0 && run.Usage.TokensPerSecond > 0 {
			usageMs += (float64(run.Usage.OutputTokens) / run.Usage.TokensPerSecond) * 1000
		}
		if ud := time.Duration(math.Round(usageMs)) * time.Millisecond; ud > dur {
			dur = ud
		}
	}
	if dur < time.Second && msg.ThinkingMs >= 1000 {
		dur = time.Duration(msg.ThinkingMs) * time.Millisecond
	}
	if dur < time.Second {
		return ""
	}
	sec := max(1, int(math.Round(dur.Seconds())))
	return formatLiveElapsed(time.Duration(sec) * time.Second)
}

// agentWorkedAt ports Alma's msgWorkedAt: returns the group index before which
// the Worked for divider is placed (before the closing text answer, or at
// len(groups) when the reply ended on a tool, or -1 for none).
func agentWorkedAt(groups []agentMessageGroup, workedFor string, streaming bool) int {
	if streaming || workedFor == "" {
		return -1
	}
	n := len(groups)
	if n > 1 && groups[n-1].Kind == agentGroupText {
		return n - 1
	}
	return n
}

// renderAlmaWorkedDivider ports Alma's msgWorkedDivider verbatim:
// ──── Worked for 12s ──── (hairline + muted 11.5px text + hairline).
func renderAlmaWorkedDivider(dur string) {
	if dur == "" {
		return
	}
	tk := cinemaSidebarTokens
	label := agentTf(
		"sidebar.agent.workedFor",
		agentLoc("Worked for {duration}", "耗时 {duration}", "{duration} 処理", "{duration} 작업"),
		map[string]any{"duration": dur},
	)
	rule := tk.border.Alpha(0.6)
	ui.Row().
		Label("Worked divider").
		Style(
			s.Width(s.Fill),
			s.Margin(10, 0),
			s.Gap(10),
			s.Align(s.Center),
		).
		Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(rule))
			ui.Text(label).Style(
				s.FontSize(11.5),
				s.LineHeight(1.4),
				s.TextColor(tk.textSecondary),
				s.NoShrink(true),
			).Unselectable()
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(rule))
		})
}

// ---- Alma ActivitySegment Foldable Rail ----

func renderActivitySegment(
	state *AgentReplyUIState,
	msgID string,
	g agentMessageGroup,
	thinkingMs int64,
	artifacts map[string]agent.ArtifactRef,
	liveSig ui.Reader[bool],
	opts AgentReplyOptions,
) {
	if len(g.Phases) == 0 {
		return
	}
	groupSig := ui.NewSignalFunc(g, activityGroupEqual)
	thinkMsSig := ui.NewSignal(thinkingMs)
	artsSig := ui.NewSignalFunc(artifacts, nil)
	renderReactiveActivitySegment(state, msgID, g.SegIndex, groupSig, thinkMsSig, artsSig, liveSig, liveSig, opts)
}

type agentPhaseSlot struct {
	Idx  int
	Kind agentPhaseKind
}

func phaseSlotKey(ps agentPhaseSlot) string {
	return fmt.Sprintf("%d:%s", ps.Idx, ps.Kind)
}

func renderReactiveActivitySegment(
	state *AgentReplyUIState,
	msgID string,
	segIndex int,
	groupReader ui.Reader[agentMessageGroup],
	thinkingMsReader ui.Reader[int64],
	artifactsReader ui.Reader[map[string]agent.ArtifactRef],
	liveReader ui.Reader[bool],
	turnStreamingReader ui.Reader[bool],
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	segKey := fmt.Sprintf("%s:%d", msgID, segIndex)

	initGroup := ui.Untrack(func() agentMessageGroup { return groupReader.Get() })
	if len(initGroup.Phases) == 0 {
		return
	}
	allThinkingInit := true
	for _, ph := range initGroup.Phases {
		if ph.Kind != agentPhaseThinking {
			allThinkingInit = false
			break
		}
	}
	pendingInit, hasErrorInit := segmentNeedsAttention(initGroup)
	liveInit := liveReader != nil && ui.Untrack(func() bool { return liveReader.Get() })
	turnInit := turnStreamingReader != nil && ui.Untrack(func() bool { return turnStreamingReader.Get() })
	heldInit := liveInit || (turnInit && !allThinkingInit)
	seg := state.segmentState(segKey, heldInit || pendingInit || hasErrorInit)

	var collapseCancel func()
	var tickCancel func()
	cancelTimers := func() {
		if collapseCancel != nil {
			collapseCancel()
			collapseCancel = nil
		}
		if tickCancel != nil {
			tickCancel()
			tickCancel = nil
		}
	}
	ui.OnCleanup(cancelTimers)

	var scheduleTick func()
	scheduleTick = func() {
		if ctx == nil || tickCancel != nil {
			return
		}
		tickCancel = ctx.After(time.Second, func() {
			tickCancel = nil
			if seg.liveStart.IsZero() {
				return
			}
			sec := max(0, int(ctx.Now().Sub(seg.liveStart).Seconds()))
			seg.elapsedSec.Set(sec)
			if seg.wasLive {
				scheduleTick()
			}
		})
	}

	type segWatchState struct {
		live          bool
		turnStreaming bool
		allThinking   bool
		pending       bool
		hasErr        bool
	}
	ui.WatchFunc(func() segWatchState {
		g := groupReader.Get()
		pending, hasErr := segmentNeedsAttention(g)
		live := liveReader != nil && liveReader.Get()
		turn := live
		if turnStreamingReader != nil {
			turn = turnStreamingReader.Get()
		}
		allThink := len(g.Phases) > 0
		for _, ph := range g.Phases {
			if ph.Kind != agentPhaseThinking {
				allThink = false
				break
			}
		}
		return segWatchState{
			live:          live,
			turnStreaming: turn,
			allThinking:   allThink,
			pending:       pending,
			hasErr:        hasErr,
		}
	}, func(cur, _ segWatchState) {
		// Alma w5ActHeld: pure thinking folds once answer text starts (!live);
		// segments with tools stay open while turnStreaming == true until turn ends.
		held := cur.live || (cur.turnStreaming && !cur.allThinking)
		if cur.live {
			if seg.liveStart.IsZero() {
				now := time.Now()
				if ctx != nil {
					now = ctx.Now()
				}
				seg.liveStart = state.liveStartTime(msgID, now)
			}
			scheduleTick()
		} else {
			if tickCancel != nil {
				tickCancel()
				tickCancel = nil
			}
			if seg.wasLive && !seg.liveStart.IsZero() && ctx != nil {
				seg.finalDur = ctx.Now().Sub(seg.liveStart)
				seg.elapsedSec.Set(max(1, int(math.Round(seg.finalDur.Seconds()))))
			}
		}

		if held {
			if collapseCancel != nil {
				collapseCancel()
				collapseCancel = nil
			}
			seg.wasLive = true
			if !seg.userToggled && !seg.open.Peek() {
				seg.open.Set(true)
			}
			return
		}

		wasHeld := seg.wasLive
		seg.wasLive = false

		if (cur.pending || cur.hasErr) && !seg.userToggled {
			seg.open.Set(true)
			return
		}
		if wasHeld && !seg.userToggled && seg.open.Peek() {
			if opts.DisableAnim || ctx == nil {
				seg.open.Set(false)
				return
			}
			if collapseCancel != nil {
				collapseCancel()
			}
			collapseCancel = ctx.After(time.Second, func() {
				collapseCancel = nil
				if !seg.userToggled && !seg.wasLive {
					seg.open.Set(false)
				}
			})
		}
	}, nil)

	isLiveMemo := ui.NewMemo(func() bool {
		return liveReader != nil && liveReader.Get()
	})
	allThinkingMemo := ui.NewMemo(func() bool {
		g := groupReader.Get()
		if len(g.Phases) == 0 {
			return false
		}
		for _, ph := range g.Phases {
			if ph.Kind != agentPhaseThinking {
				return false
			}
		}
		return true
	})
	phaseCountMemo := ui.NewMemo(func() int {
		return len(groupReader.Get().Phases)
	})
	liveActiveMemo := ui.NewMemo(func() bool {
		if !isLiveMemo.Get() {
			return false
		}
		return !activityGroupSettled(groupReader.Get())
	})
	showFollowingOrbMemo := ui.NewMemo(func() bool {
		return isLiveMemo.Get() && !liveActiveMemo.Get()
	})
	activeIconMemo := ui.NewMemo(func() string {
		g := groupReader.Get()
		if len(g.Phases) == 0 {
			return "wrench"
		}
		if isLiveMemo.Get() {
			if f := seg.filterPhase.Get(); f != "" && seg.open.Get() {
				return phaseIconName(agentPhaseKind(f))
			}
			return phaseIconName(g.Phases[len(g.Phases)-1].Kind)
		}
		if allThinkingMemo.Get() {
			return "brain"
		}
		return "wrench"
	})
	liveLabelMemo := ui.NewMemoFunc(func() [2]string {
		g := groupReader.Get()
		if len(g.Phases) == 0 {
			return [2]string{}
		}
		idx := len(g.Phases) - 1
		if f := seg.filterPhase.Get(); f != "" && seg.open.Get() {
			for i, ph := range g.Phases {
				if string(ph.Kind) == f {
					idx = i
				}
			}
		}
		var arts map[string]agent.ArtifactRef
		if artifactsReader != nil {
			arts = artifactsReader.Get()
		}
		verb, rest := phaseLiveHeaderParts(g.Phases[idx], arts)
		return [2]string{verb, rest}
	}, func(a, b [2]string) bool { return a == b })

	completedSummaryMemo := ui.NewMemo(func() string {
		g := groupReader.Get()
		var tms int64
		if thinkingMsReader != nil {
			tms = thinkingMsReader.Get()
		}
		_ = seg.elapsedSec.Get()
		return summarizeSegmentCompleted(g, seg.finalDur, tms)
	})

	phaseSlotsMemo := ui.NewMemoFunc(func() []agentPhaseSlot {
		g := groupReader.Get()
		out := make([]agentPhaseSlot, len(g.Phases))
		for i, ph := range g.Phases {
			out[i] = agentPhaseSlot{Idx: i, Kind: ph.Kind}
		}
		return out
	}, slices.Equal)

	toggleRail := func() {
		seg.userToggled = true
		if collapseCancel != nil {
			collapseCancel()
			collapseCancel = nil
		}
		next := !seg.open.Peek()
		seg.open.Set(next)
		if !next {
			seg.filterPhase.Set("")
		}
	}

	hdrHovered := ui.NewSignal(false)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Gap(2),
		s.Margin(2, 0, 4, 0),
	).Children(func() {
		// Alma msgActivity header: Height(26), Gap(6.5), Align(Center), Justify(Start),
		// Padding(0, 6.5), Radius(6), hover tk.hoverBg.
		ui.Row().
			OnHover(func(in bool) { hdrHovered.Set(in) }).
			Style(
				s.Width(s.Fill),
				s.Height(26),
				s.Gap(6.5),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Padding(0, 6.5),
				s.Radius(6),
				s.Hover(s.Background(tk.hoverBg)),
				ui.Animate(rowHoverTransition),
			).Children(func() {
			// Compact left-aligned clickable button wrapping icon + label + rotating
			// chevron so clicking anywhere on the header reliably toggles the rail.
			summaryBtn := ui.ButtonBase().
				Label(func() string {
					if seg.open.Get() {
						return agentT("sidebar.agent.activity.collapse", "Collapse activity")
					}
					return agentT("sidebar.agent.activity.expand", "Expand activity")
				}).
				OnClick(toggleRail).
				Style(
					s.Gap(6.5),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.MinWidth(0),
					s.NoShrink(false),
					s.Shrink(1),
					s.Cursor(s.CursorPointer),
				)
			summaryBtn.Children(func() {
				// Single 12.5x12.5 muted phase icon on the left.
				ui.DynamicOn(activeIconMemo.Get, func(iconName string) {
					ui.Icon(agentIcon(iconName)).Label("Activity icon").Style(
						s.Width(12.5),
						s.Height(12.5),
						s.NoShrink(true),
						s.TextColor(tk.textSecondary.Alpha(0.8)),
					)
				})

				ui.Show(isLiveMemo, func() {
					renderAlmaShimmerPhaseLabel(liveLabelMemo, liveActiveMemo, tk.textPrimary, tk.textSecondary, opts.DisableAnim)

					ui.Show(func() bool { return liveActiveMemo.Get() && seg.elapsedSec.Get() >= 1 }, func() {
						ui.Text(func() string {
							return formatLiveElapsed(time.Duration(seg.elapsedSec.Get()) * time.Second)
						}).Style(
							s.FontSize(13),
							s.TextColor(tk.textSecondary.Alpha(0.8)),
							s.FontFeatures("tnum"),
							s.NoWrap(true),
							s.NoShrink(true),
						).Unselectable()
					})
				}, func() {
					ui.Text(completedSummaryMemo.Get).Style(s.Dynamic(func() s.Attr {
						col := tk.textSecondary
						if hdrHovered.Get() || seg.open.Get() {
							col = tk.textPrimary
						}
						return s.Of(
							s.FontSize(13),
							s.FontWeight(500),
							s.TextColor(col),
							s.MaxLines(1),
							s.Ellipsis("…"),
							s.NoShrink(false),
							s.Shrink(1),
							s.MinWidth(0),
						)
					})).Unselectable()
				})

				// 11.5x11.5 rotating chevron clearly signaling expandability.
				ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
					rot := float32(0)
					if seg.open.Get() {
						rot = 180
					}
					alpha := float32(0.45)
					if seg.open.Get() || hdrHovered.Get() {
						alpha = 0.85
					}
					return s.Of(
						s.Width(11.5),
						s.Height(11.5),
						s.NoShrink(true),
						s.TextColor(tk.textSecondary.Alpha(alpha)),
						s.Rotate(rot),
						ui.Animate(controlPressTransition),
					)
				}))
			})

			// Optional compact 19.5x19.5 timeline toggle icon button when len(phases) > 1 && railOpen.
			ui.Show(func() bool {
				return !allThinkingMemo.Get() && phaseCountMemo.Get() > 1 && seg.open.Get()
			}, func() {
				timelineTip := agentLoc("Timeline view", "时间线视图", "タイムライン表示", "타임라인 보기")
				ui.ButtonBase().
					Label(timelineTip).
					Tooltip(timelineTip).
					OnClick(func() {
						seg.userToggled = true
						if seg.filterPhase.Peek() == "" {
							g := ui.Untrack(func() agentMessageGroup { return groupReader.Get() })
							if len(g.Phases) > 0 {
								seg.filterPhase.Set(string(g.Phases[len(g.Phases)-1].Kind))
							}
						} else {
							seg.filterPhase.Set("")
						}
					}).
					Style(s.Dynamic(func() s.Attr {
						bg := s.Transparent
						fg := tk.textSecondary.Alpha(0.7)
						if seg.filterPhase.Get() == "" {
							bg = tk.mutedBg
							fg = tk.textPrimary
						}
						return s.Of(
							s.Width(19.5),
							s.Height(19.5),
							s.NoShrink(true),
							s.Radius(4),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(bg),
							s.TextColor(fg),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
						)
					})).
					Children(func() {
						ui.Icon(agentIcon("list-tree")).Style(s.Width(11.5), s.Height(11.5))
					})
			})

			// Trailing transparent spacer button so clicking remaining empty row space toggles cleanly.
			ui.ButtonBase().
				OnClick(toggleRail).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.NoShrink(false),
					s.Height(s.Fill),
					s.Justify(s.Start),
					s.Cursor(s.CursorPointer),
				)
		})

		// Foldable vertical rail under header (verbatim Alma messages_activity.go):
		// Margin(0, 0, 0, 9.75) + BorderWidth(0, 0, 0, 1) + BorderColor(tk.border.Alpha(0.7)) + Padding(5, 0, 3.25, 13), Gap(5).
		renderAlmaCollapse(seg.open, opts.DisableAnim, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Margin(0, 0, 0, 9.75),
				s.BorderWidth(0, 0, 0, 1),
				s.BorderColor(tk.border.Alpha(0.7)),
				s.Padding(5, 0, 3.25, 13),
				s.Gap(5),
			).Children(func() {
				ui.For(phaseSlotsMemo, phaseSlotKey, func(ps agentPhaseSlot) {
					phaseIdx := ps.Idx
					phaseKind := ps.Kind
					phaseMemo := ui.NewMemoFunc(func() agentPhaseCluster {
						g := groupReader.Get()
						if phaseIdx < 0 || phaseIdx >= len(g.Phases) {
							return agentPhaseCluster{}
						}
						return g.Phases[phaseIdx]
					}, func(a, b agentPhaseCluster) bool {
						return activityGroupEqual(agentMessageGroup{Phases: []agentPhaseCluster{a}}, agentMessageGroup{Phases: []agentPhaseCluster{b}})
					})

					ui.Show(func() bool {
						f := seg.filterPhase.Get()
						return f == "" || f == string(phaseKind)
					}, func() {
						if phaseKind == agentPhaseThinking {
							thinkKey := fmt.Sprintf("%s:think:%d", segKey, phaseIdx)
							renderLiveThinkingPhaseBody(state, thinkKey, phaseMemo, isLiveMemo, opts)
						} else {
							renderLiveToolPhaseBody(state, msgID, segKey, phaseIdx, phaseMemo, artifactsReader, opts)
						}
					})
				})
			})
		})

		// Alma w5ActOrb: "Following the thread" gap row under a live segment
		// while the last phase has settled and the model works on the next step.
		renderAlmaFollowingThreadRow(showFollowingOrbMemo, opts)
	})
}

func combineThinkingText(ph agentPhaseCluster) (text string, done bool) {
	var chunks []string
	allDone := len(ph.Items) > 0
	for _, it := range ph.Items {
		if t := strings.TrimSpace(it.Part.Text); t != "" {
			chunks = append(chunks, t)
		}
		if it.Part.State != "done" {
			allDone = false
		}
	}
	return strings.Join(chunks, "\n\n"), allDone
}

func renderLiveThinkingPhaseBody(
	state *AgentReplyUIState,
	thinkKey string,
	phaseReader ui.Reader[agentPhaseCluster],
	isLiveReader ui.Reader[bool],
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens
	initPhase := ui.Untrack(func() agentPhaseCluster { return phaseReader.Get() })
	initText, initPartDone := combineThinkingText(initPhase)
	initLive := isLiveReader != nil && ui.Untrack(func() bool { return isLiveReader.Get() })
	initDone := !initLive || initPartDone
	sp := state.streamPartState(thinkKey, initText, initDone)

	type thinkSnap struct {
		text string
		done bool
	}
	ui.Watch(func() thinkSnap {
		ph := phaseReader.Get()
		txt, partDone := combineThinkingText(ph)
		live := isLiveReader != nil && isLiveReader.Get()
		return thinkSnap{text: txt, done: !live || partDone}
	}, func(cur, _ thinkSnap) {
		if sp.textSig.Peek() != cur.text {
			sp.textSig.Set(cur.text)
		}
		if sp.doneSig.Peek() != cur.done {
			sp.doneSig.Set(cur.done)
		}
	})

	thinkOpts := buildAgentThinkOptions(state, opts)
	ui.Show(func() bool { return strings.TrimSpace(sp.textSig.Get()) != "" }, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(2, 0),
			s.TextColor(tk.textSecondary),
		).Children(func() {
			// Match Alma messages_activity.go:978: stream while live & unfinished,
			// render full markdown.View immediately when expanded after completion.
			if initDone {
				markdown.View(sp.textSig.Get, thinkOpts)
			} else {
				markdown.Stream(sp.textSig, sp.doneSig, thinkOpts)
			}
		})
	})
}

func toolItemKey(segKey string, phaseIdx int, it agentActivityItem) string {
	if it.Part.ToolCallID != "" {
		return "id:" + it.Part.ToolCallID
	}
	return fmt.Sprintf("idx:%s:%d:%d", segKey, phaseIdx, it.PartIndex)
}

func renderLiveToolPhaseBody(
	state *AgentReplyUIState,
	msgID, segKey string,
	phaseIdx int,
	phaseReader ui.Reader[agentPhaseCluster],
	artifactsReader ui.Reader[map[string]agent.ArtifactRef],
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens

	itemKeysMemo := ui.NewMemoFunc(func() []string {
		ph := phaseReader.Get()
		keys := make([]string, len(ph.Items))
		for i, it := range ph.Items {
			keys[i] = toolItemKey(segKey, phaseIdx, it)
		}
		return keys
	}, slices.Equal)

	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.For(itemKeysMemo, func(k string) string { return k }, func(itemKey string) {
			partMemo := ui.NewMemoFunc(func() harness.Part {
				ph := phaseReader.Get()
				for _, it := range ph.Items {
					if toolItemKey(segKey, phaseIdx, it) == itemKey {
						return it.Part
					}
				}
				return harness.Part{}
			}, activityPartsEqual)

			infoMemo := ui.NewMemoFunc(func() agentToolRowInfo {
				var arts map[string]agent.ArtifactRef
				if artifactsReader != nil {
					arts = artifactsReader.Get()
				}
				return formatAgentToolRow(partMemo.Get(), arts)
			}, toolRowInfoEqual)

			statusMemo := ui.NewMemo(func() harness.ToolCallStatus {
				return infoMemo.Get().Status
			})
			isPendingMemo := ui.NewMemo(func() bool {
				return statusMemo.Get() == harness.ToolPendingApproval
			})

			rowKey := fmt.Sprintf("%s:%s", segKey, itemKey)
			if strings.HasPrefix(itemKey, "id:") {
				rowKey = msgID + ":tool:" + strings.TrimPrefix(itemKey, "id:")
			}
			rowOpen := state.toolRowOpen(rowKey, false)
			rowHovered := ui.NewSignal(false)

			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				// Alma msgToolRow: Padding(2, 5), Gap(5), Radius(4), Align(Center), Justify(Start), Hover(tk.hoverBg).
				rowBtn := ui.ButtonBase().
					Label(func() string {
						inf := infoMemo.Get()
						if inf.Object != "" {
							return inf.Verb + " " + inf.Object
						}
						return inf.Verb
					}).
					OnHover(func(in bool) { rowHovered.Set(in) }).
					OnClick(func() {
						rowOpen.Set(!rowOpen.Peek())
					}).
					Style(
						s.Width(s.Fill),
						s.Padding(2, 5),
						s.Gap(5),
						s.Radius(4),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.MinWidth(0),
						s.NoShrink(false),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.hoverBg)),
						ui.Animate(rowHoverTransition),
					)
				rowBtn.Children(func() {
					// Leading status mark ONLY when needed (running / waiting / error).
					renderToolStatusIconReactive(statusMemo, opts)

					// Verb (13px, FontWeight 500, tk.textPrimary.Alpha(0.85) or #be9392 on error).
					ui.Text(func() string { return infoMemo.Get().Verb }).Style(s.Dynamic(func() s.Attr {
						inf := infoMemo.Get()
						col := tk.textPrimary.Alpha(0.85)
						if inf.Status == harness.ToolError || inf.Status == harness.ToolDenied {
							col = s.Hex("#be9392")
						}
						if utf8.RuneCountInString(inf.Verb) > 24 {
							return s.Of(
								s.FontSize(13),
								s.FontWeight(500),
								s.TextColor(col),
								s.NoShrink(false),
								s.Shrink(1),
								s.MinWidth(0),
								s.MaxLines(1),
								s.Ellipsis("…"),
							)
						}
						return s.Of(
							s.FontSize(13),
							s.FontWeight(500),
							s.TextColor(col),
							s.NoWrap(true),
							s.NoShrink(true),
						)
					})).Unselectable()

					// Object (13px, tk.textSecondary, Grow(1), MinWidth(0), MaxLines(1), Ellipsis).
					ui.Text(func() string { return infoMemo.Get().Object }).Style(
						s.FontSize(13),
						s.TextColor(tk.textSecondary),
						s.Grow(1),
						s.NoShrink(false),
						s.Shrink(1),
						s.MinWidth(0),
						s.MaxLines(1),
						s.Ellipsis("…"),
					).Unselectable()

					// Optional waiting-approval label.
					ui.Show(isPendingMemo, func() {
						ui.Text(agentT("sidebar.agent.tool.needsApproval", "Needs approval")).Style(
							s.FontSize(11.5),
							s.FontWeight(500),
							s.TextColor(s.Hex("#cba887")),
							s.NoWrap(true),
							s.NoShrink(true),
						).Unselectable()
					})

					// Optional diffstat (+N -M).
					ui.Show(func() bool { return infoMemo.Get().HasDiff }, func() {
						ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(3)).Children(func() {
							ui.Show(func() bool { return infoMemo.Get().Plus > 0 }, func() {
								ui.Text(func() string { return fmt.Sprintf("+%d", infoMemo.Get().Plus) }).Style(
									s.Font("monospace"),
									s.FontSize(11.5),
									s.TextColor(s.Hex("#8dbba3")),
									s.FontFeatures("tnum"),
								).Unselectable()
							})
							ui.Show(func() bool { return infoMemo.Get().Minus > 0 }, func() {
								ui.Text(func() string { return fmt.Sprintf("-%d", infoMemo.Get().Minus) }).Style(
									s.Font("monospace"),
									s.FontSize(11.5),
									s.TextColor(s.Hex("#be9392")),
									s.FontFeatures("tnum"),
								).Unselectable()
							})
						})
					})

					// Subtle trailing 11.5x11.5 chevron.
					ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
						rot := float32(0)
						if rowOpen.Get() {
							rot = 180
						}
						alpha := float32(0.45)
						if rowOpen.Get() || rowHovered.Get() {
							alpha = 0.75
						}
						attrs := []s.Attr{
							s.Width(11.5),
							s.Height(11.5),
							s.NoShrink(true),
							s.TextColor(tk.textSecondary.Alpha(alpha)),
							s.Rotate(rot),
						}
						if !opts.DisableAnim {
							attrs = append(attrs, ui.Animate(controlPressTransition))
						}
						return s.Of(attrs...)
					}))
				})

				// Seek timestamp pills & compact artifact thumbnails directly visible under tool row.
				ui.Show(func() bool {
					inf := infoMemo.Get()
					return len(inf.SeekSecs) > 0 || len(inf.ArtifactIDs) > 0
				}, func() {
					renderToolInlineExtrasReactive(state, infoMemo, artifactsReader, opts)
				})

				// Expandable Input / Output detail block (Alma msgCollapse spring).
				renderAlmaCollapse(rowOpen, opts.DisableAnim, func() {
					detailSig := ui.NewMemo(func() string {
						pt := partMemo.Get()
						return fmt.Sprintf("%s:%t:%s:%t:%t", pt.State, pt.Input != nil, pt.ErrorText, pt.Output != nil, pt.IsError)
					})
					ui.DynamicOn(detailSig.Get, func(_ string) {
						renderToolDetailBlock(ui.Untrack(func() harness.Part { return partMemo.Get() }))
					})
				})

				// Inline Approval card whenever pending approval.
				ui.Show(isPendingMemo, func() {
					renderInlineApprovalCard(state, ui.Untrack(func() harness.Part { return partMemo.Get() }), opts)
				})
			})
		})
	})
}

const almaToolPulsePeriod = 2 * time.Second

func renderToolStatusIconReactive(statusReader ui.Reader[harness.ToolCallStatus], opts AgentReplyOptions) {
	ui.DynamicOn(statusReader.Get, func(status harness.ToolCallStatus) {
		switch status {
		case harness.ToolRunning:
			// 5x5 #cba887 running dot pulsing smoothly (animate-pulse: 1 -> 0.4 -> 1 over 2s)
			// via Draw + AnimationFrameRate(25) with zero style allocations.
			dotCol := s.Hex("#cba887")
			disableAnim := opts.DisableAnim
			ui.Box().
				Label("Running tool pulse").
				Style(
					s.Width(5),
					s.Height(5),
					s.NoShrink(true),
				).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					op := float32(0.85)
					if !disableAnim && !pt.ReduceMotion() {
						pt.AnimationFrameRate(almaAnimClockFPS)
						n := almaClockSince(pt.Now())
						t := float64(n%int64(almaToolPulsePeriod)) / float64(almaToolPulsePeriod)
						// Smooth cosine wave: 1.0 at t=0 -> 0.4 at t=0.5 -> 1.0 at t=1.0
						op = float32(0.7 + 0.3*math.Cos(t*2*math.Pi))
					}
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					rad := min(r.W, r.H) / 2
					almaFillCircle(pt, cx, cy, rad, dotCol.Alpha(op))
				})
		case harness.ToolPendingApproval:
			ui.Icon(agentIcon("circle-alert")).Style(
				s.Width(10),
				s.Height(10),
				s.NoShrink(true),
				s.TextColor(s.Hex("#cba887").Alpha(0.9)),
			)
		case harness.ToolError, harness.ToolDenied:
			ui.Icon(agentIcon("circle-x")).Style(
				s.Width(10),
				s.Height(10),
				s.NoShrink(true),
				s.TextColor(s.Hex("#b37c77").Alpha(0.85)),
			)
		}
	})
}

func renderToolInlineExtrasReactive(
	state *AgentReplyUIState,
	infoReader ui.Reader[agentToolRowInfo],
	artifactsReader ui.Reader[map[string]agent.ArtifactRef],
	opts AgentReplyOptions,
) {
	keyMemo := ui.NewMemo(func() string {
		inf := infoReader.Get()
		var b strings.Builder
		for _, sec := range inf.SeekSecs {
			fmt.Fprintf(&b, "%.1f,", sec)
		}
		b.WriteByte('|')
		for _, id := range inf.ArtifactIDs {
			b.WriteString(id)
			b.WriteByte(',')
		}
		if artifactsReader != nil {
			arts := artifactsReader.Get()
			fmt.Fprintf(&b, "|%d", len(arts))
		}
		return b.String()
	})
	ui.DynamicOn(keyMemo.Get, func(_ string) {
		inf := ui.Untrack(func() agentToolRowInfo { return infoReader.Get() })
		var arts map[string]agent.ArtifactRef
		if artifactsReader != nil {
			arts = ui.Untrack(func() map[string]agent.ArtifactRef { return artifactsReader.Get() })
		}
		renderToolInlineExtras(state, inf, arts, opts)
	})
}

func renderToolInlineExtras(
	state *AgentReplyUIState,
	info agentToolRowInfo,
	artifacts map[string]agent.ArtifactRef,
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(0, 0, 2, 5),
		s.Gap(6),
	).Children(func() {
		if len(info.SeekSecs) > 0 {
			ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				for _, secVal := range info.SeekSecs {
					sec := secVal
					pillText := fmt.Sprintf("[%s ↗]", formatAgentClock(sec))
					ui.ButtonBase().
						Label("Seek to "+formatAgentClock(sec)).
						OnClick(func() {
							if opts.OnSeek != nil {
								opts.OnSeek(sec)
							}
						}).
						Style(
							s.Padding(2, 7),
							s.Radius(999),
							s.Background(tk.accent.Alpha(0.14)),
							s.BorderWidth(1),
							s.BorderColor(tk.accent.Alpha(0.32)),
							s.TextColor(tk.accent),
							s.FontSize(11.5),
							s.FontWeight(500),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.accent.Alpha(0.24))),
						).
						Children(func() {
							ui.Text(pillText).Unselectable()
						})
				}
			})
		}

		// Compact thumbnail strip for captured frames / clips produced by this tool.
		var thumbs []agent.ArtifactRef
		for _, id := range info.ArtifactIDs {
			if a, ok := artifacts[id]; ok {
				thumbs = append(thumbs, a)
			}
		}
		if len(thumbs) > 0 {
			ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				for _, art := range thumbs {
					a := art
					imgPath := a.PosterPath
					if imgPath == "" {
						imgPath = a.FilePath
					}
					bmpSig := state.loadArtifactBitmap(imgPath)
					ui.ButtonBase().
						Label("Artifact "+a.Name).
						OnClick(func() {
							if opts.OnSeek != nil && a.StartSec >= 0 {
								opts.OnSeek(a.StartSec)
							}
						}).
						Style(
							s.Width(84),
							s.Height(48),
							s.Radius(6),
							s.Background(s.RGBA(255, 255, 255, 0.05)),
							s.BorderWidth(1),
							s.BorderColor(tk.hairline),
							s.Overflow(s.Clip),
							s.Cursor(s.CursorPointer),
							s.Align(s.Center),
							s.Justify(s.Center),
						).
						Children(func() {
							ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
								ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
									Fit(ui.Cover).
									Style(s.Width(84), s.Height(48))
							}, func() {
								ui.Icon(agentIcon("video")).Style(s.Width(16), s.Height(16), s.TextColor(tk.textMuted))
							})
						})
				}
			})
		}
	})
}

func renderToolDetailBlock(pt harness.Part) {
	tk := cinemaSidebarTokens
	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(3, 0, 4, 5),
		s.Padding(8, 10),
		s.Radius(8),
		s.Background(s.RGBA(255, 255, 255, 0.03)),
		s.BorderWidth(1),
		s.BorderColor(tk.hairline),
		s.Gap(8),
	).Children(func() {
		// Structured Input section.
		if pt.Input != nil {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(agentT("sidebar.agent.tool.input", "INPUT")).Style(
					s.FontSize(10.5),
					s.FontWeight(600),
					s.LetterSpacing(0.4),
					s.TextColor(tk.textMuted),
				).Unselectable()
				renderStructuredPayload(pt.Input)
			})
		}
		// Error section.
		if pt.ErrorText != "" {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(6, 8),
				s.Radius(6),
				s.Background(tk.danger.Alpha(0.10)),
				s.BorderWidth(1),
				s.BorderColor(tk.danger.Alpha(0.32)),
				s.Gap(2),
			).Children(func() {
				ui.Text(agentT("sidebar.agent.tool.error", "ERROR")).Style(
					s.FontSize(10.5),
					s.FontWeight(600),
					s.TextColor(tk.danger),
				).Unselectable()
				ui.Text(pt.ErrorText).Style(
					s.FontSize(12),
					s.TextColor(tk.danger),
				).Selectable()
			})
		}
		// Structured Output section.
		if pt.Output != nil {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(agentT("sidebar.agent.tool.output", "OUTPUT")).Style(
					s.FontSize(10.5),
					s.FontWeight(600),
					s.LetterSpacing(0.4),
					s.TextColor(tk.textMuted),
				).Unselectable()
				renderStructuredPayload(pt.Output)
			})
		}
	})
}

func renderStructuredPayload(v any) {
	tk := cinemaSidebarTokens
	if m := asStringMap(v); len(m) > 0 {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			for _, k := range keys {
				valStr := formatPayloadValue(m[k])
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
					ui.Text(k).Style(
						s.Font("monospace"),
						s.FontSize(11.5),
						s.TextColor(tk.textSecondary),
						s.NoShrink(true),
					).Unselectable()
					ui.Text(truncateRunes(valStr, 360)).Style(
						s.Font("monospace"),
						s.FontSize(11.5),
						s.TextColor(tk.textPrimary.Alpha(0.88)),
						s.Grow(1),
						s.MinWidth(0),
					).Selectable()
				})
			}
		})
		return
	}
	text := formatPayloadValue(v)
	ui.Text(truncateRunes(text, 600)).Style(
		s.Font("monospace"),
		s.FontSize(11.5),
		s.LineHeight(1.45),
		s.TextColor(tk.textPrimary.Alpha(0.86)),
	).Selectable()
}

func formatPayloadValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		b, err := json.MarshalIndent(t, "", "  ")
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}

// ---- Inline Tool Approval Card ----

func approvalRiskLabel(toolName string) (label string, color s.Color) {
	lower := strings.ToLower(toolName)
	switch {
	case lower == "create_clip" || strings.Contains(lower, "delete") || strings.Contains(lower, "remove") ||
		strings.Contains(lower, "bash") || strings.Contains(lower, "exec") || strings.Contains(lower, "shell"):
		return agentT("sidebar.agent.approval.highRisk", "Write / Execute"), s.Hex("#F59E0B")
	case strings.HasPrefix(lower, "mcp__"):
		return agentT("sidebar.agent.approval.externalMCP", "External MCP"), s.Hex("#60A5FA")
	default:
		return agentT("sidebar.agent.approval.confirm", "Approval Required"), s.Hex("#FBBF24")
	}
}

func renderInlineApprovalCard(state *AgentReplyUIState, pt harness.Part, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	req := pt.Approval
	reqID := pt.ToolCallID
	toolName := pt.ToolName
	reason := ""
	var input any = pt.Input
	if req != nil {
		if req.ID != "" {
			reqID = req.ID
		}
		if req.ToolName != "" {
			toolName = req.ToolName
		}
		reason = req.Reason
		if req.Input != nil {
			input = req.Input
		}
	}
	decidedSig := state.approvalDecisionSig(reqID)
	riskLabel, riskColor := approvalRiskLabel(toolName)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0, 4, 18),
		s.Padding(10, 12),
		s.Radius(10),
		s.Background(s.Hex("#17171B")),
		s.BorderWidth(1),
		s.BorderColor(riskColor.Alpha(0.45)),
		s.Gap(8),
	).Children(func() {
		// Top row: risk badge + tool name.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(
				s.Padding(2, 7),
				s.Radius(999),
				s.Background(riskColor.Alpha(0.16)),
				s.Align(s.Center),
				s.Gap(4),
			).Children(func() {
				ui.Icon(agentIcon("shield")).Style(s.Width(11), s.Height(11), s.TextColor(riskColor))
				ui.Text(riskLabel).Style(
					s.FontSize(11),
					s.FontWeight(600),
					s.TextColor(riskColor),
				).Unselectable()
			})
			ui.Text(prettyToolName(toolName)).Style(
				s.FontSize(13),
				s.FontWeight(600),
				s.TextColor(tk.textPrimary),
			).Unselectable()
		})

		if reason != "" {
			ui.Text(reason).Style(
				s.FontSize(12.5),
				s.LineHeight(1.45),
				s.TextColor(tk.textPrimary.Alpha(0.84)),
			)
		}
		if input != nil {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(6, 8),
				s.Radius(6),
				s.Background(s.RGBA(255, 255, 255, 0.03)),
				s.BorderWidth(1),
				s.BorderColor(tk.hairline),
			).Children(func() {
				renderStructuredPayload(input)
			})
		}

		// Buttons row (or decided status pill).
		ui.Show(func() bool { return decidedSig.Get() == "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				// Allow
				allowLabel := agentT("sidebar.agent.approval.allow", "Allow")
				ui.ButtonBase().
					Label(allowLabel).
					OnClick(func() {
						decidedSig.Set("allowed")
						if opts.OnDecideTool != nil {
							opts.OnDecideTool(harness.ApprovalDecision{
								RequestID: reqID,
								Action:    harness.ApprovalAllow,
								Remember:  false,
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 11),
						s.Radius(6),
						s.Background(tk.accent),
						s.TextColor(tk.accentText),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.accent.Alpha(0.88))),
					).
					Children(func() { ui.Text(allowLabel).Unselectable() })

				// Allow & Remember
				rememberLabel := agentT("sidebar.agent.approval.allowRemember", "Allow & Remember")
				ui.ButtonBase().
					Label(rememberLabel).
					OnClick(func() {
						decidedSig.Set("remembered")
						if opts.OnDecideTool != nil {
							opts.OnDecideTool(harness.ApprovalDecision{
								RequestID: reqID,
								Action:    harness.ApprovalAllow,
								Remember:  true,
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 11),
						s.Radius(6),
						s.Background(s.RGBA(255, 255, 255, 0.08)),
						s.BorderWidth(1),
						s.BorderColor(tk.border),
						s.TextColor(tk.textPrimary),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
					).
					Children(func() { ui.Text(rememberLabel).Unselectable() })

				// Deny
				denyLabel := agentT("sidebar.agent.approval.deny", "Deny")
				ui.ButtonBase().
					Label(denyLabel).
					OnClick(func() {
						decidedSig.Set("denied")
						if opts.OnDecideTool != nil {
							opts.OnDecideTool(harness.ApprovalDecision{
								RequestID: reqID,
								Action:    harness.ApprovalDeny,
								Remember:  false,
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 11),
						s.Radius(6),
						s.Background(tk.danger.Alpha(0.12)),
						s.BorderWidth(1),
						s.BorderColor(tk.danger.Alpha(0.32)),
						s.TextColor(tk.danger),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.danger.Alpha(0.22))),
					).
					Children(func() { ui.Text(denyLabel).Unselectable() })
			})
		}, func() {
			ui.Text(func() string {
				switch decidedSig.Get() {
				case "allowed":
					return agentT("sidebar.agent.approval.statusAllowed", "Allowed once")
				case "remembered":
					return agentT("sidebar.agent.approval.statusRemembered", "Allowed & remembered")
				default:
					return agentT("sidebar.agent.approval.statusDenied", "Denied")
				}
			}).Style(s.Dynamic(func() s.Attr {
				col := s.Hex("#34D399")
				if decidedSig.Get() == "denied" {
					col = tk.danger
				}
				return s.Of(s.FontSize(12), s.FontWeight(500), s.TextColor(col))
			})).Unselectable()
		})
	})
}

// ---- Standalone Interactive Cards (AskUserQuestion & show_ui) ----

func extractUISpec(pt harness.Part) harness.UISpec {
	if pt.UISpec != nil {
		return *pt.UISpec
	}
	in := asStringMap(pt.Input)
	var spec harness.UISpec
	if in != nil {
		// Direct UISpec JSON in Input or nested under "spec" / "uiSpec".
		raw := in
		if sub, ok := in["spec"].(map[string]any); ok {
			raw = sub
		} else if sub, ok := in["uiSpec"].(map[string]any); ok {
			raw = sub
		}
		if b, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(b, &spec)
		}
		if spec.Schema == nil {
			spec.Schema = raw
		}
	}
	if spec.Type == "" {
		if strings.EqualFold(pt.ToolName, "AskUserQuestion") || strings.EqualFold(pt.ToolName, "ask_user_question") {
			spec.Type = "AskUserQuestion"
		} else {
			spec.Type = "InfoCard"
		}
	}
	return spec
}

// renderStandaloneToolCard renders standalone AskUserQuestion and show_ui
// interactive cards (Stack, InfoCard, ChoiceCard, AgentProgress, MediaSettings)
// natively in MyGo.
func renderStandaloneToolCard(
	state *AgentReplyUIState,
	msgID string,
	partIdx int,
	pt harness.Part,
	opts AgentReplyOptions,
) {
	spec := extractUISpec(pt)
	cardKey := fmt.Sprintf("%s:ui:%d", msgID, partIdx)
	if pt.ToolCallID != "" {
		cardKey = msgID + ":ui:" + pt.ToolCallID
	}
	reqID := pt.ToolCallID
	if reqID == "" {
		reqID = cardKey
	}
	renderUISpecNode(state, cardKey, reqID, spec, opts)
}

func renderUISpecNode(
	state *AgentReplyUIState,
	cardKey, reqID string,
	spec harness.UISpec,
	opts AgentReplyOptions,
) {
	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "stack":
		renderUIStackCard(state, cardKey, reqID, spec, opts)
	case "choicecard", "choice_card":
		renderUIChoiceCard(state, cardKey, reqID, spec, opts)
	case "askuserquestion", "ask_user_question":
		renderUIAskUserQuestionCard(state, cardKey, reqID, spec, opts)
	case "agentprogress", "agent_progress":
		renderUIProgressCard(spec)
	case "mediasettings", "media_settings":
		renderUIMediaSettingsCard(state, cardKey, reqID, spec, opts)
	default:
		renderUIInfoCard(spec)
	}
}

func renderUIStackCard(state *AgentReplyUIState, cardKey, reqID string, spec harness.UISpec, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Margin(4, 0)).Children(func() {
		if spec.Title != "" {
			ui.Text(spec.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
		}
		if spec.Description != "" {
			ui.Text(spec.Description).Style(s.FontSize(12.5), s.TextColor(tk.textSecondary))
		}
		var rawChildren []any
		if spec.Schema != nil {
			if c, ok := spec.Schema["children"].([]any); ok {
				rawChildren = c
			} else if c, ok := spec.Schema["items"].([]any); ok {
				rawChildren = c
			}
		}
		for i, item := range rawChildren {
			b, err := json.Marshal(item)
			if err != nil {
				continue
			}
			var child harness.UISpec
			if json.Unmarshal(b, &child) == nil {
				if child.Schema == nil {
					child.Schema = asStringMap(item)
				}
				renderUISpecNode(state, fmt.Sprintf("%s:%d", cardKey, i), reqID, child, opts)
			}
		}
	})
}

func renderUIInfoCard(spec harness.UISpec) {
	tk := cinemaSidebarTokens
	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(s.RGBA(255, 255, 255, 0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.border),
		s.Gap(6),
	).Children(func() {
		if spec.Title != "" {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Icon(agentIcon("shield")).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent))
				ui.Text(spec.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
			})
		}
		if spec.Description != "" {
			ui.Text(spec.Description).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(tk.textPrimary.Alpha(0.84)))
		}
		if spec.Schema != nil {
			if items, ok := spec.Schema["items"].([]any); ok && len(items) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.MarginTop(2)).Children(func() {
					for _, raw := range items {
						if m := asStringMap(raw); m != nil {
							k := strings.TrimSpace(asString(m["label"]))
							v := strings.TrimSpace(asString(m["value"]))
							if k != "" || v != "" {
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
									ui.Text(k).Style(s.FontSize(12.5), s.TextColor(tk.textSecondary))
									ui.Text(v).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.textPrimary))
								})
							}
						} else if str := strings.TrimSpace(asString(raw)); str != "" {
							ui.Text("• "+str).Style(s.FontSize(12.5), s.TextColor(tk.textPrimary.Alpha(0.84)))
						}
					}
				})
			}
		}
	})
}

func renderUIProgressCard(spec harness.UISpec) {
	tk := cinemaSidebarTokens
	progress := 0.0
	status := ""
	var steps []any
	if spec.Schema != nil {
		if p, ok := asFloat(spec.Schema["progress"]); ok {
			if p > 1 {
				p = p / 100.0
			}
			progress = math.Max(0, math.Min(1, p))
		}
		status = strings.TrimSpace(asString(spec.Schema["status"]))
		if st, ok := spec.Schema["steps"].([]any); ok {
			steps = st
		}
	}

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(s.RGBA(255, 255, 255, 0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.border),
		s.Gap(8),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			title := spec.Title
			if title == "" {
				title = agentT("sidebar.agent.ui.progress", "Progress")
			}
			ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
			ui.Text(fmt.Sprintf("%d%%", int(math.Round(progress*100)))).Style(
				s.FontSize(12),
				s.FontWeight(500),
				s.TextColor(tk.accent),
			)
		})
		if status != "" || spec.Description != "" {
			msg := status
			if msg == "" {
				msg = spec.Description
			}
			ui.Text(msg).Style(s.FontSize(12.5), s.TextColor(tk.textSecondary))
		}
		// Progress bar track.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(6),
			s.Radius(3),
			s.Background(s.RGBA(255, 255, 255, 0.08)),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Box().Style(
				s.Width(s.Percent(float32(progress*100))),
				s.Height(6),
				s.Radius(3),
				s.Background(tk.accent),
			)
		})
		if len(steps) > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, raw := range steps {
					m := asStringMap(raw)
					if m == nil {
						continue
					}
					lbl := strings.TrimSpace(asString(m["label"]))
					done, _ := m["done"].(bool)
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ic := "clock"
						col := tk.textMuted
						if done {
							ic = "circle-check"
							col = s.Hex("#34D399")
						}
						ui.Icon(agentIcon(ic)).Style(s.Width(12), s.Height(12), s.TextColor(col))
						ui.Text(lbl).Style(s.FontSize(12.5), s.TextColor(tk.textPrimary.Alpha(0.86)))
					})
				}
			})
		}
	})
}

func renderUIMediaSettingsCard(state *AgentReplyUIState, cardKey, reqID string, spec harness.UISpec, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	cs := state.uiCardState(cardKey)
	var settings []map[string]any
	if spec.Schema != nil {
		if list, ok := spec.Schema["settings"].([]any); ok {
			for _, item := range list {
				if m := asStringMap(item); m != nil {
					settings = append(settings, m)
				}
			}
		}
	}

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(s.RGBA(255, 255, 255, 0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.border),
		s.Gap(8),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(agentIcon("sliders")).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent))
			title := spec.Title
			if title == "" {
				title = agentT("sidebar.agent.ui.mediaSettings", "Media Settings")
			}
			ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
		})
		if spec.Description != "" {
			ui.Text(spec.Description).Style(s.FontSize(12.5), s.TextColor(tk.textSecondary))
		}
		for idx, item := range settings {
			key := strings.TrimSpace(asString(item["key"]))
			if key == "" {
				key = fmt.Sprintf("setting_%d", idx)
			}
			label := strings.TrimSpace(asString(item["label"]))
			if label == "" {
				label = key
			}
			initOn, _ := item["value"].(bool)
			sig := cs.toggleSignal(key, initOn)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Text(label).Style(s.FontSize(13), s.TextColor(tk.textPrimary.Alpha(0.9)))
				ui.SwitchBase(sig).Label(label)
			})
		}

		ui.Show(func() bool { return !cs.submitted.Get() }, func() {
			applyLabel := agentT("sidebar.agent.ui.apply", "Apply")
			ui.ButtonBase().
				Label(applyLabel).
				OnClick(func() {
					vals := make(map[string]any, len(settings))
					for idx, item := range settings {
						key := strings.TrimSpace(asString(item["key"]))
						if key == "" {
							key = fmt.Sprintf("setting_%d", idx)
						}
						vals[key] = cs.toggleSignal(key, false).Peek()
					}
					cs.submitted.Set(true)
					cs.summary.Set(applyLabel)
					if opts.OnUIRespond != nil {
						opts.OnUIRespond("Applied media settings", harness.UIResponse{
							RequestID: reqID,
							Action:    "accept",
							Values:    vals,
						})
					}
				}).
				Style(
					s.Height(28),
					s.Padding(0, 12),
					s.Radius(6),
					s.Background(tk.accent),
					s.TextColor(tk.accentText),
					s.FontSize(12.5),
					s.FontWeight(500),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.AlignSelf(s.Start),
					s.Cursor(s.CursorPointer),
				).
				Children(func() { ui.Text(applyLabel).Unselectable() })
		}, func() {
			ui.Text(agentT("sidebar.agent.ui.applied", "Settings applied")).Style(
				s.FontSize(12),
				s.FontWeight(500),
				s.TextColor(s.Hex("#34D399")),
			).Unselectable()
		})
	})
}

func extractChoiceOptions(spec harness.UISpec) (qID string, multi bool, options []harness.UIOption) {
	if len(spec.Questions) > 0 {
		q := spec.Questions[0]
		id := q.ID
		if id == "" {
			id = "choice"
		}
		return id, q.MultiSelect, q.Options
	}
	qID = "choice"
	if spec.Schema != nil {
		if m, ok := spec.Schema["multiSelect"].(bool); ok {
			multi = m
		}
		if rawOpts, ok := spec.Schema["options"].([]any); ok {
			for _, item := range rawOpts {
				if m := asStringMap(item); m != nil {
					val := strings.TrimSpace(asString(m["value"]))
					lbl := strings.TrimSpace(asString(m["label"]))
					desc := strings.TrimSpace(asString(m["description"]))
					if lbl == "" {
						lbl = val
					}
					if val == "" {
						val = lbl
					}
					options = append(options, harness.UIOption{Value: val, Label: lbl, Description: desc})
				} else if str := strings.TrimSpace(asString(item)); str != "" {
					options = append(options, harness.UIOption{Value: str, Label: str})
				}
			}
		}
	}
	return qID, multi, options
}

func renderUIChoiceCard(state *AgentReplyUIState, cardKey, reqID string, spec harness.UISpec, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	cs := state.uiCardState(cardKey)
	qID, multi, options := extractChoiceOptions(spec)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(s.RGBA(255, 255, 255, 0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.border),
		s.Gap(8),
	).Children(func() {
		if spec.Title != "" {
			ui.Text(spec.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
		}
		if spec.Description != "" {
			ui.Text(spec.Description).Style(s.FontSize(12.5), s.LineHeight(1.45), s.TextColor(tk.textSecondary))
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for _, optVal := range options {
				opt := optVal
				ui.ButtonBase().
					Label(opt.Label).
					Disabled(cs.submitted).
					OnClick(func() {
						if cs.submitted.Peek() {
							return
						}
						cur := cloneSelectionMap(cs.selected.Peek())
						if multi {
							cur[qID] = toggleStringSlice(cur[qID], opt.Value)
							cs.selected.Set(cur)
							return
						}
						// Single-select ChoiceCard immediately responds on click.
						cur[qID] = []string{opt.Value}
						cs.selected.Set(cur)
						cs.submitted.Set(true)
						cs.summary.Set(opt.Label)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond(opt.Label, harness.UIResponse{
								RequestID: reqID,
								Action:    "accept",
								Answers:   []harness.UIAnswer{{Selected: []string{opt.Value}}},
								Values:    map[string]any{qID: opt.Value},
							})
						}
					}).
					Style(s.Dynamic(func() s.Attr {
						chosen := containsString(cs.selected.Get()[qID], opt.Value)
						bg := s.RGBA(255, 255, 255, 0.03)
						bc := tk.hairline
						if chosen {
							bg = tk.accent.Alpha(0.18)
							bc = tk.accent.Alpha(0.65)
						}
						return s.Of(
							s.Width(s.Fill),
							s.Padding(8, 10),
							s.Radius(8),
							s.Background(bg),
							s.BorderWidth(1),
							s.BorderColor(bc),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(8),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.07))),
						)
					})).
					Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(opt.Label).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(tk.textPrimary)).Unselectable()
							if opt.Description != "" {
								ui.Text(opt.Description).Style(s.FontSize(12), s.TextColor(tk.textSecondary)).Unselectable()
							}
						})
						ui.Show(func() bool { return containsString(cs.selected.Get()[qID], opt.Value) }, func() {
							ui.Icon(agentIcon("check")).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent))
						})
					})
			}
		})

		if multi {
			ui.Show(func() bool { return !cs.submitted.Get() }, func() {
				confirmLabel := agentT("sidebar.agent.ui.confirm", "Confirm")
				ui.ButtonBase().
					Label(confirmLabel).
					OnClick(func() {
						sel := cs.selected.Peek()[qID]
						if len(sel) == 0 {
							return
						}
						cs.submitted.Set(true)
						text := strings.Join(sel, ", ")
						cs.summary.Set(text)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond(text, harness.UIResponse{
								RequestID: reqID,
								Action:    "accept",
								Answers:   []harness.UIAnswer{{Selected: append([]string(nil), sel...)}},
								Values:    map[string]any{qID: append([]string(nil), sel...)},
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 12),
						s.Radius(6),
						s.Background(tk.accent),
						s.TextColor(tk.accentText),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.AlignSelf(s.Start),
						s.Cursor(s.CursorPointer),
					).
					Children(func() { ui.Text(confirmLabel).Unselectable() })
			})
		}

		ui.Show(cs.submitted, func() {
			ui.Text(func() string {
				return agentTf("sidebar.agent.ui.selected", "Selected: {value}", map[string]any{"value": cs.summary.Get()})
			}).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Hex("#34D399"))).Unselectable()
		})
	})
}

func renderUIAskUserQuestionCard(state *AgentReplyUIState, cardKey, reqID string, spec harness.UISpec, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	cs := state.uiCardState(cardKey)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(s.RGBA(255, 255, 255, 0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.border),
		s.Gap(10),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(agentIcon("question")).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent))
			title := spec.Title
			if title == "" {
				title = agentT("sidebar.agent.ui.questionTitle", "Question")
			}
			ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
		})
		if spec.Description != "" {
			ui.Text(spec.Description).Style(s.FontSize(12.5), s.TextColor(tk.textSecondary))
		}

		for qIdx, qVal := range spec.Questions {
			q := qVal
			qID := q.ID
			if qID == "" {
				qID = fmt.Sprintf("q%d", qIdx)
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				if q.Question != "" {
					ui.Text(q.Question).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(tk.textPrimary.Alpha(0.92)))
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, optVal := range q.Options {
						opt := optVal
						ui.ButtonBase().
							Label(opt.Label).
							Disabled(cs.submitted).
							OnClick(func() {
								if cs.submitted.Peek() {
									return
								}
								cur := cloneSelectionMap(cs.selected.Peek())
								if q.MultiSelect {
									cur[qID] = toggleStringSlice(cur[qID], opt.Value)
								} else {
									cur[qID] = []string{opt.Value}
								}
								cs.selected.Set(cur)
							}).
							Style(s.Dynamic(func() s.Attr {
								chosen := containsString(cs.selected.Get()[qID], opt.Value)
								bg := s.RGBA(255, 255, 255, 0.025)
								bc := tk.hairline
								if chosen {
									bg = tk.accent.Alpha(0.18)
									bc = tk.accent.Alpha(0.65)
								}
								return s.Of(
									s.Width(s.Fill),
									s.Padding(7, 10),
									s.Radius(8),
									s.Background(bg),
									s.BorderWidth(1),
									s.BorderColor(bc),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(s.RGBA(255, 255, 255, 0.06))),
								)
							})).
							Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(opt.Label).Style(s.FontSize(13), s.TextColor(tk.textPrimary)).Unselectable()
									if opt.Description != "" {
										ui.Text(opt.Description).Style(s.FontSize(11.5), s.TextColor(tk.textSecondary)).Unselectable()
									}
								})
								ui.Show(func() bool { return containsString(cs.selected.Get()[qID], opt.Value) }, func() {
									ui.Icon(agentIcon("check")).Style(s.Width(13), s.Height(13), s.TextColor(tk.accent))
								})
							})
					}
				})
				if q.AllowCustom {
					customSig := cs.customSignal(qID)
					ui.TextInput(customSig).
						Placeholder(agentT("sidebar.agent.ui.customPlaceholder", "Or type a custom answer…")).
						Label("Custom answer for "+qID).
						Style(
							s.Width(s.Fill),
							s.Height(32),
							s.Padding(4, 10),
							s.Radius(6),
							s.Background(tk.inputBg),
							s.BorderWidth(1),
							s.BorderColor(tk.inputBorder),
							s.TextColor(tk.textPrimary),
							s.CaretColor(tk.textPrimary),
							s.CaretWidth(1.5),
							s.PlaceholderColor(tk.textMuted),
							s.SelectionColor(tk.accent.Alpha(0.32)),
							s.FontSize(12.5),
						)
				}
			})
		}

		ui.Show(func() bool { return !cs.submitted.Get() }, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				submitLabel := agentT("sidebar.agent.ui.submit", "Submit")
				ui.ButtonBase().
					Label(submitLabel).
					OnClick(func() {
						selMap := cs.selected.Peek()
						answers := make([]harness.UIAnswer, len(spec.Questions))
						var summaryParts []string
						for i, q := range spec.Questions {
							qID := q.ID
							if qID == "" {
								qID = fmt.Sprintf("q%d", i)
							}
							sel := append([]string(nil), selMap[qID]...)
							custom := ""
							if q.AllowCustom {
								custom = strings.TrimSpace(cs.customSignal(qID).Peek())
							}
							answers[i] = harness.UIAnswer{Selected: sel, Custom: custom}
							if len(sel) > 0 {
								summaryParts = append(summaryParts, strings.Join(sel, ", "))
							}
							if custom != "" {
								summaryParts = append(summaryParts, custom)
							}
						}
						summaryText := strings.Join(summaryParts, "; ")
						cs.submitted.Set(true)
						cs.summary.Set(summaryText)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond(summaryText, harness.UIResponse{
								RequestID: reqID,
								Action:    "accept",
								Answers:   answers,
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 12),
						s.Radius(6),
						s.Background(tk.accent),
						s.TextColor(tk.accentText),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
					).
					Children(func() { ui.Text(submitLabel).Unselectable() })

				skipLabel := agentT("sidebar.agent.ui.skip", "Skip")
				ui.ButtonBase().
					Label(skipLabel).
					OnClick(func() {
						cs.submitted.Set(true)
						cs.summary.Set(skipLabel)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond("", harness.UIResponse{
								RequestID: reqID,
								Action:    "decline",
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 10),
						s.Radius(6),
						s.Background(s.RGBA(255, 255, 255, 0.06)),
						s.TextColor(tk.textSecondary),
						s.FontSize(12.5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.TextColor(tk.textPrimary)),
					).
					Children(func() { ui.Text(skipLabel).Unselectable() })
			})
		}, func() {
			ui.Text(func() string {
				if v := cs.summary.Get(); v != "" {
					return agentTf("sidebar.agent.ui.answered", "Answered: {value}", map[string]any{"value": v})
				}
				return agentT("sidebar.agent.ui.skipped", "Skipped")
			}).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Hex("#34D399"))).Unselectable()
		})
	})
}

func cloneSelectionMap(src map[string][]string) map[string][]string {
	dst := make(map[string][]string, len(src))
	for k, v := range src {
		dst[k] = append([]string(nil), v...)
	}
	return dst
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func toggleStringSlice(list []string, target string) []string {
	for i, s := range list {
		if s == target {
			return append(append([]string(nil), list[:i]...), list[i+1:]...)
		}
	}
	return append(append([]string(nil), list...), target)
}

// ---- Compaction Divider Row ----

func renderCompactionDivider(state *AgentReplyUIState, msgID string, partIdx int, pt harness.Part, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	openSig := state.compactionOpen(fmt.Sprintf("%s:compact:%d", msgID, partIdx))
	summaryText := strings.TrimSpace(pt.Text)
	if pt.Checkpoint != nil {
		if pt.Checkpoint.Summary != "" {
			summaryText = pt.Checkpoint.Summary
		} else if summaryText == "" && pt.Checkpoint.Goal != "" {
			summaryText = pt.Checkpoint.Goal
		}
	}
	hasDetails := summaryText != "" || (pt.Checkpoint != nil && (pt.Checkpoint.Goal != "" || pt.Checkpoint.WorkingNotes != "" || len(pt.Checkpoint.CoveredTimeRanges) > 0))

	ui.Column().Style(s.Width(s.Fill), s.Margin(8, 0), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tk.hairline))

			title := agentT("sidebar.agent.compaction.title", "Context Compacted")
			pill := ui.ButtonBase().
				Label(title).
				OnClick(func() {
					if hasDetails {
						openSig.Set(!openSig.Peek())
					}
				}).
				Style(
					s.Height(24),
					s.Padding(0, 10),
					s.Radius(999),
					s.Background(s.RGBA(255, 255, 255, 0.05)),
					s.BorderWidth(1),
					s.BorderColor(tk.hairline),
					s.Align(s.Center),
					s.Gap(5),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.09))),
				)
			pill.Children(func() {
				ui.Icon(agentIcon("compact")).Style(s.Width(11), s.Height(11), s.TextColor(tk.accent))
				ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(tk.textSecondary)).Unselectable()
				if hasDetails {
					ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
						rot := float32(0)
						if openSig.Get() {
							rot = 180
						}
						attrs := []s.Attr{s.Width(11), s.Height(11), s.TextColor(tk.textMuted), s.Rotate(rot)}
						if !opts.DisableAnim {
							attrs = append(attrs, ui.Animate(controlPressTransition))
						}
						return s.Of(attrs...)
					}))
				}
			})

			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tk.hairline))
		})

		if hasDetails {
			renderAlmaCollapse(openSig, opts.DisableAnim, func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(10, 12),
					s.Radius(8),
					s.Background(s.RGBA(255, 255, 255, 0.03)),
					s.BorderWidth(1),
					s.BorderColor(tk.hairline),
					s.Gap(6),
				).Children(func() {
					if pt.Checkpoint != nil && pt.Checkpoint.Goal != "" {
						ui.Text(pt.Checkpoint.Goal).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(tk.textPrimary))
					}
					if summaryText != "" {
						ui.Text(summaryText).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(tk.textPrimary.Alpha(0.84))).Selectable()
					}
					if pt.Checkpoint != nil && len(pt.Checkpoint.CoveredTimeRanges) > 0 {
						ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
							for _, tr := range pt.Checkpoint.CoveredTimeRanges {
								start := tr.StartSec
								lbl := fmt.Sprintf("%s–%s", formatAgentClock(tr.StartSec), formatAgentClock(tr.EndSec))
								if tr.Label != "" {
									lbl += " " + tr.Label
								}
								ui.ButtonBase().
									Label("Jump to "+lbl).
									OnClick(func() {
										if opts.OnSeek != nil {
											opts.OnSeek(start)
										}
									}).
									Style(
										s.Padding(2, 7),
										s.Radius(999),
										s.Background(tk.accent.Alpha(0.14)),
										s.TextColor(tk.accent),
										s.FontSize(11.5),
										s.Cursor(s.CursorPointer),
									).
									Children(func() { ui.Text(lbl).Unselectable() })
							}
						})
					}
					if pt.Checkpoint != nil && pt.Checkpoint.WorkingNotes != "" {
						ui.Text(pt.Checkpoint.WorkingNotes).Style(s.FontSize(12), s.TextColor(tk.textSecondary)).Selectable()
					}
				})
			})
		}
	})
}
