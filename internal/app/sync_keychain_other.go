//go:build !darwin || ios

package app

import (
	"context"
	"errors"
	"runtime"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

func mobileKeychainError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return errSyncKeychainUnavailable
	}
	return err
}

func (platformSyncKeychain) Get(ctx context.Context, account string) ([]byte, error) {
	if runtime.GOOS != "ios" || !mobilebridge.Available() {
		return nil, errSyncKeychainUnavailable
	}
	key, err := mobilebridge.SyncKeyGet(ctx, account)
	return key, mobileKeychainError(err)
}

func (platformSyncKeychain) Set(ctx context.Context, account string, key []byte) error {
	if runtime.GOOS != "ios" || !mobilebridge.Available() {
		return errSyncKeychainUnavailable
	}
	return mobileKeychainError(mobilebridge.SyncKeySet(ctx, account, key))
}

func (platformSyncKeychain) Delete(ctx context.Context, account string) error {
	if runtime.GOOS != "ios" || !mobilebridge.Available() {
		return errSyncKeychainUnavailable
	}
	return mobileKeychainError(mobilebridge.SyncKeyDelete(ctx, account))
}
