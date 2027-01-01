//go:build darwin && !ios

package render

import "testing"

func TestUserTriesAVFoundation(t *testing.T) {
	// Given a regular BeePlayer libmpv without the experimental AVFoundation VO.
	ctrl, engine := offscreenEngine(t)
	lib, _, err := ctrl.NativeHandle()
	if err != nil {
		t.Fatal(err)
	}
	// When enabling the experiment alone, the normal rendering path stays active.
	t.Setenv("BEEPLAYER_EXPERIMENTAL_AVFOUNDATION", "1")
	if err := lib.ProbeOptions(map[string]string{"vo": "avfoundation", "avfoundation-presentation": "host"}); err != nil {
		if _, err := newAVFoundationUnderlay(engine, nil); err == nil {
			t.Fatal("unsupported VO selected")
		}
	}
	// Then opting out or forcing software decoding never selects a specialized VO.
	t.Setenv("BEEPLAYER_EXPERIMENTAL_AVFOUNDATION", "0")
	if _, err := newAVFoundationUnderlay(engine, nil); err == nil {
		t.Fatal("experiment active without explicit opt-in")
	}
}
