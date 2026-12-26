package mainwin

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

type stubSkipSegmentMPVBackend struct {
	seeks  chan []string
	closed chan struct{}
}

func (b *stubSkipSegmentMPVBackend) Start() error                             { return nil }
func (b *stubSkipSegmentMPVBackend) Get(string, mpv.Format) (any, error)      { return nil, nil }
func (b *stubSkipSegmentMPVBackend) Set(string, mpv.Format, any) error        { return nil }
func (b *stubSkipSegmentMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *stubSkipSegmentMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *stubSkipSegmentMPVBackend) Command(args []string, _ uint64, _ bool) error {
	if len(args) > 0 && args[0] == "seek" {
		b.seeks <- slices.Clone(args)
	}
	return nil
}
func (b *stubSkipSegmentMPVBackend) CommandString(string) error { return nil }
func (b *stubSkipSegmentMPVBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}
func (b *stubSkipSegmentMPVBackend) Wake()                              {}
func (b *stubSkipSegmentMPVBackend) AddHook(uint64, string, int) error  { return nil }
func (b *stubSkipSegmentMPVBackend) ContinueHook(uint64) error          { return nil }
func (b *stubSkipSegmentMPVBackend) Close()                             { select { case <-b.closed: default: close(b.closed) } }

func assertMainWinReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

func TestFormatSkipSegmentLabel(t *testing.T) {
	tt := ui.NewTester(func() {}, 200, 100)
	t.Cleanup(tt.Close)

	tt.SetLocale(i18n.LangEnglish)
	enCases := []struct {
		kind model.SegmentKind
		want string
	}{
		{model.SegmentIntro, "Skip Intro"},
		{model.SegmentOutro, "Skip Credits"},
		{model.SegmentRecap, "Skip Recap"},
		{model.SegmentPreview, "Skip Preview"},
		{model.SegmentCommercial, "Skip Ad"},
	}
	for _, tc := range enCases {
		if got := FormatSkipSegmentLabel(model.MediaSegment{Kind: tc.kind}); got != tc.want {
			t.Errorf("en FormatSkipSegmentLabel(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}

	tt.SetLocale(i18n.LangChineseSimplified)
	zhCases := []struct {
		kind model.SegmentKind
		want string
	}{
		{model.SegmentIntro, "跳过片头"},
		{model.SegmentOutro, "跳过片尾"},
		{model.SegmentRecap, "跳过前情提要"},
		{model.SegmentPreview, "跳过预告"},
		{model.SegmentCommercial, "跳过广告"},
	}
	for _, tc := range zhCases {
		if got := FormatSkipSegmentLabel(model.MediaSegment{Kind: tc.kind}); got != tc.want {
			t.Errorf("zh-Hans FormatSkipSegmentLabel(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}

	tt.SetLocale(i18n.LangEnglish)
}

func TestMainWindowSkipSegmentPillVisibilityActionsAndReactiveClean(t *testing.T) {
	prev := i18n.Locale()
	i18n.ApplyLocale(i18n.LangEnglish)
	t.Cleanup(func() { i18n.ApplyLocale(prev) })

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyDisableAnimations, true)

	backend := &stubSkipSegmentMPVBackend{
		seeks:  make(chan []string, 8),
		closed: make(chan struct{}),
	}
	ctrl := mpv.NewController(backend)
	if err := ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{MPV: ctrl, Config: cfg})
	t.Cleanup(func() { core.Shutdown() })

	mw := New(core, cfg, nil, appuib.AppActions{})
	t.Cleanup(mw.Close)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Hidden when idle / no ActiveSegment.
	if _, ok := tt.Find("Skip Segment Pill"); ok {
		t.Fatal("Skip Segment Pill should be hidden when ActiveSegment is nil")
	}

	// 2. Activate an Intro segment -> pill becomes visible with "Skip Intro" and sits cleanly above OSC.
	intro := model.MediaSegment{Kind: model.SegmentIntro, Start: 5, End: 95, Label: "Intro"}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/shows/s01e01.mkv"
		s.PlaybackGeneration = 1
		s.Position = 12
		s.Duration = 1400
		s.Segments = []model.MediaSegment{intro}
		s.ActiveSegment = &intro
	})
	tt.Frame()

	pillRect, ok := tt.Find("Skip Segment Pill")
	if !ok {
		t.Fatal("expected Skip Segment Pill to be visible when ActiveSegment != nil")
	}
	if !tt.HasText("Skip Intro") {
		t.Fatalf("expected Skip Intro label on pill, texts=%v", tt.Texts())
	}

	// Verify it stays cleanly above the bottom OSC when controls are visible (Bottom(96))
	// and drops to Bottom(24) when controls auto-hide.
	if gotBottom := 540 - (pillRect.Y + pillRect.H); gotBottom < 90 || gotBottom > 102 {
		t.Fatalf("with OSC visible, pill bottom inset = %.1f, want ~96", gotBottom)
	}
	mw.controlsVisible.Set(false)
	tt.Frame()
	pillHiddenOSC, ok := tt.Find("Skip Segment Pill")
	if !ok {
		t.Fatal("expected Skip Segment Pill to remain visible when OSC hides")
	}
	if gotBottom := 540 - (pillHiddenOSC.Y + pillHiddenOSC.H); gotBottom < 18 || gotBottom > 30 {
		t.Fatalf("with OSC hidden, pill bottom inset = %.1f, want ~24", gotBottom)
	}
	mw.controlsVisible.Set(true)
	tt.Frame()

	// 3. Hidden when InMiniPlayer or Crop mode is active.
	core.Info.Update(func(s *player.Snapshot) { s.InMiniPlayer = true })
	tt.Frame()
	if _, ok := tt.Find("Skip Segment Pill"); ok {
		t.Fatal("Skip Segment Pill should be hidden in mini player")
	}
	core.Info.Update(func(s *player.Snapshot) { s.InMiniPlayer = false })
	mw.cropActiveSig.Set(true)
	tt.Frame()
	if _, ok := tt.Find("Skip Segment Pill"); ok {
		t.Fatal("Skip Segment Pill should be hidden while crop overlay is active")
	}
	mw.cropActiveSig.Set(false)
	tt.Frame()

	// 4. Clicking Skip Active Segment invokes core.SkipActiveSegment() -> seeks to seg.End and hides pill.
	if err := tt.Click("Skip Active Segment"); err != nil {
		t.Fatalf("click Skip Active Segment: %v", err)
	}
	tt.Frame()

	select {
	case args := <-backend.seeks:
		if !slices.Equal(args, []string{"seek", "95", "absolute+exact"}) {
			t.Fatalf("unexpected seek args = %v", args)
		}
	case <-time.After(time.Second):
		t.Fatal("expected SkipActiveSegment to issue a seek command to 95")
	}
	if _, ok := tt.Find("Skip Segment Pill"); ok {
		t.Fatal("Skip Segment Pill should hide after clicking Skip Active Segment")
	}

	// 5. Activate an Outro segment -> shows "Skip Credits"; clicking Dismiss hides pill without seeking.
	outro := model.MediaSegment{Kind: model.SegmentOutro, Start: 1320, End: 1400, Label: "Credits"}
	core.Info.Update(func(s *player.Snapshot) {
		s.Position = 1330
		s.Segments = []model.MediaSegment{intro, outro}
		s.ActiveSegment = &outro
	})
	tt.Frame()

	if !tt.HasText("Skip Credits") {
		t.Fatalf("expected Skip Credits label for outro segment, texts=%v", tt.Texts())
	}
	if err := tt.Click("Dismiss Skip Segment"); err != nil {
		t.Fatalf("click Dismiss Skip Segment: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("Skip Segment Pill"); ok {
		t.Fatal("Skip Segment Pill should hide after clicking Dismiss Skip Segment")
	}
	if core.Info.Snapshot().ActiveSegment != nil {
		t.Fatal("expected core ActiveSegment to be cleared after Dismiss")
	}
	select {
	case args := <-backend.seeks:
		t.Fatalf("Dismiss should not trigger a seek, got %v", args)
	default:
	}

	assertMainWinReactiveClean(t, tt)
}

func TestMainWindowSkipSegmentPreviewPNG(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_WAVE2_PREVIEW_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_WAVE2_PREVIEW_DIR to render Skip Segment pill PNG preview")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyDisableAnimations, true)

	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	t.Cleanup(func() { core.Shutdown() })

	mw := New(core, cfg, nil, appuib.AppActions{})
	t.Cleanup(mw.Close)

	tt := ui.NewTester(mw.View, 1024, 576)
	t.Cleanup(tt.Close)
	tt.SetLocale(i18n.LangEnglish)
	tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, Bottom: 24, ControlsLeft: 18})

	intro := model.MediaSegment{Kind: model.SegmentIntro, Start: 10, End: 95, Label: "Intro"}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/shows/Frieren.S01E01.mkv"
		s.MediaTitle = "Frieren: Beyond Journey's End — S01E01"
		s.PlaybackGeneration = 1
		s.Position = 32
		s.Duration = 1440
		s.HDRFormat = "Dolby Vision"
		s.DoviProfile = 8
		s.VideoHDR = true
		s.Segments = []model.MediaSegment{intro}
		s.ActiveSegment = &intro
	})
	tt.Frame()

	f, err := os.Create(filepath.Join(outDir, "mainwin-skip-intro.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
