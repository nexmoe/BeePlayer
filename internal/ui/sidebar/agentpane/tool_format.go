// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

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
	// The request is retained in history after a decision. Only a pending
	// execution state should show the card or keep the timeline waiting.
	if pt.State == string(harness.ToolPendingApproval) ||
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
	case string(harness.ToolBackground):
		return harness.ToolBackground
	case string(harness.ToolRunning), "approval-responded", "input-streaming", "input-available", "streaming":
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
	name = strings.TrimPrefix(name, "mcp__"+harness.BeePlayerMCPServerID+"__")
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

// Show the result acknowledged by the local memory store. A request or a
// denied change must never imply that anything was saved or removed.
func memoryOutcome(pt harness.Part) string {
	if (pt.ToolName != "remember" && pt.ToolName != "forget") || agentPartStatus(pt) != harness.ToolCompleted {
		return ""
	}
	action, _ := asStringMap(pt.Output)["action"].(string)
	switch action {
	case "created", "updated", "unchanged":
		if pt.ToolName == "remember" {
			return i18n.T("sidebar.agent.memory." + action)
		}
	case "deleted":
		if pt.ToolName == "forget" {
			return i18n.T("sidebar.agent.memory.deleted")
		}
	}
	return ""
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
		if srv == harness.BeePlayerMCPServerID {
			info.Verb = "BeePlayer MCP · " + prettyToolName(tool)
		} else {
			info.Verb = fmt.Sprintf("MCP · %s / %s", srv, tool)
		}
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
			i18n.T("sidebar.agent.tool.usingSkill"),
			i18n.T("sidebar.agent.tool.usedSkill"),
			i18n.T("sidebar.agent.tool.useSkill"),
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
			i18n.T("sidebar.agent.tool.reading"),
			i18n.T("sidebar.agent.tool.readPast"),
			i18n.T("sidebar.agent.tool.read"),
		)
		obj := i18n.T("sidebar.agent.tool.transcript")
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
			i18n.T("sidebar.agent.tool.searching"),
			i18n.T("sidebar.agent.tool.searched"),
			i18n.T("sidebar.agent.tool.search"),
		)
		obj := i18n.T("sidebar.agent.tool.transcript")
		if in != nil {
			if q := truncateRunes(strings.TrimSpace(asString(in["query"])), 60); q != "" {
				obj += " · " + q
			}
		}
		info.Object = obj
	case "list_transcripts":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.listing"),
			i18n.T("sidebar.agent.tool.listed"),
			i18n.T("sidebar.agent.tool.list"),
		)
		info.Object = i18n.T("sidebar.agent.tool.transcripts")
	case "select_transcript":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.selecting"),
			i18n.T("sidebar.agent.tool.selected"),
			i18n.T("sidebar.agent.tool.select"),
		)
		info.Object = i18n.T("sidebar.agent.tool.subtitleTrack")
		if in != nil {
			if sk := strings.TrimSpace(asString(in["sourceKey"])); sk != "" {
				info.Object = sk
			}
		}
	case "get_video_info":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.getting"),
			i18n.T("sidebar.agent.tool.getPast"),
			i18n.T("sidebar.agent.tool.get"),
		)
		info.Object = i18n.T("sidebar.agent.tool.videoInfo")
	case "get_chapters":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.getting"),
			i18n.T("sidebar.agent.tool.getPast"),
			i18n.T("sidebar.agent.tool.get"),
		)
		info.Object = i18n.T("sidebar.agent.tool.chapters")
	case "seek_player":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.seeking"),
			i18n.T("sidebar.agent.tool.seeked"),
			i18n.T("sidebar.agent.tool.seek"),
		)
		if len(info.SeekSecs) > 0 {
			info.Object = formatAgentClock(info.SeekSecs[0])
		}
	case "capture_frames":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.capturing"),
			i18n.T("sidebar.agent.tool.captured"),
			i18n.T("sidebar.agent.tool.capture"),
		)
		if len(info.SeekSecs) > 0 {
			info.Object = formatAgentClock(info.SeekSecs[0])
		} else {
			info.Object = i18n.T("sidebar.agent.tool.frames")
		}
	case "create_clip":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.creatingClip"),
			i18n.T("sidebar.agent.tool.createdClip"),
			i18n.T("sidebar.agent.tool.createClip"),
		)
		if in != nil {
			s0, ok0 := asFloat(in["startSec"])
			s1, ok1 := asFloat(in["endSec"])
			if ok0 && ok1 {
				info.Object = formatAgentClock(s0) + "–" + formatAgentClock(s1)
			} else {
				info.Object = i18n.T("sidebar.agent.tool.clip")
			}
		}
	case "remember", "forget", "recall", "search_conversations":
		info.Verb = memoryOutcome(pt)
		if info.Verb == "" {
			if name == "search_conversations" {
				info.Verb = i18n.T("sidebar.agent.memory.history")
			} else {
				info.Verb = i18n.T("sidebar.agent.memory." + name)
			}
		}
		if name == "remember" {
			info.Object = truncateRunes(asString(in["key"]), 60)
		} else {
			info.Object = truncateRunes(asString(in["query"]), 60)
		}
	case "write_notes":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.updating"),
			i18n.T("sidebar.agent.tool.updated"),
			i18n.T("sidebar.agent.tool.update"),
		)
		info.Object = i18n.T("sidebar.agent.tool.workingNotes")
	case "read_notes":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.reading"),
			i18n.T("sidebar.agent.tool.readPast"),
			i18n.T("sidebar.agent.tool.read"),
		)
		info.Object = i18n.T("sidebar.agent.tool.workingNotes")
	case "read_history":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.reading"),
			i18n.T("sidebar.agent.tool.readPast"),
			i18n.T("sidebar.agent.tool.read"),
		)
		info.Object = i18n.T("sidebar.agent.tool.history")
	case "search_history":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.searching"),
			i18n.T("sidebar.agent.tool.searched"),
			i18n.T("sidebar.agent.tool.search"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["query"])), 60)
		}
		if info.Object == "" {
			info.Object = i18n.T("sidebar.agent.tool.history")
		}
	case "rename_conversation":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.renaming"),
			i18n.T("sidebar.agent.tool.renamed"),
			i18n.T("sidebar.agent.tool.rename"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["title"])), 48)
		}
	case "Read":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.reading"),
			i18n.T("sidebar.agent.tool.readPast"),
			i18n.T("sidebar.agent.tool.read"),
		)
		info.Object = orDots(file)
	case "Glob":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.finding"),
			i18n.T("sidebar.agent.tool.globbed"),
			i18n.T("sidebar.agent.tool.find"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["pattern"])), 64)
		}
	case "Grep":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.searching"),
			i18n.T("sidebar.agent.tool.searched"),
			i18n.T("sidebar.agent.tool.search"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["pattern"])), 64)
		}
	case "WebSearch":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.searchingWeb"),
			i18n.T("sidebar.agent.tool.searchedWeb"),
			i18n.T("sidebar.agent.tool.searchWeb"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["query"])), 64)
		}
	case "WebFetch":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.fetching"),
			i18n.T("sidebar.agent.tool.fetched"),
			i18n.T("sidebar.agent.tool.fetch"),
		)
		if in != nil {
			info.Object = truncateRunes(strings.TrimSpace(asString(in["url"])), 64)
		}
	case "Edit", "MultiEdit":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.editing"),
			i18n.T("sidebar.agent.tool.edited"),
			i18n.T("sidebar.agent.tool.edit"),
		)
		info.Object = orDots(file)
		if name == "Edit" && in != nil {
			info.Minus, info.Plus, info.HasDiff = countStringLines(in["old_string"]), countStringLines(in["new_string"]), true
		}
	case "Write":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.writing"),
			i18n.T("sidebar.agent.tool.wrote"),
			i18n.T("sidebar.agent.tool.write"),
		)
		info.Object = orDots(file)
		if in != nil {
			info.Plus, info.HasDiff = countStringLines(in["content"]), true
		}
	case "bash", "Bash", "run_command", "run_script", "exec", "shell", "terminal":
		info.Verb = pickVerb(
			i18n.T("sidebar.agent.tool.running"),
			i18n.T("sidebar.agent.tool.ran"),
			i18n.T("sidebar.agent.tool.run"),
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
			info.Verb = i18n.T("sidebar.agent.tool.generic")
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
