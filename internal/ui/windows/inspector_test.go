package windows

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func assertInspectorReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	assertReactiveClean(t, tt)
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func newPopulatedInspectorCore(t *testing.T) (*player.Core, *config.Store) {
	t.Helper()
	cfg := openMemConfig(t)
	// Force Light theme preference in config as well to prove Inspector stays Dark Cinema HUD.
	_ = cfg.Set(config.KeyThemeMaterial, int(config.ThemeLight))

	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/Users/demo/Videos/Sample-Walkthrough-2026-10-03.mp4"
		sn.MediaTitle = "Sample-Walkthrough-2026-10-03.mp4"
		sn.FileFormat = "mov,mp4,m4a,3gp,3g2,mj2"
		sn.FileSize = 104260895
		sn.Duration = 18.4
		sn.Position = 6.2
		sn.Speed = 1.0
		sn.VideoWidth = 3840
		sn.VideoHeight = 2160
		sn.VideoAspect = 16.0 / 9.0
		sn.VideoCodec = "h264"
		sn.AudioCodec = "aac"
		sn.FPS = 60.0
		sn.EstimatedFPS = 59.94
		sn.AVSync = 0.002
		sn.DroppedFrames = 2
		sn.HWDecCurrent = "videotoolbox"
		sn.VideoBitrate = 44200000
		sn.AudioBitrate = 192000
		sn.SampleRate = 48000
		sn.Channels = "stereo"
		sn.DemuxCacheDuration = 12.4
		sn.WatchLaterHash = player.ComputeWatchLaterHash(sn.CurrentURL, false)
		sn.VideoTracks = []model.Track{
			{
				ID:           1,
				Type:         model.TrackVideo,
				Title:        "Main Cinema Track",
				Codec:        "h264",
				DecoderDesc:  "H.264 / AVC / MPEG-4 AVC / MPEG-4 part 10",
				Selected:     true,
				Default:      true,
				DemuxW:       3840,
				DemuxH:       2160,
				DemuxFPS:     60.0,
				DemuxBitrate: 44200000,
			},
		}
		sn.AudioTracks = []model.Track{
			{
				ID:              1,
				Type:            model.TrackAudio,
				Title:           "Stereo Master",
				Lang:            "en",
				Codec:           "aac",
				DecoderDesc:     "AAC (Advanced Audio Coding)",
				Selected:        true,
				Default:         true,
				DemuxSampleRate: 48000,
				DemuxChannels:   "stereo",
				DemuxBitrate:    192000,
			},
		}
		sn.SubTracks = []model.Track{
			{
				ID:       1,
				Type:     model.TrackSub,
				Title:    "Chinese (Simplified)",
				Lang:     "zh",
				Codec:    "subrip",
				Forced:   true,
				External: true,
			},
		}
	})
	return core, cfg
}

func enrichInspectorSnapshot(sn *player.InspectorSnapshot) {
	sn.Demuxer = "lavf"
	sn.MPVVersion = "mpv v0.39.0"
	sn.FFmpegVersion = "7.1.1"
	sn.VideoDecoder = "H.264 / AVC / MPEG-4 AVC"
	sn.VideoOutput = "libmpv"
	sn.AudioDecoder = "AAC (Advanced Audio Coding)"
	sn.AudioOutput = "coreaudio"
	sn.AudioDevice = "coreaudio/BuiltInSpeakerDevice"
	sn.AudioDeviceDesc = "MacBook Pro Speakers"
	sn.VideoOutWidth = 1920
	sn.VideoOutHeight = 1080
	sn.VideoOutAspect = 16.0 / 9.0
	sn.PixelFormat = "videotoolbox"
	sn.HardwarePixelFormat = "p010"
	sn.VideoOutPixelFormat = "nv12"
	sn.VideoBitDepth = player.InferPixelFormatBitDepth(sn.PixelFormat, sn.HardwarePixelFormat)
	sn.Primaries = "bt.2020"
	sn.Transfer = "pq"
	sn.ColorMatrix = "bt.2020-ncl"
	sn.ColorLevels = "limited"
	sn.SignalPeak = 2.4
	sn.VideoOutPrimaries = "bt.2020"
	sn.VideoOutTransfer = "pq"
	sn.AudioFormat = "fltp"
	sn.AudioOutFormat = "float"
	sn.AudioOutSampleRate = 48000
	sn.AudioOutChannels = "stereo"
	sn.AudioChannelCount = 2
	sn.AudioOutChannelCount = 2
	sn.DisplayFPS = 120.0
	sn.EstimatedDisplayFPS = 120.0
	sn.CacheBytes = 16 * 1024 * 1024
	sn.CacheSpeed = 2 * 1024 * 1024
	sn.Metadata = map[string]string{
		"encoder":       "Lavf62.6.103",
		"description":   "Cinema Reference Mastering Sample",
		"creation_time": "2026-10-03T09:58:00Z",
	}
}

func TestInspectorVibrantGlassAndDarkFallbackInLightOSMode(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)

	sn := insp.snap.Peek()
	enrichInspectorSnapshot(&sn)
	insp.snap.Set(sn)

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 36, Left: 72, Bottom: 28})
	tt.Frame()

	// Non-vibrant fallback (headless / Linux): deep dark frosted obsidian near rgba(18,18,22,0.94),
	// never blinding white macOS Light Mode background.
	imgFallback := tt.Image()
	if imgFallback == nil {
		t.Fatal("expected rendered RGBA image")
	}
	samplePts := [][2]int{
		{8, 8},
		{imgFallback.Bounds().Dx() - 8, 8},
		{6, imgFallback.Bounds().Dy() / 2},
		{imgFallback.Bounds().Dx() - 6, imgFallback.Bounds().Dy() - 8},
	}
	for _, pt := range samplePts {
		c := imgFallback.RGBAAt(pt[0], pt[1])
		if c.R > 36 || c.G > 36 || c.B > 42 || c.A < 220 {
			t.Fatalf("non-vibrant pixel (%d,%d) = rgba(%d,%d,%d,%d), expected dark frosted obsidian fallback",
				pt[0], pt[1], c.R, c.G, c.B, c.A)
		}
	}

	// Vibrant glass mode (macOS VibrancyGlass): root becomes transparent and outer shell paints
	// a dark translucent cinema tint wash (~0.52 alpha) so native glass shines through.
	tt.SetVibrancy(true)
	tt.Frame()
	imgVibrant := tt.Image()
	if imgVibrant == nil {
		t.Fatal("expected rendered RGBA image in vibrant mode")
	}
	edge := imgVibrant.RGBAAt(6, imgVibrant.Bounds().Dy()/2)
	if edge.A >= 200 || edge.A < 80 {
		t.Fatalf("vibrant side pixel = rgba(%d,%d,%d,%d), expected translucent dark cinema glass wash (alpha ~133)",
			edge.R, edge.G, edge.B, edge.A)
	}
	if edge.R > 32 || edge.G > 32 || edge.B > 38 {
		t.Fatalf("vibrant side pixel = rgba(%d,%d,%d,%d), expected dark cinema tint even in Light OS mode",
			edge.R, edge.G, edge.B, edge.A)
	}

	// Switch back to non-vibrant fallback and verify layout chrome.
	tt.SetVibrancy(false)
	tt.Frame()

	// Centered draggable titlebar header clears traffic lights cleanly.
	if !tt.HasText("Inspector") {
		t.Fatalf("expected centered Inspector title in header: %v", tt.Texts())
	}
	if !tt.DragRegionAt(ui.Point{X: 226, Y: 18}) {
		t.Fatal("expected top header band to be a draggable window region")
	}

	// Segmented glass tabs accessible as tablist with 5 equal tabs.
	if _, ok := tt.Find("Inspector Tabs"); !ok {
		t.Fatal("expected Inspector Tabs accessible tablist")
	}
	if !tt.Checked("General") {
		t.Fatal("expected General tab to be active initially")
	}

	// UpdateTitle must be safe when window is not open.
	insp.UpdateTitle()

	// Optional 2x Retina preview dump when INSPECTOR_PREVIEW_DIR is set (purely headless, zero windows).
	if dir := os.Getenv("INSPECTOR_PREVIEW_DIR"); dir != "" {
		tt.SetScale(2)
		tt.Frame()
		tabs := []struct {
			name string
			file string
		}{
			{"General", "inspector_preview_general.png"},
			{"Tracks", "inspector_preview_tracks.png"},
			{"Status", "inspector_preview_status.png"},
			{"Watch Later", "inspector_preview_watch_later.png"},
			{"System", "inspector_preview_system.png"},
		}
		for _, tab := range tabs {
			if err := tt.Click(tab.name); err != nil {
				t.Fatalf("click tab %s: %v", tab.name, err)
			}
			tt.Frame()
			outPath := filepath.Join(dir, tab.file)
			f, err := os.Create(outPath)
			if err != nil {
				t.Fatalf("create preview %s: %v", outPath, err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				_ = f.Close()
				t.Fatalf("encode preview %s: %v", outPath, err)
			}
			_ = f.Close()
		}
		// Also dump General tab in vibrant mode so translucent wash can be inspected.
		if err := tt.Click("General"); err != nil {
			t.Fatalf("click General tab: %v", err)
		}
		tt.SetVibrancy(true)
		tt.Frame()
		outPath := filepath.Join(dir, "inspector_preview_general_vibrant.png")
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create vibrant preview: %v", err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatalf("encode vibrant preview: %v", err)
		}
		_ = f.Close()
		tt.SetVibrancy(false)
		tt.Frame()
	}

	assertInspectorReactiveClean(t, tt)
}

func TestInspectorSegmentedTabsAndCompactGeneralDensity(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)

	sn := insp.snap.Peek()
	enrichInspectorSnapshot(&sn)
	insp.snap.Set(sn)

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)

	// Compact dot-separated hero strip + borderless HDR/HW flags + Pipeline + Container + Video/Audio In->Out.
	for _, want := range []string{
		"H264 · 3840×2160 · 10-bit · 60.00 fps · 00:18",
		"HDR", "VideoToolbox",
		"PIPELINE / FILTERS", "(1)", "lavf", "libmpv", "MacBook Pro Speakers (coreaudio)",
		"GENERAL / CONTAINER", "Lavf62.6.103", "Cinema Reference Mastering Sample",
		"VIDEO STREAM (IN → OUT)", "3840 × 2160 (16:9) → 1920 × 1080 (16:9)", "videotoolbox (p010), 10-bit → nv12",
		"AUDIO STREAM (IN → OUT)", "48000 Hz → 48000 Hz", "fltp → float", "stereo (2 ch) → stereo (2 ch)",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q on General tab, got texts: %v", want, tt.Texts())
		}
	}

	// Verify ultra-compact vertical density: on a 452x430 HUD, both Pipeline and General/Container
	// top rows fit comfortably in the first viewport (Title row appears well above bottom bar).
	if r, ok := tt.Find("Copy Path"); !ok || r.Y+r.H > 380 {
		t.Fatalf("expected Copy Path (Complete Path row) visible within compact 430px HUD viewport, rect=%+v ok=%v", r, ok)
	}

	// One-click ghost Copy button next to Path writes CurrentURL to clipboard.
	if err := tt.Click("Copy Path"); err != nil {
		t.Fatalf("click Copy Path: %v", err)
	}
	if got := tt.Clipboard(); got != sn.CurrentURL {
		t.Fatalf("clipboard = %q, want %q", got, sn.CurrentURL)
	}

	// Switch through all 5 segmented tabs (keeping Watch Later at index 3 and System at index 4).
	tabOrder := []string{"Tracks", "Status", "Watch Later", "System", "General"}
	wantIdx := []int{1, 2, 3, 4, 0}
	for i, name := range tabOrder {
		if err := tt.Click(name); err != nil {
			t.Fatalf("click %s tab: %v", name, err)
		}
		if insp.ActiveTab() != wantIdx[i] {
			t.Fatalf("ActiveTab() after clicking %s = %d, want %d", name, insp.ActiveTab(), wantIdx[i])
		}
		if !tt.Checked(name) {
			t.Fatalf("expected %s tab to be checked", name)
		}
	}

	assertInspectorReactiveClean(t, tt)
}

func TestInspectorSystemTabDiagnostics(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)

	sn := insp.snap.Peek()
	enrichInspectorSnapshot(&sn)
	insp.snap.Set(sn)
	insp.sysInfo.Set(player.InspectorSystemInfo{
		OS:          "darwin",
		OSVersion:   "15.2",
		Arch:        "arm64",
		CPU:         "Apple M3 Max",
		LogicalCPUs: 16,
		GPU:         "Apple M3 Max (40-core)",
		RAMBytes:    64 * 1024 * 1024 * 1024,
		GoVersion:   "go1.24.0",
		HeapAlloc:   24 * 1024 * 1024,
		SysMem:      96 * 1024 * 1024,
	})
	insp.SetActiveTab(4)

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)

	for _, want := range []string{
		"OS & RUNTIME", "macOS", "15.2", "arm64", "mpv v0.39.0", "7.1.1",
		"CPU", "Apple M3 Max", "16",
		"GPU & MEMORY", "Apple M3 Max (40-core)", "64.00 GiB", "24.00 MiB",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q on System tab, got texts: %v", want, tt.Texts())
		}
	}

	assertInspectorReactiveClean(t, tt)
}

func TestInspectorTracksSelectionAndEmptyState(t *testing.T) {
	// Empty state (no tracks)
	cfg := openMemConfig(t)
	emptyCore := player.NewCore(2, player.CoreDeps{})
	emptyInsp := NewInspectorWindow(emptyCore, cfg)
	t.Cleanup(emptyInsp.Close)
	emptyInsp.SetActiveTab(1)

	ttEmpty := ui.NewTesterWith(emptyInsp.View, 452, 400, ui.TesterOptions{Dark: false})
	t.Cleanup(ttEmpty.Close)
	if !ttEmpty.HasText("No media tracks loaded") {
		t.Fatalf("expected empty tracks message, got %v", ttEmpty.Texts())
	}
	assertInspectorReactiveClean(t, ttEmpty)

	// Populated tracks: compact borderless stream rows + Selected Stream KV grid
	core, cfg2 := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg2)
	t.Cleanup(insp.Close)
	insp.SetActiveTab(1)

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)

	for _, want := range []string{"MEDIA STREAMS", "3 streams", "VIDEO #1", "AUDIO #1", "SUBTITLE #1", "h264", "aac", "subrip", "SELECTED STREAM"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Tracks tab: %v", want, tt.Texts())
		}
	}

	// Verify compact 26px stream rows.
	tracks := inspectorAllTracks(insp.snap.Peek())
	videoLabel := formatTrackSelectLabel(tracks[0])
	if r, ok := tt.Find(videoLabel); !ok || r.H > 28 {
		t.Fatalf("expected compact <=28px track row for %q, got rect=%+v ok=%v", videoLabel, r, ok)
	}

	// Switch to Audio track by clicking its borderless stream row.
	audioLabel := formatTrackSelectLabel(tracks[1])
	if err := tt.Click(audioLabel); err != nil {
		t.Fatalf("click audio track row %q: %v", audioLabel, err)
	}
	if !tt.HasText("48000 Hz") || !tt.HasText("stereo") {
		t.Fatalf("expected audio track properties after selection, got %v", tt.Texts())
	}

	// Switch to Subtitle track to verify Forced/External flag labels.
	subLabel := formatTrackSelectLabel(tracks[2])
	if err := tt.Click(subLabel); err != nil {
		t.Fatalf("click subtitle track row %q: %v", subLabel, err)
	}
	if !tt.HasText("Forced") || !tt.HasText("External") {
		t.Fatalf("expected Forced and External flags on subtitle track, got %v", tt.Texts())
	}

	assertInspectorReactiveClean(t, tt)
}

func TestInspectorLivePollTelemetryUpdates(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)
	insp.SetActiveTab(2) // Status tab

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)

	for _, heading := range []string{"PLAYBACK & SYNC", "VIDEO PIPELINE", "CACHE & NETWORK"} {
		if !tt.HasText(heading) {
			t.Fatalf("expected Status section heading %q, got %v", heading, tt.Texts())
		}
	}
	if !tt.HasText("59.94 fps") || !tt.HasText("videotoolbox") {
		t.Fatalf("expected initial live telemetry, got %v", tt.Texts())
	}

	// Mutate core.Info and trigger PollOnce() to verify live UI update without warnings.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.EstimatedFPS = 23.976
		sn.AVSync = 0.064
		sn.DroppedFrames = 14
		sn.Speed = 1.5
		sn.DemuxCacheDuration = 28.75
	})
	insp.PollOnce()
	tt.Frame()

	for _, want := range []string{"23.98 fps", "+0.064 s", "14", "1.50x", "28.75 s"} {
		if !tt.HasText(want) {
			t.Fatalf("expected updated telemetry %q after PollOnce, got %v", want, tt.Texts())
		}
	}

	assertInspectorReactiveClean(t, tt)
}

func TestInspectorWatchLaterAddRemoveAndHashCopy(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)
	insp.SetActiveTab(3) // Watch Later tab

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)

	// Add a watched property via borderless text input + Add pill.
	if err := tt.Click("Property name"); err != nil {
		t.Fatalf("focus Property name input: %v", err)
	}
	tt.Type("volume")
	if err := tt.Click("Add"); err != nil {
		t.Fatalf("click Add button: %v", err)
	}
	tt.Frame()

	if !tt.HasText("volume") {
		t.Fatalf("expected watched property 'volume' in Watch Later tab, got %v", tt.Texts())
	}

	// Simulate live watched property value arriving in snapshot.
	sn := insp.snap.Peek()
	sn.Watched = map[string]string{"volume": "85.000000"}
	sn.WatchLaterContents = "start=6.200000\nvolume=85\n"
	insp.snap.Set(sn)
	tt.Frame()

	if !tt.HasText("85.000000") || !tt.HasText("start=6.200000") {
		t.Fatalf("expected watched value and saved resume state, got %v", tt.Texts())
	}

	// Remove watched property via × remove button.
	if err := tt.Click("Remove volume"); err != nil {
		t.Fatalf("click Remove volume: %v", err)
	}
	tt.Frame()

	if tt.HasText("85.000000") {
		t.Fatalf("expected watched property 'volume' removed, got %v", tt.Texts())
	}

	// Copy Watch Later MD5 hash button writes hash to clipboard.
	expectedHash := player.ComputeWatchLaterHash(core.Info.Snapshot().CurrentURL, false)
	if err := tt.Click("Copy MD5 Hash"); err != nil {
		t.Fatalf("click Copy MD5 Hash: %v", err)
	}
	if got := tt.Clipboard(); got != expectedHash {
		t.Fatalf("clipboard MD5 = %q, want %q", got, expectedHash)
	}

	assertInspectorReactiveClean(t, tt)
}

func TestFormatInspectorReportAndCopyToClipboardButton(t *testing.T) {
	core, cfg := newPopulatedInspectorCore(t)
	insp := NewInspectorWindow(core, cfg)
	t.Cleanup(insp.Close)

	sn := insp.snap.Peek()
	enrichInspectorSnapshot(&sn)
	insp.snap.Set(sn)

	sys := player.InspectorSystemInfo{
		OS:          "darwin",
		OSVersion:   "15.2",
		Arch:        "arm64",
		CPU:         "Apple M3 Max",
		LogicalCPUs: 16,
		GPU:         "Apple M3 Max",
		RAMBytes:    64 * 1024 * 1024 * 1024,
		GoVersion:   "go1.24.0",
		HeapAlloc:   16 * 1024 * 1024,
		SysMem:      64 * 1024 * 1024,
	}
	insp.sysInfo.Set(sys)

	report := FormatInspectorReport(sn, sys)
	for _, section := range []string{
		"[Pipeline]", "[Video]", "[Audio]", "[General]", "[Tracks]", "[Status]", "[System]",
		"(1) Demuxer", "(2) Video Decoder", "(4) Video Renderer", "(5) Audio Decoder", "(6) Audio Output",
		"videotoolbox (p010), 10-bit -> nv12",
		"3840 × 2160 (16:9) -> 1920 × 1080 (16:9)",
		"48000 Hz -> 48000 Hz",
		"fltp -> float",
		"stereo (2 ch) -> stereo (2 ch)",
		"Lavf62.6.103",
		"Apple M3 Max (16 logical CPUs)",
		"mpv v0.39.0",
	} {
		if !strings.Contains(report, section) {
			t.Fatalf("FormatInspectorReport missing %q:\n%s", section, report)
		}
	}

	var hookedReport string
	insp.onCopy = func(text string) { hookedReport = text }

	tt := ui.NewTesterWith(insp.View, 452, 430, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)

	if tt.HasText("Copied") {
		t.Fatal("did not expect Copied feedback before clicking Copy to Clipboard")
	}

	if err := tt.Click("Copy to Clipboard"); err != nil {
		t.Fatalf("click Copy to Clipboard: %v", err)
	}
	tt.Frame()

	if hookedReport != report {
		t.Fatalf("onCopy hook report mismatch:\ngot:\n%s\nwant:\n%s", hookedReport, report)
	}
	if tt.Clipboard() != report {
		t.Fatalf("clipboard report mismatch:\ngot:\n%s\nwant:\n%s", tt.Clipboard(), report)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("expected Copy to Clipboard button to flip to Copied, texts=%v", tt.Texts())
	}

	assertInspectorReactiveClean(t, tt)
}

func TestInferPixelFormatBitDepth(t *testing.T) {
	cases := []struct {
		pix, hw string
		want    int
	}{
		{"yuv420p", "", 8},
		{"nv12", "", 8},
		{"videotoolbox", "p010", 10},
		{"yuv420p10le", "", 10},
		{"yuv420p12", "", 12},
		{"p016", "", 16},
		{"videotoolbox", "", 0},
	}
	for _, tc := range cases {
		if got := player.InferPixelFormatBitDepth(tc.pix, tc.hw); got != tc.want {
			t.Errorf("InferPixelFormatBitDepth(%q, %q) = %d, want %d", tc.pix, tc.hw, got, tc.want)
		}
	}
}

func TestInspectorLiveLocaleSwitching(t *testing.T) {
	w := NewInspectorWindow(nil, openMemConfig(t))
	t.Cleanup(w.Close)
	tt := ui.NewTester(w.View, 630, 540)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale(i18n.LangEnglish)
	tt.Frame()

	tabs := []struct {
		key   string
		check string
	}{
		{"win.inspector.tab.general", "win.inspector.generalContainer"},
		{"win.inspector.tab.tracks", "win.inspector.noTracks"},
		{"win.inspector.tab.status", "win.inspector.playbackSync"},
		{"win.inspector.tab.watchLater", "win.inspector.watchedProps"},
		{"win.inspector.tab.system", "win.inspector.osRuntime"},
	}
	for _, locale := range []string{i18n.LangChineseSimplified, i18n.LangJapanese, i18n.LangKorean, i18n.LangEnglish} {
		selected := w.ActiveTab()
		tt.SetLocale(locale)
		tt.Frame()
		if w.ActiveTab() != selected {
			t.Fatalf("locale %s: selected Inspector tab changed", locale)
		}
		for _, key := range []string{"win.inspector.title", "common.copyToClipboard", "common.close"} {
			if want := i18n.In(locale, key); !tt.HasText(want) {
				t.Errorf("locale %s: Inspector missing %q", locale, want)
			}
		}
		for idx, tab := range tabs {
			if err := tt.Click(i18n.In(locale, tab.key)); err != nil {
				t.Fatalf("locale %s: click Inspector tab %s: %v", locale, tab.key, err)
			}
			tt.Frame()
			want := i18n.In(locale, tab.check)
			if w.ActiveTab() != idx || (!tt.HasText(want) && !tt.HasText(strings.ToUpper(want))) {
				t.Errorf("locale %s: tab %s did not show %q", locale, tab.key, want)
			}
		}
	}
	assertInspectorReactiveClean(t, tt)
}
