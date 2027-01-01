package syncv2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const manifestTTL = 5 * time.Minute

type EngineOptions struct {
	Store                  LocalStore
	Transport              SyncTransport
	VaultID                string
	Device                 DeviceInfo
	Clock                  *Clock    // defaults to a clock using Device.DeviceID
	Domains                DomainSet // nil selects DefaultDomains
	Keys                   *KeySet   // nil disables E2EE and prohibits secrets
	KDF                    KDFParams // defaults to recovery key for new encrypted vaults
	PageSize               int
	ForegroundPollInterval time.Duration    // disabled unless positive
	Wakeup                 LANWakeupBackend // optional, requires a vault key
}

type Engine struct {
	opts        EngineOptions
	gate        chan struct{}
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	status      SyncState
	observers   map[uint64]func(StatusSnapshot)
	next        uint64
	scans       int
	scheduler   scheduler
	unsubscribe func()

	// Only accessed while holding gate.
	manifestVerified bool
	devicesPending   bool
	lastManifestAt   time.Time
	minValidCursor   string
	resyncRequired   bool

	// Serialize lifecycle changes and backend calls independently of status
	// and scheduling. A backend may call NotifyWakeup during Start or Stop.
	lifecycle    sync.Mutex
	foreground   bool
	started      bool
	pollCancel   context.CancelFunc
	wakeupActive bool
}

func NewEngine(opts EngineOptions) (*Engine, error) {
	if opts.Store == nil || opts.Transport == nil || !validPart(opts.VaultID) || !validPart(opts.Device.DeviceID) {
		return nil, ErrInvalidRecord
	}
	if opts.Clock == nil {
		c, err := NewClock(opts.Device.DeviceID)
		if err != nil {
			return nil, err
		}
		opts.Clock = c
	}
	if opts.Domains == nil {
		opts.Domains = DefaultDomains()
	} else {
		opts.Domains = maps.Clone(opts.Domains)
	}
	for d := range opts.Domains {
		if !d.Valid() {
			return nil, ErrInvalidRecord
		}
	}
	if opts.Keys == nil && opts.Domains.Enabled(DomainSecrets) {
		return nil, ErrEncryptionRequired
	}
	if k := opts.Keys; k != nil {
		if len(k.EncKey) != 32 || len(k.SecretsKey) != 32 || len(k.MetaKey) != 32 {
			return nil, ErrInvalidKey
		}
		if opts.KDF.Algorithm == EncNone {
			return nil, ErrInvalidKey
		}
		if opts.KDF.SaltB64 == "" {
			opts.KDF.SaltB64 = k.vaultSaltB64
		}
		if k.vaultSaltB64 != "" && opts.KDF.SaltB64 != k.vaultSaltB64 {
			return nil, ErrInvalidKey
		}
		opts.Keys = &KeySet{EncKey: bytes.Clone(k.EncKey), SecretsKey: bytes.Clone(k.SecretsKey), MetaKey: bytes.Clone(k.MetaKey), vaultSaltB64: k.vaultSaltB64}
	} else if opts.KDF.Algorithm != "" && opts.KDF.Algorithm != EncNone {
		return nil, ErrEncryptionRequired
	}
	if opts.KDF.Algorithm == KDFPBKDF2 && opts.KDF.Iterations == 0 {
		opts.KDF.Iterations = DefaultPBKDF2Iterations
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 100
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{opts: opts, gate: make(chan struct{}, 1), ctx: ctx, cancel: cancel, observers: make(map[uint64]func(StatusSnapshot))}
	e.status.Channel = opts.Transport.ID()
	e.status.CurrentDeviceID = opts.Device.DeviceID
	return e, nil
}

func (e *Engine) Status() StatusSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.status
	s.CurrentDeviceID = e.opts.Device.DeviceID
	s.Devices = slices.Clone(s.Devices)
	s.ClockDriftWarn = e.opts.Clock.DriftWarning()
	return s
}

// SubscribeStatus delivers an initial snapshot and returns an unsubscribe
// function. Observers run without the state lock and should return promptly.
func (e *Engine) SubscribeStatus(fn func(StatusSnapshot)) func() {
	if fn == nil {
		return func() {}
	}
	e.mu.Lock()
	e.next++
	id := e.next
	e.observers[id] = fn
	e.mu.Unlock()
	fn(e.Status())
	return func() { e.mu.Lock(); delete(e.observers, id); e.mu.Unlock() }
}

func (e *Engine) publish() {
	e.mu.Lock()
	fns := slices.Collect(maps.Values(e.observers))
	e.mu.Unlock()
	for _, fn := range fns {
		fn(e.Status())
	}
}

func (e *Engine) refreshPending(ctx context.Context) {
	var n int
	var err error
	if counter, ok := e.opts.Store.(PendingCounter); ok {
		n, err = counter.PendingCount(ctx, maps.Clone(e.opts.Domains))
	} else {
		// Adapters without a cheap COUNT can request the unbounded view.
		var ops []SyncOp
		ops, err = e.opts.Store.ReadOutbox(ctx, maps.Clone(e.opts.Domains), 0)
		n = len(ops)
	}
	if err == nil {
		e.mu.Lock()
		e.status.PendingCount = n
		e.mu.Unlock()
	}
}

func (e *Engine) run(ctx context.Context, work func(context.Context) error) error {
	select {
	case <-e.ctx.Done():
		return context.Canceled
	case <-ctx.Done():
		return ctx.Err()
	case e.gate <- struct{}{}:
	}
	return e.runAcquired(ctx, work)
}

func (e *Engine) runAcquired(ctx context.Context, work func(context.Context) error) (err error) {
	defer func() { <-e.gate }()
	if e.ctx.Err() != nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(e.ctx, cancel)
	defer stop()
	e.mu.Lock()
	e.status.Syncing = true
	e.mu.Unlock()
	e.refreshPending(ctx)
	e.publish()
	err = e.opts.Transport.Available(ctx)
	if e.opts.Transport.ID() == "icloud" {
		e.mu.Lock()
		e.status.ICloudAvailable = err == nil
		e.status.ICloudReason = ""
		if err != nil {
			e.status.ICloudReason = err.Error()
		}
		e.mu.Unlock()
	}
	if err == nil {
		err = work(ctx)
		if errors.Is(err, ErrVaultMismatch) || errors.Is(err, ErrRecordNotFound) {
			e.manifestVerified = false
		}
	}
	e.refreshPending(ctx)
	e.mu.Lock()
	e.status.Syncing = false
	if err == nil {
		e.status.LastSyncedAt = time.Now().UnixMilli()
		e.status.LastError = ""
	} else {
		e.status.LastError = err.Error()
	}
	e.mu.Unlock()
	e.publish()
	return err
}

func (e *Engine) SyncNow(ctx context.Context) error {
	return e.syncNow(ctx, true)
}

func (e *Engine) syncNow(ctx context.Context, refreshManifest bool) error {
	return e.run(ctx, func(ctx context.Context) error {
		if err := e.pull(ctx, refreshManifest); err != nil {
			return err
		}
		return e.push(ctx, false)
	})
}

// RefreshManifest verifies the remote vault and updates Status().Devices
// without transferring deltas or advancing the local cursor.
func (e *Engine) RefreshManifest(ctx context.Context) error {
	return e.run(ctx, func(ctx context.Context) error {
		_, err := e.manifest(ctx)
		return err
	})
}

func (e *Engine) PullRemote(ctx context.Context) error {
	return e.run(ctx, func(ctx context.Context) error { return e.pull(ctx, false) })
}

func (e *Engine) PushPending(ctx context.Context) error {
	return e.run(ctx, func(ctx context.Context) error {
		return e.push(ctx, true)
	})
}

func (e *Engine) manifest(ctx context.Context) (VaultManifest, error) {
	return e.loadManifest(ctx, false)
}

func (e *Engine) loadManifest(ctx context.Context, metaOnly bool) (VaultManifest, error) {
	// A failed refresh must never leave an earlier verification usable.
	e.manifestVerified = false
	t := e.opts.Transport
	fetch := t.FetchManifest
	if metaOnly {
		fetch = t.FetchVaultMeta
	}
	m, err := fetch(ctx)
	if errors.Is(err, ErrRecordNotFound) {
		if init, ok := t.(interface {
			InitializeVault(context.Context, VaultManifest) error
		}); ok {
			kdf := e.opts.KDF
			if kdf.Algorithm == "" {
				kdf.Algorithm = EncNone
				if e.opts.Keys != nil {
					kdf.Algorithm = KDFRecoveryKey
				}
			}
			err = init.InitializeVault(ctx, VaultManifest{VaultID: e.opts.VaultID, KDF: kdf, KeyVersion: 1})
			if err == nil || errors.Is(err, ErrRecordConflict) {
				m, err = fetch(ctx)
			}
		}
	}
	if err != nil {
		return VaultManifest{}, err
	}
	if m.VaultID != e.opts.VaultID {
		return VaultManifest{}, ErrVaultMismatch
	}
	if m.KDF.Algorithm != "" && m.KDF.Algorithm != EncNone && e.opts.Keys == nil {
		return VaultManifest{}, ErrEncryptionRequired
	}
	if m.KDF.Algorithm == EncNone && e.opts.Keys != nil {
		return VaultManifest{}, ErrVaultMismatch
	}
	local := e.opts.KDF
	if local.SaltB64 != "" && m.KDF.SaltB64 != "" && local.SaltB64 != m.KDF.SaltB64 {
		return VaultManifest{}, ErrVaultMismatch
	}
	if local.Algorithm != "" && local != m.KDF {
		return VaultManifest{}, ErrVaultMismatch
	}
	e.devicesPending = metaOnly
	if !metaOnly {
		e.mu.Lock()
		e.status.Devices = slices.Clone(m.Devices)
		e.mu.Unlock()
	}
	e.lastManifestAt = time.Now()
	e.manifestVerified = true
	// Start and RefreshManifest can learn about an expired cursor without
	// pulling. Preserve that information for the next incremental pull.
	e.minValidCursor = m.MinValidCursor
	e.resyncRequired = m.ResyncRequired
	return m, nil
}

func (e *Engine) scanning() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.scans > 0 }

func validateOp(op SyncOp, domain Domain) error {
	if op.Domain != domain || !domain.Valid() || op.HLC.Validate() != nil || op.Kind == "" || op.EntityKey == "" || len(op.Payload) > 0 && !json.Valid(op.Payload) {
		return ErrInvalidRecord
	}
	return nil
}

func (e *Engine) push(ctx context.Context, checkManifest bool) error {
	store := e.opts.Store
	pushed := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		domains := maps.Clone(e.opts.Domains)
		if e.scanning() {
			delete(domains, DomainLibrary)
		}
		ops, err := store.ReadOutbox(ctx, domains, MaxBatchOps)
		if err != nil {
			return err
		}
		if len(ops) == 0 {
			if pushed {
				e.nudge()
			}
			return nil
		}
		// A suppressed scan or an empty outbox must not create a remote vault.
		if checkManifest && !e.manifestVerified {
			if _, err := e.manifest(ctx); err != nil {
				return err
			}
		}
		groups := make(map[Domain][]SyncOp)
		for _, op := range ops {
			if !domains.Enabled(op.Domain) || validateOp(op, op.Domain) != nil {
				return ErrInvalidRecord
			}
			groups[op.Domain] = append(groups[op.Domain], op)
		}
		for _, d := range allDomains {
			for chunk := range slices.Chunk(groups[d], MaxBatchOps) {
				if d == DomainLibrary && e.scanning() {
					break
				}
				if err := e.pushBatch(ctx, d, chunk); err != nil {
					return err
				}
				pushed = true
				if err := store.AckOutbox(ctx, chunk); err != nil {
					return err
				}
			}
		}
	}
}

func (e *Engine) pushBatch(ctx context.Context, d Domain, ops []SyncOp) error {
	payload := DeltaBatchPayload{DeviceID: e.opts.Device.DeviceID, Ops: ops}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	id, err := randomID("batch_")
	if err != nil {
		return err
	}
	env, err := SealEnvelope(e.opts.Keys, e.opts.VaultID, d, KindDeltaBatch, id, data)
	if err != nil {
		return err
	}
	h := ops[0].HLC
	for _, op := range ops[1:] {
		if CompareHLC(op.HLC, h) > 0 {
			h = op.HLC
		}
	}
	return e.opts.Transport.PushDeltas(ctx, DeltaBatch{ID: id, DeviceID: payload.DeviceID, Domain: d, HLC: h, OpCount: len(ops), Envelope: env})
}

func (e *Engine) readBatch(b DeltaBatch) ([]SyncOp, error) {
	if err := validateBatch(b); err != nil {
		return nil, err
	}
	if b.Envelope.VaultID != e.opts.VaultID {
		return nil, ErrVaultMismatch
	}
	if !e.opts.Domains.Enabled(b.Domain) {
		return nil, nil
	}
	data, err := OpenEnvelope(e.opts.Keys, b.Envelope)
	if err != nil {
		return nil, err
	}
	var payload DeltaBatchPayload
	if json.Unmarshal(data, &payload) != nil || len(payload.Ops) != b.OpCount || payload.DeviceID != b.DeviceID {
		return nil, ErrInvalidRecord
	}
	for _, op := range payload.Ops {
		if err := validateOp(op, b.Domain); err != nil {
			return nil, err
		}
	}
	return payload.Ops, nil
}

// Separate cursors let newly enabled domains catch up without silently
// discarding records skipped while disabled.
func (e *Engine) cursorScope() string {
	s := "delta:" + e.opts.VaultID
	for _, d := range allDomains {
		if e.opts.Domains.Enabled(d) {
			s += ":" + string(d)
		}
	}
	return s
}

func staleCursor(cursor, minimum string) bool {
	if minimum == "" {
		return false
	}
	if cursor == "" {
		return true
	}
	a, err := strconv.ParseUint(cursor, 10, 64)
	b, err2 := strconv.ParseUint(minimum, 10, 64)
	return err == nil && err2 == nil && a < b
}

func (e *Engine) pull(ctx context.Context, refreshManifest bool) error {
	t, s := e.opts.Transport, e.opts.Store
	scope := e.cursorScope()
	cursor, err := s.GetCursor(ctx, t.ID(), scope)
	if err != nil {
		return err
	}
	resync := false
	if refreshManifest || !e.manifestVerified || cursor == "" || time.Since(e.lastManifestAt) >= manifestTTL ||
		e.resyncRequired || staleCursor(cursor, e.minValidCursor) {
		m, err := e.manifest(ctx)
		if err != nil {
			return err
		}
		resync = m.ResyncRequired || staleCursor(cursor, m.MinValidCursor)
		if cursor == "" || resync {
			if err := e.importBaselines(ctx, m.Checkpoints, resync); err != nil {
				e.manifestVerified = false
				return err
			}
		}
		if resync {
			cursor = m.MinValidCursor
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := t.PullDeltas(ctx, cursor, e.opts.PageSize)
		if err != nil {
			return err
		}
		if page.ResyncRequired || staleCursor(cursor, page.MinValidCursor) {
			if resync {
				return ErrResyncRequired
			}
			m, err := e.manifest(ctx)
			if err != nil {
				return err
			}
			if err := e.importBaselines(ctx, m.Checkpoints, true); err != nil {
				return err
			}
			cursor = page.MinValidCursor
			if cursor == "" {
				cursor = m.MinValidCursor
			}
			resync = true
			continue
		}
		if page.HasMore && (page.NextCursor == "" || page.NextCursor == cursor) {
			return fmt.Errorf("%w: non-advancing cursor", ErrInvalidRecord)
		}
		if err := e.importBaselines(ctx, page.Checkpoints, false); err != nil {
			return err
		}
		var incoming []SyncOp
		for _, b := range page.Batches {
			ops, err := e.readBatch(b)
			if err != nil {
				return err
			}
			incoming = append(incoming, ops...)
		}
		if len(incoming) > 0 {
			for _, op := range incoming {
				e.opts.Clock.Receive(op.HLC)
			}
			if err := s.ApplyOps(ctx, incoming); err != nil {
				return err
			}
		}
		if page.NextCursor != "" {
			cursor = page.NextCursor
		}
		if err := s.SetCursor(ctx, t.ID(), scope, cursor); err != nil {
			return err
		}
		e.resyncRequired = false
		if !page.HasMore {
			break
		}
	}
	// A returning device can use its cursor immediately. Defer the zone-wide
	// listing until the changes are visible. New or expired cursors already
	// loaded the full manifest before importing their baselines.
	if e.devicesPending {
		if _, err := e.manifest(ctx); err != nil {
			return err
		}
	}
	return s.GCTombstones(ctx, time.Now().Add(-TombstoneRetention).UnixMilli())
}

func (e *Engine) importBaselines(ctx context.Context, metas []CheckpointMeta, force bool) error {
	for _, m := range metas {
		if !e.opts.Domains.Enabled(m.Domain) {
			continue
		}
		scope := "checkpoint:" + e.opts.VaultID + ":" + m.Scope
		generation := strconv.FormatInt(m.Generation, 10)
		if !force {
			prev, err := e.opts.Store.GetCursor(ctx, e.opts.Transport.ID(), scope)
			if err != nil {
				return err
			}
			if prev == generation {
				continue
			}
		}
		if err := e.importCheckpoint(ctx, m.Domain, m.Scope); err != nil {
			return err
		}
		if err := e.opts.Store.SetCursor(ctx, e.opts.Transport.ID(), scope, generation); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) importCheckpoint(ctx context.Context, d Domain, scope string) error {
	env, err := e.opts.Transport.PullCheckpoint(ctx, scope)
	if err != nil {
		return err
	}
	if env.VaultID != e.opts.VaultID {
		return ErrVaultMismatch
	}
	if env.ID != scope || env.Domain != d || env.Kind != KindCheckpoint {
		return ErrInvalidRecord
	}
	data, err := OpenEnvelope(e.opts.Keys, env)
	if err != nil {
		return err
	}
	var p CheckpointPayload
	if json.Unmarshal(data, &p) != nil || p.Domain != d {
		return ErrInvalidRecord
	}
	if strings.HasPrefix(scope, "library:") && (d != DomainLibrary || scope != "library:"+p.SourceID || p.SourceID == "") {
		return ErrInvalidRecord
	}
	for _, op := range p.Ops {
		if err := validateOp(op, d); err != nil {
			return err
		}
		e.opts.Clock.Receive(op.HLC)
	}
	return e.opts.Store.ImportDomainCheckpoint(ctx, p)
}

func (e *Engine) PullLibraryCheckpoint(ctx context.Context, sourceID string) error {
	if !validPart(sourceID) || !e.opts.Domains.Enabled(DomainLibrary) {
		return ErrInvalidRecord
	}
	return e.run(ctx, func(ctx context.Context) error { return e.importCheckpoint(ctx, DomainLibrary, "library:"+sourceID) })
}

func (e *Engine) PushLibraryCheckpoint(ctx context.Context, sourceID string) error {
	if !validPart(sourceID) || !e.opts.Domains.Enabled(DomainLibrary) {
		return ErrInvalidRecord
	}
	return e.run(ctx, func(ctx context.Context) error {
		if e.scanning() {
			return errors.New("syncv2: library scan in progress")
		}
		m, err := e.manifest(ctx)
		if err != nil {
			return err
		}
		p, err := e.opts.Store.ExportDomainCheckpoint(ctx, DomainLibrary, sourceID)
		if err != nil {
			return err
		}
		if p.Domain != DomainLibrary || p.SourceID != sourceID {
			return ErrInvalidRecord
		}
		for _, op := range p.Ops {
			if err := validateOp(op, DomainLibrary); err != nil {
				return err
			}
		}
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		scope := "library:" + sourceID
		env, err := SealEnvelope(e.opts.Keys, e.opts.VaultID, DomainLibrary, KindCheckpoint, scope, data)
		if err != nil {
			return err
		}
		meta := CheckpointMeta{Scope: scope, Domain: DomainLibrary, Generation: 1, UpdatedAt: time.Now().UnixMilli()}
		for _, prev := range m.Checkpoints {
			if prev.Scope == scope {
				meta.Generation = prev.Generation + 1
			}
		}
		if err := e.opts.Transport.PushCheckpoint(ctx, meta, env); err != nil {
			return err
		}
		if err := e.opts.Store.SetCursor(ctx, e.opts.Transport.ID(), "checkpoint:"+e.opts.VaultID+":"+scope, strconv.FormatInt(meta.Generation, 10)); err != nil {
			return err
		}
		e.nudge()
		return nil
	})
}
