// Surface: desktop Agent sidebar, real virtual list, scroll input and SQLite.
package agentpane_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

type scrollChat struct {
	*ui.Tester
	ctrl                  *sidebar.Controller
	thread, other, parent string
	seq                   int64
}

func openScrollChat(t *testing.T, reduced bool) *scrollChat {
	t.Helper()
	cfg := sidebartest.OpenConfig(t)
	if err := cfg.Set(config.KeyDisableAnimations, reduced); err != nil {
		t.Fatal(err)
	}
	const url = "/movies/follow.mp4"
	svc := sidebartest.NewService(t, true)
	ctrl := sidebar.New(sidebartest.NewPlayer(url), cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctx := t.Context()
	seed := func(title string) (string, string) {
		th, err := svc.CreateThread(ctx, agent.MediaKeyForURL(url), title)
		if err != nil {
			t.Fatal(err)
		}
		parent := ""
		for i := range 24 {
			id := fmt.Sprintf("%s-%02d", title, i)
			if err := svc.Store.PutMessage(ctx, harness.Message{ID: id, ThreadID: th.ID, ParentID: parent, Role: "user", Text: id, CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			parent = id
		}
		if err := svc.Store.SetLeafID(ctx, th.ID, parent); err != nil {
			t.Fatal(err)
		}
		return th.ID, parent
	}
	id, parent := seed("Archive")
	other, _ := seed("Other")
	ctrl.OpenAgentFreeChat(id)
	tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 960, 560)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	return &scrollChat{Tester: tt, ctrl: ctrl, thread: id, other: other, parent: parent, seq: 100}
}

func (c *scrollChat) stream(parts []harness.Part) {
	c.update(parts, harness.RunRunning)
}

func (c *scrollChat) update(parts []harness.Part, status harness.RunStatus) {
	msg := harness.Message{ID: "live", ThreadID: c.thread, ParentID: c.parent, Role: "assistant", RunID: "reply", Parts: slices.Clone(parts)}
	run := &harness.Run{ID: msg.RunID, ThreadID: c.thread, MessageID: msg.ID, Status: status}
	c.ctrl.Agent().ApplyPatch(&harness.ThreadPatch{ThreadID: c.thread, Seq: c.seq, LeafID: &msg.ID, Messages: []harness.Message{msg}, Run: run})
	c.seq++
}

func (c *scrollChat) y(t *testing.T, label string) float32 {
	t.Helper()
	r, ok := c.Find(label)
	if !ok {
		t.Fatalf("missing %q", label)
	}
	return r.Y
}

func (c *scrollChat) scroll(t *testing.T, dy float32) {
	t.Helper()
	r, ok := c.Find("Agent Messages Scroll")
	if !ok {
		t.Fatal("missing conversation")
	}
	c.SendScroll(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, ui.ScrollEvent{DY: dy, Precise: true})
	c.Frame()
}

// A running turn now holds its tool rail open (Alma w5ActHeld). Exercise
// manual reopening and follow from an explicitly folded state.
func (c *scrollChat) foldActivity(t *testing.T) {
	t.Helper()
	if err := c.Click("Collapse activity"); err != nil {
		t.Fatal(err)
	}
	c.Advance(time.Second)
	if c.HasText("Jump to bottom") {
		if err := c.Click("Jump to bottom"); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Second)
	}
}

func TestAgentAlmaScroll(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("user follows a burst of tools without the reply jumping with reduced motion %t", reduced), func(t *testing.T) {
			// Given a pinned reply and one lookup already in progress.
			c := openScrollChat(t, reduced)
			parts := []harness.Part{{Type: harness.PartText, Text: "Checking the movie links."}}
			for i := range 25 {
				// When each lookup starts and finishes before the next one.
				parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: fmt.Sprint(i), State: "input-available"})
				c.stream(parts)
				if i == 0 {
					c.Advance(time.Second)
					c.foldActivity(t)
				}
				header := c.y(t, "Activity icon")
				for range 2 {
					c.Frame()
				}
				parts[len(parts)-1].State = string(harness.ToolCompleted)
				c.stream(parts)
				// Then only the label and indicator change, never the position of the header.
				for frame := range 4 {
					c.Frame()
					if y := c.y(t, "Activity icon"); math.Abs(float64(y-header)) > 0.5 {
						t.Fatalf("lookup %d frame %d moved the header from %.1f to %.1f", i, frame, header, y)
					}
					if c.HasText("Jump to bottom") {
						t.Fatal("jump button flashed while pinned")
					}
				}
			}
		})
	}
	t.Run("user scrolls up a few pixels during a reply and keeps reading until returning to the end", func(t *testing.T) {
		// Given a reply pinned at the bottom.
		c := openScrollChat(t, false)
		parts := []harness.Part{{Type: harness.PartText, Text: "Checking movie links."}}
		c.stream(parts)
		c.Advance(time.Second)
		before := c.y(t, "Agent Assistant Streaming")
		// When scrolling away slightly and another tool starts.
		c.scroll(t, -12)
		c.Advance(300 * time.Millisecond)
		away := c.y(t, "Agent Assistant Streaming")
		if math.Abs(float64(away-before-12)) > 1 || !c.HasText("Jump to bottom") {
			t.Fatalf("small scroll was lost: %.1f -> %.1f, jump=%v", before, away, c.HasText("Jump to bottom"))
		}
		c.stream(append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: "lookup", State: "input-available"}))
		c.Advance(time.Second)
		// Then the first line stays in place until the user follows the reply again.
		if y := c.y(t, "Agent Assistant Streaming"); math.Abs(float64(y-away)) > 1 {
			t.Fatalf("reading position changed: %.1f -> %.1f", away, y)
		}
		if err := c.Click("Jump to bottom"); err != nil {
			t.Fatal(err)
		}
		c.Frame()
		if y := c.y(t, "Agent Assistant Streaming"); y >= before-20 {
			t.Fatalf("jump missed new content at %.1f", y)
		}
		c.Advance(time.Second)
		if c.HasText("Jump to bottom") {
			t.Fatal("still detached after jump")
		}
	})
	t.Run("user opens tool details at the bottom and keeps the header under the pointer", func(t *testing.T) {
		// Given a pinned row with enough actions to fill the viewport.
		c := openScrollChat(t, false)
		var parts []harness.Part
		for i := range 16 {
			parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: fmt.Sprint(i), State: "completed"})
		}
		c.stream(parts)
		c.Frame()
		c.Advance(time.Second)
		c.foldActivity(t)
		y := c.y(t, "Activity icon")
		// When the reader unfolds the tool rail.
		if err := c.Click("Expand activity"); err != nil {
			t.Fatal(err)
		}
		for range 50 {
			c.Frame()
			// Then the header stays reachable as the list expands below the pointer.
			if got := c.y(t, "Activity icon"); math.Abs(float64(got-y)) > 1 {
				t.Fatalf("opening tools moved the header from %.1f to %.1f", y, got)
			}
		}
		if !c.HasText("Jump to bottom") {
			t.Fatal("opening details did not pause following")
		}
		c.scroll(t, 32)
		if got := c.y(t, "Activity icon"); got > y-20 {
			t.Fatalf("scroll blocked by the open rail at %.1f", got)
		}
	})
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("user keeps a tool header steady while text above it reflows with reduced motion %t", reduced), func(t *testing.T) {
			// Given a live reply with prose above a long tool rail.
			c := openScrollChat(t, reduced)
			parts := []harness.Part{{Type: harness.PartText, Text: "Checking the movie links."}}
			for i := range 16 {
				parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: fmt.Sprint(i), State: "completed"})
			}
			c.stream(parts)
			c.Advance(time.Second)
			c.foldActivity(t)
			y := c.y(t, "Activity icon")
			// When the reader opens the rail and the preceding paragraph grows.
			if err := c.Click("Expand activity"); err != nil {
				t.Fatal(err)
			}
			for range 6 {
				c.Frame()
			}
			parts[0].Text += "\n\nMatching the original title and the localized title. Checking that the source actually contains the full movie."
			c.stream(parts)
			// Then the header stays where the reader clicked, even across layout changes.
			for frame := range 26 {
				c.Frame()
				if got := c.y(t, "Activity icon"); math.Abs(float64(got-y)) > 1 {
					t.Fatalf("frame %d moved the header from %.1f to %.1f", frame, y, got)
				}
			}
		})
	}
	t.Run("user takes over scrolling while a tool rail is still opening", func(t *testing.T) {
		// Given an expanding tool rail whose header is near the bottom of a chat.
		c := openScrollChat(t, false)
		var parts []harness.Part
		for i := range 16 {
			parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: fmt.Sprint(i), State: "completed"})
		}
		c.stream(parts)
		c.Advance(time.Second)
		c.foldActivity(t)
		y := c.y(t, "Activity icon")
		if err := c.Click("Expand activity"); err != nil {
			t.Fatal(err)
		}
		for range 8 {
			c.Frame()
		}
		// When the reader scrolls on the message area above the rail.
		c.scroll(t, 32)
		// Then the wheel keeps its new position while the rail continues to open.
		for frame := range 10 {
			c.Frame()
			if got := c.y(t, "Activity icon"); math.Abs(float64(got-(y-32))) > 1 {
				t.Fatalf("frame %d pulled the header back after scrolling: %.1f -> %.1f", frame, y, got)
			}
		}
		// An explicit jump also restores follow at the current end.
		if err := c.Click("Jump to bottom"); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Second)
		if c.HasText("Jump to bottom") {
			t.Fatal("the jump did not restore following")
		}
	})
	t.Run("user keeps the clicked tool row in place when opening its result", func(t *testing.T) {
		// Given a tool rail with a catalog result under the live introduction.
		c := openScrollChat(t, false)
		parts := []harness.Part{
			{Type: harness.PartText, Text: "Checking the catalog."},
			{Type: harness.PartToolCall, ToolName: "mcp__cinema__local_catalog", ToolCallID: "dune", State: "completed", Input: map[string]any{"query": "Dune"}, Output: "Found the matching edition."},
		}
		for i := range 16 {
			parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: fmt.Sprint(i), State: "completed"})
		}
		c.stream(parts)
		c.Advance(time.Second)
		c.foldActivity(t)
		if err := c.Click("Expand activity"); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Second)
		c.scroll(t, 108)
		const tool = "MCP · cinema / local_catalog Dune"
		y := c.y(t, tool)
		// When the reader opens a specific result and the introduction grows.
		if err := c.Click(tool); err != nil {
			t.Fatal(err)
		}
		parts[0].Text += "\n\nChecking the dates and alternate titles in the catalog."
		c.stream(parts)
		// Then the tool row holds its position through the detail animation.
		for frame := range 30 {
			c.Frame()
			if got := c.y(t, tool); math.Abs(float64(got-y)) > 1 {
				t.Fatalf("frame %d moved the tool row from %.1f to %.1f", frame, y, got)
			}
		}
		if !c.HasText("Found the matching edition.") {
			t.Fatal("the tool result was not opened")
		}
	})
	for _, reduced := range []bool{true, false} {
		t.Run(fmt.Sprintf("user keeps reading while thinking automatically folds with reduced motion %t", reduced), func(t *testing.T) {
			// Given a short reasoning section above a pending tool.
			c := openScrollChat(t, reduced)
			thought := harness.Part{Type: harness.PartReasoning, Text: "Reviewing the candidates.", State: "streaming"}
			c.stream([]harness.Part{thought})
			c.Frame()
			c.Advance(time.Second)
			y := c.y(t, "Agent Assistant Streaming")
			// When the next tool automatically collapses the thinking section.
			thought.State = "done"
			c.stream([]harness.Part{thought, {Type: harness.PartText, Text: "Answer."}})
			for range 65 {
				c.Frame()
				// Then the pinned text never bounces down during the turn.
				if got := c.y(t, "Agent Assistant Streaming"); got > y+1 {
					t.Fatalf("automatic fold pulled the message down from %.1f to %.1f", y, got)
				}
			}
		})
	}
	t.Run("user interrupts a glide and follows again by scrolling back down", func(t *testing.T) {
		// Given a pinned conversation growing by a tool segment.
		c := openScrollChat(t, false)
		parts := []harness.Part{{Type: harness.PartText, Text: "Checking links."}}
		c.stream(parts)
		c.Frame()
		c.Advance(time.Second)
		const reply = "Agent Assistant Streaming"
		start := c.y(t, reply)
		parts = append(parts, harness.Part{Type: harness.PartToolCall, ToolName: "media_links", ToolCallID: "films", State: "input-available"})
		c.stream(parts)
		c.Frame()
		if first := c.y(t, reply); math.Abs(float64(first-start)) > 1 {
			t.Fatalf("new lines snapped from %.1f to %.1f", start, first)
		}
		for range 6 {
			c.Frame()
		}
		if next := c.y(t, reply); next >= start-1 || next < start-50 {
			t.Fatalf("expected a partial glide, moved %.1f", start-next)
		}
		// When the reader grabs the conversation during the glide.
		c.scroll(t, -36)
		paused := c.y(t, reply)
		c.Advance(time.Second)
		if got := c.y(t, reply); math.Abs(float64(got-paused)) > 1 || !c.HasText("Jump to bottom") {
			t.Fatalf("scroll interrupted at %.1f but ended at %.1f", paused, got)
		}
		// Then returning by wheel follows the next paragraph without another click.
		c.scroll(t, 500)
		c.Advance(time.Second)
		prev := c.y(t, reply)
		c.stream(append(parts, harness.Part{Type: harness.PartText, Text: "Here are the links.\n\nThe Congress.\n\nArrival.\n\nBlade Runner."}))
		c.Frame()
		c.Advance(time.Second)
		if y := c.y(t, reply); y >= prev-25 || c.HasText("Jump to bottom") {
			t.Fatalf("wheel did not resume follow, %.1f -> %.1f", prev, y)
		}
	})
	t.Run("user sees the space left by a long automatic fold shrink and disappear at completion", func(t *testing.T) {
		// Given a reasoning section taller than the viewport.
		c := openScrollChat(t, false)
		thought := harness.Part{Type: harness.PartReasoning, State: "streaming", Text: strings.Repeat("Checking a candidate.\n\n", 20)}
		c.stream([]harness.Part{thought})
		c.Frame()
		c.Advance(time.Second)
		// Pure reasoning folds automatically when the answer starts.
		thought.State = "done"
		parts := []harness.Part{thought, {Type: harness.PartText, Text: "Answer."}}
		c.stream(parts)
		c.Frame()
		c.Advance(2 * time.Second)
		c.Frame()
		c.Advance(time.Second)
		const reply = "Agent Assistant Streaming"
		held, ok := c.Find(reply)
		box, _ := c.Find("Agent Messages Scroll")
		if !ok || held.H < box.H*.3 || held.H > box.H*.65 {
			t.Fatalf("too much or too little room after fold: reply=%.1f view=%.1f", held.H, box.H)
		}
		parts[1].State = "completed"
		c.update(parts, harness.RunCompleted)
		c.Frame()
		c.Advance(time.Second)
		// Then the reply fits the finished content again and still follows the bottom.
		if end, ok := c.Find(reply); !ok || end.H >= held.H-40 || c.HasText("Jump to bottom") {
			t.Fatalf("expected no reserved space on completion, %.1f -> %.1f", held.H, end.H)
		}
	})
	t.Run("user switches chats and returns to the same visible message", func(t *testing.T) {
		// Given a reader partway up the history.
		c := openScrollChat(t, false)
		c.scroll(t, -380)
		c.Advance(time.Second)
		y := c.y(t, "Archive-18")
		// When a different conversation is opened and the first is restored.
		c.ctrl.OpenAgentFreeChat(c.other)
		c.Advance(time.Second)
		if !c.HasText("Other-23") || c.HasText("Jump to bottom") {
			t.Fatal("new conversation did not open on its last turn")
		}
		// A reply arrives in the first chat while the second is on screen.
		c.stream([]harness.Part{{Type: harness.PartText, Text: "A background reply."}})
		c.Frame()
		if !c.HasText("Other-23") || c.HasText("Jump to bottom") {
			t.Fatal("a background reply changed the active conversation")
		}
		c.ctrl.OpenAgentFreeChat(c.thread)
		c.Advance(time.Second)
		// Then the message is still at the same position in the viewport.
		if got := c.y(t, "Archive-18"); math.Abs(float64(got-y)) > 1 || !c.HasText("Jump to bottom") {
			t.Fatalf("lost the reading position: %.1f -> %.1f", y, got)
		}
		if err := c.Click("Jump to bottom"); err != nil {
			t.Fatal(err)
		}
		c.Advance(time.Second)
		if !c.HasText("A background reply.") || c.HasText("Jump to bottom") {
			t.Fatal("the latest reply was not reachable")
		}
	})
}
