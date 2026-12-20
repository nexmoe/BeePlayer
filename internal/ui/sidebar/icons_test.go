package sidebar

import (
	"image/color"
	"testing"
)

func TestSidebarKubaiLineIcons(t *testing.T) {
	required := []string{
		"chevron-right", "chevron-left", "chevron-up", "chevron-down", "panel-right-close",
		"video-frame", "waveform", "captions-bubble", "transcript", "captions-off", "languages",
		"playlist", "chapters", "plugins",
		"aspectratio", "crop", "rotate", "flip-h", "flip-v",
		"cpu", "deinterlace", "sliders",
		"clock-delay", "speaker", "text-size", "globe",
		"search", "trash", "plus", "shuffle", "repeat",
	}
	for _, key := range required {
		if _, ok := sbIconCtors[key]; !ok {
			t.Errorf("missing required sidebar icon key %q", key)
		}
		svg := sbIcon(key)
		if svg == nil {
			t.Errorf("sbIcon(%q) returned nil", key)
			continue
		}
		img := svg.Image(32, 32, color.White)
		nonZero := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				nonZero++
			}
		}
		if nonZero == 0 {
			t.Errorf("sbIcon(%q) rasterized with zero visible alpha pixels", key)
		}
	}
}
