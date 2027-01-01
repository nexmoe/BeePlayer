package render

import (
	"testing"
)

func TestFillOpaqueAlphaBGRA(t *testing.T) {
	for _, tc := range []struct {
		name     string
		w, h     int
		padBytes int
	}{
		{name: "1x1", w: 1, h: 1, padBytes: 0},
		{name: "odd-width-7x3-padded", w: 7, h: 3, padBytes: 36},
		{name: "wide-33x5-aligned", w: 33, h: 5, padBytes: 60},
		{name: "hd-16x9", w: 16, h: 9, padBytes: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stride := tc.w*4 + tc.padBytes
			pix := make([]byte, stride*tc.h)
			for i := range pix {
				pix[i] = byte((i*7 + 13) % 251)
			}
			orig := append([]byte(nil), pix...)
			fillOpaqueAlphaBGRA(pix, tc.w, tc.h, stride)

			for y := 0; y < tc.h; y++ {
				rowOff := y * stride
				for x := 0; x < tc.w; x++ {
					p := rowOff + x*4
					if pix[p] != orig[p] || pix[p+1] != orig[p+1] || pix[p+2] != orig[p+2] {
						t.Fatalf("(%d,%d) RGB corrupted: got=%v want=%v", x, y, pix[p:p+3], orig[p:p+3])
					}
					if pix[p+3] != 255 {
						t.Fatalf("(%d,%d) alpha=%d, want 255", x, y, pix[p+3])
					}
				}
				// Padding bytes beyond w*4 must remain untouched.
				for off := tc.w * 4; off < stride; off++ {
					if pix[rowOff+off] != orig[rowOff+off] {
						t.Fatalf("row %d padding byte %d modified", y, off)
					}
				}
			}
		})
	}
}

func BenchmarkFillOpaqueAlphaBGRA_1080p(b *testing.B) {
	const w, h = 1920, 1080
	stride := (w*4 + 63) &^ 63
	pix := make([]byte, stride*h)
	b.SetBytes(int64(w * h * 4))
	b.ReportAllocs()
	for b.Loop() {
		fillOpaqueAlphaBGRA(pix, w, h, stride)
	}
}

func BenchmarkFillOpaqueAlphaBGRA_4K(b *testing.B) {
	const w, h = 3840, 2160
	stride := (w*4 + 63) &^ 63
	pix := make([]byte, stride*h)
	b.SetBytes(int64(w * h * 4))
	b.ReportAllocs()
	for b.Loop() {
		fillOpaqueAlphaBGRA(pix, w, h, stride)
	}
}
