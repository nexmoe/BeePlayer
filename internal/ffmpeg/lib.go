package ffmpeg

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// LibraryVersions contains the packed libav version integers (major<<16 | minor<<8 | micro).
// A zero value means that the corresponding library or version symbol was unavailable.
type LibraryVersions struct {
	AVFormat, AVCodec, AVUtil, SWScale uint32
}

// ProbeLibraryVersions discovers the available FFmpeg libraries and calls only
// their scalar version functions. The results describe libraries independently.
func ProbeLibraryVersions() (LibraryVersions, error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		api, err := loadLibAV()
		if err != nil {
			return LibraryVersions{}, err
		}
		return api.versions, nil
	}
	var versions LibraryVersions
	var errs []error
	dirs := append(mediaDirs(), "")
	for _, lib := range []struct {
		name    string
		majors  []int
		version *uint32
	}{
		{"avutil", []int{61, 60, 59, 58, 57}, &versions.AVUtil},
		{"avcodec", []int{63, 62, 61, 60, 59}, &versions.AVCodec},
		{"avformat", []int{63, 62, 61, 60, 59}, &versions.AVFormat},
		{"swscale", []int{10, 9, 8, 7, 6}, &versions.SWScale},
	} {
		symbol := lib.name + "_version"
		for _, dir := range dirs {
			for _, name := range libraryNames(lib.name, lib.majors) {
				*lib.version = libraryVersion(filepath.Join(dir, name), symbol)
				if *lib.version != 0 {
					break
				}
			}
			if *lib.version != 0 {
				break
			}
		}
		if *lib.version == 0 {
			errs = append(errs, fmt.Errorf("FFmpeg library or symbol unavailable: %s", symbol))
		}
	}
	return versions, errors.Join(errs...)
}

func mediaDirs() []string {
	exePath, _ := os.Executable()
	cwd, _ := os.Getwd()
	return mediaSearchDirs(exePath, cwd)
}

func mediaSearchDirs(exePath, cwd string) []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(paths ...string) {
		for _, path := range paths {
			if !seen[path] {
				seen[path] = true
				dirs = append(dirs, path)
			}
		}
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	if exePath != "" {
		dir := filepath.Dir(exePath)
		add(filepath.Join(filepath.Dir(dir), "Frameworks"), filepath.Join(dir, "Frameworks"), dir,
			filepath.Join(dir, "deps", "lib"), filepath.Join(dir, "deps", platform))
	}
	if cwd != "" {
		add(filepath.Join(cwd, "deps", "lib"), filepath.Join(cwd, "deps", platform))
	}

	addAncestorDeps := func(path string, levels int) {
		for range levels {
			parent := filepath.Dir(path)
			if parent == path {
				break
			}
			for _, subdir := range []string{platform, "lib"} {
				dir := filepath.Join(parent, "deps", subdir)
				if info, err := os.Stat(dir); err == nil && info.IsDir() {
					add(dir)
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

	if runtime.GOOS != "windows" {
		add("/opt/homebrew/lib", "/usr/local/lib")
	}
	return dirs
}

var executablePaths sync.Map

func findExecutable(name string) (string, error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return "", fmt.Errorf("%s subprocess is unavailable on %s", name, runtime.GOOS)
	}
	// Packaged tools can also be resolved relative to the working directory.
	cwd, _ := os.Getwd()
	key := struct{ name, path, cwd string }{name, os.Getenv("PATH"), cwd}
	if cached, ok := executablePaths.Load(key); ok {
		if path, err := exec.LookPath(cached.(string)); err == nil {
			return path, nil
		}
		executablePaths.Delete(key)
	}
	path, err := resolveExecutable(name)
	if err == nil && filepath.IsAbs(path) {
		executablePaths.Store(key, path)
	}
	return path, err
}

func resolveExecutable(name string) (string, error) {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dirs := mediaDirs()
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	for _, dir := range dirs {
		// Use the lib folder and the sibling bin folder for packaged FFmpeg builds.
		for _, candidate := range []string{filepath.Join(dir, name), filepath.Join(dir, "..", "bin", name)} {
			if path, err := exec.LookPath(candidate); err == nil {
				return path, nil
			}
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("locate %s in the application or PATH: %w", strings.TrimSuffix(name, ".exe"), err)
	}
	return path, nil
}
