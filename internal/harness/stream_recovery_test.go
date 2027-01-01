// Surface: real SQLite conversations and the streaming Chat Completions protocol.
package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

func immediateRetry(ctx context.Context, _ time.Duration) error { return context.Cause(ctx) }

func disconnectMidReply(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	// A body shorter than its advertised length gives the client's real HTTP
	// reader a transport error after a valid, visibly streamed SSE event.
	w.Header().Set("Content-Length", "4096")
	fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Unfinished preamble.\"}}]}\n\n")
	w.(http.Flusher).Flush()
}

func TestConversationStreamInterruption(t *testing.T) {
	t.Run("user receives one complete reply when a preamble is cut off", func(t *testing.T) {
		// Given a gateway that disconnects during the first attempt.
		var attempts atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				disconnectMidReply(w)
				return
			}
			chatText(w, "One complete answer.")
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Interruption")
		// When the user sends a question through that gateway.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Please answer"}, nil)
		// Then only the complete answer survives in history.
		saved, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		branch := SelectedBranchMessages(&saved)
		if run.Status != RunCompleted || len(branch) != 2 || branch[1].Text != "One complete answer." {
			t.Fatalf("status=%s code=%s, branch=%+v", run.Status, run.ErrorCode, branch)
		}
	})

	t.Run("user gets the result after a disconnect without repeating completed work", func(t *testing.T) {
		// Given a tool writing a receipt and a gateway that disconnects on the first report.
		const receipt = "receipt-7342"
		path := filepath.Join(t.TempDir(), "receipts.txt")
		var reports atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if !bytes.Contains(body, []byte(receipt)) {
				chatFrame(w, `{"role":"assistant","tool_calls":[{"index":0,"id":"tool1","type":"function","function":{"name":"write_receipt","arguments":"{}"}}]}`, `"tool_calls"`)
				return
			}
			if reports.Add(1) == 1 {
				disconnectMidReply(w)
				return
			}
			chatText(w, "Your receipt is ready.")
		})
		tool := Tool{ToolDef: ToolDef{Name: "write_receipt"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				return ToolOutput{}, err
			}
			defer f.Close()
			_, err = fmt.Fprintln(f, receipt)
			return ToolOutput{Text: receipt}, err
		}}
		s := openRunner(t, Config{Tools: []Tool{tool}})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Receipt")
		// When the user requests the receipt.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Please write a receipt"}, nil)
		// Then the completed tool and corrected answer remain, with one durable receipt.
		saved, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		branch := SelectedBranchMessages(&saved)
		written, err := os.ReadFile(path)
		check(t, err)
		if run.Status != RunCompleted || len(branch) != 2 || branch[1].Text != "Your receipt is ready." || len(run.Tools) != 1 || string(written) != receipt+"\n" {
			t.Fatalf("status=%s code=%s, tools=%+v receipt=%q branch=%+v", run.Status, run.ErrorCode, run.Tools, written, branch)
		}
	})

	t.Run("user receives a complete answer when the gateway silently ends an open reply", func(t *testing.T) {
		// Given a stream whose HTTP transfer is valid but ends before the provider's finish frame.
		var requests atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			if requests.Add(1) == 1 {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"First half.\"}}]}\n\n")
				return
			}
			chatText(w, "One complete answer.")
		})
		s := openRunner(t, Config{})
		s.Runner.waitRetry = immediateRetry
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Clean EOF")
		// When the user sends a question.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Please answer"}, nil)
		// Then the silent cut is recovered before the reply is marked complete.
		answer, err := s.Store.GetMessage(t.Context(), run.MessageID)
		check(t, err)
		if run.Status != RunCompleted || answer.Text != "One complete answer." {
			t.Fatalf("status=%s reply=%q", run.Status, answer.Text)
		}
	})
}

func TestConversationStreamRetryCooldown(t *testing.T) {
	for _, tc := range []struct {
		name, retryAfter string
		wait             time.Duration
		want             RunStatus
		streamed         bool
	}{
		{"user keeps a running turn during the provider cooldown", "2.5", 2500 * time.Millisecond, RunCompleted, false},
		{"user gets a replacement for partial text after a streamed rate limit", "2.5", 2500 * time.Millisecond, RunCompleted, true},
		{"user gets an error immediately when a cooldown exceeds a minute", "120", 0, RunError, false},
		{"user gets an error when an exhausted quota cannot recover", "insufficient quota", 0, RunError, false},
		{"user gets an error when the account has reached its weekly limit", "weekly limit", 0, RunError, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway that returns a cooldown on the first request.
			var requests atomic.Int32
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) > 1 {
					chatReply(w)
					return
				}
				w.Header().Set("Retry-After", tc.retryAfter)
				if tc.streamed {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Unfinished.\"}}]}\n\ndata: {\"error\":{\"message\":\"Rate limit exceeded\",\"code\":\"rate_limit\"}}\n\n")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				if tc.retryAfter == "insufficient quota" {
					fmt.Fprint(w, `{"error":{"message":"Rate limit: usage limit reached","code":"insufficient_quota"}}`)
					return
				}
				if tc.retryAfter == "weekly limit" {
					fmt.Fprint(w, `{"error":{"message":"Rate limit: you hit your weekly limit","code":"rate_limit"}}`)
					return
				}
				fmt.Fprint(w, `{"error":{"message":"Rate limit exceeded","code":"rate_limit"}}`)
			})
			s := openRunner(t, Config{})
			waited := make(chan time.Duration, 1)
			s.Runner.waitRetry = func(ctx context.Context, delay time.Duration) error {
				waited <- delay
				return context.Cause(ctx)
			}
			fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
			th := freeChat(t, s.Store, "Cooldown")
			// When the user sends a question to that gateway.
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Please answer"}, nil)
			// Then the terminal state and requested delay follow the provider's cooldown policy.
			var delay time.Duration
			select {
			case delay = <-waited:
			default:
			}
			if delay != tc.wait || run.Status != tc.want || (tc.want == RunError && run.ErrorCode != "rate_limit") {
				t.Fatalf("delay=%s, status=%s code=%s", delay, run.Status, run.ErrorCode)
			}
			if tc.streamed {
				answer, err := s.Store.GetMessage(t.Context(), run.MessageID)
				check(t, err)
				if answer.Text != "finished" {
					t.Fatalf("stale partial text survived the cooldown: %q", answer.Text)
				}
			}
		})
	}

	t.Run("user can stop a reply during the provider cooldown", func(t *testing.T) {
		// Given a gateway in cooldown and a paused retry clock.
		var requests atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			if requests.Add(1) > 1 {
				chatReply(w)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"message":"Service unavailable","code":"503"}}`)
		})
		s := openRunner(t, Config{})
		entered := make(chan struct{})
		s.Runner.waitRetry = func(ctx context.Context, delay time.Duration) error {
			close(entered)
			return waitForStreamRetry(ctx, delay)
		}
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Stop cooldown")
		events := watchEvents(t, s)
		run, err := s.Send(t.Context(), SendRequest{ThreadID: th.ID, Text: "Please answer"})
		check(t, err)
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("provider cooldown was never applied")
		}
		// When the user presses Stop while that cooldown still applies.
		if !s.Abort(th.ID) {
			t.Fatal("a waiting turn should remain stoppable")
		}
		// Then the turn is durably stopped and the waiting request is never sent.
		if done := terminal(t, events, run, nil); done.Status != RunAborted || requests.Load() != 1 {
			t.Fatalf("status=%s, provider requests=%d", done.Status, requests.Load())
		}
	})
}

func TestProviderRetryHeaderContract(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		headers map[string]string
		delay   time.Duration
		retry   bool
	}{
		{"user waits until an absolute HTTP cooldown ends", map[string]string{"Retry-After": now.Add(8 * time.Second).Format(http.TimeFormat)}, 8 * time.Second, true},
		{"user waits until an ISO cooldown ends", map[string]string{"Retry-After": now.Add(9 * time.Second).Format(time.RFC3339)}, 9 * time.Second, true},
		{"user waits until a timezone-less ISO cooldown ends", map[string]string{"Retry-After": now.Add(7 * time.Second).Format("2006-01-02T15:04:05")}, 7 * time.Second, true},
		{"user waits for a millisecond cooldown when both headers exist", map[string]string{"rEtRy-AfTeR-Ms": "4500", "Retry-After": "3"}, 4500 * time.Millisecond, true},
		{"user receives local backoff if the provider date already passed", map[string]string{"Retry-After": now.Add(-time.Second).Format(http.TimeFormat)}, 2 * time.Second, true},
		{"user receives local backoff when provider timing is unusable", map[string]string{"Retry-After-Ms": "NaN", "Retry-After": "invalid"}, 2 * time.Second, true},
		{"user gets the provider error when its cooldown is too long", map[string]string{"Retry-After-Ms": "1e200"}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a rate-limited provider whose retry headers are part of the wire contract.
			err := provider.NewAPICallError(provider.APICallError{Message: "rate limit", StatusCode: http.StatusTooManyRequests, ResponseHeaders: tc.headers}, nil)
			// When the runner reads that response for its second retry.
			delay, retry := streamRetryDelay(err, err.Message, err, 2, now)
			// Then the planned wait follows the published cooldown and the retry envelope.
			if delay != tc.delay || retry != tc.retry {
				t.Fatalf("delay=%s retry=%t, want %s %t", delay, retry, tc.delay, tc.retry)
			}
		})
	}
}

const acpRecoveryReceipt = "acp-recovery-receipt-7342"

func TestConversationACPStreamInterruption(t *testing.T) {
	for _, tc := range []struct {
		name, mode, answer string
		status             RunStatus
	}{
		{"user receives the report without creating a second receipt", "completed", "Your receipt is ready.", RunCompleted},
		{"user keeps an interrupted reply when the tool outcome is unknown", "uncertain", "Preparing a receipt.", RunError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an actual CLI process and proxy with one durable side effect.
			home := t.TempDir()
			check(t, os.WriteFile(filepath.Join(home, "stream-recovery-mode"), []byte(tc.mode), 0600))
			path := filepath.Join(home, "receipts.txt")
			exe, err := os.Executable()
			check(t, err)
			s := openRunner(t, Config{Host: acpcli.Host{Home: home}, CLIBinaryPath: exe, Tools: []Tool{{
				ToolDef: ToolDef{Name: "read_fixture"},
				Execute: func(_ context.Context, _ ToolContext, _ json.RawMessage) (ToolOutput, error) {
					return ToolOutput{Text: acpRecoveryReceipt}, writeRecoveryReceipt(path)
				},
			}}})
			s.Runner.waitRetry = immediateRetry
			check(t, s.SaveProvider(t.Context(), ProviderConfig{ID: "cli-gemini", Kind: ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
			th := freeChat(t, s.Store, "ACP receipt")
			// When the CLI disconnects after writing the requested receipt.
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Write a receipt"}, nil)
			// Then any recovery uses the existing result, or preserves the uncertain operation as interrupted.
			answer, err := s.Store.GetMessage(t.Context(), run.MessageID)
			check(t, err)
			written, err := os.ReadFile(path)
			check(t, err)
			if run.Status != tc.status || answer.Text != tc.answer || len(run.Tools) != 1 || string(written) != acpRecoveryReceipt+"\n" {
				t.Fatalf("status=%s error=%q tools=%+v reply=%q, receipt=%q", run.Status, run.Error, run.Tools, answer.Text, written)
			}
		})
	}
}

func writeRecoveryReceipt(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintln(f, acpRecoveryReceipt)
	return err
}

func serveRecoveryAgent(mode string) error {
	var proxy runnerProxyConfig
	enc := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var q struct {
			ID     int
			Method string
			Params struct {
				MCPServers []runnerProxyConfig
				Prompt     []struct{ Text string }
				SessionID  string
			}
		}
		if err := json.Unmarshal(in.Bytes(), &q); err != nil {
			return err
		}
		var result *jsjson.Object
		switch q.Method {
		case "initialize":
			result = jsjson.Obj("protocolVersion", 1, "agentCapabilities", jsjson.Obj())
		case "session/new":
			if len(q.Params.MCPServers) != 1 {
				return fmt.Errorf("expected one loopback proxy, got %d", len(q.Params.MCPServers))
			}
			proxy = q.Params.MCPServers[0]
			result = jsjson.Obj("sessionId", fmt.Sprint(os.Getpid()))
		case "session/prompt":
			post := func(update *jsjson.Object) error {
				return enc.Encode(jsjson.Obj("jsonrpc", "2.0", "method", "session/update", "params", jsjson.Obj("sessionId", q.Params.SessionID, "update", update)))
			}
			if mode == "task" {
				if err := postTaskTranscript(post); err != nil {
					return err
				}
				result = jsjson.Obj("stopReason", "end_turn")
				break
			}
			postText := func(text string) error {
				return post(jsjson.Obj("sessionUpdate", "agent_message_chunk", "content", jsjson.Obj("type", "text", "text", text)))
			}
			var prompt strings.Builder
			for _, block := range q.Params.Prompt {
				prompt.WriteString(block.Text)
			}
			if strings.Contains(prompt.String(), acpRecoveryReceipt) && strings.Contains(prompt.String(), "Do not repeat those tool calls") && strings.Contains(prompt.String(), "Write a receipt") {
				if err := postText("Your receipt is ready."); err != nil {
					return err
				}
				result = jsjson.Obj("stopReason", "end_turn")
				break
			}
			if mode == "completed" {
				if _, err := proxy.call(); err != nil {
					return err
				}
				if err := postText("Unfinished preamble."); err != nil {
					return err
				}
			} else {
				if err := postText("Preparing a receipt."); err != nil {
					return err
				}
				if err := post(jsjson.Obj("sessionUpdate", "tool_call", "toolCallId", "native", "title", "Write receipt", "rawInput", jsjson.Obj("receipt", 42), "status", "in_progress")); err != nil {
					return err
				}
				if err := writeRecoveryReceipt(filepath.Join(os.Getenv("HOME"), "receipts.txt")); err != nil {
					return err
				}
			}
			if err := enc.Encode(jsjson.Obj("jsonrpc", "2.0", "id", q.ID, "error", jsjson.Obj("code", -32603, "message", "Internal error", "data", jsjson.Obj("details", "socket hang up")))); err != nil {
				return err
			}
			continue
		default:
			return fmt.Errorf("unexpected ACP method %q", q.Method)
		}
		if err := enc.Encode(jsjson.Obj("jsonrpc", "2.0", "id", q.ID, "result", result)); err != nil {
			return err
		}
	}
	return in.Err()
}
