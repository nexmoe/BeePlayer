package platform

import (
	"math"
	"os"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

func TestNativeAspectLock(t *testing.T) {
	if os.Getenv("BEEPLAYER_NATIVE_WINDOW_TEST") != "1" {
		t.Skip("requires an interactive macOS desktop session")
	}
	t.Run("user can lock and unlock a native video window", func(t *testing.T) {
		// Given a real AppKit window and an observer for its fullscreen transition.
		win := mygo.NewWindow(mygo.WindowOptions{Width: 800, Height: 450, Hidden: true})
		defer win.Destroy()
		var got float64
		type size struct{ Width, Height float64 }
		var increments, unlocked size
		mygo.RunOnMain(func() {
			lock := NewAspectLock(win)
			handle := objc.ID(win.NativeHandle())
			contentAspect := objc.RegisterName("contentAspectRatio")
			// When MyGo applies a non-integral aspect and then suspends it on entry to fullscreen.
			const ratio = 37.0 / 21
			lock.Set(ratio, 0)
			native := objc.Send[size](handle, contentAspect)
			got = native.Width / native.Height
			off := OnAspectLockFullScreenEntry(win, func() { lock.Set(0, 0) })
			defer off()
			center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(objc.RegisterName("defaultCenter"))
			name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "NSWindowWillEnterFullScreenNotification")
			center.Send(objc.RegisterName("postNotificationName:object:"), name, handle)
			increments = objc.Send[size](handle, objc.RegisterName("resizeIncrements"))
			unlocked = objc.Send[size](handle, contentAspect)
		})
		// Then both floating-point fields cross the ARM64 ABI and free resize is restored.
		if math.IsNaN(got) || math.Abs(got-37.0/21) > 1e-10 {
			t.Fatalf("AppKit content aspect ratio = %v, want %v", got, 37.0/21)
		}
		if unlocked != (size{}) {
			t.Fatalf("AppKit content aspect after release = %v, want (0, 0)", unlocked)
		}
		if increments != (size{1, 1}) {
			t.Fatalf("AppKit resize increments = %v, want (1, 1)", increments)
		}
	})
}
