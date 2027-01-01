//go:build darwin && !ios

package mpv

import (
	"debug/macho"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ebitengine/purego"
)

// preloadDependencies supplies a run path for libraries distributed outside
// the main executable's bundle. dyld recognizes an already-loaded install name.
func preloadDependencies(path string) error {
	seen := map[string]bool{}
	var load func(string) error
	load = func(p string) error {
		if seen[p] {
			return nil
		}
		seen[p] = true
		var f *macho.File
		fat, err := macho.OpenFat(p)
		if err == nil {
			defer fat.Close()
			var cpu macho.Cpu
			if runtime.GOARCH == "arm64" {
				cpu = macho.CpuArm64
			} else {
				cpu = macho.CpuAmd64
			}
			for _, a := range fat.Arches {
				if a.Cpu == cpu {
					f = a.File
					break
				}
			}
		} else {
			f, err = macho.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
		}
		if f == nil {
			return fmt.Errorf("missing architecture in %s", p)
		}
		deps, err := f.ImportedLibraries()
		if err != nil {
			return err
		}
		for _, dep := range deps {
			if strings.HasPrefix(dep, "@rpath/") {
				child := filepath.Join(filepath.Dir(p), strings.TrimPrefix(dep, "@rpath/"))
				if err := load(child); err != nil {
					return err
				}
			}
		}
		_, err = purego.Dlopen(p, purego.RTLD_NOW|purego.RTLD_LOCAL)
		return err
	}
	// Load dependencies only: the caller loads the requested library itself.
	return load(path)
}
