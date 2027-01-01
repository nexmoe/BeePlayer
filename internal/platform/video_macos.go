//go:build darwin && !ios

package platform

import (
	"context"
	"strconv"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

var displayRefresh = sync.OnceValue(func() func(uint32) float64 {
	var copyMode func(uint32) uintptr
	var refresh func(uintptr) float64
	var release func(uintptr)
	for name, fn := range map[string]any{"CGDisplayCopyDisplayMode": &copyMode, "CGDisplayModeGetRefreshRate": &refresh, "CGDisplayModeRelease": &release} {
		addr, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return func(uint32) float64 { return 0 }
		}
		purego.RegisterFunc(fn, addr)
	}
	return func(id uint32) float64 {
		mode := copyMode(id)
		if mode == 0 {
			return 0
		}
		defer release(mode)
		return refresh(mode)
	}
})

func appleDisplay(ctx context.Context) (c playback.Capabilities) {
	var id uint32
	withPlaybackWindow(ctx, func(handle uintptr) {
		sel := objc.RegisterName
		screen := objc.ID(handle).Send(sel("screen"))
		if screen == 0 {
			return
		}
		number := objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), "NSScreenNumber")
		desc := screen.Send(sel("deviceDescription"))
		if desc != 0 {
			if n := desc.Send(sel("objectForKey:"), number); n != 0 {
				id = uint32(n.Send(sel("unsignedIntValue")))
			}
		}
		get := func(name string) float64 {
			method := sel(name)
			if screen.Send(sel("respondsToSelector:"), method) == 0 {
				return 0
			}
			return objc.Send[float64](screen, method)
		}
		c.EDRHeadroom = get("maximumExtendedDynamicRangeColorComponentValue")
		c.PotentialHeadroom = get("maximumPotentialExtendedDynamicRangeColorComponentValue")
		// macOS often reports 1.0 until the first EDR layer is attached.
		// This permits a request. Neither value confirms the output range.
		if c.PotentialHeadroom > 1 {
			c.HDR, c.HLG, c.SurfaceHDR = playback.Yes, playback.Yes, playback.Yes
		} else if c.PotentialHeadroom == 1 {
			c.HDR, c.HLG, c.SurfaceHDR = playback.No, playback.No, playback.No
		}
	})
	if id != 0 {
		c.DisplayID = "cg-" + strconv.FormatUint(uint64(id), 10)
		c.RefreshHz = displayRefresh()(id)
	}
	return c
}
