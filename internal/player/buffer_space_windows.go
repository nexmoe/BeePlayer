package player

import "golang.org/x/sys/windows"

func bufferSpaceAvailable(path string) bool {
	dir, err := windows.UTF16PtrFromString(path)
	var free uint64
	return err == nil && windows.GetDiskFreeSpaceEx(dir, &free, nil, nil) == nil && free > 1<<30
}
