//go:build linux && !android

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ebitengine/purego"
)

func probeHardware(ctx context.Context) (map[string]string, error) {
	out := make(map[string]string)
	detected := probeVAAPI(ctx, out)
	if !detected {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if data, err := exec.CommandContext(ctx, "vainfo").Output(); err == nil {
			detected = true
			for line := range strings.Lines(string(data)) {
				profile, entry, _ := strings.Cut(line, ":")
				if strings.TrimSpace(entry) == "VAEntrypointVLD" {
					noteProfile(out, strings.TrimSpace(profile), "VAProfile", "vaapi")
				}
			}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if data, err := exec.CommandContext(ctx, "vdpauinfo").Output(); err == nil {
			detected = true
			readDecoders := false
			for line := range strings.Lines(string(data)) {
				if strings.HasPrefix(strings.TrimSpace(line), "Decoder capabilities") {
					readDecoders = true
					continue
				}
				if strings.HasPrefix(strings.TrimSpace(line), "Output surface") {
					break
				}
				fields := strings.Fields(line)
				if readDecoders && len(fields) == 5 && decoderNumbers.MatchString(strings.Join(fields[1:], " ")) {
					noteProfile(out, fields[0], "", "vdpau")
				}
			}
		}
	}
	if !detected {
		return out, fmt.Errorf("no usable VA-API or VDPAU device: %w", ErrUnsupported)
	}
	return out, nil
}

var decoderNumbers = regexp.MustCompile(`^[0-9]+ [0-9]+ [0-9]+ [0-9]+$`)

func noteProfile(out map[string]string, profile, prefix, backend string) {
	for _, codec := range videoCodecs {
		if strings.HasPrefix(strings.ToLower(strings.TrimPrefix(profile, prefix)), codec) && out[codec] == "" {
			out[codec] = backend
		}
	}
}

func probeVAAPI(ctx context.Context, out map[string]string) bool {
	nodes, _ := filepath.Glob("/dev/dri/renderD*")
	if len(nodes) == 0 {
		return false
	}
	va, err := purego.Dlopen("libva.so.2", purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return false
	}
	defer purego.Dlclose(va)
	drm, err := purego.Dlopen("libva-drm.so.2", purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return false
	}
	defer purego.Dlclose(drm)
	var (
		display                 func(int32) uintptr
		initialize              func(uintptr, *int32, *int32) int32
		terminate               func(uintptr) int32
		maxProfiles, maxEntries func(uintptr) int32
		queryProfiles           func(uintptr, *int32, *int32) int32
		queryEntries            func(uintptr, int32, *int32, *int32) int32
		profileName             func(int32) string
	)
	for _, binding := range []struct {
		lib    uintptr
		symbol string
		fn     any
	}{
		{drm, "vaGetDisplayDRM", &display},
		{va, "vaInitialize", &initialize}, {va, "vaTerminate", &terminate},
		{va, "vaMaxNumProfiles", &maxProfiles}, {va, "vaMaxNumEntrypoints", &maxEntries},
		{va, "vaQueryConfigProfiles", &queryProfiles}, {va, "vaQueryConfigEntrypoints", &queryEntries},
		{va, "vaProfileStr", &profileName},
	} {
		addr, err := purego.Dlsym(binding.lib, binding.symbol)
		if err != nil {
			return false
		}
		purego.RegisterFunc(binding.fn, addr)
	}
	for _, node := range nodes {
		if ctx.Err() != nil {
			return false
		}
		ok := func() bool {
			device, err := os.OpenFile(node, os.O_RDWR, 0)
			if err != nil {
				return false
			}
			defer device.Close()
			d := display(int32(device.Fd()))
			var major, minor int32
			if d == 0 || initialize(d, &major, &minor) != 0 {
				return false
			}
			defer terminate(d)
			profiles, entries := maxProfiles(d), maxEntries(d)
			if profiles <= 0 || entries <= 0 || profiles > 1024 || entries > 1024 {
				return false
			}
			profileList, entryList := make([]int32, profiles), make([]int32, entries)
			var count int32
			if queryProfiles(d, &profileList[0], &count) != 0 || count < 0 || count > profiles {
				return false
			}
			for _, profile := range profileList[:count] {
				var n int32
				const decodeVLD = 1
				if queryEntries(d, profile, &entryList[0], &n) == 0 && n >= 0 && n <= entries && slices.Contains(entryList[:n], decodeVLD) {
					noteProfile(out, profileName(profile), "VAProfile", "vaapi")
				}
			}
			return true
		}()
		if ok {
			return true
		} // mpv defaults to the first usable DRM render device.
	}
	return false
}
