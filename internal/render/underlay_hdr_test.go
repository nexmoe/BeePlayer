package render

import (
	"testing"
	"unsafe"
)

func TestDXGIUnderlayColorAndMetadata(t *testing.T) {
	m := dxgiHDR10{Red: [2]uint16{35400, 14600}, Green: [2]uint16{8500, 39850}, Blue: [2]uint16{6550, 2300}, White: [2]uint16{15635, 16450}, MaxMastering: 1000, MinMastering: 50, MaxCLL: 1000, MaxFALL: 400}
	if unsafe.Sizeof(m) != 28 {
		t.Fatalf("HDR10 ABI size %d", unsafe.Sizeof(m))
	}
	for _, tc := range []struct {
		format uint32
		hdr    bool
		space  uint32
		send   bool
	}{
		{dxgiRGBA16Float, true, dxgiLinear709, false},
		{dxgiRGBA16Float, false, dxgiLinear709, false},
		{dxgiRGB10A2, true, dxgiPQ2020, true},
		{dxgiRGB10A2, false, 0, false},
	} {
		got, signal := dxgiPresentation(tc.format, tc.hdr, &m)
		if got != tc.space || (signal != nil) != tc.send {
			t.Errorf("%+v: got %d,%v", tc, got, signal)
		}
	}
}
