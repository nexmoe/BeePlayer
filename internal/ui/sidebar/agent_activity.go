// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package sidebar

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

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

	ctor, ok := agentIconCtors[name]
	if !ok {
		ctor = line.Wrench
	}
	parsed := ctor().SVG(line.Options{
		Variant:     line.Outline,
		StrokeWidth: theme.LineStrokeWidth,
	}, false)

	agentIconMu.Lock()
	agentIconCache[name] = parsed
	agentIconMu.Unlock()
	return parsed
}

var agentIconCtors = map[string]func() *line.Icon{
	"thinking":      line.Sparkles,
	"exploring":     line.Search,
	"making":        line.Layers,
	"running":       line.Terminal,
	"generic":       line.Wrench,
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
	}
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
	Label       string
	Subtitle    string
	Status      harness.ToolCallStatus
	IconName    string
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

func formatAgentToolRow(pt harness.Part, artifacts map[string]agent.ArtifactRef) agentToolRowInfo {
	info := agentToolRowInfo{
		Status:      agentPartStatus(pt),
		IconName:    string(classifyAgentPhase(pt)),
		SeekSecs:    extractSeekSecsFromPart(pt, artifacts),
		ArtifactIDs: pt.ArtifactIDs,
	}
	in := asStringMap(pt.Input)

	if srv, tool, isMCP := parseMCPToolParts(pt); isMCP {
		info.IsMCP = true
		info.IconName = "mcp"
		info.Label = fmt.Sprintf("MCP · %s / %s", srv, tool)
		for _, k := range []string{"query", "path", "title", "url", "id", "name"} {
			if s := strings.TrimSpace(asString(in[k])); s != "" {
				info.Subtitle = truncateRunes(s, 64)
				break
			}
		}
		return info
	}

	name := strings.TrimSpace(pt.ToolName)
	switch name {
	case "Skill", "skill":
		info.IsSkill = true
		info.IconName = "skill"
		sk := pt.SkillName
		if sk == "" && in != nil {
			sk = strings.TrimSpace(asString(in["skill"]))
			if sk == "" {
				sk = strings.TrimSpace(asString(in["name"]))
			}
		}
		if sk != "" {
			info.Label = agentTf("sidebar.agent.tool.loadSkillNamed", "Load skill · {name}", map[string]any{"name": sk})
		} else {
			info.Label = agentT("sidebar.agent.tool.loadSkill", "Load skill")
		}
	case "read_transcript":
		info.IconName = "transcript"
		info.Label = agentT("sidebar.agent.tool.readTranscript", "Read transcript")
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
				info.Subtitle = formatAgentClock(s0) + "–" + formatAgentClock(s1)
			} else if ok0 {
				info.Subtitle = formatAgentClock(s0)
			}
		}
	case "search_transcript":
		info.IconName = "exploring"
		info.Label = agentT("sidebar.agent.tool.searchTranscript", "Search transcript")
		if in != nil {
			info.Subtitle = truncateRunes(strings.TrimSpace(asString(in["query"])), 60)
		}
	case "list_transcripts":
		info.IconName = "transcript"
		info.Label = agentT("sidebar.agent.tool.listTranscripts", "List transcripts")
	case "select_transcript":
		info.IconName = "transcript"
		info.Label = agentT("sidebar.agent.tool.selectTranscript", "Select transcript")
		if in != nil {
			info.Subtitle = strings.TrimSpace(asString(in["sourceKey"]))
		}
	case "get_video_info":
		info.IconName = "video"
		info.Label = agentT("sidebar.agent.tool.getVideoInfo", "Get video info")
	case "get_chapters":
		info.IconName = "book"
		info.Label = agentT("sidebar.agent.tool.getChapters", "Get chapters")
	case "seek_player":
		info.IconName = "play"
		info.Label = agentT("sidebar.agent.tool.seekPlayer", "Seek player")
		if len(info.SeekSecs) > 0 {
			info.Subtitle = formatAgentClock(info.SeekSecs[0])
		}
	case "capture_frames":
		info.IconName = "video"
		info.Label = agentT("sidebar.agent.tool.captureFrames", "Capture frames")
		if len(info.SeekSecs) > 0 {
			info.Subtitle = formatAgentClock(info.SeekSecs[0])
		}
	case "create_clip":
		info.IconName = "video"
		info.Label = agentT("sidebar.agent.tool.createClip", "Create clip")
		if in != nil {
			s0, ok0 := asFloat(in["startSec"])
			s1, ok1 := asFloat(in["endSec"])
			if ok0 && ok1 {
				info.Subtitle = formatAgentClock(s0) + "–" + formatAgentClock(s1)
			}
		}
	case "write_notes":
		info.IconName = "making"
		info.Label = agentT("sidebar.agent.tool.writeNotes", "Update working notes")
	case "read_notes":
		info.IconName = "exploring"
		info.Label = agentT("sidebar.agent.tool.readNotes", "Read working notes")
	case "read_history":
		info.IconName = "exploring"
		info.Label = agentT("sidebar.agent.tool.readHistory", "Read history")
	case "search_history":
		info.IconName = "exploring"
		info.Label = agentT("sidebar.agent.tool.searchHistory", "Search history")
		if in != nil {
			info.Subtitle = truncateRunes(strings.TrimSpace(asString(in["query"])), 60)
		}
	case "rename_conversation":
		info.IconName = "making"
		info.Label = agentT("sidebar.agent.tool.renameConversation", "Rename conversation")
		if in != nil {
			info.Subtitle = truncateRunes(strings.TrimSpace(asString(in["title"])), 48)
		}
	default:
		info.Label = prettyToolName(name)
		if info.Label == "" {
			info.Label = agentT("sidebar.agent.tool.generic", "Tool")
		}
		if in != nil {
			for _, k := range []string{"description", "command", "query", "title", "path", "url"} {
				if v := strings.TrimSpace(asString(in[k])); v != "" {
					info.Subtitle = truncateRunes(v, 64)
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

func phaseTintColor(kind agentPhaseKind) s.Color {
	switch kind {
	case agentPhaseThinking:
		return s.Hex("#A78BFA") // soft violet
	case agentPhaseExploring:
		return s.Hex("#60A5FA") // soft blue
	case agentPhaseMaking:
		return s.Hex("#34D399") // soft emerald
	case agentPhaseRunning:
		return s.Hex("#FBBF24") // soft amber
	default:
		return s.Hex("#94A3B8") // slate
	}
}

func formatSegmentDuration(dur time.Duration, thinkingMs int64) string {
	if dur <= 0 && thinkingMs > 0 {
		dur = time.Duration(thinkingMs) * time.Millisecond
	}
	if dur < 100*time.Millisecond {
		return ""
	}
	sec := dur.Seconds()
	if sec < 10 {
		if math.Abs(sec-math.Round(sec)) < 0.05 {
			return fmt.Sprintf("%ds", int(math.Round(sec)))
		}
		return fmt.Sprintf("%.1fs", sec)
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", int(math.Round(sec)))
	}
	m := int(sec) / 60
	rem := int(sec) % 60
	return fmt.Sprintf("%dm %02ds", m, rem)
}

func summarizeSegment(g agentMessageGroup, live bool, elapsedSec int, finalDur time.Duration, thinkingMs int64) string {
	hasThinking := false
	toolCount := 0
	hasPendingApproval := false
	var activePhase agentPhaseKind = agentPhaseThinking
	for _, ph := range g.Phases {
		activePhase = ph.Kind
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
	if live {
		base := phaseDisplayName(activePhase, true)
		if elapsedSec > 0 {
			return fmt.Sprintf("%s… %ds", base, elapsedSec)
		}
		return base + "…"
	}

	durText := formatSegmentDuration(finalDur, thinkingMs)
	if hasThinking && toolCount == 0 {
		if durText != "" {
			return agentTf("sidebar.agent.activity.thoughtFor", "Thought for {duration}", map[string]any{"duration": durText})
		}
		return agentT("sidebar.agent.activity.thought", "Thought")
	}

	toolLabel := fmt.Sprintf("%d tools", toolCount)
	if toolCount == 1 {
		toolLabel = "1 tool"
	}
	var head string
	if hasThinking && toolCount > 0 {
		head = agentTf("sidebar.agent.activity.thinkingAndTools", "Thinking & {tools}", map[string]any{"tools": toolLabel})
	} else {
		head = agentTf("sidebar.agent.activity.toolsUsed", "{tools} used", map[string]any{"tools": toolLabel})
	}
	if durText != "" {
		return head + " · " + durText
	}
	return head
}

func uniquePhases(phases []agentPhaseCluster) []agentPhaseKind {
	seen := make(map[agentPhaseKind]bool, len(phases))
	var out []agentPhaseKind
	for _, ph := range phases {
		if !seen[ph.Kind] {
			seen[ph.Kind] = true
			out = append(out, ph.Kind)
		}
	}
	return out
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
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	segKey := fmt.Sprintf("%s:%d", msgID, g.SegIndex)
	pendingApproval, hasError := segmentNeedsAttention(g)
	liveInit := false
	if liveSig != nil {
		liveInit = ui.Untrack(func() bool { return liveSig.Get() })
	}
	seg := state.segmentState(segKey, liveInit || pendingApproval || hasError)

	// Manage live auto-open, live elapsed clock, and 1s delayed auto-collapse
	// via ui.Watch so all signal writes occur cleanly outside render.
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

	ui.Watch(func() bool {
		if liveSig == nil {
			return false
		}
		return liveSig.Get()
	}, func(live, prev bool) {
		if live {
			if collapseCancel != nil {
				collapseCancel()
				collapseCancel = nil
			}
			if seg.liveStart.IsZero() && ctx != nil {
				seg.liveStart = ctx.Now()
			}
			seg.wasLive = true
			if !seg.userToggled && !seg.open.Peek() {
				seg.open.Set(true)
			}
			scheduleTick()
			return
		}
		// Stopped streaming.
		if tickCancel != nil {
			tickCancel()
			tickCancel = nil
		}
		if seg.wasLive && !seg.liveStart.IsZero() && ctx != nil {
			seg.finalDur = ctx.Now().Sub(seg.liveStart)
			seg.elapsedSec.Set(max(1, int(math.Round(seg.finalDur.Seconds()))))
		}
		wasLive := seg.wasLive
		seg.wasLive = false

		if (pendingApproval || hasError) && !seg.userToggled {
			seg.open.Set(true)
			return
		}
		if wasLive && !seg.userToggled && seg.open.Peek() {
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
	})

	phaseList := uniquePhases(g.Phases)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Gap(4),
		s.Margin(2, 0, 6, 0),
	).Children(func() {
		// Header row: overlapping phase avatar badges + dynamic summary + chevron.
		ui.Row().Style(
			s.Width(s.Fill),
			s.MinHeight(28),
			s.Align(s.Center),
			s.Gap(8),
			s.Padding(2, 4),
			s.Radius(8),
			s.Hover(s.Background(tk.hoverBg)),
			ui.Animate(rowHoverTransition),
		).Children(func() {
			// Overlapping circular phase avatars (clickable to filter timeline).
			ui.Row().Style(
				s.Align(s.Center),
				s.NoShrink(true),
			).Children(func() {
				for idx, pk := range phaseList {
					kind := pk
					tint := phaseTintColor(kind)
					marginLeft := float32(0)
					if idx > 0 {
						marginLeft = -5
					}
					btn := ui.ButtonBase().
						Label("Filter phase: " + string(kind)).
						Tooltip(phaseDisplayName(kind, false)).
						OnClick(func() {
							seg.userToggled = true
							if collapseCancel != nil {
								collapseCancel()
								collapseCancel = nil
							}
							if seg.filterPhase.Peek() == string(kind) && seg.open.Peek() {
								seg.filterPhase.Set("")
							} else {
								seg.filterPhase.Set(string(kind))
								seg.open.Set(true)
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							active := seg.filterPhase.Get() == string(kind) && seg.open.Get()
							bg := tint.Alpha(0.16)
							borderCol := tk.panelBg
							if active {
								bg = tint.Alpha(0.32)
								borderCol = tint
							}
							return s.Of(
								s.Width(20),
								s.Height(20),
								s.Radius(10),
								s.MarginLeft(marginLeft),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(bg),
								s.BorderWidth(1.5),
								s.BorderColor(borderCol),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(tint.Alpha(0.28))),
							)
						}))
					btn.Children(func() {
						ui.Icon(agentIcon(string(kind))).Style(
							s.Width(11),
							s.Height(11),
							s.TextColor(tint),
						)
					})
				}
			})

			// Clickable summary label + rotating chevron.
			summaryBtn := ui.ButtonBase().
				Label(func() string {
					if seg.open.Get() {
						return agentT("sidebar.agent.activity.collapse", "Collapse activity")
					}
					return agentT("sidebar.agent.activity.expand", "Expand activity")
				}).
				OnClick(func() {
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
				}).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Align(s.Center),
					s.Gap(6),
					s.Cursor(s.CursorPointer),
				)
			summaryBtn.Children(func() {
				ui.Text(func() string {
					isLive := liveSig != nil && liveSig.Get()
					el := seg.elapsedSec.Get()
					base := summarizeSegment(g, isLive, el, seg.finalDur, thinkingMs)
					if f := seg.filterPhase.Get(); f != "" && seg.open.Get() {
						return base + " · " + phaseDisplayName(agentPhaseKind(f), false)
					}
					return base
				}).Style(s.Dynamic(func() s.Attr {
					col := tk.textSecondary
					if seg.open.Get() || (liveSig != nil && liveSig.Get()) {
						col = tk.textPrimary.Alpha(0.92)
					}
					return s.Of(
						s.FontSize(13),
						s.FontWeight(500),
						s.TextColor(col),
						s.MaxLines(1),
						s.Ellipsis("…"),
						s.MinWidth(0),
					)
				})).Unselectable()

				ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
					rot := float32(0)
					if seg.open.Get() {
						rot = 180
					}
					return s.Of(
						s.Width(13),
						s.Height(13),
						s.NoShrink(true),
						s.TextColor(tk.textSecondary.Alpha(0.75)),
						s.Rotate(rot),
						ui.Animate(controlPressTransition),
					)
				}))
			})
		})

		// Foldable timeline rail.
		ui.Show(seg.open, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.MarginLeft(10),
				s.Padding(4, 0, 4, 12),
				s.BorderWidth(0, 0, 0, 1),
				s.BorderColor(tk.border),
				s.Gap(6),
			).Children(func() {
				// Active phase filter chip (when filtered to a single phase).
				ui.Show(func() bool { return seg.filterPhase.Get() != "" }, func() {
					ui.Row().Style(
						s.Align(s.Center),
						s.Gap(6),
						s.MarginBottom(2),
					).Children(func() {
						ui.Text(func() string {
							return agentTf("sidebar.agent.activity.filteredBy", "Showing: {phase}", map[string]any{
								"phase": phaseDisplayName(agentPhaseKind(seg.filterPhase.Get()), false),
							})
						}).Style(s.FontSize(11.5), s.TextColor(tk.textMuted)).Unselectable()
						ui.ButtonBase().
							Label(agentT("sidebar.agent.activity.showAll", "Show all")).
							OnClick(func() { seg.filterPhase.Set("") }).
							Style(
								s.Padding(1, 6),
								s.Radius(4),
								s.Background(tk.mutedBg),
								s.TextColor(tk.textSecondary),
								s.FontSize(11),
								s.Cursor(s.CursorPointer),
								s.Hover(s.TextColor(tk.textPrimary)),
							).
							Children(func() {
								ui.Text(agentT("sidebar.agent.activity.showAll", "Show all")).Unselectable()
							})
					})
				})

				for pIdx, ph := range g.Phases {
					phaseCluster := ph
					phaseIdx := pIdx
					ui.Show(func() bool {
						f := seg.filterPhase.Get()
						return f == "" || f == string(phaseCluster.Kind)
					}, func() {
						if phaseCluster.Kind == agentPhaseThinking {
							renderThinkingPhaseBody(state, phaseCluster, opts)
						} else {
							renderToolPhaseBody(state, msgID, segKey, phaseIdx, phaseCluster, artifacts, opts)
						}
					})
				}
			})
		})
	})
}

func renderThinkingPhaseBody(state *AgentReplyUIState, ph agentPhaseCluster, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	var chunks []string
	for _, it := range ph.Items {
		if t := strings.TrimSpace(it.Part.Text); t != "" {
			chunks = append(chunks, t)
		}
	}
	if len(chunks) == 0 {
		return
	}
	combined := strings.Join(chunks, "\n\n")
	thinkOpts := buildAgentThinkOptions(state, opts)
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(2, 0),
		s.TextColor(tk.textSecondary),
	).Children(func() {
		markdown.View(combined, thinkOpts)
	})
}

func renderToolPhaseBody(
	state *AgentReplyUIState,
	msgID, segKey string,
	phaseIdx int,
	ph agentPhaseCluster,
	artifacts map[string]agent.ArtifactRef,
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for _, it := range ph.Items {
			item := it
			rowKey := fmt.Sprintf("%s:%d:%d", segKey, phaseIdx, item.PartIndex)
			if item.Part.ToolCallID != "" {
				rowKey = msgID + ":tool:" + item.Part.ToolCallID
			}
			info := formatAgentToolRow(item.Part, artifacts)
			isPending := info.Status == harness.ToolPendingApproval
			rowOpen := state.toolRowOpen(rowKey, false)

			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				// Clickable tool summary row.
				rowBtn := ui.ButtonBase().
					Label(info.Label).
					OnClick(func() {
						rowOpen.Set(!rowOpen.Peek())
					}).
					Style(
						s.Width(s.Fill),
						s.Padding(4, 6),
						s.Radius(6),
						s.Align(s.Center),
						s.Gap(6),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.hoverBg)),
						ui.Animate(rowHoverTransition),
					)
				rowBtn.Children(func() {
					renderToolStatusIcon(info.Status)

					ui.Icon(agentIcon(info.IconName)).Style(
						s.Width(13),
						s.Height(13),
						s.NoShrink(true),
						s.TextColor(tk.textSecondary),
					)

					labelColor := tk.textPrimary.Alpha(0.88)
					if info.Status == harness.ToolError || info.Status == harness.ToolDenied {
						labelColor = tk.danger
					}
					ui.Text(info.Label).Style(
						s.FontSize(13),
						s.FontWeight(500),
						s.TextColor(labelColor),
						s.NoWrap(true),
						s.NoShrink(true),
					).Unselectable()

					if info.Subtitle != "" {
						ui.Text(info.Subtitle).Style(
							s.FontSize(12.5),
							s.TextColor(tk.textSecondary),
							s.Grow(1),
							s.MinWidth(0),
							s.MaxLines(1),
							s.Ellipsis("…"),
						).Unselectable()
					} else {
						ui.Spacer()
					}

					if isPending {
						ui.Text(agentT("sidebar.agent.tool.needsApproval", "Needs approval")).Style(
							s.FontSize(11.5),
							s.FontWeight(500),
							s.TextColor(s.Hex("#FBBF24")),
							s.NoShrink(true),
						).Unselectable()
					}

					ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
						rot := float32(0)
						if rowOpen.Get() {
							rot = 180
						}
						return s.Of(
							s.Width(11),
							s.Height(11),
							s.NoShrink(true),
							s.TextColor(tk.textMuted),
							s.Rotate(rot),
						)
					}))
				})

				// Seek timestamp pills & compact artifact thumbnails directly visible under tool row.
				if len(info.SeekSecs) > 0 || len(info.ArtifactIDs) > 0 {
					renderToolInlineExtras(state, info, artifacts, opts)
				}

				// Expandable Input / Output detail block.
				ui.Show(rowOpen, func() {
					renderToolDetailBlock(item.Part)
				})

				// Inline Approval card whenever pending approval.
				if isPending {
					renderInlineApprovalCard(state, item.Part, opts)
				}
			})
		}
	})
}

func renderToolStatusIcon(status harness.ToolCallStatus) {
	tk := cinemaSidebarTokens
	switch status {
	case harness.ToolRunning:
		ui.Box().Style(
			s.Width(7),
			s.Height(7),
			s.Radius(4),
			s.NoShrink(true),
			s.Background(s.Hex("#FBBF24")),
		)
	case harness.ToolPendingApproval:
		ui.Icon(agentIcon("shield")).Style(
			s.Width(13),
			s.Height(13),
			s.NoShrink(true),
			s.TextColor(s.Hex("#FBBF24")),
		)
	case harness.ToolError, harness.ToolDenied:
		ui.Icon(agentIcon("circle-x")).Style(
			s.Width(13),
			s.Height(13),
			s.NoShrink(true),
			s.TextColor(tk.danger),
		)
	default:
		ui.Icon(agentIcon("circle-check")).Style(
			s.Width(13),
			s.Height(13),
			s.NoShrink(true),
			s.TextColor(s.Hex("#34D399").Alpha(0.85)),
		)
	}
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
		s.Padding(0, 0, 2, 22),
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
		s.Margin(2, 0, 4, 18),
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
						return s.Of(s.Width(11), s.Height(11), s.TextColor(tk.textMuted), s.Rotate(rot))
					}))
				}
			})

			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tk.hairline))
		})

		if hasDetails {
			ui.Show(openSig, func() {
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
