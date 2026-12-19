package ffmpeg

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// LibraryVersions contains the packed libav version integers (major<<16 | minor<<8 | micro).
// A zero value means that the corresponding library or version symbol was unavailable.
type LibraryVersions struct {
	AVFormat, AVCodec, AVUtil, SWScale uint32
}

// ProbeLibraryVersions discovers the available FFmpeg libraries and calls only
// their scalar version functions. The results describe libraries independently.
func ProbeLibraryVersions() (LibraryVersions, error) {
	var versions LibraryVersions
	var errs []error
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
		dirs := append(mediaDirs(), "")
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
	var dirs []string
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		dirs = append(dirs, filepath.Join(filepath.Dir(dir), "Frameworks"), filepath.Join(dir, "Frameworks"), dir,
			filepath.Join(dir, "deps", "lib"), filepath.Join(dir, "deps", runtime.GOOS+"-"+runtime.GOARCH))
	}
	if cwd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(cwd, "deps", "lib"), filepath.Join(cwd, "deps", runtime.GOOS+"-"+runtime.GOARCH))
	}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/opt/homebrew/lib", "/usr/local/lib")
	}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/Applications/IINA.app/Contents/Frameworks")
	}
	return dirs
}

func findExecutable(name string) (string, error) {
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
