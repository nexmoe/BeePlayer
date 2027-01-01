//go:build darwin || linux

package ffmpeg

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/ebitengine/purego"
)

func libraryNames(name string, majors []int) []string {
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		names := []string{"lib" + name + ".dylib"}
		for _, major := range majors {
			names = append(names, fmt.Sprintf("lib%s.%d.dylib", name, major))
		}
		return names
	}
	names := []string{"lib" + name + ".so"}
	for _, major := range majors {
		names = append(names, fmt.Sprintf("lib%s.so.%d", name, major))
	}
	return names
}

func libraryVersion(path, symbol string) uint32 {
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return 0
	}
	defer purego.Dlclose(handle)
	addr, err := purego.Dlsym(handle, symbol)
	if err != nil {
		return 0
	}
	var version func() uint32
	purego.RegisterFunc(&version, addr)
	return version()
}

func configureCommand(*exec.Cmd) {}

func lowPriorityCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	if nice, err := exec.LookPath("nice"); err == nil {
		args = append([]string{"-n", "10", bin}, args...)
		return exec.CommandContext(ctx, nice, args...)
	}
	return exec.CommandContext(ctx, bin, args...)
}
