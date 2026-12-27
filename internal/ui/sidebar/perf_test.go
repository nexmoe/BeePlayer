package sidebar

import (
	"context"
	"fmt"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestPlaylistPosterLRUEvictionAndSurvivingWaiter(t *testing.T) {
	loader := newPlaylistPosterLoader(nil, nil)
	makeThumb := func() model.Thumbnail {
		return model.Thumbnail{Width: 2, Height: 2, RGBA: make([]byte, 16)}
	}

	// Fill LRU to capacity, touch entry #0 so it becomes MRU, then insert one more.
	loader.mu.Lock()
	for i := 0; i < playlistPosterMaxMemory; i++ {
		key := fmt.Sprintf("/media/video-%03d.mp4", i)
		loader.putLocked(key, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2))))
	}
	loader.mu.Unlock()

	if bmp, ok := loader.peek("/media/video-000.mp4"); !ok || bmp == nil {
		t.Fatal("expected video-000 cache hit")
	}

	loader.mu.Lock()
	loader.putLocked("/media/video-new.mp4", ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2))))
	size := len(loader.posters)
	lruLen := loader.lru.Len()
	loader.mu.Unlock()

	if size != playlistPosterMaxMemory || lruLen != playlistPosterMaxMemory {
		t.Fatalf("expected bounded LRU size %d, got map=%d lru=%d", playlistPosterMaxMemory, size, lruLen)
	}
	if _, ok := loader.peek("/media/video-001.mp4"); ok {
		t.Fatal("expected LRU entry video-001 to be evicted")
	}
	if bmp, ok := loader.peek("/media/video-000.mp4"); !ok || bmp == nil {
		t.Fatal("expected recently touched video-000 to remain in cache")
	}

	// Verify cancelling first waiter does not drop surviving coalesced waiter.
	firstStarted := make(chan struct{}, 1)
	var calls atomic.Int32
	loader.setCustom(func(ctx context.Context, item model.PlaylistItem) (model.Thumbnail, bool) {
		if calls.Add(1) == 1 {
			firstStarted <- struct{}{}
			<-ctx.Done()
			return model.Thumbnail{}, false
		}
		return makeThumb(), true
	})

	item := model.PlaylistItem{Filename: "/media/shared.mp4"}
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB := context.Background()
	gotB := make(chan *ui.Bitmap, 1)

	loader.request(ctxA, item, nil, func(*ui.Bitmap) {})
	<-firstStarted
	loader.request(ctxB, item, nil, func(bmp *ui.Bitmap) {
		gotB <- bmp
	})
	cancelA()

	select {
	case bmp := <-gotB:
		if bmp == nil {
			t.Fatal("expected non-nil bitmap for surviving playlist poster waiter")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for surviving playlist poster waiter")
	}
}

func TestQueueProgressIncrementalBaseMatchesFull(t *testing.T) {
	for _, count := range []int{5, 24, 120} {
		items := make([]model.PlaylistItem, count)
		for i := range items {
			items[i] = model.PlaylistItem{
				Filename: fmt.Sprintf("/media/ep-%03d.mp4", i),
				Duration: 1000,
				Progress: float64((i % 5) * 150),
				Watched:  i < count/3,
			}
		}
		items[count/2].IsCurrent = true
		items[count/2].IsPlaying = true

		live := livePlaybackMetric{
			state:       model.StatePlaying,
			positionSec: 420,
			ratioStep:   168,
			durationSec: 1000,
			position:    420,
			duration:    1000,
		}
		base := buildQueueProgressBase(items)
		got := computeQueueProgressFromBase(items, base, live)

		if count > 24 && len(got.segments) != 0 {
			t.Fatalf("count=%d: expected nil segments for continuous bar (>24 items), got %d", count, len(got.segments))
		}
		if count <= 24 && len(got.segments) != count {
			t.Fatalf("count=%d: expected %d segments, got %d", count, count, len(got.segments))
		}
		if got.total != count || !got.hasProgress || got.percent <= 0 {
			t.Fatalf("count=%d: unexpected queue summary: %+v", count, got)
		}
	}
}

func TestSidebarCollapsedSkipsSnapshotPostsUntilOpened(t *testing.T) {
	core := player.NewCore(1, player.CoreDeps{})
	ctrl := New(core, nil, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)

	var posts atomic.Int32
	ctrl.postMu.Lock()
	ctrl.postFn = func(fn func()) {
		posts.Add(1)
		fn()
	}
	ctrl.postMu.Unlock()

	// While collapsed, high-frequency playback updates must NOT wake the UI thread.
	for i := 0; i < 20; i++ {
		core.Info.Update(func(sn *player.Snapshot) {
			sn.Position = float64(i)
			sn.Duration = 120
			sn.CurrentURL = "/media/test.mp4"
		})
	}
	if got := posts.Load(); got != 0 {
		t.Fatalf("expected 0 UI thread posts while sidebar is collapsed, got %d", got)
	}

	// Opening the sidebar flushes the latest snapshot immediately.
	ctrl.Show(beeui.SidebarPlaylist)
	if sn := ctrl.snap.Peek(); sn.Position != 19 || sn.CurrentURL != "/media/test.mp4" {
		t.Fatalf("expected synced snapshot on Show, got pos=%.1f url=%q", sn.Position, sn.CurrentURL)
	}

	// Once open, updates flow through coalesced posts.
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Position = 25
	})
	if posts.Load() == 0 {
		t.Fatal("expected UI thread post while sidebar is open")
	}
	if sn := ctrl.snap.Peek(); sn.Position != 25 {
		t.Fatalf("expected live snapshot position 25 while open, got %.1f", sn.Position)
	}
}
