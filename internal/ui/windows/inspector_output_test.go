package windows

import (
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/playback"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestUserDistinguishesSourceFromDisplay(t *testing.T) {
	// Given P7 FEL rendered on a display without signal readback.
	var s player.InspectorSnapshot
	s.VideoHDR, s.DoviProfile, s.DoviEL = true, 7, "FEL"
	s.VideoSignal = playback.Signal{TrackID: 2, Revision: 4, DVProfile: 7, DVCompat: 6}
	s.Snapshot.VideoOutput = playback.Output{Plan: playback.Plan{Range: "pq", Mapping: "renderer", Reason: "compatible_base"}, VO: "gpu-next", Hardware: "videotoolbox", RefreshHz: 59.94}
	// When copying the report, the request and measured refresh cannot assert HDMI range.
	report := FormatInspectorReport(s, player.InspectorSystemInfo{})
	for _, part := range []string{"Profile 7 (FEL)", "compatible_base", "PQ", "59.94", i18n.T("win.inspector.rangeUnknown")} {
		if !strings.Contains(report, part) {
			t.Fatalf("missing %q", part)
		}
	}
}
