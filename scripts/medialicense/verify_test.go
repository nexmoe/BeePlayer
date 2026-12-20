package medialicense

import (
	"strings"
	"testing"
)

func TestScan(t *testing.T) {
	clean := []byte("libavutil license: LGPL version 2.1 or later\x00--disable-gpl --disable-nonfree --disable-librubberband --enable-shared\x00")
	if got := scan(clean, []string{"@rpath/libdav1d.7.dylib"}, true, false); len(got) != 0 {
		t.Fatalf("clean FFmpeg configuration: %v", got)
	}
	if got := scan([]byte("-Dlibmpv=true -Dgpl=false\x00"), nil, false, true); len(got) != 0 {
		t.Fatalf("clean libmpv configuration: %v", got)
	}

	bad := []byte("GPL version 2 or later\x00--enable-gpl --enable-libx265 --enable-nonfree\x00")
	got := strings.Join(scan(bad, []string{"@rpath/librubberband.2.dylib", "/opt/lib/libcdio_paranoia.2.dylib", "LIBXVIDCORE-4.DLL"}, true, false), "\n")
	for _, want := range []string{"license marker", "--enable-gpl", "--enable-libx265", "--enable-nonfree", "librubberband", "libcdio_paranoia", "LIBXVIDCORE"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in findings:\n%s", want, got)
		}
	}
	if got := scan([]byte("-Dgpl=true\x00"), nil, false, true); len(got) != 1 {
		t.Fatalf("GPL libmpv configuration: %v", got)
	}
}
