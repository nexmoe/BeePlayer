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

func TestVulkanPipelineImportsRemainLGPLCompatible(t *testing.T) {
	imports := []string{
		"@rpath/libvulkan.1.dylib", "@rpath/libMoltenVK.dylib",
		"@rpath/libshaderc_shared.dylib", "@rpath/libplacebo.351.dylib",
	}
	ffmpeg := []byte("LGPL version 2.1 or later\x00--disable-gpl --disable-version3 --disable-nonfree --enable-vulkan --enable-libplacebo\x00")
	if got := scan(ffmpeg, imports, true, false); len(got) != 0 {
		t.Fatalf("LGPL Vulkan pipeline rejected: %v", got)
	}
	if got := scan([]byte("-Dgpl=false -Dlibmpv=true -Dvulkan=enabled -Dlibplacebo=enabled\x00"), imports, false, true); len(got) != 0 {
		t.Fatalf("LGPL mpv Vulkan pipeline rejected: %v", got)
	}
	imports = append(imports, "@rpath/libx265.215.dylib")
	if got := strings.Join(scan(ffmpeg, imports, true, false), "\n"); !strings.Contains(got, "libx265") {
		t.Fatalf("prohibited dependency accepted: %s", got)
	}
	if got := strings.Join(scan(nil, []string{"libx265.so.215"}, false, false), "\n"); !strings.Contains(got, "libx265") {
		t.Fatalf("prohibited transitive dependency accepted: %s", got)
	}
}

func TestKnownPipelineLibraryLicenses(t *testing.T) {
	for name, want := range map[string]string{
		"@rpath/libvulkan.1.dylib": "Apache-2.0", "vulkan-1.dll": "Apache-2.0",
		"libMoltenVK.dylib": "Apache-2.0", "libshaderc_shared.so.1": "Apache-2.0",
		"libplacebo.so.351": "LGPL-2.1-or-later", "libx265.so": "",
	} {
		if got := knownLibraryLicense(name); got != want {
			t.Errorf("license of %s = %q, want %q", name, got, want)
		}
	}
}

func TestSelfContainedIOSLibmpvScan(t *testing.T) {
	clean := []byte("libavutil license: LGPL version 2.1 or later\x00--disable-gpl --disable-version3 --disable-nonfree --enable-securetransport\x00-Dlibmpv=true -Dgpl=false -Dios-gl=enabled\x00")
	if got := scan(clean, []string{"/System/Library/Frameworks/VideoToolbox.framework/VideoToolbox"}, true, true); len(got) != 0 {
		t.Fatalf("clean iOS self-contained libmpv rejected: %v", got)
	}
	v3 := []byte("libavutil license: LGPL version 3 or later\x00--enable-version3 --enable-gmp --enable-gnutls\x00-Dlibmpv=true -Dgpl=false\x00")
	got := strings.Join(scan(v3, nil, true, true), "\n")
	for _, want := range []string{"license marker", "--enable-version3"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in iOS LGPLv3 rejection:\n%s", want, got)
		}
	}
}
