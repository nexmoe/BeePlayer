package app

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func playbackWithArtwork(t testing.TB) *player.Core {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	c := player.NewCore(1, player.CoreDeps{Config: cfg})
	t.Cleanup(c.Shutdown)
	c.Info.Update(func(s *player.Snapshot) {
		s.State, s.CurrentURL = model.StatePlaying, "/media/episode.mp4"
		s.Duration, s.Position, s.FPS = 3600, 123, 30
		s.Artwork = make([]byte, 512<<10)
		s.Playlist = make([]model.PlaylistItem, 100)
		s.Playlist[0].Title = "Episode 1"
		s.Chapters = []model.Chapter{{Title: "Opening"}}
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio, Lang: "en"}}
	})
	return c
}

func TestPlaybackConsumers(t *testing.T) {
	t.Run("user can read plugin playback data without changing the movie or review display", func(t *testing.T) {
		// Given playback with a large cover, a queue and a review display.
		c := playbackWithArtwork(t)
		s := NewPlayerReviewSession(c, NewReviewService(t.TempDir(), nil, nil, nil))
		defer s.Close()
		// When a plugin edits its local copy and playback moves on.
		got := playbackSnapshot(c)
		got["playlist"].([]model.PlaylistItem)[0].Title = "changed"
		got["chapters"].([]model.Chapter)[0].Title = "changed"
		got["audioTracks"].([]model.Track)[0].Lang = "changed"
		c.Info.Update(func(p *player.Snapshot) { p.Position = 126 })
		// Then the original metadata survives and both consumers show the new clock.
		next := playbackSnapshot(c)
		h := s.HUD.Peek()
		if next["playlist"].([]model.PlaylistItem)[0].Title != "Episode 1" || next["chapters"].([]model.Chapter)[0].Title != "Opening" ||
			next["audioTracks"].([]model.Track)[0].Lang != "en" || next["position"] != 126.0 || h.ElapsedSec != 126 || !h.Playing || h.DurationSec != 3600 {
			t.Fatalf("incorrect playback metadata or clock at %v", h.ElapsedSec)
		}
	})
}

func BenchmarkPlaybackSubscribers(b *testing.B) {
	c := playbackWithArtwork(b)
	b.Run("ReviewHUD", func(b *testing.B) {
		s := NewPlayerReviewSession(c, NewReviewService(b.TempDir(), nil, nil, nil))
		defer s.Close()
		for b.Loop() {
			s.refresh()
		}
	})
	b.Run("PluginSnapshot", func(b *testing.B) {
		for b.Loop() {
			_ = playbackSnapshot(c)
		}
	})
}
