package sidebar

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

func TestReviewMarkersTabHiddenByDefaultAndVisibleWhenConfigured(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := New(nil, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(ctrl.RenderTrailing, 460, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Cinema default: review_markers tab must NOT appear until configured.
	if _, found := tt.Find(reviewMarkersTabLabel()); found {
		t.Fatalf("review markers tab should stay hidden before SetReviewMarkers")
	}

	clipSig := ui.NewSignal(&store.Clip{
		ID:      "clip-1",
		Path:    "/clips/A001_C001.mov",
		FPSNum:  24,
		FPSDen:  1,
		StartTC: "01:00:00:00",
	})
	markersSig := ui.NewSignalFunc([]store.Marker{
		{ID: "m1", ClipID: "clip-1", FrameNum: 48, TimeSec: 2.0, Category: "vfx", ColorLabel: "red", Body: "Fix rig"},
	}, nil)
	subclipsSig := ui.NewSignalFunc([]store.Subclip{
		{ID: "s1", ClipID: "clip-1", Name: "Hero Take", InSec: 1.0, OutSec: 5.5, InFrame: 24, OutFrame: 132},
	}, nil)

	var seekFrame int64
	var seekSec float64
	ctrl.SetReviewMarkers(clipSig, markersSig, subclipsSig, uireview.MarkersPaneActions{
		OnSeekToFrame: func(frame int64, timeSec float64) {
			seekFrame = frame
			seekSec = timeSec
		},
	})
	tt.Frame()

	if _, found := tt.Find(reviewMarkersTabLabel()); !found {
		t.Fatalf("expected review markers tab %q to appear after SetReviewMarkers", reviewMarkersTabLabel())
	}

	ctrl.ShowReviewMarkersTab()
	tt.Frame()

	if _, found := tt.Find("Review Markers Sidebar Pane"); !found {
		t.Fatalf("expected Review Markers Sidebar Pane to mount after ShowReviewMarkersTab")
	}

	// Verify marker seek button click forwards seek callback.
	if err := tt.Click("Seek Marker m1"); err != nil {
		t.Fatalf("click seek marker: %v", err)
	}
	tt.Frame()
	if seekFrame != 48 || seekSec != 2.0 {
		t.Fatalf("expected seek (48, 2.0), got (%d, %.2f)", seekFrame, seekSec)
	}
}

func TestBuildTranscriptSubclipRangeAndToggleSelection(t *testing.T) {
	cues := []subtitle.Cue{
		{ID: "c1", StartMs: 1000, EndMs: 3500, Text: "Hello everyone,"},
		{ID: "c2", StartMs: 4000, EndMs: 7200, Text: "today we test BeePlayer Studio."},
		{ID: "c3", StartMs: 8000, EndMs: 11500, Text: "Export straight to Resolve."},
	}

	// Single toggle selection
	sel, anchor := ToggleTranscriptCueSelection(cues, nil, "", "c1", false)
	if len(sel) != 1 || sel[0] != "c1" || anchor != "c1" {
		t.Fatalf("unexpected single selection: sel=%v anchor=%q", sel, anchor)
	}

	// Shift+Click range selection from c1 -> c3 selects all 3 cues in order
	sel, anchor = ToggleTranscriptCueSelection(cues, sel, anchor, "c3", true)
	if len(sel) != 3 || sel[0] != "c1" || sel[1] != "c2" || sel[2] != "c3" {
		t.Fatalf("unexpected range selection: sel=%v", sel)
	}

	startSec, endSec, text, count, ok := BuildTranscriptSubclipRange(cues, sel)
	if !ok || count != 3 {
		t.Fatalf("expected ok=true count=3, got ok=%v count=%d", ok, count)
	}
	if startSec != 1.0 || endSec != 11.5 {
		t.Fatalf("expected [1.0, 11.5], got [%.2f, %.2f]", startSec, endSec)
	}
	wantText := "Hello everyone,\ntoday we test BeePlayer Studio.\nExport straight to Resolve."
	if text != wantText {
		t.Fatalf("expected text %q, got %q", wantText, text)
	}
}

func TestTranscriptPaneCreateSubclipMultiLineUI(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	srtPath := filepath.Join(tmpDir, "interview.srt")
	srtContent := "1\n00:00:02,500 --> 00:00:05,000\nFirst take intro.\n\n2\n00:00:05,500 --> 00:00:09,250\nSecond line highlight.\n\n3\n00:00:10,000 --> 00:00:12,000\nOutro line.\n"
	if err := os.WriteFile(srtPath, []byte(srtContent), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := player.NewManager(player.ManagerDeps{Config: cfg})
	core := mgr.NewPlayerCore()
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL = filepath.Join(tmpDir, "interview.mov")
		s.SID = 1
		s.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Codec: "subrip", External: true, ExternalFilename: srtPath, Selected: true},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	// Pre-populate transcript loader cache synchronously so headless render sees cues immediately.
	snap := core.Info.Snapshot()
	cues, err := ctrl.transcriptLoader.load(context.Background(), snap.CurrentURL, snap.SubTracks[0], snap.SubTracks, ctrl.defaultSubtitleCodepage(), nil, false)
	if err != nil || len(cues) != 3 {
		t.Fatalf("load srt failed: cues=%d err=%v", len(cues), err)
	}

	var gotStart, gotEnd float64
	var gotText string
	var called int
	ctrl.SetOnTranscriptCreateSubclip(func(startSec, endSec float64, text string) {
		gotStart = startSec
		gotEnd = endSec
		gotText = text
		called++
	})

	ctrl.Show(beeui.SidebarTranscript)
	tt := ui.NewTester(ctrl.RenderTrailing, 460, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Select cue 1 and cue 2 using their row selection controls.
	if err := tt.Click("Select cue " + cues[0].ID); err != nil {
		t.Fatalf("click select cue 0: %v", err)
	}
	if err := tt.Click("Select cue " + cues[1].ID); err != nil {
		t.Fatalf("click select cue 1: %v", err)
	}
	tt.Frame()

	if _, found := tt.Find("Transcript Subclip Selection Bar"); !found {
		t.Fatalf("expected Transcript Subclip Selection Bar to appear after selecting cues")
	}

	if err := tt.Click(transcriptCreateSubclipLabel()); err != nil {
		t.Fatalf("click create subclip pill: %v", err)
	}
	tt.Frame()

	if called != 1 {
		t.Fatalf("expected callback once, got %d", called)
	}
	if gotStart != 2.5 || gotEnd != 9.25 {
		t.Fatalf("expected timestamps [2.50, 9.25], got [%.2f, %.2f]", gotStart, gotEnd)
	}
	if gotText != "First take intro.\nSecond line highlight." {
		t.Fatalf("unexpected combined text: %q", gotText)
	}
	if _, found := tt.Find("Transcript Subclip Selection Bar"); found {
		t.Fatalf("expected selection bar to hide after creating subclip")
	}
}

func TestCinemaModeHidesMarkersTabAndTranscriptSubclipCheckboxes(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	srtPath := filepath.Join(tmpDir, "movie.srt")
	srtContent := "1\n00:00:01,000 --> 00:00:03,000\nCinema dialogue line one.\n\n2\n00:00:04,000 --> 00:00:06,000\nCinema dialogue line two.\n"
	if err := os.WriteFile(srtPath, []byte(srtContent), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := player.NewManager(player.ManagerDeps{Config: cfg})
	core := mgr.NewPlayerCore()
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL = filepath.Join(tmpDir, "movie.mkv")
		s.SID = 1
		s.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Codec: "subrip", External: true, ExternalFilename: srtPath, Selected: true},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	snap := core.Info.Snapshot()
	cues, err := ctrl.transcriptLoader.load(context.Background(), snap.CurrentURL, snap.SubTracks[0], snap.SubTracks, ctrl.defaultSubtitleCodepage(), nil, false)
	if err != nil || len(cues) != 2 {
		t.Fatalf("load srt failed: cues=%d err=%v", len(cues), err)
	}

	// Explicitly clear Studio review markers and transcript subclip callback (Cinema mode).
	ctrl.SetReviewMarkers(nil, nil, nil, uireview.MarkersPaneActions{})
	ctrl.SetOnTranscriptCreateSubclip(nil)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(ctrl.RenderTrailing, 460, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Markers tab must be completely absent in Cinema mode.
	if _, found := tt.Find(reviewMarkersTabLabel()); found {
		t.Fatalf("Cinema mode must not show review markers tab %q", reviewMarkersTabLabel())
	}
	// Transcript cue selection checkboxes must be completely absent in Cinema mode.
	for _, cue := range cues {
		if _, found := tt.Find("Select cue " + cue.ID); found {
			t.Fatalf("Cinema mode must not render transcript cue checkbox for %q", cue.ID)
		}
	}
	if _, found := tt.Find("Transcript Subclip Selection Bar"); found {
		t.Fatalf("Cinema mode must not render Transcript Subclip Selection Bar")
	}
}

func TestExitingStudioModeClearsActiveMarkersTabImmediately(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := New(nil, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	clipSig := ui.NewSignal(&store.Clip{
		ID:      "clip-exit",
		Path:    "/clips/A001_C002.mov",
		FPSNum:  24,
		FPSDen:  1,
		StartTC: "01:00:00:00",
	})
	markersSig := ui.NewSignalFunc([]store.Marker{
		{ID: "m1", ClipID: "clip-exit", FrameNum: 24, TimeSec: 1.0, Category: "note", ColorLabel: "blue", Body: "Check focus"},
	}, nil)
	subclipsSig := ui.NewSignalFunc([]store.Subclip(nil), nil)

	ctrl.SetReviewMarkers(clipSig, markersSig, subclipsSig, uireview.MarkersPaneActions{})
	ctrl.ShowReviewMarkersTab()

	tt := ui.NewTester(ctrl.RenderTrailing, 460, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	if ctrl.trailingGroup.Peek() != GroupReviewMarkers || ctrl.lastGroup.Peek() != GroupReviewMarkers {
		t.Fatalf("expected active GroupReviewMarkers before exit, got trailing=%v last=%v", ctrl.trailingGroup.Peek(), ctrl.lastGroup.Peek())
	}
	if _, found := tt.Find("Review Markers Sidebar Pane"); !found {
		t.Fatalf("expected Review Markers Sidebar Pane visible while in Studio mode")
	}
	if _, found := tt.Find(reviewMarkersTabLabel()); !found {
		t.Fatalf("expected Markers tab visible while in Studio mode")
	}

	// Exit Studio mode while viewing the Markers tab.
	ctrl.SetReviewMarkers(nil, nil, nil, uireview.MarkersPaneActions{})
	ctrl.SetOnTranscriptCreateSubclip(nil)
	tt.Frame()

	if ctrl.trailingGroup.Peek() == GroupReviewMarkers {
		t.Fatalf("trailingGroup must clear GroupReviewMarkers on Studio exit")
	}
	if ctrl.lastGroup.Peek() == GroupReviewMarkers {
		t.Fatalf("lastGroup must clear GroupReviewMarkers on Studio exit")
	}
	if _, found := tt.Find("Review Markers Sidebar Pane"); found {
		t.Fatalf("Review Markers Sidebar Pane must unmount immediately after exiting Studio mode")
	}
	if _, found := tt.Find(reviewMarkersTabLabel()); found {
		t.Fatalf("Markers tab must vanish immediately after exiting Studio mode")
	}

	// Attempting to open the Markers tab while in Cinema mode must remain a no-op.
	ctrl.ShowReviewMarkersTab()
	tt.Frame()
	if ctrl.trailingGroup.Peek() == GroupReviewMarkers || ctrl.lastGroup.Peek() == GroupReviewMarkers {
		t.Fatalf("ShowReviewMarkersTab must not enter GroupReviewMarkers when unconfigured")
	}
	if _, found := tt.Find(reviewMarkersTabLabel()); found {
		t.Fatalf("Markers tab must stay hidden in Cinema mode")
	}
}
