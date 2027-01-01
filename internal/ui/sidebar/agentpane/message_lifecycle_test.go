// Surface: selected thread, mounted native sidebar.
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

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestMountedAgentMessages(t *testing.T) {
	for _, mode := range []string{"swap", "busy", "long", "share", "tasklate", "image"} {
		t.Run(mode, func(t *testing.T) {
			tid := "chat"

			sn := ui.NewSignalFunc(player.Snapshot{}, nil)
			a := New(Host{DisableAnimations: ui.NewSignal(true), ChatScope: "demo", Active: func() bool { return true }, Post: func(f func()) bool { f(); return true }, Show: func() {}, Snapshot: func() ui.Reader[player.Snapshot] { return sn }})
			txt := func(t string) harness.Part { return harness.Part{Type: harness.PartText, Text: t} }
			thought := harness.Part{Type: harness.PartReasoning, Text: "private notes", State: "done"}
			m := harness.Message{ID: "m", ParentID: "q", Role: "assistant", ThreadID: tid, RunID: "r", Parts: []harness.Part{txt("earlier wording"), thought, txt("tail")}}
			run := &harness.Run{ID: "r", ThreadID: tid, MessageID: "m", Status: harness.RunCompleted}
			if mode == "busy" || mode == "long" {
				n := 1
				m.Parts = nil
				if mode == "long" {
					n = 155
				} else {
					run.Status = harness.RunRunning
				}
				for i := 0; i < n; i++ {
					pt := harness.Part{Type: harness.PartToolCall, ToolName: "Read", Input: map[string]any{"file_path": fmt.Sprintf("file-%03d.md", i)}, ToolCallID: fmt.Sprint(i), Output: fmt.Sprintf("BODY_%03d", i), State: "output-available"}
					if mode == "busy" {
						pt.State = "input-available"
						pt.Output = nil
					}
					m.Parts = append(m.Parts, pt)
				}
			}
			if mode == "tasklate" {
				m.Parts = []harness.Part{{Type: harness.PartToolCall, ToolName: "Task", ToolCallID: "task1", State: "output-available", Output: "launched"}}
			}
			if mode == "image" {
				run.Status = harness.RunRunning
				m.Parts = []harness.Part{txt("preparing")}
			}
			if mode == "share" {
				m.Parts = []harness.Part{txt("Checking films"), {Type: harness.PartToolCall, ToolName: "Read", ToolCallID: "t", State: "output-available"}, txt("## Answer")}
				m.Text = "Checking films## Answer"
				if body := a.replyShareRequest(harness.Thread{}, m, nil).MarkdownBody; body != "Checking films\n\n## Answer" {
					t.Fatalf("share body %q", body)
				}
				return
			}
			if mode == "image" {
				a.svc = sidebartest.NewService(t, true)
				th, err := a.svc.CreateThread(t.Context(), "beeplayer:home", "image")
				if err != nil {
					t.Fatal(err)
				}
				tid = th.ID
				m.ThreadID = tid
				run.ThreadID = tid
			}
			a.cacheThread(harness.Thread{ID: tid, LeafID: "m", Seq: 1, FreeChat: true, Messages: []harness.Message{{ID: "q", Role: "user", Text: "Go", ThreadID: tid}, m}}, run, nil)
			a.activeThreadID.Set(tid)
			if run.Status == harness.RunRunning {
				a.streamMsg.Set(m)
				a.streamRun.Set(run)
				a.streamMsgID.Set(m.ID)
				a.streamActive.Set(true)
			}
			tt := ui.NewTester(func() { a.renderMessageBranch(tid, ui.NewSignal(float32(460)), ui.NewSignal(float32(540))) }, 460, 540)
			defer tt.Close()
			tt.Advance(time.Second)
			push := func(n int64) {
				a.applyThreadPatchOnUI(&harness.ThreadPatch{ThreadID: tid, LeafID: &m.ID, Seq: n, Run: run, Messages: []harness.Message{m}, Background: mode == "tasklate"})
				tt.Advance(time.Second)
			}
			switch mode {
			case "swap", "tasklate":
				if mode == "swap" {
					m.Parts = []harness.Part{thought, txt("revised answer"), txt("tail")}
				} else {
					m.Parts = append(m.Parts, harness.Part{Type: harness.PartText, Text: "task updated", ParentToolCallID: "task1"})
				}
				push(2)
				if mode == "tasklate" {
					if err := tt.Click("Task"); err != nil {
						t.Error(err)
					}
					tt.Advance(time.Second)
				}
				want := a.threads[tid].Messages[1].Parts[1].Text
				if !tt.HasText(want) || tt.HasText("earlier wording") {
					t.Fatalf("want %q visible in %v", want, tt.Texts())
				}
			case "long":
				if err := tt.Click("Expand all"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
				n := 0
				for _, s := range tt.Texts() {
					if strings.HasPrefix(s, "BODY_") {
						n++
					}
				}
				if n < 1 || n > 24 {
					t.Fatalf("mounted %d of 155 details", n)
				}
			case "busy":
				if !tt.HasText("Collapse activity") {
					t.Fatal(tt.Texts())
				}
				m.Parts = []harness.Part{{Type: harness.PartToolCall, ToolCallID: "0", ToolName: "Read", Input: map[string]any{"file_path": "file-000.md"}, Output: "BODY_000", State: "output-available"}, txt("Next part")}
				push(2)
				if !tt.HasText("Collapse activity") {
					t.Fatal(tt.Texts())
				}
			case "image":
				var buf bytes.Buffer
				if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 72, 72))); err != nil {
					t.Fatal(err)
				}
				art, err := a.svc.SaveFrame(t.Context(), tid, "r", 0, buf.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				m.Parts = []harness.Part{{Type: harness.PartFile, MediaType: "image/png", URL: "artifact://" + art.ID, Text: "Generated", ArtifactIDs: []string{art.ID}}}
				push(2)
				if !tt.HasText("Generated") {
					t.Fatal(tt.Texts())
				}

				r := *run
				r.Status = harness.RunCompleted
				run = &r
				push(3)
				if !tt.HasText("Generated") {
					t.Fatal(tt.Texts())
				}
			}
		})
	}
}

func TestReplySourcesAndCitations(t *testing.T) {
	m := harness.Message{ID: "msg", Parts: []harness.Part{
		{Type: harness.PartToolResult, ToolName: "WebSearch", Output: `{"query":"film","results":[{"title":"Movie A","url":"https://example.com/a"},{"title":"Movie B","url":"https://example.net/b","citationIndex":5},{"title":"unsafe","url":"file:///secret"}]}`},
		{Type: harness.PartToolResult, ParentToolCallID: "child", ToolName: "WebSearch", Output: `{"query":"child","results":[{"title":"child","url":"https://example.com/child"}]}`},
	}}
	src := sourcesFor(m)
	if src == nil || len(src.results) != 2 || len(src.known) != 2 {
		t.Fatalf("sources %+v", src)
	}
	opts := replyOptions{sources: ui.NewSignal(src)}
	prose := "See [1, 5]. [3] `[1]`\n```\n[5]\n```"
	want := "See [1](alma-cite:msg/1/1)[5](alma-cite:msg/5/2). [3] `[1]`\n```\n[5]\n```"
	if got := opts.cite(prose); got != want {
		t.Fatalf("cites: %s", got)
	}
	if r := opts.sourceAt("alma-cite:msg/5/2"); r == nil || r.Title != "Movie B" || opts.sourceAt("alma-cite:other/5/2") != nil {
		t.Fatal("citation crossed replies")
	}
	tt := ui.NewTester(func() { renderSources(src, opts) }, 460, 540)
	defer tt.Close()
	label := i18n.Tf("sidebar.agent.sources.used", map[string]any{"count": 2})
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("Movie B · example.net") {
		t.Fatal(tt.Texts())
	}
}

func TestRetryStatusBoundToRunningThread(t *testing.T) {
	a := New(Host{DisableAnimations: ui.NewSignal(true), ChatScope: "chat", Active: func() bool { return true }})
	a.activeThreadID.Set("one")
	a.streamActive.Set(true)
	r := harness.Run{ID: "r", ThreadID: "one", Status: harness.RunRunning, Retry: &harness.RetryStatus{Attempt: 1, MaxAttempts: 3, StatusCode: 429, Message: "busy", RetryAt: time.Now().Add(30 * time.Second)}}
	a.streamRun.Set(&r)
	tt := ui.NewTester(func() { a.renderRetryStatus(replyOptions{}.palette()) }, 460, 540)
	defer tt.Close()
	check := func(want bool) {
		t.Helper()
		tt.Advance(20 * time.Millisecond)
		if strings.Contains(fmt.Sprint(tt.Texts()), "HTTP 429") != want {
			t.Fatal(tt.Texts())
		}
	}
	check(true)
	a.activeThreadID.Set("two")
	check(false)
	a.activeThreadID.Set("one")
	check(true)
	resumed := r
	resumed.Retry = nil
	a.streamRun.Set(&resumed)
	check(false)
	for status, want := range map[string]bool{"input-available": false, "output-error": false, "output-available": true, "background": true} {
		msg := harness.Message{Parts: []harness.Part{{Type: harness.PartToolCall, State: status}}}
		if retryTurnDidWork(msg) != want {
			t.Errorf("unexpected F5 action with %s", status)
		}
	}
}

func TestLongAttachmentJoinsInBubble(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 300, 4000))
	for y := 0; y < 4000; y++ {
		c := color.NRGBA{uint8(y * 29), uint8(y / 19), uint8(y * y / 17), 235}
		for x := 0; x < 300; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	slices, err := d1CompressSlices(buf.Bytes())
	if err != nil || len(slices) < 2 {
		t.Fatalf("%d slices: %v", len(slices), err)
	}
	root := t.TempDir()
	var files []string
	var atts []harness.ImageAttachment
	for i, part := range slices {
		name := d1SliceName("poster.png", i, len(slices), part.MediaType)
		if err := os.WriteFile(filepath.Join(root, name), part.Data, 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, name)
		atts = append(atts, harness.ImageAttachment{ID: fmt.Sprint(i), Name: name})
	}
	if got := w4GroupSlices(atts); len(got) != 1 || len(got[0].SliceIDs) != len(files) {
		t.Fatalf("bubbles %v", got)
	}
	if got := w4GroupSlices(atts[1:]); len(got) != len(files)-1 {
		t.Fatal("incomplete set folded")
	}
	first := filepath.Join(root, files[0])
	if path, bmp := decodeMessageBitmap(first, []string{files[0], "missing.png"}); path != "" || bmp != nil {
		t.Fatal("failed join hid the remaining slices")
	}
	path, bmp := decodeMessageBitmap(first, files)
	if path == first || bmp == nil {
		t.Fatal("missing joined preview")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 300 || cfg.Height != 4000 {
		t.Fatalf("reassembled %dx%d: %v", cfg.Width, cfg.Height, err)
	}
}

// Adapted from Alma desktop-native/internal/app/retry_key_test.go.
func TestRetryTurnOf(t *testing.T) {
	for _, tc := range []struct {
		name, role, state string
		status            harness.RunStatus
		want              string
		resume            bool
	}{
		{"no answer", "user", "", "", "last", false},
		{"still generating", "user", "", harness.RunRunning, "", false},
		{"ended well", "assistant", "output-available", harness.RunCompleted, "", false},
		{"interrupted", "assistant", "input-available", harness.RunInterrupted, "last", false},
		{"failed tool", "assistant", "output-error", harness.RunError, "last", false},
		{"finished step", "assistant", "output-available", harness.RunAborted, "last", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := harness.Message{ID: "last", Role: tc.role}
			if tc.state != "" {
				m.Parts = []harness.Part{{Type: harness.PartToolResult, State: tc.state}}
			}
			var run *harness.Run
			if tc.status != "" {
				run = &harness.Run{Status: tc.status, MessageID: m.ID}
			}
			id, resume := retryTarget("thread", m, run, nil)
			if id != tc.want || resume != tc.resume {
				t.Fatalf("target %q, resume %t", id, resume)
			}
		})
	}
}
