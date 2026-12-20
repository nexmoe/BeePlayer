package platform

import (
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var getGUIThreadInfo = windows.NewLazySystemDLL("user32.dll").NewProc("GetGUIThreadInfo")

func WindowLiveResize(win *mygo.Window) (active, known bool) {
	type guiThreadInfo struct {
		size, flags                                   uint32
		active, focus, capture, menu, moveSize, caret uintptr
		caretRect                                     [4]int32
	}
	var info guiThreadInfo
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := getGUIThreadInfo.Call(uintptr(windows.GetCurrentThreadId()), uintptr(unsafe.Pointer(&info)))
	const guiInMoveSize = 0x0002
	return info.flags&guiInMoveSize != 0 && info.moveSize == win.NativeHandle(), ok != 0
}
