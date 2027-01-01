// Surface: L3 in-process sidebar with real SQLite, ACP and stdio MCP.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/approval"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
)

type videoFixture struct {
	position float64
	index    int
}

func (*videoFixture) MediaKey() string { return "video" }
func (*videoFixture) Title() string    { return "Lesson" }
func (*videoFixture) MediaPath() string {
	return "https://viewer:password@example.org/lesson.mp4?token=hidden"
}
func (*videoFixture) DurationSec() float64                  { return 90 }
func (v *videoFixture) CurrentTimeSec() float64             { return v.position }
func (*videoFixture) HasVideo() bool                        { return true }
func (*videoFixture) Dimensions() (int, int)                { return 1920, 1080 }
func (v *videoFixture) PlaylistInfo() (int, int)            { return v.index, 2 }
func (v *videoFixture) SelectPlaylistIndex(index int) error { v.index = index; return nil }
func (*videoFixture) ListSubtitles() []SubtitleSource {
	return []SubtitleSource{
		{Key: "en", Language: "en", Title: "English", Selected: true, TrackID: 1}, {Key: "fr", Language: "fr", Title: "French", TrackID: 2},
	}
}
func (*videoFixture) LoadTranscript(_ context.Context, key string) ([]TranscriptCue, error) {
	if key == "fr" {
		return []TranscriptCue{{Text: "Bonjour", EndMs: 2000}, {Text: "Cours [a-z]", StartMs: 12000, EndMs: 18000}}, nil
	}
	return []TranscriptCue{{Text: "Hello viewer", EndMs: 2000}}, nil
}
func (*videoFixture) Chapters() []ChapterInfo {
	return []ChapterInfo{{Title: "Introduction"}, {Index: 1, Title: "Topic", StartSec: 10}}
}
func (v *videoFixture) SeekTo(sec float64) error { v.position = sec; return nil }
func (*videoFixture) CaptureFrame(context.Context, float64, int) ([]byte, int, int, error) {
	var buf bytes.Buffer
	err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	return buf.Bytes(), 4, 3, err
}
func (*videoFixture) ExportClip(_ context.Context, start, end float64, path string) error {
	return os.WriteFile(path, fmt.Appendf(nil, "%g-%g", start, end), 0600)
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func agentFor(t *testing.T, c Config) *Service {
	t.Helper()
	if c.DataDir == "" {
		c.DataDir = t.TempDir()
	}
	if c.Secrets == nil {
		c.Secrets = &harness.MemorySecrets{}
	}
	s, err := NewService(c)
	noError(t, err)
	t.Cleanup(func() { noError(t, s.Close()) })
	return s
}
func complete(t *testing.T, s *Service, req SendRequest, interact func(harness.Event)) harness.Run {
	t.Helper()
	events := make(chan harness.Event, 256)
	unsub := s.Subscribe(func(e harness.Event) { events <- e })
	defer unsub()
	run, err := s.Send(t.Context(), req)
	noError(t, err)
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case e := <-events:
			if e.RunID != run.ID {
				continue
			}
			if interact != nil {
				interact(e)
			}
			if e.Patch != nil && e.Patch.Run.Status != harness.RunRunning {
				r := *e.Patch.Run
				if r.Status != harness.RunCompleted {
					t.Fatalf("unexpected terminal state: %s %s", r.Status, r.Error)
				}
				return r
			}
		case <-timeout.C:
			t.Fatal("turn did not finish")
		}
	}
}

type action struct{ name, args string }

func discoverTool(name string) action {
	return action{"ToolSearch", stringify(object{"query": name})}
}

func respond(w http.ResponseWriter, i int, a action) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(v any) { fmt.Fprintf(w, "data: %s\n\n", stringify(v)) }
	item := object{"id": fmt.Sprintf("fc_%d", i), "type": "function_call", "name": a.name, "call_id": fmt.Sprintf("call_%d", i), "arguments": ""}
	if a.name == "" {
		item = object{"id": "msg_ok", "type": "message", "role": "assistant", "content": []any{}}
	}
	send(object{"type": "response.output_item.added", "output_index": 0, "item": item})
	if a.name != "" {
		send(object{"type": "response.function_call_arguments.delta", "item_id": item["id"], "output_index": 0, "delta": a.args})
		item["arguments"] = a.args
		item["status"] = "completed"
	} else {
		send(object{"type": "response.output_text.delta", "item_id": "msg_ok", "output_index": 0, "content_index": 0, "delta": "All done"})
	}
	send(object{"type": "response.output_item.done", "output_index": 0, "item": item})
	send(object{"type": "response.completed", "response": object{"incomplete_details": nil, "usage": object{"input_tokens": 8, "output_tokens": 4}}})
}

func script(t *testing.T, s *Service, actions []action, inspect func(int, string)) {
	t.Helper()
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil && r.Context().Err() != nil {
			return
		}
		if bytes.Contains(b, []byte("titles for chat conversations")) || bytes.Contains(b, []byte("skill extraction analyst")) {
			respond(w, 0, action{})
			return
		}
		i := int(step.Add(1)) - 1
		if r.URL.Path != "/responses" || !json.Valid(b) {
			t.Error("invalid Responses request")
		}
		if inspect != nil {
			inspect(i, string(b))
		}
		if i < len(actions) {
			respond(w, i, actions[i])
		} else {
			respond(w, i, action{})
		}
	}))
	t.Cleanup(srv.Close)
	noError(t, s.SaveProvider(t.Context(), harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, ModelID: "gpt-5", PresetID: "openai", Enabled: true, BaseURL: srv.URL}, "local-test-fixture-key"))
}

func TestAgentDesktopToolDiscovery(t *testing.T) {
	for _, tc := range []struct {
		scenario, query string
		want            []string
	}{
		{"user finds clip export in Chinese without a separate ranking request", "导出片段", []string{"player_clip"}},
		{"user discovers subtitle search and loading together", "select:player_subtitle_search, player_subtitle_apply, player_subtitle_search", []string{"player_subtitle_search", "player_subtitle_apply"}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			// Given the complete desktop catalog and a direct model connection.
			s := agentFor(t, Config{})
			connectDesktopCatalog(t, s)
			th, err := s.CreateThread(t.Context(), "beeplayer:home", "Tools")
			noError(t, err)
			const prefix = "mcp__beeplayer_builtin__"
			script(t, s, []action{discoverTool(tc.query)}, func(step int, body string) {
				if strings.Contains(body, "You are a tool search assistant") {
					t.Error("sent a separate ranking request for an unambiguous search")
					return
				}
				var request struct {
					Tools []struct{ Name, Description string }
				}
				if err := json.Unmarshal([]byte(body), &request); err != nil {
					t.Error(err)
					return
				}
				offered := map[string]string{}
				for _, tool := range request.Tools {
					offered[tool.Name] = tool.Description
				}
				if step == 0 {
					index := offered["ToolSearch"]
					if !strings.Contains(index, "player_clip") || !strings.Contains(index, "player_subtitle_search") || strings.Count(index, prefix) > 1 {
						t.Errorf("expected a compact searchable desktop index, got %d bytes", len(index))
					}
				}
				for _, name := range tc.want {
					if _, ok := offered[prefix+name]; ok != (step > 0) {
						t.Errorf("unexpected availability of %s on step %d", name, step)
					}
				}
			})
			// When the agent asks for the tools it needs in one search.
			run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Find media tools"}, nil)
			msg, err := s.Store.GetMessage(t.Context(), run.MessageID)
			noError(t, err)
			// Then the conversation keeps just the requested tools, in order.
			for _, part := range msg.Parts {
				if part.Type != harness.PartToolResult || part.ToolName != "ToolSearch" {
					continue
				}
				var hits []struct{ Name string }
				noError(t, json.Unmarshal([]byte(stringify(part.Output)), &hits))
				if len(hits) != len(tc.want) {
					t.Fatalf("unexpected search results %v", hits)
				}
				for i, name := range tc.want {
					if hits[i].Name != prefix+name {
						t.Fatalf("unexpected result %q for %q", hits[i].Name, name)
					}
				}
				return
			}
			t.Fatal("missing discovery result")
		})
	}
}

type interruptedVideo struct{ videoFixture }

func (v *interruptedVideo) CaptureFrame(ctx context.Context, sec float64, width int) ([]byte, int, int, error) {
	if sec == 10 {
		return nil, 0, 0, io.ErrUnexpectedEOF
	}
	return v.videoFixture.CaptureFrame(ctx, sec, width)
}

func TestVideoCaptureRollback(t *testing.T) {
	// Given a capture batch which fails after a valid first frame
	ctx := t.Context()
	s := agentFor(t, Config{})
	th, err := s.CreateThread(ctx, "video", "")
	noError(t, err)
	script(t, s, []action{{"capture_frames", `{"timestamps":[5,10]}`}}, nil)
	// When the tool reports its failure, neither files nor records should remain.
	run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Compare frames", MediaContext: &interruptedVideo{}}, nil)
	arts, err := s.ListArtifacts(ctx, th.ID)
	noError(t, err)
	files, err := os.ReadDir(filepath.Join(s.ArtifactsDir, th.ID))
	noError(t, err)
	if len(run.Tools) != 1 || run.Tools[0].Status != harness.ToolError || len(arts) != 0 || len(files) != 0 {
		t.Fatal(run.Tools, arts, files)
	}
}

func TestVideoAgent(t *testing.T) {
	t.Run("user reads subtitles, controls playback and approves a clip", func(t *testing.T) {
		// Given a window with two tracks and a long previous answer
		ctx := t.Context()
		s := agentFor(t, Config{CallPlaybackMCP: plugincmd.CallScopedPlaybackMCP})
		th, err := s.CreateThread(ctx, "video", "")
		noError(t, err)
		v := &videoFixture{}
		unbind := s.BindMedia(v)
		defer unbind()
		actions := []action{
			{"get_video_info", "{}"}, {"list_transcripts", "{}"}, {"select_transcript", `{"id":"fr"}`},
			{"read_transcript", `{"limit":1}`}, {"search_transcript", `{"query":"COURS [a-z]"}`},
			discoverTool("get_chapters"), {"get_chapters", "{}"},
			{"seek_player", `{"seconds":12}`}, discoverTool("select_video"), {"select_video", `{"index":1}`},
			discoverTool("capture_frames"), {"capture_frames", `{"timestamps":[5,10]}`},
			discoverTool("create_clip"), {"create_clip", `{"startSec":2,"endSec":8,"title":"Proof"}`},
			{"write_notes", `{"notes":"watch section 2"}`}, {"read_notes", "{}"}, {"rename_conversation", `{"title":"My lesson"}`},
			{"Skill", `{"name":"overview"}`}, {"Skill", `{"name":"translate"}`},
			{"AskUserQuestion", `{"questions":[{"id":"q","question":"Ready?","options":[{"label":"Yes","value":"yes"}]}]}`},
			{"show_ui", `{"type":"form","title":"Rating","schema":{"type":"object"}}`},
			{"read_history", `{"messageId":"previous","toolCallId":"prior"}`}, {"search_history", `{"query":"inspect"}`},
		}
		script(t, s, actions, func(i int, b string) {
			if strings.Contains(b, "password") || strings.Contains(b, "token=hidden") {
				t.Error("media credential in request")
			}
			if i == 0 && (!strings.Contains(b, "available_skills") || !strings.Contains(b, "beeplayer://seek") || !strings.Contains(b, "中文") || !strings.Contains(b, "cleared-tool-output")) {
				t.Errorf("incomplete video prompt: %.500s", b)
			}
			if i < len(actions) && actions[i].name == "create_clip" && (!strings.Contains(b, "input_image") || !strings.Contains(b, "data:image/png;base64,")) {
				t.Error("vision tool result missing from next step")
			}
			var request struct{ Tools []struct{ Name string } }
			if err := json.Unmarshal([]byte(b), &request); err != nil {
				t.Error(err)
				return
			}
			offered := map[string]bool{}
			for _, tool := range request.Tools {
				offered[tool.Name] = true
			}
			if i == 0 {
				for _, name := range []string{"get_video_info", "get_player_state", "seek_player", "control_playback", "list_transcripts", "select_transcript", "read_transcript", "search_transcript", "ToolSearch"} {
					if !offered[name] {
						t.Errorf("first request missing %s", name)
					}
				}
				for _, name := range []string{"control_player_av", "control_player_window", "control_player_playlist", "select_video", "control_player_tracks", "control_player_capture", "get_chapters", "find_online_subtitles", "apply_online_subtitle", "capture_frames", "create_clip"} {
					if offered[name] {
						t.Errorf("first request already offered %s", name)
					}
				}
			}
			if i == 6 && (!offered["get_chapters"] || offered["select_video"]) {
				t.Error("chapter discovery should only load the requested tool")
			}
		})
		size := 30000
		p, err := s.Store.GetProvider(ctx, "local")
		noError(t, err)
		p.Caps.ContextWindow = &size
		noError(t, s.SaveProvider(ctx, p, ""))
		noError(t, s.Store.PutMessage(ctx, harness.Message{ID: "previous", Role: "assistant", ThreadID: th.ID, Parts: []harness.Part{
			{Type: harness.PartToolCall, ToolCallID: "prior", ToolName: "read_transcript", Input: object{}},
			{Type: harness.PartToolResult, ToolCallID: "prior", ToolName: "read_transcript", Output: "recover-this" + strings.Repeat("z", 120000)},
			{Type: harness.PartText, Text: "done"},
		}}))
		noError(t, s.Store.SetLeafID(ctx, th.ID, "previous"))
		// When the user confirms the clip and answers both cards
		approved, cards := false, 0
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Inspect", Locale: "zh-Hans"}, func(e harness.Event) {
			switch e.Type {
			case "approval.requested":
				if e.Approval.GrantKey != "create_clip" {
					t.Fatal(e.Approval)
				}
				saved, err := s.GetThread(ctx, th.ID)
				noError(t, err)
				last := saved.Messages[len(saved.Messages)-1].Parts
				if last[len(last)-1].State != "approval-requested" || last[len(last)-1].Approval == nil {
					t.Fatal("approval not persisted")
				}
				artifacts, err := s.ListArtifacts(ctx, th.ID)
				noError(t, err)
				if len(artifacts) != 2 {
					t.Fatal("premature clip")
				}
				approved = true
				noError(t, s.ResolveApproval(e.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow}))
			case "ui.requested":
				cards++
				q := e.Data.(approval.QuestionRequest)
				response := harness.UIResponse{Action: "accept", Values: object{"rating": 4}}
				if q.Spec.Type == "question" {
					response.Answers = []harness.UIAnswer{{Selected: []string{"yes"}}}
				}
				noError(t, s.RespondUI(q.ID, response))
			}
		})
		// Then both model context and persistent player results reflect each decision
		if !approved || cards != 2 || v.index != 1 || v.position != 12 || run.WorkingNotes != "watch section 2" || len(run.Tools) != len(actions) {
			t.Fatal(approved, cards, v, run)
		}
		saved, err := s.GetThread(ctx, th.ID)
		noError(t, err)
		m := saved.Messages[len(saved.Messages)-1]
		if saved.Title != "My lesson" || m.Text != "All done" || strings.Contains(stringify(m), "iVBOR") {
			t.Fatal("invalid stored turn")
		}
		results := map[string]string{}
		for _, part := range m.Parts {
			if part.Type != harness.PartToolResult {
				continue
			}
			if part.IsError {
				t.Errorf("%s: %s", part.ToolName, part.ErrorText)
			}
			results[part.ToolName+part.SkillName] = stringify(part.Output)
		}
		for name, want := range map[string]string{
			"get_video_info": "1920", "list_transcripts": "French", "select_transcript": "fr", "read_transcript": "[00:00] Bonjour", "search_transcript": "[00:12] Cours [a-z]", "get_chapters": "Introduction",
			"capture_frames": "artifact://", "create_clip": "artifact://", "read_notes": "watch section 2", "Skilloverview": "Key quotes", "Skilltranslate": "中文", "AskUserQuestion": "yes", "show_ui": "rating", "read_history": "recover-this", "search_history": "Inspect",
		} {
			if !strings.Contains(results[name], want) {
				t.Errorf("%s missing %q in %.180s", name, want, results[name])
			}
		}
		artifacts, err := s.ListArtifacts(ctx, th.ID)
		noError(t, err)
		if len(artifacts) != 3 {
			t.Fatal(artifacts)
		}
		for _, a := range artifacts {
			if a.RunID != run.ID || filepath.Dir(a.FilePath) != filepath.Join(s.ArtifactsDir, th.ID) {
				t.Fatal(a)
			}
			data, err := os.ReadFile(a.FilePath)
			noError(t, err)
			if a.Kind == "image" {
				_, err = png.Decode(bytes.NewReader(data))
				noError(t, err)
			} else if string(data) != "2-8" || a.PosterPath == "" {
				t.Fatal(a)
			}
		}
	})
}

func TestVideoChatImages(t *testing.T) {
	t.Run("user asks a chat model to inspect a captured frame", func(t *testing.T) {
		// Given Chat Completions with tool output limited to textual content
		s := agentFor(t, Config{})
		var step atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			if step.Add(1) == 1 {
				fmt.Fprint(w, "data: "+`{"id":"id-1","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"frame","type":"function","function":{"name":"capture_frames","arguments":"{\"timestamps\":[2]}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
				return
			}
			var req struct {
				Messages []struct {
					Role    string
					Content json.RawMessage
				}
			}
			if err := json.Unmarshal(b, &req); err != nil || len(req.Messages) < 4 {
				t.Error("malformed follow-up")
				return
			}
			last := req.Messages[len(req.Messages)-1]
			tool := req.Messages[len(req.Messages)-2]
			if last.Role != "user" || !strings.Contains(string(last.Content), "data:image/png;base64,") || tool.Role != "tool" || !strings.Contains(string(tool.Content), "artifact://") || strings.Contains(string(tool.Content), "iVBOR") {
				t.Error("frame was not sent as a vision attachment")
			}
			fmt.Fprint(w, "data: "+`{"id":"id-2","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"I see the frame"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()
		ctx := t.Context()
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "chat", Enabled: true, PresetID: "openai-chat", BaseURL: srv.URL, ModelID: "gpt-4o"}, "fixture-vision"))
		// Keep the independent title request out of this two-step vision exchange.
		th, err := s.CreateThread(ctx, "video", "Frame inspection")
		noError(t, err)
		// When a user sends a request through a per-window media adapter
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Inspect the frame", MediaContext: &videoFixture{}}, nil)
		// Then the viewer sees a generated answer and a single frame
		msg, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		if msg.Text != "I see the frame" || len(run.Tools) != 1 || run.Tools[0].Status != harness.ToolCompleted {
			t.Fatal(run, msg)
		}
	})
}

func TestAgentPreferences(t *testing.T) {
	t.Run("user keeps a customized sidebar and shared skill choice after restart", func(t *testing.T) {
		// Given initial sidebar defaults and an isolated shared directory
		ctx := t.Context()
		cfg := Config{DataDir: t.TempDir()}
		cfg.Host.Home = t.TempDir()
		s := agentFor(t, cfg)
		prefs, err := s.ListSkillPrefs(ctx)
		noError(t, err)
		if len(prefs) != 3 || prefs[0].SkillName != "overview" || !prefs[0].ShowInSidebar {
			t.Fatal(prefs)
		}
		// When the user unpins and disables overview, opts into shared skills, and restarts
		noError(t, s.SetSkillPref(ctx, harness.SkillPref{SkillName: "overview"}))
		noError(t, s.SetSharedSkillsEnabled(true))
		noError(t, s.Close())
		s = agentFor(t, cfg)
		// Then the library and tab preferences reflect their saved choices
		pref, err := s.Store.GetSkillPref(ctx, "overview")
		noError(t, err)
		if !s.SharedSkillsEnabled() || pref.Enabled || pref.ShowInSidebar {
			t.Fatal(pref)
		}
		noError(t, s.SetSharedSkillsEnabled(false))
		if s.SharedSkillsEnabled() {
			t.Fatal("shared skills still enabled")
		}
		if got := ResolvePromptUILanguage("{UI_LANGUAGE} {{uiLanguage}}", "zh-Hans"); got != "中文 中文" {
			t.Fatal(got)
		}
	})
}
