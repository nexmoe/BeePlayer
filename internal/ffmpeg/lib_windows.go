package ffmpeg

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

func libraryNames(name string, majors []int) []string {
	names := []string{name + ".dll", "lib" + name + ".dll"}
	for _, major := range majors {
		names = append(names, fmt.Sprintf("%s-%d.dll", name, major), fmt.Sprintf("lib%s-%d.dll", name, major))
	}
	return names
}

func libraryVersion(path, symbol string) uint32 {
	flags := uintptr(windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	if filepath.IsAbs(path) {
		flags |= windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR
	}
	handle, err := windows.LoadLibraryEx(path, 0, flags)
	if err != nil {
		return 0
	}
	defer windows.FreeLibrary(handle)
	addr, err := windows.GetProcAddress(handle, symbol)
	if err != nil {
		return 0
	}
	var version func() uint32
	purego.RegisterFunc(&version, addr)
	return version()
}

func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func lowPriorityCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS}
	return cmd
}
