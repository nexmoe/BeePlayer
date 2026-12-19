//go:build darwin || linux

package mpv

import (
	"fmt"
	"github.com/ebitengine/purego"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// LoadLibrary searches the supplied directories followed by platform defaults.
// A supplied path to a library is also accepted.
func LoadLibrary(searchDirs ...string) (*Library, error) {
	names := []string{"libmpv.so.2", "libmpv.so"}
	if runtime.GOOS == "darwin" {
		names = []string{"libmpv.2.dylib", "libmpv.dylib"}
	}
	paths := []string{}
	add := func(dir string) {
		for _, n := range names {
			paths = append(paths, filepath.Join(dir, n))
		}
	}
	for _, dir := range searchDirs {
		if strings.HasSuffix(dir, ".dylib") || strings.Contains(filepath.Base(dir), ".so") {
			paths = append(paths, dir)
		} else {
			add(dir)
		}
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Join(filepath.Dir(exe), "..", "Frameworks"))
		add(filepath.Dir(exe))
	}
	add("deps/lib")
	if runtime.GOOS == "darwin" {
		add("/opt/homebrew/lib")
		add("/usr/local/lib")
		paths = append(paths, "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib")
	}
	paths = append(paths, names...)
	var errs []string
	for _, path := range paths {
		h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil && runtime.GOOS == "darwin" && filepath.IsAbs(path) {
			if preloadDependencies(path) == nil {
				h, err = purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		l, err := bindLibrary(func(n string) (uintptr, error) { return purego.Dlsym(h, n) })
		if err == nil {
			return l, nil
		}
		purego.Dlclose(h)
		errs = append(errs, fmt.Sprintf("%s: %v", path, err))
	}
	return nil, fmt.Errorf("load libmpv: %s", strings.Join(errs, "; "))
}
