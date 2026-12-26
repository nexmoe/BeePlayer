package mainwin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestVideoGlassTracksUnderlay(t *testing.T) {
	w := &MainWindow{underlayActive: ui.NewSignal(false)}
	if !w.useVideoGlass() {
		t.Fatal("shared video should allow Glass")
	}
	w.underlayActive.Set(true)
	if w.useVideoGlass() {
		t.Fatal("underlay should use the non-refractive material")
	}
	w.underlayActive.Set(false)
	if !w.useVideoGlass() {
		t.Fatal("Glass was not restored")
	}
}

func TestStageUnderlayPolicy(t *testing.T) {
	for _, tc := range []struct {
		mode      config.RenderMode
		hdr, want bool
	}{
		{config.RenderModeAuto, false, false},
		{config.RenderModeAuto, true, true},
		{config.RenderModeNativeUnderlay, false, true},
		{config.RenderModeSharedTexture, true, false},
	} {
		if got := wantsVideoUnderlay(tc.mode, tc.hdr); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}
