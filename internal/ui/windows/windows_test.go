package windows

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func openMemConfig(t *testing.T) *config.Store {
	t.Helper()
	store, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestInitialWindow(t *testing.T) {
	cfg := openMemConfig(t)
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = hist.Add(model.HistoryEntry{
		URL:      "/videos/arrival.mkv",
		Name:     "Arrival.mkv",
		Date:     time.Now().Add(-time.Hour),
		Duration: 90 * time.Minute,
		Progress: 10 * time.Minute,
	})
	_ = hist.Add(model.HistoryEntry{
		URL:      "/videos/dune.mkv",
		Name:     "Dune.mkv",
		Date:     time.Now(),
		Duration: 2 * time.Hour,
		Progress: 45 * time.Minute,
	})

	var openFileClicks, openURLClicks, settingsClicks int
	var dropped []string
	var openedURL string

	win := NewInitialWindow(cfg, hist, beeui.AppActions{
		OpenFileDialog:     func(bool) { openFileClicks++ },
		OpenURLWindow:      func(bool) { openURLClicks++ },
		OpenSettingsWindow: func(string) { settingsClicks++ },
	}, "dev")
	win.OnOpenFiles = func(paths []string) { dropped = paths }
	win.OnOpenURL = func(u string) { openedURL = u }

	if last, ok := win.LastPlayed(); !ok || last.URL != "/videos/dune.mkv" {
		t.Fatalf("LastPlayed = (%+v, %v), want /videos/dune.mkv", last, ok)
	}

	tt := ui.NewTester(win.View, 580, 350)
	t.Cleanup(tt.Close)

	if !tt.HasText("BeePlayer") || !tt.HasText("Recent") || !tt.HasText("Dune.mkv") || !tt.HasText("Clear") || !tt.HasText("Settings…") {
		t.Fatalf("missing welcome texts: %v", tt.Texts())
	}
	// Standalone History link and version pill badge must not be shown.
	if tt.HasText("vdev") || tt.HasText("History") {
		t.Fatalf("did not expect version pill or standalone History link: %v", tt.Texts())
	}
	// Inline filter stays hidden while <= 5 items exist.
	if _, found := tt.Find("Filter Recent"); found {
		t.Fatal("did not expect Filter Recent input when <= 5 recent items exist")
	}

	if err := tt.Click("Open File…"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Open URL…"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Settings…"); err != nil {
		t.Fatal(err)
	}
	if openFileClicks != 1 || openURLClicks != 1 || settingsClicks != 1 {
		t.Fatalf("expected action buttons fired once: file=%d url=%d settings=%d", openFileClicks, openURLClicks, settingsClicks)
	}

	// Keyboard shortcuts: Cmd+O, Shift+Cmd+O, and Cmd+, (Settings).
	tt.Key(ui.Cmd, ui.KeyO)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyO)
	tt.Key(ui.Cmd, ui.KeyComma)
	if openFileClicks != 2 || openURLClicks != 2 || settingsClicks != 2 {
		t.Fatalf("expected shortcuts fired: file=%d url=%d settings=%d", openFileClicks, openURLClicks, settingsClicks)
	}

	// Clicking a recent file row immediately opens it.
	if err := tt.Click("Dune.mkv"); err != nil {
		t.Fatal(err)
	}
	if openedURL != "/videos/dune.mkv" {
		t.Fatalf("openedURL = %q, want /videos/dune.mkv", openedURL)
	}

	// Clicking the subtle per-row remove (×) button removes the item without opening it.
	openedURL = ""
	if err := tt.Click("Remove Arrival.mkv"); err != nil {
		t.Fatalf("click Remove Arrival.mkv: %v", err)
	}
	tt.Frame()
	if openedURL != "" {
		t.Fatalf("expected clicking Remove button NOT to open media, got %q", openedURL)
	}
	if len(hist.Entries()) != 1 || tt.HasText("Arrival.mkv") {
		t.Fatalf("expected Arrival.mkv removed from history, remaining=%+v", hist.Entries())
	}

	// Adding > 5 items shows all entries in the scrollable list + minimal inline Filter Recent input.
	for _, name := range []string{"Clip2.mkv", "Clip3.mkv", "Clip4.mkv", "Clip5.mkv", "Clip6.mkv", "Interstellar.mkv"} {
		_ = hist.Add(model.HistoryEntry{
			URL:      "/videos/" + name,
			Name:     name,
			Date:     time.Now(),
			Duration: 10 * time.Minute,
		})
	}
	tt.Frame()
	if len(win.recent()) != 7 {
		t.Fatalf("expected full uncapped history list of 7 entries, got %d", len(win.recent()))
	}
	if _, found := tt.Find("Filter Recent"); !found {
		t.Fatal("expected subtle inline Filter Recent input when > 5 recent items exist")
	}
	if err := tt.Click("Filter Recent"); err != nil {
		t.Fatalf("focus Filter Recent: %v", err)
	}
	tt.Type("interstellar")
	tt.Frame()
	if !tt.HasText("Interstellar.mkv") || tt.HasText("Dune.mkv") {
		t.Fatalf("expected inline filter to match Interstellar.mkv only, texts=%v", tt.Texts())
	}

	// Clicking quiet Clear link clears all history and restores clean empty state.
	if err := tt.Click("Clear Recent"); err != nil {
		t.Fatalf("click Clear Recent: %v", err)
	}
	tt.Frame()
	if len(hist.Entries()) != 0 || !tt.HasText("Drop files to play") || tt.HasText("Clear") {
		t.Fatalf("expected Clear to empty history and show Drop files to play, len=%d texts=%v", len(hist.Entries()), tt.Texts())
	}

	// Simulate file drag-over, drag-out, and drop onto the window.
	tt.DragFiles(ui.Point{X: 360, Y: 180})
	if !win.dragOver.Peek() {
		t.Fatal("expected dragOver true during file drag")
	}
	tt.DragFilesOut()
	if win.dragOver.Peek() {
		t.Fatal("expected dragOver false after drag leaves")
	}
	tt.DropFiles(ui.Point{X: 360, Y: 180}, "/videos/dropped.mp4")
	if len(dropped) != 1 || dropped[0] != "/videos/dropped.mp4" {
		t.Fatalf("dropped = %v, want [/videos/dropped.mp4]", dropped)
	}
	if win.dragOver.Peek() {
		t.Fatal("expected dragOver cleared after drop")
	}

	assertReactiveClean(t, tt)
}

func TestInitialWindowEmptyState(t *testing.T) {
	cfg := openMemConfig(t)
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}

	win := NewInitialWindow(cfg, hist, beeui.AppActions{}, "dev")
	if _, ok := win.LastPlayed(); ok {
		t.Fatal("expected no LastPlayed when history is empty")
	}

	tt := ui.NewTester(win.View, 580, 350)
	t.Cleanup(tt.Close)

	if !tt.HasText("BeePlayer") || !tt.HasText("Recent") || !tt.HasText("Drop files to play") || !tt.HasText("Settings…") {
		t.Fatalf("missing empty welcome texts: %v", tt.Texts())
	}
	if tt.HasText("vdev") || tt.HasText("History") || tt.HasText("Clear") || tt.HasText("No recent playback history") {
		t.Fatalf("unexpected clutter texts in empty welcome window: %v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestInspectorWindow(t *testing.T) {
	cfg := openMemConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/blade_runner.mkv"
		sn.MediaTitle = "Blade Runner"
		sn.FileFormat = "matroska"
		sn.FileSize = 4 * 1024 * 1024 * 1024
		sn.Duration = 7000
		sn.Position = 320
		sn.VideoWidth = 3840
		sn.VideoHeight = 2160
		sn.VideoCodec = "hevc"
		sn.AudioCodec = "dts"
		sn.EstimatedFPS = 23.976
		sn.DroppedFrames = 2
		sn.HWDecCurrent = "videotoolbox"
		sn.WatchLaterHash = player.ComputeWatchLaterHash("/movies/blade_runner.mkv", false)
		sn.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo, Title: "Main", Codec: "hevc", Selected: true, DemuxW: 3840, DemuxH: 2160, DemuxFPS: 23.976}}
		sn.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio, Title: "English", Lang: "en", Codec: "dts", DemuxSampleRate: 48000, DemuxChannels: "5.1"}}
	})

	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)

	tt := ui.NewTester(insp.View, 580, 480)
	t.Cleanup(tt.Close)

	// General tab
	if !tt.HasText("Blade Runner") || !tt.HasText("matroska") || !tt.HasText("3840 × 2160") {
		t.Fatalf("unexpected General tab texts: %v", tt.Texts())
	}

	// Tracks tab
	if err := tt.Click("Tracks"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("hevc") || !tt.HasText("dts") {
		t.Fatalf("unexpected Tracks tab texts: %v", tt.Texts())
	}

	// Status tab
	if err := tt.Click("Status"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("videotoolbox") || !tt.HasText("23.98 fps") {
		t.Fatalf("unexpected Status tab texts: %v", tt.Texts())
	}

	// Watch Later tab
	if err := tt.Click("Watch Later"); err != nil {
		t.Fatal(err)
	}
	expectedHash := player.ComputeWatchLaterHash("/movies/blade_runner.mkv", false)
	if !tt.HasText(expectedHash) {
		t.Fatalf("expected Watch Later hash %s in %v", expectedHash, tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestFilterWindowVideoAndAudio(t *testing.T) {
	cfg := openMemConfig(t)
	store := config.NewFilterStore(cfg)

	for _, kind := range []config.FilterKind{config.VideoFilters, config.AudioFilters} {
		fw := NewFilterWindow(kind, nil, store, cfg)
		t.Cleanup(fw.Close)

		presets := config.FilterPresets(kind)
		if len(presets) == 0 {
			t.Fatalf("expected presets for %s", kind)
		}

		// Pick a zero-param preset (negative for video, dynaudnorm for audio).
		var chosen config.FilterPreset
		for _, pr := range presets {
			if len(pr.Parameters) == 0 {
				chosen = pr
				break
			}
		}
		if err := fw.AddPresetFilter(chosen, nil); err != nil {
			t.Fatalf("AddPresetFilter(%s): %v", chosen.ID, err)
		}
		if err := fw.SaveFilter("My Saved", "vflip"); err != nil {
			t.Fatalf("SaveFilter: %v", err)
		}
		fw.ToggleSavedFilter(0)

		tt := ui.NewTester(fw.View, 680, 480)
		if !tt.HasText(fw.Title()) || !tt.HasText("My Saved") {
			t.Fatalf("missing texts for %s: %v", kind, tt.Texts())
		}
		if err := tt.Click("+ Add Filter"); err != nil {
			t.Fatalf("Click + Add Filter (%s): %v", kind, err)
		}
		if !tt.HasText("Add " + fw.Title() + " Preset") {
			t.Fatalf("expected preset dialog open for %s", kind)
		}
		assertReactiveClean(t, tt)
		tt.Close()
	}
}

func TestHistoryWindow(t *testing.T) {
	cfg := openMemConfig(t)
	store, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 15, 18, 0, 0, 0, time.Local)
	_ = store.Add(model.HistoryEntry{URL: "/movies/a/alpha.mkv", Name: "Alpha.mkv", Date: now, Duration: time.Hour, Progress: 10 * time.Minute})
	_ = store.Add(model.HistoryEntry{URL: "/movies/b/beta.mkv", Name: "Beta.mkv", Date: now.Add(-48 * time.Hour), Duration: 30 * time.Minute, Progress: 15 * time.Minute})

	hw := NewHistoryWindow(store, cfg)
	var played string
	hw.OnPlayURL = func(u string) { played = u }

	if secs := hw.Sections(); len(secs) != 2 {
		t.Fatalf("Date sections = %d, want 2", len(secs))
	}
	hw.SetGroupMode(HistoryGroupByFolder)
	if secs := hw.Sections(); len(secs) != 2 || secs[0].Title != "/movies/a" {
		t.Fatalf("Folder sections = %+v", secs)
	}
	hw.SetQuery("alpha")
	if secs := hw.Sections(); len(secs) != 1 || len(secs[0].Entries) != 1 {
		t.Fatalf("Filtered sections = %+v", secs)
	}
	hw.SetQuery("")

	tt := ui.NewTester(hw.View, 660, 480)
	t.Cleanup(tt.Close)

	if !tt.HasText("Alpha.mkv") || !tt.HasText("Beta.mkv") {
		t.Fatalf("missing history entries in %v", tt.Texts())
	}
	if err := tt.Click("Play Alpha.mkv"); err != nil {
		t.Fatal(err)
	}
	if played != "/movies/a/alpha.mkv" {
		t.Fatalf("played = %q, want /movies/a/alpha.mkv", played)
	}
	if err := tt.Click("Clear All"); err != nil {
		t.Fatal(err)
	}
	if len(store.Entries()) != 0 {
		t.Fatalf("expected history cleared, got %d entries", len(store.Entries()))
	}

	assertReactiveClean(t, tt)
}

func TestOpenURLWindow(t *testing.T) {
	cfg := openMemConfig(t)
	secrets := config.NewMemorySecretsStore()
	ow := NewOpenURLWindow(cfg, secrets)

	var gotURL string
	var gotEnqueue bool
	ow.OnOpenURL = func(u string, enqueue bool) {
		gotURL = u
		gotEnqueue = enqueue
	}

	// Empty URL should fail validation.
	if err := ow.Submit(false); err == nil {
		t.Fatal("expected error for empty URL")
	}

	ow.SetURL("https://media.example.com/stream.m3u8")
	ow.SetCredentials("alice", "s3cr3t", true)
	if err := ow.Submit(true); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if !gotEnqueue || gotURL != "https://alice:s3cr3t@media.example.com/stream.m3u8" {
		t.Fatalf("got (%q, enqueue=%v)", gotURL, gotEnqueue)
	}

	// New window pointing to same host should auto-load remembered credentials!
	ow2 := NewOpenURLWindow(cfg, secrets)
	ow2.SetURL("https://media.example.com/other.mp4")
	resolved, err := ow2.ResolveURL()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resolved, "alice:s3cr3t@media.example.com") {
		t.Fatalf("expected auto-loaded credentials in %q", resolved)
	}

	tt := ui.NewTester(ow2.View, 500, 320)
	t.Cleanup(tt.Close)
	if !tt.HasText("Open Network Stream or URL") || !tt.HasText("Enqueue") {
		t.Fatalf("missing OpenURL texts: %v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestSubChooseWindow(t *testing.T) {
	cfg := openMemConfig(t)
	dest := t.TempDir()
	sc := NewSubChooseWindow(nil, nil, cfg, dest)
	sc.SetCandidates([]subtitle.Candidate{
		{ProviderID: subtitle.OpenSubID, ID: "101", Name: "Movie.en.srt", Language: "en", Downloads: 420, FPS: 23.976},
		{ProviderID: subtitle.ShooterID, ID: "202", Name: "Movie.zh.ass", Language: "zh", Downloads: 88},
	})
	sc.DownloadFunc = func(_ context.Context, c subtitle.Candidate) ([]subtitle.DownloadedFile, error) {
		return []subtitle.DownloadedFile{{Name: c.Name, Data: []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n")}}, nil
	}
	var loaded []string
	sc.OnSubtitleLoaded = func(p string) { loaded = append(loaded, p) }

	tt := ui.NewTester(sc.View, 640, 420)
	t.Cleanup(tt.Close)

	if !tt.HasText("Movie.en.srt") || !tt.HasText("Movie.zh.ass") {
		t.Fatalf("missing subtitle candidates in %v", tt.Texts())
	}
	if err := tt.Click("Select All"); err != nil {
		t.Fatal(err)
	}
	if len(sc.SelectedCandidates()) != 2 {
		t.Fatalf("expected 2 selected candidates, got %d", len(sc.SelectedCandidates()))
	}

	paths, err := sc.DownloadSelected(context.Background())
	if err != nil {
		t.Fatalf("DownloadSelected: %v", err)
	}
	if len(paths) != 2 || len(loaded) != 2 {
		t.Fatalf("expected 2 downloaded & loaded files, got paths=%v loaded=%v", paths, loaded)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("downloaded file missing %s: %v", p, err)
		}
	}

	assertReactiveClean(t, tt)
}

func TestLogWindow(t *testing.T) {
	cfg := openMemConfig(t)
	log := logger.New(100)
	log.SetWriter(nil)
	log.SetLevel(logger.LevelVerbose)

	lw := NewLogWindow(log, cfg)
	t.Cleanup(lw.Close)

	subMPV := logger.MakeSubsystem("mpv0", "")
	subUI := logger.MakeSubsystem("ui", "")
	log.Log(subMPV, logger.LevelDebug, "decoder initialized")
	log.Log(subUI, logger.LevelError, "shader warning recovered")

	if got := lw.FilteredEntries(); len(got) != 2 {
		t.Fatalf("FilteredEntries = %d, want 2", len(got))
	}

	lw.SetSubsystemFilter("ui")
	if got := lw.FilteredEntries(); len(got) != 1 || got[0].Subsystem != "ui" {
		t.Fatalf("subsystem filter failed: %+v", got)
	}
	lw.SetSubsystemFilter("All")
	lw.SetMinLevel(logger.LevelWarning)
	if got := lw.FilteredEntries(); len(got) != 1 || got[0].Level != logger.LevelError {
		t.Fatalf("level filter failed: %+v", got)
	}
	lw.SetMinLevel(logger.LevelVerbose)
	lw.SetSearch("decoder")
	if got := lw.FilteredEntries(); len(got) != 1 || got[0].Subsystem != "mpv0" {
		t.Fatalf("search filter failed: %+v", got)
	}

	exportPath := filepath.Join(t.TempDir(), "out.log")
	if err := lw.ExportToFile(exportPath); err != nil {
		t.Fatalf("ExportToFile: %v", err)
	}
	data, err := os.ReadFile(exportPath)
	if err != nil || !strings.Contains(string(data), "decoder initialized") {
		t.Fatalf("exported log unexpected: %q err=%v", string(data), err)
	}

	lw.SetSearch("")
	tt := ui.NewTester(lw.View, 760, 480)
	t.Cleanup(tt.Close)
	if !tt.HasText("decoder initialized") || !tt.HasText("shader warning recovered") {
		t.Fatalf("missing log lines in %v", tt.Texts())
	}
	// Live append while LogWindow view is mounted must update cleanly without reactive writes during render.
	log.Log(subUI, logger.LevelWarning, "live appended entry")
	tt.Frame()
	if !tt.HasText("live appended entry") {
		t.Fatalf("expected live appended log line in mounted LogWindow: %v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestAboutWindow(t *testing.T) {
	cfg := openMemConfig(t)
	aw := NewAboutWindow(cfg, "1.0.0-beta", "dev")
	checked := false
	aw.OnCheckForUpdates = func() { checked = true }

	tt := ui.NewTester(aw.View, 460, 420)
	t.Cleanup(tt.Close)

	if !tt.HasText("BeePlayer") || !tt.HasText("GPLv3") || !tt.HasText("1.0.0-beta") {
		t.Fatalf("missing About texts: %v", tt.Texts())
	}
	if err := tt.Click("Check for Updates"); err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("expected OnCheckForUpdates callback")
	}
	assertReactiveClean(t, tt)
}

func TestGuideWindow(t *testing.T) {
	cfg := openMemConfig(t)
	gw := NewGuideWindow(cfg)
	finished := false
	gw.OnFinish = func() { finished = true }

	tt := ui.NewTester(gw.View, 580, 440)
	t.Cleanup(tt.Close)

	if !tt.HasText("Welcome to BeePlayer") {
		t.Fatalf("expected page 1 title, got %v", tt.Texts())
	}
	for i := 0; i < gw.PageCount()-1; i++ {
		if err := tt.Click("Next"); err != nil {
			t.Fatalf("Click Next on page %d: %v", i, err)
		}
	}
	if gw.PageIndex() != gw.PageCount()-1 {
		t.Fatalf("PageIndex = %d, want %d", gw.PageIndex(), gw.PageCount()-1)
	}
	if err := tt.Click("Get Started"); err != nil {
		t.Fatalf("Click Get Started: %v", err)
	}
	if !finished {
		t.Fatal("expected OnFinish callback")
	}
	assertReactiveClean(t, tt)
}
