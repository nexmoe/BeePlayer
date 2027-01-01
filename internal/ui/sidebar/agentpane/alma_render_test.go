// Surface: Agent chat, streamed Markdown, large pastes and tool inspection.
package agentpane

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestAgentAlmaRendering(t *testing.T) {
	t.Run("user reads normal size chat prose and compact table rows in the narrow sidebar", func(t *testing.T) {
		// Given mixed Markdown in a narrow conversation.
		md := "A paragraph\n\n# Heading\n\n> Quoted\n\n- First\n  - Nested\n\n| Field |\n| --- |\n| Result |"
		tt := ui.NewTester(func() {
			renderResponseBody(newReplyUIState(), "x", ui.NewSignal(md), ui.NewSignal(true), nil, "", false, replyOptions{SidebarWidth: 360})
		}, 360, 640)
		t.Cleanup(tt.Close)
		// When a completed response is laid out.
		tt.Frame()
		// Then its line boxes match the 15px prose and 14px table rhythm.
		for label, height := range map[string]float32{"A paragraph": 25.5, "Heading": 26.325, "Quoted": 25.5, "Result": 21.7, "Field": 20.15} {
			r, ok := tt.Find(label)
			if !ok || r.H < height-0.55 || r.H > height+0.55 {
				t.Errorf("line %q has height %.2f want %.2f", label, r.H, height)
			}
		}
	})
	t.Run("user reads a Chinese table without scrolling past the second column", func(t *testing.T) {
		// Given unspaced CJK text that wraps between characters in a narrow sidebar.
		note := strings.Repeat("需要换行", 14)
		src := "| Note | Status |\n|---|---|\n| " + note + " | Ready |"
		tt := ui.NewTester(func() {
			renderResponseBody(newReplyUIState(), "cjk", ui.NewSignal(src), ui.NewSignal(true), nil, "", false, replyOptions{})
		}, 330, 480)
		t.Cleanup(tt.Close)
		// When the table fills the available space.
		tt.Frame()
		// Then the status is visible, aligned below its heading.
		status, has := tt.Find("Status")
		value, ok := tt.Find("Ready")
		if !has || !ok || value.X+value.W > 331 || status.X != value.X {
			t.Fatalf("misaligned or off screen header=%v value=%v", status, value)
		}
	})
	t.Run("user reads fractions as typeset math and can still see unrecognized TeX", func(t *testing.T) {
		// Given a valid fraction and an unrecognized command.
		md := "$$\n\\frac{1}{2}\n$$\n\n$$\n\\badcommand{x}\n$$"
		tt := ui.NewTester(func() {
			renderResponseBody(newReplyUIState(), "math", ui.NewSignal(md), ui.NewSignal(true), nil, "", false, replyOptions{})
		}, 480, 400)
		t.Cleanup(tt.Close)
		// When opening the reply.
		tt.Frame()
		// Then the fraction occupies two levels and the fallback remains legible.
		r, ok := tt.Find(`\frac{1}{2}`)
		if !ok || r.H < 28 || !tt.HasText(`\badcommand{x}`) {
			t.Errorf("math bounds %v texts %v", r, tt.Texts())
		}
	})
	t.Run("user follows a slow response between network bursts without losing the end", func(t *testing.T) {
		// Given an assistant receiving twelve words a second.
		src, done := ui.NewSignal(""), ui.NewSignal(false)
		tt := ui.NewTester(func() { renderResponseBody(newReplyUIState(), "live", src, done, nil, "", false, replyOptions{}) }, 650, 700)
		t.Cleanup(tt.Close)
		tt.Frame()
		// When the stream settles to a regular cadence.
		for i := 0; i < 6; i++ {
			src.Set(src.Peek() + strings.Repeat("word ", 12))
			tt.Frame()
			// Advance includes its final frame. Keep the full burst interval at one second.
			tt.Advance(476 * time.Millisecond)
			// Then midway through a burst more words are still coming.
			if i == 5 {
				if n := strings.Count(strings.Join(tt.Texts(), ""), "word"); n <= 60 || n >= 72 {
					t.Errorf("at half time saw %d of 72 words", n)
				}
			}
			// Advance includes its final frame. Keep the full burst interval at one second.
			tt.Advance(476 * time.Millisecond)
		}
		done.Set(true)
		tt.Advance(time.Second)
		if n := strings.Count(strings.Join(tt.Texts(), ""), "word"); n != 72 {
			t.Errorf("finished with %d words", n)
		}
	})
	t.Run("user can open and copy a long reply without loading its tail inline", func(t *testing.T) {
		// Given a response crossing the 64 KiB preview limit.
		src := strings.Repeat(strings.Repeat("猫", 70)+"\n\n", 320) + "FINAL TOKEN"
		tt := ui.NewTester(func() {
			ui.ScrollView().Children(func() {
				renderResponseBody(newReplyUIState(), "long", ui.NewSignal(src), ui.NewSignal(true), nil, "", false, replyOptions{DisableAnim: true})
			})
		}, 840, 720)
		t.Cleanup(tt.Close)
		// When the user opens the preview.
		tt.Frame()
		if tt.HasText("FINAL TOKEN") {
			t.Error("chat laid out the end of the document")
		}
		tt.Scroll(ui.Point{X: 250, Y: 250}, 0, 100000)
		tt.Frame()
		if err := tt.Click(i18n.T("sidebar.agent.openFullText")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the complete, unmodified message can be copied in one action.
		if err := tt.Click(i18n.T("common.copy")); err != nil {
			t.Fatal(err)
		}
		if tt.Clipboard() != src {
			t.Error("full text was truncated")
		}
	})
	t.Run("user can distinguish shell output from a command and read numbered file changes", func(t *testing.T) {
		// Given a command result and an edit with a known start line.
		type obj = map[string]any
		tt := ui.NewTester(func() {
			ui.Column().Children(func() {
				renderToolDetailBlock(harness.Part{ToolName: "Bash", Input: obj{"command": "echo test"}, Output: obj{"stdout": "test", "stderr": "warning"}}, replyOptions{})
				renderToolDetailBlock(harness.Part{ToolName: "Edit", Input: obj{"file_path": "file.go", "old_string": "old", "new_string": "new"}, Output: obj{"file_path": "file.go", "replacements": 1, "start_line": 42}}, replyOptions{})
			})
		}, 620, 540)
		t.Cleanup(tt.Close)
		// When both tool details expand.
		tt.Frame()
		// Then both output channels and signed changes are visible with their line number.
		for _, label := range []string{"$ echo test", "test\nwarning", "42", "-", "+", "old", "new"} {
			if !tt.HasText(label) {
				t.Errorf("missing %q in %q", label, tt.Texts())
			}
		}
	})
}

func TestAgentToolResultReading(t *testing.T) {
	t.Run("user expands and collapses a large tool response", func(t *testing.T) {
		// Given a long tool result with an important final value.
		text := strings.Repeat("数据", 1500) + " END"
		tt := ui.NewTester(func() { renderToolDetailBlock(harness.Part{ToolName: "read", Output: text}, replyOptions{}) }, 700, 520)
		t.Cleanup(tt.Close)
		tt.Frame()
		// When expanding then collapsing the result.
		if err := tt.Click(i18n.T("sidebar.agent.showOutput")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), ""), "END") {
			t.Fatal("tail missing")
		}
		if err := tt.Click(i18n.T("sidebar.agent.hideOutput")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the final value is hidden again.
		if strings.Contains(strings.Join(tt.Texts(), ""), "END") {
			t.Fatal("tail still shown")
		}
	})
	t.Run("user sees skill instructions and the outcome at the end of a large command log", func(t *testing.T) {
		// Given a skill document and an oversized command result.
		log := "old\n" + strings.Repeat("x\n", 33000) + "passed"
		tt := ui.NewTester(func() {
			ui.Column().Children(func() {
				renderToolDetailBlock(harness.Part{ToolName: "Skill", Output: "# Instructions"}, replyOptions{})
				renderToolDetailBlock(harness.Part{ToolName: "Bash", Input: map[string]any{"command": "test"}, Output: log}, replyOptions{})
			})
		}, 650, 500)
		t.Cleanup(tt.Close)
		// When the two tools are inspected.
		tt.Frame()
		// Then headings render as Markdown and the shell output contains its final status.
		all := strings.Join(tt.Texts(), "")
		if !tt.HasText("Instructions") || strings.Contains(all, "old\n") || !strings.Contains(all, "passed") {
			t.Errorf("unexpected tool output %.90q", all)
		}
	})
}

func TestAgentListRhythm(t *testing.T) {
	t.Run("user can follow an ordered instruction with a nested list and quote", func(t *testing.T) {
		// Given a list that continues numbering from an earlier message.
		md := "3. Export file\n   - Subtitle\n4. Verify output\n\n> Done"
		tt := ui.NewTester(func() {
			renderResponseBody(newReplyUIState(), "steps", ui.NewSignal(md), ui.NewSignal(true), nil, "", false, replyOptions{})
		}, 360, 450)
		t.Cleanup(tt.Close)
		// When the list is rendered at chat width.
		tt.Frame()
		// Then the number starts inside the paragraph, with the list inset and nested indentation.
		first, ok := tt.Find("3. Export file")
		nested, has := tt.Find("\ufffcSubtitle")
		if !ok || !has || first.X < 6 || first.X > 7 || nested.X < first.X+25 || !tt.HasText("4. Verify output") {
			t.Errorf("list positions %+v %+v, %q", first, nested, tt.Texts())
		}
	})
}
