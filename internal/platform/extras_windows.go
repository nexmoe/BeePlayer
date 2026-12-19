package platform

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func (platformExtras) IsDarkSystemTheme() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

func setDefaultPlayer([]string) error {
	// Windows protects the per-user default associations. Open Settings and
	// leave confirmation to the owner of the desktop session.
	uri := "ms-settings:defaultapps"
	for _, registration := range []struct {
		hive  registry.Key
		query string
	}{
		{registry.CURRENT_USER, "registeredAppUser"},
		{registry.LOCAL_MACHINE, "registeredAppMachine"},
	} {
		key, err := registry.OpenKey(registration.hive, `Software\RegisteredApplications`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		_, _, err = key.GetStringValue("BeePlayer")
		key.Close()
		if err == nil {
			uri += "?" + registration.query + "=BeePlayer"
			break
		}
	}
	file, err := windows.UTF16PtrFromString(uri)
	if err != nil {
		return err
	}
	const showNormal = 1
	if err = windows.ShellExecute(0, nil, file, nil, nil, showNormal); err != nil {
		return err
	}
	return ErrUserActionRequired
}

type memoryStatus struct {
	length, load                                                                          uint32
	totalPhys, availPhys, totalPage, availPage, totalVirtual, availVirtual, availExtended uint64
}

type displayDevice struct {
	size        uint32
	name        [32]uint16
	description [128]uint16
	flags       uint32
	id, key     [128]uint16
}

func readSystemDetails() SystemDetails {
	var info SystemDetails
	version := windows.RtlGetVersion()
	info.OSVersion = fmt.Sprintf("%d.%d.%d", version.MajorVersion, version.MinorVersion, version.BuildNumber)
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		info.CPU, _, _ = key.GetStringValue("ProcessorNameString")
		info.CPU = strings.TrimSpace(info.CPU)
		key.Close()
	}
	memory := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	var state memoryStatus
	state.length = uint32(unsafe.Sizeof(state))
	if ok, _, _ := memory.Call(uintptr(unsafe.Pointer(&state))); ok != 0 {
		info.RAMBytes = state.totalPhys
	}
	enum := windows.NewLazySystemDLL("user32.dll").NewProc("EnumDisplayDevicesW")
	var names []string
	for i := uintptr(0); i < 32; i++ {
		var device displayDevice
		device.size = uint32(unsafe.Sizeof(device))
		if ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&device)), 0); ok == 0 {
			break
		}
		const mirroringDriver = 8
		if device.flags&mirroringDriver == 0 {
			names = append(names, windows.UTF16ToString(device.description[:]))
		}
	}
	info.GPU = strings.Join(names, ", ")
	return info
}
