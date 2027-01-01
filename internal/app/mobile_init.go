//go:build ios || android

package app

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/backgroundaudio"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

func initMobilePlatform() {
	// Keep iOS and Android visually unified using Cupertino look.
	mobile.SetLook(mobile.Cupertino)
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
	mygo.SystemBars.SetStyle(mygo.BarStyleLight)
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
