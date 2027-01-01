// Surface: Agent history, SQLite, and the ACP session/prompt protocol.
package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

const replayQuestionHead = "Check the history after the ACP session is rebuilt."

func replayQuestion() string {
	return replayQuestionHead + strings.Repeat(" c", 5700) + " Include this ending."
}

type replayObservation struct {
	PromptBytes                                   int
	CurrentWhole, OldKept, RecentKept, SystemKept bool
	Omission, Clipping                            bool
}

func TestAgentACPReplayBudget(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		window, history, partLength int
		byteLimit                   bool
	}{
		{"user edits an answer in a long chat and the new CLI receives whole recent turns", 36_000, 6, 11_000, false},
		{"user continues a large chat with an Antigravity adapter and the latest question fits its byte limit", 1_000_000, 27, 7_800, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a stored conversation that fits the model's normal window
			// but exceeds the budget for one ACP history replay.
			ctx := t.Context()
			dir := t.TempDir()
			exe, err := os.Executable()
			noError(t, err)
			command := exe
			if tc.byteLimit {
				command = filepath.Join(dir, "agy-acp")
				if runtime.GOOS == "windows" {
					command += ".exe"
				}
				noError(t, os.Link(exe, command))
			}
			service := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
			noError(t, service.SaveProvider(ctx, harness.ProviderConfig{
				ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: command, Enabled: true,
				Caps: harness.CapabilityOverrides{ContextWindow: &tc.window},
			}, ""))
			thread, err := service.CreateThread(ctx, "beeplayer:home", "Replay history")
			noError(t, err)
			var parent string
			for i := range tc.history {
				user := harness.Message{
					ID: fmt.Sprint("user-", i), ThreadID: thread.ID, ParentID: parent,
					Role: "user", Text: fmt.Sprintf("Replay question %d.", i),
				}
				noError(t, service.Store.PutMessage(ctx, user))
				answer := harness.Message{
					ID: fmt.Sprint("answer-", i), ThreadID: thread.ID, ParentID: user.ID,
					Role: "assistant", Text: strings.Repeat("x", tc.partLength),
				}
				if i == tc.history-1 {
					answer.Text = "Newest historical result. " + answer.Text
				}
				noError(t, service.Store.PutMessage(ctx, answer))
				parent = answer.ID
			}
			req := SendRequest{ThreadID: thread.ID, Text: replayQuestion()}
			if !tc.byteLimit {
				const replaced = "question-to-edit"
				noError(t, service.Store.PutMessage(ctx, harness.Message{
					ID: replaced, ThreadID: thread.ID, ParentID: parent, Role: "user", Text: "Question before editing.",
				}))
				parent, req.ReplaceAt = replaced, replaced
			}
			noError(t, service.Store.SetLeafID(ctx, thread.ID, parent))

			// When a new local ACP process receives the edited or new question.
			run := complete(t, service, req, nil)

			// Then the prompt contains the whole new question and recent turns,
			// with an omission notice, and the old reply is still in history.
			answer, err := service.Store.GetMessage(ctx, run.MessageID)
			noError(t, err)
			var observed replayObservation
			noError(t, json.Unmarshal([]byte(answer.Text), &observed))
			if !observed.CurrentWhole || !observed.RecentKept || !observed.SystemKept || observed.OldKept || !observed.Omission {
				t.Fatalf("unexpected history sent to ACP: %+v", observed)
			}
			if !tc.byteLimit && !observed.Clipping {
				t.Fatal("retained long replies were not clipped")
			}
			if tc.byteLimit && observed.PromptBytes > 160_000 {
				t.Errorf("Antigravity received %d text bytes; want at most 160000", observed.PromptBytes)
			}
			old, err := service.Store.GetMessage(ctx, "answer-0")
			noError(t, err)
			if old.Text != strings.Repeat("x", tc.partLength) {
				t.Fatal("limiting the replay modified saved history")
			}
		})
	}
}
