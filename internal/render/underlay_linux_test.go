//go:build linux

package render

import (
	"errors"
	"testing"
)

func TestNativeUnderlayHeadless(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	host, err := NewNativeUnderlay(NewMPVRenderEngine(), nil)
	if host != nil || !errors.Is(err, ErrUnderlayUnavailable) {
		t.Fatalf("headless underlay host %v, error %v", host, err)
	}
}
