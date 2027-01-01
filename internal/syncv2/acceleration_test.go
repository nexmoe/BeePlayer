package syncv2

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type cloudCalls struct {
	meta, devices, checkpoints, assets, changes, batches int
}

// Other devices use the embedded backend directly to isolate the engine under test.
type countingCloud struct {
	*MemoryCloudKitBackend
	countsMu sync.Mutex
	calls    cloudCalls
	failPush error
}

func (b *countingCloud) FetchRecord(ctx context.Context, name string) (CKRecord, error) {
	b.countsMu.Lock()
	defer b.countsMu.Unlock()
	if name == "vault-meta" {
		b.calls.meta++
	} else {
		b.calls.assets++
	}
	return b.MemoryCloudKitBackend.FetchRecord(ctx, name)
}

func (b *countingCloud) ListRecords(ctx context.Context, kinds ...string) ([]CKRecord, error) {
	b.countsMu.Lock()
	defer b.countsMu.Unlock()
	for _, kind := range kinds {
		switch kind {
		case RecordDevice:
			b.calls.devices++
		case RecordCheckpoint:
			b.calls.checkpoints++
		}
	}
	return b.MemoryCloudKitBackend.ListRecords(ctx, kinds...)
}

func (b *countingCloud) FetchChanges(ctx context.Context, token string, limit int) (CKChanges, error) {
	b.countsMu.Lock()
	defer b.countsMu.Unlock()
	b.calls.changes++
	return b.MemoryCloudKitBackend.FetchChanges(ctx, token, limit)
}

func (b *countingCloud) SaveRecord(ctx context.Context, record CKRecord) error {
	b.countsMu.Lock()
	defer b.countsMu.Unlock()
	if record.RecordType == RecordBatch {
		b.calls.batches++
		if b.failPush != nil {
			return fmt.Errorf("save batch: %w", b.failPush)
		}
	}
	return b.MemoryCloudKitBackend.SaveRecord(ctx, record)
}

func (b *countingCloud) check(t *testing.T, want cloudCalls) {
	t.Helper()
	b.countsMu.Lock()
	defer b.countsMu.Unlock()
	if b.calls != want {
		t.Fatalf("CloudKit calls %+v, want %+v", b.calls, want)
	}
	b.calls = cloudCalls{}
}

func mustSync(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestManifestCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
		e, store := testDevice(t, b, "phone")
		other := NewCloudKitTransport(b.MemoryCloudKitBackend)
		mustSync(t, e.RefreshManifest(ctx))
		b.check(t, cloudCalls{meta: 2, devices: 1, checkpoints: 1})
		full := cloudCalls{meta: 1, devices: 1, checkpoints: 1, changes: 1}
		// An empty cursor always needs the baseline, even after verification.
		mustSync(t, e.PullRemote(ctx))
		b.check(t, full)
		store.add(DomainPlayback, 1)
		mustSync(t, e.PushPending(ctx))
		b.check(t, cloudCalls{batches: 1})
		mustSync(t, e.PullRemote(ctx))
		b.check(t, cloudCalls{changes: 1})
		e.NotifyWakeup()
		synctest.Wait()
		b.check(t, cloudCalls{changes: 1})

		time.Sleep(5*time.Minute - time.Nanosecond)
		mustSync(t, e.PullRemote(ctx))
		b.check(t, cloudCalls{changes: 1})
		time.Sleep(time.Nanosecond)
		mustSync(t, e.PullRemote(ctx))
		b.check(t, full)

		mustSync(t, other.RegisterDevice(ctx, DeviceInfo{DeviceID: "tv"}))
		mustSync(t, e.RefreshManifest(ctx))
		b.check(t, cloudCalls{meta: 1, devices: 1, checkpoints: 1})
		if devices := e.Status().Devices; len(devices) != 1 || devices[0].DeviceID != "tv" {
			t.Fatal(devices)
		}
		mustSync(t, other.RemoveDevice(ctx, "tv"))
		store.add(DomainPlayback, 1)
		mustSync(t, e.SyncNow(ctx))
		b.check(t, cloudCalls{meta: 1, devices: 1, checkpoints: 1, changes: 2, batches: 1})
		if len(e.Status().Devices) != 0 {
			t.Fatal("stale device snapshot")
		}

		// Expiration on the fast path costs one failed page, a manifest
		// refresh, then replay from the new baseline.
		mustSync(t, other.ResetVault(ctx))
		mustSync(t, other.InitializeVault(ctx, VaultManifest{VaultID: "test"}))
		mustSync(t, e.PullRemote(ctx))
		b.check(t, cloudCalls{meta: 1, devices: 1, checkpoints: 1, changes: 2})
		mustSync(t, e.PullRemote(ctx))
		b.check(t, cloudCalls{changes: 1})
	})
}

func TestFastPullImportsCheckpoint(t *testing.T) {
	b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
	reader, dest := testDevice(t, b, "tv")
	writer, source := testDevice(t, b.MemoryCloudKitBackend, "desktop")
	mustSync(t, reader.PullRemote(t.Context()))
	b.check(t, cloudCalls{meta: 2, devices: 1, checkpoints: 1, changes: 1})
	source.add(DomainLibrary, 3)
	mustSync(t, writer.PushLibraryCheckpoint(t.Context(), "nas"))
	mustSync(t, reader.PullRemote(t.Context()))
	b.check(t, cloudCalls{changes: 1, assets: 1})
	if dest.count() != 3 {
		t.Fatal("missed incremental baseline")
	}
}

func TestPushInvalidation(t *testing.T) {
	for _, failure := range []error{ErrVaultMismatch, ErrRecordNotFound} {
		t.Run(failure.Error(), func(t *testing.T) {
			b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
			e, store := testDevice(t, b, "phone")
			mustSync(t, e.PullRemote(t.Context()))
			b.check(t, cloudCalls{meta: 2, devices: 1, checkpoints: 1, changes: 1})
			b.failPush = failure
			store.add(DomainPlayback, 1)
			if err := e.PushPending(t.Context()); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			b.check(t, cloudCalls{batches: 1})
			b.failPush = nil
			mustSync(t, e.PushPending(t.Context()))
			b.check(t, cloudCalls{meta: 1, devices: 1, checkpoints: 1, batches: 1})
		})
	}
}

func TestPlaybackDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
		e, store := testDevice(t, b, "phone")
		mustSync(t, e.RefreshManifest(t.Context()))
		b.check(t, cloudCalls{meta: 2, devices: 1, checkpoints: 1})
		store.add(DomainPlayback, 1)
		e.NotifyPlaybackEvent("heartbeat")
		time.Sleep(time.Hour)
		synctest.Wait()
		b.check(t, cloudCalls{})
		for _, event := range []string{PlaybackExit, PlaybackEpisodeChange, PlaybackBackground, "switch_episode", "episode"} {
			e.NotifyPlaybackEvent(PlaybackPause)
			e.NotifyPlaybackEvent(event)
			synctest.Wait()
			b.check(t, cloudCalls{batches: 1})
			store.add(DomainPlayback, 1)
		}
		e.NotifyPlaybackEvent(PlaybackPause)
		time.Sleep(799 * time.Millisecond)
		synctest.Wait()
		b.check(t, cloudCalls{})
		time.Sleep(time.Millisecond)
		synctest.Wait()
		b.check(t, cloudCalls{batches: 1})
		store.add(DomainPlayback, 1)
		e.NotifyQuickChange()
		time.Sleep(399 * time.Millisecond)
		synctest.Wait()
		b.check(t, cloudCalls{})
		time.Sleep(time.Millisecond)
		synctest.Wait()
		b.check(t, cloudCalls{batches: 1})
	})
}

func TestForegroundPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
		e, _ := testDevice(t, b, "phone")
		if DefaultForegroundPollInterval != 15*time.Second {
			t.Fatal(DefaultForegroundPollInterval)
		}
		e.opts.ForegroundPollInterval = DefaultForegroundPollInterval
		mustSync(t, e.PullRemote(t.Context()))
		b.check(t, cloudCalls{meta: 2, devices: 1, checkpoints: 1, changes: 1})
		advance := func(d time.Duration, n int) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			b.check(t, cloudCalls{changes: n})
		}
		advance(30*time.Second, 0)
		e.SetForeground(true)
		e.SetForeground(true)
		advance(14*time.Second, 0)
		advance(time.Second, 1)
		advance(30*time.Second, 2)
		e.BeginLibraryScan()
		advance(time.Minute, 0)
		e.EndLibraryScan()
		advance(15*time.Second, 1)
		// No missed tick is queued behind running work.
		start, release := make(chan struct{}), make(chan struct{})
		go func() {
			_ = e.run(t.Context(), func(context.Context) error {
				close(start)
				<-release
				return nil
			})
		}()
		<-start
		advance(time.Minute, 0)
		close(release)
		synctest.Wait()
		b.check(t, cloudCalls{})
		e.SetForeground(false)
		advance(30*time.Second, 0)
		e.SetForeground(true)
		advance(15*time.Second, 1)
		e.Close()
		e.SetForeground(true)
		advance(time.Minute, 0)
	})
}

func TestRefreshWithStaleCursor(t *testing.T) {
	ctx := t.Context()
	b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
	tr := NewCloudKitTransport(b.MemoryCloudKitBackend)
	mustSync(t, tr.InitializeVault(ctx, VaultManifest{VaultID: "test", MinValidCursor: "2"}))
	writer, source := testDevice(t, b.MemoryCloudKitBackend, "desktop")
	source.add(DomainLibrary, 1)
	mustSync(t, writer.PushLibraryCheckpoint(ctx, "nas"))
	reader, dest := testDevice(t, b, "tv")
	mustSync(t, dest.SetCursor(ctx, tr.ID(), reader.cursorScope(), "1"))
	mustSync(t, reader.RefreshManifest(ctx))
	b.check(t, cloudCalls{meta: 1, devices: 1, checkpoints: 1})
	mustSync(t, reader.PullRemote(ctx))
	b.check(t, cloudCalls{meta: 1, devices: 1, checkpoints: 1, assets: 1, changes: 1})
	if dest.count() != 1 {
		t.Fatal("skipped stale cursor recovery")
	}
	mustSync(t, reader.PullRemote(ctx))
	b.check(t, cloudCalls{changes: 1})
}

func TestFailedRefreshDisablesFastPush(t *testing.T) {
	ctx := t.Context()
	b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
	e, store := testDevice(t, b, "phone")
	mustSync(t, e.PullRemote(ctx))
	b.check(t, cloudCalls{meta: 2, devices: 1, checkpoints: 1, changes: 1})
	tr := NewCloudKitTransport(b.MemoryCloudKitBackend)
	mustSync(t, tr.ResetVault(ctx))
	mustSync(t, tr.InitializeVault(ctx, VaultManifest{VaultID: "different"}))
	if err := e.RefreshManifest(ctx); !errors.Is(err, ErrVaultMismatch) {
		t.Fatal(err)
	}
	store.add(DomainPlayback, 1)
	if err := e.PushPending(ctx); !errors.Is(err, ErrVaultMismatch) {
		t.Fatal("pushed to a replaced vault", err)
	}
	b.check(t, cloudCalls{meta: 2, devices: 2, checkpoints: 2})
}
