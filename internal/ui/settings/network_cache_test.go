package settings

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// Surface: storage preferences, native stepper and persisted player settings.
func TestStreamingCacheMegabytes(t *testing.T) {
	t.Run("user changes an existing cache by 50 MB without changing the neighboring read-ahead time", func(t *testing.T) {
		// Given an existing KiB preference that does not land on a multiple of the new step.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyDefaultCacheSize, 512*1024); err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, Extras: platform.NewPlatformExtras()})
		w.SelectPage(PageStorage)
		tt := ui.NewTester(w.View(), 1080, 1510)
		defer tt.Close()
		tt.Frame()
		tt.Frame()
		if !tt.HasExactText("MB") || tt.HasExactText("KiB") {
			t.Fatal("missing MB cache control")
		}
		var row ui.Rect
		for _, info := range tt.AccessAll() {
			if info.Name == i18n.T("settings.network.maxCache") && info.UnclippedBounds.X > 500 {
				row = info.UnclippedBounds
				break
			}
		}
		if row.W <= 0 {
			t.Fatal("cache control not found")
		}
		// When using both buttons and leaving a new limit.
		for _, action := range []struct {
			button string
			want   int
		}{{"Increase", 562}, {"Decrease", 512}, {"Decrease", 462}} {
			found := false
			for _, info := range tt.AccessAll() {
				r := info.UnclippedBounds
				y := r.Y + r.H/2
				if info.Name == action.button && y >= row.Y && y < row.Y+row.H {
					tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: y})
					tt.Frame()
					found = true
					break
				}
			}
			if got := cfg.Int(config.KeyDefaultCacheSize); !found || got != action.want*1024 {
				t.Fatalf("%s: found=%v, got %d KiB, want %d MB", action.button, found, got, action.want)
			}
		}
		// Then restarting reads back the requested capacity in the player's original units.
		saved, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Int(config.KeyDefaultCacheSize) != 462*1024 || saved.Int(config.KeySecPrefech) != 330 {
			t.Fatal("cache settings were not preserved")
		}
	})
}

// Surface: independent streaming controls and settings persisted on disk.
func TestStreamingOptimizations(t *testing.T) {
	t.Run("user can opt out of each optimization independently", func(t *testing.T) {
		// Given fresh streaming preferences in the storage panel.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, Extras: platform.NewPlatformExtras()})
		w.SelectPage(PageStorage)
		tt := ui.NewTester(w.View(), 1080, 1190)
		defer tt.Close()
		tt.Frame()
		tt.Frame()
		keys := []config.Key{config.KeyHLSPreload, config.KeyAdaptiveBuffer, config.KeyDiskBuffer}
		for index, key := range keys {
			// When the user turns one switch off.
			if !cfg.Bool(key) {
				t.Fatalf("%s was not enabled", key)
			}
			name := i18n.T("settings.network." + string(key))
			for _, info := range tt.AccessAll() {
				if r := info.UnclippedBounds; info.Name == name && r.X > 500 {
					tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
					tt.Frame()
					break
				}
			}
			// Then only switches already clicked are off after reopening.
			saved, err := config.OpenStore(path)
			if err != nil {
				t.Fatal(err)
			}
			for i, k := range keys {
				if saved.Bool(k) != (i > index) {
					t.Fatalf("after %s, saved %s=%v", key, k, saved.Bool(k))
				}
			}
			if !saved.Bool(config.KeyEnableCache) {
				t.Fatal("master cache switch changed")
			}
		}
	})
}

func TestNetworkPolicyControls(t *testing.T) {
	t.Run("user can configure startup, pause, rewind and the shared cache independently", func(t *testing.T) {
		// Given an unmodified installation and the native Storage panel.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, Extras: platform.NewPlatformExtras()})
		w.SelectPage(PageStorage)
		tt := ui.NewTester(w.View(), 1080, 1910)
		defer tt.Close()
		tt.Frame()
		tt.Frame()
		// When viewing each control, its units and default value are available.
		for _, entry := range []struct {
			tag  string
			want int
		}{{"startupSeconds", 3}, {"pausedReadAhead", 600}, {"rewindSeconds", 120}, {"streamDiskBudgetMB", 10240}} {
			if !tt.HasExactText(i18n.T("settings.network."+entry.tag)) || cfg.Int(config.Key(entry.tag)) != entry.want {
				t.Errorf("missing %s with default %d", entry.tag, entry.want)
			}
		}
		// Then enabling preloading still preserves a manually selected recovery time.
		if !cfg.Bool("preloadNext") || cfg.Float(config.KeyCachePauseWait) != 8 {
			t.Fatal("expected preload with independent recovery")
		}
	})
}
