//go:build ios || android

package app

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/backgroundaudio"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func initMobilePlatform() {
	// Keep iOS and Android visually unified using Cupertino look.
	mobile.SetLook(mobile.Cupertino)
}

func initialMobileSystemBarStyle(cfg *config.Store, sysDark bool) mygo.BarStyle {
	if cfg != nil {
		switch config.Theme(cfg.Int(config.KeyThemeMaterial)) {
		case config.ThemeLight:
			return mygo.BarStyleDark
		case config.ThemeDark:
			return mygo.BarStyleLight
		}
	}
	if sysDark {
		return mygo.BarStyleLight
	}
	return mygo.BarStyleDark
}

func mobileAppDataDir() (string, error) {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		return dir, nil
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "BeePlayer"), nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Library", "Application Support", "BeePlayer"), nil
	}
	return filepath.Join(os.TempDir(), "BeePlayer"), nil
}

func (a *Application) bindMobileLifecycle() func() {
	mygo.App.WhenReady(func() {
		if a.closing.Load() {
			return
		}
		mygo.SystemBars.SetStyle(initialMobileSystemBarStyle(a.Config, mygo.Theme.IsDark()))
		a.startGamepad()
		a.watchTVPlayback()
		offKey := mobilebridge.OnKey(a.handleMobileKey)
		offAudio := mobilebridge.OnAudio(a.handleMobileAudio)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		a.bigScreen.stopMobile = func() {
			cancel()
			offKey()
			offAudio()
		}
		go func() {
			defer cancel()
			tv, err := mobilebridge.IsAndroidTV(ctx)
			if err == nil && tv {
				mygo.App.WhenReady(func() {
					if !a.closing.Load() {
						a.bigScreen.detectedTV = true
						platform.SetTVDeviceDetected(true)
						a.enableTVControls()
					}
				})
			}
		}()
	})
	// KeepState is a convenience wrapper around this same single callback.
	// Encode a bounded snapshot instead of serializing the whole Application.
	mygo.App.OnSaveState(a.saveMobileSession)
	offMem := mygo.App.OnMemoryWarning(func() {
		logger.Default().Logf(logger.General, logger.LevelWarning, "mobile memory warning received; pruning transient caches")
		a.pruneMobileCaches()
	})
	return func() {
		mygo.App.OnSaveState(nil)
		if offMem != nil {
			offMem()
		}
	}
}
