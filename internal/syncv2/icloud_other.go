//go:build !darwin

package syncv2

func NewPlatformCloudKitBackend() CloudKitBackend {
	return unavailableBackend{"iCloud sync is only available on Apple devices"}
}
