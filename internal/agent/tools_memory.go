package agent

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/nexmoe/BeePlayer/internal/harness"
)

type memoryArgs struct {
	Notes                                               *string
	MessageID, ToolCallID, Query, Title, Name, Resource string
	Offset, Limit                                       int
}

func memoryTool(name, desc string, props object, required []string) harness.Tool {
	return harness.Tool{ToolDef: definition(name, desc, props, required),
		Execute: func(ctx context.Context, tc harness.ToolContext, raw json.RawMessage) (harness.ToolOutput, error) {
			var a memoryArgs
			if err := json.Unmarshal(raw, &a); err != nil || a.Offset < 0 || a.Limit < 0 {
				return invalid("invalid arguments")
			}
			switch name {
			case "read_history", "search_history":
				return history(ctx, tc, a, name == "search_history")
			case "write_notes":
				if a.Notes == nil || len(*a.Notes) > 8192 {
					return invalid("expected notes within 8192 bytes")
				}
				tc.WriteNotes(*a.Notes)
				return output(object{"saved": true})
			case "read_notes":
				return output(object{"notes": tc.Notes()})
			case "rename_conversation":
				title := strings.TrimSpace(a.Title)
				if title == "" || utf8.RuneCountInString(title) > 160 {
					return invalid("expected a title up to 160 characters")
				}
				if err := tc.Service.RenameThread(ctx, tc.ThreadID, title); err != nil {
					return harness.ToolOutput{}, err
				}
				return output(object{"title": title})
			case "Skill":
				text, err := tc.Service.ReadSkill(ctx, a.Name, a.Resource, tc.Locale)
				if err != nil {
					return harness.ToolOutput{}, err
				}
				if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
					return invalid("expected a text resource")
				}
				return harness.ToolOutput{Text: bounded(text, 64000)}, nil
			case "AskUserQuestion", "show_ui":
				var spec harness.UISpec
				if json.Unmarshal(raw, &spec) != nil || len(raw) > 64<<10 || len(spec.Questions) > 12 {
					return invalid("invalid interactive card")
				}
				if name == "AskUserQuestion" {
					spec.Type = "question"
					if len(spec.Questions) == 0 {
						return invalid("questions required")
					}
				}
				if spec.Type == "" {
					return invalid("card type required")
				}
				for _, q := range spec.Questions {
					if strings.TrimSpace(q.Question) == "" || len(q.Options) > 32 {
						return invalid("invalid question")
					}
				}
				return harness.ToolOutput{UISpec: &spec}, nil
			}
			return invalid("unknown tool")
		}}
}

func history(ctx context.Context, tc harness.ToolContext, a memoryArgs, search bool) (harness.ToolOutput, error) {
	th, err := tc.Service.GetThread(ctx, tc.ThreadID)
	if err != nil {
		return harness.ToolOutput{}, err
	}
	messages := harness.ContextBranchMessages(&th)
	query := strings.ToLower(strings.TrimSpace(a.Query))
	if search && (query == "" || len(query) > 512) {
		return invalid("expected a short search query")
	}
	if a.MessageID != "" || a.ToolCallID != "" {
		for i := len(messages) - 1; i >= 0; i-- {
			m := messages[i]
			if a.MessageID != "" && m.ID != a.MessageID {
				continue
			}
			text := m.Text
			if a.ToolCallID != "" {
				found := false
				for _, part := range m.Parts {
					if part.Type == harness.PartToolResult && part.ToolCallID == a.ToolCallID {
						text = stringify(part.Output)
						found = true
						break
					}
				}
				if !found {
					continue
				}
			} else if len(m.Parts) > 0 {
				text = stringify(m.Parts)
			}
			chars := []rune(text)
			start, end := page(len(chars), a.Offset, a.Limit, 12000)
			result := paged("content", string(chars[start:end]), len(chars), end)
			result["messageId"] = m.ID
			return output(result)
		}
		return invalid("history item not found on this branch")
	}
	items := []object{}
	total := 0
	_, limit := page(20, 0, a.Limit, 20)
	for _, m := range messages {
		if m.ID == th.LeafID && m.Text == "" {
			continue
		}
		snippet := m.Text
		if search {
			text := strings.ToLower(snippet)
			idx := strings.Index(text, query)
			if idx < 0 {
				continue
			}
			start := max(0, utf8.RuneCountInString(text[:idx])-120)
			snippet = string([]rune(snippet)[start:])
		}
		total++
		if total <= a.Offset || len(items) >= limit {
			continue
		}
		var ids []string
		for _, p := range m.Parts {
			if p.Type == harness.PartToolResult {
				ids = append(ids, p.ToolCallID)
			}
		}
		items = append(items, object{"messageId": m.ID, "role": m.Role, "text": bounded(snippet, 600), "toolCallIds": ids})
	}
	return output(paged("messages", items, total, min(a.Offset, total)+len(items)))
}

func memoryTools() []harness.Tool {
	option := object{"type": "object", "properties": object{"value": str, "label": str, "description": str}, "required": []string{"value", "label"}}
	question := object{"type": "object", "properties": object{"id": str, "question": str, "options": object{"type": "array", "items": option}, "multiSelect": object{"type": "boolean"}, "allowCustom": object{"type": "boolean"}}, "required": []string{"question"}}
	questions := object{"type": "array", "items": question}
	return []harness.Tool{
		memoryTool("read_history", "Page through this branch. Recover a cleared result with messageId and toolCallId. For a single item offset and limit count characters.", object{"messageId": str, "toolCallId": str, "offset": integer, "limit": integer}, nil),
		memoryTool("search_history", "Search conversation messages for a case-insensitive literal substring.", object{"query": str, "offset": integer, "limit": integer}, []string{"query"}),
		memoryTool("read_notes", "Read working notes carried forward on this branch.", nil, nil),
		memoryTool("write_notes", "Replace working notes for this branch (8192 byte limit).", object{"notes": str}, []string{"notes"}),
		memoryTool("rename_conversation", "Set or change the current BeePlayer chat's session title (1–160 characters). Use the user's exact wording when they specify a title.", object{"title": str}, []string{"title"}),
		memoryTool("Skill", "Load a listed skill by name or read its relative text resource.", object{"name": str, "resource": str}, []string{"name"}),
		memoryTool("AskUserQuestion", "Ask the viewer one or more structured questions and wait for their answers.", object{"title": str, "description": str, "questions": questions}, []string{"questions"}),
		memoryTool("show_ui", "Show an interactive card and return the viewer's action and values.", object{"type": str, "title": str, "description": str, "schema": object{"type": "object"}, "questions": questions}, []string{"type"}),
	}
}
