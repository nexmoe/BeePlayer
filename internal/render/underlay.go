package render

import (
	"errors"
	"github.com/egoist/mygo/ui"
)

var ErrUnderlayUnavailable = errors.New("native video underlay unavailable")

// RenderMode is the requested presentation strategy. Auto uses an underlay
// only when one is available for the current media and window.
type RenderMode uint8

const (
	RenderModeAuto RenderMode = iota
	RenderModeNativeUnderlay
	RenderModeSharedTexture
)

// UnderlayHost owns the platform video surface beneath the UI. Layout uses
// logical top-left coordinates and the window height and display scale.
type UnderlayHost interface {
	Attach(window uintptr) error
	Layout(x, y, w, h, winH, scale float64)
	SetHDR(bool)
	Active() bool
	Close()
}

// EmbeddedUnderlay is implemented by hosts that MyGo embeds directly.
type EmbeddedUnderlay interface {
	UnderlayHost
	PlatformView() ui.PlatformView
}
