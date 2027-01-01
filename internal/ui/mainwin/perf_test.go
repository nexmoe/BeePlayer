package mainwin

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestMainWindowHiddenOSCInsulatesStructuralSubscribersOnPositionTicks(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	defer core.Shutdown()

	artwork := make([]byte, 256<<10)
	playlist := make([]model.PlaylistItem, 50)
	for i := range playlist {
		playlist[i] = model.PlaylistItem{Filename: "/media/ep.mkv", Title: "Episode", Duration: 3600}
	}
	chapters := []model.Chapter{
		{Index: 0, Title: "Opening", Time: 0},
		{Index: 1, Title: "Act 1", Time: 120},
		{Index: 2, Title: "Ending", Time: 3400},
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Title = "Movie"
		s.Duration = 3600
		s.Position = 10
		s.Artwork = artwork
		s.Playlist = playlist
		s.Chapters = chapters
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio}}
	})

	mw := New(core, cfg, nil, appuib.AppActions{})
	defer mw.Close()

	var structRuns atomic.Int32
	tester := ui.NewTester(func() {
		ui.Effect(func() {
			_ = mw.structSnapSig.Get()
			structRuns.Add(1)
		})
		mw.View()
	}, 1280, 720)
	defer tester.Close()

	mw.FadeOutControls()
	tester.Frame()
	beforeStruct := structRuns.Load()

	// Simulate 10 seconds of 10Hz playback position updates while OSC is hidden.
	for i := 1; i <= 100; i++ {
		snap := core.PlaybackView()
		snap.Position = 10 + float64(i)*0.1
		mw.snapSig.Set(snap)
	}
	tester.Frame()

	if got := structRuns.Load() - beforeStruct; got != 0 {
		t.Fatalf("expected 0 structural signal notifications across 100 position ticks, got %d", got)
	}

	// Revealing controls must immediately display the live position.
	mw.FadeInControls()
	tester.Frame()
	if got := mw.posSig.Peek(); got != 20.0 {
		t.Fatalf("expected synced position 20.0 on FadeInControls, got %.2f", got)
	}
}

func BenchmarkMainWindowPositionTicksHiddenOSC(b *testing.B) {
	cfg, err := config.OpenStore("")
	if err != nil {
		b.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	defer core.Shutdown()

	artwork := make([]byte, 512<<10)
	playlist := make([]model.PlaylistItem, 100)
	for i := range playlist {
		playlist[i] = model.PlaylistItem{Filename: "/media/ep.mkv", Title: "Episode", Duration: 3600}
	}
	chapters := make([]model.Chapter, 20)
	for i := range chapters {
		chapters[i] = model.Chapter{Index: i, Title: "Chapter", Time: float64(i * 180)}
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Title = "Movie"
		s.Duration = 3600
		s.Position = 10
		s.Artwork = artwork
		s.Playlist = playlist
		s.Chapters = chapters
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio}}
	})

	mw := New(core, cfg, nil, appuib.AppActions{})
	defer mw.Close()

	tester := ui.NewTester(mw.View, 1280, 720)
	defer tester.Close()
	mw.FadeOutControls()
	tester.Frame()

	pos := 10.0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pos += 0.1
		if pos > 3500 {
			pos = 10.0
		}
		snap := core.PlaybackView()
		snap.Position = pos
		mw.snapSig.Set(snap)
		tester.Frame()
	}
}

func BenchmarkMainWindowPositionTicksVisibleOSC(b *testing.B) {
	cfg, err := config.OpenStore("")
	if err != nil {
		b.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	defer core.Shutdown()

	artwork := make([]byte, 512<<10)
	playlist := make([]model.PlaylistItem, 100)
	for i := range playlist {
		playlist[i] = model.PlaylistItem{Filename: "/media/ep.mkv", Title: "Episode", Duration: 3600}
	}
	chapters := make([]model.Chapter, 20)
	for i := range chapters {
		chapters[i] = model.Chapter{Index: i, Title: "Chapter", Time: float64(i * 180)}
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Title = "Movie"
		s.Duration = 3600
		s.Position = 10
		s.Artwork = artwork
		s.Playlist = playlist
		s.Chapters = chapters
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio}}
	})

	mw := New(core, cfg, nil, appuib.AppActions{})
	defer mw.Close()

	tester := ui.NewTester(mw.View, 1280, 720)
	defer tester.Close()
	mw.FadeInControls()
	tester.Frame()

	pos := 10.0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pos += 0.1
		if pos > 3500 {
			pos = 10.0
		}
		snap := core.PlaybackView()
		snap.Position = pos
		mw.snapSig.Set(snap)
		tester.Frame()
	}
}

func BenchmarkMainWindowStagePointerMove(b *testing.B) {
	cfg, err := config.OpenStore("")
	if err != nil {
		b.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	defer core.Shutdown()
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Duration = 3600
		s.Position = 120
	})
	mw := New(core, cfg, nil, appuib.AppActions{})
	defer mw.Close()

	tester := ui.NewTester(mw.View, 1280, 720)
	defer tester.Close()
	mw.FadeInControls()
	tester.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		x := float32(200 + (i % 800))
		tester.MoveTo(ui.Point{X: x, Y: 300})
		tester.Frame()
	}
}

func BenchmarkMainWindowTimelineHoverPreview(b *testing.B) {
	cfg, err := config.OpenStore("")
	if err != nil {
		b.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	defer core.Shutdown()

	thumbs := make([]model.Thumbnail, 100)
	for i := range thumbs {
		rgba := make([]byte, 320*180*4)
		for p := 3; p < len(rgba); p += 4 {
			rgba[p] = 255
		}
		thumbs[i] = model.Thumbnail{RealTime: float64(i * 36), Width: 320, Height: 180, RGBA: rgba}
	}
	core.Info.SetThumbnails(thumbs, 1)
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Duration = 3600
		s.Position = 120
		s.VideoWidth = 1920
		s.VideoHeight = 1080
		s.DisplayWidth = 1920
		s.DisplayHeight = 1080
	})
	mw := New(core, cfg, nil, appuib.AppActions{})
	defer mw.Close()

	tester := ui.NewTester(mw.View, 1280, 720)
	defer tester.Close()
	mw.FadeInControls()
	tester.Frame()

	bounds, ok := tester.Find("Playback Position")
	if !ok {
		b.Fatal("PlaySlider not found")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		// Move smoothly pixel-by-pixel across the timeline (staying inside each thumbnail for ~12 pixels).
		x := bounds.X + 20 + float32(i%600)
		tester.MoveTo(ui.Point{X: x, Y: bounds.Y + bounds.H/2})
		tester.Frame()
	}
}
