package player

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestRecordHistoryPropertyDoesNotBlockOnPeriodicCheckpoint(t *testing.T) {
	dir := t.TempDir()
	prefs, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	store, err := config.OpenHistoryStore(filepath.Join(dir, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(ManagerDeps{Config: prefs, History: store})
	c := m.NewPlayerCore()

	const mediaURL = "/tmp/test-movie.mkv"
	started := time.Now()
	if err := store.Add(model.HistoryEntry{URL: mediaURL, Duration: 600 * time.Second, Date: started}); err != nil {
		t.Fatal(err)
	}
	c.history.mu.Lock()
	c.history.entry = model.HistoryEntry{URL: mediaURL, Duration: 600 * time.Second, Date: started}
	c.history.recorded = true
	c.history.lastSaved = started.Add(-10 * time.Second)
	c.history.mu.Unlock()

	// Block the HistoryStore subscriber to simulate slow disk fsync / listener work.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var blockedOnce atomic.Bool
	unsub := store.Subscribe(func(recentChanged bool) {
		if !recentChanged && blockedOnce.CompareAndSwap(false, true) {
			entered <- struct{}{}
			<-release
		}
	})
	defer unsub()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	done := make(chan struct{})
	go func() {
		c.recordHistoryProperty("time-pos", 35.0)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		close(release)
		<-done
		t.Fatal("recordHistoryProperty blocked the mpv event dispatch goroutine on periodic 5s history checkpoint")
	}

	// Ensure the background write actually started and drains cleanly on finishHistoryFile.
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("expected periodic history checkpoint to persist asynchronously")
	}
	close(release)

	c.finishHistoryFile(false)
	entries := store.Entries()
	if len(entries) != 1 || entries[0].Progress != 35*time.Second {
		t.Fatalf("expected persisted progress 35s after finishHistoryFile, got %+v", entries)
	}
}

func TestGenerateThumbnailsSkipsHLSAndLiveStreams(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "should not be scraped for thumbnails", http.StatusInternalServerError)
	}))
	defer srv.Close()

	prefs, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(ManagerDeps{Config: prefs, FFmpeg: ffmpeg.NewController()})

	t.Run("HLS m3u8 stream", func(t *testing.T) {
		hits.Store(0)
		c := m.NewPlayerCore()
		c.workers.mu.Lock()
		c.workers.generation = 1
		c.workers.mu.Unlock()
		c.Info.Update(func(s *Snapshot) {
			s.CurrentURL = srv.URL + "/master/index.m3u8?token=abc"
			s.IsNetworkResource = true
			s.State = model.StatePlaying
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c.generateThumbnails(ctx, 1, srv.URL+"/master/index.m3u8?token=abc")
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 HTTP requests for HLS thumbnail generation, got %d", got)
		}
	})

	t.Run("live stream", func(t *testing.T) {
		hits.Store(0)
		c := m.NewPlayerCore()
		c.workers.mu.Lock()
		c.workers.generation = 1
		c.workers.mu.Unlock()
		c.Info.Update(func(s *Snapshot) {
			s.CurrentURL = srv.URL + "/live/channel.ts"
			s.IsNetworkResource = true
			s.Live = true
			s.State = model.StatePlaying
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c.generateThumbnails(ctx, 1, srv.URL+"/live/channel.ts")
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 HTTP requests for live stream thumbnail generation, got %d", got)
		}
	})
}
