package syncv2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	CloudKitZone         = "BeePlayerSyncZone"
	CloudKitSubscription = "BeePlayerSyncV2"
	RecordVaultMeta      = "SyncVaultMeta"
	RecordDevice         = "SyncDevice"
	RecordBatch          = "SyncBatch"
	RecordCheckpoint     = "SyncCheckpoint"
	vaultRecordName      = "vault-meta"
)

var (
	ErrRecordNotFound = errors.New("syncv2: CloudKit record not found")
	ErrRecordConflict = errors.New("syncv2: CloudKit record conflict")
	ErrTokenExpired   = errors.New("syncv2: CloudKit change token expired")
)

// CKRecord maps Data to the inline data field, Asset to the file-backed
// asset field. ListRecords and FetchChanges deliberately omit asset bytes.
type CKRecord struct {
	RecordType string
	RecordName string
	Data       []byte
	Asset      []byte
}

type CKChanges struct {
	Records []CKRecord
	Token   string
	More    bool
}

// CloudKitBackend operates on BeePlayerSyncZone in the private database.
// SaveRecord must enforce create-only semantics for vault-meta and immutable
// batches. Tokens are opaque serialized CKServerChangeToken values.
type CloudKitBackend interface {
	Available(context.Context) error
	FetchRecord(ctx context.Context, name string) (CKRecord, error)
	ListRecords(ctx context.Context, recordTypes ...string) ([]CKRecord, error)
	SaveRecord(context.Context, CKRecord) error
	DeleteRecord(ctx context.Context, name string) error
	FetchChanges(ctx context.Context, token string, limit int) (CKChanges, error)
	Subscribe(context.Context, func()) (func(), error)
	ResetZone(context.Context) error
}

type CloudKitTransport struct{ backend CloudKitBackend }

var _ SyncTransport = (*CloudKitTransport)(nil)

func NewCloudKitTransport(backend CloudKitBackend) *CloudKitTransport {
	if backend == nil {
		backend = unavailableBackend{"CloudKit backend not configured"}
	}
	return &CloudKitTransport{backend: backend}
}

func NewICloudTransport() *CloudKitTransport {
	return NewCloudKitTransport(NewPlatformCloudKitBackend())
}

func (t *CloudKitTransport) ID() string { return "icloud" }
func (t *CloudKitTransport) Available(ctx context.Context) error {
	if t.backend == nil {
		return ErrICloudUnavailable
	}
	return t.backend.Available(ctx)
}

// InitializeVault creates the fixed metadata record once. Concurrent first
// writers must re-read the winning manifest before sending any user data.
func (t *CloudKitTransport) InitializeVault(ctx context.Context, m VaultManifest) error {
	if !validPart(m.VaultID) {
		return ErrVaultMismatch
	}
	m.Devices = nil
	m.Checkpoints = nil
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return t.backend.SaveRecord(ctx, CKRecord{RecordType: RecordVaultMeta, RecordName: vaultRecordName, Data: data})
}

func (t *CloudKitTransport) FetchVaultMeta(ctx context.Context) (VaultManifest, error) {
	var m VaultManifest
	r, err := t.backend.FetchRecord(ctx, vaultRecordName)
	if err != nil {
		return m, err
	}
	if r.RecordType != RecordVaultMeta || json.Unmarshal(r.Data, &m) != nil || !validPart(m.VaultID) {
		return VaultManifest{}, ErrInvalidRecord
	}
	m.Devices = nil
	m.Checkpoints = nil
	return m, nil
}

func (t *CloudKitTransport) FetchManifest(ctx context.Context) (VaultManifest, error) {
	m, err := t.FetchVaultMeta(ctx)
	if err != nil {
		return VaultManifest{}, err
	}
	// Apple backends enumerate zone changes from the beginning to list records.
	// Collect both types in the same pass, regardless of the number of pages.
	records, err := t.backend.ListRecords(ctx, RecordDevice, RecordCheckpoint)
	if err != nil {
		return VaultManifest{}, err
	}
	for _, r := range records {
		switch r.RecordType {
		case RecordDevice:
			var d DeviceInfo
			if json.Unmarshal(r.Data, &d) != nil || r.RecordName != "dev-"+d.DeviceID {
				return VaultManifest{}, ErrInvalidRecord
			}
			m.Devices = append(m.Devices, d)
		case RecordCheckpoint:
			meta, err := unpackCheckpointMeta(r)
			if err != nil {
				return VaultManifest{}, err
			}
			m.Checkpoints = append(m.Checkpoints, meta)
		default:
			return VaultManifest{}, ErrInvalidRecord
		}
	}
	slices.SortFunc(m.Devices, func(a, b DeviceInfo) int { return strings.Compare(a.DeviceID, b.DeviceID) })
	slices.SortFunc(m.Checkpoints, func(a, b CheckpointMeta) int { return strings.Compare(a.Scope, b.Scope) })
	return m, nil
}

func validateBatch(b DeltaBatch) error {
	e := b.Envelope
	if b.OpCount < 1 || b.OpCount > MaxBatchOps || !validPart(b.DeviceID) || b.HLC.Validate() != nil || b.Domain != e.Domain || b.ID != e.ID || e.Kind != KindDeltaBatch || !e.validHeader() {
		return ErrInvalidRecord
	}
	if e.Domain == DomainSecrets && e.Enc != EncAES256GCMHKDF {
		return ErrEncryptionRequired
	}
	return nil
}

func batchName(b DeltaBatch) string { return "batch-" + b.HLC.String() + "-" + b.ID }
func (t *CloudKitTransport) PushDeltas(ctx context.Context, b DeltaBatch) error {
	if err := validateBatch(b); err != nil {
		return err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return t.backend.SaveRecord(ctx, CKRecord{RecordType: RecordBatch, RecordName: batchName(b), Data: data})
}

func (t *CloudKitTransport) PullDeltas(ctx context.Context, cursor string, limit int) (DeltaPage, error) {
	changes, err := t.backend.FetchChanges(ctx, cursor, limit)
	if errors.Is(err, ErrTokenExpired) {
		return DeltaPage{ResyncRequired: true}, nil
	}
	if err != nil {
		return DeltaPage{}, err
	}
	page := DeltaPage{NextCursor: changes.Token, HasMore: changes.More}
	for _, r := range changes.Records {
		switch r.RecordType {
		case RecordBatch:
			var b DeltaBatch
			if json.Unmarshal(r.Data, &b) != nil || validateBatch(b) != nil || batchName(b) != r.RecordName {
				return DeltaPage{}, ErrInvalidRecord
			}
			page.Batches = append(page.Batches, b)
		case RecordCheckpoint:
			meta, err := unpackCheckpointMeta(r)
			if err != nil {
				return DeltaPage{}, err
			}
			page.Checkpoints = append(page.Checkpoints, meta)
		}
	}
	return page, nil
}

func unpackCheckpointMeta(r CKRecord) (CheckpointMeta, error) {
	var m CheckpointMeta
	if r.RecordType != RecordCheckpoint || json.Unmarshal(r.Data, &m) != nil || r.RecordName != "ckpt-"+m.Scope || !m.Domain.Valid() || !validPart(m.Scope) || m.ByteSize <= 0 {
		return m, ErrInvalidRecord
	}
	return m, nil
}

// A generation identifies exactly one asset. If two devices computed the
// same successor, the losing writer has to pull and merge the winning record.
func checkCheckpointUpdate(old, next CKRecord) error {
	before, err := unpackCheckpointMeta(old)
	if err != nil {
		return err
	}
	after, err := unpackCheckpointMeta(next)
	if err != nil {
		return err
	}
	if after.Generation <= before.Generation || after.Domain != before.Domain {
		return ErrRecordConflict
	}
	return nil
}

func (t *CloudKitTransport) PushCheckpoint(ctx context.Context, m CheckpointMeta, e Envelope) error {
	if !e.validHeader() || m.Scope != e.ID || m.Domain != e.Domain || e.Kind != KindCheckpoint {
		return ErrInvalidRecord
	}
	if e.Domain == DomainSecrets && e.Enc != EncAES256GCMHKDF {
		return ErrEncryptionRequired
	}
	if e.Domain == DomainLibrary && e.Comp != CompZlib {
		return ErrInvalidEnvelope
	}
	if m.Generation < 1 {
		return ErrInvalidRecord
	}
	asset, err := json.Marshal(e)
	if err != nil {
		return err
	}
	m.ByteSize = int64(len(asset))
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return t.backend.SaveRecord(ctx, CKRecord{RecordType: RecordCheckpoint, RecordName: "ckpt-" + m.Scope, Data: data, Asset: asset})
}

func (t *CloudKitTransport) PullCheckpoint(ctx context.Context, scope string) (Envelope, error) {
	r, err := t.backend.FetchRecord(ctx, "ckpt-"+scope)
	if err != nil {
		return Envelope{}, err
	}
	m, err := unpackCheckpointMeta(r)
	if err != nil {
		return Envelope{}, err
	}
	var e Envelope
	if m.Scope != scope || m.ByteSize != int64(len(r.Asset)) || json.Unmarshal(r.Asset, &e) != nil || e.ID != scope || e.Kind != KindCheckpoint || e.Domain != m.Domain {
		return Envelope{}, ErrInvalidRecord
	}
	return e, nil
}

func (t *CloudKitTransport) SubscribeWakeup(ctx context.Context, fn func()) (func(), error) {
	if fn == nil {
		return nil, ErrInvalidRecord
	}
	return t.backend.Subscribe(ctx, fn)
}

func (t *CloudKitTransport) RegisterDevice(ctx context.Context, d DeviceInfo) error {
	if !validPart(d.DeviceID) {
		return ErrInvalidRecord
	}
	if d.LastSeenAt == 0 {
		d.LastSeenAt = time.Now().UnixMilli()
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return t.backend.SaveRecord(ctx, CKRecord{RecordType: RecordDevice, RecordName: "dev-" + d.DeviceID, Data: data})
}

func (t *CloudKitTransport) RemoveDevice(ctx context.Context, id string) error {
	if !validPart(id) {
		return ErrInvalidRecord
	}
	return t.backend.DeleteRecord(ctx, "dev-"+id)
}

func (t *CloudKitTransport) ResetVault(ctx context.Context) error { return t.backend.ResetZone(ctx) }

type unavailableBackend struct{ reason string }

func (b unavailableBackend) Available(context.Context) error {
	return fmt.Errorf("%w: %s", ErrICloudUnavailable, b.reason)
}

func (b unavailableBackend) FetchRecord(ctx context.Context, _ string) (CKRecord, error) {
	return CKRecord{}, b.Available(ctx)
}

func (b unavailableBackend) ListRecords(ctx context.Context, _ ...string) ([]CKRecord, error) {
	return nil, b.Available(ctx)
}

func (b unavailableBackend) SaveRecord(ctx context.Context, _ CKRecord) error {
	return b.Available(ctx)
}

func (b unavailableBackend) DeleteRecord(ctx context.Context, _ string) error {
	return b.Available(ctx)
}

func (b unavailableBackend) FetchChanges(ctx context.Context, _ string, _ int) (CKChanges, error) {
	return CKChanges{}, b.Available(ctx)
}

func (b unavailableBackend) Subscribe(ctx context.Context, _ func()) (func(), error) {
	return nil, b.Available(ctx)
}

func (b unavailableBackend) ResetZone(ctx context.Context) error { return b.Available(ctx) }
