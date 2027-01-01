package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDirectTurnContinuity(t *testing.T) {
	for _, tc := range []string{"preamble", "retry", "reusedID"} {
		t.Run(tc, func(t *testing.T) {
			var n, calls atomic.Int32
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				i := n.Add(1)
				if tc == "reusedID" && i == 3 {
					var req struct {
						Messages []struct {
							Role   string
							Calls  []struct{ ID string } `json:"tool_calls"`
							CallID string                `json:"tool_call_id"`
						}
					}
					err := json.NewDecoder(r.Body).Decode(&req)
					if err != nil {
						t.Error(err)
					}
					var ids []string
					for _, m := range req.Messages {
						for _, c := range m.Calls {
							ids = append(ids, "call:"+c.ID)
						}
						if m.CallID != "" {
							ids = append(ids, "result:"+m.CallID)
						}
					}
					if fmt.Sprint(ids) != "[call:id result:id call:id_dup_1 result:id_dup_1]" {
						t.Errorf("incorrect history %v", ids)
					}
				}
				if tc == "retry" && i == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(429)
					fmt.Fprint(w, `{"error":{"message":"Rate limit exceeded"}}`)
					return
				}

				if (tc == "preamble" && i == 1) || (tc == "reusedID" && i <= 2) {
					chatFrame(w, fmt.Sprintf(`{"role":"assistant","content":"Checking films","tool_calls":[{"index":0,"id":"id","type":"function","function":{"name":"lookup","arguments":"{\"film\":\"%d\"}"}}]}`, i), `"tool_calls"`)
					return
				}
				chatFrame(w, `{"role":"assistant","content":"## Answer"}`, `"stop"`)
			})
			s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "lookup", Parameters: json.RawMessage(`{"type":"object","properties":{"film":{"type":"string"}}}`)}, Execute: func(_ context.Context, _ ToolContext, args json.RawMessage) (ToolOutput, error) {
				calls.Add(1)
				return ToolOutput{Text: "result: " + string(args)}, nil
			}}}})
			s.Runner.waitRetry = func(ctx context.Context, d time.Duration) error { t.Logf("retry delay %v", d); return nil }
			fixtureProvider(t, s, url, "openai-compatible", "demo")
			var events []string
			var retries []RetryStatus
			cleared := false
			showed, hidden := false, false
			run := sendTurn(t, s, SendRequest{ThreadID: freeChat(t, s.Store, "Check").ID, Text: "help"}, func(e Event) {
				events = append(events, e.Type)
				if e.Patch != nil && e.Patch.Run != nil {
					r := e.Patch.Run
					if r.Retry != nil {
						showed = r.Retry.StatusCode == 429 && !r.Retry.RetryAt.IsZero()
					}
					if showed && r.Retry == nil {
						hidden = true
					}
				}
				if e.Type == "generation_retry" {
					if r, ok := e.Data.(RetryStatus); ok {
						retries = append(retries, r)
					} else {
						cleared = true
					}
				}
			})
			m, err := s.Store.GetMessage(t.Context(), run.MessageID)
			check(t, err)
			if run.Status != RunCompleted {
				t.Fatal(run.Error)
			}
			switch tc {
			case "reusedID":
				if n.Load() != 3 || calls.Load() != 2 || len(run.Tools) != 2 || run.Tools[0].ID == run.Tools[1].ID {
					t.Fatal(run.Tools)
				}
				count := 0
				for _, p := range m.Parts {
					if p.Type != PartToolResult {
						continue
					}
					count++
					if fmt.Sprint(p.Input) != fmt.Sprintf("map[film:%d]", count) || fmt.Sprint(p.Output) != fmt.Sprintf(`result: {"film":"%d"}`, count) {
						t.Fatalf("mismatched result %+v", p)
					}
				}
				if count != 2 {
					t.Fatal(count)
				}
			case "preamble":
				if m.Text != "Checking films\n\n## Answer" {
					t.Fatal(m.Text)
				}
			case "retry":
				if n.Load() != 2 || len(retries) != 1 || retries[0].Attempt != 1 || retries[0].StatusCode != 429 || !cleared || !showed || !hidden {
					t.Fatalf("retry states %v %v", events, retries)
				}
			}
		})
	}
}

func TestManualSkillVisibility(t *testing.T) {
	s := openRunner(t, Config{})
	ctx := t.Context()
	check(t, s.SaveSkill("manual-demo", "---\nname: manual-demo\ndescription: Only by user\ndisable-model-invocation: true\n---\nManual instruction sentinel"))
	if strings.Contains(s.skillManager().Catalog(nil), "manual-demo") {
		t.Fatal("listed manual skill")
	}
	if _, err := s.ReadSkill(ctx, "manual-demo", "", "en"); err == nil {
		t.Fatal("model loaded manual skill")
	}
	selected, err := s.SelectedSkills(ctx, "$manual-demo")
	check(t, err)
	if len(selected) != 1 {
		t.Fatal(selected)
	}
	text, err := s.readSkill(ctx, selected[0].Name, "", "en", true)
	check(t, err)
	if !strings.Contains(text, "sentinel") {
		t.Fatal(text)
	}
}
