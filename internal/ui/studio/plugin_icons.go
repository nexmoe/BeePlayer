package studio

import (
	"image"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PluginIconWellBg keeps translucent artwork independent of plugin state.
func PluginIconWellBg(dark bool) s.Color {
	if dark {
		return s.RGBA(255, 255, 255, 0.06)
	}
	return s.RGBA(0, 0, 0, 0.05)
}

// RenderPluginIcon draws artwork declared by a plugin or its published listing.
func RenderPluginIcon(art image.Image, label string, size, radius float32) bool {
	if art == nil {
		return false
	}
	ui.Image(ui.NewBitmap(art)).Fit(ui.Contain).Role(ui.RoleNone).Label("Plugin Icon "+label).
		Style(s.Width(size), s.Height(size), s.Radius(radius), s.NoShrink(true))
	return true
}
