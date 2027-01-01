package render

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/playback"
)

func TestAndroidVideoPlanePolicy(t *testing.T) {
	const yes, no = playback.Yes, playback.No
	for _, tc := range []struct {
		name      string
		profile   int
		transfer  string
		caps      playback.Capabilities
		dvBackend bool
		want      string
	}{
		{"unconfirmed P5 on a PQ display", 5, "pq", playback.Capabilities{Hardware: yes, HDR: yes}, true, ""},
		{"P5 with an unpatched decoder", 5, "pq", playback.Capabilities{Hardware: yes, DV: yes, NativeP5: yes}, false, ""},
		{"P5 with a verified decoder", 5, "pq", playback.Capabilities{Hardware: yes, DV: yes, NativeP5: yes}, true, "native"},
		{"P7 with an available P8 conversion", 7, "pq", playback.Capabilities{Hardware: yes, DV: yes, NativeP8: yes}, true, "convert"},
		{"P7 with both decoder profiles", 7, "pq", playback.Capabilities{Hardware: yes, DV: yes, NativeP7: yes, NativeP8: yes}, true, "native"},
		{"P8 with a matching decoder", 8, "hlg", playback.Capabilities{Hardware: yes, DV: yes, NativeP8: yes}, true, "native"},
		{"HLG on a PQ-only display", 0, "hlg", playback.Capabilities{Hardware: yes, HDR: yes, HLG: no}, false, ""},
		{"HLG with a matching display", 0, "hlg", playback.Capabilities{Hardware: yes, HLG: yes}, false, "base"},
		{"HDR10 after surface loss", 0, "pq", playback.Capabilities{Hardware: yes, HDR: yes, SurfaceHDR: no}, false, ""},
		{"PQ with known hardware", 0, "pq", playback.Capabilities{Hardware: yes, HDR: yes}, false, "base"},
		{"PQ on an HLG-only display", 0, "pq", playback.Capabilities{Hardware: yes, HDR: yes, PQ: no, HLG: yes}, false, ""},
		{"PQ with unknown hardware", 0, "pq", playback.Capabilities{HDR: yes}, false, ""},
	} {
		t.Run("user plays "+tc.name, func(t *testing.T) {
			// Given the current session, decoder profile and display evidence.
			e := NewMPVRenderEngine()
			s := playback.Signal{TrackID: 1, Width: 3840, Height: 2160, DVProfile: tc.profile, Transfer: tc.transfer}
			// When choosing an optional dedicated plane.
			e.SetVideoPlaneSource(s, tc.caps, true)
			if got := e.planeRequest.Load().mode(tc.dvBackend); got != tc.want {
				t.Fatalf("mode=%q want %q", got, tc.want)
			}
			// Then a request alone never confirms the output or survives dismissal.
			if e.VideoPlaneActive() || e.VideoPlaneConversion() {
				t.Fatal("a request was published as applied")
			}
			e.SetVideoPlaneSource(s, tc.caps, false)
			if e.planeRequest.Load().mode(true) != "" {
				t.Fatal("stale plane request")
			}
		})
	}
}

func TestAndroidSubtitlePlaneGeometry(t *testing.T) {
	t.Run("user keeps subtitles centered when rotating or resizing the video", func(t *testing.T) {
		// Given an ultrawide frame on a 16:9 screen and a portrait frame.
		for _, tc := range []struct {
			w, h, vw, vh int
			want         string
		}{
			{1920, 1080, 1920, 800, "1920,1080,0,140,1920,940"},
			{1920, 1080, 607, 1080, "1920,1080,656,0,1263,1080"},
		} {
			// When publishing the applied bounds, then use exclusive right
			// and bottom coordinates matching FrameLayout's center gravity.
			if got := videoRect(tc.w, tc.h, tc.vw, tc.vh); got != tc.want {
				t.Fatal(got)
			}
		}
	})
}
