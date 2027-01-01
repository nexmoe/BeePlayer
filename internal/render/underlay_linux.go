//go:build linux && !android

package render

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ebitengine/purego"

	"github.com/nexmoe/BeePlayer/internal/render/wlbridge"
)

func NewNativeUnderlay(_ *MPVRenderEngine, _ func(bool)) (UnderlayHost, error) {
	wayland := os.Getenv("WAYLAND_DISPLAY")
	if wayland != "" {
		if !filepath.IsAbs(wayland) {
			runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
			if runtimeDir == "" {
				return nil, ErrUnderlayUnavailable
			}
			wayland = filepath.Join(runtimeDir, wayland)
		}
		caps, err := wlbridge.ProbeGlobals(wayland)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnderlayUnavailable, err)
		}
		// MyGo beta.15 owns its GTK connection and does not expose a Wayland
		// parent on the proxy's connection. Never use a foreign object ID.
		if err := caps.SDR(); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnderlayUnavailable, err)
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if err := probeX11(); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnderlayUnavailable, err)
		}
		return nil, fmt.Errorf("%w: MyGo's X11 renderer has no native underlay embedding", ErrUnderlayUnavailable)
	}
	return nil, ErrUnderlayUnavailable
}

func probeX11() error {
	lib, err := purego.Dlopen("libxcb.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return err
	}
	defer purego.Dlclose(lib)
	var connect func(*byte, *int32) uintptr
	var status func(uintptr) int32
	var disconnect func(uintptr)
	for _, entry := range []struct {
		name string
		dst  any
	}{
		{"xcb_connect", &connect},
		{"xcb_connection_has_error", &status},
		{"xcb_disconnect", &disconnect},
	} {
		addr, err := purego.Dlsym(lib, entry.name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(entry.dst, addr)
	}
	conn := connect(nil, nil)
	if conn == 0 {
		return fmt.Errorf("cannot connect to X11")
	}
	defer disconnect(conn)
	if code := status(conn); code != 0 {
		return fmt.Errorf("X11 connection failed: %d", code)
	}
	return nil
}
