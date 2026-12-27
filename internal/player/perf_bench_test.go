package player

import (
	"testing"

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
