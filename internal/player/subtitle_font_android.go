//go:build android

package player

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

// libass accepts a single fonts directory. Present the system fallback faces
// alongside the APK's resources/fonts via links, avoiding an eager load of
// every script and weight installed in /system/fonts on memory-limited TVs.
var androidSubtitleFonts = sync.OnceValue(func() string {
	const system = "/system/fonts"
	resources, _ := mygo.App.Path(mygo.PathResources)
	cache, err := os.UserCacheDir()
	if err != nil {
		return system
	}
	dir := filepath.Join(cache, "beeplayer", "ass-fonts")
	if os.MkdirAll(dir, 0700) != nil {
		return system
	}
	linked := false
	link := func(root, name string) {
		target := filepath.Join(root, name)
		dest := filepath.Join(dir, name)
		if existing, err := os.Readlink(dest); err == nil && existing == target {
			linked = true
		} else if os.Symlink(target, dest) == nil {
			linked = true
		}
	}
	for _, name := range []string{"Roboto-Regular.ttf", "Roboto-Bold.ttf", "NotoSansCJK-Regular.ttc", "NotoSerifCJK-Regular.ttc", "DroidSansFallback.ttf"} {
		if info, err := os.Stat(filepath.Join(system, name)); err == nil && info.Mode().IsRegular() {
			link(system, name)
		}
	}
	if resources != "" {
		bundled := filepath.Join(resources, "fonts")
		files, _ := os.ReadDir(bundled)
		for _, f := range files {
			switch strings.ToLower(filepath.Ext(f.Name())) {
			case ".ttc", ".ttf", ".otf":
				link(bundled, f.Name())
			}
		}
		if !linked && len(files) > 0 {
			return bundled
		}
	}
	if linked {
		return dir
	}
	return system
})

func defaultSubtitleFontProvider(options map[string]string) string {
	for _, name := range []string{"sub-fonts-dir", "osd-fonts-dir"} {
		if _, explicit := options[name]; !explicit {
			options[name] = androidSubtitleFonts()
		}
	}
	return "auto"
}
