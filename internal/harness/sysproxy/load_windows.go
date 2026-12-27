// Adapted from github.com/yetone/alma/server-go/internal/sysproxy.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package sysproxy

import (
	"encoding/binary"
	"syscall"
)

func init() { winInet = readWinInet }

// readWinInet reads HKCU's Internet Settings, read-only.
func readWinInet() (WinInet, error) {
	path, _ := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_QUERY_VALUE, &key); err != nil {
		return WinInet{}, err
	}
	defer syscall.RegCloseKey(key)

	read := func(name string, kind uint32) []byte {
		value, _ := syscall.UTF16PtrFromString(name)
		var typ, size uint32
		if syscall.RegQueryValueEx(key, value, nil, &typ, nil, &size) != nil ||
			typ != kind || size == 0 || size > 64<<10 {
			return nil
		}
		data := make([]byte, size)
		if syscall.RegQueryValueEx(key, value, nil, &typ, &data[0], &size) != nil || typ != kind {
			return nil
		}
		return data[:size]
	}
	readString := func(name string) string {
		data := read(name, syscall.REG_SZ)
		chars := make([]uint16, len(data)/2)
		for i := range chars {
			chars[i] = binary.LittleEndian.Uint16(data[i*2:])
		}
		return syscall.UTF16ToString(chars)
	}
	flag := read("ProxyEnable", syscall.REG_DWORD)
	return WinInet{
		Enable:   len(flag) == 4 && binary.LittleEndian.Uint32(flag) != 0,
		Server:   readString("ProxyServer"),
		Override: readString("ProxyOverride"),
	}, nil
}
