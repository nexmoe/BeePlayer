package player

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// This backend holds a seek at the libmpv boundary, or supplies a complete
// property stream. The controller, event dispatcher and player workers are real.
type stabilityBackend struct {
	captureTestBackend
	events        chan mpv.Event
	wake          chan struct{}
	busy, release chan struct{}
	once          sync.Once
}

func (b *stabilityBackend) Poll(time.Duration) (mpv.Event, error) {
	select {
	case e := <-b.events:
		return e, nil
	case <-b.wake:
		return mpv.Event{}, nil
	}
}
func (b *stabilityBackend) Wake() { close(b.wake) }
func (b *stabilityBackend) Command(args []string, _ uint64, _ bool) error {
	if args[0] == "seek" && b.busy != nil {
		b.once.Do(func() { close(b.busy); <-b.release })
	}
	return nil
}

func stabilityCore(t *testing.T, b *stabilityBackend) *Core {
	t.Helper()
	b.wake = make(chan struct{})
	ctrl := mpv.NewController(b)
	if err := ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	return NewCore(1, CoreDeps{MPV: ctrl})
}

// synctest waits for every goroutine created inside each scenario to exit.
// A blocked worker fails the test even if unrelated goroutines exit meanwhile.
func TestStabilitySeekStorm(t *testing.T) {
	t.Run("user quits during concurrent timeline scrubbing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given an in-flight seek blocked in the backend.
			b := &stabilityBackend{busy: make(chan struct{}), release: make(chan struct{})}
			c := stabilityCore(t, b)
			release := sync.OnceFunc(func() { close(b.release) })
			defer c.Shutdown()
			defer release()
			if err := c.SeekAbsolute(1, true); err != nil {
				t.Fatal(err)
			}
			<-b.busy
			// When eight input sources submit 6,400 seeks separated by pause barriers.
			const producers = 8
			var wg sync.WaitGroup
			for id := range producers {
				wg.Go(func() {
					for i := range 800 {
						if i%100 == 0 {
							if err := c.SetScrubbingPaused(i%200 == 0); err != nil {
								t.Error(err)
								return
							}
						}
						var err error
						if i%2 == 0 {
							err = c.SeekAbsolute(float64(i+id), true)
						} else {
							err = c.Seek(1, false)
						}
						if err != nil {
							t.Error(err)
							return
						}
					}
				})
			}
			wg.Wait()
			if err := c.SeekAbsolute(50, true); err != nil {
				t.Fatal(err)
			}
			if err := c.Seek(1, true); err != nil {
				t.Fatal(err)
			}
			// Then each run of seeks occupies at most one slot between pause changes.
			c.seekMu.Lock()
			pending := c.seekPending
			c.seekMu.Unlock()
			pauses := 0
			for i, r := range pending {
				if r.pause != nil {
					pauses++
				} else if i > 0 && pending[i-1].pause == nil {
					t.Fatal("consecutive seeks did not coalesce")
				}
			}
			if pauses != 8*producers || len(pending) > 2*pauses+1 || pending[len(pending)-1].seconds != 51 || c.Info.Snapshot().Position != 51 {
				t.Fatalf("pauses=%d queued=%d position=%g", pauses, len(pending), c.Info.Snapshot().Position)
			}
			// Race another wave against shutdown. Hold the backend until shutdown
			// begins so at least one request is still in progress throughout.
			start := make(chan struct{})
			for range producers {
				wg.Go(func() {
					<-start
					for i := range 256 {
						_ = c.SeekAbsolute(float64(i), false)
						_ = c.Seek(-1, true)
						_ = c.SetScrubbingPaused(i%2 == 0)
					}
				})
			}
			wg.Go(func() { <-start; c.Shutdown() })
			close(start)
			<-c.playbackHooksDone
			release()
			wg.Wait()
			if c.Seek(1, true) == nil || c.SetScrubbingPaused(false) == nil {
				t.Fatal("shutdown did not seal seek queue")
			}
			c.seekMu.Lock()
			defer c.seekMu.Unlock()
			if !c.seekClosed || len(c.seekPending) != 0 || c.Info.State() != model.StateShutDown {
				t.Fatal("player retained seek work after shutdown")
			}
		})
	})
}

func TestStabilityWorkerSwitch(t *testing.T) {
	t.Run("user repeatedly opens a different file before background scans finish", func(t *testing.T) {
		// Given a valid Profile 5 RPU that would visibly change an SDR file.
		path := filepath.Join(t.TempDir(), "old.hevc")
		if err := os.WriteFile(path, []byte{0, 0, 1, 0x7c, 1, 0x19, 0x08, 0, 0, 0x40, 0xe2, 0xdb, 0x04}, 0600); err != nil {
			t.Fatal(err)
		}
		baseline := runtime.NumGoroutine()
		synctest.Test(t, func(t *testing.T) {
			for range 12 {
				c := stabilityCore(t, &stabilityBackend{})
				// When a new load cancels the previous file and late results arrive.
				for i := range 20 {
					c.handleEvent(mpv.Event{Type: mpv.EventStartFile})
					selectSingleHEVC(c, path)
					c.Info.Update(func(s *Snapshot) { s.PlaybackGeneration++ })
					c.beginWorkers()
					c.workers.mu.Lock()
					ticket, old := c.workers.generation, c.workers.ctx
					c.workers.mu.Unlock()
					epoch := c.Info.currentThumbnailEpoch()
					c.handleEvent(mpv.Event{Type: mpv.EventStartFile})
					c.Info.Update(func(s *Snapshot) { s.CurrentURL = "https://example.invalid/new"; s.PlaybackGeneration++ })
					c.beginWorkers()
					if old.Err() == nil || c.ticketValid(ticket) {
						t.Fatal("superseded file still active")
					}
					// Use a live context to test the ticket independently of cancellation.
					c.scanDovi(t.Context(), ticket, path)
					c.Info.updateThumbnails([]model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{1, 2, 3, 4}}}, 1, true, epoch, true, false)
					// Then neither the old HDR badge nor its preview is visible.
					snap := c.Info.Snapshot()
					if snap.VideoHDR || snap.DoviProfile != 0 || snap.ThumbnailCount != 0 || snap.CurrentURL != "https://example.invalid/new" || snap.PlaybackGeneration != uint64(2*(i+1)) {
						t.Fatalf("stale file published: %+v", snap)
					}
				}
				c.workers.mu.Lock()
				current := c.workers.generation
				c.workers.mu.Unlock()
				c.scanDovi(t.Context(), current, path)
				if c.Info.Snapshot().DoviProfile != 0 {
					t.Fatal("unbound video accepted a scan from another file")
				}
				selectSingleHEVC(c, path)
				c.scanDovi(t.Context(), current, path)
				if c.Info.Snapshot().DoviProfile != 5 {
					t.Fatal("current ticket failed positive control")
				}
				c.Shutdown()
				c.beginWorkers()
				if c.ticketValid(current) || c.Info.State() != model.StateShutDown {
					t.Fatal("closed workers restarted")
				}
			}
		})
		if got := runtime.NumGoroutine(); got > baseline+3 {
			t.Errorf("goroutines before=%d after=%d", baseline, got)
		}
	})
}

func TestStabilitySnapshotContention(t *testing.T) {
	t.Run("user reads coherent tracks chapters and buffering state while playback advances", func(t *testing.T) {
		// Given an initial state with related values in independently allocated slices.
		p := NewPlaybackInfo()
		p.Update(func(s *Snapshot) {
			s.Duration = 10000
			s.AudioTracks = []model.Track{{}}
			s.Chapters = []model.Chapter{{}}
		})
		var updates, transient atomic.Int64
		check := func() {
			s := p.Snapshot()
			n := int(s.Position)
			if len(s.AudioTracks) != 1 || len(s.Chapters) != 1 || s.AudioTracks[0].ID != n || s.Chapters[0].Time != s.Position || s.Buffering != (n%2 == 1) || s.Remaining != s.Duration-s.Position {
				t.Errorf("torn snapshot at %v", s.Position)
				return
			}
			// A consumer may retain and modify its copy.
			s.AudioTracks[0].ID = -1
			s.Chapters[0].Time = -1
		}
		off := p.OnChange(func() { updates.Add(1); check() })
		start := make(chan struct{})
		var wg sync.WaitGroup
		// When writers, readers and short-lived subscriptions share one player.
		for range 4 {
			wg.Go(func() {
				<-start
				for range 1500 {
					p.Update(func(s *Snapshot) {
						s.Position++
						s.Buffering = int(s.Position)%2 == 1
						s.AudioTracks[0].ID = int(s.Position)
						s.Chapters[0].Time = s.Position
					})
				}
			})
			wg.Go(func() {
				<-start
				for range 3000 {
					check()
				}
			})
			wg.Go(func() {
				<-start
				for range 500 {
					remove := p.OnChange(func() { transient.Add(1); check() })
					check()
					remove()
					remove()
				}
			})
		}
		close(start)
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("subscriber deadlock")
		}
		// Then each committed update was observed, and unregistered views stay quiet.
		off()
		before := transient.Load()
		p.Update(func(s *Snapshot) { s.Muted = true })
		check()
		if got := p.Snapshot(); got.Position != 6000 || updates.Load() != 6000 || before != transient.Load() || !got.Muted {
			t.Fatalf("position=%g callbacks=%d transient=%d/%d", got.Position, updates.Load(), before, transient.Load())
		}
	})
}

func TestStabilityEventBurst(t *testing.T) {
	t.Run("user quits with a backlog of position events", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given a paused consumer and an unbuffered libmpv event source.
			const count = 12000
			b := &stabilityBackend{events: make(chan mpv.Event)}
			c := stabilityCore(t, b)
			release := make(chan struct{})
			var delivered int
			var shutdown int
			c.MPV.SetEventCallback(func(e mpv.Event) {
				<-release
				if e.Type == mpv.EventShutdown {
					shutdown++
					if delivered != count {
						t.Errorf("shutdown after %d events", delivered)
					}
				} else {
					if e.Type != mpv.EventPropertyChange || e.Name != "time-pos" || e.Value != float64(delivered+1) {
						t.Errorf("event %d out of order: %+v", delivered, e)
					}
					delivered++
				}
				c.handleEvent(e)
			})
			// When the event reader gets a full burst immediately followed by shutdown.
			for i := range count {
				b.events <- mpv.Event{Type: mpv.EventPropertyChange, Name: "time-pos", Value: float64(i + 1)}
			}
			b.events <- mpv.Event{Type: mpv.EventShutdown}
			synctest.Wait()
			close(release)
			synctest.Wait()
			// Then the entire queue drains in order and the final event closes the core.
			s := c.Info.Snapshot()
			if delivered != count || shutdown != 1 || s.Position != count || s.State != model.StateShutDown {
				t.Fatalf("events=%d shutdown=%d position=%g state=%v", delivered, shutdown, s.Position, s.State)
			}
		})
	})
}
