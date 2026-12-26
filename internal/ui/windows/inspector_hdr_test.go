package windows

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestInspectorDisplaysHDRFormatAndDolbyVisionProfileEL(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := NewInspectorWindow(nil, cfg)
	sn := player.InspectorSnapshot{
		Snapshot: player.Snapshot{
			VideoCodec:  "hevc",
			VideoWidth:  3840,
			VideoHeight: 2160,
			VideoHDR:    true,
			HDRFormat:   "Dolby Vision",
			DoviProfile: 7,
			DoviEL:      "FEL",
		},
		Primaries:  "bt.2020",
		SignalPeak: 4.0,
	}
	w.snap.Set(sn)

	tt := ui.NewTester(w.View, 460, 620)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Hero pill should display crisp DV P7 FEL badge.
	if !tt.HasText("DV P7 FEL") {
		t.Fatal("expected Inspector hero strip to display 'DV P7 FEL'")
	}

	// Scroll to Video Stream section and check HDR Format + Dolby Vision rows.
	tt.Scroll(ui.Point{X: 220, Y: 300}, 0, 520)
	tt.Frame()
	if !tt.HasText("HDR Format") || !tt.HasText("Dolby Vision") || !tt.HasText("Profile 7 (FEL)") {
		t.Fatal("expected Inspector Video Stream section to show HDR Format and Dolby Vision Profile 7 (FEL)")
	}

	// Clipboard report must include HDR Format and Dolby Vision details.
	report := FormatInspectorReport(sn, player.InspectorSystemInfo{})
	for _, want := range []string{"HDR Format", "Dolby Vision", "Profile 7 (FEL)"} {
		if !strings.Contains(report, want) {
			t.Errorf("FormatInspectorReport missing %q:\n%s", want, report)
		}
	}
}
