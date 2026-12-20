package windows

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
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

func assertPixelNear(t *testing.T, name string, got, want color.NRGBA, tol uint8) {
	t.Helper()
	diff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol {
		t.Errorf("%s pixel = rgb(%d,%d,%d), want rgb(%d,%d,%d) (±%d)", name, got.R, got.G, got.B, want.R, want.G, want.B, tol)
	}
}

func TestInitialWindowThemeSyncAndLightDark(t *testing.T) {
	cfg := openMemConfig(t)
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}

	entries := []model.HistoryEntry{
		{URL: "/movies/Sci-Fi/Dune.Part.Two.4K.mkv", Name: "Dune.Part.Two.4K.mkv", Date: time.Now(), Duration: 166 * time.Minute, Progress: 62 * time.Minute},
		{URL: "/movies/Cinema/Arrival.mkv", Name: "Arrival.mkv", Date: time.Now().Add(-time.Hour), Duration: 116 * time.Minute, Progress: 24 * time.Minute},
		{URL: "/music/Soundtrack/Interstellar.flac", Name: "Interstellar.flac", Date: time.Now().Add(-2 * time.Hour), Duration: 4 * time.Minute, Progress: 90 * time.Second},
		{URL: "https://streams.beeplayer.org/live/demo.m3u8", Name: "BeePlayer Demo Live", Date: time.Now().Add(-3 * time.Hour), IsNetwork: true},
		{URL: "/movies/Shorts/BigBuckBunny.mp4", Name: "BigBuckBunny.mp4", Date: time.Now().Add(-4 * time.Hour), Duration: 10 * time.Minute},
		{URL: "/movies/Archive/BladeRunner2049.mkv", Name: "BladeRunner2049.mkv", Date: time.Now().Add(-5 * time.Hour), Duration: 164 * time.Minute, Progress: 140 * time.Minute},
	}
	for i := len(entries) - 1; i >= 0; i-- {
		_ = hist.Add(entries[i])
	}

	// Synthetic warm-gradient poster for the first card so both poster and placeholder cards are verified.
	makePoster := func() model.Thumbnail {
		const pw, ph = 160, 90
		rgba := make([]byte, pw*ph*4)
		for y := 0; y < ph; y++ {
			for x := 0; x < pw; x++ {
				idx := (y*pw + x) * 4
				rgba[idx] = uint8(36 + x*140/pw)
				rgba[idx+1] = uint8(44 + y*110/ph)
				rgba[idx+2] = uint8(64 + (pw-x)*90/pw)
				rgba[idx+3] = 255
			}
		}
		return model.Thumbnail{Width: pw, Height: ph, RGBA: rgba}
	}

	win := NewInitialWindow(cfg, hist, beeui.AppActions{}, "1.0.0")
	win.PosterLoader = func(_ context.Context, entry model.HistoryEntry) (model.Thumbnail, bool) {
		if entry.Name == "Dune.Part.Two.4K.mkv" {
			return makePoster(), true
		}
		return model.Thumbnail{}, false
	}

	if got := windowButtonsTheme(config.ThemeDark); got != mygo.ThemeDark {
		t.Fatalf("windowButtonsTheme(Dark) = %q, want %q", got, mygo.ThemeDark)
	}
	if got := windowButtonsTheme(config.ThemeLight); got != mygo.ThemeLight {
		t.Fatalf("windowButtonsTheme(Light) = %q, want %q", got, mygo.ThemeLight)
	}
	if got := windowButtonsTheme(config.ThemeSystem); got != mygo.ThemeSystem {
		t.Fatalf("windowButtonsTheme(System) = %q, want %q", got, mygo.ThemeSystem)
	}

	// Start in explicit Dark preference while OS is Light.
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeDark); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(win.View, 760, 480)
	t.Cleanup(tt.Close)
	tt.SetScale(2)
	tt.SetDark(false) // OS in Light mode
	tt.Frame()
	// Wait briefly for the synthetic poster goroutine to finish and flush into the view.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if bmp, ok := win.peekPoster("/movies/Sci-Fi/Dune.Part.Two.4K.mkv"); ok && bmp != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	lightSidebar := color.NRGBA{R: 0xFA, G: 0xFA, B: 0xFA, A: 0xFF}
	lightCanvas := color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	darkSidebar := color.NRGBA{R: 0x12, G: 0x12, B: 0x12, A: 0xFF}
	darkCanvas := color.NRGBA{R: 0x0A, G: 0x0A, B: 0x0A, A: 0xFF}

	sample := func(img image.Image, dipX, dipY int) color.NRGBA {
		return color.NRGBAModel.Convert(img.At(dipX*2, dipY*2)).(color.NRGBA)
	}
	checkThemePixels := func(label string, expectDark bool) *image.RGBA {
		t.Helper()
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		img := tt.Image()
		if img == nil {
			t.Fatalf("[%s] nil rendered image", label)
		}
		wantSidebar, wantCanvas := lightSidebar, lightCanvas
		if expectDark {
			wantSidebar, wantCanvas = darkSidebar, darkCanvas
		}
		// (24, 24) is inside the 208px full-height left sidebar rail; (740, 24) is on the right canvas edge.
		assertPixelNear(t, label+".sidebar", sample(img, 24, 24), wantSidebar, 2)
		assertPixelNear(t, label+".canvas", sample(img, 740, 24), wantCanvas, 2)
		return img
	}

	dumpDir := os.Getenv("BEEPLAYER_DUMP_WELCOME_PREVIEW_DIR")
	dumpPNG := func(name string, img image.Image) {
		if dumpDir == "" || img == nil {
			return
		}
		_ = os.MkdirAll(dumpDir, 0o755)
		f, err := os.Create(filepath.Join(dumpDir, name+".png"))
		if err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}

	// 1. Dark preference overrides Light OS appearance.
	darkImg := checkThemePixels("dark-over-light-os", true)
	dumpPNG("welcome_dark_grid", darkImg)

	// 2. Live switch to Light preference while Welcome window stays open.
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
		t.Fatal(err)
	}
	lightImg := checkThemePixels("live-switch-light", false)
	dumpPNG("welcome_light_grid", lightImg)

	// Explicit Light must stay Light even if OS turns Dark.
	tt.SetDark(true)
	checkThemePixels("light-over-dark-os", false)

	// 3. Live switch to System preference follows OS Dark mode immediately.
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeSystem); err != nil {
		t.Fatal(err)
	}
	checkThemePixels("system-follows-os-dark", true)

	// Live OS transition Dark -> Light updates Welcome immediately in System mode.
	tt.SetDark(false)
	checkThemePixels("system-follows-os-light", false)

	// 4. Live switch back to Dark preference.
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeDark); err != nil {
		t.Fatal(err)
	}
	checkThemePixels("live-switch-back-dark", true)

	// Also preview empty states and hovered card when dumping previews.
	if dumpDir != "" {
		if rect, ok := tt.Find("Arrival.mkv"); ok {
			tt.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			dumpPNG("welcome_dark_hover", tt.Image())

			_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			dumpPNG("welcome_light_hover", tt.Image())
		}

		emptyHist, _ := config.OpenHistoryStore("")
		emptyWin := NewInitialWindow(cfg, emptyHist, beeui.AppActions{}, "1.0.0")
		ttEmpty := ui.NewTester(emptyWin.View, 760, 480)
		ttEmpty.SetScale(2)
		_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)
		ttEmpty.Frame()
		ttEmpty.Advance(200 * time.Millisecond)
		ttEmpty.Frame()
		dumpPNG("welcome_dark_empty", ttEmpty.Image())

		_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)
		ttEmpty.Frame()
		ttEmpty.Advance(200 * time.Millisecond)
		ttEmpty.Frame()
		dumpPNG("welcome_light_empty", ttEmpty.Image())
		ttEmpty.Close()
	}

	assertReactiveClean(t, tt)
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("unexpected store writes: %v", sw)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects: %v", se)
	}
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

	if !tt.HasText("BeePlayer") || !tt.HasText("MPL-2.0") || !tt.HasText("1.0.0-beta") {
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

func TestAuxiliaryWindowsLiveLocaleSwitching(t *testing.T) {
	cfg := openMemConfig(t)

	// 1. InitialWindow (Welcome)
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	iw := NewInitialWindow(cfg, hist, beeui.AppActions{}, "1.0.0")
	ttInit := ui.NewTester(iw.View, 760, 480)
	t.Cleanup(ttInit.Close)
	for _, tc := range []struct {
		locale string
		drop   string
	}{
		{"en", "Drop files to play"},
		{"zh-Hans", "拖放文件到此处以播放"},
		{"ja", "ファイルをドロップして再生"},
		{"ko", "재생할 파일을 여기에 드롭하세요"},
	} {
		ttInit.SetLocale(tc.locale)
		ttInit.Frame()
		if !ttInit.HasText(tc.drop) {
			t.Fatalf("InitialWindow locale %s: expected %q, got %v", tc.locale, tc.drop, ttInit.Texts())
		}
	}
	assertReactiveClean(t, ttInit)

	// 2. AboutWindow
	aw := NewAboutWindow(cfg, "1.0.0", "dev")
	ttAbout := ui.NewTester(aw.View, 460, 420)
	t.Cleanup(ttAbout.Close)
	for _, tc := range []struct {
		locale  string
		credits string
	}{
		{"en", "Credits"},
		{"zh-Hans", "致谢"},
		{"ja", "クレジット"},
		{"ko", "크레딧"},
	} {
		ttAbout.SetLocale(tc.locale)
		ttAbout.Frame()
		if !ttAbout.HasText(tc.credits) {
			t.Fatalf("AboutWindow locale %s: expected %q, got %v", tc.locale, tc.credits, ttAbout.Texts())
		}
	}
	assertReactiveClean(t, ttAbout)

	// 3. GuideWindow
	gw := NewGuideWindow(cfg)
	ttGuide := ui.NewTester(gw.View, 580, 440)
	t.Cleanup(ttGuide.Close)
	for _, tc := range []struct {
		locale string
		title  string
	}{
		{"en", "Welcome to BeePlayer"},
		{"zh-Hans", "欢迎使用 BeePlayer"},
		{"ja", "BeePlayer へようこそ"},
		{"ko", "BeePlayer에 오신 것을 환영합니다"},
	} {
		ttGuide.SetLocale(tc.locale)
		ttGuide.Frame()
		if !ttGuide.HasText(tc.title) {
			t.Fatalf("GuideWindow locale %s: expected %q, got %v", tc.locale, tc.title, ttGuide.Texts())
		}
	}
	assertReactiveClean(t, ttGuide)
}
