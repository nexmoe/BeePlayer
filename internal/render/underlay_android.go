//go:build android

package render

// mpv tries the outputs and hardware decoders in order. Older drivers can
// fall back to the copy path without changing the selected media.
func NewNativeUnderlay(engine *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	return newMobileUnderlay(engine, notify, []videoOutputOption{
		{"gpu-api", "opengl"}, {"gpu-context", "android"},
		{"hwdec", "mediacodec,mediacodec-copy"}, {"vo", "gpu-next,gpu"},
	})
}
