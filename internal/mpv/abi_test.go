package mpv

import (
	"testing"
	"unsafe"
)

func TestUserCanExchangeNativeValuesOn64BitPlatforms(t *testing.T) {
	// Given libmpv's documented 64-bit ABI, when Go exchanges nodes and
	// render parameters, then their sizes and field offsets match the C layout.
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("test covers the 64-bit ABI")
	}
	if unsafe.Sizeof(Node{}) != 16 || unsafe.Offsetof(Node{}.Format) != 8 {
		t.Fatal("mpv_node layout mismatch")
	}
	if unsafe.Sizeof(NodeList{}) != 24 || unsafe.Offsetof(NodeList{}.Values) != 8 || unsafe.Offsetof(NodeList{}.Keys) != 16 {
		t.Fatal("mpv_node_list layout mismatch")
	}
	if unsafe.Sizeof(ByteArray{}) != 16 || unsafe.Sizeof(RenderParam{}) != 16 || unsafe.Offsetof(RenderParam{}.Data) != 8 {
		t.Fatal("libmpv value layout mismatch")
	}
	if unsafe.Sizeof(RawEvent{}) != 24 || unsafe.Offsetof(RawEvent{}.Data) != 16 {
		t.Fatal("mpv_event layout mismatch")
	}
}
