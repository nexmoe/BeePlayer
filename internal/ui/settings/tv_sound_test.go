package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVSoundSetting(t *testing.T) {
	t.Run("user can silence navigation sounds from Big Screen video settings", func(t *testing.T) {
		// Given a TV with feedback enabled by default.
		prev := platform.IsBigScreen()
		platform.SetBigScreenMode(true)
		defer platform.SetBigScreenMode(prev)
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeySoftVolume, 47); err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg})
		tt := ui.NewTester(w.View(), 1280, 720)
		defer tt.Close()
		w.SelectPage(PageVideo)
		if _, ok := scrollUntilVisible(tt, "Navigation sounds", 24); !ok || !cfg.Bool(config.KeyTVNavigationSounds) {
			t.Fatal("expected Navigation sounds to be available and enabled")
		}
		// When the user turns off navigation sounds.
		if err := tt.Click("Navigation sounds"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then navigation is muted and media volume is left unchanged.
		if cfg.Bool(config.KeyTVNavigationSounds) || cfg.Int(config.KeySoftVolume) != 47 {
			t.Fatal("expected only navigation to be muted")
		}
	})
}
