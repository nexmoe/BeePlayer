package agentpane

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

func writeTestPNG(t *testing.T, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	p := filepath.Join(t.TempDir(), "frame.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return p
}

func countNonUniformPixels(img *image.RGBA, rect ui.Rect) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(rect.X)+2)
	y0 := max(b.Min.Y, int(rect.Y)+2)
	x1 := min(b.Max.X, int(rect.X+rect.W)-2)
	y1 := min(b.Max.Y, int(rect.Y+rect.H)-2)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	base := img.RGBAAt(x0, y0)
	diff := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			if px != base {
				diff++
			}
		}
	}
	return diff
}

func clickProseSubstring(t *testing.T, tt *ui.Tester, whole, sub string, fontSize float32) {
	t.Helper()
	r, ok := tt.Find(whole)
	if !ok {
		t.Fatalf("no %q in %q", whole, tt.Texts())
	}
	i := strings.Index(whole, sub)
	if i < 0 {
		t.Fatalf("%q not found in %q", sub, whole)
	}
	var x float32
	probe := ui.NewTester(func() {
		c := ui.Current()
		attrs := s.FontSize(fontSize)
		x = c.ShapeText(whole[:i], attrs, 0).Width + c.ShapeText(sub, attrs, 0).Width/2
	}, 10, 10)
	probe.Close()
	tt.ClickAt(ui.Point{X: r.X + x, Y: r.Y + r.H/2})
	tt.Frame()
}

func TestActivitySegmentGroupingAndPhaseFilter(t *testing.T) {
	// Verify deriveMessageGroups and phase clustering rules.
	parts := []harness.Part{
		{Type: harness.PartReasoning, Text: "First inspect the transcript and video metadata."},
		{
			Type:       harness.PartToolCall,
			ToolCallID: "tc-read",
			ToolName:   "read_transcript",
			State:      string(harness.ToolCompleted),
			Input:      map[string]any{"startSec": 720, "endSec": 780},
			Output:     map[string]any{"lines": 24, "atSec": 754},
		},
		{
			Type:       harness.PartToolCall,
			ToolCallID: "tc-mcp-read",
			ToolName:   "mcp__notion__search_pages",
			MCPServer:  "notion",
			MCPTool:    "search_pages",
			State:      string(harness.ToolCompleted),
			Input:      map[string]any{"query": "HDR tone mapping"},
			Output:     "Found 2 matching notes",
		},
		{
			Type:       harness.PartToolCall,
			ToolCallID: "tc-skill",
			ToolName:   "Skill",
			SkillName:  "translate",
			State:      string(harness.ToolCompleted),
			Input:      map[string]any{"skill": "translate"},
		},
		{
			Type:       harness.PartToolCall,
			ToolCallID: "tc-frames",
			ToolName:   "capture_frames",
			State:      string(harness.ToolCompleted),
			Input:      map[string]any{"atSec": 754},
			Output:     map[string]any{"captured": true},
		},
		{
			Type:       harness.PartToolCall,
			ToolCallID: "tc-mcp-write",
			ToolName:   "mcp__notion__create_page",
			MCPServer:  "notion",
			MCPTool:    "create_page",
			State:      string(harness.ToolCompleted),
		},
		{Type: harness.PartText, Text: "Here is the summary."},
		{
			Type:       harness.PartToolCall,
			ToolCallID: "tc-ui",
			ToolName:   "show_ui",
			UISpec:     &harness.UISpec{Type: "InfoCard", Title: "Note"},
		},
		{
			Type: harness.PartCompaction,
			Checkpoint: &harness.Checkpoint{
				Goal:    "Summarize tone mapping section",
				Summary: "Compacted 12 earlier turns.",
			},
		},
	}

	groups := deriveMessageGroups(parts)
	if len(groups) != 4 {
		t.Fatalf("len(groups) = %d, want 4 (activity, text, standalone, compaction)", len(groups))
	}
	if groups[0].Kind != agentGroupActivity {
		t.Fatalf("group[0].Kind = %v, want agentGroupActivity", groups[0].Kind)
	}
	// Expect phases: thinking -> exploring (read_transcript, notion/search_pages, Skill) -> making (capture_frames) -> running (notion/create_page).
	wantPhases := []agentPhaseKind{agentPhaseThinking, agentPhaseExploring, agentPhaseMaking, agentPhaseRunning}
	if len(groups[0].Phases) != len(wantPhases) {
		t.Fatalf("len(phases) = %d, want %d (%+v)", len(groups[0].Phases), len(wantPhases), groups[0].Phases)
	}
	for i, want := range wantPhases {
		if groups[0].Phases[i].Kind != want {
			t.Errorf("phase[%d] = %q, want %q", i, groups[0].Phases[i].Kind, want)
		}
	}
	if groups[1].Kind != agentGroupText || groups[2].Kind != agentGroupStandaloneTool || groups[3].Kind != agentGroupCompaction {
		t.Fatalf("unexpected trailing group kinds: %v, %v, %v", groups[1].Kind, groups[2].Kind, groups[3].Kind)
	}

	// Render in headless Tester and verify phase avatar filter, tool detail expand, seek pill, and compaction divider.
	state := newReplyUIState()
	var seeked []float64
	msg := harness.Message{
		ID:         "msg-1",
		Role:       "assistant",
		ThinkingMs: 4200,
		Parts:      parts,
	}

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(chrome.Cinema.PanelBg), s.Padding(12)).Children(func() {
			renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
				SidebarWidth: 420,
				DisableAnim:  true,
				OnSeek:       func(sec float64) { seeked = append(seeked, sec) },
			})
		})
	}, 420, 800)
	t.Cleanup(tt.Close)

	// Completed message starts collapsed; summary label shows Thinking & 5 tools.
	if !tt.HasText("Thinking & 5 tools") {
		t.Fatalf("expected collapsed summary 'Thinking & 5 tools', got texts: %v", tt.Texts())
	}
	if tt.HasText("MCP · notion / search_pages") {
		t.Fatal("expected tool rows hidden while segment is collapsed")
	}

	// Click summary header -> opens timeline rail showing all phases & Alma Verb + Object tool rows.
	if err := tt.Click("Thinking & 5 tools"); err != nil {
		t.Fatalf("Click activity summary header: %v", err)
	}
	tt.Frame()
	if !tt.HasText("transcript 12:00–13:00") || !tt.HasText("MCP · notion / search_pages") || !tt.HasText("translate") || !tt.HasText("12:34") {
		t.Fatalf("expected timeline tool rows visible after opening rail, got texts: %v", tt.Texts())
	}

	// Toggle Timeline view button -> filters to last phase, hiding earlier exploring tools.
	if err := tt.Click("Timeline view"); err != nil {
		t.Fatalf("Click Timeline view: %v", err)
	}
	tt.Frame()
	if tt.HasText("transcript 12:00–13:00") {
		t.Fatal("expected earlier exploring tool hidden when Timeline view focuses last phase")
	}
	if !tt.HasText("MCP · notion / create_page") {
		t.Fatalf("expected last phase tool visible, got texts: %v", tt.Texts())
	}

	// Toggle Timeline view again -> restores full timeline.
	if err := tt.Click("Timeline view"); err != nil {
		t.Fatalf("Click Timeline view to restore all: %v", err)
	}
	tt.Frame()
	if !tt.HasText("transcript 12:00–13:00") {
		t.Fatalf("expected transcript tool restored in full timeline, got texts: %v", tt.Texts())
	}

	// Expand Read transcript tool detail row.
	if err := tt.Click("Read transcript 12:00–13:00"); err != nil {
		t.Fatalf("Click Read transcript: %v", err)
	}
	tt.Frame()
	if !tt.HasText("INPUT") || !tt.HasText("OUTPUT") {
		t.Fatalf("expected INPUT and OUTPUT sections after clicking tool row, got: %v", tt.Texts())
	}

	// Click [12:34 ↗] seek pill inside Read transcript row.
	if err := tt.Click("Seek to 12:34"); err != nil {
		t.Fatalf("Click Seek to 12:34: %v", err)
	}
	if len(seeked) != 1 || seeked[0] != 754 {
		t.Fatalf("seeked = %v, want [754]", seeked)
	}

	// Click compaction divider pill to expand summary.
	if err := tt.Click("Context Compacted"); err != nil {
		t.Fatalf("Click Context Compacted: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Compacted 12 earlier turns.") {
		t.Fatalf("expected compaction summary text after expanding, got: %v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestActivitySegmentAutoCollapseAndManualOverride(t *testing.T) {
	state := newReplyUIState()
	live1 := ui.NewSignal(true)
	live2 := ui.NewSignal(true)

	g1 := deriveMessageGroups([]harness.Part{
		{Type: harness.PartReasoning, Text: "Analyzing"},
	})[0]
	g2 := deriveMessageGroups([]harness.Part{
		{Type: harness.PartReasoning, Text: "Checking"},
	})[0]

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderActivitySegment(state, "auto-msg", g1, 0, nil, live1, replyOptions{})
			renderActivitySegment(state, "manual-msg", g2, 0, nil, live2, replyOptions{})
		})
	}, 420, 600)
	t.Cleanup(tt.Close)

	// Pure reasoning starts open while streaming.
	if !tt.HasText("Analyzing") || !tt.HasText("Checking") {
		t.Fatalf("expected both streaming segments open initially, texts: %v", tt.Texts())
	}

	// User manually toggles manual-msg (close then re-open -> userToggled=true).
	seg2 := state.segmentState("manual-msg:0", true)
	seg2.userToggled = true

	// Finish streaming on both.
	live1.Set(false)
	live2.Set(false)
	tt.Frame()

	// At 500ms (< 1s delay), auto-msg is STILL open.
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("Analyzing") {
		t.Fatal("expected auto-msg to stay open before 1s delayed auto-collapse")
	}

	// After 1s delay, auto-msg begins smooth spring collapse; once settled it unmounts while manual-msg stays open!
	tt.Advance(700 * time.Millisecond)
	seg1 := state.segmentState("auto-msg:0", true)
	if seg1.open.Peek() {
		t.Fatal("expected auto-msg open signal to flip false after 1s delay")
	}
	tt.Advance(600 * time.Millisecond)
	if tt.HasText("Analyzing") {
		t.Fatal("expected auto-msg to auto-collapse and unmount after 1s delay + spring settle")
	}
	if !tt.HasText("Checking") {
		t.Fatal("expected manual-msg to remain open due to userToggled override")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestToolActivityFolding(t *testing.T) {
	// Given a long list after some prose, including a failed and a denied call.
	parts := []harness.Part{{Type: harness.PartText, Text: "Inspecting plugins."}}
	for i := range 16 {
		parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "mcp__beeplayer_builtin__plugin_list",
			ToolCallID: fmt.Sprintf("list-%d", i), State: string(harness.ToolCompleted)})
	}
	parts[2].State, parts[2].IsError = "output-error", true
	parts[3].State = "denied"
	parts[16].State = string(harness.ToolRunning)
	msg := harness.Message{ID: "many-tools", Role: "assistant", Parts: parts}
	stream := ui.NewSignalFunc(msg, nil)
	live := ui.NewSignal(true)
	state := newReplyUIState()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			renderStreamingAssistantMessageParts(state, stream, nil, nil, live, replyOptions{SidebarWidth: 420})
		})
	}, 420, 1100)
	t.Cleanup(tt.Close)
	tt.Frame()
	if _, open := tt.Find("Alma Collapse Region"); !open {
		t.Fatalf("live tool rail stayed folded: %v", tt.Texts())
	}

	// When the answer starts, the activity stays open until completion.
	msg.Parts = append(append([]harness.Part(nil), parts...), harness.Part{Type: harness.PartText, Text: "Done."})
	msg.Parts[16].State = string(harness.ToolCompleted)
	stream.Set(msg)
	tt.Advance(time.Second)
	if _, open := tt.Find("Alma Collapse Region"); !open || !tt.HasText("16 tools used") {
		t.Fatalf("expected a held activity: %v", tt.Texts())
	}

	// A user can still choose to close and reopen a held phase.
	if err := tt.Click("Collapse activity"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	// Then a manual expansion survives completion and the transition to history.
	if err := tt.Click("Expand activity"); err != nil {
		t.Fatal(err)
	}
	live.Set(false)
	tt.Advance(2 * time.Second)
	if _, open := tt.Find("Alma Collapse Region"); !open {
		t.Fatalf("manual expansion lost: %v", tt.Texts())
	}
	history := ui.NewTester(func() {
		renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{SidebarWidth: 420})
	}, 420, 1100)
	t.Cleanup(history.Close)
	if err := history.Click("Collapse activity"); err != nil {
		t.Fatalf("manual choice lost in history: %v, %v", err, history.Texts())
	}
	history.Advance(time.Second)
	if _, open := history.Find("Alma Collapse Region"); open {
		t.Fatal("manual collapse did not hide details")
	}
}

func TestToolActivityOpensForApproval(t *testing.T) {
	// Given a live reasoning segment that transitions into a tool call.
	msg := harness.Message{ID: "ask", Role: "assistant", Parts: []harness.Part{
		{Type: harness.PartReasoning, State: "streaming", Text: "Checking"},
	}}
	stream := ui.NewSignalFunc(msg, nil)
	live := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		renderStreamingAssistantMessageParts(newReplyUIState(), stream, nil, nil, live, replyOptions{DisableAnim: true, SidebarWidth: 420})
	}, 420, 700)
	t.Cleanup(tt.Close)
	tool := harness.Part{Type: harness.PartToolCall, ToolCallID: "clip", ToolName: "create_clip", State: string(harness.ToolRunning)}
	update := func() {
		msg.Parts = []harness.Part{msg.Parts[0], tool}
		stream.Set(msg)
		tt.Frame()
	}
	update()
	for _, action := range []string{"Collapse activity", "Expand activity", "Collapse activity"} {
		if err := tt.Click(action); err != nil {
			t.Fatalf("click %s: %v, %v", action, err, tt.Texts())
		}
		tt.Frame()
	}

	// When a decision is required, even a manually collapsed rail reveals the card.
	tool.State = "approval-requested"
	tool.Approval = &harness.ApprovalRequest{ID: "ask-clip", ToolName: tool.ToolName, Reason: "Confirm export"}
	update()
	if !tt.HasText("Confirm export") || !tt.HasText("Allow") {
		t.Fatalf("approval hidden: %v", tt.Texts())
	}
	// The next request can arrive in the same update as the first decision.
	if err := tt.Click("Collapse activity"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tool.ToolCallID = "another-clip"
	tool.Approval = &harness.ApprovalRequest{ID: "ask-again", ToolName: tool.ToolName, Reason: "Confirm second export"}
	update()
	if !tt.HasText("Confirm second export") {
		t.Fatalf("next approval hidden: %v", tt.Texts())
	}

	// Then the resolved request no longer holds the list open.
	tool.State = "denied"
	live.Set(false)
	update()
	if _, folded := tt.Find("Expand activity"); !folded || tt.HasText("Confirm second export") {
		t.Fatalf("resolved approval kept the rail open: %v", tt.Texts())
	}
}

func TestInlineToolApprovalCard(t *testing.T) {
	cases := []struct {
		name       string
		button     string
		wantAction harness.ApprovalAction
		wantRem    bool
	}{
		{name: "allow", button: "Allow", wantAction: harness.ApprovalAllow, wantRem: false},
		{name: "allow_remember", button: "Allow & Remember", wantAction: harness.ApprovalAllow, wantRem: true},
		{name: "deny", button: "Deny", wantAction: harness.ApprovalDeny, wantRem: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := newReplyUIState()
			var got []harness.ApprovalDecision
			msg := harness.Message{
				ID:   "msg-app-" + tc.name,
				Role: "assistant",
				Parts: []harness.Part{
					{
						Type:       harness.PartToolCall,
						ToolCallID: "call-clip",
						ToolName:   "create_clip",
						State:      string(harness.ToolPendingApproval),
						Input:      map[string]any{"startSec": 60, "endSec": 90},
						Approval: &harness.ApprovalRequest{
							ID:       "req-" + tc.name,
							GrantKey: "create_clip",
							ToolName: "create_clip",
							Reason:   "Export a 30s video clip to disk",
							Input:    map[string]any{"startSec": 60, "endSec": 90},
						},
					},
				},
			}

			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
					renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
						DisableAnim: true,
						OnDecideTool: func(d harness.ApprovalDecision) {
							got = append(got, d)
						},
					})
				})
			}, 420, 500)
			t.Cleanup(tt.Close)

			// Pending approval auto-opens the segment and displays the inline approval card.
			if !tt.HasText("Export a 30s video clip to disk") {
				t.Fatalf("expected approval reason visible, texts: %v", tt.Texts())
			}
			if err := tt.Click(tc.button); err != nil {
				t.Fatalf("Click %q: %v", tc.button, err)
			}
			tt.Frame()
			if len(got) != 1 {
				t.Fatalf("got %d decisions, want 1", len(got))
			}
			if got[0].RequestID != "req-"+tc.name || got[0].Action != tc.wantAction || got[0].Remember != tc.wantRem {
				t.Fatalf("decision = %+v, want requestID=%q action=%q remember=%v",
					got[0], "req-"+tc.name, tc.wantAction, tc.wantRem)
			}
		})
	}
}

func TestStandaloneUICardsChoiceAndAskUserQuestion(t *testing.T) {
	state := newReplyUIState()
	type respRecord struct {
		text string
		resp harness.UIResponse
	}
	var responses []respRecord

	msg := harness.Message{
		ID:   "msg-ui-cards",
		Role: "assistant",
		Parts: []harness.Part{
			{
				Type:       harness.PartToolCall,
				ToolCallID: "ui-choice",
				ToolName:   "show_ui",
				UISpec: &harness.UISpec{
					Type:        "ChoiceCard",
					Title:       "Choose summary style",
					Description: "Pick how detailed you want the notes.",
					Questions: []harness.UIQuestion{
						{
							ID: "style",
							Options: []harness.UIOption{
								{Value: "concise", Label: "Concise bullets"},
								{Value: "deep", Label: "Deep technical breakdown"},
							},
						},
					},
				},
			},
			{
				Type:       harness.PartToolCall,
				ToolCallID: "ui-ask",
				RequestID:  "pending-1",
				State:      "input-requested",
				ToolName:   "AskUserQuestion",
				UISpec: &harness.UISpec{
					Type:  "AskUserQuestion",
					Title: "Subtitle Language",
					Questions: []harness.UIQuestion{
						{
							ID:       "lang",
							Question: "Which subtitle track should I translate?",
							Options: []harness.UIOption{
								{Value: "en", Label: "English track"},
								{Value: "ja", Label: "Japanese track"},
							},
						},
					},
				},
			},
			{
				Type:       harness.PartToolCall,
				ToolCallID: "ui-stack",
				ToolName:   "show_ui",
				UISpec: &harness.UISpec{
					Type:  "Stack",
					Title: "Workflow Status",
					Schema: map[string]any{
						"children": []any{
							map[string]any{
								"type":        "AgentProgress",
								"title":       "Extracting chapters",
								"description": "2 of 3 steps complete",
								"schema":      map[string]any{"progress": 67},
							},
							map[string]any{
								"type":  "MediaSettings",
								"title": "Playback Options",
								"schema": map[string]any{
									"settings": []any{
										map[string]any{"key": "hdr", "label": "HDR Tone Map", "value": true},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
				DisableAnim: true,
				OnUIRespond: func(text string, resp harness.UIResponse) {
					responses = append(responses, respRecord{text: text, resp: resp})
				},
			})
		})
	}, 420, 900)
	t.Cleanup(tt.Close)

	// 1. Click ChoiceCard option -> immediately invokes OnUIRespond.
	if err := tt.Click("Deep technical breakdown"); err != nil {
		t.Fatalf("Click ChoiceCard option: %v", err)
	}
	tt.Frame()
	if len(responses) != 1 || responses[0].resp.RequestID != "ui-choice" || responses[0].resp.Action != "accept" {
		t.Fatalf("ChoiceCard response = %+v", responses)
	}
	if len(responses[0].resp.Answers) != 1 || len(responses[0].resp.Answers[0].Selected) != 1 || responses[0].resp.Answers[0].Selected[0] != "deep" {
		t.Fatalf("ChoiceCard answers = %+v, want [deep]", responses[0].resp.Answers)
	}

	// 2. Select AskUserQuestion option + click Submit.
	if err := tt.Click("Japanese track"); err != nil {
		t.Fatalf("Click AskUserQuestion option: %v", err)
	}
	if err := tt.Click("Submit"); err != nil {
		t.Fatalf("Click Submit: %v", err)
	}
	tt.Frame()
	if len(responses) != 2 || responses[1].text != "" || responses[1].resp.RequestID != "pending-1" || responses[1].resp.Action != "accept" {
		t.Fatalf("AskUserQuestion response = %+v", responses)
	}
	if len(responses[1].resp.Answers) != 1 || responses[1].resp.Answers[0].Selected[0] != "ja" {
		t.Fatalf("AskUserQuestion answers = %+v, want [ja]", responses[1].resp.Answers)
	}

	// 3. Verify Stack children (AgentProgress & MediaSettings) rendered and Apply responds.
	if !tt.HasText("Extracting chapters") || !tt.HasText("67%") || !tt.HasText("HDR Tone Map") {
		t.Fatalf("expected Stack children rendered, texts: %v", tt.Texts())
	}
	if err := tt.Click("Apply"); err != nil {
		t.Fatalf("Click MediaSettings Apply: %v", err)
	}
	if len(responses) != 3 || responses[2].resp.Values["hdr"] != true {
		t.Fatalf("MediaSettings response = %+v", responses)
	}
}

func TestAgentProseMarkdownStreamSeekTableAndArtifacts(t *testing.T) {
	pngPath := writeTestPNG(t, 120, 80, color.RGBA{R: 48, G: 132, B: 224, A: 255})
	state := newReplyUIState()

	textSig := ui.NewSignal("")
	doneSig := ui.NewSignal(false)
	var seeked []float64
	var savedCSV string
	var savedArtifact []agent.ArtifactRef
	revealed := false

	arts := []agent.ArtifactRef{
		{
			ID:       "art-frame-1",
			RunID:    "run-1",
			Kind:     "image",
			Name:     "HDR Comparison Frame",
			FilePath: pngPath,
			StartSec: 754,
			EndSec:   760,
			Width:    120,
			Height:   80,
		},
	}

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderResponseBody(state, "resp-1", textSig, doneSig, arts, "run-1", true, replyOptions{
				SidebarWidth: 460,
				OnSeek:       func(sec float64) { seeked = append(seeked, sec) },
				OnSaveTableCSV: func(csvData string) {
					savedCSV = csvData
				},
				OnSaveArtifact: func(a agent.ArtifactRef) {
					savedArtifact = append(savedArtifact, a)
				},
				OnRevealed: func(rev bool) {
					revealed = rev
				},
			})
		})
	}, 460, 900)
	t.Cleanup(tt.Close)

	full := strings.Join([]string{
		"## Tone Mapping Comparison",
		"",
		"Jump directly to 12:34 to inspect highlight roll-off.",
		"",
		"| Curve | Shadow | Highlight |",
		"| --- | --- | --- |",
		"| Spline | Rich | Smooth |",
		"| BT.2390 | Balanced | Crisp |",
		"",
		"See captured frame: artifact://art-frame-1",
	}, "\n")

	// Stream incrementally.
	for i := 20; i <= len(full); i += 35 {
		textSig.Set(full[:i])
		tt.Advance(25 * time.Millisecond)
	}
	textSig.Set(full)
	doneSig.Set(true)
	tt.Advance(900 * time.Millisecond)

	if !revealed {
		t.Fatal("expected OnRevealed(true) after streaming finished and revealed")
	}

	// Click the normalized beeplayer://seek?t=754 link ("12:34") inside the prose paragraph.
	clickProseSubstring(t, tt, "Jump directly to 12:34 to inspect highlight roll-off.", "12:34", 14)
	if len(seeked) != 1 || seeked[0] != 754 {
		t.Fatalf("seeked after link click = %v, want [754]", seeked)
	}

	// Hover table and test Copy Markdown + CSV export buttons.
	if err := tt.Hover("Table"); err != nil {
		t.Fatalf("Hover Table: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Copy table"); err != nil {
		t.Fatalf("Click Copy table: %v", err)
	}
	if clip := tt.Clipboard(); !strings.Contains(clip, "| Spline | Rich | Smooth |") {
		t.Fatalf("clipboard markdown table = %q", clip)
	}
	if err := tt.Click("Export table CSV"); err != nil {
		t.Fatalf("Click Export table CSV: %v", err)
	}
	if !strings.Contains(savedCSV, "Curve,Shadow,Highlight") || !strings.Contains(savedCSV, "Spline,Rich,Smooth") {
		t.Fatalf("savedCSV = %q", savedCSV)
	}

	// Wait briefly for async PNG decode and verify artifact card seek & save callbacks.
	for i := 0; i < 20; i++ {
		tt.Advance(15 * time.Millisecond)
		if state.loadArtifactBitmap(pngPath).Peek() != nil {
			break
		}
	}
	if err := tt.Click("Seek artifact 12:34–12:40"); err != nil {
		t.Fatalf("Click artifact seek button: %v", err)
	}
	if len(seeked) != 2 || seeked[1] != 754 {
		t.Fatalf("seeked after artifact click = %v, want [754 754]", seeked)
	}
	if err := tt.Click("Save artifact"); err != nil {
		t.Fatalf("Click Save artifact: %v", err)
	}
	if len(savedArtifact) != 1 || savedArtifact[0].ID != "art-frame-1" {
		t.Fatalf("savedArtifact = %+v, want art-frame-1", savedArtifact)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAgentMermaidFlowchartMindmapAndFallback(t *testing.T) {
	col := merPalette(chrome.Cinema)

	// Verify all 7 diagram families parse into valid positive-sized diagrams.
	diagrams := map[string]string{
		"flowchart": "flowchart TD\n  A[Video Input] --> B{HDR?}\n  B -->|Yes| C[Tone Map]\n  B -->|No| D[Pass Through]",
		"sequence":  "sequenceDiagram\n  participant U as User\n  participant A as Agent\n  U->>A: Summarize 12:34\n  A-->>U: Summary ready",
		"state":     "stateDiagram-v2\n  [*] --> Idle\n  Idle --> Streaming : send\n  Streaming --> [*]",
		"class":     "classDiagram\n  class MediaContext {\n    +SeekTo(sec)\n    +CaptureFrame()\n  }\n  MediaContext <|-- PlayerMediaContext",
		"er":        "erDiagram\n  THREAD ||--o{ MESSAGE : contains\n  THREAD {\n    string id\n    string media_key\n  }",
		"xychart":   "xychart-beta\n  title \"Bitrate\"\n  x-axis [0m, 5m, 10m]\n  y-axis \"Mbps\" 0 --> 20\n  bar [8, 15, 12]\n  line [7, 14, 11]",
		"mindmap":   "mindmap\n  root((视频核心架构))\n    硬件解码\n      VideoToolbox 零拷贝\n      Vulkan HDR 色彩映射\n    AI 助手\n      字幕检索与时间戳跳转\n      原生思维导图与摘要\n    播放体验\n      低延迟进度条",
	}

	// Render flowchart + mindmap + malformed fallback in headless Tester to verify painting & controls.
	mdSrc := strings.Join([]string{
		"```mermaid",
		diagrams["flowchart"],
		"```",
		"",
		"```mermaid",
		diagrams["mindmap"],
		"```",
		"",
		"```mermaid",
		"flowchart TD",
		"  A -->",
		"```",
	}, "\n")

	state := newReplyUIState()
	tt := ui.NewTester(func() {
		// Validate all 7 diagram parsers inside a UI context where ui.ShapeText is live.
		for name, src := range diagrams {
			d, ok := parseAgentMermaid(src, col)
			if !ok || d == nil || d.w <= 0 || d.h <= 0 {
				t.Errorf("parseAgentMermaid(%s) failed: ok=%v diag=%+v", name, ok, d)
			}
		}
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderResponseBody(state, "mer-test", ui.NewSignal(mdSrc), ui.NewSignal(true), nil, "", false, replyOptions{
				SidebarWidth: 540,
				DisableAnim:  true,
			})
		})
	}, 540, 1000)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify canvas painted non-uniform pixels (nodes, edges, mindmap Bezier curves).
	canvasRect, ok := tt.Find("Mermaid canvas")
	if !ok {
		t.Fatal("expected Mermaid canvas element")
	}
	img := tt.Image()
	if px := countNonUniformPixels(img, canvasRect); px < 100 {
		t.Fatalf("expected rich painted Mermaid pixels in %+v, got only %d non-uniform pixels", canvasRect, px)
	}

	// Verify malformed block fell back gracefully to highlighted code ("Code, mermaid").
	if _, ok := tt.Find("Code, mermaid"); !ok {
		t.Fatal("expected malformed mermaid block to fall back to highlighted code block")
	}

	// Test hover toolbar zoom-in -> 125%, zoom-out -> 100%, drag-to-pan, reset, and copy.
	if err := tt.Hover("Mermaid diagram"); err != nil {
		t.Fatalf("Hover Mermaid diagram: %v", err)
	}
	tt.Frame()
	if !tt.HasText("100%") {
		t.Fatalf("expected initial 100%% zoom indicator, texts: %v", tt.Texts())
	}
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatalf("Click Zoom in: %v", err)
	}
	tt.Frame()
	if !tt.HasText("125%") {
		t.Fatalf("expected 125%% after Zoom in, texts: %v", tt.Texts())
	}
	if err := tt.Click("Zoom out"); err != nil {
		t.Fatalf("Click Zoom out: %v", err)
	}
	tt.Frame()
	if !tt.HasText("100%") {
		t.Fatalf("expected 100%% after Zoom out, texts: %v", tt.Texts())
	}
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatalf("Click Zoom in again: %v", err)
	}
	tt.Frame()

	// Drag to pan on the diagram canvas.
	center := ui.Point{X: canvasRect.X + canvasRect.W/2, Y: canvasRect.Y + canvasRect.H/2}
	tt.Drag(center, ui.Point{X: center.X + 40, Y: center.Y + 20})
	tt.Frame()

	if err := tt.Click("Reset view"); err != nil {
		t.Fatalf("Click Reset view: %v", err)
	}
	tt.Frame()
	if !tt.HasText("100%") {
		t.Fatalf("expected 100%% after Reset view, texts: %v", tt.Texts())
	}

	if err := tt.Click("Copy Mermaid source"); err != nil {
		t.Fatalf("Click Copy Mermaid source: %v", err)
	}
	if clip := tt.Clipboard(); !strings.Contains(clip, "Video Input") {
		t.Fatalf("expected copied Mermaid source in clipboard, got %q", clip)
	}

	// Advance past copy timer so zero dangling timers remain.
	tt.Advance(2100 * time.Millisecond)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAgentReplyStreamingReactiveCleanlinessAndWidths(t *testing.T) {
	state := newReplyUIState()

	// Static historical messages.
	var history []harness.Message
	for i := 0; i < 5; i++ {
		history = append(history, harness.Message{
			ID:         fmt.Sprintf("hist-%d", i),
			Role:       "assistant",
			ThinkingMs: 2100,
			Parts: []harness.Part{
				{Type: harness.PartReasoning, Text: fmt.Sprintf("Historical thought #%d", i)},
				{Type: harness.PartToolCall, ToolCallID: fmt.Sprintf("ht-%d", i), ToolName: "get_video_info", State: string(harness.ToolCompleted)},
				{Type: harness.PartText, Text: fmt.Sprintf("Historical reply #%d referencing 01:%02d.", i, i*10)},
			},
		})
	}

	activeMsgSig := ui.NewSignalFunc(harness.Message{
		ID:   "active-1",
		Role: "assistant",
		Parts: []harness.Part{
			{Type: harness.PartReasoning, Text: "Reading transcript for active question."},
			{Type: harness.PartToolCall, ToolCallID: "act-t1", ToolName: "read_transcript", State: string(harness.ToolCompleted), Input: map[string]any{"startSec": 0, "endSec": 120}},
			{Type: harness.PartText, Text: "Starting response..."},
		},
	}, nil)
	activeStreamSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(chrome.Cinema.PanelBg), s.Padding(12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
				for _, hmsg := range history {
					renderAssistantMessageParts(state, hmsg, nil, nil, false, replyOptions{
						SidebarWidth: 420,
						DisableAnim:  true,
					})
				}
				renderStreamingAssistantMessageParts(state, activeMsgSig, nil, nil, activeStreamSig, replyOptions{
					SidebarWidth: 420,
				})
			})
		})
	}, 420, 820)
	t.Cleanup(tt.Close)

	// Stream 30 incremental text updates into the active message.
	var body strings.Builder
	body.WriteString("### Live Analysis\n\n")
	for step := 1; step <= 30; step++ {
		fmt.Fprintf(&body, "Chunk %d at 02:%02d explains color grading detail. ", step, step%60)
		cur := activeMsgSig.Peek()
		nextParts := append([]harness.Part(nil), cur.Parts...)
		nextParts[len(nextParts)-1].Text = body.String()
		cur.Parts = nextParts
		activeMsgSig.Set(cur)
		tt.Advance(30 * time.Millisecond)
	}
	activeStreamSig.Set(false)
	tt.Advance(1200 * time.Millisecond)

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("expected 0 Untracked reads across 30 streaming updates, got %d: %v", len(u), u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("expected 0 OwnedWrites across 30 streaming updates, got %d: %v", len(w), w)
	}

	// Render clean PNG at 420px and 640px widths.
	for _, width := range []float32{420, 640} {
		tt.Resize(width, 820)
		tt.Frame()
		img := tt.Image()
		if img == nil || img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
			t.Fatalf("invalid rendered image at width %v", width)
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			t.Fatalf("png.Encode at width %v failed: %v", width, err)
		}
		if pngBuf.Len() < 1024 {
			t.Fatalf("rendered PNG at width %v unexpectedly tiny (%d bytes)", width, pngBuf.Len())
		}
	}
}

func TestStreamingEmptyMessageShowsImmediateThinkingHeader(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parts []harness.Part
	}{
		{name: "empty_parts", parts: nil},
		{name: "step_start_only", parts: []harness.Part{{Type: harness.PartStepStart}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newReplyUIState()
			msgSig := ui.NewSignalFunc(harness.Message{
				ID:    "empty-stream-" + tc.name,
				Role:  "assistant",
				Parts: tc.parts,
			}, nil)
			streamSig := ui.NewSignal(true)

			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
					renderStreamingAssistantMessageParts(state, msgSig, nil, nil, streamSig, replyOptions{
						SidebarWidth: 420,
						DisableAnim:  true,
					})
				})
			}, 420, 400)
			t.Cleanup(tt.Close)

			if !tt.HasText("Thinking...") {
				t.Fatalf("expected immediate 'Thinking...' at t=0ms, got texts: %v", tt.Texts())
			}
			if !tt.HasText("Alma orb thinking") {
				t.Fatalf("expected 3D Rubik orb 'Alma orb thinking' at t=0ms, got texts: %v", tt.Texts())
			}
			rect, ok := tt.Find("Thinking...")
			if !ok || rect.H <= 0 || rect.W <= 0 {
				t.Fatalf("expected non-zero height Thinking... header at t=0ms, got ok=%v rect=%+v", ok, rect)
			}

			// Transition to a completed tool call while still streaming -> w5ActOrb ("Following the thread") appears.
			msgSig.Set(harness.Message{
				ID:   "empty-stream-" + tc.name,
				Role: "assistant",
				Parts: []harness.Part{
					{Type: harness.PartToolCall, ToolCallID: "tc1", ToolName: "get_video_info", State: string(harness.ToolCompleted)},
				},
			})
			tt.Frame()
			if !tt.HasText("Following the thread") || !tt.HasText("Alma orb following") {
				t.Fatalf("expected w5ActOrb 'Following the thread' beneath completed tool segment while streaming, texts: %v", tt.Texts())
			}

			streamSig.Set(false)
			tt.Frame()
		})
	}
}

func TestActivitySegmentHeaderLeftAlignedNoGiantGap(t *testing.T) {
	state := newReplyUIState()
	msg := harness.Message{
		ID:         "msg-align",
		Role:       "assistant",
		ThinkingMs: 4200,
		Parts: []harness.Part{
			{Type: harness.PartReasoning, Text: "Checking layout alignment."},
			{Type: harness.PartToolCall, ToolCallID: "t1", ToolName: "read_transcript", State: string(harness.ToolCompleted)},
			{Type: harness.PartToolCall, ToolCallID: "t2", ToolName: "get_video_info", State: string(harness.ToolCompleted)},
			{Type: harness.PartToolCall, ToolCallID: "t3", ToolName: "capture_frames", State: string(harness.ToolCompleted)},
		},
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
				SidebarWidth: 520,
				DisableAnim:  true,
			})
		})
	}, 520, 400)
	t.Cleanup(tt.Close)

	iconRect, ok := tt.Find("Activity icon")
	if !ok {
		t.Fatalf("expected 'Activity icon' in texts: %v", tt.Texts())
	}
	textRect, ok := tt.Find("Thinking & 3 tools")
	if !ok {
		t.Fatalf("expected 'Thinking & 3 tools' in texts: %v", tt.Texts())
	}
	gap := textRect.X - iconRect.X
	if gap < 0 || gap > 28 {
		t.Fatalf("expected left-aligned header text beside icon (textRect.X - iconRect.X <= 28), got %.2f (icon=%+v, text=%+v)", gap, iconRect, textRect)
	}
}

func TestStreamingInterleavedReasoningToolsAndTextZeroRemakes(t *testing.T) {
	state := newReplyUIState()
	msgSig := ui.NewSignalFunc(harness.Message{
		ID:   "interleave-1",
		Role: "assistant",
		Parts: []harness.Part{
			{Type: harness.PartReasoning, State: "streaming", Text: "Step 1: "},
			{Type: harness.PartToolCall, ToolCallID: "tc-a", ToolName: "read_transcript", State: string(harness.ToolRunning), Input: map[string]any{"startSec": 0, "endSec": 120}},
			{Type: harness.PartText, Text: "Initial answer: "},
		},
	}, nil)
	streamSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderStreamingAssistantMessageParts(state, msgSig, nil, nil, streamSig, replyOptions{
				SidebarWidth: 460,
			})
		})
	}, 460, 700)
	t.Cleanup(tt.Close)
	tt.Frame()
	baseRemakes := len(tt.Remakes())

	// Perform 30 rapid updates interleaving reasoning deltas, tool completion, and text deltas.
	var reasonBuf strings.Builder
	reasonBuf.WriteString("Step 1: ")
	var textBuf strings.Builder
	textBuf.WriteString("Initial answer: ")
	for step := 1; step <= 30; step++ {
		cur := msgSig.Peek()
		nextParts := append([]harness.Part(nil), cur.Parts...)
		switch step % 3 {
		case 1:
			fmt.Fprintf(&reasonBuf, "inspecting segment %d. ", step)
			nextParts[0].Text = reasonBuf.String()
		case 2:
			if step == 14 {
				nextParts[1].State = string(harness.ToolCompleted)
				nextParts[1].Output = map[string]any{"lines": 12}
			} else if step == 20 {
				nextParts[0].State = "done"
			}
			fmt.Fprintf(&textBuf, "point %d at 01:%02d, ", step, step)
			nextParts[2].Text = textBuf.String()
		case 0:
			fmt.Fprintf(&textBuf, "detail %d. ", step)
			nextParts[2].Text = textBuf.String()
		}
		cur.Parts = nextParts
		msgSig.Set(cur)
		tt.Advance(20 * time.Millisecond)
	}
	streamSig.Set(false)
	tt.Advance(1200 * time.Millisecond)

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("expected 0 Untracked reads, got %d: %v", len(u), u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("expected 0 OwnedWrites, got %d: %v", len(w), w)
	}

	// Verify zero large/excessive remakes of markdown.Stream or message tree during the 30 rapid updates.
	for _, rm := range tt.Remakes()[baseRemakes:] {
		if rm.Remade() && rm.Made > 50 {
			t.Fatalf("unexpected large remake during streaming (%d nodes at %s, cause=%v)", rm.Made, rm.At, rm.Cause)
		}
	}
	if !tt.HasText("detail 30.") {
		t.Fatalf("expected final streamed text present, texts: %v", tt.Texts())
	}
}

func TestActivitySegmentChineseLocaleToolCount(t *testing.T) {
	prev := i18n.Locale()
	i18n.ApplyLocale(i18n.LangChineseSimplified)
	t.Cleanup(func() {
		i18n.ApplyLocale(prev)
	})

	state := newReplyUIState()
	msg := harness.Message{
		ID:   "msg-zh",
		Role: "assistant",
		Parts: []harness.Part{
			{Type: harness.PartToolCall, ToolCallID: "z1", ToolName: "get_video_info", State: string(harness.ToolCompleted)},
			{Type: harness.PartToolCall, ToolCallID: "z2", ToolName: "read_transcript", State: string(harness.ToolCompleted)},
			{Type: harness.PartToolCall, ToolCallID: "z3", ToolName: "capture_frames", State: string(harness.ToolCompleted)},
		},
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
				SidebarWidth: 420,
				DisableAnim:  true,
			})
		})
	}, 420, 400)
	t.Cleanup(tt.Close)
	tt.SetLocale(i18n.LangChineseSimplified)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.Frame()

	if !tt.HasText("使用了 3 个工具") {
		t.Fatalf("expected Chinese summary '使用了 3 个工具', got texts: %v", tt.Texts())
	}
	if tt.HasText("tools") || tt.HasText("tool") {
		t.Fatalf("unexpected mixed English 'tool/tools' in Chinese locale: %v", tt.Texts())
	}
}

func TestAlmaAllSix3DOrbsRenderCleanly(t *testing.T) {
	kinds := []almaOrbKind{
		almaOrbThinking,
		almaOrbFollowing,
		almaOrbSearching,
		almaOrbSkills,
		almaOrbTools,
		almaOrbCompacting,
	}

	for _, disableAnim := range []bool{false, true} {
		mode := "animated"
		if disableAnim {
			mode = "static"
		}
		t.Run(mode, func(t *testing.T) {
			tt := ui.NewTester(func() {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Padding(16),
					s.Gap(12),
					s.Background(chrome.Cinema.PanelBg),
					s.Align(s.Center),
				).Children(func() {
					for _, k := range kinds {
						renderAlmaLoadingOrb(k, 24, true, disableAnim)
					}
				})
			}, 320, 80)
			t.Cleanup(tt.Close)

			tt.Frame()
			for i := 0; i < 6; i++ {
				tt.Advance(40 * time.Millisecond)
			}
			img := tt.Image()
			for _, k := range kinds {
				label := "Alma orb " + k.String()
				rect, ok := tt.Find(label)
				if !ok || rect.W <= 0 || rect.H <= 0 {
					t.Fatalf("missing or zero-sized orb %q: ok=%v rect=%+v", label, ok, rect)
				}
				if px := countNonUniformPixels(img, rect); px < 10 {
					t.Fatalf("expected non-blank 3D dots for %q (%s), got only %d non-uniform pixels in %+v",
						label, mode, px, rect)
				}
			}
			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("unexpected untracked reads: %v", u)
			}
			if w := tt.OwnedWrites(); len(w) > 0 {
				t.Errorf("unexpected owned writes: %v", w)
			}
		})
	}
}

func TestAlmaShimmerTextCJKAndLatinZeroRemakes(t *testing.T) {
	// Verify exact Alma mpShimmerBand curve math.
	if b := almaShimmerBand(0.5, 0.4285714); b < 0.99 {
		t.Fatalf("expected peak shimmer band ~1.0 at center, got %v", b)
	}
	if b := almaShimmerBand(0.0, 0.95); b != 0 {
		t.Fatalf("expected zero shimmer band behind sweep, got %v", b)
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(12),
			s.Gap(8),
			s.Background(chrome.Cinema.PanelBg),
		).Children(func() {
			renderAlmaShimmerText("Following the thread", 13, 500, chrome.Cinema.TextPrimary, false)
			renderAlmaShimmerText("正在思考并分析视频内容...", 13, 500, chrome.Cinema.TextPrimary, false)
		})
	}, 360, 120)
	t.Cleanup(tt.Close)
	tt.Frame()

	baseRemakes := len(tt.Remakes())
	for i := 0; i < 20; i++ {
		tt.Advance(40 * time.Millisecond)
	}

	if got := len(tt.Remakes()); got != baseRemakes {
		t.Fatalf("expected 0 view remakes during 20 shimmer frames, got %d new remakes", got-baseRemakes)
	}

	img := tt.Image()
	for _, label := range []string{"Following the thread", "正在思考并分析视频内容..."} {
		rect, ok := tt.Find(label)
		if !ok || rect.W <= 0 || rect.H <= 0 {
			t.Fatalf("expected shimmer label %q found with positive rect, got ok=%v rect=%+v", label, ok, rect)
		}
		if px := countNonUniformPixels(img, rect); px < 15 {
			t.Fatalf("expected crisp painted shimmer glyphs for %q, got only %d non-uniform pixels", label, px)
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAlmaTypingFooterQuietThresholdAndContextTokens(t *testing.T) {
	// Direct formatting checks for y2WaitText.
	if got := almaWaitText(9*time.Second, &harness.Run{ContextStatus: &harness.ContextStatus{EstimatedTokens: 24900}}); got != "" {
		t.Fatalf("expected empty wait text before 10s quiet threshold, got %q", got)
	}
	if got := almaWaitText(15*time.Second, &harness.Run{ContextStatus: &harness.ContextStatus{EstimatedTokens: 24900}}); !strings.Contains(got, "15s") || !strings.Contains(got, "~24.9k") {
		t.Fatalf("expected '15s · ~24.9k ...', got %q", got)
	}
	if got := almaWaitText(15*time.Second, nil); got != "15s" {
		t.Fatalf("expected '15s' without tokens, got %q", got)
	}

	state := newReplyUIState()
	msgSig := ui.NewSignalFunc(harness.Message{
		ID:   "quiet-wait-msg",
		Role: "assistant",
	}, nil)
	runSig := ui.NewSignalFunc(&harness.Run{
		ID: "run-quiet",
		ContextStatus: &harness.ContextStatus{
			EstimatedTokens: 25000,
			ContextWindow:   128000,
		},
	}, nil)
	streamSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderStreamingAssistantMessageParts(state, msgSig, runSig, nil, streamSig, replyOptions{
				SidebarWidth: 420,
				DisableAnim:  true,
			})
		})
	}, 420, 200)
	t.Cleanup(tt.Close)
	tt.Frame()

	// At t=0s: Rubik orb + Thinking..., NO timer.
	if !tt.HasText("Alma orb thinking") || !tt.HasText("Thinking...") {
		t.Fatalf("expected 3D Rubik orb + Thinking..., texts: %v", tt.Texts())
	}
	if tt.HasText("tokens") || tt.HasText("0s") {
		t.Fatalf("expected NO wait note at t=0s, texts: %v", tt.Texts())
	}

	// At t=5s (< 10s y2WaitQuiet): STILL NO timer.
	tt.Advance(5 * time.Second)
	if tt.HasText("5s") || tt.HasText("tokens") {
		t.Fatalf("expected NO wait note at t=5s (< 10s quiet threshold), texts: %v", tt.Texts())
	}

	// At t=15s (>= 10s y2WaitQuiet): shows "15s · ~25k tokens of context".
	tt.Advance(10 * time.Second)
	if !tt.HasText("15s") || !tt.HasText("~25k tokens") {
		t.Fatalf("expected '15s · ~25k tokens...' at t=15s, texts: %v", tt.Texts())
	}

	streamSig.Set(false)
	tt.Frame()

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAlmaFollowingThreadOrbAndStreamCursor(t *testing.T) {
	// 1. w5ActOrb appears with 800ms delay in animated mode after a completed tool call.
	state := newReplyUIState()
	msgSig := ui.NewSignalFunc(harness.Message{
		ID:   "orb-cursor-msg",
		Role: "assistant",
		Parts: []harness.Part{
			{Type: harness.PartToolCall, ToolCallID: "t1", ToolName: "get_video_info", State: string(harness.ToolCompleted)},
		},
	}, nil)
	streamSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderStreamingAssistantMessageParts(state, msgSig, nil, nil, streamSig, replyOptions{
				SidebarWidth: 420,
			})
		})
	}, 420, 400)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Advance past 800ms delay + 300ms fade-in.
	tt.Advance(1200 * time.Millisecond)
	if !tt.HasText("Following the thread") || !tt.HasText("Alma orb following") {
		t.Fatalf("expected w5ActOrb 'Following the thread' + orbital rings orb, texts: %v", tt.Texts())
	}
	orbRect, ok := tt.Find("Alma orb following")
	if !ok || countNonUniformPixels(tt.Image(), orbRect) < 5 {
		t.Fatalf("expected visible orbital rings orb pixels in %+v", orbRect)
	}

	// 2. Append a standalone tool card while streaming -> m1StreamCursor renders below it!
	msgSig.Set(harness.Message{
		ID:   "orb-cursor-msg",
		Role: "assistant",
		Parts: []harness.Part{
			{Type: harness.PartToolCall, ToolCallID: "t1", ToolName: "get_video_info", State: string(harness.ToolCompleted)},
			{
				Type:       harness.PartToolCall,
				ToolCallID: "ui-1",
				ToolName:   "show_ui",
				UISpec:     &harness.UISpec{Type: "InfoCard", Title: "Working Note", Description: "Checking chapters"},
			},
		},
	})
	tt.Advance(100 * time.Millisecond)
	cursorRect, ok := tt.Find("Streaming cursor")
	if !ok || cursorRect.H <= 0 {
		t.Fatalf("expected m1StreamCursor under trailing standalone tool card while streaming, texts: %v", tt.Texts())
	}

	// Finish turn -> streaming cursor disappears.
	streamSig.Set(false)
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("Streaming cursor"); ok {
		t.Fatal("expected Streaming cursor to disappear once streaming finishes")
	}
}

func TestAlmaWorkedDividerPlacement(t *testing.T) {
	now := time.Now()
	run12s := &harness.Run{
		ID:        "run-12s",
		CreatedAt: now.Add(-12 * time.Second),
		UpdatedAt: now,
	}

	// 1. Completed turn with tools + closing answer -> "Worked for 12s" sits BEFORE final answer.
	t.Run("before_final_answer", func(t *testing.T) {
		state := newReplyUIState()
		msg := harness.Message{
			ID:   "wf-1",
			Role: "assistant",
			Parts: []harness.Part{
				{Type: harness.PartToolCall, ToolCallID: "t1", ToolName: "read_transcript", State: string(harness.ToolCompleted)},
				{Type: harness.PartText, Text: "Final answer after reading transcript."},
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
				renderAssistantMessageParts(state, msg, run12s, nil, false, replyOptions{
					SidebarWidth: 420,
					DisableAnim:  true,
				})
			})
		}, 420, 400)
		t.Cleanup(tt.Close)
		tt.Frame()

		if !tt.HasText("Worked for 12s") {
			t.Fatalf("expected 'Worked for 12s' divider, texts: %v", tt.Texts())
		}
		divRect, okDiv := tt.Find("Worked for 12s")
		ansRect, okAns := tt.Find("Final answer after reading transcript.")
		if !okDiv || !okAns || divRect.Y >= ansRect.Y {
			t.Fatalf("expected Worked divider (Y=%.1f) above final answer (Y=%.1f)", divRect.Y, ansRect.Y)
		}
	})

	// 2. Pure-text turn (no tools) -> NO Worked divider!
	t.Run("not_on_pure_text", func(t *testing.T) {
		state := newReplyUIState()
		msg := harness.Message{
			ID:   "wf-pure",
			Role: "assistant",
			Parts: []harness.Part{
				{Type: harness.PartText, Text: "Just a direct reply without tools."},
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
				renderAssistantMessageParts(state, msg, run12s, nil, false, replyOptions{
					SidebarWidth: 420,
					DisableAnim:  true,
				})
			})
		}, 420, 300)
		t.Cleanup(tt.Close)
		tt.Frame()

		if tt.HasText("Worked for") {
			t.Fatalf("expected NO Worked divider on pure-text turn, texts: %v", tt.Texts())
		}
	})
}

func TestAlmaCodeBlockSoftSurfaceWrapAndCopy(t *testing.T) {
	state := newReplyUIState()
	mdSrc := strings.Join([]string{
		"```go",
		"func greet(name string) string {",
		"    return \"hello \" + name",
		"}",
		"```",
		"",
		"```markdown",
		"This is a long prose markdown code block that should wrap lines by default just like Alma w5CodeBlock.",
		"```",
	}, "\n")

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
			renderResponseBody(state, "cb-test", ui.NewSignal(mdSrc), ui.NewSignal(true), nil, "", false, replyOptions{
				SidebarWidth: 460,
				DisableAnim:  true,
			})
		})
	}, 460, 600)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Quiet language label top-left on single soft surface.
	if !tt.HasText("go") || !tt.HasText("markdown") {
		t.Fatalf("expected language labels 'go' and 'markdown', texts: %v", tt.Texts())
	}

	// Hover Go code block -> Wrap lines & Copy code controls appear.
	if err := tt.Hover("Code, go"); err != nil {
		t.Fatalf("Hover Code, go: %v", err)
	}
	tt.Frame()

	// Click Wrap lines -> toggles to Don't wrap lines.
	if err := tt.Click("Wrap lines"); err != nil {
		t.Fatalf("Click Wrap lines: %v", err)
	}
	tt.Frame()

	// Click Copy code -> copies trimmed Go snippet and displays green "Copied" caption.
	if err := tt.Click("Copy code"); err != nil {
		t.Fatalf("Click Copy code: %v", err)
	}
	tt.Frame()
	if clip := tt.Clipboard(); !strings.Contains(clip, `return "hello " + name`) {
		t.Fatalf("expected copied Go code in clipboard, got %q", clip)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("expected 'Copied' caption after clicking Copy code, texts: %v", tt.Texts())
	}

	// Advance past 2s copy timer so caption clears cleanly with no dangling timers.
	tt.Advance(2100 * time.Millisecond)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestThinkingExpandCollapseLiveAndCompleted(t *testing.T) {
	// 1. Live streaming reasoning: defaults OPEN so tokens stream inside the rail,
	// and clicking the header folds/expands cleanly.
	t.Run("live_streaming_reasoning", func(t *testing.T) {
		state := newReplyUIState()
		msgSig := ui.NewSignalFunc(harness.Message{
			ID:   "live-think-1",
			Role: "assistant",
			Parts: []harness.Part{
				{Type: harness.PartReasoning, State: "streaming", Text: "Checking keyframe timestamps first."},
			},
		}, nil)
		streamSig := ui.NewSignal(true)

		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
				renderStreamingAssistantMessageParts(state, msgSig, nil, nil, streamSig, replyOptions{
					SidebarWidth: 420,
					DisableAnim:  true,
				})
			})
		}, 420, 400)
		t.Cleanup(tt.Close)
		tt.Frame()

		if !tt.HasText("Checking keyframe timestamps first.") {
			t.Fatalf("expected live reasoning rail open by default, texts: %v", tt.Texts())
		}

		// Click header to fold live reasoning.
		if err := tt.Click("Collapse activity"); err != nil {
			t.Fatalf("Click Collapse activity: %v", err)
		}
		tt.Frame()
		if tt.HasText("Checking keyframe timestamps first.") {
			t.Fatalf("expected live reasoning folded after header click, texts: %v", tt.Texts())
		}

		// Click header again to re-expand live reasoning.
		if err := tt.Click("Expand activity"); err != nil {
			t.Fatalf("Click Expand activity: %v", err)
		}
		tt.Frame()
		if !tt.HasText("Checking keyframe timestamps first.") {
			t.Fatalf("expected live reasoning visible after re-expanding, texts: %v", tt.Texts())
		}

		streamSig.Set(false)
		tt.Frame()

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("unexpected untracked reads: %v", u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Errorf("unexpected owned writes: %v", w)
		}
	})

	// 2. Completed "Thought for 5s" (EN) and "思考了 5s" (ZH): click expands full
	// thinking markdown, click again collapses it.
	for _, tc := range []struct {
		name   string
		locale string
		header string
		body   string
	}{
		{
			name:   "completed_en",
			locale: i18n.LangEnglish,
			header: "Thought for 5s",
			body:   "Detailed reasoning about HDR tone mapping and chapter boundaries.",
		},
		{
			name:   "completed_zh",
			locale: i18n.LangChineseSimplified,
			header: "已思考 5s",
			body:   "先分析字幕时间轴，再整理核心章节与关键论点。",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := i18n.Locale()
			i18n.ApplyLocale(tc.locale)
			t.Cleanup(func() { i18n.ApplyLocale(prev) })

			state := newReplyUIState()
			msg := harness.Message{
				ID:         "done-think-" + tc.name,
				Role:       "assistant",
				ThinkingMs: 5000,
				Parts: []harness.Part{
					{Type: harness.PartReasoning, State: "done", Text: tc.body},
					{Type: harness.PartText, Text: "Final answer text."},
				},
			}

			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(chrome.Cinema.PanelBg)).Children(func() {
					renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
						SidebarWidth: 420,
						DisableAnim:  true,
					})
				})
			}, 420, 400)
			t.Cleanup(tt.Close)
			tt.SetLocale(tc.locale)
			t.Cleanup(func() { tt.SetLocale("") })
			tt.Frame()

			// Completed pure-thinking segment starts collapsed with localized header.
			if !tt.HasText(tc.header) {
				t.Fatalf("expected header %q, got texts: %v", tc.header, tt.Texts())
			}
			if tt.HasText(tc.body) {
				t.Fatalf("expected thinking body hidden while collapsed, texts: %v", tt.Texts())
			}

			// Click header -> expands full thinking markdown.
			if err := tt.Click(tc.header); err != nil {
				t.Fatalf("Click %q to expand: %v", tc.header, err)
			}
			tt.Frame()
			if !tt.HasText(tc.body) {
				t.Fatalf("expected thinking body %q visible after expanding, texts: %v", tc.body, tt.Texts())
			}

			// Click header again (via brain icon on left) -> collapses thinking rail.
			if err := tt.Click("Activity icon"); err != nil {
				t.Fatalf("Click Activity icon to collapse: %v", err)
			}
			tt.Frame()
			if tt.HasText(tc.body) {
				t.Fatalf("expected thinking body hidden after collapsing, texts: %v", tt.Texts())
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("unexpected untracked reads: %v", u)
			}
			if w := tt.OwnedWrites(); len(w) > 0 {
				t.Errorf("unexpected owned writes: %v", w)
			}
		})
	}
}

func countDifferingPixelsInRect(a, b *image.RGBA, rect ui.Rect) int {
	if a == nil || b == nil {
		return 0
	}
	ba, bb := a.Bounds(), b.Bounds()
	x0 := max(max(ba.Min.X, bb.Min.X), int(rect.X))
	y0 := max(max(ba.Min.Y, bb.Min.Y), int(rect.Y))
	x1 := min(min(ba.Max.X, bb.Max.X), int(rect.X+rect.W)+1)
	y1 := min(min(ba.Max.Y, bb.Max.Y), int(rect.Y+rect.H)+1)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	diff := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diff++
			}
		}
	}
	return diff
}

func TestAlmaLoadingOrbLiveAnimationFrames(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(12),
			s.Gap(12),
			s.Background(chrome.Cinema.PanelBg),
		).Children(func() {
			renderAlmaLoadingOrb(almaOrbThinking, 20, true, false)
			renderAlmaLoadingOrb(almaOrbFollowing, 20, true, false)
		})
	}, 160, 64)
	t.Cleanup(tt.Close)

	orbRect, ok := tt.Find("Alma orb thinking")
	if !ok {
		t.Fatalf("expected Alma orb thinking, texts=%v", tt.Texts())
	}
	img0 := tt.Image()
	tt.Advance(240 * time.Millisecond)
	img1 := tt.Image()

	if diff := countDifferingPixelsInRect(img0, img1, orbRect); diff == 0 {
		t.Fatalf("expected live 3D orb pixels to change between t=0ms and t=240ms in %+v", orbRect)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAlmaShimmerTextLiveAnimationFrames(t *testing.T) {
	parts := ui.NewSignal([2]string{"Exploring", "video transcript"})
	active := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(12),
			s.Gap(8),
			s.Background(chrome.Cinema.PanelBg),
		).Children(func() {
			renderAlmaShimmerText("Thinking deeply about scene pacing...", 13, 500, chrome.Cinema.TextPrimary, false)
			ui.Row().Label("Shimmer Phase Row").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				renderAlmaShimmerPhaseLabel(parts, active, chrome.Cinema.TextPrimary, chrome.Cinema.TextSecondary, false)
			})
		})
	}, 360, 96)
	t.Cleanup(tt.Close)

	shimmerRect, ok := tt.Find("Thinking deeply about scene pacing...")
	if !ok {
		t.Fatalf("expected shimmer text element, texts=%v", tt.Texts())
	}
	phaseRect, ok := tt.Find("Shimmer Phase Row")
	if !ok {
		t.Fatalf("expected Shimmer Phase Row, texts=%v", tt.Texts())
	}

	img0 := tt.Image()
	tt.Advance(500 * time.Millisecond)
	img1 := tt.Image()

	if diff := countDifferingPixelsInRect(img0, img1, shimmerRect); diff == 0 {
		t.Fatalf("expected renderAlmaShimmerText pixels to sweep between t=0ms and t=500ms in %+v", shimmerRect)
	}
	if diff := countDifferingPixelsInRect(img0, img1, phaseRect); diff == 0 {
		t.Fatalf("expected renderAlmaShimmerPhaseLabel pixels to sweep between t=0ms and t=500ms in %+v", phaseRect)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestRunningToolDotLivePulseFrames(t *testing.T) {
	statusSig := ui.NewSignal(harness.ToolRunning)

	tt := ui.NewTester(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(16),
			s.Align(s.Center),
			s.Background(chrome.Cinema.PanelBg),
		).Children(func() {
			renderToolStatusIconReactive(statusSig, replyOptions{DisableAnim: false})
		})
	}, 80, 64)
	t.Cleanup(tt.Close)

	dotRect, ok := tt.Find("Running tool pulse")
	if !ok {
		t.Fatalf("expected Running tool pulse dot, texts=%v", tt.Texts())
	}
	img0 := tt.Image()
	// Advance 1000ms (half of 2s cosine pulse: opacity 1.0 -> 0.4).
	tt.Advance(1000 * time.Millisecond)
	img1 := tt.Image()

	if diff := countDifferingPixelsInRect(img0, img1, dotRect); diff == 0 {
		t.Fatalf("expected running tool dot pixels to pulse between t=0ms and t=1000ms in %+v", dotRect)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAlmaCollapseSpringAnimation(t *testing.T) {
	state := newReplyUIState()
	msg := harness.Message{
		ID:         "collapse-anim-msg",
		Role:       "assistant",
		ThinkingMs: 3000,
		Parts: []harness.Part{
			{Type: harness.PartReasoning, State: "done", Text: "Line one of reasoning.\n\nLine two with more detailed analysis.\n\nLine three wrapping nicely."},
			{
				Type:       harness.PartToolCall,
				ToolCallID: "tc-collapse",
				ToolName:   "read_transcript",
				State:      string(harness.ToolCompleted),
				Input:      map[string]any{"startSec": 0, "endSec": 60},
				Output:     map[string]any{"lines": 18},
			},
			{Type: harness.PartText, Text: "Done."},
		},
	}

	tt := ui.NewTester(func() {
		ui.ScrollView().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(12),
			s.Background(chrome.Cinema.PanelBg),
		).Children(func() {
			renderAssistantMessageParts(state, msg, nil, nil, false, replyOptions{
				SidebarWidth: 420,
				DisableAnim:  false,
			})
		})
	}, 420, 600)
	t.Cleanup(tt.Close)

	// Initially collapsed: no collapse region mounted.
	if _, ok := tt.Find("Alma Collapse Region"); ok {
		t.Fatal("expected completed ActivitySegment rail collapsed initially")
	}

	// Click header to expand -> check intermediate spring height then settled full height.
	if err := tt.Click("Thinking & 1 tool"); err != nil {
		t.Fatalf("Click Thinking & 1 tool: %v", err)
	}
	tt.Advance(60 * time.Millisecond)
	midRect, ok := tt.Find("Alma Collapse Region")
	if !ok {
		t.Fatalf("expected Alma Collapse Region during expand, texts=%v", tt.Texts())
	}
	tt.Advance(700 * time.Millisecond)
	fullRect, ok := tt.Find("Alma Collapse Region")
	if !ok {
		t.Fatalf("expected Alma Collapse Region settled open")
	}
	if !(midRect.H > 0 && midRect.H < fullRect.H) {
		t.Fatalf("expected intermediate expand height 0 < %.2f < %.2f", midRect.H, fullRect.H)
	}

	// Click header again to collapse -> check intermediate shrinking height then clean unmount.
	if err := tt.Click("Thinking & 1 tool"); err != nil {
		t.Fatalf("Click Thinking & 1 tool to collapse: %v", err)
	}
	tt.Advance(80 * time.Millisecond)
	shrinkingRect, ok := tt.Find("Alma Collapse Region")
	if !ok {
		t.Fatal("expected Alma Collapse Region still mounted mid-close")
	}
	if !(shrinkingRect.H > 0 && shrinkingRect.H < fullRect.H) {
		t.Fatalf("expected intermediate collapse height 0 < %.2f < %.2f", shrinkingRect.H, fullRect.H)
	}
	tt.Advance(700 * time.Millisecond)
	if _, ok := tt.Find("Alma Collapse Region"); ok {
		t.Fatal("expected Alma Collapse Region unmounted cleanly after settle")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("unexpected owned writes: %v", w)
	}
}

func TestAgentApprovalState(t *testing.T) {
	t.Run("user sees current progress even when the original approval stays in history", func(t *testing.T) {
		// Given two calls which needed approval in an earlier conversation.
		part := harness.Part{Type: harness.PartToolCall, ToolName: "mcp__beeplayer_builtin__source_list", ToolCallID: "list", Approval: &harness.ApprovalRequest{ID: "req", GrantKey: "list"}}
		// When the request is answered, the status follows the execution.
		for _, tc := range []struct {
			state string
			want  harness.ToolCallStatus
		}{
			{"approval-requested", harness.ToolPendingApproval},
			{"approval-responded", harness.ToolRunning},
			{"completed", harness.ToolCompleted},
			{"denied", harness.ToolDenied},
			{"output-error", harness.ToolError},
		} {
			part.State = tc.state
			if got := agentPartStatus(part); got != tc.want {
				t.Errorf("state %q rendered as %s, want %s", part.State, got, tc.want)
			}
		}
		// Then a completed request cannot keep the group waiting on reopen.
		part.State = string(harness.ToolCompleted)
		other := part
		other.ToolCallID = "plugins"
		other.ToolName = "mcp__beeplayer_builtin__plugin_list"
		groups := deriveMessageGroups([]harness.Part{part, other})
		if latestPendingApproval(groups[0]) != "" {
			t.Fatal("completed calls still need approval")
		}
	})
	t.Run("user sees only valid choices for a one-time CLI permission", func(t *testing.T) {
		// Given a request with no reusable grant key.
		state := newReplyUIState()
		pt := harness.Part{Type: harness.PartToolCall, ToolName: "CLI action", State: "approval-requested", Approval: &harness.ApprovalRequest{ID: "one-time"}}
		// When the permission card is shown.
		tt := ui.NewTester(func() { renderInlineApprovalCard(state, pt, replyOptions{}) }, 420, 420)
		t.Cleanup(tt.Close)
		// Then permission can be granted once or denied.
		if !tt.HasExactText("Allow") || !tt.HasExactText("Deny") || tt.HasText("Allow & Remember") {
			t.Fatalf("invalid permission choices: %v", tt.Texts())
		}
	})
}
