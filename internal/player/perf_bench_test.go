package player

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func BenchmarkSeekCoalesceStorm(b *testing.B) {
	// Keep the consumer busy so all incoming deltas target the same pending seek.
	c := &Core{Info: NewPlaybackInfo(), seekWake: make(chan struct{}, 1)}
	defer c.stopSeekWorker()
	b.ReportAllocs()
	for b.Loop() {
		if err := c.enqueueSeek(seekRequest{seconds: 1, mode: "relative+exact"}); err != nil {
			b.Fatal(err)
		}
	}
	if len(c.seekPending) != 1 || c.seekPending[0].seconds != float64(b.N) {
		b.Fatalf("pending=%v", c.seekPending)
	}
}

func BenchmarkPlaybackInfoSnapshotContention(b *testing.B) {
	info := NewPlaybackInfo()
	info.Update(func(s *Snapshot) {
		s.Duration = 3600
		s.Playlist = make([]model.PlaylistItem, 12)
		s.AudioTracks = make([]model.Track, 2)
	})
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for i := 0; pb.Next(); i++ {
			if i%16 == 0 {
				info.Update(func(s *Snapshot) { s.Position++ })
			}
			if info.Snapshot().Duration != 3600 {
				b.Error("snapshot lost duration")
			}
		}
	})
}

func BenchmarkPlaybackSteadyState10Hz(b *testing.B) {
	m := NewManager(ManagerDeps{})
	c := m.NewPlayerCore()
	defer c.Shutdown()

	artwork := make([]byte, 512<<10)
	playlist := make([]model.PlaylistItem, 100)
	for i := range playlist {
		playlist[i] = model.PlaylistItem{Filename: "/media/ep.mkv", Title: "Episode", Duration: 3600}
	}
	chapters := make([]model.Chapter, 20)
	for i := range chapters {
		chapters[i] = model.Chapter{Index: i, Title: "Chapter", Time: float64(i * 180)}
	}
	c.Info.Update(func(s *Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Title = "S01E01 · Episode One"
		s.Duration = 3600
		s.Artwork = artwork
		s.Playlist = playlist
		s.Chapters = chapters
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio}, {ID: 2, Type: model.TrackAudio}}
		s.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub}, {ID: 2, Type: model.TrackSub}}
	})

	ss := NewSystemSync(m, nopPower{}, nopNowPlaying{})
	defer ss.Close()

	// Simulate typical steady-state listeners (menu rev check + UI read-only view).
	lastRev := c.Info.MenuRevision()
	off := c.Info.OnChange(func() {
		if c.Info.MenuRevision() != lastRev {
			b.Error("unexpected menu revision bump on time-pos")
		}
		_ = c.PlaybackView().Position
	})
	defer off()

	pos := 1.0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pos += 0.1
		if pos > 3500 {
			pos = 1.0
		}
		c.updatePosition(pos)
	}
}

type nopPower struct{}

func (nopPower) KeepAwake(string, bool) func() { return func() {} }

type nopNowPlaying struct{}

func (nopNowPlaying) Set(mygo.NowPlayingInfo)                                 {}
func (nopNowPlaying) SetPlayback(mygo.PlaybackState, time.Duration)           {}
func (nopNowPlaying) Clear()                                                  {}
func (nopNowPlaying) OnCommand(func(mygo.MediaCommand, time.Duration)) func() { return func() {} }
