//go:build !ios && !android

package app

import (
	"os"
	"path/filepath"
)

func initMobilePlatform() {}

func mobileAppDataDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "BeePlayer"), nil
}

func (a *Application) bindMobileLifecycle() func() { return func() {} }
