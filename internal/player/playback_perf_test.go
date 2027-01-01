package player

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// Surface: playback worker. Use an actual MP4, FFmpeg and the on-disk cache.
// The native player tests exercise opening and switching files separately.
func cachedTimeline(t testing.TB) (*Core, string) {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("timeline fixture needs ffmpeg")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "timeline.mp4")
	cmd := exec.CommandContext(t.Context(), bin, "-nostdin", "-v", "error", "-f", "lavfi",
		"-i", "testsrc2=size=640x360:rate=1:duration=100", "-c:v", "mpeg4", "-g", "1", "-q:v", "3", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create timeline fixture: %v %s", err, out)
	}
	cache, err := ffmpeg.NewThumbnailCache(filepath.Join(dir, "cache"), 32)
	if err != nil {
		t.Fatal(err)
	}
	ff := &ffmpeg.Controller{FFmpeg: bin}
	key, err := ffmpeg.NewCacheKey(path, ffmpeg.TimelineThumbnailPixelWidth)
	if err != nil {
		t.Fatal(err)
	}
	// Use the same live-preview JPEG quality as a first open.
	batch, err := ff.StreamThumbnails(t.Context(), path, key.Width, 100, func([]model.Thumbnail, float64) {})
	if err != nil {
		t.Fatal(err)
	}
	if err = cache.StoreBatch(key, batch); err != nil {
		t.Fatal(err)
	}
	c := NewManager(ManagerDeps{FFmpeg: ff, ThumbnailCache: cache}).NewPlayerCore()
	t.Cleanup(c.Shutdown)
	c.Info.Update(func(s *Snapshot) {
		s.CurrentURL, s.Duration, s.State = path, 100, model.StatePlaying
	})
	c.prepareWorkers()
	return c, path
}

func reopenTimeline(t testing.TB, c *Core, path string) {
	t.Helper()
	c.Info.SetThumbnails(nil, 0)
	c.generateThumbnails(t.Context(), c.workers.generation, path)
	if s := c.Info.Published(); s.ThumbnailCount != 100 || s.ThumbnailsProgress != 1 || s.ThumbnailsFailed {
		t.Fatalf("incomplete timeline: %d frames, progress %g, failed=%v", s.ThumbnailCount, s.ThumbnailsProgress, s.ThumbnailsFailed)
	}
}

func TestPlaybackTimeline(t *testing.T) {
	t.Run("user reopens a movie and scrubs across all 100 Retina previews without retaining the full pixel set", func(t *testing.T) {
		// Given a movie with a previously generated timeline.
		c, path := cachedTimeline(t)
		runtime.GC()
		var before, open, after runtime.MemStats
		runtime.ReadMemStats(&before)
		// When playback starts, then the user scans the film and returns to the beginning.
		reopenTimeline(t, c, path)
		runtime.ReadMemStats(&open)
		first := c.Info.ThumbnailAt(0)
		if first == nil || first.RealTime != 0 {
			t.Fatal("missing first frame")
		}
		for i := range 100 {
			frame := c.Info.ThumbnailViewAt(float64(i) + 0.5)
			if frame == nil || frame.RealTime != float64(i) || frame.Width != 640 || frame.Height != 360 || len(frame.RGBA) != 640*360*4 {
				t.Fatalf("wrong frame at %d.5s", i)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		// Then the first frame is unchanged, and opening and retention each cost less than 16 MiB.
		again := c.Info.ThumbnailViewAt(0)
		if again == nil || !bytes.Equal(first.RGBA, again.RGBA) {
			t.Fatal("first frame changed after scrubbing")
		}
		allocated, retained := open.TotalAlloc-before.TotalAlloc, int64(after.HeapAlloc)-int64(before.HeapAlloc)
		t.Logf("open allocated %d bytes, scrubbing retained %d bytes", allocated, retained)
		if allocated > 16<<20 || retained > 16<<20 {
			t.Fatalf("open allocated %d bytes, scrubbing retained %d bytes", allocated, retained)
		}
	})
}

// Populated on platforms with process CPU counters.
var benchmarkCPU func(*testing.B) time.Duration

func BenchmarkPlaybackTimeline100(b *testing.B) {
	c, path := cachedTimeline(b)
	for _, tc := range []struct {
		name  string
		views int
	}{{"Generate", 0}, {"DiskReopen", 0}, {"Reopen", 0}, {"ReopenFirstPreview", 1}, {"ReopenScrub10", 10}, {"ReopenScrub100", 100}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			cache := c.manager.Deps.ThumbnailCache
			if tc.name == "Generate" {
				// Includes the normal 500ms startup delay. Skip the cache on every pass.
				c.manager.Deps.ThumbnailCache = nil
				defer func() { c.manager.Deps.ThumbnailCache = cache }()
			}
			var start time.Duration
			if benchmarkCPU != nil {
				start = benchmarkCPU(b)
			}
			for b.Loop() {
				if tc.name == "DiskReopen" {
					cache.ClearMemoryCache()
				}
				reopenTimeline(b, c, path)
				for i := range tc.views {
					sec := float64((42 + i*17) % 100)
					if f := c.Info.ThumbnailViewAt(sec); f == nil || f.RealTime != sec || len(f.RGBA) != 640*360*4 {
						b.Fatalf("missing Retina preview at %g", sec)
					}
				}
			}
			if benchmarkCPU != nil {
				b.ReportMetric(float64(benchmarkCPU(b)-start)/1e3/float64(b.N), "cpu-us/op")
			}
		})
	}
}

func BenchmarkPlaybackProperty(b *testing.B) {
	c := NewCore(1, CoreDeps{})
	defer c.Shutdown()
	c.Info.Update(func(s *Snapshot) {
		s.State, s.CurrentURL = model.StatePlaying, "https://example.invalid/movie.mp4"
		s.Playlist = make([]model.PlaylistItem, 100)
		s.Playlist[0].IsCurrent = true
		s.Artwork = make([]byte, 512<<10)
		s.Duration = 3600
		s.Chapters = []model.Chapter{{Index: 0, Title: "Main feature"}}
	})
	b.Run("NetworkClock60Hz", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			c.handleEvent(mpv.Event{Type: mpv.EventPropertyChange, Name: "time-pos", Value: float64(i%216000) / 60})
		}
	})
	b.Run("Duration", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			c.propertyChanged("duration", float64(3600+i%2))
		}
	})
	b.Run("OSD", func(b *testing.B) {
		for b.Loop() {
			c.Info.EmitOSD(model.OSDMessage{Type: model.OSDVolume, Text: "50%"})
		}
	})
	b.Run("Chapters", func(b *testing.B) {
		for b.Loop() {
			chapters, err := c.Chapters()
			if err != nil || len(chapters) != 1 || chapters[0]["title"] != "Main feature" {
				b.Fatal("lost chapter")
			}
		}
	})
}

func TestPlaybackPropertyOwnership(t *testing.T) {
	t.Run("user learns the duration and changes chapters without altering a previously displayed queue", func(t *testing.T) {
		// Given a film with unknown length, a different queued episode and embedded chapters.
		c := NewCore(1, CoreDeps{})
		defer c.Shutdown()
		c.Info.Update(func(s *Snapshot) {
			s.State, s.CurrentURL = model.StatePlaying, "/film.mp4"
			s.Playlist = []model.PlaylistItem{{Filename: "/film.mp4", IsCurrent: true}, {Filename: "/other.mp4", Duration: 45}}
			s.Chapters = []model.Chapter{{Title: "Title"}}
			s.AudioTracks = []model.Track{{ID: 2, Type: model.TrackAudio}}
			s.Artwork = []byte{1, 2, 3}
		})
		before := c.Info.Published()
		// When the decoder provides the duration, chapter markers and track list.
		c.propertyChanged("duration", 90.0)
		c.propertyChanged("chapter-list", []any{map[string]any{"time": 0.0, "title": "Start"}})
		c.propertyChanged("track-list", []any{map[string]any{"id": int64(3), "type": "audio"}})
		now := c.Info.Snapshot()
		now.Playlist[0].Title = "Temporary"
		now.Artwork[0] = 5
		// Then only the current item gained a duration and retained readers see their original values.
		after := c.Info.Published()
		if before.Playlist[0].Duration != 0 || before.Chapters[0].Title != "Title" || before.AudioTracks[0].ID != 2 ||
			after.Duration != 90 || after.Playlist[0].Duration != 90 || after.Playlist[1].Duration != 45 ||
			after.Playlist[0].Title != "" || after.Artwork[0] != 1 || after.Chapters[0].Title != "Start" || after.AudioTracks[0].ID != 3 {
			t.Fatal("chapter or queue ownership was not preserved")
		}
	})
}

func TestPlaybackPreviewWorker(t *testing.T) {
	t.Run("user can scrub a cached film, cancel a preview and close the player without keeping old frames", func(t *testing.T) {
		// Given a previously indexed film and a cancelled hover.
		c, path := cachedTimeline(t)
		reopenTimeline(t, c, path)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		frames := make(chan *model.Thumbnail, 2)
		done := func(f *model.Thumbnail) { frames <- f }
		if c.RequestTimelineThumbnail(ctx, 0, 11, done) || c.RequestTimelineThumbnail(t.Context(), 1, 12, done) {
			t.Fatal("accepted a cancelled hover or another generation")
		}
		// When the pointer stops at 72 seconds, then playback closes.
		if !c.RequestTimelineThumbnail(t.Context(), 0, 72, done) {
			t.Fatal("cached frame request rejected")
		}
		select {
		case f := <-frames:
			if f == nil || f.RealTime != 72 || len(f.RGBA) != 640*360*4 {
				t.Fatal("wrong decoded frame")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no preview before the deadline")
		}
		c.Shutdown()
		// Then no preview can survive the closed session.
		if c.Info.Published().ThumbnailCount != 0 || c.Info.ThumbnailAt(72) != nil {
			t.Fatal("closed player retained its timeline")
		}
	})
}
