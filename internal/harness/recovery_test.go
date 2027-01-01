// Surface: SQLite and local streaming provider responses, without real credentials.
package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConversationProviderRecovery(t *testing.T) {
	t.Run("user can continue when a gateway refuses an image", func(t *testing.T) {
		// Given a gateway whose advertised input capability is wrong.
		var images atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if bytes.Contains(b, []byte("base64,")) {
				images.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"image input not supported","type":"invalid_request_error"}}`)
				return
			}
			chatReply(w)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Images")
		var buf bytes.Buffer
		check(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))))
		img, err := s.SaveImageAttachment(t.Context(), th.ID, "clip.png", buf.Bytes())
		check(t, err)
		// When the user sends two messages.
		for i := 0; i < 2; i++ {
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "check", ImageIDs: []string{img.ID}}, nil)
			if run.Status != RunCompleted {
				t.Fatalf("failed: %+v", run)
			}
		}
		// Then the refusal is remembered without deleting either attachment.
		saved, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		if images.Load() != 1 || len(saved.Messages[0].ImageIDs) != 1 || len(saved.Messages[2].ImageIDs) != 1 {
			t.Fatal(images.Load())
		}
	})
	t.Run("user gets an answer after a context overflow without re-executing a tool", func(t *testing.T) {
		// Given a provider with an unexpectedly short context window.
		var tools, requests, summaries atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if !bytes.Contains(b, []byte("BeePlayer")) {
				summaries.Add(1)
				chatText(w, "## Active work\n- Original request: get progress\n- Hard facts (verbatim): job-7342\n\n## Constraints\nNone\n\n## Decisions\nNone\n\n## Context\nReport progress.")
				return
			}
			switch requests.Add(1) {
			case 1:
				chatFrame(w, `{"role":"assistant","tool_calls":[{"index":0,"id":"tool1","type":"function","function":{"name":"progress","arguments":"{}"}}]}`, `"tool_calls"`)
			case 2:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"maximum context length exceeded","type":"context_length_exceeded"}}`)
			default:
				if bytes.Contains(b, []byte(strings.Repeat("pending", 100))) || !bytes.Contains(b, []byte("job-7342")) {
					t.Errorf("compaction lost the job or retained the entire log %.1800s", b)
				}
				chatReply(w)
			}
		})
		s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "progress"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
			tools.Add(1)
			return ToolOutput{Text: "job-7342\n" + strings.Repeat("pending", 1000)}, nil
		}}}})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Task")
		// When a tool result overflows the provider window.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "get progress"}, nil)
		// Then only that step is retried and the side effect runs once.
		if run.Status != RunCompleted || tools.Load() != 1 || summaries.Load() != 1 || !run.ContextStatus.Compacted {
			t.Fatalf("%+v calls=%d summaries=%d", run, tools.Load(), summaries.Load())
		}
	})
}

func TestConversationAttachmentReading(t *testing.T) {
	// Given two files on disk and a text attachment in a real thread.
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	other := filepath.Join(dir, "secret.txt")
	check(t, os.WriteFile(path, []byte("attached text"), 0600))
	check(t, os.WriteFile(other, []byte("not attached"), 0600))
	var step atomic.Int32
	url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		i := step.Add(1)
		if i == 1 && (!bytes.Contains(b, []byte(path)) || bytes.Contains(b, []byte("attached text"))) {
			t.Error("file body was inlined or missing path")
		}
		if i < 3 {
			file := path
			if i == 2 {
				file = other
			}
			args, _ := json.Marshal(jsonText(map[string]any{"path": file}))
			chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"f%d","type":"function","function":{"name":"read_attachment","arguments":%s}}]}`, i, string(args)), `"tool_calls"`)
			return
		}
		if !bytes.Contains(b, []byte("attached text")) || bytes.Contains(b, []byte("not attached")) {
			t.Errorf("attachment access scope %.2400s", b)
		}
		chatReply(w)
	})
	s := openRunner(t, Config{})
	fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
	th := freeChat(t, s.Store, "Files")
	// When a model attempts to read both.
	run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Files: []FileAttachment{{Path: path}}, Text: "read this"}, nil)
	// Then only the attached file is available and the question stays clean.
	saved, err := s.GetThread(t.Context(), th.ID)
	check(t, err)
	if run.Status != RunCompleted || len(run.Tools) != 2 || run.Tools[1].Status != ToolDenied || saved.Messages[0].Text != "read this" {
		t.Fatalf("%+v", run)
	}
}
