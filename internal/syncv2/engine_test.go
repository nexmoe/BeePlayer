package syncv2

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestSync(t *testing.T) {
	t.Run("user sends 401 favorites in bounded batches and another device catches up", func(t *testing.T) {
		// Given two devices in the same vault
		backend := NewMemoryCloudKitBackend()
		a, s := testDevice(t, backend, "a")
		b, dest := testDevice(t, backend, "b")
		s.add(DomainPlayback, 401)
		// When the first syncs and the second pulls
		if err := a.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := b.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Then only three batch records exist and every favorite has arrived
		page, err := NewCloudKitTransport(backend).PullDeltas(t.Context(), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Batches) != 3 || page.Batches[0].OpCount != 200 || page.Batches[1].OpCount != 200 || page.Batches[2].OpCount != 1 || dest.count() != 401 || a.Status().PendingCount != 0 {
			t.Fatal("batching or convergence", len(page.Batches), dest.count(), a.Status())
		}
	})
	t.Run("user seeks and scans without any background uploads", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given unsent library changes during a scan
			backend := NewMemoryCloudKitBackend()
			a, s := testDevice(t, backend, "a")
			a.BeginLibraryScan()
			s.add(DomainLibrary, 20)
			// When seeking, playing continuously and receiving a quick-change event
			a.NotifyPlaybackEvent("seek")
			a.NotifyPlaybackEvent("heartbeat")
			a.NotifyQuickChange()
			time.Sleep(time.Hour)
			synctest.Wait()
			// Then nothing uploads until scan completion and only one batch is sent
			checkBatches(t, backend, 0)
			if _, err := backend.FetchRecord(t.Context(), "vault-meta"); err != ErrRecordNotFound {
				t.Fatal("suppressed scan wrote remote metadata", err)
			}
			a.EndLibraryScan()
			time.Sleep(4 * time.Second)
			synctest.Wait()
			checkBatches(t, backend, 1)
		})
	})
}

func TestCheckpoints(t *testing.T) {
	t.Run("user receives one encrypted library asset per source and follows replacements", func(t *testing.T) {
		// Given a freshly scanned network library and a second device with no baseline
		b := NewMemoryCloudKitBackend()
		a, store := testDevice(t, b, "desktop")
		tv, dest := testDevice(t, b, "tv")
		store.add(DomainLibrary, 6000)
		// When the source baseline is published
		if err := a.PushLibraryCheckpoint(t.Context(), "nas"); err != nil {
			t.Fatal(err)
		}
		tr := NewCloudKitTransport(b)
		ck, err := tr.PullCheckpoint(t.Context(), "library:nas")
		if err != nil {
			t.Fatal(err)
		}
		if ck.Comp != "zlib" || ck.Enc != "aes-256-gcm-hkdf" {
			t.Fatal("wrong checkpoint format")
		}
		records, err := b.ListRecords(t.Context(), RecordCheckpoint)
		if err != nil || len(records) != 1 || records[0].Asset != nil || records[0].RecordName != "ckpt-library:nas" {
			t.Fatal("incorrect inline record", err)
		}
		r, err := b.FetchRecord(t.Context(), records[0].RecordName)
		if err != nil || len(r.Asset) > 4<<20 {
			t.Fatal("asset size", len(r.Asset), err)
		}
		// Then cold start and incremental replacement both import the full source
		if err := tv.PullRemote(t.Context()); err != nil || dest.count() != 6000 {
			t.Fatal(dest.count(), err)
		}
		store.add(DomainLibrary, 1)
		if err := a.PushLibraryCheckpoint(t.Context(), "nas"); err != nil {
			t.Fatal(err)
		}
		if err := tv.PullRemote(t.Context()); err != nil || dest.count() != 6001 {
			t.Fatal(dest.count(), err)
		}
		if err := tv.PullLibraryCheckpoint(t.Context(), "nas"); err != nil || dest.count() != 6001 {
			t.Fatal(dest.count(), err)
		}
		manifest, err := tr.FetchManifest(t.Context())
		if err != nil || len(manifest.Checkpoints) != 1 || manifest.Checkpoints[0].Generation != 2 {
			t.Fatal(manifest, err)
		}
		checkBatches(t, b, 0)
	})
	t.Run("user recovers an expired zone token from the new baseline and replays later deltas", func(t *testing.T) {
		// Given a saved cursor that becomes invalid when a zone is rebuilt
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		tv, d := testDevice(t, b, "tv")
		if err := tv.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		tr := NewCloudKitTransport(b)
		if err := tr.ResetVault(t.Context()); err != nil {
			t.Fatal(err)
		}
		// When a new checkpoint and a subsequent favorite are available
		s.add(DomainLibrary, 5)
		if err := a.PushLibraryCheckpoint(t.Context(), "nas"); err != nil {
			t.Fatal(err)
		}
		s.out = nil
		s.add(DomainPlayback, 1)
		if err := a.PushPending(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Then both the baseline and suffix arrive, and the new cursor is reusable
		if err := tv.PullRemote(t.Context()); err != nil || d.count() != 6 {
			t.Fatal(d.count(), err)
		}
		if err := tv.PullRemote(t.Context()); err != nil || d.count() != 6 {
			t.Fatal(d.count(), err)
		}
	})
	t.Run("user with a cursor below the minimum restores a checkpoint before reading the suffix", func(t *testing.T) {
		// Given a retained sequence beginning after the checkpoint record
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		tv, d := testDevice(t, b, "tv")
		tr := NewCloudKitTransport(b)
		if err := tr.InitializeVault(t.Context(), VaultManifest{VaultID: "test", MinValidCursor: "2"}); err != nil {
			t.Fatal(err)
		}
		// When old changes are unavailable
		s.add(DomainLibrary, 10)
		if err := a.PushLibraryCheckpoint(t.Context(), "nas"); err != nil {
			t.Fatal(err)
		}
		s.out = nil
		s.add(DomainPlayback, 1)
		if err := a.PushPending(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Then the client restores all records, even those not returned in the delta page
		if err := tv.PullRemote(t.Context()); err != nil || d.count() != 11 {
			t.Fatal(d.count(), err)
		}
	})
}

func TestSchedule(t *testing.T) {
	t.Run("user pauses twice after seeking and only the final pause sends one update", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given a locally saved progress update
			b := NewMemoryCloudKitBackend()
			e, s := testDevice(t, b, "mobile")
			s.add(DomainPlayback, 1)
			// When the user seeks and plays for hours, then pauses twice
			e.NotifyPlaybackEvent("seek")
			e.NotifyPlaybackEvent("heartbeat")
			time.Sleep(2 * time.Hour)
			synctest.Wait()
			checkBatches(t, b, 0)
			e.NotifyPlaybackEvent("pause")
			time.Sleep(500 * time.Millisecond)
			e.NotifyPlaybackEvent("pause")
			time.Sleep(799 * time.Millisecond)
			synctest.Wait()
			checkBatches(t, b, 0)
			// Then the upload is delayed until 800ms after the last pause, with no later heartbeat
			time.Sleep(time.Millisecond)
			synctest.Wait()
			checkBatches(t, b, 1)
			s.add(DomainPlayback, 1)
			time.Sleep(2 * time.Hour)
			synctest.Wait()
			checkBatches(t, b, 1)
			e.Close()
			e.NotifyQuickChange()
			time.Sleep(time.Minute)
			synctest.Wait()
			checkBatches(t, b, 1)
		})
	})
	t.Run("user reconnects after repeated failed uploads without losing an edit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given an incompatible remote vault, plus a local favorite
			b := NewMemoryCloudKitBackend()
			tr := NewCloudKitTransport(b)
			e, s := testDevice(t, b, "a")
			if err := tr.InitializeVault(t.Context(), VaultManifest{VaultID: "other"}); err != nil {
				t.Fatal(err)
			}
			s.add(DomainPlayback, 1)
			failures := make(chan time.Time, 8)
			stop := e.SubscribeStatus(func(status StatusSnapshot) {
				if !status.Syncing && status.LastError != "" {
					failures <- time.Now()
				}
			})
			defer stop()
			// When the conflict persists across the 5, 15, 60 and 300 second backoff windows
			e.NotifyQuickChange()
			time.Sleep(400 * time.Millisecond)
			synctest.Wait()
			if len(failures) != 1 {
				t.Fatal("initial upload not attempted")
			}
			prev := <-failures
			for _, delay := range []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute} {
				time.Sleep(delay)
				synctest.Wait()
				if len(failures) != 1 {
					t.Fatalf("expected one retry after %s", delay)
				}
				now := <-failures
				if now.Sub(prev) != delay {
					t.Fatalf("retry after %s, want %s", now.Sub(prev), delay)
				}
				prev = now
			}
			if e.Status().PendingCount != 1 {
				t.Fatal(e.Status())
			}
			// Then a successful retry clears the error, without an earlier or duplicate upload
			if err := tr.ResetVault(t.Context()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(299 * time.Second)
			synctest.Wait()
			checkBatches(t, b, 0)
			time.Sleep(time.Second)
			synctest.Wait()
			checkBatches(t, b, 1)
			if st := e.Status(); st.Syncing || st.LastError != "" || st.PendingCount != 0 || st.LastSyncedAt == 0 || !st.ICloudAvailable {
				t.Fatal(st)
			}
		})
	})
	t.Run("user receives silent changes on another registered device until unsubscribing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given a registered receiver listening for changes
			b := NewMemoryCloudKitBackend()
			e, s := testDevice(t, b, "a")
			tv, d := testDevice(t, b, "tv")
			if err := tv.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			// When the other device uploads an edit
			s.add(DomainPlayback, 1)
			if err := e.SyncNow(t.Context()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			// Then it arrives without polling and the device list is isolated from snapshot mutation
			st := tv.Status()
			if d.count() != 1 || st.CurrentDeviceID != "tv" || len(st.Devices) != 1 || st.Devices[0].DeviceID != "tv" {
				t.Fatal(st, d.count())
			}
			st.Devices[0].DeviceID = "changed"
			if tv.Status().Devices[0].DeviceID != "tv" {
				t.Fatal("shared status storage")
			}
			tv.Close()
			tr := NewCloudKitTransport(b)
			if err := tr.RemoveDevice(t.Context(), "tv"); err != nil {
				t.Fatal(err)
			}
			s.add(DomainPlayback, 1)
			if err := e.SyncNow(t.Context()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if d.count() != 1 || len(e.Status().Devices) != 0 {
				t.Fatal(e.Status(), d.count())
			}
		})
	})
}

func TestVaultPolicy(t *testing.T) {
	t.Run("user with E2EE disabled cannot send an unencrypted edit to an encrypted vault", func(t *testing.T) {
		// Given an encrypted vault created on another device
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		s.add(DomainPlayback, 1)
		if err := a.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		// When an unconfigured device tries to send directly without pulling
		local := &replica{node: "b", data: map[string]SyncOp{}, cursors: map[string]string{}}
		local.add(DomainPlayback, 1)
		opts := EngineOptions{Store: local, Transport: NewCloudKitTransport(b), Device: DeviceInfo{DeviceID: "b"}, VaultID: "test"}
		e, err := NewEngine(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		// Then its pending record is retained and nothing is uploaded
		if err := e.PushPending(t.Context()); err == nil || e.Status().PendingCount != 1 {
			t.Fatal("unprotected change accepted", err, e.Status())
		}
		checkBatches(t, b, 1)
		opts.Domains = DomainSet{DomainSecrets: true}
		if _, err := NewEngine(opts); err == nil {
			t.Fatal("secrets enabled without keys")
		}
	})
	t.Run("user sees exact pending totals while an upload is paused by a library scan", func(t *testing.T) {
		// Given multiple pages of library changes
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		s.add(DomainLibrary, 405)
		// When a nested scan and a separate quick change overlap
		a.BeginLibraryScan()
		a.BeginLibraryScan()
		a.EndLibraryScan()
		s.add(DomainPlayback, 1)
		if err := a.PushPending(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Then only the favorite goes out while every pending library edit remains visible
		if a.Status().PendingCount != 405 {
			t.Fatal("wrong pending count", a.Status())
		}
		checkBatches(t, b, 1)
	})
	t.Run("user recovers after a wrong key without skipping the failed page", func(t *testing.T) {
		// Given an encrypted batch and a second device using the wrong key
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		s.add(DomainPlayback, 1)
		if err := a.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		tv, d := testDevice(t, b, "tv")
		keys, err := DeriveSubkeys([]byte("0123456789abcdef0123456789abcdef"), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		bad, err := NewEngine(EngineOptions{Store: d, Transport: NewCloudKitTransport(b), Device: DeviceInfo{DeviceID: "tv"}, VaultID: "test", Keys: &keys, PageSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		defer bad.Close()
		// When the credentials are corrected after a failed pull
		if err := bad.SyncNow(t.Context()); err == nil || d.count() != 0 || bad.Status().LastError == "" {
			t.Fatal("accepted wrong key", bad.Status())
		}
		// Then the original batch downloads without cursor loss
		if err := tv.SyncNow(t.Context()); err != nil || d.count() != 1 {
			t.Fatal(err, d.count())
		}
	})
}

func TestForegroundDuringPlayback(t *testing.T) {
	t.Run("user returning to the app pulls immediately without flushing a pending pause early", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given an incoming favorite and a pending local pause
			b := NewMemoryCloudKitBackend()
			a, s := testDevice(t, b, "a")
			tv, d := testDevice(t, b, "tv")
			s.add(DomainPlayback, 2)
			if err := a.PushPending(t.Context()); err != nil {
				t.Fatal(err)
			}
			d.add(DomainPlayback, 1)
			tv.NotifyPlaybackEvent("pause")
			// When a foreground wakeup arrives before the pause has settled
			time.Sleep(400 * time.Millisecond)
			tv.NotifyForeground()
			synctest.Wait()
			// Then only the pull runs immediately and the pending edit waits for its original deadline
			if d.count() != 2 {
				t.Fatal("foreground did not pull")
			}
			checkBatches(t, b, 1)
			time.Sleep(400 * time.Millisecond)
			synctest.Wait()
			checkBatches(t, b, 2)
		})
	})
}
