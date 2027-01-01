//go:build !ios && !android

package app

import "github.com/nexmoe/BeePlayer/internal/profile"

func initMobilePlatform() {}

func mobileAppDataDir() (string, error) {
	return profile.DataDir()
}

func (a *Application) bindMobileLifecycle() func() { return func() {} }
