//go:build android

package platform

import (
	"runtime"

	"github.com/egoist/mygo"
	"golang.org/x/sys/unix"
)

func (platformExtras) IsDarkSystemTheme() bool { return mygo.Theme.IsDark() }

func readSystemDetails() SystemDetails {
	var info SystemDetails
	info.OSVersion = "Android"
	info.CPU = runtime.GOARCH
	info.GPU = "Android GPU"
	var sys unix.Sysinfo_t
	if unix.Sysinfo(&sys) == nil {
		info.RAMBytes = uint64(sys.Totalram) * uint64(sys.Unit)
	}
	return info
}
