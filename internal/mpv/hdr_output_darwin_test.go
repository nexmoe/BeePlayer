//go:build darwin && !ios

package mpv

import (
	"strconv"
	"testing"
)

func TestHDRUserOverrides(t *testing.T) {
	// Given a user-selected tone curve on the packaged libmpv.
	c := NewNativeController(loadTestLibrary(t))
	if err := c.SetPreInitOptions(map[string]string{"vo": "null", "ao": "null", "config": "no"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	get := func(key string) string {
		t.Helper()
		v, e := c.GetString("options/" + key)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	set := func(key, value string) {
		t.Helper()
		if e := c.SetString("options/"+key, value); e != nil {
			t.Fatal(e)
		}
	}
	set("tone-mapping", "reinhard")
	trc, peak := get("target-trc"), get("target-peak")
	// When the window enters HDR, target the display's measured luminance.
	restore, err := c.ConfigureHDROutputAtPeak(640)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := strconv.ParseFloat(get("target-peak"), 64); n != 640 || get("tone-mapping") != "reinhard" {
		t.Fatalf("peak=%s tone=%s (default peak %s)", get("target-peak"), get("tone-mapping"), peak)
	}
	// Then leaving HDR restores inherited options, preserving new user changes.
	set("target-peak", "800")
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if n, _ := strconv.ParseFloat(get("target-peak"), 64); n != 800 || get("target-trc") != trc {
		t.Fatal("lost manual peak or leaked linear output")
	}
	restore, err = c.ConfigureHDROutputAtPeak(0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := strconv.ParseFloat(get("target-peak"), 64); n != 800 {
		t.Fatal("manual peak overridden")
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
}
