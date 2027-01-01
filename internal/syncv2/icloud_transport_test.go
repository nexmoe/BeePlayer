package syncv2

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"
)

func TestCloudKit(t *testing.T) {
	t.Run("user retries a saved batch without creating duplicate records", func(t *testing.T) {
		// Given a vault with one saved batch
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		s.add(DomainPlayback, 1)
		if err := a.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		tr := NewCloudKitTransport(b)
		page, err := tr.PullDeltas(t.Context(), "", 0)
		if err != nil || len(page.Batches) != 1 {
			t.Fatal(err)
		}
		batch := page.Batches[0]
		// When retrying the same record, changing immutable content, or exceeding the batch size
		if err := tr.PushDeltas(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
		batch.Envelope.CT = "corrupt"
		if err := tr.PushDeltas(t.Context(), batch); !errors.Is(err, ErrRecordConflict) {
			t.Fatal(err)
		}
		batch.OpCount = 201
		if err := tr.PushDeltas(t.Context(), batch); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal(err)
		}
		batch.OpCount = 1
		batch.Domain = DomainSecrets
		batch.Envelope.Domain = DomainSecrets
		batch.Envelope.Enc = EncNone
		if err := tr.PushDeltas(t.Context(), batch); !errors.Is(err, ErrEncryptionRequired) {
			t.Fatal(err)
		}
		// Then the original record remains intact and the token has not advanced
		checkBatches(t, b, 1)
		next, err := tr.PullDeltas(t.Context(), page.NextCursor, 10)
		if err != nil || len(next.Batches) != 0 || next.NextCursor != page.NextCursor {
			t.Fatal(next, err)
		}
	})
	t.Run("user can enable an optional domain later without losing its older changes", func(t *testing.T) {
		// Given a sender with every domain enabled and a receiver with the defaults
		b := NewMemoryCloudKitBackend()
		tr := NewCloudKitTransport(b)
		key, err := DeriveSubkeys(make([]byte, 32), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		domains := DomainSet{DomainPlayback: true, DomainLibrary: true, DomainSettings: true, DomainSecrets: true, DomainPluginsReview: true}
		_, source := testDevice(t, b, "src")
		tv, dest := testDevice(t, b, "tv")
		opts := EngineOptions{Store: source, Device: DeviceInfo{DeviceID: "src"}, VaultID: "test", Transport: tr, Domains: domains, Keys: &key}
		a, err := NewEngine(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		for _, d := range allDomains {
			source.add(d, 1)
		}
		// When all changes are sent together and the TV initially skips two domains
		if err := a.PushPending(t.Context()); err != nil {
			t.Fatal(err)
		}
		checkBatches(t, b, 5)
		if err := tv.PullRemote(t.Context()); err != nil || dest.count() != 3 {
			t.Fatal(dest.count(), err)
		}
		// Then opting in receives both skipped records
		opts.Store = dest
		opts.Device.DeviceID = "tv"
		updated, err := NewEngine(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer updated.Close()
		if err := updated.PullRemote(t.Context()); err != nil || dest.count() != 5 {
			t.Fatal(dest.count(), err)
		}
	})
	t.Run("user retains unsent edits during cancellation and iCloud outages", func(t *testing.T) {
		// Given a queued edit on an unavailable platform
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		s.add(DomainPlayback, 1)
		tr := NewCloudKitTransport(nil)
		offline, err := NewEngine(EngineOptions{Store: s, Transport: tr, VaultID: "test", Device: DeviceInfo{DeviceID: "a"}})
		if err != nil {
			t.Fatal(err)
		}
		defer offline.Close()
		// When attempting a sync without iCloud or after cancellation
		if err := offline.SyncNow(t.Context()); !errors.Is(err, ErrICloudUnavailable) || offline.Status().ICloudAvailable || offline.Status().ICloudReason == "" {
			t.Fatal(err, offline.Status())
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := a.SyncNow(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if _, err := b.FetchRecord(ctx, "vault-meta"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err := b.ResetZone(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		// Then the edit stays available when service returns
		if err := a.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		checkBatches(t, b, 1)
	})
	t.Run("user never imports a substituted source asset or a mislabelled credential record", func(t *testing.T) {
		// Given authenticated data whose outer and inner identities disagree
		b := NewMemoryCloudKitBackend()
		tr := NewCloudKitTransport(b)
		e, s := testDevice(t, b, "reader")
		keys, err := DeriveSubkeys(make([]byte, 32), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.InitializeVault(t.Context(), VaultManifest{VaultID: "test"}); err != nil {
			t.Fatal(err)
		}
		// When an encrypted batch contains a record belonging to another domain
		data, err := json.Marshal(DeltaBatchPayload{DeviceID: "sender", Ops: []SyncOp{{Domain: DomainSecrets, Kind: "token", EntityKey: "source", HLC: HLC{1, 0, "sender"}}}})
		if err != nil {
			t.Fatal(err)
		}
		env, err := SealEnvelope(&keys, "test", DomainPlayback, KindDeltaBatch, "bad", data)
		if err != nil {
			t.Fatal(err)
		}
		batch := DeltaBatch{ID: "bad", DeviceID: "sender", Domain: DomainPlayback, HLC: HLC{1, 0, "sender"}, OpCount: 1, Envelope: env}
		if err := tr.PushDeltas(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
		if err := e.PullRemote(t.Context()); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal(err)
		}
		// Then it and a similarly swapped source are rejected before reaching storage
		ck, err := SealEnvelope(&keys, "test", DomainLibrary, KindCheckpoint, "library:one", []byte(`{"domain":"library","source_id":"two"}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.PushCheckpoint(t.Context(), CheckpointMeta{Domain: DomainLibrary, Scope: "library:one", Generation: 1}, ck); err != nil {
			t.Fatal(err)
		}
		if err := e.PullLibraryCheckpoint(t.Context(), "one"); !errors.Is(err, ErrInvalidRecord) || s.count() != 0 {
			t.Fatal(err, s.count())
		}
	})
	t.Run("user converges after two simultaneous edits despite two hours of clock skew on each device", func(t *testing.T) {
		// Given concurrent edits to the same item at different physical times
		b := NewMemoryCloudKitBackend()
		a, x := testDevice(t, b, "a")
		c, y := testDevice(t, b, "c")
		x.add(DomainPlayback, 1)
		y.add(DomainPlayback, 1)
		now := time.Now()
		for _, s := range []*replica{x, y} {
			stamp := now.Add(-2 * time.Hour)
			if s == y {
				stamp = now.Add(2 * time.Hour)
			}
			s.out[0].HLC.PhysicalMS = uint64(stamp.UnixMilli())
			s.out[0].Payload = json.RawMessage(`"` + s.node + `"`)
			s.data["1"] = s.out[0]
		}
		// When both writers race to initialize and push, then reconcile
		done := make(chan error, 2)
		for _, e := range []*Engine{a, c} {
			go func() { done <- e.SyncNow(t.Context()) }()
		}
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		for _, e := range []*Engine{a, c} {
			if err := e.SyncNow(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		// Then the remote timestamp remains globally ordered and forward drift is visible
		if string(x.data["1"].Payload) != `"c"` || CompareRecord(x.data["1"], y.data["1"]) != 0 || !a.Status().ClockDriftWarn {
			t.Fatal(x.data, y.data, a.Status())
		}
	})
	t.Run("user retains deletion markers for the full ninety days", func(t *testing.T) {
		// Given one expired marker and one that is still needed
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		for _, n := range []int{89, 91} {
			v := SyncOp{Deleted: true, HLC: HLC{uint64(time.Now().Add(-time.Duration(n) * 24 * time.Hour).UnixMilli()), 0, "a"}}
			s.data[strconv.Itoa(n)] = v
		}
		// When the device reconciles its remote state
		if err := a.SyncNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Then only the expired deletion is collected
		if s.count() != 1 || !s.data["89"].Deleted {
			t.Fatal(s.data)
		}
	})
}

func TestConcurrentCheckpoint(t *testing.T) {
	t.Run("user cannot silently overwrite another device's newer source baseline", func(t *testing.T) {
		// Given two editors that fetched the same previous generation
		b := NewMemoryCloudKitBackend()
		tr := NewCloudKitTransport(b)
		key, err := DeriveSubkeys(make([]byte, 32), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		meta := CheckpointMeta{Scope: "library:shared", Domain: DomainLibrary, Generation: 1}
		original, err := SealEnvelope(&key, "test", meta.Domain, KindCheckpoint, meta.Scope, []byte("original"))
		if err != nil {
			t.Fatal(err)
		}
		other, err := SealEnvelope(&key, "test", meta.Domain, KindCheckpoint, meta.Scope, []byte("other"))
		if err != nil {
			t.Fatal(err)
		}
		// When the first save succeeds but the second still tries to write generation one
		if err := tr.PushCheckpoint(t.Context(), meta, original); err != nil {
			t.Fatal(err)
		}
		// Then the conflict surfaces and the winning data remains accessible
		if err := tr.PushCheckpoint(t.Context(), meta, other); !errors.Is(err, ErrRecordConflict) {
			t.Fatalf("stale source overwrite: %v", err)
		}
		got, err := tr.PullCheckpoint(t.Context(), meta.Scope)
		if err != nil || got != original {
			t.Fatal("lost original", err)
		}
	})
}

func TestTransportErrors(t *testing.T) {
	t.Run("user gets clean unavailable errors on management operations without a bridge", func(t *testing.T) {
		// Given no native iCloud backend
		tr := NewCloudKitTransport(nil)
		ctx := t.Context()
		// When attempting account and device operations
		_, subErr := tr.SubscribeWakeup(ctx, func() {})
		_, pullErr := tr.PullDeltas(ctx, "", 5)
		_, assetErr := tr.PullCheckpoint(ctx, "library:home")
		// Then none can silently succeed
		for _, err := range []error{subErr, pullErr, assetErr, tr.Available(ctx), tr.RegisterDevice(ctx, DeviceInfo{DeviceID: "a"}), tr.RemoveDevice(ctx, "a"), tr.ResetVault(ctx)} {
			if !errors.Is(err, ErrICloudUnavailable) {
				t.Fatal(err)
			}
		}
	})
	t.Run("user cannot register empty devices, mix domains or send incomplete checkpoints", func(t *testing.T) {
		// Given a new zone and an empty store
		ctx := t.Context()
		b := NewMemoryCloudKitBackend()
		tr := NewCloudKitTransport(b)
		a, s := testDevice(t, b, "a")
		// When a malformed device or domain definition is provided
		if _, err := tr.SubscribeWakeup(ctx, nil); err == nil {
			t.Fatal("nil callback accepted")
		}
		if _, err := tr.PullCheckpoint(ctx, "missing"); !errors.Is(err, ErrRecordNotFound) {
			t.Fatal(err)
		}
		for _, err := range []error{tr.InitializeVault(ctx, VaultManifest{}), tr.RegisterDevice(ctx, DeviceInfo{}), tr.RemoveDevice(ctx, ""), tr.RemoveDevice(ctx, "absent"), tr.PushCheckpoint(ctx, CheckpointMeta{}, Envelope{}), a.PullLibraryCheckpoint(ctx, ""), a.PushLibraryCheckpoint(ctx, "")} {
			if err == nil {
				t.Fatal("invalid operation accepted")
			}
		}
		opts := EngineOptions{Transport: tr, Store: s, VaultID: "vault", Device: DeviceInfo{DeviceID: "client"}}
		for _, invalid := range []EngineOptions{{}, {Store: s, Transport: tr, VaultID: "vault", Device: DeviceInfo{DeviceID: "BAD"}}} {
			if _, err := NewEngine(invalid); err == nil {
				t.Fatal("accepted incomplete engine")
			}
		}
		opts.Domains = DomainSet{"invalid": true}
		if _, err := NewEngine(opts); err == nil {
			t.Fatal("accepted unknown domain")
		}
		opts.Domains = nil
		opts.Keys = &KeySet{}
		if _, err := NewEngine(opts); err == nil {
			t.Fatal("accepted empty keys")
		}
		opts.Keys = nil
		opts.KDF.Algorithm = KDFPBKDF2
		if _, err := NewEngine(opts); err == nil {
			t.Fatal("accepted missing keys")
		}
		// Then there are no remote records
		page, err := b.FetchChanges(ctx, "", 100)
		if err != nil || len(page.Records) != 0 {
			t.Fatal(page, err)
		}
	})
	t.Run("user sees a broken record instead of advancing past unreadable cloud data", func(t *testing.T) {
		// Given an interrupted or incompatible device write
		b := NewMemoryCloudKitBackend()
		a, s := testDevice(t, b, "a")
		ctx := t.Context()
		if err := a.SyncNow(ctx); err != nil {
			t.Fatal(err)
		}
		// When a corrupt batch or a malformed replacement checkpoint is encountered
		if err := b.SaveRecord(ctx, CKRecord{RecordType: RecordBatch, RecordName: "batch-broken", Data: []byte("{")}); err != nil {
			t.Fatal(err)
		}
		if err := a.SyncNow(ctx); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal(err)
		}
		if err := b.DeleteRecord(ctx, "batch-broken"); err != nil {
			t.Fatal(err)
		}
		if err := b.SaveRecord(ctx, CKRecord{RecordType: RecordCheckpoint, RecordName: "ckpt-library:home", Data: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
		// Then no unverified values can be applied
		if err := a.PullRemote(ctx); !errors.Is(err, ErrInvalidRecord) || s.count() != 0 {
			t.Fatal(err, s.count())
		}
		if err := a.PullLibraryCheckpoint(ctx, "home"); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal(err)
		}
	})
}
