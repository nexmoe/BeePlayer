package config

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestGlobalMediaPreferencesRoundTrip(t *testing.T) {
	settings := []struct {
		key       Key
		defaults  any
		persisted any
	}{
		{KeyVideoAspect, "", "2.35:1"},
		{KeyVideoCrop, "", "800x600+10+20"},
		{KeyVideoRotate, 0, 270},
		{KeyVideoFlipHorizontal, false, true},
		{KeyVideoFlipVertical, false, true},
		{KeyVideoDeinterlace, false, true},
		{KeyVideoContrast, 0, 100},
		{KeyVideoBrightness, 0, -100},
		{KeyVideoSaturation, 0, 42},
		{KeyVideoGamma, 0, -37},
		{KeyVideoHue, 0, 13},
		{KeyAudioDelay, 0.0, -1.25},
		{KeyAudioEQPreset, "Flat", "Custom"},
		{KeyAudioEQGains, [10]float64{}, [10]float64{12, -12, 2.25, 1, 0, -0.5, 0.75, 0, 0, 3}},
		{KeySubVisible, true, false},
		{KeySecondSubVisible, true, false},
		{KeySubScale, 1.0, 0.75},
		{KeySubDelay, 0.0, 1.75},
	}
	path := filepath.Join(t.TempDir(), "preferences.json")
	cfg, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}

	check := func(cfg *Store, key Key, want any) {
		t.Helper()
		actualJSON, err := json.Marshal(cfg.Get(key))
		if err != nil {
			t.Fatal(err)
		}
		expectedJSON, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		if string(actualJSON) != string(expectedJSON) {
			t.Errorf("%s = %s, want %s", key, actualJSON, expectedJSON)
		}
	}

	for _, setting := range settings {
		check(cfg, setting.key, setting.defaults)
		if err := cfg.Set(setting.key, setting.persisted); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range settings {
		check(reopened, setting.key, setting.persisted)
	}
	if err := reopened.ResetDefaults(); err != nil {
		t.Fatal(err)
	}
	for _, setting := range settings {
		check(reopened, setting.key, setting.defaults)
	}
}

func TestWriteAudioEQPersistsClampedGainsAndPresetTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	cfg, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ReadAudioEQGains(cfg); got != [10]float64{} {
		t.Fatalf("default gains = %v", got)
	}
	want := [10]float64{12, -12, 3.25, -0.5, 0, 12, -12, 0, 0, 2}
	check := func(cfg *Store) {
		t.Helper()
		if preset, gains := cfg.String(KeyAudioEQPreset), ReadAudioEQGains(cfg); preset != "Custom" || gains != want {
			t.Errorf("equalizer = %q %v, want Custom %v", preset, gains, want)
		}
	}
	var notifications []Key
	for _, key := range []Key{KeyAudioEQPreset, KeyAudioEQGains} {
		defer cfg.Subscribe(key, func(key Key, _ any) {
			check(cfg)
			notifications = append(notifications, key)
		})()
	}
	if err := WriteAudioEQ(cfg, "Custom", [10]float64{16, -30, 3.25, -0.5, math.NaN(), math.Inf(1), math.Inf(-1), 0, 0, 2}); err != nil {
		t.Fatal(err)
	}
	if len(notifications) != 2 {
		t.Fatalf("changed keys = %v, want both EQ keys", notifications)
	}
	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	check(reopened)
	var saved [10]float64
	if err := reopened.JSON(KeyAudioEQGains, &saved); err != nil || saved != want {
		t.Fatalf("persisted gains = %v, want %v (%v)", saved, want, err)
	}
}

func TestReadAudioEQGainsNormalizesImportedArrays(t *testing.T) {
	cfg, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value any
		want  [10]float64
	}{
		{[]float64{23, -23, 0.75}, [10]float64{12, -12, 0.75}},
		{[]float64{0, 0, 0, 0, 0, 0, 0, 0, 0, -9, 11}, [10]float64{9: -9}},
	} {
		if err := cfg.Set(KeyAudioEQGains, tc.value); err != nil {
			t.Fatal(err)
		}
		if got := ReadAudioEQGains(cfg); got != tc.want {
			t.Errorf("gains = %v, want %v", got, tc.want)
		}
	}
}

func TestWriteAudioEQLeavesBothPreferencesUnchangedOnSaveFailure(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "settings")
	cfg, err := OpenStore(filepath.Join(blocked, "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []Key{KeyAudioEQPreset, KeyAudioEQGains} {
		defer cfg.Subscribe(key, func(key Key, _ any) {
			t.Errorf("%s notified for a failed save", key)
		})()
	}
	if err := WriteAudioEQ(cfg, "Rock", [10]float64{5}); err == nil {
		t.Fatal("expected save to fail")
	}
	if cfg.String(KeyAudioEQPreset) != "Flat" || ReadAudioEQGains(cfg) != [10]float64{} {
		t.Fatal("failed save changed the equalizer preferences")
	}
}
