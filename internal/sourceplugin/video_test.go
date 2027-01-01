package sourceplugin

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

func TestUserConstrainsHardwareCodecs(t *testing.T) {
	// Given a user allowing AV1 but excluding HEVC on a desktop.
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Set(config.KeyEnableAdvancedSettings, true); err != nil {
		t.Fatal(err)
	}
	if err = cfg.Set(config.KeyUserOptions, [][]string{{"hwdec-codecs", "h264,av1"}}); err != nil {
		t.Fatal(err)
	}
	// When negotiating the server response, restrictions cannot confirm the
	// existence of a decoder. An explicit software path ignores HW restrictions.
	got := mediaVideoCodecs(t.Context(), cfg)
	if got["hevc"] != playback.No || got["av1"] == playback.Yes {
		t.Fatal(got)
	}
	if err = cfg.Set(config.KeyUserOptions, [][]string{{"hwdec-codecs", "h264"}, {"hwdec", "no"}}); err != nil {
		t.Fatal(err)
	}
	if got = mediaVideoCodecs(t.Context(), cfg); len(got) > 0 {
		t.Fatal(got)
	}
}
