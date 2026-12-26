package sidebar

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func newTestAgentService(t *testing.T, withProvider bool) *agent.Service {
	t.Helper()
	svc, err := agent.NewService(agent.Config{
		DataDir: t.TempDir(),
		Secrets: &harness.MemorySecrets{},
		Locale:  func() string { return "en" },
	})
	if err != nil {
		t.Fatalf("agent.NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if withProvider {
		err = svc.SaveProvider(context.Background(), harness.ProviderConfig{
			ID:       "test-openai",
			Kind:     harness.ProviderBYOK,
			PresetID: "openai",
			Name:     "OpenAI",
			ModelID:  "gpt-4.1",
			Enabled:  true,
		}, "sk-test-token")
		if err != nil {
			t.Fatalf("SaveProvider: %v", err)
		}
	}
	return svc
}

func newAgentTestCore(mediaURL string) *player.Core {
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = mediaURL
		sn.Title = "Demo HDR Talk.mkv"
		sn.Duration = 180
		sn.Position = 15
		sn.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "subrip", Selected: true}}
		sn.SID = 1
	})
	return core
}

func renderSidebarHostView(ctrl *Controller) func() {
	return func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}
}

func TestAgentLazyInitNotTriggeredOnTranscript(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/lazy.mp4")
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	var calls atomic.Int32
	ctrl.SetAgentProvider(func() (*agent.Service, error) {
		calls.Add(1)
		return newTestAgentService(t, true), nil
	})

	// Opening Transcript and Playlist must NEVER trigger EnsureAgent.
	ctrl.Show(beeui.SidebarTranscript)
	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	if calls.Load() != 0 {
		t.Fatalf("expected 0 EnsureAgent calls on Transcript open, got %d", calls.Load())
	}

	// Switch to Playlist tab -> still zero calls.
	ctrl.Show(beeui.SidebarPlaylist)
	tt.Advance(220 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 EnsureAgent calls on Playlist open, got %d", calls.Load())
	}

	// Switch back to Transcript -> still zero calls.
	ctrl.Show(beeui.SidebarTranscript)
	tt.Advance(220 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 EnsureAgent calls returning to Transcript, got %d", calls.Load())
	}

	// Click Overview tab -> lazily calls EnsureAgent once!
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("Click Overview: %v", err)
	}
	tt.Frame()
	if calls.Load() != 1 {
		t.Fatalf("expected 1 EnsureAgent call after clicking Overview, got %d", calls.Load())
	}

	// Click + New chat -> reuses already-initialized service (still 1 call).
	if err := tt.Click("New chat"); err != nil {
		t.Fatalf("Click New chat: %v", err)
	}
	tt.Frame()
	if calls.Load() != 1 {
		t.Fatalf("expected EnsureAgent to stay at 1 after New chat, got %d", calls.Load())
	}
}

func TestAgentComposerIMECJK(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/ime.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	if err := tt.Focus("Message Agent"); err != nil {
		t.Fatalf("Focus Message Agent: %v", err)
	}
	tt.Frame()

	// 1. CJK IME composing: Enter during Compose must NEVER submit!
	tt.Compose("zhongwen", 8)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ctrl.agentShell.draft.Peek() == "" && tt.HasText("zhongwen") {
		// Composing text is transient in IME; thread must NOT have submitted any user message.
	}
	tid := ctrl.agentShell.activeThreadID.Peek()
	th, err := svc.GetThread(context.Background(), tid)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if len(th.Messages) != 0 {
		t.Fatalf("expected 0 messages submitted during IME composition, got %d", len(th.Messages))
	}

	// Commit CJK text via Type.
	tt.Type("中文")
	tt.Frame()
	if !strings.Contains(ctrl.agentShell.draft.Peek(), "中文") {
		t.Fatalf("expected committed CJK text in draft, got %q", ctrl.agentShell.draft.Peek())
	}

	// 2. Shift+Enter inserts a newline without submitting.
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Frame()
	if !strings.Contains(ctrl.agentShell.draft.Peek(), "\n") {
		t.Fatalf("expected Shift+Enter to insert newline, got %q", ctrl.agentShell.draft.Peek())
	}
	th, _ = svc.GetThread(context.Background(), tid)
	if len(th.Messages) != 0 {
		t.Fatalf("expected Shift+Enter not to submit, got %d messages", len(th.Messages))
	}

	// 3. Inline pill badge ($overview) + Atomic Backspace deletion.
	ctrl.agentShell.draft.Set("hello $overview")
	tt.Frame()
	// Verify TextRanges computed for the pill.
	ranges, runs := computeComposerTextRanges(ctrl.agentShell.draft.Peek())
	if len(ranges) != 1 || len(runs) != 1 || runs[0].start != 6 || runs[0].end != 15 {
		t.Fatalf("unexpected pill ranges: %+v runs=%+v", ranges, runs)
	}
	// Move caret to end and press Backspace once -> entire "$overview" badge must be removed atomically!
	tt.Key(ui.Super, ui.KeyRight)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if got := ctrl.agentShell.draft.Peek(); got != "hello " {
		t.Fatalf("expected atomic Backspace to delete entire $overview pill leaving %q, got %q", "hello ", got)
	}
}

func TestAgentPopoverShortcutIsolation(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/iso.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	var leaked []ui.Key
	tt := ui.NewTester(func() {
		root := ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill))
		root.OnKey(func(ev ui.KeyEvent) bool {
			// Mirrors mainwin/input.go guard: never intercept when FocusTakesText or HasActiveOverlay.
			if ui.Current().FocusTakesText() || ctrl.HasActiveOverlay() {
				return false
			}
			leaked = append(leaked, ev.Key)
			return true
		})
		root.Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	// 1. Open @ mention menu by typing "@".
	if err := tt.Focus("Message Agent"); err != nil {
		t.Fatalf("Focus Message Agent: %v", err)
	}
	tt.Type("@")
	tt.Frame()
	if !ctrl.HasActiveOverlay() {
		t.Fatal("expected HasActiveOverlay() == true when @ mention menu is open")
	}
	if _, ok := tt.Find("Agent Mention Menu"); !ok {
		t.Fatalf("expected Agent Mention Menu visible, texts=%v", tt.Texts())
	}

	for _, k := range []ui.Key{ui.KeyDown, ui.KeyUp, ui.KeyLeft, ui.KeyRight, ui.KeySpace} {
		tt.Key(0, k)
		tt.Frame()
	}
	if len(leaked) != 0 {
		t.Fatalf("keys leaked to root shortcuts while @ menu open: %v", leaked)
	}

	// Re-open @ menu and close with Escape.
	ctrl.agentShell.mentionOpen.Set(true)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ctrl.HasActiveOverlay() {
		t.Fatal("expected Escape to close @ mention menu")
	}

	// 2. Open AgentModelSelect popover.
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector: %v", err)
	}
	tt.Frame()
	if !ctrl.HasActiveOverlay() {
		t.Fatal("expected HasActiveOverlay() == true when AgentModelSelect is open")
	}
	if _, ok := tt.Find("Agent Model Select Popover"); !ok {
		t.Fatalf("expected Agent Model Select Popover visible, texts=%v", tt.Texts())
	}
	if err := tt.Focus("Agent Model Select Popover"); err != nil {
		t.Fatalf("Focus Agent Model Select Popover: %v", err)
	}
	for _, k := range []ui.Key{ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown} {
		tt.Key(0, k)
		tt.Frame()
	}
	if len(leaked) != 0 {
		t.Fatalf("keys leaked to root shortcuts while AgentModelSelect open: %v", leaked)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ctrl.HasActiveOverlay() {
		t.Fatal("expected Escape to close AgentModelSelect popover")
	}
}

func TestAgentPopoverBoundsWithinSidebar(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/bounds.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	sbRect, ok := tt.Find("Trailing Sidebar Surface")
	if !ok {
		t.Fatal("expected Trailing Sidebar Surface")
	}
	if sbRect.W < 419 || sbRect.W > 421 {
		t.Fatalf("expected 420px sidebar surface, got %+v", sbRect)
	}

	assertWithinSidebar := func(name string, r ui.Rect) {
		t.Helper()
		if r.W <= 0 || r.H <= 0 {
			t.Fatalf("%s has empty bounds: %+v", name, r)
		}
		if r.X < sbRect.X-0.5 || r.X+r.W > sbRect.X+sbRect.W+0.5 {
			t.Fatalf("%s bounds %+v overflow sidebar [%v, %v] (HDR underlay violation!)", name, r, sbRect.X, sbRect.X+sbRect.W)
		}
	}

	// 1. @ Mention Menu bounds.
	ctrl.agentShell.mentionOpen.Set(true)
	tt.Frame()
	mRect, ok := tt.Find("Agent Mention Menu")
	if !ok {
		t.Fatal("expected Agent Mention Menu")
	}
	assertWithinSidebar("Agent Mention Menu", mRect)
	ctrl.agentShell.mentionOpen.Set(false)
	tt.Frame()

	// 2. AgentModelSelect popover bounds.
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector: %v", err)
	}
	tt.Frame()
	msRect, ok := tt.Find("Agent Model Select Popover")
	if !ok {
		t.Fatal("expected Agent Model Select Popover")
	}
	assertWithinSidebar("Agent Model Select Popover", msRect)
	ctrl.agentShell.modelMenuOpen.Set(false)
	tt.Frame()

	// 3. Skill Switcher (▾) menu bounds.
	if err := tt.Click("Skills & tabs"); err != nil {
		t.Fatalf("Click Skills & tabs: %v", err)
	}
	tt.Frame()
	skRect, ok := tt.Find("Agent Skill Switcher Menu")
	if !ok {
		t.Fatal("expected Agent Skill Switcher Menu")
	}
	assertWithinSidebar("Agent Skill Switcher Menu", skRect)
}

func TestAgentWorkspaceTabsAndStatusDots(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/tabs.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 1100, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	// Verify core workspace tabs and right utility bar buttons.
	for _, want := range []string{"Transcript", "Overview", "FAQ", "Mind Map", "New chat", "History", "Skills & tabs"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("expected tab/control %q, texts=%v", want, tt.Texts())
		}
	}

	// Create a new Free Chat tab and verify it appears with a Close button.
	if err := tt.Click("New chat"); err != nil {
		t.Fatalf("Click New chat: %v", err)
	}
	tt.Frame()
	chatID := ctrl.agentShell.activeThreadID.Peek()
	if chatID == "" {
		t.Fatal("expected active free-chat thread ID")
	}

	// Simulate status dots on Overview while we're on Free Chat:
	// 1) Running -> amber (#F59E0B)
	ovThread, err := svc.EnsureSkillThread(context.Background(), agent.MediaKeyForURL("/movies/tabs.mp4"), "overview")
	if err != nil {
		t.Fatalf("EnsureSkillThread overview: %v", err)
	}
	ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
		ThreadID: ovThread.ID,
		Seq:      1,
		Run:      &harness.Run{ID: "r1", ThreadID: ovThread.ID, Status: harness.RunRunning},
	})
	tt.Frame()
	show, col, _ := ctrl.agentShell.tabStatusDotTracked(agentOverviewTabKey)
	if !show || col != agentStatusColorRunning {
		t.Fatalf("expected running amber dot (%s), got show=%v col=%q", agentStatusColorRunning, show, col)
	}

	// 2) Completed while Overview is NOT active -> emerald unread dot (#10B981)
	ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
		ThreadID: ovThread.ID,
		Seq:      2,
		Run:      &harness.Run{ID: "r1", ThreadID: ovThread.ID, Status: harness.RunCompleted},
	})
	tt.Frame()
	show, col, _ = ctrl.agentShell.tabStatusDotTracked(agentOverviewTabKey)
	if !show || col != agentStatusColorUnread {
		t.Fatalf("expected unread emerald dot (%s), got show=%v col=%q", agentStatusColorUnread, show, col)
	}

	// 3) Activate Overview tab -> unread emerald dot cleared immediately!
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("Click Overview: %v", err)
	}
	tt.Frame()
	show, _, _ = ctrl.agentShell.tabStatusDotTracked(agentOverviewTabKey)
	if show {
		t.Fatal("expected unread emerald dot to clear immediately when Overview tab is activated")
	}

	// 4) Error run -> red dot (#EF4444)
	ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
		ThreadID: ovThread.ID,
		Seq:      3,
		Run:      &harness.Run{ID: "r2", ThreadID: ovThread.ID, Status: harness.RunError, Error: "boom"},
	})
	tt.Frame()
	show, col, _ = ctrl.agentShell.tabStatusDotTracked(agentOverviewTabKey)
	if !show || col != agentStatusColorError {
		t.Fatalf("expected error red dot (%s), got show=%v col=%q", agentStatusColorError, show, col)
	}
}

type seekRecordingBackend struct {
	mu     sync.Mutex
	closed chan struct{}
	seekCh chan float64
	seeks  []float64
}

func newSeekRecordingBackend() *seekRecordingBackend {
	return &seekRecordingBackend{
		closed: make(chan struct{}),
		seekCh: make(chan float64, 16),
	}
}

func (b *seekRecordingBackend) Start() error                             { return nil }
func (b *seekRecordingBackend) Get(string, mpv.Format) (any, error)      { return nil, nil }
func (b *seekRecordingBackend) Set(string, mpv.Format, any) error        { return nil }
func (b *seekRecordingBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *seekRecordingBackend) Unobserve(uint64) error                   { return nil }
func (b *seekRecordingBackend) CommandString(string) error               { return nil }
func (b *seekRecordingBackend) Wake()                                    {}
func (b *seekRecordingBackend) AddHook(uint64, string, int) error        { return nil }
func (b *seekRecordingBackend) ContinueHook(uint64) error                { return nil }
func (b *seekRecordingBackend) Close()                                   { close(b.closed) }
func (b *seekRecordingBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}

func (b *seekRecordingBackend) Command(args []string, _ uint64, _ bool) error {
	if len(args) >= 2 && args[0] == "seek" {
		if d, err := time.ParseDuration(args[1] + "s"); err == nil {
			sec := d.Seconds()
			b.mu.Lock()
			b.seeks = append(b.seeks, sec)
			b.mu.Unlock()
			select {
			case b.seekCh <- sec:
			default:
			}
		}
	}
	return nil
}

func (b *seekRecordingBackend) waitSeek(t *testing.T) float64 {
	t.Helper()
	select {
	case sec := <-b.seekCh:
		return sec
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for seek command")
		return 0
	}
}

func TestAgentOverviewPlayheadSync(t *testing.T) {
	cfg := openTestConfig(t)
	seekBackend := newSeekRecordingBackend()
	mpvCtrl := mpv.NewController(seekBackend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("mpvCtrl.Start: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)
	core := player.NewCore(1, player.CoreDeps{MPV: mpvCtrl})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/overview.mp4"
		sn.Title = "Color Pipeline Deep Dive"
		sn.Duration = 180
		sn.Position = 10
	})

	svc := newTestAgentService(t, true)
	mediaKey := agent.MediaKeyForURL("/movies/overview.mp4")
	ovThread, err := svc.EnsureSkillThread(context.Background(), mediaKey, "overview")
	if err != nil {
		t.Fatalf("EnsureSkillThread: %v", err)
	}

	overviewMD := `# HDR Tone Mapping Explained

## Chapters
- 0:00 Introduction — Overview of HDR10 and Dolby Vision pipelines
- 1:00 Spline Curves — Comparing knee roll-off and highlight preservation
- 2:00 Practical Tuning — Real-world grading recommendations

## Key quotes
- 1:15 "Highlight roll-off matters more than peak brightness alone."`

	now := time.Now().UTC()
	userMsg := harness.Message{ID: "u1", ThreadID: ovThread.ID, Role: "user", Text: "$overview", CreatedAt: now}
	asstMsg := harness.Message{
		ID:        "a1",
		ThreadID:  ovThread.ID,
		ParentID:  "u1",
		Role:      "assistant",
		Text:      overviewMD,
		Parts:     []harness.Part{{Type: harness.PartText, Text: overviewMD}},
		CreatedAt: now,
	}
	if err := svc.Store.PutMessage(context.Background(), userMsg); err != nil {
		t.Fatalf("PutMessage user: %v", err)
	}
	if err := svc.Store.PutMessage(context.Background(), asstMsg); err != nil {
		t.Fatalf("PutMessage assistant: %v", err)
	}
	if err := svc.Store.SetLeafID(context.Background(), ovThread.ID, asstMsg.ID); err != nil {
		t.Fatalf("SetLeafID: %v", err)
	}

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentOverview()
	ctrl.SetAgentTimeOverride(90, 180) // 1:30 -> middle of chapter 1 (1:00..2:00, progress = 0.5)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 720)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	if !tt.HasText("HDR Tone Mapping Explained") {
		t.Fatalf("expected structured Overview takeaway, texts=%v", tt.Texts())
	}
	if !tt.HasText("Spline Curves") {
		t.Fatalf("expected Overview chapter title, texts=%v", tt.Texts())
	}

	// Click second chapter -> seeks to 60s.
	if err := tt.Click("Chapter 1:00 Spline Curves"); err != nil {
		t.Fatalf("Click chapter: %v", err)
	}
	tt.Frame()
	if got := seekBackend.waitSeek(t); got != 60 {
		t.Fatalf("expected click on 1:00 chapter to seek to 60s, got %v", got)
	}

	// Click Key Quote timestamp chip -> seeks to 75s.
	if err := tt.Click("Seek quote 1:15"); err != nil {
		t.Fatalf("Click quote seek chip: %v", err)
	}
	tt.Frame()
	if got := seekBackend.waitSeek(t); got != 75 {
		t.Fatalf("expected click on 1:15 quote chip to seek to 75s, got %v", got)
	}

	// Advance playhead override and verify no untracked/owned writes.
	ctrl.SetAgentTimeOverride(150, 180)
	tt.Frame()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestAgentStreamingPatchesAndDamage(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/stream.mp4")
	svc := newTestAgentService(t, true)
	mediaKey := agent.MediaKeyForURL("/movies/stream.mp4")

	th, err := svc.CreateThread(context.Background(), mediaKey, "Streaming Stress Test")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Seed 6 historical turns (12 messages).
	now := time.Now().UTC()
	parentID := ""
	for i := 0; i < 6; i++ {
		uid := "hist-u-" + string(rune('a'+i))
		aid := "hist-a-" + string(rune('a'+i))
		_ = svc.Store.PutMessage(context.Background(), harness.Message{
			ID: uid, ThreadID: th.ID, ParentID: parentID, Role: "user", Text: "Question " + uid, CreatedAt: now,
		})
		_ = svc.Store.PutMessage(context.Background(), harness.Message{
			ID: aid, ThreadID: th.ID, ParentID: uid, Role: "assistant",
			Text:  "Historical answer " + aid,
			Parts: []harness.Part{{Type: harness.PartText, Text: "Historical answer " + aid}},
			CreatedAt: now,
		})
		parentID = aid
	}
	_ = svc.Store.SetLeafID(context.Background(), th.ID, parentID)

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(th.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	// Start a streaming turn and inject 100 rapid ThreadPatch updates.
	runID := "run-stream-1"
	uLive := harness.Message{ID: "u-live", ThreadID: th.ID, ParentID: parentID, Role: "user", Text: "Stream 100 patches", CreatedAt: now}
	aLiveID := "a-live"
	var acc strings.Builder
	for i := 0; i < 100; i++ {
		acc.WriteString("chunk ")
		if i%10 == 9 {
			acc.WriteString("[0:30] ")
		}
		txt := acc.String()
		aMsg := harness.Message{
			ID:        aLiveID,
			ThreadID:  th.ID,
			ParentID:  uLive.ID,
			RunID:     runID,
			Role:      "assistant",
			Text:      txt,
			Parts:     []harness.Part{{Type: harness.PartText, Text: txt}},
			CreatedAt: now,
		}
		leaf := aLiveID
		msgs := []harness.Message{aMsg}
		if i == 0 {
			msgs = []harness.Message{uLive, aMsg}
		}
		ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
			ThreadID: th.ID,
			Seq:      int64(i + 1),
			LeafID:   &leaf,
			Messages: msgs,
			Run: &harness.Run{
				ID:       runID,
				ThreadID: th.ID,
				Status:   harness.RunRunning,
				ContextStatus: &harness.ContextStatus{
					EstimatedTokens: 4200 + i*10,
					ContextWindow:   128000,
				},
			},
		})
		tt.Frame()
	}

	// Complete the streaming run.
	leaf := aLiveID
	finalText := acc.String()
	ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
		ThreadID: th.ID,
		Seq:      101,
		LeafID:   &leaf,
		Messages: []harness.Message{{
			ID: aLiveID, ThreadID: th.ID, ParentID: uLive.ID, RunID: runID, Role: "assistant",
			Text: finalText, Parts: []harness.Part{{Type: harness.PartText, Text: finalText}}, CreatedAt: now,
		}},
		Run: &harness.Run{ID: runID, ThreadID: th.ID, Status: harness.RunCompleted},
	})
	tt.Advance(400 * time.Millisecond)

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("expected 0 untracked signal reads, got %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("expected 0 owned signal writes, got %v", ow)
	}

	// Render PNG snapshots at 420px and 640px sidebar widths.
	snapDir := t.TempDir()
	for _, w := range []float32{420, 640} {
		ctrl.SetTrailingWidth(w)
		tt.Resize(1280, 720)
		tt.Advance(250 * time.Millisecond)
		img := tt.Image()
		if img == nil || img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
			t.Fatalf("empty rendered snapshot at width %.0f", w)
		}
		outPath := filepath.Join(snapDir, "agent_sidebar_"+string(rune('0'+int(w/100)))+".png")
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create snapshot: %v", err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode PNG snapshot: %v", err)
		}
		_ = f.Close()
	}
}

func TestAgentBranchSwitcherAndHistorySheet(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/branches.mp4")
	svc := newTestAgentService(t, true)
	mediaKey := agent.MediaKeyForURL("/movies/branches.mp4")
	ctx := context.Background()

	// Create a thread with 2 sibling assistant versions (branch 1/2 and 2/2).
	th, err := svc.CreateThread(ctx, mediaKey, "Branch Conversation")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	now := time.Now().UTC()
	u1 := harness.Message{ID: "u1", ThreadID: th.ID, Role: "user", Text: "Compare codecs", CreatedAt: now}
	a1 := harness.Message{
		ID: "a1", ThreadID: th.ID, ParentID: "u1", Role: "assistant",
		Text: "Version One Answer", Parts: []harness.Part{{Type: harness.PartText, Text: "Version One Answer"}}, CreatedAt: now,
	}
	a2 := harness.Message{
		ID: "a2", ThreadID: th.ID, ParentID: "u1", Role: "assistant",
		Text: "Version Two Answer", Parts: []harness.Part{{Type: harness.PartText, Text: "Version Two Answer"}}, CreatedAt: now.Add(time.Second),
	}
	_ = svc.Store.PutMessage(ctx, u1)
	_ = svc.Store.PutMessage(ctx, a1)
	_ = svc.Store.PutMessage(ctx, a2)
	_ = svc.Store.SetLeafID(ctx, th.ID, a2.ID)

	// Verify VidBee date grouping helper covers Today, Yesterday, localized weekday, and localized date.
	buckets := groupThreadsByDateLocale([]harness.ThreadSummary{
		{ID: "t1", Title: "Today Chat", UpdatedAt: now},
		{ID: "t2", Title: "Yesterday Chat", UpdatedAt: now.AddDate(0, 0, -1)},
		{ID: "t3", Title: "Last Week Chat", UpdatedAt: now.AddDate(0, 0, -4)},
		{ID: "t4", Title: "Older Chat", UpdatedAt: now.AddDate(0, 0, -20)},
	}, now, "en")
	if len(buckets) != 4 || buckets[0].Kind != "today" || buckets[1].Kind != "yesterday" || buckets[2].Kind != "weekday" || buckets[3].Kind != "date" {
		t.Fatalf("unexpected date buckets: %+v", buckets)
	}
	if buckets[0].Label != "Today" || buckets[1].Label != "Yesterday" || buckets[2].Label != now.Local().AddDate(0, 0, -4).Weekday().String() {
		t.Fatalf("unexpected bucket labels: %+v", buckets)
	}

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(th.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	// Currently showing branch 2/2.
	if !tt.HasText("Version Two Answer") {
		t.Fatalf("expected Version Two Answer visible, texts=%v", tt.Texts())
	}
	if !tt.HasText("2/2") {
		t.Fatalf("expected branch switcher showing 2/2, texts=%v", tt.Texts())
	}

	// Switch to previous sibling branch -> 1/2 showing Version One Answer!
	if err := tt.Click("Previous version"); err != nil {
		t.Fatalf("Click Previous version: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("1/2") || !tt.HasText("Version One Answer") {
		t.Fatalf("expected branch 1/2 with Version One Answer after switch, texts=%v", tt.Texts())
	}

	// Open History sheet, open ⋯ menu -> Rename modal -> Delete confirmation modal!
	if err := tt.Click("History"); err != nil {
		t.Fatalf("Click History: %v", err)
	}
	tt.Frame()
	if !ctrl.HasActiveOverlay() {
		t.Fatal("expected HasActiveOverlay() == true when History sheet is open")
	}
	if !tt.HasText("Today") || !tt.HasText("Branch Conversation") {
		t.Fatalf("expected History sheet with Today bucket and thread title, texts=%v", tt.Texts())
	}

	// Open ⋯ row menu -> Rename dialog.
	if err := tt.Click("More actions Branch Conversation"); err != nil {
		t.Fatalf("Click More actions: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("Click Rename in menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Rename Conversation Dialog"); !ok {
		t.Fatalf("expected centered Rename Conversation Dialog, texts=%v", tt.Texts())
	}
	if err := tt.Focus("Rename thread input"); err != nil {
		t.Fatalf("Focus rename input: %v", err)
	}
	tt.Key(ui.Super, ui.KeyA)
	tt.Type("Renamed Chat")
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click Save rename: %v", err)
	}
	tt.Advance(100 * time.Millisecond)

	updated, err := svc.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after rename: %v", err)
	}
	if updated.Title != "Renamed Chat" {
		t.Fatalf("expected renamed title %q, got %q", "Renamed Chat", updated.Title)
	}

	// Open ⋯ row menu -> Delete confirmation dialog.
	if err := tt.Click("More actions Renamed Chat"); err != nil {
		t.Fatalf("Click More actions after rename: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("Click Delete in menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Delete Conversation Dialog"); !ok {
		t.Fatalf("expected centered Delete Conversation Dialog, texts=%v", tt.Texts())
	}
	if err := tt.Click("Confirm"); err != nil {
		t.Fatalf("Click Confirm delete: %v", err)
	}
	tt.Advance(100 * time.Millisecond)

	if _, err := svc.GetThread(ctx, th.ID); err == nil {
		t.Fatal("expected thread to be deleted after confirm delete")
	}
}

func TestAgentTabUnderlineStabilityAcrossScrollAndResize(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/underline.mp4")
	svc := newTestAgentService(t, true)
	mediaKey := agent.MediaKeyForURL("/movies/underline.mp4")

	// Seed 2 free chats so the tab strip overflows horizontally at 420px.
	c1, err := svc.CreateThread(context.Background(), mediaKey, "Color Pipeline Notes")
	if err != nil {
		t.Fatalf("CreateThread 1: %v", err)
	}
	c2, err := svc.CreateThread(context.Background(), mediaKey, "Audio Mix Discussion")
	if err != nil {
		t.Fatalf("CreateThread 2: %v", err)
	}

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 1280, 640)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	assertUnderlineAligned := func(step string, tabLabel string) {
		t.Helper()
		bar, ok := tt.Find("Sidebar Tab Underline")
		if !ok {
			t.Fatalf("[%s] Sidebar Tab Underline not found", step)
		}
		track, ok := tt.Find("Sidebar Tab Track")
		if !ok {
			t.Fatalf("[%s] Sidebar Tab Track not found", step)
		}
		scrollRect, ok := tt.Find("Sidebar Tab Scroll")
		if !ok {
			t.Fatalf("[%s] Sidebar Tab Scroll not found", step)
		}
		tabRect, ok := tt.Find(tabLabel)
		if !ok {
			t.Fatalf("[%s] active tab %q not found", step, tabLabel)
		}

		// Scan rendered accent pixels along the underline row inside the visible scroll viewport.
		img := tt.Image()
		y := int(bar.Y + bar.H/2)
		scanStart := int(max(bar.X, scrollRect.X))
		scanEnd := int(min(bar.X+bar.W, scrollRect.X+scrollRect.W))
		minX := 1 << 30
		maxX := -1
		cnt := 0
		for x := scanStart; x < scanEnd; x++ {
			px := img.RGBAAt(x, y)
			if px.B > 180 && px.R < 130 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				cnt++
			}
		}
		if cnt == 0 {
			t.Fatalf("[%s] no underline accent pixels found in [%d,%d) y=%d for tab %q (%+v)", step, scanStart, scanEnd, y, tabLabel, tabRect)
		}

		// Compute local coordinates relative to tabsTrackEl (scroll-invariant).
		underlineLocalX := float64(minX) - float64(track.X)
		underlineW := float64(maxX - minX + 1)
		activeTabLocalX := float64(tabRect.X) - float64(track.X)
		activeTabW := float64(tabRect.W)

		// Clamp expected visible span if tab is partially clipped by utility bar + fade.
		visLeft := math.Max(float64(tabRect.X), float64(scrollRect.X))
		visRight := math.Min(float64(tabRect.X+tabRect.W), float64(scrollRect.X+scrollRect.W-132))
		if visRight > visLeft+4 && math.Abs(visLeft-float64(tabRect.X)) < 1 && math.Abs(visRight-float64(tabRect.X+tabRect.W)) < 1 {
			if math.Abs(underlineLocalX-activeTabLocalX) > 1.5 || math.Abs(underlineW-activeTabW) > 1.5 {
				t.Fatalf("[%s] underline flew off! underline=(localX=%.1f w=%.1f) activeTab %q=(localX=%.1f w=%.1f) track=%+v tab=%+v",
					step, underlineLocalX, underlineW, tabLabel, activeTabLocalX, activeTabW, track, tabRect)
			}
		}
	}

	assertUnderlineAligned("initial-transcript", "Transcript")

	// Switch across unscrolled and scrolled tabs (Overview -> FAQ -> Chat 1 -> Chat 2 -> Playlist -> Overview).
	ctrl.OpenAgentOverview()
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("overview", "Overview")

	ctrl.OpenAgentSkill("generate-faq")
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("faq", "FAQ")

	ctrl.OpenAgentFreeChat(c1.ID)
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("chat-1", "Color Pipeline Notes")

	ctrl.OpenAgentFreeChat(c2.ID)
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("chat-2-scrolled", "Audio Mix Discussion")

	ctrl.Show(beeui.SidebarPlaylist)
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("playlist-scrolled", "Playlist")

	// Resize sidebar width 420px -> 640px -> 420px and verify underline stays strictly aligned.
	ctrl.OpenAgentOverview()
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("before-resize-420", "Overview")

	ctrl.SetTrailingWidth(640)
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("resized-640", "Overview")

	ctrl.SetTrailingWidth(420)
	tt.Advance(260 * time.Millisecond)
	assertUnderlineAligned("resized-back-420", "Overview")

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}

func TestAgentComposerCollapsedVsExpandedGeometry(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/composer.mp4")
	svc := newTestAgentService(t, false)
	// Configure a reasoning-capable Vision model so both Model & Reasoning effort rows appear.
	if err := svc.SaveProvider(context.Background(), harness.ProviderConfig{
		ID:       "test-openai",
		Kind:     harness.ProviderBYOK,
		PresetID: "openai",
		Name:     "OpenAI",
		ModelID:  "gpt-5",
		Enabled:  true,
	}, "sk-test-token"); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	// 1. Collapsed single-line pill geometry.
	capRect, ok := tt.Find("Agent Composer Capsule")
	if !ok {
		t.Fatal("Agent Composer Capsule not found")
	}
	plusRect, ok := tt.Find("Attach images")
	if !ok {
		t.Fatal("Attach images (+) button not found")
	}
	modelRect, ok := tt.Find("Agent Model Selector")
	if !ok {
		t.Fatal("Agent Model Selector trigger not found")
	}
	sendRect, ok := tt.Find("Send")
	if !ok {
		t.Fatal("Send button not found")
	}

	if capRect.H > 56 {
		t.Fatalf("expected compact single-line capsule height <= 56px, got %.1f (%+v)", capRect.H, capRect)
	}
	if math.Abs(float64(plusRect.Y-sendRect.Y)) > 2 {
		t.Fatalf("expected + button and Send button on same single horizontal row: plus=%+v send=%+v", plusRect, sendRect)
	}
	if math.Abs(float64(modelRect.Y-sendRect.Y)) > 2 {
		t.Fatalf("expected Model selector and Send button on same single horizontal row: model=%+v send=%+v", modelRect, sendRect)
	}
	collapsedPlusLocalY := plusRect.Y - capRect.Y

	// 2. Insert newline -> transitions to expanded card with controls gliding down to footer row
	//    (capsule is bottom-anchored so it grows upward, moving the editor above the footer controls).
	ctrl.agentShell.draft.Set("First line\nSecond line")
	tt.Advance(350 * time.Millisecond)

	expCapRect, _ := tt.Find("Agent Composer Capsule")
	expEditorRect, _ := tt.Find("Message Agent")
	expPlusRect, _ := tt.Find("Attach images")
	expModelRect, _ := tt.Find("Agent Model Selector")
	expSendRect, _ := tt.Find("Send")

	if expCapRect.H <= 76 {
		t.Fatalf("expected expanded multiline capsule height > 76px, got %.1f", expCapRect.H)
	}
	expPlusLocalY := expPlusRect.Y - expCapRect.Y
	if expPlusLocalY <= collapsedPlusLocalY+30 {
		t.Fatalf("expected + button to glide down into capsule footer row: collapsedLocalY=%.1f expandedLocalY=%.1f", collapsedPlusLocalY, expPlusLocalY)
	}
	if expPlusRect.Y < expEditorRect.Y+expEditorRect.H-2 {
		t.Fatalf("expected + button below editor in footer row: editor=%+v plus=%+v", expEditorRect, expPlusRect)
	}
	if math.Abs(float64(expPlusRect.Y-expSendRect.Y)) > 2 || math.Abs(float64(expModelRect.Y-expSendRect.Y)) > 2 {
		t.Fatalf("expected footer controls aligned on bottom row: plus=%+v model=%+v send=%+v", expPlusRect, expModelRect, expSendRect)
	}

	// 3. Clearing draft collapses back cleanly to compact single-line pill.
	ctrl.agentShell.draft.Set("")
	tt.Advance(350 * time.Millisecond)
	reCollapsedCap, _ := tt.Find("Agent Composer Capsule")
	if reCollapsedCap.H > 56 {
		t.Fatalf("expected capsule to collapse back <= 56px, got %.1f", reCollapsedCap.H)
	}

	// 4. Attaching an image forces expanded card with attachments strip and footer controls.
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 60, G: 140, B: 240, A: 255})
	_ = png.Encode(&buf, img)
	tid := ctrl.agentShell.activeThreadID.Peek()
	att, err := svc.SaveImageAttachment(context.Background(), tid, "frame.png", buf.Bytes())
	if err != nil {
		t.Fatalf("SaveImageAttachment: %v", err)
	}
	ctrl.agentShell.attachments.Set([]harness.ImageAttachment{att})
	tt.Advance(350 * time.Millisecond)

	if _, ok := tt.Find("Composer Attachments Strip"); !ok {
		t.Fatal("expected Composer Attachments Strip visible")
	}
	attCapRect, _ := tt.Find("Agent Composer Capsule")
	attPlusRect, _ := tt.Find("Attach images")
	attSendRect, _ := tt.Find("Send")
	if attCapRect.H <= 100 {
		t.Fatalf("expected expanded capsule with image attachment > 100px, got %.1f", attCapRect.H)
	}
	if math.Abs(float64(attPlusRect.Y-attSendRect.Y)) > 2 {
		t.Fatalf("expected footer controls aligned with attachment: plus=%+v send=%+v", attPlusRect, attSendRect)
	}
	ctrl.agentShell.attachments.Set(nil)
	tt.Advance(350 * time.Millisecond)

	// 5. Verify VidBee 2-row AgentModelSelect popover navigation (Root -> Model CommandMenu & Reasoning Effort).
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Model") || !tt.HasText("Reasoning effort") {
		t.Fatalf("expected 2-row VidBee root model menu, texts=%v", tt.Texts())
	}
	if err := tt.Click("Model"); err != nil {
		t.Fatalf("Click Model row: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Search models"); !ok {
		t.Fatalf("expected searchable model CommandMenu, texts=%v", tt.Texts())
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("Click Back from models: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Reasoning effort"); err != nil {
		t.Fatalf("Click Reasoning effort row: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Reasoning High"); err != nil {
		t.Fatalf("Click Reasoning High: %v", err)
	}
	tt.Frame()
	if got := ctrl.agentShell.selectedThinking.Peek(); got != harness.ThinkingHigh {
		t.Fatalf("expected selectedThinking=high, got %q", got)
	}
}

func TestAgentVidBeeHistoryDrawerAndDialogs(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/history_vidbee.mp4")
	svc := newTestAgentService(t, true)
	mediaKey := agent.MediaKeyForURL("/movies/history_vidbee.mp4")
	ctx := context.Background()

	// Seed a free chat and a skill thread across VidBee's date buckets.
	freeTh, err := svc.CreateThread(ctx, mediaKey, "HDR Grading Chat")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	ovTh, err := svc.EnsureSkillThread(ctx, mediaKey, "overview")
	if err != nil {
		t.Fatalf("EnsureSkillThread: %v", err)
	}
	_ = ovTh

	now := time.Now()
	zhBuckets := groupThreadsByDateLocale([]harness.ThreadSummary{
		{ID: "1", Title: "A", UpdatedAt: now},
		{ID: "2", Title: "B", UpdatedAt: now.AddDate(0, 0, -1)},
		{ID: "3", Title: "C", UpdatedAt: now.AddDate(0, 0, -3)},
		{ID: "4", Title: "D", UpdatedAt: now.AddDate(0, 0, -15)},
	}, now, "zh-Hans")
	if len(zhBuckets) != 4 || !strings.HasPrefix(zhBuckets[2].Label, "星期") || !strings.Contains(zhBuckets[3].Label, "年") {
		t.Fatalf("expected localized zh-Hans weekday and date labels, got %+v", zhBuckets)
	}

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(freeTh.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 1000, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	sbRect, ok := tt.Find("Trailing Sidebar Surface")
	if !ok {
		t.Fatal("Trailing Sidebar Surface not found")
	}

	if err := tt.Click("History"); err != nil {
		t.Fatalf("Click History: %v", err)
	}
	tt.Frame()

	// Full-height right Sheet: Top == sidebar Top (0 relative), NO search bar!
	sheetRect, ok := tt.Find("Agent History Sheet")
	if !ok {
		t.Fatal("Agent History Sheet not found")
	}
	if math.Abs(float64(sheetRect.Y-sbRect.Y)) > 1 || math.Abs(float64(sheetRect.H-sbRect.H)) > 1 {
		t.Fatalf("expected full-height history sheet matching sidebar Y=%.1f H=%.1f, got %+v", sbRect.Y, sbRect.H, sheetRect)
	}
	if sheetRect.W > 385 {
		t.Fatalf("expected right history sheet max width 384px, got %.1f", sheetRect.W)
	}
	if _, hasSearch := tt.Find("Search history"); hasSearch {
		t.Fatal("VidBee history drawer must NOT render a search input bar")
	}

	// Skill thread ⋯ menu must NOT offer Rename (free-chat only), ONLY Delete.
	if err := tt.Click("More actions Overview"); err != nil {
		t.Fatalf("Click More actions Overview: %v", err)
	}
	tt.Frame()
	if _, hasRename := tt.Find("Rename"); hasRename {
		t.Fatal("expected Rename to be hidden for non-free-chat skill thread")
	}
	if _, hasDelete := tt.Find("Delete"); !hasDelete {
		t.Fatal("expected Delete option in ⋯ menu for skill thread")
	}

	// Dismiss Overview's ⋯ menu via Escape, then open free-chat row's ⋯ menu -> must show BOTH Rename and Delete.
	if err := tt.Focus("Agent History Overlay"); err != nil {
		t.Fatalf("Focus Agent History Overlay: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("More actions HDR Grading Chat"); err != nil {
		t.Fatalf("Click More actions HDR Grading Chat: %v", err)
	}
	tt.Frame()
	if _, hasRename := tt.Find("Rename"); !hasRename {
		t.Fatal("expected Rename option in ⋯ menu for free-chat thread")
	}
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("Click Rename: %v", err)
	}
	tt.Frame()

	// Centered Rename Dialog checks.
	renDlg, ok := tt.Find("Rename Conversation Dialog")
	if !ok {
		t.Fatal("expected centered Rename Conversation Dialog")
	}
	if renDlg.X < sbRect.X || renDlg.X+renDlg.W > sbRect.X+sbRect.W+1 {
		t.Fatalf("Rename dialog overflowed sidebar: %+v vs %+v", renDlg, sbRect)
	}
	if !tt.HasText("Rename conversation") || !tt.HasText("Choose a new title for this conversation.") {
		t.Fatalf("missing VidBee rename dialog copy, texts=%v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click Cancel rename: %v", err)
	}
	tt.Frame()

	// Open Delete Confirmation Dialog and verify VidBee copy.
	if err := tt.Click("More actions HDR Grading Chat"); err != nil {
		t.Fatalf("Click More actions for delete: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("Click Delete: %v", err)
	}
	tt.Frame()
	delDlg, ok := tt.Find("Delete Conversation Dialog")
	if !ok {
		t.Fatal("expected centered Delete Conversation Dialog")
	}
	if delDlg.X < sbRect.X || delDlg.X+delDlg.W > sbRect.X+sbRect.W+1 {
		t.Fatalf("Delete dialog overflowed sidebar: %+v vs %+v", delDlg, sbRect)
	}
	if !tt.HasText("Delete conversation?") || !tt.HasText("This conversation and its messages will be permanently deleted.") {
		t.Fatalf("missing VidBee delete dialog copy, texts=%v", tt.Texts())
	}
}
