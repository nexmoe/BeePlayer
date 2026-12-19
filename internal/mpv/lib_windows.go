//go:build windows

package mpv

import (
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
)

// LoadLibrary searches the supplied directories, then the system DLL search path.
func LoadLibrary(searchDirs ...string) (*Library, error) {
	var paths []string
	for _, d := range searchDirs {
		if strings.EqualFold(filepath.Ext(d), ".dll") {
			paths = append(paths, d)
		} else {
			paths = append(paths, filepath.Join(d, "mpv-2.dll"), filepath.Join(d, "libmpv-2.dll"))
		}
	}
	paths = append(paths, "mpv-2.dll", "libmpv-2.dll")
	var errs []string
	for _, path := range paths {
		dll := syscall.NewLazyDLL(path)
		if err := dll.Load(); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		l, err := bindLibrary(func(n string) (uintptr, error) {
			p := dll.NewProc(n)
			if e := p.Find(); e != nil {
				return 0, e
			}
			return p.Addr(), nil
		})
		if err == nil {
			return l, nil
		}
		_ = syscall.FreeLibrary(syscall.Handle(dll.Handle()))
		errs = append(errs, err.Error())
	}
	return nil, fmt.Errorf("load libmpv: %s", strings.Join(errs, "; "))
}
