//go:build darwin || linux

package mpv

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ebitengine/purego"
)

// LoadLibrary searches BEEPLAYER_MPV_LIB, supplied paths, then platform defaults.
// Supplied paths can name a library or a directory.
func LoadLibrary(searchDirs ...string) (*Library, error) {
	if override := os.Getenv("BEEPLAYER_MPV_LIB"); override != "" {
		searchDirs = append([]string{override}, searchDirs...)
	}
	exePath, _ := os.Executable()
	cwd, _ := os.Getwd()
	var errs []string
	for _, path := range librarySearchPaths(searchDirs, exePath, cwd) {
		l, err := openLibrary(path)
		if err == nil {
			return l, nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", path, err))
	}
	return nil, fmt.Errorf("load libmpv: %s", strings.Join(errs, "; "))
}

func librarySearchPaths(searchDirs []string, exePath, cwd string) []string {
	names := []string{"libmpv.so.2", "libmpv.so"}
	if runtime.GOOS == "darwin" {
		names = []string{"libmpv.2.dylib", "libmpv.dylib"}
	}
	var paths []string
	seen := make(map[string]bool)
	addPath := func(path string) {
		// Bare names use the dynamic loader's search path.
		if cwd != "" && !filepath.IsAbs(path) && strings.ContainsRune(path, filepath.Separator) {
			path = filepath.Join(cwd, path)
		}
		key := filepath.Clean(path)
		if !seen[key] {
			seen[key] = true
			paths = append(paths, path)
		}
	}
	addDir := func(dir string) {
		for _, name := range names {
			addPath(filepath.Join(dir, name))
		}
	}
	for _, dir := range searchDirs {
		if strings.HasSuffix(dir, ".dylib") || strings.Contains(filepath.Base(dir), ".so") {
			addPath(dir)
		} else {
			addDir(dir)
		}
	}
	if exePath != "" {
		dir := filepath.Dir(exePath)
		addDir(filepath.Join(dir, "..", "Frameworks"))
		addDir(dir)
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	addDir(filepath.Join(cwd, "deps", platform))
	addDir(filepath.Join(cwd, "deps", "lib"))

	addAncestorDeps := func(path string, levels int) {
		for range levels {
			parent := filepath.Dir(path)
			if parent == path {
				break
			}
			for _, subdir := range []string{platform, "lib"} {
				dir := filepath.Join(parent, "deps", subdir)
				if info, err := os.Stat(dir); err == nil && info.IsDir() {
					addDir(dir)
				}
			}
			path = parent
		}
	}
	if exePath != "" {
		addAncestorDeps(exePath, 8)
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != exePath {
			addAncestorDeps(resolved, 8)
		}
	}
	if cwd != "" {
		addAncestorDeps(cwd, 4)
	}

	if runtime.GOOS == "darwin" {
		addDir("/opt/homebrew/lib")
		addDir("/usr/local/lib")
	}
	for _, name := range names {
		addPath(name)
	}
	return paths
}

func openLibrary(path string) (*Library, error) {
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil && runtime.GOOS == "darwin" && filepath.IsAbs(path) {
		if preloadDependencies(path) == nil {
			handle, err = purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		}
	}
	if err != nil {
		return nil, err
	}
	lib, err := bindLibrary(func(name string) (uintptr, error) { return purego.Dlsym(handle, name) })
	if err != nil {
		purego.Dlclose(handle)
	}
	return lib, err
}
