package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCachePreferenceUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		size, ahead    int
		wait           float64
		initial        bool
	}{
		{"user upgrades from the original network preset", `{"_preferencesSchemaVersion":2,"enableCache":true,"defaultCacheSize":153600,"secPrefech":36000,"cachePauseInitial":false,"cachePauseWait":1}`, 2097152, 330, 8, true},
		{"user upgrades the intermediate cache preset", `{"_preferencesSchemaVersion":3,"enableCache":true,"secPrefech":36000,"cachePauseInitial":false}`, 2097152, 330, 8, true},
		{"user moves from a migrated v4 preset to five minutes", `{"_preferencesSchemaVersion":4,"enableCache":true,"secPrefech":36000}`, 2097152, 330, 8, true},
		{"user keeps their chosen shorter buffer", `{"_preferencesSchemaVersion":4,"enableCache":true,"secPrefech":90,"defaultCacheSize":524288}`, 524288, 90, 8, true},
		{"user keeps a custom read ahead and recovery time", `{"_preferencesSchemaVersion":2,"enableCache":true,"defaultCacheSize":153600,"secPrefech":120,"cachePauseInitial":false,"cachePauseWait":1}`, 153600, 120, 1, false},
		{"user deliberately selects the former values in a new version", `{"_preferencesSchemaVersion":3,"enableCache":true,"defaultCacheSize":153600,"secPrefech":36000,"cachePauseInitial":false,"cachePauseWait":1}`, 153600, 36000, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a saved cache profile.
			path := filepath.Join(t.TempDir(), "preferences.json")
			if err := os.WriteFile(path, []byte(tc.settings), 0600); err != nil {
				t.Fatal(err)
			}
			// When the application upgrades and restarts.
			for range 2 {
				cfg, err := OpenStore(path)
				if err != nil {
					t.Fatal(err)
				}
				// Then only the full legacy default preset changes.
				if cfg.Int(KeyDefaultCacheSize) != tc.size || cfg.Int(KeySecPrefech) != tc.ahead || cfg.Float(KeyCachePauseWait) != tc.wait || cfg.Bool(KeyCachePauseInitial) != tc.initial {
					t.Fatalf("got %d KiB, %ds ahead, %.1fs", cfg.Int(KeyDefaultCacheSize), cfg.Int(KeySecPrefech), cfg.Float(KeyCachePauseWait))
				}
			}
		})
	}
}
