// Adapted from Alma desktop-native/internal/app/{messages_activity,messages_tool_task,n1_messages,w5_reasoning}.go.
// Copyright (c) 2025-2026 yetone (MIT License).
package agentpane

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func presentationGroups(m harness.Message, run *harness.Run, streaming bool) []agentMessageGroup {
	parts := effectiveMessageParts(m)
	var status harness.RunStatus
	if run != nil {
		status = run.Status
	}
	if i := harness.AnswerIndex(m, streaming, status); i >= 0 {
		parts = slices.Clone(parts)
		parts[i].Type = harness.PartText
	}
	return deriveMessageGroups(parts)
}

func adjacentProse(a, b harness.Part) bool {
	if a.Type != harness.PartText || b.Type != harness.PartText || a.ParentToolCallID != b.ParentToolCallID || a.State == "answer" || b.State == "answer" {
		return false
	}
	return outputPhase(a) == outputPhase(b)
}

func outputPhase(pt harness.Part) string {
	if !bytes.Contains(pt.ProviderMetadata, []byte(`"phase"`)) {
		return ""
	}
	var meta map[string]struct {
		Phase string `json:"phase"`
	}
	if json.Unmarshal(pt.ProviderMetadata, &meta) != nil {
		return ""
	}
	for _, item := range meta {
		if item.Phase != "" {
			return item.Phase
		}
	}
	return ""
}

func fileArtifactID(p harness.Part) string {
	if len(p.ArtifactIDs) > 0 {
		return p.ArtifactIDs[0]
	}
	if id, ok := strings.CutPrefix(p.URL, "artifact://"); ok {
		return id
	}
	return p.ToolCallID
}

// Inline files are drawn at their original position, including a draft
// inside the reasoning panel. They must not reappear as loose attachments.
func unclaimedArtifacts(in []agent.ArtifactRef, parts []harness.Part) []agent.ArtifactRef {
	if len(in) == 0 {
		return in
	}
	var claimed map[string]bool
	for _, p := range parts {
		if !isImageFilePart(p) {
			continue
		}
		if id := fileArtifactID(p); id != "" {
			if claimed == nil {
				claimed = make(map[string]bool)
			}
			claimed[id] = true
		}
	}
	if len(claimed) == 0 {
		return in
	}
	return slices.DeleteFunc(slices.Clone(in), func(a agent.ArtifactRef) bool { return claimed[a.ID] })
}

func isTask(p harness.Part) bool {
	return p.ToolName == "Task" || p.ToolName == "Agent" || p.ToolName == "TaskOutput"
}

// msgAcpChildren, indexed once per reply. Keep orphaned and cyclic
// notifications in the main timeline instead of losing their contents.
func taskChildren(parts []harness.Part) (map[int]string, map[string][]harness.Part) {
	var parents map[string]string
	for _, p := range parts {
		if p.Type == harness.PartToolCall && p.ToolCallID != "" && isTask(p) {
			if parents == nil {
				parents = map[string]string{}
			}
			parents[p.ToolCallID] = p.ParentToolCallID
		}
	}
	if parents == nil {
		return nil, nil
	}
	owners := map[int]string{}
	children := map[string][]harness.Part{}
	tools := map[string]string{}
	for _, p := range parts {
		if p.Type == harness.PartToolCall {
			tools[p.ToolCallID] = p.ParentToolCallID
		}
	}
	for i, p := range parts {
		parent := p.ParentToolCallID
		switch p.Type {
		case harness.PartToolResult:
			if id, ok := tools[p.ToolCallID]; ok {
				parent = id
			}
		case harness.PartText, harness.PartReasoning, harness.PartToolCall:
		default:
			continue
		}
		if _, ok := parents[parent]; !ok {
			continue
		}
		// Pass through descendants to the outer card. Its own projection
		// handles the next nesting level. Bound malformed parent chains.
		root := parent
		for depth := 0; depth <= 16; depth++ {
			next := parents[root]
			if _, ok := parents[next]; !ok {
				owners[i] = root
				children[root] = append(children[root], p)
				break
			}
			root = next
		}
	}
	return owners, children
}
