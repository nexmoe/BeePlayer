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
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func emptyAgentTestHost(t *testing.T) acpcli.Host {
	t.Helper()
	return acpcli.Host{
		GOOS:     "linux",
		Home:     t.TempDir(),
		Getenv:   func(string) string { return "" },
		Environ:  func() []string { return nil },
		LookPath: func(string, string) (string, error) { return "", os.ErrNotExist },
		ExecProbe: func(context.Context, string, []string, []string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
	}
}

func newTestAgentService(t *testing.T, withProvider bool) *agent.Service {
	t.Helper()
	svc, err := agent.NewService(agent.Config{
		DataDir: t.TempDir(),
		Secrets: &harness.MemorySecrets{},
		Host:    emptyAgentTestHost(t),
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
	editorRect, ok := tt.Find("Message Agent")
	if !ok {
		t.Fatal("Message Agent editor not found")
	}
	sendRect, ok := tt.Find("Send")
	if !ok {
		t.Fatal("Send button not found")
	}

	if capRect.H > 56 {
		t.Fatalf("expected compact single-line capsule height <= 56px, got %.1f (%+v)", capRect.H, capRect)
	}
	if editorRect.X < plusRect.X+plusRect.W-0.5 {
		t.Fatalf("collapsed TextArea overlaps left + button: editor=%+v plus=%+v", editorRect, plusRect)
	}
	if editorRect.X+editorRect.W >= modelRect.X {
		t.Fatalf("collapsed TextArea overlaps Agent Model Selector (right actions): editor=%+v (right=%.1f) model=%+v (left=%.1f)",
			editorRect, editorRect.X+editorRect.W, modelRect, modelRect.X)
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

// firstRowInkX scans rendered pixels inside the given row band [row.Y+4, row.Y+row.H-4]
// from menuRect.X+6 rightward and returns the X coordinate of the first visible foreground
// pixel (significantly brighter than the dark #141519/#18181B popover background).
func firstRowInkX(img *image.RGBA, menuRect, rowRect ui.Rect) (float32, bool) {
	yStart := int(rowRect.Y + 4)
	yEnd := int(rowRect.Y + rowRect.H - 4)
	xStart := int(menuRect.X + 4)
	xEnd := int(menuRect.X + menuRect.W - 4)
	if yStart < 0 {
		yStart = 0
	}
	if xStart < 0 {
		xStart = 0
	}
	b := img.Bounds()
	if yEnd > b.Max.Y {
		yEnd = b.Max.Y
	}
	if xEnd > b.Max.X {
		xEnd = b.Max.X
	}
	for x := xStart; x < xEnd; x++ {
		for y := yStart; y < yEnd; y++ {
			px := img.RGBAAt(x, y)
			// Popover background is #141519 (20,21,25) or #18181B (24,24,27);
			// icons & text render well above luma 65.
			if int(px.R) > 65 || int(px.G) > 65 || int(px.B) > 65 {
				return float32(x), true
			}
		}
	}
	return 0, false
}

func TestAgentMenusPopoversActionsAndDismissal(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/popovers.mp4")
	svc := newTestAgentService(t, false)
	ctx := context.Background()

	// Seed two enabled providers so model switching is testable end-to-end.
	if err := svc.SaveProvider(ctx, harness.ProviderConfig{
		ID:       "test-openai",
		Kind:     harness.ProviderBYOK,
		PresetID: "openai",
		Name:     "OpenAI",
		ModelID:  "gpt-5",
		Enabled:  true,
	}, "sk-test-1"); err != nil {
		t.Fatalf("SaveProvider openai: %v", err)
	}
	if err := svc.SaveProvider(ctx, harness.ProviderConfig{
		ID:       "test-anthropic",
		Kind:     harness.ProviderBYOK,
		PresetID: "anthropic",
		Name:     "Anthropic",
		ModelID:  "claude-sonnet-4",
		Enabled:  true,
	}, "sk-test-2"); err != nil {
		t.Fatalf("SaveProvider anthropic: %v", err)
	}

	mediaKey := agent.MediaKeyForURL("/movies/popovers.mp4")
	th, err := svc.CreateThread(ctx, mediaKey, "Popover Test Chat")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	now := time.Now().UTC()
	u1 := harness.Message{ID: "u1", ThreadID: th.ID, Role: "user", Text: "Summarize first part", CreatedAt: now}
	a1 := harness.Message{
		ID: "a1", ThreadID: th.ID, ParentID: "u1", Role: "assistant",
		Text: "First reply body", Parts: []harness.Part{{Type: harness.PartText, Text: "First reply body"}}, CreatedAt: now.Add(time.Second),
	}
	u2 := harness.Message{ID: "u2", ThreadID: th.ID, ParentID: "a1", Role: "user", Text: "Follow up question below", CreatedAt: now.Add(2 * time.Second)}
	_ = svc.Store.PutMessage(ctx, u1)
	_ = svc.Store.PutMessage(ctx, a1)
	_ = svc.Store.PutMessage(ctx, u2)
	_ = svc.Store.SetLeafID(ctx, th.ID, u2.ID)

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	var savedName string
	var savedBytes []byte
	ctrl.agentShell.mu.Lock()
	ctrl.agentShell.saveFileFn = func(suggestedName string, data []byte) (string, error) {
		savedName = suggestedName
		savedBytes = append([]byte(nil), data...)
		return "/tmp/" + suggestedName, nil
	}
	ctrl.agentShell.mu.Unlock()

	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(th.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 1000, 680)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	sbRect, ok := tt.Find("Trailing Sidebar Surface")
	if !ok {
		t.Fatal("Trailing Sidebar Surface not found")
	}
	assertWithinSidebar := func(name string, r ui.Rect) {
		t.Helper()
		if r.W <= 0 || r.H <= 0 {
			t.Fatalf("%s has empty bounds: %+v", name, r)
		}
		if r.X < sbRect.X-1 || r.X+r.W > sbRect.X+sbRect.W+1 {
			t.Fatalf("%s bounds %+v overflow sidebar [%v, %v]", name, r, sbRect.X, sbRect.X+sbRect.W)
		}
	}

	// 1. ▾ Workspace Tabs / Skills Dropdown: click -> navigate -> click outside -> hover-leave timer.
	if err := tt.Click("Skills & tabs"); err != nil {
		t.Fatalf("Click Skills & tabs: %v", err)
	}
	tt.Frame()
	swRect, ok := tt.Find("Agent Skill Switcher Menu")
	if !ok {
		t.Fatal("expected Agent Skill Switcher Menu after clicking ▾")
	}
	assertWithinSidebar("Agent Skill Switcher Menu", swRect)
	// Verify VidBee workspace tabs are listed (Transcript, Overview, skills, open chat, Playlist).
	for _, want := range []string{"Transcript", "Overview", "FAQ", "Popover Test Chat", "Playlist"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q inside workspace tabs dropdown, texts=%v", want, tt.Texts())
		}
	}
	// Click FAQ inside popover -> navigates and closes popover cleanly.
	if err := tt.Click("FAQ"); err != nil {
		t.Fatalf("Click FAQ inside switcher popover: %v", err)
	}
	tt.Frame()
	if ctrl.agentShell.skillMenuOpen.Peek() {
		t.Fatal("expected skillMenuOpen to close after selecting FAQ")
	}
	if got := ctrl.agentShell.activeTabKey.Peek(); got != agentSkillTabKey("generate-faq") {
		t.Fatalf("expected activeTabKey=%q, got %q", agentSkillTabKey("generate-faq"), got)
	}

	// Click ▾ -> click Overview -> navigates cleanly.
	if err := tt.Click("Skills & tabs"); err != nil {
		t.Fatalf("Click Skills & tabs (2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("Click Overview inside switcher popover: %v", err)
	}
	tt.Frame()
	if got := ctrl.agentShell.activeTabKey.Peek(); got != agentOverviewTabKey {
		t.Fatalf("expected activeTabKey=%q, got %q", agentOverviewTabKey, got)
	}

	// Click ▾ -> click outside on Video Stage -> closes popover.
	if err := tt.Click("Skills & tabs"); err != nil {
		t.Fatalf("Click Skills & tabs (3): %v", err)
	}
	tt.Frame()
	tt.ClickAt(ui.Point{X: 40, Y: 40})
	tt.Frame()
	if ctrl.agentShell.skillMenuOpen.Peek() {
		t.Fatal("expected outside click to close Agent Skill Switcher Menu")
	}

	// Hover-leave 160ms timer across trigger + panel:
	if err := tt.Hover("Skills & tabs"); err != nil {
		t.Fatalf("Hover Skills & tabs: %v", err)
	}
	tt.Frame()
	if !ctrl.agentShell.skillMenuOpen.Peek() {
		t.Fatal("expected hovering ▾ trigger to open workspace tabs popover")
	}
	// Move onto panel within 160ms -> cancels close timer and keeps popover open!
	swRect, ok = tt.Find("Agent Skill Switcher Menu")
	if !ok {
		t.Fatal("expected Agent Skill Switcher Menu on hover")
	}
	tt.MoveTo(swRect.Center())
	tt.Advance(220 * time.Millisecond)
	if !ctrl.agentShell.skillMenuOpen.Peek() {
		t.Fatal("expected moving pointer onto panel to cancel 160ms close timer")
	}
	// Leave panel -> closes after 160ms!
	tt.MoveTo(ui.Point{X: 40, Y: 40})
	tt.Advance(220 * time.Millisecond)
	if ctrl.agentShell.skillMenuOpen.Peek() {
		t.Fatal("expected leaving panel to close workspace tabs popover after 160ms")
	}

	// Switch back to our seeded chat thread for composer, reply menu, and history tests.
	ctrl.OpenAgentFreeChat(th.ID)
	tt.Advance(250 * time.Millisecond)

	// 2. AgentModelSelect Popover: click -> Model -> pick model -> updates selectedModelRef & closes.
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector: %v", err)
	}
	tt.Frame()
	popRect, ok := tt.Find("Agent Model Select Popover")
	if !ok {
		t.Fatal("expected Agent Model Select Popover")
	}
	assertWithinSidebar("Agent Model Select Popover", popRect)
	if err := tt.Click("Model"); err != nil {
		t.Fatalf("Click Model row: %v", err)
	}
	tt.Frame()
	// Escape inside models subview returns to root without closing popover!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !ctrl.agentShell.modelMenuOpen.Peek() {
		t.Fatal("expected Escape inside models subview to return to root without closing popover")
	}
	if err := tt.Click("Model"); err != nil {
		t.Fatalf("Click Model row (2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("claude-sonnet-4"); err != nil {
		t.Fatalf("Click claude-sonnet-4 model row: %v", err)
	}
	tt.Frame()
	if ctrl.agentShell.modelMenuOpen.Peek() {
		t.Fatal("expected model popover to close after selecting model")
	}
	if got := ctrl.agentShell.selectedModelRef.Peek(); got != "test-anthropic/claude-sonnet-4" {
		t.Fatalf("expected selectedModelRef=%q, got %q", "test-anthropic/claude-sonnet-4", got)
	}
	// Click outside closes AgentModelSelect popover.
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector (2): %v", err)
	}
	tt.Frame()
	tt.ClickAt(ui.Point{X: 40, Y: 40})
	tt.Frame()
	if ctrl.agentShell.modelMenuOpen.Peek() {
		t.Fatal("expected outside click to close Agent Model Select Popover")
	}

	// 3. @ Mention Menu: opens above capsule, keeps focus in editor, filters & inserts token on click.
	// Also verify collapsed TextArea stays strictly left of the wider "claude-sonnet-4" model selector.
	if edRect, ok := tt.Find("Message Agent"); ok {
		if msRect, ok := tt.Find("Agent Model Selector"); ok {
			if edRect.X+edRect.W >= msRect.X {
				t.Fatalf("collapsed TextArea overlaps wider Agent Model Selector: editor=%+v (right=%.1f) model=%+v (left=%.1f)",
					edRect, edRect.X+edRect.W, msRect, msRect.X)
			}
		}
	}
	if err := tt.Click("Message Agent"); err != nil {
		t.Fatalf("Click Message Agent: %v", err)
	}
	tt.Frame()
	tt.Type("@")
	tt.Frame()
	if !tt.Focused("Message Agent") {
		t.Fatal("expected keyboard focus to remain in Message Agent when @ mention popover opens")
	}
	capRect, ok := tt.Find("Agent Composer Capsule")
	if !ok {
		t.Fatal("Agent Composer Capsule not found")
	}
	mRect, ok := tt.Find("Agent Mention Menu")
	if !ok {
		t.Fatal("Agent Mention Menu not found")
	}
	assertWithinSidebar("Agent Mention Menu", mRect)
	if mRect.Y+mRect.H > capRect.Y+1 {
		t.Fatalf("expected Agent Mention Menu above capsule: mention=%+v capsule=%+v", mRect, capRect)
	}
	// Continue typing while popover is open -> filters seamlessly!
	tt.Type("vid")
	tt.Frame()
	if err := tt.Click("Mention @video"); err != nil {
		t.Fatalf("Click Mention @video: %v", err)
	}
	tt.Frame()
	if ctrl.agentShell.mentionOpen.Peek() {
		t.Fatal("expected @ mention menu to close after clicking option")
	}
	if got := ctrl.agentShell.draft.Peek(); got != "@video " {
		t.Fatalf("expected draft=%q after clicking @video mention, got %q", "@video ", got)
	}

	// 4. Reply ⋯ More Menu: floats via Popover without shifting message flow!
	followUpBefore, ok := tt.Find("Follow up question below")
	if !ok {
		t.Fatalf("expected follow-up message visible, texts=%v", tt.Texts())
	}
	actionsBefore, ok := tt.Find("Agent Reply Actions")
	if !ok {
		t.Fatal("expected Agent Reply Actions visible")
	}
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("Click reply More actions (⋯): %v", err)
	}
	tt.Frame()
	rmRect, ok := tt.Find("Reply More Menu")
	if !ok {
		t.Fatal("expected Reply More Menu popover visible")
	}
	assertWithinSidebar("Reply More Menu", rmRect)
	followUpAfter, _ := tt.Find("Follow up question below")
	actionsAfter, _ := tt.Find("Agent Reply Actions")
	if math.Abs(float64(followUpAfter.Y-followUpBefore.Y)) > 0.5 || math.Abs(float64(actionsAfter.H-actionsBefore.H)) > 0.5 {
		t.Fatalf("Reply More Menu shifted message flow! followUpY %.1f->%.1f actionsH %.1f->%.1f",
			followUpBefore.Y, followUpAfter.Y, actionsBefore.H, actionsAfter.H)
	}
	if err := tt.Click("Export Markdown"); err != nil {
		t.Fatalf("Click Export Markdown in Reply More Menu: %v", err)
	}
	tt.Frame()
	if ctrl.agentShell.replyMoreMsgID.Peek() != "" {
		t.Fatal("expected replyMoreMsgID to clear after clicking Export Markdown")
	}
	if savedName == "" || !strings.Contains(string(savedBytes), "First reply body") {
		t.Fatalf("expected Export Markdown to save reply markdown, name=%q len=%d", savedName, len(savedBytes))
	}

	// 5a. Share Card Dialog: clicking inside does NOT close dialog; clicking scrim DOES close it.
	if err := tt.Click("Share card"); err != nil {
		t.Fatalf("Click Share card: %v", err)
	}
	tt.Frame()
	scDlg, ok := tt.Find("Agent Share Card Dialog")
	if !ok {
		t.Fatal("expected Agent Share Card Dialog")
	}
	// Click inside dialog card -> must stay open!
	tt.ClickAt(ui.Point{X: scDlg.X + 20, Y: scDlg.Y + 20})
	tt.Frame()
	if !ctrl.agentShell.shareDialogOpen.Peek() {
		t.Fatal("clicking inside Agent Share Card Dialog closed it prematurely (bubbling bug!)")
	}
	// Click outside dialog card on top scrim band (clear of the 8px left resize handle) -> closes cleanly!
	tt.ClickAt(ui.Point{X: scDlg.X + scDlg.W/2, Y: sbRect.Y + sidebarTabBarHeight + 6})
	tt.Frame()
	if ctrl.agentShell.shareDialogOpen.Peek() {
		t.Fatal("expected clicking scrim outside Share Card Dialog to close it")
	}

	// 5b. History Sheet -> row ⋯ popover -> Rename dialog (click inside input does NOT close!) -> Save -> Delete dialog!
	if err := tt.Click("History"); err != nil {
		t.Fatalf("Click History: %v", err)
	}
	tt.Frame()
	if err := tt.Click("More actions Popover Test Chat"); err != nil {
		t.Fatalf("Click More actions on history row: %v", err)
	}
	tt.Frame()
	hMenuRect, ok := tt.Find("History Row Menu")
	if !ok {
		t.Fatal("expected History Row Menu popover")
	}
	assertWithinSidebar("History Row Menu", hMenuRect)
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("Click Rename: %v", err)
	}
	tt.Frame()
	// Click outside Rename dialog on its scrim backdrop -> closes cleanly!
	if renDlg, ok := tt.Find("Rename Conversation Dialog"); ok {
		tt.ClickAt(ui.Point{X: renDlg.X + renDlg.W/2, Y: sbRect.Y + 20})
		tt.Frame()
		if _, stillOpen := tt.Find("Rename Conversation Dialog"); stillOpen {
			t.Fatal("expected clicking scrim outside Rename Conversation Dialog to close it")
		}
	}
	// Re-open Rename dialog to verify clicking INSIDE input does NOT close prematurely.
	if err := tt.Click("More actions Popover Test Chat"); err != nil {
		t.Fatalf("Click More actions on history row (2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("Click Rename (2): %v", err)
	}
	tt.Frame()
	// CRITICAL: Click directly inside the Rename input (pointer press inside dialog must NOT bubble to scrim!).
	if err := tt.Click("Rename thread input"); err != nil {
		t.Fatalf("Click Rename thread input: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Rename Conversation Dialog"); !ok {
		t.Fatal("clicking inside Rename thread input closed Rename Conversation Dialog prematurely (scrim bubbling bug!)")
	}
	tt.Key(ui.Super, ui.KeyA)
	tt.Type("Renamed Via Click")
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click Save rename: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	renamed, err := svc.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after rename: %v", err)
	}
	if renamed.Title != "Renamed Via Click" {
		t.Fatalf("expected renamed title %q, got %q", "Renamed Via Click", renamed.Title)
	}

	// Open Delete dialog -> click inside dialog body (must NOT close!) -> click Delete button -> deletes thread!
	if err := tt.Click("More actions Renamed Via Click"); err != nil {
		t.Fatalf("Click More actions after rename: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("Click Delete in history row menu: %v", err)
	}
	tt.Frame()
	delDlg, ok := tt.Find("Delete Conversation Dialog")
	if !ok {
		t.Fatal("expected Delete Conversation Dialog")
	}
	// Click inside dialog card body -> must stay open!
	tt.ClickAt(ui.Point{X: delDlg.X + 20, Y: delDlg.Y + 20})
	tt.Frame()
	if _, ok := tt.Find("Delete Conversation Dialog"); !ok {
		t.Fatal("clicking inside Delete Conversation Dialog closed it prematurely (scrim bubbling bug!)")
	}
	if err := tt.Click("Confirm"); err != nil {
		t.Fatalf("Click Confirm delete: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if _, err := svc.GetThread(ctx, th.ID); err == nil {
		t.Fatal("expected thread to be deleted after clicking Delete inside dialog")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentMenuRowLeftAlignment(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/align.mp4")
	svc := newTestAgentService(t, false)
	ctx := context.Background()

	if err := svc.SaveProvider(ctx, harness.ProviderConfig{
		ID:       "test-openai",
		Kind:     harness.ProviderBYOK,
		PresetID: "openai",
		Name:     "OpenAI",
		ModelID:  "gpt-5",
		Enabled:  true,
	}, "sk-test"); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	mediaKey := agent.MediaKeyForURL("/movies/align.mp4")
	th, err := svc.CreateThread(ctx, mediaKey, "Alignment Check")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	now := time.Now().UTC()
	u1 := harness.Message{ID: "u1", ThreadID: th.ID, Role: "user", Text: "Hi", CreatedAt: now}
	a1 := harness.Message{
		ID: "a1", ThreadID: th.ID, ParentID: "u1", Role: "assistant",
		Text: "Aligned reply", Parts: []harness.Part{{Type: harness.PartText, Text: "Aligned reply"}}, CreatedAt: now.Add(time.Second),
	}
	_ = svc.Store.PutMessage(ctx, u1)
	_ = svc.Store.PutMessage(ctx, a1)
	_ = svc.Store.SetLeafID(ctx, th.ID, a1.ID)

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(th.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 1000, 680)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	assertRowLeftAligned := func(menuName, rowLabel string) {
		t.Helper()
		menuRect, ok := tt.Find(menuName)
		if !ok {
			t.Fatalf("menu %q not found", menuName)
		}
		rowRect, ok := tt.Find(rowLabel)
		if !ok {
			t.Fatalf("row %q not found inside %q", rowLabel, menuName)
		}
		inkX, found := firstRowInkX(tt.Image(), menuRect, rowRect)
		if !found {
			t.Fatalf("no rendered icon/text ink found for row %q in %q (menu=%+v row=%+v)", rowLabel, menuName, menuRect, rowRect)
		}
		offset := inkX - menuRect.X
		if offset > 24 {
			t.Fatalf("row %q in %q is NOT left-aligned! firstInkX=%.1f menuX=%.1f offset=%.1fpx (>24px)",
				rowLabel, menuName, inkX, menuRect.X, offset)
		}
	}

	// 1. AgentModelSelect root + models subview ("Model", "gpt-5", "Manage AI Settings…").
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector: %v", err)
	}
	tt.Frame()
	assertRowLeftAligned("Agent Model Select Popover", "Model")
	assertRowLeftAligned("Agent Model Select Popover", "Reasoning effort")
	if err := tt.Click("Model"); err != nil {
		t.Fatalf("Click Model: %v", err)
	}
	tt.Frame()
	assertRowLeftAligned("Agent Model Select Popover", "gpt-5")
	assertRowLeftAligned("Agent Model Select Popover", "Manage AI Settings…")
	tt.ClickAt(ui.Point{X: 40, Y: 40})
	tt.Frame()

	// 2. AgentSkillSwitcherMenu ("Transcript", "Overview", and skill row "FAQ").
	if err := tt.Click("Skills & tabs"); err != nil {
		t.Fatalf("Click Skills & tabs: %v", err)
	}
	tt.Frame()
	assertRowLeftAligned("Agent Skill Switcher Menu", "Transcript")
	assertRowLeftAligned("Agent Skill Switcher Menu", "Overview")
	// Skill rows reserve the 16px aligned icon slot + 8px gap -> text starts near x=38px (never centered ~110px).
	if menuRect, ok := tt.Find("Agent Skill Switcher Menu"); ok {
		if faqRow, ok := tt.Find("FAQ"); ok {
			inkX, found := firstRowInkX(tt.Image(), menuRect, faqRow)
			if !found {
				t.Fatalf("no rendered text ink found for FAQ row in Agent Skill Switcher Menu")
			}
			if off := inkX - menuRect.X; off > 44 {
				t.Fatalf("FAQ row in Agent Skill Switcher Menu appears centered: offset=%.1fpx (>44px)", off)
			}
		}
	}
	tt.ClickAt(ui.Point{X: 40, Y: 40})
	tt.Frame()

	// 3. ReplyMoreMenu ("Rerun", "Export Markdown", "Export Print HTML / PDF").
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("Click More actions: %v", err)
	}
	tt.Frame()
	assertRowLeftAligned("Reply More Menu", "Rerun")
	assertRowLeftAligned("Reply More Menu", "Export Markdown")
	assertRowLeftAligned("Reply More Menu", "Export Print HTML / PDF")
	tt.ClickAt(ui.Point{X: 40, Y: 40})
	tt.Frame()

	// 4. AgentMentionMenu ("Mention @video").
	if err := tt.Click("Message Agent"); err != nil {
		t.Fatalf("Click Message Agent: %v", err)
	}
	tt.Type("@")
	tt.Frame()
	assertRowLeftAligned("Agent Mention Menu", "Mention @video")
}

func waitAgentUI(t *testing.T, tt *ui.Tester, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		tt.Frame()
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAgentAlmaUserBubbleHoverToolbarAndEditInComposer(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/alma-bubble.mp4")
	svc := newTestAgentService(t, true)
	ctx := context.Background()
	mediaKey := agent.MediaKeyForURL("/movies/alma-bubble.mp4")

	th, err := svc.CreateThread(ctx, mediaKey, "Alma Bubble UX")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	sentAt := time.Date(2026, 12, 26, 15, 4, 0, 0, time.Local)
	u1 := harness.Message{ID: "u1", ThreadID: th.ID, Role: "user", Text: "Original question to edit in composer", CreatedAt: sentAt}
	a1 := harness.Message{
		ID: "a1", ThreadID: th.ID, ParentID: "u1", Role: "assistant",
		Text: "First reply", Parts: []harness.Part{{Type: harness.PartText, Text: "First reply"}}, CreatedAt: sentAt.Add(time.Second),
	}
	for _, m := range []harness.Message{u1, a1} {
		if err := svc.Store.PutMessage(ctx, m); err != nil {
			t.Fatalf("PutMessage %s: %v", m.ID, err)
		}
	}
	if err := svc.Store.SetLeafID(ctx, th.ID, a1.ID); err != nil {
		t.Fatalf("SetLeafID: %v", err)
	}

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(th.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 720)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	// 1. Verify Alma user bubble geometry: right-aligned, <=80% width, asymmetric Radius(24,4,24,24), #232327 fill.
	bubbleRect, ok := tt.Find("Agent User Bubble")
	if !ok {
		t.Fatalf("expected Agent User Bubble, texts=%v", tt.Texts())
	}
	sbRect, ok := tt.Find("Trailing Sidebar Surface")
	if !ok {
		t.Fatal("expected Trailing Sidebar Surface")
	}
	if bubbleRect.W > sbRect.W*0.81 {
		t.Fatalf("expected user bubble width <= 80%% of sidebar, got bubble=%.1f sidebar=%.1f", bubbleRect.W, sbRect.W)
	}

	// Verify the user toolbar's Edit control is a compact 22.75x22.75 icon-only button
	// (no always-visible text button) and hidden at Opacity(0) before hover.
	editBtnRect, ok := tt.Find("Edit")
	if !ok {
		t.Fatal("expected icon-only Edit button inside Agent User Toolbar")
	}
	if editBtnRect.W > 24 || editBtnRect.H > 24 {
		t.Fatalf("expected compact 22.75x22.75 icon-only Edit button, got %+v", editBtnRect)
	}
	// Before hover, toolbar opacity is 0 -> no bright ink inside the Edit button rect.
	if _, foundInk := firstRowInkX(tt.Image(), editBtnRect, editBtnRect); foundInk {
		t.Fatalf("expected user toolbar hidden (Opacity 0) before hover, but found visible ink in %+v", editBtnRect)
	}

	// Verify Alma dark bubble background (#232327) and asymmetric top corners:
	// top-left corner (Radius 24) shows panel bg (#0A0A0B), top-right corner (Radius 4) shows #232327!
	img := tt.Image()
	pixelNear := func(x, y float32, wantR, wantG, wantB uint8) bool {
		px := img.RGBAAt(int(math.Round(float64(x))), int(math.Round(float64(y))))
		dr := int(px.R) - int(wantR)
		dg := int(px.G) - int(wantG)
		db := int(px.B) - int(wantB)
		return dr*dr+dg*dg+db*db <= 12*12
	}
	if pixelNear(bubbleRect.X+3, bubbleRect.Y+3, 0x23, 0x23, 0x27) {
		t.Fatalf("expected top-left corner of user bubble to have large 24px Alma radius (not filled at +3,+3)")
	}
	if !pixelNear(bubbleRect.X+bubbleRect.W-4, bubbleRect.Y+4, 0x23, 0x23, 0x27) {
		px := img.RGBAAt(int(bubbleRect.X+bubbleRect.W-4), int(bubbleRect.Y+4))
		t.Fatalf("expected top-right corner of user bubble to have tight 4px radius with #232327 fill, got rgba(%d,%d,%d,%d)", px.R, px.G, px.B, px.A)
	}

	// 2. Hover user bubble -> reveals hover icon-only toolbar with time, Copy, Regenerate, Edit.
	tt.MoveTo(bubbleRect.Center())
	tt.Advance(200 * time.Millisecond)

	if _, ok := tt.Find("Agent User Toolbar"); !ok {
		t.Fatal("expected Agent User Toolbar")
	}
	if !tt.HasText("15:04") {
		t.Fatalf("expected clock send time 15:04 in user toolbar, texts=%v", tt.Texts())
	}
	for _, btnLabel := range []string{"Copy message", "Regenerate", "Edit"} {
		if _, ok := tt.Find(btnLabel); !ok {
			t.Fatalf("expected icon button %q in Agent User Toolbar", btnLabel)
		}
	}

	// 3. Click Edit on user bubble -> populates composer draft, focuses composer, shows Alma Edit Banner above capsule!
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click Edit: %v", err)
	}
	tt.Frame()
	if got := ctrl.agentShell.editingMsgID.Peek(); got != "u1" {
		t.Fatalf("expected editingMsgID=u1, got %q", got)
	}
	if got := ctrl.agentShell.draft.Peek(); got != u1.Text {
		t.Fatalf("expected composer draft populated with %q, got %q", u1.Text, got)
	}
	if !tt.Focused("Message Agent") {
		t.Fatal("expected composer Message Agent to receive focus when Edit is clicked")
	}
	bannerRect, ok := tt.Find("Agent Edit Banner")
	if !ok {
		t.Fatal("expected Alma Agent Edit Banner visible above composer")
	}
	capRect, ok := tt.Find("Agent Composer Capsule")
	if !ok {
		t.Fatal("expected Agent Composer Capsule")
	}
	if bannerRect.Y+bannerRect.H > capRect.Y+1 {
		t.Fatalf("expected Agent Edit Banner above Agent Composer Capsule: banner=%+v capsule=%+v", bannerRect, capRect)
	}

	// 4. Click Cancel (×) on Edit Banner -> exits edit mode cleanly and clears draft.
	if err := tt.Click("Cancel edit"); err != nil {
		t.Fatalf("Click Cancel edit: %v", err)
	}
	tt.Frame()
	if ctrl.agentShell.editingMsgID.Peek() != "" || ctrl.agentShell.draft.Peek() != "" {
		t.Fatalf("expected Cancel edit to clear editingMsgID and draft, got id=%q draft=%q",
			ctrl.agentShell.editingMsgID.Peek(), ctrl.agentShell.draft.Peek())
	}
	if _, ok := tt.Find("Agent Edit Banner"); ok {
		t.Fatal("expected Agent Edit Banner hidden after Cancel edit")
	}

	// 5. Re-enter Edit mode and press Escape in composer -> cancels edit mode cleanly.
	tt.MoveTo(bubbleRect.Center())
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click Edit (2): %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ctrl.agentShell.editingMsgID.Peek() != "" || ctrl.agentShell.draft.Peek() != "" {
		t.Fatalf("expected Escape in composer to cancel edit mode, got id=%q draft=%q",
			ctrl.agentShell.editingMsgID.Peek(), ctrl.agentShell.draft.Peek())
	}

	// 6. Re-enter Edit mode, modify draft, and Send -> forks a new sibling root branch (2 user versions)!
	tt.MoveTo(bubbleRect.Center())
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click Edit (3): %v", err)
	}
	tt.Frame()
	ctrl.agentShell.draft.Set("Edited root question forked branch")
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("Click Send in edit mode: %v", err)
	}
	tt.Frame()

	if ctrl.agentShell.editingMsgID.Peek() != "" {
		t.Fatalf("expected edit mode cleared after Send, got %q", ctrl.agentShell.editingMsgID.Peek())
	}
	if _, ok := tt.Find("Agent Edit Banner"); ok {
		t.Fatal("expected Agent Edit Banner hidden after Send")
	}
	updated, err := svc.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after edited send: %v", err)
	}
	var forkedUser *harness.Message
	for i := range updated.Messages {
		if updated.Messages[i].Role == "user" && updated.Messages[i].Text == "Edited root question forked branch" {
			forkedUser = &updated.Messages[i]
			break
		}
	}
	if forkedUser == nil {
		t.Fatalf("expected forked user message in thread, messages=%+v", updated.Messages)
	}
	if forkedUser.ParentID != "" {
		t.Fatalf("expected forked root user message ParentID=\"\", got %q", forkedUser.ParentID)
	}
	siblings, _ := harness.SiblingVersions(&updated, forkedUser.ID)
	if len(siblings) != 2 {
		t.Fatalf("expected 2 sibling user versions (u1 + edited fork), got %d", len(siblings))
	}
	svc.Abort(th.ID)

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentAutoDiscoveryInstantCLIModelPicker(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	codexBin := filepath.Join(binDir, "codex")
	claudeBin := filepath.Join(binDir, "claude")
	geminiBin := filepath.Join(binDir, "gemini")
	for _, bin := range []string{codexBin, claudeBin, geminiBin} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	catalogJSON := `{"models":[
		{"slug":"gpt-5.4","display_name":"GPT-5.4","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"}]},
		{"slug":"gpt-5.4-mini","display_name":"GPT-5.4 Mini","default_reasoning_level":"low","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"}]}
	]}`
	if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), []byte(catalogJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	host := acpcli.Host{
		GOOS: "linux",
		Home: home,
		Getenv: func(k string) string {
			switch k {
			case "CODEX_HOME":
				return codexHome
			case "PATH":
				return binDir
			default:
				return ""
			}
		},
		Environ: func() []string { return []string{"CODEX_HOME=" + codexHome} },
		LookPath: func(name, _ string) (string, error) {
			switch name {
			case "codex":
				return codexBin, nil
			case "claude":
				return claudeBin, nil
			case "gemini":
				return geminiBin, nil
			default:
				return "", os.ErrNotExist
			}
		},
		ExecProbe: func(_ context.Context, command string, args, _ []string) ([]byte, error) {
			if len(args) > 0 && args[0] == "--version" {
				return []byte("1.2.3"), nil
			}
			if command == codexBin && len(args) > 0 && args[0] == "login" {
				return []byte("Logged in using ChatGPT"), nil
			}
			if command == claudeBin && len(args) > 0 && args[0] == "auth" {
				return []byte(`{"loggedIn":true}`), nil
			}
			return nil, os.ErrNotExist
		},
	}

	svc, err := agent.NewService(agent.Config{
		DataDir: t.TempDir(),
		Secrets: &harness.MemorySecrets{},
		Host:    host,
		Locale:  func() string { return "en" },
	})
	if err != nil {
		t.Fatalf("agent.NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/autodiscover.mp4")
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 680)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	// Wait for automatic SyncLocalCLIs + providers.updated to auto-select Codex model with ZERO trip to Settings!
	waitAgentUI(t, tt, 2*time.Second, func() bool {
		return ctrl.agentShell.selectedModelRef.Peek() != "" && !ctrl.agentShell.scanningCLIs.Peek()
	})
	if got := ctrl.agentShell.selectedModelRef.Peek(); got != "cli-codex/gpt-5.4" {
		t.Fatalf("expected auto-selected default model cli-codex/gpt-5.4, got %q", got)
	}
	if got := ctrl.agentShell.selectedThinking.Peek(); got != "" {
		t.Fatalf("expected smooth default thinking level \"\" (not forcing xhigh), got %q", got)
	}

	// Open chat Model Selector -> Model subview -> all 3 CLIs and Codex catalog models are immediately available!
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Model"); err != nil {
		t.Fatalf("Click Model row: %v", err)
	}
	tt.Frame()

	for _, want := range []string{"GPT-5.4", "GPT-5.4 Mini", "Claude Code", "Gemini CLI"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("expected auto-discovered CLI/model %q directly in chat picker, texts=%v", want, tt.Texts())
		}
	}

	// Select GPT-5.4 Mini -> updates selectedModelRef and reasoning effort options cleanly!
	if err := tt.Click("GPT-5.4 Mini"); err != nil {
		t.Fatalf("Click GPT-5.4 Mini: %v", err)
	}
	tt.Frame()
	if got := ctrl.agentShell.selectedModelRef.Peek(); got != "cli-codex/gpt-5.4-mini" {
		t.Fatalf("expected selectedModelRef=cli-codex/gpt-5.4-mini, got %q", got)
	}
	if got := ctrl.agentShell.selectedThinking.Peek(); got != "" {
		t.Fatalf("expected selectedThinking=\"\" on model switch, got %q", got)
	}

	// Verify Reasoning effort respects gpt-5.4-mini's ThinkingEffort (Low & Medium, NOT XHigh).
	if err := tt.Click("Agent Model Selector"); err != nil {
		t.Fatalf("Click Agent Model Selector (2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Reasoning effort"); err != nil {
		t.Fatalf("Click Reasoning effort: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Reasoning Low"); !ok {
		t.Fatalf("expected Reasoning Low for gpt-5.4-mini, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Reasoning Medium"); !ok {
		t.Fatalf("expected Reasoning Medium for gpt-5.4-mini, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Reasoning XHigh"); ok {
		t.Fatalf("did not expect Reasoning XHigh for gpt-5.4-mini")
	}

	// Switch directly to Claude Code in chat picker -> updates selectedModelRef cleanly!
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("Click Back: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Model"); err != nil {
		t.Fatalf("Click Model (2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Claude Code"); err != nil {
		t.Fatalf("Click Claude Code: %v", err)
	}
	tt.Frame()
	if got := ctrl.agentShell.selectedModelRef.Peek(); got != "cli-claude/default" {
		t.Fatalf("expected selectedModelRef=cli-claude/default, got %q", got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentAutoScrollOnSendStreamAndScrollUp(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/autoscroll.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)

	ctx := context.Background()
	mediaKey := agent.MediaKeyForURL("/movies/autoscroll.mp4")
	th, err := svc.CreateThread(ctx, mediaKey, "Scroll Test Chat")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Populate a tall historical conversation so MaxY > 400.
	parentID := ""
	for i := 1; i <= 8; i++ {
		uID := "hist-u-" + string(rune('0'+i))
		aID := "hist-a-" + string(rune('0'+i))
		uMsg := harness.Message{
			ID:        uID,
			ThreadID:  th.ID,
			ParentID:  parentID,
			Role:      "user",
			Text:      "Historical user question number " + string(rune('0'+i)) + " asking about detailed color grading and HDR luminance curves in this section.",
			CreatedAt: time.Now().Add(-10 * time.Minute),
		}
		aMsg := harness.Message{
			ID:        aID,
			ThreadID:  th.ID,
			ParentID:  uID,
			Role:      "assistant",
			Text:      "Historical assistant answer " + string(rune('0'+i)) + ":\n\n" + strings.Repeat("Detailed technical analysis of PQ transfer curve and tone mapping roll-off. ", 4),
			Parts:     []harness.Part{{Type: harness.PartText, Text: "Historical assistant answer " + string(rune('0'+i)) + ":\n\n" + strings.Repeat("Detailed technical analysis of PQ transfer curve and tone mapping roll-off. ", 4)}},
			CreatedAt: time.Now().Add(-9 * time.Minute),
		}
		if err := svc.Store.PutMessage(ctx, uMsg); err != nil {
			t.Fatalf("UpsertMessage u%d: %v", i, err)
		}
		if err := svc.Store.PutMessage(ctx, aMsg); err != nil {
			t.Fatalf("UpsertMessage a%d: %v", i, err)
		}
		parentID = aID
	}
	if err := svc.Store.SetLeafID(ctx, th.ID, parentID); err != nil {
		t.Fatalf("SetLeafID: %v", err)
	}

	ctrl.OpenAgentFreeChat(th.ID)
	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 560)
	t.Cleanup(tt.Close)
	tt.Advance(400 * time.Millisecond)

	ss := ctrl.agentShell.scrollState
	if ss.MaxY() <= 400 {
		t.Fatalf("expected tall conversation with MaxY > 400, got %.1f", ss.MaxY())
	}
	// Initial thread load should be at the bottom.
	if math.Abs(float64(ss.Y()-ss.MaxY())) > 2 {
		t.Fatalf("expected initial thread load near bottom: Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}

	// Scroll up to top (Y == 0, stickToBottom == false) using negative DY wheel events.
	scrollRect, ok := tt.Find("Agent Messages Scroll")
	if !ok {
		t.Fatal("expected Agent Messages Scroll")
	}
	midPt := ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}
	for range 16 {
		tt.SendScroll(midPt, ui.ScrollEvent{DY: -200, Precise: true})
		tt.Frame()
	}
	tt.Advance(250 * time.Millisecond)

	if ctrl.agentShell.stickToBottom.Peek() {
		t.Fatalf("expected stickToBottom == false after scrolling up, Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}
	if ss.Y() > 2 {
		t.Fatalf("expected scrolled to top Y==0, got Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}
	if _, ok := tt.Find("Jump to bottom"); !ok {
		t.Fatal("expected floating Jump to bottom button visible when scrolled up")
	}

	// Send a new message (requestScrollToBottom(true) + live patch with user + streaming assistant).
	prevMaxY := ss.MaxY()
	ctrl.agentShell.requestScrollToBottom(true)
	newUser := harness.Message{
		ID:        "live-user-1",
		ThreadID:  th.ID,
		ParentID:  parentID,
		Role:      "user",
		Text:      "New message sent while scrolled up!",
		CreatedAt: time.Now(),
	}
	newAsst := harness.Message{
		ID:        "live-asst-1",
		ThreadID:  th.ID,
		ParentID:  newUser.ID,
		Role:      "assistant",
		Text:      "Starting reply...",
		Parts:     []harness.Part{{Type: harness.PartText, Text: "Starting reply..."}},
		CreatedAt: time.Now(),
	}
	leaf := newAsst.ID
	run := &harness.Run{ID: "run-scroll-1", ThreadID: th.ID, MessageID: newAsst.ID, Status: harness.RunRunning}
	ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
		ThreadID: th.ID,
		Seq:      100,
		LeafID:   &leaf,
		Messages: []harness.Message{newUser, newAsst},
		Run:      run,
	})
	tt.Advance(700 * time.Millisecond)

	if !ctrl.agentShell.stickToBottom.Peek() {
		t.Fatal("expected stickToBottom reset to true on new message send")
	}
	if ss.MaxY() <= prevMaxY {
		t.Fatalf("expected MaxY to grow after new message: prev=%.1f cur=%.1f", prevMaxY, ss.MaxY())
	}
	if math.Abs(float64(ss.Y()-ss.MaxY())) > 2 {
		t.Fatalf("expected scrollState.Y() to reach MaxY after send: Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}

	// Stream additional growing prose chunks -> scrollState.Y() must keep tracking MaxY!
	grownText := "Starting reply...\n\n"
	for step := 1; step <= 4; step++ {
		grownText += strings.Repeat("Streaming paragraph growing taller to verify live bottom tracking without lag. ", 3) + "\n\n"
		newAsst.Text = grownText
		newAsst.Parts = []harness.Part{{Type: harness.PartText, Text: grownText}}
		ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
			ThreadID: th.ID,
			Seq:      int64(100 + step),
			LeafID:   &leaf,
			Messages: []harness.Message{newAsst},
			Run:      run,
		})
		tt.Advance(350 * time.Millisecond)
	}
	if math.Abs(float64(ss.Y()-ss.MaxY())) > 2 {
		t.Fatalf("expected scrollState.Y() to keep tracking growing stream: Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}

	// Simulate user scrolling up while streaming -> stickToBottom flips false,
	// floating button appears AND shows Alma's 16px thinking orb while streaming!
	tt.SendScroll(midPt, ui.ScrollEvent{DY: -160, Precise: true})
	tt.Advance(250 * time.Millisecond)
	if ctrl.agentShell.stickToBottom.Peek() {
		t.Fatalf("expected stickToBottom == false after scrolling up during stream, Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}
	if _, ok := tt.Find("Jump to bottom"); !ok {
		t.Fatal("expected Jump to bottom button visible after scrolling up during stream")
	}
	if _, ok := tt.Find("Alma orb thinking"); !ok {
		t.Fatal("expected 16px Alma thinking orb inside Jump to bottom button while streaming")
	}

	// Clicking Jump to bottom re-sticks and smoothly glides back to MaxY.
	if err := tt.Click("Jump to bottom"); err != nil {
		t.Fatalf("Click Jump to bottom: %v", err)
	}
	tt.Advance(700 * time.Millisecond)
	if !ctrl.agentShell.stickToBottom.Peek() {
		t.Fatal("expected stickToBottom == true after clicking Jump to bottom")
	}
	if math.Abs(float64(ss.Y()-ss.MaxY())) > 2 {
		t.Fatalf("expected Y to reach MaxY after Jump to bottom: Y=%.1f MaxY=%.1f", ss.Y(), ss.MaxY())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentUserBubbleFloatInAndSheen(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/floatin.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)

	ctx := context.Background()
	mediaKey := agent.MediaKeyForURL("/movies/floatin.mp4")
	th, err := svc.CreateThread(ctx, mediaKey, "Float-In Test")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Seed a historical user message in SQLite -> must NOT replay float-in or sheen!
	histMsg := harness.Message{
		ID:        "hist-u-entry",
		ThreadID:  th.ID,
		Role:      "user",
		Text:      "Historical user message",
		CreatedAt: time.Now(),
	}
	if err := svc.Store.PutMessage(ctx, histMsg); err != nil {
		t.Fatalf("UpsertMessage: %v", err)
	}
	if err := svc.Store.SetLeafID(ctx, th.ID, histMsg.ID); err != nil {
		t.Fatalf("SetLeafID: %v", err)
	}

	ctrl.OpenAgentFreeChat(th.ID)
	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 600)
	t.Cleanup(tt.Close)
	// Let the 120ms thread fade settle; verify historical message has NO sheen overlay.
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("Agent User Sheen"); ok {
		t.Fatal("historical user message loaded from SQLite must NOT replay sheen/float-in")
	}
	histRect1, ok := tt.Find("Agent User Bubble")
	if !ok {
		t.Fatal("expected historical Agent User Bubble")
	}
	tt.Advance(400 * time.Millisecond)
	histRect2, _ := tt.Find("Agent User Bubble")
	if math.Abs(float64(histRect1.Y-histRect2.Y)) > 0.5 {
		t.Fatalf("historical bubble moved unexpectedly: %.2f -> %.2f", histRect1.Y, histRect2.Y)
	}

	// Now deliver a freshly sent live user message -> must play mpFloatIn (450ms) + mpSheen (900ms after 100ms).
	liveMsg := harness.Message{
		ID:        "live-u-entry",
		ThreadID:  th.ID,
		ParentID:  histMsg.ID,
		Role:      "user",
		Text:      "Freshly sent animated user bubble!",
		CreatedAt: time.Now(),
	}
	leaf := liveMsg.ID
	ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
		ThreadID: th.ID,
		Seq:      2,
		LeafID:   &leaf,
		Messages: []harness.Message{liveMsg},
	})
	tt.Frame()

	sheenRectEarly, ok := tt.Find("Agent User Sheen")
	if !ok {
		t.Fatal("expected Agent User Sheen mounted on newly sent user bubble")
	}
	// At t = 50ms into the 450ms float-in, bubble has positive Y offset relative to its settled resting position.
	tt.Advance(50 * time.Millisecond)
	sheenRect50, _ := tt.Find("Agent User Sheen")
	img50 := tt.Image()

	// At t = 250ms, sheen is sweeping across the bubble (150ms into the 900ms sheen).
	tt.Advance(200 * time.Millisecond)
	img250 := tt.Image()

	// Advance past 450ms float-in + 100ms delay + 900ms sheen (total 1300ms) -> settled completely.
	tt.Advance(1100 * time.Millisecond)
	sheenRectSettled, _ := tt.Find("Agent User Sheen")
	imgSettled := tt.Image()

	if sheenRectEarly.Y <= sheenRectSettled.Y+1 && sheenRect50.Y <= sheenRectSettled.Y+1 {
		t.Fatalf("expected live user bubble float-in Y offset > settled Y: early=%.2f t50=%.2f settled=%.2f",
			sheenRectEarly.Y, sheenRect50.Y, sheenRectSettled.Y)
	}
	if diff := countDifferingPixelsInRect(img50, imgSettled, sheenRectSettled); diff == 0 {
		t.Fatalf("expected user bubble pixels to animate between t=50ms and settled in %+v", sheenRectSettled)
	}
	if diff := countDifferingPixelsInRect(img250, imgSettled, sheenRectSettled); diff == 0 {
		t.Fatalf("expected diagonal sheen pixels to sweep across user bubble between t=250ms and settled in %+v", sheenRectSettled)
	}
	if tt.FrameRequested() {
		t.Fatal("expected zero frame requests after float-in and sheen animations complete")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentComposerCaretVisibleInLightTheme(t *testing.T) {
	cfg := openTestConfig(t)
	core := newAgentTestCore("/movies/caret.mp4")
	svc := newTestAgentService(t, true)
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	// Explicitly run under LightTheme (where style.Palette.Text is near-black)
	// to verify our dark Cinema Sidebar composer renders a crisp white caret.
	tt := ui.NewTester(func() {
		ui.Themed(ui.LightTheme()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			renderSidebarHostView(ctrl)()
		})
	}, 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	taRect, ok := tt.Find("Message Agent")
	if !ok {
		t.Fatalf("expected Message Agent composer TextArea, texts=%v", tt.Texts())
	}

	countBrightCaretPixels := func(img *image.RGBA, r ui.Rect) int {
		b := img.Bounds()
		x0 := max(b.Min.X, int(r.X)+4)
		x1 := min(b.Max.X, int(r.X)+18)
		y0 := max(b.Min.Y, int(r.Y)+2)
		y1 := min(b.Max.Y, int(r.Y+r.H)-2)
		bright := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				lum := 0.2126*float64(px.R) + 0.7152*float64(px.G) + 0.0722*float64(px.B)
				if lum > 200 {
					bright++
				}
			}
		}
		return bright
	}

	beforeImg := tt.Image()
	beforeBright := countBrightCaretPixels(beforeImg, taRect)

	if err := tt.Focus("Message Agent"); err != nil {
		t.Fatalf("Focus Message Agent: %v", err)
	}
	tt.Frame()

	afterImg := tt.Image()
	afterBright := countBrightCaretPixels(afterImg, taRect)
	if afterBright <= beforeBright || afterBright < 10 {
		t.Fatalf("expected visible bright (>200 lum) caret pixels in focused composer under LightTheme: before=%d after=%d rect=%+v",
			beforeBright, afterBright, taRect)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentNoSubtitlesGuardAndFeedback(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/nosub.mp4"
		sn.Title = "No Sub Demo"
		sn.Duration = 600
		sn.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
	})

	svc := newTestAgentService(t, true)
	var loadSubCalled bool
	ctrl := New(core, cfg, nil, beeui.AppActions{
		LoadExternalSubDialog: func(c *player.Core) {
			loadSubCalled = c == core
		},
	})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentOverview()

	tt := ui.NewTester(renderSidebarHostView(ctrl), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	// 1. Clicking "Generate Overview" without subtitles must block and inform the user.
	if err := tt.Click("Generate Overview"); err != nil {
		t.Fatalf("click Generate Overview: %v", err)
	}
	tt.Frame()

	if !strings.Contains(ctrl.agentShell.composerError.Peek(), "no subtitles") {
		t.Fatalf("expected missing subtitles error, got %q", ctrl.agentShell.composerError.Peek())
	}
	if !ctrl.agentShell.composerErrorMissingSub.Peek() {
		t.Fatalf("expected composerErrorMissingSub = true")
	}
	if !tt.HasText("Load Subtitle…") {
		t.Fatalf("expected Load Subtitle… CTA in error banner, texts=%v", tt.Texts())
	}
	if err := tt.Click("Load Subtitle…"); err != nil {
		t.Fatalf("click Load Subtitle…: %v", err)
	}
	if !loadSubCalled {
		t.Fatalf("expected LoadExternalSubDialog to be invoked")
	}

	// Verify no run/messages were dispatched to the overview thread.
	tid := ctrl.agentShell.activeThreadID.Peek()
	if tid != "" {
		if th, err := svc.GetThread(context.Background(), tid); err == nil && len(th.Messages) > 0 {
			t.Fatalf("expected no messages dispatched without subtitles, got %d", len(th.Messages))
		}
	}

	// 2. Bitmap-only subtitles (e.g. PGS) must also block transcript-dependent skills with specific guidance.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.SubTracks = []model.Track{{ID: 2, Type: model.TrackSub, Codec: "pgssub", Title: "PGS"}}
	})
	tt.Frame()
	ctrl.OpenAgentSkill("create-mindmap")
	tt.Frame()
	if err := tt.Click("Run Mind Map"); err != nil {
		t.Fatalf("click Run Mind Map: %v", err)
	}
	tt.Frame()
	if !strings.Contains(ctrl.agentShell.composerError.Peek(), "image-based subtitles") {
		t.Fatalf("expected bitmap subtitle error, got %q", ctrl.agentShell.composerError.Peek())
	}

	// 3. Composer submit with @transcript must be blocked and preserve the user's draft.
	ctrl.NewAgentFreeChat()
	tt.Frame()
	ctrl.agentShell.draft.Set("Summarize @transcript please")
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("click Send: %v", err)
	}
	tt.Frame()
	if ctrl.agentShell.draft.Peek() != "Summarize @transcript please" {
		t.Fatalf("expected draft preserved when blocked, got %q", ctrl.agentShell.draft.Peek())
	}
	if !ctrl.agentShell.composerErrorMissingSub.Peek() {
		t.Fatalf("expected missing subtitle error on @transcript submit")
	}

	// 4. Loading a text subtitle track automatically clears the missing-subtitle banner.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.SubTracks = []model.Track{{ID: 3, Type: model.TrackSub, Codec: "subrip", Title: "English", Selected: true}}
	})
	tt.Frame()
	if ctrl.agentShell.composerError.Peek() != "" || ctrl.agentShell.composerErrorMissingSub.Peek() {
		t.Fatalf("expected missing-subtitle banner to auto-clear after text subtitle loads, err=%q missing=%v",
			ctrl.agentShell.composerError.Peek(), ctrl.agentShell.composerErrorMissingSub.Peek())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes: %v", ow)
	}
}

func TestAgentPreservesChatsAcrossTransientURLSwitch(t *testing.T) {
	cfg := openTestConfig(t)
	stableKey := "file:ep-965-stable"
	core := newAgentTestCore("https://route-a.example.com/ep-965/index.m3u8?token=1")
	core.Info.Update(func(sn *player.Snapshot) {
		sn.MediaKey = stableKey
	})
	svc := newTestAgentService(t, true)
	chatThread, err := svc.CreateThread(context.Background(), stableKey, "黑田管理官")
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.OpenAgentFreeChat(chatThread.ID)

	tt := ui.NewTester(renderSidebarHostView(ctrl), 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(260 * time.Millisecond)

	if got := ctrl.agentShell.activeThreadID.Peek(); got != chatThread.ID {
		t.Fatalf("initial activeThreadID = %q, want %q", got, chatThread.ID)
	}
	if got := ctrl.agentShell.mediaKey.Peek(); got != stableKey {
		t.Fatalf("initial mediaKey = %q, want %q", got, stableKey)
	}

	// Simulate route failover / restart resolving a different transient stream URL for the same episode.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL = "https://route-b.example.com/ep-965/index.m3u8?token=2"
		sn.MediaKey = stableKey
	})
	tt.Frame()

	if got := ctrl.agentShell.mediaKey.Peek(); got != stableKey {
		t.Fatalf("mediaKey after route switch = %q, want %q", got, stableKey)
	}
	if got := ctrl.agentShell.activeThreadID.Peek(); got != chatThread.ID {
		t.Fatalf("activeThreadID after route switch = %q, want %q", got, chatThread.ID)
	}
	ctrl.agentShell.mu.RLock()
	threadCount := len(ctrl.agentShell.allThreads)
	ctrl.agentShell.mu.RUnlock()
	if threadCount != 1 {
		t.Fatalf("allThreads count after route switch = %d, want 1", threadCount)
	}

	// Switching to a different episode reloads threads for the new stable MediaKey.
	otherKey := "file:ep-966-stable"
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL = "https://route-b.example.com/ep-966/index.m3u8?token=3"
		sn.MediaKey = otherKey
	})
	tt.Frame()

	if got := ctrl.agentShell.mediaKey.Peek(); got != otherKey {
		t.Fatalf("mediaKey after episode switch = %q, want %q", got, otherKey)
	}
	if got := ctrl.agentShell.activeThreadID.Peek(); got == chatThread.ID {
		t.Fatalf("expected activeThreadID to leave old episode thread %q", chatThread.ID)
	}
}
