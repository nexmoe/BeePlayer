// Package syncv2 implements the common BeePlayer sync protocol. Domain
// adapters own projections (including preference and source allowlists),
// transactions, FTS reconstruction and keychain writes.
package syncv2

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

type Domain string

const (
	DomainPlayback      Domain = "playback"
	DomainLibrary       Domain = "library"
	DomainSettings      Domain = "settings"
	DomainPluginsReview Domain = "plugins_review"
	DomainSecrets       Domain = "secrets"
	MaxBatchOps                = 200
	KindDeltaBatch             = "delta_batch"
	KindCheckpoint             = "checkpoint"
	KindNowPlaying             = "now_playing"
)

const (
	nowPlayingMinTTL     = 15 * time.Minute
	nowPlayingMaxTTL     = 4 * time.Hour
	nowPlayingDefaultTTL = 2 * time.Hour
	nowPlayingBuffer     = 15 * time.Minute
)

var allDomains = [...]Domain{DomainPlayback, DomainLibrary, DomainSettings, DomainPluginsReview, DomainSecrets}

func (d Domain) Valid() bool {
	switch d {
	case DomainPlayback, DomainLibrary, DomainSettings, DomainPluginsReview, DomainSecrets:
		return true
	}
	return false
}

type DomainSet map[Domain]bool

func DefaultDomains() DomainSet {
	return DomainSet{DomainPlayback: true, DomainLibrary: true, DomainSettings: true}
}

func (s DomainSet) Enabled(d Domain) bool { return d.Valid() && s[d] }

type SyncOp struct {
	ID        int64           `json:"-"` // local outbox row, never transmitted
	Domain    Domain          `json:"domain"`
	Kind      string          `json:"kind"`
	EntityKey string          `json:"entity_key"`
	HLC       HLC             `json:"hlc"`
	Deleted   bool            `json:"deleted,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type DeltaBatchPayload struct {
	DeviceID string   `json:"device_id"`
	Ops      []SyncOp `json:"ops"`
}

type DeltaBatch struct {
	ID       string   `json:"batch_id"`
	DeviceID string   `json:"device_id"`
	Domain   Domain   `json:"domain"`
	HLC      HLC      `json:"hlc"`
	OpCount  int      `json:"op_count"`
	Envelope Envelope `json:"envelope"`
}

type DeltaPage struct {
	Batches        []DeltaBatch     `json:"batches"`
	NextCursor     string           `json:"nextCursor"`
	HasMore        bool             `json:"hasMore"`
	ResyncRequired bool             `json:"resyncRequired"`
	MinValidCursor string           `json:"minValidCursor,omitempty"`
	Checkpoints    []CheckpointMeta `json:"checkpoints,omitempty"`
}

type CheckpointPayload struct {
	Domain   Domain          `json:"domain"`
	SourceID string          `json:"source_id,omitempty"`
	Ops      []SyncOp        `json:"ops,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"` // optional bulk domain projection
}

type CheckpointMeta struct {
	Scope      string `json:"scope"`
	Domain     Domain `json:"domain"`
	Generation int64  `json:"generation"`
	ByteSize   int64  `json:"byteSize"`
	UpdatedAt  int64  `json:"updatedAt"`
}

type DeviceInfo struct {
	DeviceID   string `json:"deviceId"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	AppVersion string `json:"appVersion,omitempty"`
	LastSeenAt int64  `json:"lastSeenAt"`
}

// NowPlayingPayload describes one device's currently playing portable media
// item. It travels encrypted inside DomainPlayback under KindNowPlaying with
// EntityKey equal to DeviceID.
type NowPlayingPayload struct {
	DeviceID    string  `json:"device_id"`
	DeviceName  string  `json:"device_name"`
	Platform    string  `json:"platform,omitempty"`
	MediaKey    string  `json:"media_key"`
	MediaID     string  `json:"media_id,omitempty"`
	EpisodeID   string  `json:"episode_id,omitempty"`
	Title       string  `json:"title,omitempty"`
	PositionSec float64 `json:"position_sec,omitempty"`
	DurationSec float64 `json:"duration_sec,omitempty"`
	UpdatedAt   int64   `json:"updated_at"` // Unix milliseconds
}

func ValidDeviceID(id string) bool {
	return nodePattern.MatchString(id)
}

func (p NowPlayingPayload) Valid(entityKey string) bool {
	if !ValidDeviceID(entityKey) || p.DeviceID != entityKey {
		return false
	}
	if strings.TrimSpace(p.MediaKey) == "" || len(p.MediaKey) > 16384 || strings.ContainsAny(p.MediaKey, "/\\\x00") {
		return false
	}
	if len(p.DeviceName) > 160 || len(p.Platform) > 32 || len(p.MediaID) > 512 || len(p.EpisodeID) > 512 || len(p.Title) > 512 {
		return false
	}
	if strings.ContainsRune(p.DeviceName, 0) || strings.ContainsRune(p.MediaID, 0) || strings.ContainsRune(p.EpisodeID, 0) || strings.ContainsRune(p.Title, 0) {
		return false
	}
	if math.IsNaN(p.PositionSec) || math.IsInf(p.PositionSec, 0) || p.PositionSec < 0 {
		return false
	}
	if math.IsNaN(p.DurationSec) || math.IsInf(p.DurationSec, 0) || p.DurationSec < 0 {
		return false
	}
	return p.UpdatedAt > 0
}

// ExpiresAt returns when an un-cleared remote now-playing entry becomes stale
// (for example, if the playing device lost power without sending a stop op).
func (p NowPlayingPayload) ExpiresAt() time.Time {
	if p.UpdatedAt <= 0 {
		return time.Time{}
	}
	ttl := nowPlayingDefaultTTL
	if p.DurationSec > 0 && !math.IsNaN(p.DurationSec) && !math.IsInf(p.DurationSec, 0) {
		rem := max(0.0, p.DurationSec-max(0.0, p.PositionSec))
		ttl = time.Duration(rem*float64(time.Second)) + nowPlayingBuffer
		ttl = min(max(ttl, nowPlayingMinTTL), nowPlayingMaxTTL)
	}
	return time.UnixMilli(p.UpdatedAt).Add(ttl)
}

func (p NowPlayingPayload) IsFresh(now time.Time) bool {
	return p.UpdatedAt > 0 && now.Before(p.ExpiresAt())
}

type KDFParams struct {
	Algorithm  string `json:"algorithm"`
	Iterations int    `json:"iterations,omitempty"`
	SaltB64    string `json:"saltB64"`
}

type VaultManifest struct {
	VaultID        string           `json:"vaultId"`
	KDF            KDFParams        `json:"kdf"`
	KeyVersion     int              `json:"keyVersion"`
	MinValidHLC    string           `json:"minValidHlc,omitempty"`
	LatestCursor   string           `json:"latestCursor,omitempty"`
	MinValidCursor string           `json:"minValidCursor,omitempty"`
	ResyncRequired bool             `json:"resyncRequired,omitempty"`
	Checkpoints    []CheckpointMeta `json:"checkpoints,omitempty"`
	Devices        []DeviceInfo     `json:"devices,omitempty"`
}

type SyncState struct {
	Channel         string       `json:"channel"`
	Syncing         bool         `json:"syncing"`
	LastSyncedAt    int64        `json:"lastSyncedAt"` // Unix milliseconds
	PendingCount    int          `json:"pendingCount"`
	LastError       string       `json:"lastError"`
	ClockDriftWarn  bool         `json:"clockDriftWarn"`
	CurrentDeviceID string       `json:"currentDeviceId,omitempty"`
	Devices         []DeviceInfo `json:"devices"`
	ICloudAvailable bool         `json:"iCloudAvailable"`
	ICloudReason    string       `json:"iCloudReason"`
}

type StatusSnapshot = SyncState

var (
	ErrICloudUnavailable  = errors.New("iCloud unavailable")
	ErrEncryptionRequired = errors.New("syncv2: encryption required")
	ErrVaultMismatch      = errors.New("syncv2: vault mismatch")
	ErrResyncRequired     = errors.New("syncv2: checkpoint resync required")
	ErrInvalidRecord      = errors.New("syncv2: invalid record")
)

// Cursors are opaque CKServerChangeTokens or decimal cloud sequences.
type SyncTransport interface {
	ID() string
	Available(context.Context) error
	// FetchVaultMeta reads the fixed record without enumerating devices or checkpoints.
	FetchVaultMeta(context.Context) (VaultManifest, error)
	FetchManifest(context.Context) (VaultManifest, error)
	PullDeltas(ctx context.Context, cursor string, limit int) (DeltaPage, error)
	PushDeltas(context.Context, DeltaBatch) error
	PullCheckpoint(ctx context.Context, scope string) (Envelope, error)
	PushCheckpoint(context.Context, CheckpointMeta, Envelope) error
	SubscribeWakeup(context.Context, func()) (unsubscribe func(), err error)
	RegisterDevice(context.Context, DeviceInfo) error
	RemoveDevice(ctx context.Context, deviceID string) error
	ResetVault(context.Context) error
}

// LocalStore must filter on both export and import. ReadOutbox returns at most
// limit enabled rows (zero means all). AckOutbox conditionally removes only the versions sent
// (row ID and HLC), so a concurrent edit survives. ApplyOps and imports must
// merge idempotently with ShouldApplyOp, without echoing changes to the outbox.
type LocalStore interface {
	ReadOutbox(ctx context.Context, domains DomainSet, limit int) ([]SyncOp, error)
	AckOutbox(ctx context.Context, sent []SyncOp) error
	GetCursor(ctx context.Context, transportID, scope string) (string, error)
	SetCursor(ctx context.Context, transportID, scope, cursor string) error
	ApplyOps(context.Context, []SyncOp) error
	ExportDomainCheckpoint(ctx context.Context, domain Domain, sourceID string) (CheckpointPayload, error)
	ImportDomainCheckpoint(context.Context, CheckpointPayload) error
	GCTombstones(ctx context.Context, beforeMS int64) error
}

// PendingCounter lets large outboxes expose their size without loading payloads.
type PendingCounter interface {
	PendingCount(ctx context.Context, domains DomainSet) (int, error)
}
