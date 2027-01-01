package agentpane

import (
	"bytes"
	"image/png"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestShareReplyContext(t *testing.T) {
	snapshot := ui.NewSignalFunc(player.Snapshot{Title: "Demo", Artist: "Artist", Album: "Album", CurrentURL: "https://host.example/private?token=secret"}, nil)
	a := New(Host{Snapshot: func() ui.Reader[player.Snapshot] { return snapshot }})
	th := harness.Thread{PromptID: "overview", Messages: []harness.Message{
		{ID: "first", Role: "user", Text: "$overview"},
		{ID: "other", Role: "user", Text: "Different branch"},
		{ID: "next", Role: "user", Text: "My question"},
	}}
	msg := harness.Message{ID: "answer", Role: "assistant", ParentID: "next", Text: "Answer", ThinkingMs: 65000}
	req := a.replyShareRequest(th, msg, nil)
	if req.Title != "Demo" || req.SourceByline != "Artist · Album" || req.SourceURL != "" || len(req.UserPrompt) != 1 || req.UserPrompt[0].Text != "My question" || req.ThinkingLabel == "" {
		t.Fatalf("wrong share context: %s %s %v %q", req.Title, req.SourceByline, req.UserPrompt, req.ThinkingLabel)
	}
	msg.ParentID = "first"
	msg.ThinkingMs = 0
	req = a.replyShareRequest(th, msg, &harness.Run{ModelRef: "private/model"})
	if len(req.UserPrompt) != 0 || req.ThinkingLabel != "" {
		t.Fatal("unexpected auto-prompt or model in export")
	}
}

func TestShareImageDialog(t *testing.T) {
	prev := i18n.Locale()
	i18n.ApplyLocale(i18n.LangChineseSimplified)
	t.Cleanup(func() { i18n.ApplyLocale(prev) })
	snapshot := ui.NewSignalFunc(player.Snapshot{Title: "从街区到银幕：城市如何改变电影叙事", Artist: "影像档案", Album: "城市漫游"}, nil)
	a := New(Host{Snapshot: func() ui.Reader[player.Snapshot] { return snapshot }})
	th := harness.Thread{FreeChat: true, Messages: []harness.Message{{ID: "user", Role: "user", Text: "用三句话概括这段访谈。"}}}
	msg := harness.Message{ID: "reply", ParentID: "user", Role: "assistant", ThinkingMs: 2800, Text: "## 城市也是主角\n\n**空间决定视角。** 导演用街口的长镜头串起几条人物线，让同一段时间有了不同的节奏。\n\n- 光线变化暗示人物的心境。\n- 第 03:10 处用了一个长镜头。"}
	folder := t.TempDir()
	a.pickShareFolderFn = func() (string, error) { return folder, nil }
	copied, saved := make(chan []byte, 1), make(chan []byte, 1)
	a.copyImageFn = func(raw []byte) error { copied <- raw; return nil }
	a.saveFileFn = func(name string, raw []byte) (string, error) { saved <- raw; return name, nil }
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#34363a")))
		a.renderShareCardDialog()
	}, 960, 860)
	tt.SetLocale(i18n.LangChineseSimplified)
	defer tt.Close()
	a.shareRequest = a.replyShareRequest(th, msg, nil)
	a.shareDialogOpen.Set(true)
	tt.Frame()
	wait := func(ready func() bool) {
		t.Helper()
		for limit := time.Now().Add(5 * time.Second); time.Now().Before(limit); {
			tt.Frame()
			if ready() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timeout, texts %v", tt.Texts())
	}
	wait(func() bool { return !tt.HasText(i18n.T("sidebar.agent.share.rendering")) })
	tt.Advance(350 * time.Millisecond)
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q in %v", label, tt.Texts())
		}
		return r
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(300 * time.Millisecond)
	}
	card := find("Agent Share Image Preview")
	actions := find("Agent Share Actions")
	if card.W != 540 || actions.W != 540 || actions.H != 40 || math.Abs(float64(actions.Y-card.Y-card.H-20)) > 1 || tt.HasText(i18n.T("sidebar.agent.share.title")) {
		t.Fatalf("unexpected dialog layout, card=%v actions=%v", card, actions)
	}
	if _, ok := tt.Find(i18n.T("sidebar.agent.share.native")); ok != (runtime.GOOS == "darwin") {
		t.Fatal("wrong share-sheet platform")
	}
	copyLabel := i18n.T("sidebar.agent.share.copyImage")
	download := i18n.T("sidebar.agent.share.download")
	click(copyLabel)
	wait(func() bool { return len(copied) == 1 && tt.HasText(i18n.T("sidebar.agent.share.copied")) })
	raw := <-copied
	tt.Advance(3 * time.Second)
	click(download)
	click(i18n.T("sidebar.agent.share.downloadFull"))
	wait(func() bool { return len(saved) == 1 && tt.HasText(i18n.T("sidebar.agent.share.saved")) })
	if !bytes.Equal(raw, <-saved) {
		t.Fatal("download differs from clipboard")
	}
	im, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || im.Width != 1080 {
		t.Fatalf("bad export: %v, %v", im, err)
	}
	tt.Advance(3 * time.Second)
	click(download)
	click(i18n.T("sidebar.agent.share.downloadSplit"))
	find("Agent Share Split Options")
	tt.Type("0")
	tt.Frame()
	if !tt.HasText("0") {
		t.Fatalf("split count not focused %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	if !a.shareDialogOpen.Peek() || !tt.Focused(download) {
		t.Fatal("split dismissal did not restore download focus")
	}
	click(download)
	click(i18n.T("sidebar.agent.share.downloadSplit"))
	tt.Key(0, ui.KeyBackspace)
	tt.Type("2")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	wait(func() bool { return tt.HasText(i18n.T("sidebar.agent.share.saved")) })
	pages, err := filepath.Glob(filepath.Join(folder, "*", "*.png"))
	if err != nil || len(pages) != 2 {
		t.Fatalf("split export %v: %v", pages, err)
	}
	tt.Advance(3 * time.Second)
	tt.Resize(360, 480)
	tt.Advance(250 * time.Millisecond)
	r := find("Agent Share Card Dialog")
	if r.W != 328 || r.H > 432.1 {
		t.Fatalf("dialog not clamped: %v", r)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.shareDialogOpen.Peek() {
		t.Fatal("share dialog still open")
	}
}

func TestShareImageCount(t *testing.T) {
	for _, v := range []string{"-3", "0", "3.1", "x", strings.Repeat("9", 30)} {
		if _, ok := shareImageCount(v); ok {
			t.Errorf("accepted %q", v)
		}
	}
	for v, want := range map[string]int{"": 0, "  ": 0, "1": 1, "003": 3} {
		if got, ok := shareImageCount(v); !ok || got != want {
			t.Errorf("%q got %d,%v", v, got, ok)
		}
	}
}

func TestShareLongReply(t *testing.T) {
	a := New(Host{ChatScope: "test"})
	msg := harness.Message{Role: "assistant", Text: "## Diagram\n\n```mermaid\nflowchart LR\n A[First] --> B[Second]\n```\n\n" +
		"| Story | Camera |\n|---|---|\n| Introduction | Wide shot |\n| Conclusion | Close-up |\n\n" +
		"```go\nfmt.Println(123)\n```\n\n" + strings.Repeat("This line mentions **the city** and `a character`.\n\n", 65)}
	tt := ui.NewTester(func() { a.RenderOverlays() }, 900, 720)
	defer tt.Close()
	a.shareRequest = a.replyShareRequest(harness.Thread{}, msg, nil)
	a.shareDialogOpen.Set(true)
	tt.Frame()
	for end := time.Now().Add(5 * time.Second); tt.HasText(i18n.T("sidebar.agent.share.rendering")) && time.Now().Before(end); {
		time.Sleep(time.Millisecond * 5)
		tt.Frame()
	}
	tt.Advance(300 * time.Millisecond)
	before, ok := tt.Find("Agent Share Actions")
	if !ok || before.Y < 600 {
		t.Fatalf("missing actions %v %v", before, tt.Texts())
	}
	initial := tt.Image()
	tt.Scroll(ui.Point{X: 450, Y: 300}, 0, 10000)
	tt.Advance(500 * time.Millisecond)
	if bytes.Equal(initial.Pix, tt.Image().Pix) {
		t.Fatal("preview did not scroll")
	}
	if after, ok := tt.Find("Agent Share Actions"); !ok || after != before {
		t.Fatal("scrolling moved actions")
	}
}

// Surface: sharing a saved sidebar reply with only structured message parts.
func TestShareParentReply(t *testing.T) {
	// Given a child transcript and a link split across two items of the final answer.
	snapshot := ui.NewSignalFunc(player.Snapshot{}, nil)
	a := New(Host{Snapshot: func() ui.Reader[player.Snapshot] { return snapshot }})
	phase := func(text, key string) harness.Part {
		return harness.Part{Type: harness.PartText, Text: text, ProviderMetadata: []byte(`{"openai":{"phase":"` + key + `"}}`)}
	}
	msg := harness.Message{ID: "answer", Role: "assistant", Parts: []harness.Part{
		{Type: harness.PartToolCall, ToolName: "Task", ToolCallID: "parent"},
		{Type: harness.PartText, ParentToolCallID: "parent", Text: "Child only"},
		phase("Looking up", "commentary"), phase("[Arrival](", "final_answer"), phase("https://example.org)", "final_answer"),
	}}
	// When the user shares the reply.
	req := a.replyShareRequest(harness.Thread{}, msg, nil)
	// Then the link is whole, while commentary and final prose remain separate.
	if req.MarkdownBody != "Looking up\n\n[Arrival](https://example.org)" {
		t.Fatalf("shared %q", req.MarkdownBody)
	}
}
