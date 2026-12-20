package render

import "unsafe"

// foreignPointer converts an address returned by a native API. The API owns
// the allocation and determines the lifetime and type of the resulting pointer.
func foreignPointer(address uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&address))
}
