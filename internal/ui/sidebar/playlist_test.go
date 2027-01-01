package sidebar

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func makeGradientPoster(w, h int, r1, g1, b1, r2, g2, b2 uint8) model.Thumbnail {
	rgba := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(1, h-1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(1, w-1))
			t := 0.65*tx + 0.35*ty
			off := (y*w + x) * 4
			rgba[off+0] = uint8(float64(r1)*(1-t) + float64(r2)*t)
			rgba[off+1] = uint8(float64(g1)*(1-t) + float64(g2)*t)
			rgba[off+2] = uint8(float64(b1)*(1-t) + float64(b2)*t)
			rgba[off+3] = 255
		}
	}
	return model.Thumbnail{Width: w, Height: h, RGBA: rgba}
}

func TestPlaylistCoversAndQuickOpenFolderActions(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/Season 1/ep01.mkv"
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/movies/Season 1/ep01.mkv", Title: "Episode 1: Opening", Duration: 1440, IsCurrent: true, IsPlaying: true},
			{Filename: "/movies/Season 2/ep02.mkv", Title: "Episode 2: Journey", Duration: 1580},
			{Filename: "https://example.com/live/stream.m3u8", Title: "Live Stream", IsNetwork: true},
		}
	})

	var revealed []string
	ctrl := New(core, cfg, nil, beeui.AppActions{
		ShowExternalFile: func(path string) {
			revealed = append(revealed, path)
		},
	})
	t.Cleanup(ctrl.Close)

	var loadCalls atomic.Int32
	ctrl.SetPlaylistPosterLoader(func(_ context.Context, item model.PlaylistItem) (model.Thumbnail, bool) {
		if item.IsNetwork {
			return model.Thumbnail{}, false
		}
		loadCalls.Add(1)
		return makeGradientPoster(96, 54, 30, 80, 160, 120, 40, 190), true
	})
	ctrl.Show(beeui.SidebarPlaylist)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)

	// Wait for covers to load for the two local items.
	waitForCondition(t, tt, 2*time.Second, func() bool {
		return loadCalls.Load() >= 2
	})
	tt.Frame()

	// Verify cover surfaces, duration pills, folder subtitle, and position summary render cleanly.
	if !tt.HasText("1 / 3") || !tt.HasText("Episode 1: Opening") || !tt.HasText("24:00") || !tt.HasText("#2 · Season 2") {
		t.Fatalf("missing expected redesigned playlist texts: %v", tt.Texts())
	}

	// 1. Clicking top toolbar "Open Containing Folder" reveals the active local file.
	if err := tt.Click("Open Containing Folder"); err != nil {
		t.Fatalf("click top Open Containing Folder: %v", err)
	}
	if len(revealed) != 1 || revealed[0] != "/movies/Season 1/ep01.mkv" {
		t.Fatalf("top toolbar revealed = %v, want [/movies/Season 1/ep01.mkv]", revealed)
	}

	// 2. Hovering Episode 2 reveals its per-item folder button; clicking reveals Episode 2's folder.
	if err := tt.Hover("Episode 2: Journey"); err != nil {
		t.Fatalf("hover Episode 2: %v", err)
	}
	if err := tt.Click("Open folder for ep02.mkv"); err != nil {
		t.Fatalf("click per-item open folder for ep02.mkv: %v", err)
	}
	if len(revealed) != 2 || revealed[1] != "/movies/Season 2/ep02.mkv" {
		t.Fatalf("per-item revealed = %v, want second entry /movies/Season 2/ep02.mkv", revealed)
	}

	// 3. Hovering a remote URL item does NOT render an open-folder button.
	if err := tt.Hover("Live Stream"); err != nil {
		t.Fatalf("hover Live Stream: %v", err)
	}
	if _, found := tt.Find("Open folder for stream.m3u8"); found {
		t.Fatal("did not expect per-item open folder button for remote stream URL")
	}

	// 4. Close and reopen sidebar: covers hit RAM cache synchronously with zero extra loader calls.
	beforeReopen := loadCalls.Load()
	ctrl.HideAll()
	tt.Advance(500 * time.Millisecond)
	ctrl.Show(beeui.SidebarPlaylist)
	tt.Frame()
	if loadCalls.Load() != beforeReopen {
		t.Fatalf("reopen triggered %d extra cover loads, want 0 (cached)", loadCalls.Load()-beforeReopen)
	}
	if img := tt.Image(); img == nil {
		t.Fatal("expected rendered playlist image")
	}

	// 5. Remote-only playlist disables top Open Containing Folder button cleanly.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL = "https://example.com/live/stream.m3u8"
		sn.Playlist = []model.PlaylistItem{
			{Filename: "https://example.com/live/stream.m3u8", Title: "Live Stream", IsNetwork: true, IsCurrent: true},
		}
	})
	tt.Frame()
	var foundDisabled bool
	for _, info := range tt.AccessAll() {
		if info.Name == "Open Containing Folder" && info.Disabled {
			foundDisabled = true
			break
		}
	}
	if !foundDisabled {
		t.Fatal("expected Open Containing Folder disabled for remote-only playlist")
	}
	_ = tt.Click("Open Containing Folder")
	if len(revealed) != 2 {
		t.Fatalf("clicking disabled Open Containing Folder still triggered reveal: %v", revealed)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestPlaylistBorderlessRailAlignmentAndCompactMode(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/Season 1/ep01.mkv"
		sn.PlaylistLoop = true
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/movies/Season 1/ep01.mkv", Title: "Episode 1", Duration: 1440, IsCurrent: true, IsPlaying: true},
			{Filename: "/music/track.flac", Title: "Night Drive", Artist: "Northwind", Duration: 243},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{
		OpenFileDialog:     func(bool) {},
		OpenURLWindow:      func(bool) {},
		SavePlaylistDialog: func(*player.Core) {},
		ShowExternalFile:   func(string) {},
	})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarPlaylist)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)

	// Verify Search input, first cover thumbnail, and footer "+ File" button share the exact left rail,
	// and top Folder button matches Search input height.
	searchRect, okSearch := tt.Find("Filter Playlist")
	folderRect, okFolder := tt.Find("Open Containing Folder")
	coverRect, okCover := tt.Find("Playlist Item Cover")
	addFileRect, okAddFile := tt.Find("Add File")
	if !okSearch || !okFolder || !okCover || !okAddFile {
		t.Fatalf("missing expected playlist elements: search=%v folder=%v cover=%v addFile=%v", okSearch, okFolder, okCover, okAddFile)
	}
	if folderRect.H != searchRect.H {
		t.Fatalf("folder button height = %.1f, want %.1f (matching search input)", folderRect.H, searchRect.H)
	}
	if coverRect.X != searchRect.X || addFileRect.X != searchRect.X {
		t.Fatalf("left rail mismatch: search.X=%.1f cover.X=%.1f addFile.X=%.1f", searchRect.X, coverRect.X, addFileRect.X)
	}

	// Verify active music item and empty state render cleanly without reactive hygiene issues.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Playlist[0].IsCurrent, sn.Playlist[0].IsPlaying = false, false
		sn.Playlist[1].IsCurrent, sn.Playlist[1].IsPlaying = true, true
	})
	tt.Frame()
	if !tt.HasText("Night Drive") || !tt.HasText("Northwind · 04:03") {
		t.Fatalf("missing active music item texts: %v", tt.Texts())
	}

	core.Info.Update(func(sn *player.Snapshot) {
		sn.Playlist = nil
	})
	tt.Frame()
	if !tt.HasText("Playlist is empty") {
		t.Fatalf("expected empty state text, got: %v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}

	// Verify compact mode (MiniPlayer drawer) aligns cleanly as well.
	snapSig := ui.NewSignalFunc(player.Snapshot{
		Playlist: []model.PlaylistItem{
			{Filename: "/music/01.flac", Title: "Moonlight Sonata", Artist: "Beethoven", Duration: 300, IsCurrent: true, IsPlaying: true},
			{Filename: "/music/02.flac", Title: "Clair de Lune", Artist: "Debussy", Duration: 280},
		},
	}, nil)
	compactTT := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#121214"))).Children(func() {
			RenderPlaylistPanel(nil, cfg, beeui.AppActions{}, snapSig, true)
		})
	}, 320, 280)
	t.Cleanup(compactTT.Close)
	cSearch, ok1 := compactTT.Find("Filter Playlist")
	cCover, ok2 := compactTT.Find("Playlist Item Cover")
	cAdd, ok3 := compactTT.Find("Add File")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("compact mode missing elements: search=%v cover=%v add=%v", ok1, ok2, ok3)
	}
	if cCover.X != cSearch.X || cAdd.X != cSearch.X {
		t.Fatalf("compact left rail mismatch: search.X=%.1f cover.X=%.1f add.X=%.1f", cSearch.X, cCover.X, cAdd.X)
	}
	if u := compactTT.Untracked(); len(u) > 0 {
		t.Errorf("compact untracked signal reads: %v", u)
	}
	if ow := compactTT.OwnedWrites(); len(ow) > 0 {
		t.Errorf("compact owned signal writes: %v", ow)
	}
}

func TestPlaylistProgressVisualizationsAndZeroCLSMutations(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/Northwind/ep02.mp4"
		sn.Duration = 600
		sn.Position = 300 // 50%
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/movies/Northwind/ep01.mp4", Title: "Episode 1", Duration: 1000, Progress: 1000, Watched: true},
			{Filename: "/movies/Northwind/ep02.mp4", Title: "Episode 2", Duration: 600, Progress: 300, IsCurrent: true, IsPlaying: true},
			{Filename: "/movies/Design/ep03.mp4", Title: "Episode 3", Duration: 0}, // duration probes later
		}
	})

	var posterLoads atomic.Int32
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetPlaylistPosterLoader(func(_ context.Context, _ model.PlaylistItem) (model.Thumbnail, bool) {
		posterLoads.Add(1)
		return makeGradientPoster(96, 54, 40, 100, 200, 20, 180, 160), true
	})
	ctrl.Show(beeui.SidebarPlaylist)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)
	tt.Advance(400 * time.Millisecond)

	waitForCondition(t, tt, 2*time.Second, func() bool {
		return posterLoads.Load() >= 3
	})
	tt.Frame()

	// Verify overall queue progress bar, watched label, and live active progress readout.
	if _, ok := tt.Find("Playlist Progress"); !ok {
		t.Fatal("expected top segmented Playlist Progress bar")
	}
	if !tt.HasText("50%") || !tt.HasText("#1 · Northwind · Watched") || !tt.HasText("#2 · 05:00 / 10:00 · 50%") {
		t.Fatalf("missing expected progress visualization texts: %v", tt.Texts())
	}

	ep2Before, ok := tt.Find("Episode 2")
	ep3Before, ok3 := tt.Find("Episode 3")
	if !ok || !ok3 {
		t.Fatalf("missing rows before updates: ok2=%v ok3=%v", ok, ok3)
	}

	// 1. Live playback progress advances AND async FFprobe delivers ep03's Duration:
	// neither event shifts row coordinates (zero CLS) nor triggers extra poster loads.
	loadsBefore := posterLoads.Load()
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Position = 420 // 70%
		sn.Playlist[2].Duration = 1800
		sn.Playlist[2].Progress = 450 // 25%
	})
	tt.Frame()
	if !tt.HasText("#2 · 07:00 / 10:00 · 70%") || !tt.HasText("#3 · Design · 25%") || !tt.HasText("30:00") {
		t.Fatalf("live reactive progress/duration update missing: %v", tt.Texts())
	}
	ep2After, _ := tt.Find("Episode 2")
	ep3After, _ := tt.Find("Episode 3")
	if ep2After.Y != ep2Before.Y || ep2After.H != ep2Before.H || ep3After.Y != ep3Before.Y || ep3After.H != ep3Before.H {
		t.Fatalf("CLS detected on progress/duration update: ep2 %+v->%+v ep3 %+v->%+v", ep2Before, ep2After, ep3Before, ep3After)
	}
	if posterLoads.Load() != loadsBefore {
		t.Fatalf("progress/duration update remounted covers: loads %d -> %d", loadsBefore, posterLoads.Load())
	}

	// 2. Inserting an earlier sibling shifts indices without remounting existing rows.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Playlist = append([]model.PlaylistItem{
			{Filename: "/movies/Northwind/ep00.mp4", Title: "Prologue", Duration: 300},
		}, sn.Playlist...)
	})
	tt.Frame()
	if !tt.HasText("#3 · 07:00 / 10:00 · 70%") || !tt.HasText("#4 · Design · 25%") {
		t.Fatalf("reactive index update after leading insert missing: %v", tt.Texts())
	}

	// 3. Zero idle timers & clean reactive hygiene even while playing.
	if timers := tt.Timers(); timers != 0 {
		t.Fatalf("expected 0 idle timers in playlist while playing, got %d", timers)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

type playlistPlayStubBackend struct {
	closed chan struct{}
	onSet  func(name string, value any)
}

func (b *playlistPlayStubBackend) Start() error                        { return nil }
func (b *playlistPlayStubBackend) Get(string, mpv.Format) (any, error) { return nil, nil }
func (b *playlistPlayStubBackend) Set(name string, _ mpv.Format, value any) error {
	if b.onSet != nil {
		b.onSet(name, value)
	}
	return nil
}
func (b *playlistPlayStubBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *playlistPlayStubBackend) Unobserve(uint64) error                   { return nil }
func (b *playlistPlayStubBackend) Command([]string, uint64, bool) error     { return nil }
func (b *playlistPlayStubBackend) CommandString(string) error               { return nil }
func (b *playlistPlayStubBackend) Poll(timeout time.Duration) (mpv.Event, error) {
	if timeout <= 0 {
		select {
		case <-b.closed:
			return mpv.Event{Type: mpv.EventShutdown}, nil
		default:
			return mpv.Event{}, nil
		}
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-t.C:
		return mpv.Event{}, nil
	}
}
func (b *playlistPlayStubBackend) Wake()                             { b.Close() }
func (b *playlistPlayStubBackend) AddHook(uint64, string, int) error { return nil }
func (b *playlistPlayStubBackend) ContinueHook(uint64) error         { return nil }
func (b *playlistPlayStubBackend) Close() {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
}

func TestPlaylistHoverPlayButtonAndToolbarParity(t *testing.T) {
	cfg := openTestConfig(t)
	var playlistPosCalls []int64
	var pauseCalls []bool
	backend := &playlistPlayStubBackend{
		closed: make(chan struct{}),
		onSet: func(name string, value any) {
			switch name {
			case "playlist-pos":
				if v, ok := value.(int64); ok {
					playlistPosCalls = append(playlistPosCalls, v)
				}
			case "pause":
				if v, ok := value.(bool); ok {
					pauseCalls = append(pauseCalls, v)
				}
			}
		},
	}
	mpvCtrl := mpv.NewController(backend)
	if err := mpvCtrl.Start(); err != nil {
		t.Fatalf("start stub mpv: %v", err)
	}
	t.Cleanup(mpvCtrl.Shutdown)

	core := player.NewCore(1, player.CoreDeps{MPV: mpvCtrl})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePaused
		sn.CurrentURL = "/movies/ep01.mkv"
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/movies/ep01.mkv", Title: "Episode 1", Duration: 1200, IsCurrent: true, IsPlaying: true},
			{Filename: "/movies/ep02.mkv", Title: "Episode 2", Duration: 1500},
			{Filename: "https://example.com/live/stream.m3u8", Title: "Live Stream", IsNetwork: true},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarPlaylist)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)
	tt.Advance(400 * time.Millisecond)

	// 1. Verify top search input & right button match Transcript tab's 36px toolbar height.
	searchRect, okSearch := tt.Find("Filter Playlist")
	folderRect, okFolder := tt.Find("Open Containing Folder")
	if !okSearch || !okFolder {
		t.Fatalf("missing toolbar controls: search=%v folder=%v", okSearch, okFolder)
	}
	if searchRect.H != 36 || folderRect.H != 36 || folderRect.W != 36 {
		t.Fatalf("toolbar control sizes = search:%+v folder:%+v, want 36px height matching Transcript", searchRect, folderRect)
	}

	// 2. Hovering Episode 2 reveals Play button; clicking switches to index 1 and unpauses playback.
	if err := tt.Hover("Episode 2"); err != nil {
		t.Fatalf("hover Episode 2: %v", err)
	}
	if err := tt.Click("Play ep02.mkv"); err != nil {
		t.Fatalf("click Play ep02.mkv: %v", err)
	}
	if len(playlistPosCalls) != 1 || playlistPosCalls[0] != 1 {
		t.Fatalf("playlist-pos calls = %v, want [1]", playlistPosCalls)
	}
	if len(pauseCalls) != 1 || pauseCalls[0] != false {
		t.Fatalf("pause calls = %v, want [false] (resume playback)", pauseCalls)
	}

	// 3. Hovering currently paused Episode 1 and clicking Play resumes without changing playlist-pos.
	if err := tt.Hover("Episode 1"); err != nil {
		t.Fatalf("hover Episode 1: %v", err)
	}
	if err := tt.Click("Play ep01.mkv"); err != nil {
		t.Fatalf("click Play ep01.mkv: %v", err)
	}
	if len(playlistPosCalls) != 1 {
		t.Fatalf("clicking Play on current item changed playlist-pos: %v", playlistPosCalls)
	}
	if len(pauseCalls) != 2 || pauseCalls[1] != false {
		t.Fatalf("pause calls after playing current paused item = %v, want [false, false]", pauseCalls)
	}

	// 4. Hovering remote stream shows Play button (while hiding Open Folder).
	if err := tt.Hover("Live Stream"); err != nil {
		t.Fatalf("hover Live Stream: %v", err)
	}
	if _, ok := tt.Find("Play stream.m3u8"); !ok {
		t.Fatal("expected Play button on hovered remote stream row")
	}
	if _, found := tt.Find("Open folder for stream.m3u8"); found {
		t.Fatal("did not expect Open folder button on remote stream row")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestPlaylistVisualSnapshotDump(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_PLAYLIST_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_PLAYLIST_DIR to export playlist visual verification PNGs")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	savePNG := func(name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	prevLoc := i18n.Locale()
	t.Cleanup(func() { i18n.ApplyLocale(prevLoc) })

	for _, tc := range []struct {
		locale string
		file   string
	}{
		{"zh-Hans", "playlist-zh-dark.png"},
		{"en", "playlist-en-dark.png"},
	} {
		i18n.ApplyLocale(tc.locale)
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "/Users/demo/Movies/Northwind/02-onboarding.mp4"
			sn.Duration = 612
			sn.Position = 294 // ~48% live progress
			sn.PlaylistLoop = true
			sn.Playlist = []model.PlaylistItem{
				{Filename: "/Users/demo/Movies/Northwind/01-intro.mp4", Title: "Product Interview: Finding the Right Moment in Long Recordings", Duration: 1445, Progress: 1445, Watched: true},
				{Filename: "/Users/demo/Movies/Northwind/02-onboarding.mp4", Title: "How We Cut Onboarding Time by 40% With Local Search", Duration: 612, Progress: 294, IsCurrent: true, IsPlaying: true},
				{Filename: "/Users/demo/Movies/Design/03-systems.mp4", Title: "Design Systems at Scale — Typography & Motion", Duration: 2815, Progress: 985},
				{Filename: "/Users/demo/Music/LoFi/04-night-drive.flac", Title: "Night Drive (Remastered)", Artist: "Northwind Audio", Duration: 243},
				{Filename: "https://media.example.org/streams/keynote.m3u8", Title: "Spring Keynote Live Replay", IsNetwork: true, Duration: 3720},
			}
		})

		ctrl := New(core, cfg, nil, beeui.AppActions{
			OpenFileDialog:     func(bool) {},
			OpenURLWindow:      func(bool) {},
			SavePlaylistDialog: func(*player.Core) {},
			ShowExternalFile:   func(string) {},
		})
		t.Cleanup(ctrl.Close)
		ctrl.SetTrailingWidth(360)
		ctrl.SetPlaylistPosterLoader(func(_ context.Context, item model.PlaylistItem) (model.Thumbnail, bool) {
			switch filepath.Base(item.Filename) {
			case "01-intro.mp4":
				return makeGradientPoster(160, 90, 28, 78, 168, 18, 160, 195), true
			case "02-onboarding.mp4":
				return makeGradientPoster(160, 90, 145, 58, 165, 232, 108, 72), true
			case "03-systems.mp4":
				return makeGradientPoster(160, 90, 24, 128, 96, 15, 62, 118), true
			case "04-night-drive.flac":
				return makeGradientPoster(160, 90, 195, 115, 36, 92, 34, 108), true
			default:
				return model.Thumbnail{}, false
			}
		})
		ctrl.Show(beeui.SidebarPlaylist)

		tt := ui.NewTesterWith(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0)), s.Align(s.Stretch)).Children(func() {
				ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.Hex("#141518")))
				ctrl.RenderTrailing()
			})
		}, 900, 640, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 38})

		tt.Advance(300 * time.Millisecond)
		// Hover item 2 so the floating Open Folder + Remove action pill is visible in the shot.
		_ = tt.Hover("How We Cut Onboarding Time by 40% With Local Search")
		tt.Frame()
		savePNG(tc.file, tt)

		if tc.locale == "en" {
			// Click item 3 (selected non-playing) and focus search to inspect selection + focus states.
			_ = tt.Click("Design Systems at Scale — Typography & Motion")
			_ = tt.Click("Filter Playlist")
			tt.Frame()
			savePNG("playlist-selected-search-dark.png", tt)

			// Clear items to inspect empty state.
			core.Info.Update(func(sn *player.Snapshot) {
				sn.Playlist = nil
				sn.CurrentURL = ""
			})
			tt.Frame()
			savePNG("playlist-empty-dark.png", tt)
		}
	}

	// Compact mode snapshot (as rendered in MiniPlayer Playlist Drawer).
	i18n.ApplyLocale("en")
	compactCfg := openTestConfig(t)
	compactSnap := ui.NewSignalFunc(player.Snapshot{
		State:        model.StatePlaying,
		Duration:     243,
		Position:     112,
		PlaylistLoop: true,
		Playlist: []model.PlaylistItem{
			{Filename: "/music/01.flac", Title: "Moonlight Sonata", Artist: "Beethoven", Duration: 300, Progress: 300, Watched: true},
			{Filename: "/music/02.flac", Title: "Night Drive (Remastered)", Artist: "Northwind Audio", Duration: 243, Progress: 112, IsCurrent: true, IsPlaying: true},
			{Filename: "/movies/03.mp4", Title: "Spring Keynote Replay", Duration: 1840, Progress: 644},
		},
	}, nil)
	compactTT := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#121214"))).Children(func() {
			RenderPlaylistPanel(nil, compactCfg, beeui.AppActions{}, compactSnap, true)
		})
	}, 320, 290, ui.TesterOptions{Dark: true})
	t.Cleanup(compactTT.Close)
	_ = compactTT.Hover("Night Drive (Remastered)")
	compactTT.Frame()
	savePNG("playlist-compact-dark.png", compactTT)
}

func TestPlaylistScrapedSeriesMetadataAndArtwork(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "http://127.0.0.1:4321/stream/tok/S01E02.mkv"
		sn.Duration = 3300
		sn.Position = 900
		sn.Playlist = []model.PlaylistItem{
			{
				Filename:   "beeplayer-file:ep-1",
				Title:      "S01E01 · Good News About Hell",
				Subtitle:   "Severance",
				ArtworkKey: "still-1",
				IsNetwork:  true,
				Duration:   3420,
				Progress:   3420,
				Watched:    true,
			},
			{
				Filename:   "beeplayer-file:ep-2",
				Title:      "S01E02 · Half Loop",
				Subtitle:   "Severance",
				ArtworkKey: "still-2",
				IsCurrent:  true,
				IsPlaying:  true,
				IsNetwork:  true,
				Duration:   3300,
				Progress:   900,
			},
		}
	})

	img := image.NewRGBA(image.Rect(0, 0, 16, 9))
	for y := 0; y < 9; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var loadedKeys atomic.Int32
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetPlaylistArtworkLoader(func(_ context.Context, key string) ([]byte, error) {
		if key == "still-1" || key == "still-2" {
			loadedKeys.Add(1)
			return pngBytes, nil
		}
		return nil, os.ErrNotExist
	})
	ctrl.Show(beeui.SidebarPlaylist)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)
	tt.Advance(350 * time.Millisecond)

	waitForCondition(t, tt, 2*time.Second, func() bool {
		return loadedKeys.Load() >= 2
	})
	tt.Frame()

	if !tt.HasText("S01E01 · Good News About Hell") || !tt.HasText("S01E02 · Half Loop") {
		t.Fatalf("missing scraped episode titles in playlist: %v", tt.Texts())
	}
	if !tt.HasText("· Severance") {
		t.Fatalf("missing series header label in playlist: %v", tt.Texts())
	}
}

func TestPlaylistLocalizedSeasonEpisodeDisplayAndFilter(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "beeplayer-vfs:?catalog=1&path=ep-1"
		sn.Playlist = []model.PlaylistItem{
			{
				Filename:  "beeplayer-vfs:?catalog=1&path=ep-1",
				Title:     "S01E01 · 第01集",
				Subtitle:  "怪奇物语",
				IsCurrent: true,
				IsPlaying: true,
			},
			{
				Filename: "beeplayer-vfs:?catalog=1&path=ep-2",
				Title:    "S01E02 · Chapter Two",
				Subtitle: "怪奇物语",
			},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarPlaylist)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)
	tt.SetLocale(i18n.LangChineseSimplified)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.Frame()

	if !tt.HasText("第1季 第1集") || !tt.HasText("第1季 第2集 · Chapter Two") {
		t.Fatalf("expected localized season/episode titles in playlist, got: %v", tt.Texts())
	}
	if tt.HasText("S01E01 · 第01集") {
		t.Fatalf("unexpected raw duplicate S01E01 · 第01集 in zh-Hans playlist: %v", tt.Texts())
	}

	items := core.Info.Snapshot().Playlist
	if got := FilterPlaylistItems(items, "第1季 第2集"); len(got) != 1 || got[0].Index != 1 {
		t.Fatalf("FilterPlaylistItems(localized) = %+v, want index 1", got)
	}
	if got := FilterPlaylistItems(items, "S01E02"); len(got) != 1 || got[0].Index != 1 {
		t.Fatalf("FilterPlaylistItems(S01E02) = %+v, want index 1", got)
	}
}

func TestPlaylistCoverKeepsOldImageUntilArtworkKeyReplacement(t *testing.T) {
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	update := func(key string) {
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "/movies/s01e01.mkv"
			sn.Playlist = []model.PlaylistItem{{
				Filename: sn.CurrentURL, Title: "Episode One", ArtworkKey: key, IsPlaying: true, IsCurrent: true,
			}}
		})
	}
	update("old")
	started, release := make(chan struct{}, 1), make(chan struct{})
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetPlaylistPosterLoader(func(ctx context.Context, it model.PlaylistItem) (model.Thumbnail, bool) {
		if it.ArtworkKey == "old" {
			return makeGradientPoster(96, 54, 15, 220, 35, 15, 220, 35), true
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return makeGradientPoster(96, 54, 15, 30, 235, 15, 30, 235), true
		case <-ctx.Done():
			return model.Thumbnail{}, false
		}
	})
	ctrl.Show(beeui.SidebarPlaylist)
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Grow(1))
			ctrl.RenderTrailing()
		})
	}, 960, 620)
	t.Cleanup(tt.Close)
	sample := func() color.RGBA {
		rect, ok := tt.Find("Playlist Item Cover")
		if !ok {
			return color.RGBA{}
		}
		return tt.Image().RGBAAt(int(rect.X+rect.W/3), int(rect.Y+rect.H/3))
	}
	waitForCondition(t, tt, 2*time.Second, func() bool { return sample().G > 160 })
	update("new")
	waitForCondition(t, tt, 2*time.Second, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	if got := sample(); got.G < 160 {
		t.Errorf("playlist cover disappeared before replacement loaded: %v", got)
	}
	close(release)
	waitForCondition(t, tt, 2*time.Second, func() bool { return sample().B > 160 })
}
