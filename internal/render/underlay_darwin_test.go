//go:build darwin && !ios

package render

import (
	"errors"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestMacVKUnderlayWithoutDriver(t *testing.T) {
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv: %v", err)
	}
	c := mpv.NewNativeController(lib)
	if err := c.SetPreInitOptions(map[string]string{"ao": "null"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Shutdown)
	e := NewMPVRenderEngine()
	e.ctrl = c
	t.Setenv("VK_DRIVER_FILES", t.TempDir()+"/missing.json")
	if host, err := NewMacVKUnderlay(e, nil); host != nil || !errors.Is(err, ErrUnderlayUnavailable) {
		t.Fatalf("host=%v error=%v", host, err)
	}
	if vo, err := c.GetString("options/vo"); err != nil || vo != "libmpv" {
		t.Fatalf("fallback VO = %q, %v", vo, err)
	}
}
