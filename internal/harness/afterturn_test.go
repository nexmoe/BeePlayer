// Surface: SQLite, streamed chat completions and the on-disk skills library.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func chatText(w http.ResponseWriter, content string) {
	chatFrame(w, jsonText(map[string]string{"role": "assistant", "content": content}), `"stop"`)
}
func TestConversationSkillExtraction(t *testing.T) {
	for _, auto := range []bool{false, true} {
		t.Run(fmt.Sprintf("user extracts a reusable workflow with automatic save %t", auto), func(t *testing.T) {
			// Given a real three-step task and a separate analysis and author response.
			var calls, analysis atomic.Int32
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				switch {
				case strings.Contains(body, "skill extraction analyst"):
					analysis.Add(1)
					if strings.Contains(body, `"tools":`) || !strings.Contains(body, "lookup") {
						t.Error("unexpected skill analysis request")
					}
					chatText(w, `{"worthy":true,"skillName":"watch-plan","skillDescription":"Plan movie night"}`)
				case strings.Contains(body, "skill author"):
					chatText(w, "---\nname: watch-plan\ndescription: Plan movie night\nallowed-tools:\n  - Read\n---\n# Steps\nMake a watch list.")
				default:
					if i := calls.Add(1); i <= 3 {
						chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"step%d","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`, i), `"tool_calls"`)
					} else {
						chatReply(w)
					}
				}
			})
			s := openRunner(t, Config{AfterTurn: true, Tools: []Tool{{ToolDef: ToolDef{Name: "lookup"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
				return ToolOutput{Text: "movie"}, nil
			}}}})
			if initial := s.SkillExtraction(); initial != (SkillExtraction{Enabled: true, MinToolCalls: 5}) {
				t.Fatal(initial)
			}
			check(t, s.SetSkillExtraction(SkillExtraction{Enabled: true, MinToolCalls: 3, AutoSave: auto}))
			fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
			th := freeChat(t, s.Store, "Movies")
			// When the task completes and the independent worker drains.
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "prepare a watch plan"}, nil)
			s.wg.Wait()
			if run.Status != RunCompleted || analysis.Load() != 1 {
				t.Fatalf("%s analysis=%d", run.Status, analysis.Load())
			}
			// Then no skill is installed before explicit acceptance unless configured.
			p := s.SkillSuggestion(run.MessageID)
			if !auto {
				if p == nil || p.Name != "watch-plan" || len(s.ListSkills()) != 0 {
					t.Fatalf("unexpected suggestion %+v", p)
				}
				check(t, s.ResolveSkillSuggestion(run.MessageID, true))
			} else if p != nil {
				t.Fatal("auto-save left a pending suggestion")
			}
			text, err := s.ReadSkill(t.Context(), "watch-plan", "", "en")
			check(t, err)
			if !strings.Contains(text, "watch list") {
				t.Fatal(text)
			}
		})
	}
}

func TestConversationSelectedSkill(t *testing.T) {
	// Given a personal skill with a unique instruction.
	var inputs []string
	requests := make(chan string, 3)
	url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		requests <- string(b)
		chatReply(w)
	})
	s := openRunner(t, Config{})
	fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
	check(t, s.SaveSkill("plan", "---\nname: plan\ndescription: Movie night\n---\nInclude showtime and original title."))
	th := freeChat(t, s.Store, "Test")
	// When explicitly choosing a skill, then editing the first message with the skill disabled.
	sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "$plan $plan today"}, nil)
	inputs = append(inputs, <-requests)
	saved, err := s.GetThread(t.Context(), th.ID)
	check(t, err)
	first := saved.Messages[0]
	selected := first.Parts[0].SlashSelectedSkills
	if len(selected) != 1 || selected[0].ID == "" || selected[0].Name != "plan" {
		t.Fatalf("invalid selection %+v", selected)
	}
	check(t, s.SetSkillPref(t.Context(), SkillPref{SkillName: "plan", Enabled: false}))
	run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "$plan tomorrow", ReplaceAt: first.ID}, nil)
	inputs = append(inputs, <-requests)
	// Then the new branch has no stale prompt or disabled instructions and the existing branch is still accessible.
	saved, err = s.GetThread(t.Context(), th.ID)
	check(t, err)
	path := SelectedBranchMessages(&saved)
	if len(path) != 2 || len(saved.Messages) != 4 || path[1].ID != run.MessageID || len(path[0].Parts[0].SlashSelectedSkills) != 0 ||
		!strings.Contains(inputs[0], "Include showtime") || strings.Contains(inputs[1], "Include showtime") || strings.Contains(inputs[1], "today") {
		t.Fatal("selection or branch leaked into edit")
	}
}
