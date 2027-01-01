package windows

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func TestAuxiliaryWindowsEmbeddedViews(t *testing.T) {
	cfg := openMemConfig(t)
	core := player.NewCore(1, player.CoreDeps{Config: cfg})

	t.Run("SubChooseWindow", func(t *testing.T) {
		sub := NewSubChooseWindow(core, nil, cfg, t.TempDir())
		sub.SetCandidates([]subtitle.Candidate{{
			ProviderID: "opensubtitles",
			ID:         "sub-1",
			Name:       "Movie.2026.en.srt",
			Language:   "en",
			Downloads:  42,
		}})

		closed := 0
		tt := ui.NewTester(sub.EmbeddedView(func() { closed++ }), 640, 440)
		t.Cleanup(tt.Close)
		tt.Frame()

		if sub.IsOpen() {
			t.Fatal("EmbeddedView must not spawn an OS window")
		}
		if !tt.HasText("Movie.2026.en.srt") {
			t.Fatal("expected subtitle candidate in embedded SubChooseWindow view")
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatalf("click Cancel in embedded SubChooseWindow: %v", err)
		}
		if closed != 1 {
			t.Fatalf("onClose calls = %d, want 1", closed)
		}
	})

	t.Run("FilterWindowVideoAndAudio", func(t *testing.T) {
		for _, kind := range []config.FilterKind{config.VideoFilters, config.AudioFilters} {
			store := config.NewFilterStore(cfg)
			fw := NewFilterWindow(kind, core, store, cfg)
			fw.appendLocalFilter(model.Filter{Name: "deband", Label: "Deband", Enabled: true})

			tt := ui.NewTester(fw.EmbeddedView(func() {}), 680, 460)
			tt.Frame()

			if fw.IsOpen() {
				t.Fatalf("EmbeddedView(%s) must not spawn an OS window", kind)
			}
			if !tt.HasText("Deband (deband)") {
				t.Fatalf("expected active filter item in embedded FilterWindow(%s)", kind)
			}
			tt.Close()
		}
	})

	t.Run("InspectorWindow", func(t *testing.T) {
		insp := NewInspectorWindow(core, cfg)
		insp.pollInterval = 20 * time.Millisecond

		closed := 0
		tt := ui.NewTester(insp.EmbeddedView(func() { closed++ }), 520, 460)
		tt.Frame()

		if insp.IsOpen() {
			t.Fatal("InspectorWindow EmbeddedView must not spawn an OS window")
		}
		if _, ok := tt.Find("Inspector Tabs"); !ok {
			t.Fatal("expected Inspector Tabs in embedded InspectorWindow view")
		}
		if err := tt.Click("Close"); err != nil {
			t.Fatalf("click Close in embedded InspectorWindow: %v", err)
		}
		if closed != 1 {
			t.Fatalf("onClose calls = %d, want 1", closed)
		}
		tt.Close()

		insp.mu.Lock()
		stillPolling := insp.stopPoll != nil
		insp.mu.Unlock()
		if stillPolling {
			t.Fatal("expected InspectorWindow polling to stop on embedded unmount")
		}
	})

	t.Run("LogWindow", func(t *testing.T) {
		lg := logger.New(100)
		lg.SetWriter(nil)
		lg.SetLevel(logger.LevelVerbose)
		lg.Log(logger.MakeSubsystem("player", ""), logger.LevelDebug, "Embedded log line check")
		lw := NewLogWindow(lg, cfg)
		t.Cleanup(lw.Close)

		tt := ui.NewTester(lw.EmbeddedView(func() {}), 720, 460)
		t.Cleanup(tt.Close)
		tt.Frame()

		if lw.IsOpen() {
			t.Fatal("LogWindow EmbeddedView must not spawn an OS window")
		}
		if !tt.HasText("Embedded log line check") {
			t.Fatal("expected buffered log line in embedded LogWindow view")
		}
	})

	t.Run("GuideWindow", func(t *testing.T) {
		pages := []GuidePage{
			{Icon: "play", Title: "Slide One", Description: "Intro", Highlights: []string{"Fast"}},
			{Icon: "music", Title: "Slide Two", Description: "Done", Highlights: []string{"Smooth"}},
		}
		gw := NewGuideWindow(cfg, pages...)
		finished := 0
		closed := 0
		gw.OnFinish = func() { finished++ }

		tt := ui.NewTester(gw.EmbeddedView(func() { closed++ }), 580, 440)
		t.Cleanup(tt.Close)
		tt.Frame()

		if gw.IsOpen() {
			t.Fatal("GuideWindow EmbeddedView must not spawn an OS window")
		}
		if !tt.HasText("Slide One") {
			t.Fatal("expected first guide slide in embedded GuideWindow view")
		}
		gw.Next()
		tt.Frame()
		if !tt.HasText("Slide Two") {
			t.Fatal("expected second guide slide after Next()")
		}
		if err := tt.Click("Get Started"); err != nil {
			t.Fatalf("click Get Started in embedded GuideWindow: %v", err)
		}
		if finished != 1 || closed != 1 {
			t.Fatalf("finished=%d closed=%d, want 1 and 1", finished, closed)
		}
	})
}
