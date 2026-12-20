package platform

import "github.com/egoist/mygo"

// appKitWindowFrame has the layout of NSRect on 64-bit macOS.
type appKitWindowFrame struct {
	X, Y, Width, Height float64
}

func toAppKitWindowFrame(bounds mygo.Rectangle, primaryHeight float64) appKitWindowFrame {
	return appKitWindowFrame{
		X:      float64(bounds.X),
		Y:      primaryHeight - float64(bounds.Y) - float64(bounds.Height),
		Width:  float64(bounds.Width),
		Height: float64(bounds.Height),
	}
}
