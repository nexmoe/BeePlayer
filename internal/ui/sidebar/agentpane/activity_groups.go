// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"cmp"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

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
	agentGroupTask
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
	Preview   *harness.Part  // first of two or more images after thinking
	Children  []harness.Part // Task transcript, only shown inside its card
}

var (
	agentExploringToolSet = map[string]bool{
		"get_video_info":       true,
		"list_transcripts":     true,
		"select_transcript":    true,
		"read_transcript":      true,
		"search_transcript":    true,
		"read_history":         true,
		"search_history":       true,
		"recall":               true,
		"search_conversations": true,
		"Skill":                true,
		"skill":                true,
		"get_chapters":         true,
		"read_notes":           true,
		"select_video":         true,
	}
	agentMakingToolSet = map[string]bool{
		"capture_frames":      true,
		"create_clip":         true,
		"write_notes":         true,
		"remember":            true,
		"forget":              true,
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
	return w5IsImagePart(&pt)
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

	owners, children := taskChildren(parts)
	var groups []agentMessageGroup
	openIdx := -1
	segCount := 0
	joinedThrough := -1
	flush := func() { openIdx = -1 }

	for i, pt := range parts {
		if i <= joinedThrough || consumedResult[i] || owners[i] != "" {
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

		// Alma messages_activity.go, messages_tool_task.go and w5_reasoning.go.
		// A Task owns its child transcript. A thinking block followed by
		// several pictures owns the draft, leaving the final pictures visible.
		if pt.Type == harness.PartToolCall && isTask(pt) {
			flush()
			groups = append(groups, agentMessageGroup{Kind: agentGroupTask, PartIndex: i, Part: pt, Children: children[pt.ToolCallID]})
			continue
		}
		if pt.Type == harness.PartReasoning && i+2 < len(parts) && isImageFilePart(parts[i+1]) && isImageFilePart(parts[i+2]) {
			flush()
			groups = append(groups, agentMessageGroup{Kind: agentGroupActivity, SegIndex: segCount, PartIndex: i, Preview: &parts[i+1], Phases: []agentPhaseCluster{{Kind: agentPhaseThinking, Items: []agentActivityItem{{PartIndex: i, Part: pt}}}}})
			segCount++
			continue
		}
		if n := len(groups); n > 0 && groups[n-1].Preview != nil && groups[n-1].PartIndex+1 == i {
			continue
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
			// A Responses item boundary can fall mid-table, link or fence.
			// Only coalesce adjacent prose in the same phase. Preserve the
			// first index so the live Markdown view never remounts on append.
			if i+1 < len(parts) && adjacentProse(pt, parts[i+1]) {
				var joined strings.Builder
				joined.WriteString(pt.Text)
				joinedThrough = i + 1
				joined.WriteString(parts[joinedThrough].Text)
				for joinedThrough+1 < len(parts) && adjacentProse(parts[joinedThrough], parts[joinedThrough+1]) {
					joinedThrough++
					joined.WriteString(parts[joinedThrough].Text)
				}
				pt.Text = joined.String()
			}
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
			return i18n.T("sidebar.agent.phase.thinking")
		}
		return i18n.T("sidebar.agent.phase.thought")
	case agentPhaseExploring:
		if live {
			return i18n.T("sidebar.agent.phase.exploring")
		}
		return i18n.T("sidebar.agent.phase.explored")
	case agentPhaseMaking:
		if live {
			return i18n.T("sidebar.agent.phase.making")
		}
		return i18n.T("sidebar.agent.phase.made")
	case agentPhaseRunning:
		if live {
			return i18n.T("sidebar.agent.phase.running")
		}
		return i18n.T("sidebar.agent.phase.ran")
	default:
		if live {
			return i18n.T("sidebar.agent.phase.working")
		}
		return i18n.T("sidebar.agent.phase.worked")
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
			return i18n.T("sidebar.agent.activity.waitingApproval"), r.Object
		}
	}
	switch ph.kindOrDefault() {
	case agentPhaseThinking:
		return i18n.T("sidebar.agent.phase.thinking") + "…", ""
	case agentPhaseExploring:
		if n == 1 {
			r := formatAgentToolRow(ph.Items[0].Part, artifacts)
			return r.Verb, r.Object
		}
		return i18n.T("sidebar.agent.phase.exploring"), i18n.Tf("sidebar.agent.activity.places", map[string]any{"count": n})
	case agentPhaseMaking:
		if n == 1 {
			r := formatAgentToolRow(ph.Items[0].Part, artifacts)
			return r.Verb, r.Object
		}
		return i18n.T("sidebar.agent.phase.making"), i18n.Tf("sidebar.agent.activity.items", map[string]any{"count": n})
	case agentPhaseRunning:
		if n == 1 {
			r := formatAgentToolRow(ph.Items[0].Part, artifacts)
			return r.Verb, r.Object
		}
		return i18n.T("sidebar.agent.phase.running"), i18n.Tf("sidebar.agent.activity.commands", map[string]any{"count": n})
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
			return i18n.T("sidebar.agent.tool.using"), nm
		}
		return i18n.T("sidebar.agent.phase.working"), i18n.Tf("sidebar.agent.activity.steps", map[string]any{"count": n})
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
	var changes []string
	hasPendingApproval := false
	for _, ph := range g.Phases {
		if ph.Kind == agentPhaseThinking {
			hasThinking = true
			continue
		}
		for _, it := range ph.Items {
			toolCount++
			if outcome := memoryOutcome(it.Part); outcome != "" && !slices.Contains(changes, outcome) {
				changes = append(changes, outcome)
			}
			if agentPartStatus(it.Part) == harness.ToolPendingApproval {
				hasPendingApproval = true
			}
		}
	}

	if hasPendingApproval {
		return i18n.T("sidebar.agent.activity.waitingApproval")
	}
	if len(changes) > 0 {
		label := strings.Join(changes, " · ")
		if toolCount > 1 {
			label += " · " + i18n.Tf("sidebar.agent.activity.toolCount", map[string]any{"count": toolCount})
		}
		return label
	}
	if hasThinking && toolCount == 0 {
		durText := formatSegmentDuration(finalDur, thinkingMs)
		if durText != "" {
			return i18n.Tf("sidebar.agent.activity.thoughtFor", map[string]any{"duration": durText})
		}
		return i18n.T("sidebar.agent.activity.thought")
	}

	toolLabel := i18n.Tf("sidebar.agent.activity.toolCount", map[string]any{"count": toolCount})
	if hasThinking && toolCount > 0 {
		return i18n.Tf("sidebar.agent.activity.thinkingAndTools", map[string]any{"tools": toolLabel})
	}
	return i18n.Tf("sidebar.agent.activity.toolsUsed", map[string]any{"tools": toolLabel})
}

// Two approvals can arrive in one UI frame without an intervening idle state.
func latestPendingApproval(g agentMessageGroup) string {
	for _, ph := range slices.Backward(g.Phases) {
		for _, it := range slices.Backward(ph.Items) {
			if agentPartStatus(it.Part) == harness.ToolPendingApproval {
				return cmp.Or(it.Part.RequestID, it.Part.ToolCallID, "pending")
			}
		}
	}
	return ""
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
		a.ParentToolCallID == b.ParentToolCallID &&
		a.RequestID == b.RequestID &&
		reflect.DeepEqual(a.UISpec, b.UISpec) &&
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
	if !reflect.DeepEqual(a.Preview, b.Preview) || a.Kind != b.Kind || a.SegIndex != b.SegIndex || a.PartIndex != b.PartIndex || len(a.Phases) != len(b.Phases) {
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
