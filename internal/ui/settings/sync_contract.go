package settings

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

// SyncV2Controller exposes Sync v2 live status, iCloud/E2EE configuration,
// device management, and encrypted .beebackup export/import to Settings UI.
type SyncV2Controller interface {
	Status() syncv2.StatusSnapshot
	SubscribeStatus(fn func(syncv2.StatusSnapshot)) func()
	SyncNow(ctx context.Context) error
	ReloadConfig(ctx context.Context) error

	HasEncryptionKey() bool
	GenerateRecoveryKey() (formattedKey string, err error)
	SetRecoveryKey(ctx context.Context, formattedKey string) error
	SetPassphrase(ctx context.Context, passphrase string) error
	DisableEncryption(ctx context.Context) error

	RemoveDevice(ctx context.Context, deviceID string) error
	ResetRemoteVault(ctx context.Context) error

	ExportBackupToPath(ctx context.Context, path string, keyMaterial syncv2.BackupKeyMaterial) error
	ImportBackupFromPath(ctx context.Context, path string, keyMaterial syncv2.BackupKeyMaterial) error
}
