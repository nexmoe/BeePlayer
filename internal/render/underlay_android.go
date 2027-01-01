//go:build android

package render

import (
	"os"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
)

// Attaching or recreating a Surface must not undo the user's decoder choice.
// Stock mediacodec_embed has no subtitle plane, so keep it off the VO list.
func NewNativeUnderlay(engine *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	host, err := newMobileUnderlay(engine, notify, []videoOutputOption{
		{"gpu-api", "opengl"}, {"gpu-context", "android"},
		{"vo", "gpu-next,gpu"},
	})
	if err != nil || os.Getenv("BEEPLAYER_EXPERIMENTAL_MEDIACODEC") != "1" {
		return host, err
	}
	ctrl := engine.controller()
	if ctrl == nil {
		return host, nil
	}
	lib, _, err := ctrl.NativeHandle()
	if err != nil || lib.ProbeOptions(map[string]string{
		"vo": "mediacodec", "hwdec": "mediacodec",
		"vo-mediacodec-osd-surface": "0", "vo-mediacodec-video-rect": "1,1,0,0,1,1",
	}) != nil {
		return host, nil
	}
	if _, err := ctrl.GetString("vo-format-rejected"); err != nil {
		return host, nil
	}
	host.(*mobileUnderlay).output.plane = &androidPlane{engine: engine, ffmpegDV: ffmpeg.MediaCodecDVOptions(), stop: make(chan struct{})}
	return host, nil
}
