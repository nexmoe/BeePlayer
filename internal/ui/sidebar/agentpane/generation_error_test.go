// Surface: Agent sidebar with SQLite and a local streaming Chat Completions endpoint.
package agentpane_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestAgentGenerationError(t *testing.T) {
	for _, tc := range []struct {
		name             string
		status           harness.RunStatus
		partial, removed bool
		source, action   string
	}{
		{"user retries a blank failed reply after reopening the chat", harness.RunError, false, false, "saved", "Retry"},
		{"user can retry again after another failure", harness.RunError, false, false, "repeat", "Retry"},
		{"user retries when the empty reply was rolled back", harness.RunError, false, true, "patch", "Retry"},
		{"user reopens an exhausted empty stream", harness.RunError, false, true, "saved", "Retry"},
		{"user sees a save failure only for the active run", harness.RunError, false, false, "save error", "Dismiss"},
		{"user can retry a turn interrupted by an app exit", harness.RunRunning, false, false, "saved", "Retry"},
		{"user continues after a partial reply without losing the draft", harness.RunError, true, false, "patch", "Continue"},
		{"user dismisses an interrupted reply and keeps the draft", harness.RunInterrupted, true, false, "patch", "Dismiss"},
		{"user stopping a reply does not see a failure", harness.RunAborted, false, false, "saved", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the original question and a failed run with no final answer.
			ctx := t.Context()
			const url = "/movies/failure.mp4"
			svc := sidebartest.NewService(t, false)
			var rejected atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.source == "repeat" && !rejected.Swap(true) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"message":"Model temporarily unavailable"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"answer\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Here are the movies.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			t.Cleanup(server.Close)
			if err := svc.SaveProvider(ctx, harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai-chat", ModelID: "gpt-4o", BaseURL: server.URL, Enabled: true}, "fixture"); err != nil {
				t.Fatal(err)
			}
			th, err := svc.CreateThread(ctx, agent.MediaKeyForURL(url), "Movies")
			if err != nil {
				t.Fatal(err)
			}
			user := harness.Message{ID: "question", Role: "user", ThreadID: th.ID, Text: "Find those movies", CreatedAt: time.Now()}
			if err = svc.Store.PutMessage(ctx, user); err != nil {
				t.Fatal(err)
			}
			if err = svc.Store.SetLeafID(ctx, th.ID, user.ID); err != nil {
				t.Fatal(err)
			}
			run := harness.Run{ID: "failed", ThreadID: th.ID, MessageID: "answer", Status: tc.status, Error: "Internal error", ErrorCode: "network_error", ModelRef: "cli-codex/gpt-6.1-terra", ProviderKind: harness.ProviderACPCLI, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			reply := harness.Message{ID: run.MessageID, RunID: run.ID, ParentID: user.ID, ThreadID: th.ID, Role: "assistant", Parts: []harness.Part{{Type: harness.PartStepStart}}, CreatedAt: time.Now()}
			if tc.partial {
				reply.Text = "First movie"
				reply.Parts = append(reply.Parts, harness.Part{Type: harness.PartText, Text: reply.Text})
				run.Error = "stream timed out\n   at private.stack (/private/sensitive:14)"
				run.ErrorCode = "timeout"
			}
			if tc.removed {
				run.ErrorCode = "empty_stream"
				run.Error = "the model returned an empty reply"
				run.CreatedAt = user.CreatedAt
			}
			saveFailure := tc.source == "save error"
			reopen := tc.source == "saved" || tc.source == "repeat"
			if tc.status == harness.RunRunning {
				run.Error, run.ErrorCode = "", ""
			}
			if !tc.removed {
				if err = svc.Store.PutMessage(ctx, reply); err != nil {
					t.Fatal(err)
				}
				if err = svc.Store.SetLeafID(ctx, th.ID, reply.ID); err != nil {
					t.Fatal(err)
				}
			}
			if reopen {
				if err = svc.Store.PutRun(ctx, run); err != nil {
					t.Fatal(err)
				}
			}
			ctrl := sidebar.New(sidebartest.NewPlayer(url), sidebartest.OpenConfig(t), nil, beeui.AppActions{})
			t.Cleanup(ctrl.Close)
			ctrl.SetAgentService(svc)
			ctrl.OpenAgentFreeChat(th.ID)
			tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 960, 560)
			t.Cleanup(tt.Close)
			ctrl.Agent().SetDraft("unsent question")
			// When opening the saved failure or receiving the terminal update in place.
			if !reopen {
				patch := &harness.ThreadPatch{ThreadID: th.ID, Run: &run, LeafID: &reply.ID, Messages: []harness.Message{reply}}
				if tc.removed {
					patch.LeafID = &user.ID
					patch.RemovedMessageIDs = []string{reply.ID}
					patch.Messages = nil
				}
				if saveFailure {
					run.Status, run.Error, run.ErrorCode = harness.RunRunning, "", ""
				}
				ctrl.Agent().ApplyPatch(patch)
				if saveFailure {
					ctrl.Agent().ApplyEvent(harness.Event{Type: "run.error", ThreadID: th.ID, RunID: "old", Data: "stale"})
					tt.Frame()
					if tt.HasText("stale") || tt.HasText("Retry") {
						t.Fatal("late error displaced a newer turn")
					}
					ctrl.Agent().ApplyEvent(harness.Event{Type: "run.error", ThreadID: th.ID, RunID: run.ID, Data: `ACP: {"error":{"message":"Save failed"},"requestBody":"private input","headers":{"authorization":"Bearer dont-share"}}`})
					tt.Frame()
					if !tt.HasText("Save failed") || tt.HasText("private input") || tt.HasText("dont-share") {
						t.Fatal("unsafe provider diagnostic")
					}
				}
			}
			tt.Advance(time.Second)
			// Then a failure is actionable even with only step-start, and cancellation stays quiet.
			if tc.action == "" {
				if tt.HasText("Retry") || tt.HasText("Internal error") {
					t.Fatal("cancel showed an error")
				}
				return
			}
			if !tt.HasText("Retry") || tt.HasText("Continue") != tc.partial {
				t.Fatal("expected recovery actions for the available answer")
			}
			if tc.status == harness.RunRunning && !tt.HasText("Reply interrupted") {
				t.Fatal("a stale run should not keep the chat busy")
			}
			if reopen && !tc.removed && tc.status == harness.RunError {
				if !tt.HasText("Internal error") {
					t.Fatal("blank failure hid the provider message")
				}
				if err := tt.Click("Details"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !tt.HasText("gpt-6.1-terra") {
					t.Fatal("missing model in details")
				}
				if err := tt.Click("Copy details"); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(tt.Clipboard(), "Internal error") || strings.Contains(tt.Clipboard(), "network_error") {
					t.Fatal("error was not copied accurately")
				}
				if err := tt.Click("Hide details"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.partial && (!tt.HasText("First movie") || tt.HasText("private.stack")) {
				t.Fatal("partial text lost or stack exposed")
			}
			if err := tt.Click(tc.action); err != nil {
				t.Fatal(err)
			}
			if tc.source == "repeat" {
				until := time.Now().Add(4 * time.Second)
				for !tt.HasText("Model temporarily unavailable") && time.Now().Before(until) {
					tt.Frame()
					runtime.Gosched()
				}
				if !tt.HasText("Model temporarily unavailable") || !tt.HasText("Retry") {
					t.Fatalf("repeated failure lost the error or retry target: %v", tt.Texts())
				}
				if err := tt.Click("Retry"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.action != "Dismiss" {
				until := time.Now().Add(5 * time.Second)
				for !tt.HasText("Here are the movies.") && time.Now().Before(until) {
					tt.Frame()
					runtime.Gosched()
				}
				if !tt.HasText("Here are the movies.") {
					t.Fatalf("did not recover: %v", tt.Texts())
				}
				saved, err := svc.GetThread(ctx, th.ID)
				if err != nil {
					t.Fatal(err)
				}
				active := harness.SelectedBranchMessages(&saved)
				if len(active) == 0 || active[0].ID != user.ID || (tc.action == "Retry" && len(active) != 2) || (tc.action == "Continue" && (len(active) != 4 || active[1].ID != reply.ID || active[2].Text != "Continue")) {
					t.Fatalf("unexpected branch after %s: %d turns", tc.action, len(active))
				}
			}
			tt.Frame()
			if tt.HasText("Retry") || ctrl.Agent().Draft() != "unsent question" {
				t.Fatal("stale failure or draft lost")
			}
		})
	}
}
