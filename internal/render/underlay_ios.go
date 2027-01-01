//go:build ios

package render

// The mobile MoltenVK context expects a CAMetalLayer, unlike macvk's NSView.
// MetalVideoView negotiates EDR and drawable size on the UIKit thread.
func NewNativeUnderlay(engine *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	return newMobileUnderlay(engine, notify, []videoOutputOption{
		{"gpu-api", "vulkan"}, {"gpu-context", "moltenvk"},
		{"hwdec", "videotoolbox"}, {"vo", "gpu-next"},
	})
}
