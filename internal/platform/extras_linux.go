//go:build linux && !android

package platform

import (
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func (platformExtras) IsDarkSystemTheme() bool {
	if output, err := commandOutput("gdbus", "call", "--session", "--dest", "org.freedesktop.portal.Desktop",
		"--object-path", "/org/freedesktop/portal/desktop", "--method", "org.freedesktop.portal.Settings.Read",
		"org.freedesktop.appearance", "color-scheme"); err == nil {
		if strings.Contains(output, "uint32 1") {
			return true
		}
		if strings.Contains(output, "uint32 2") {
			return false
		}
	}
	scheme, _ := commandOutput("gsettings", "get", "org.gnome.desktop.interface", "color-scheme")
	if strings.Trim(scheme, "'") == "prefer-dark" {
		return true
	}
	if strings.Trim(scheme, "'") == "prefer-light" {
		return false
	}
	theme, _ := commandOutput("gsettings", "get", "org.gnome.desktop.interface", "gtk-theme")
	return strings.Contains(strings.ToLower(theme), "dark")
}

func setDefaultPlayer(exts []string) error {
	// The desktop ID must match the installed package's desktop entry.
	const desktopID = "beeplayer.desktop"
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dataHome = filepath.Join(home, ".local", "share")
		}
	}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	dirs := append([]string{dataHome}, filepath.SplitList(dataDirs)...)
	registered := false
	for _, dir := range dirs {
		if dir != "" {
			if stat, err := os.Stat(filepath.Join(dir, "applications", desktopID)); err == nil && stat.Mode().IsRegular() {
				registered = true
				break
			}
		}
	}
	if !registered {
		return fmt.Errorf("%s is not installed: %w", desktopID, ErrUnsupported)
	}
	var types []string
	for _, ext := range exts {
		kind, _, _ := strings.Cut(mime.TypeByExtension("."+ext), ";")
		if kind == "" {
			return fmt.Errorf("no desktop MIME type for .%s", ext)
		}
		if !slices.Contains(types, kind) {
			types = append(types, kind)
		}
	}
	var errs []error
	for _, kind := range types {
		if _, err := commandOutput("xdg-mime", "default", desktopID, kind); err != nil {
			errs = append(errs, err)
			continue
		}
		actual, err := commandOutput("xdg-mime", "query", "default", kind)
		if err != nil {
			errs = append(errs, err)
		} else if actual != desktopID {
			errs = append(errs, fmt.Errorf("desktop default for %s is %q", kind, actual))
		}
	}
	return errors.Join(errs...)
}

func readSystemDetails() SystemDetails {
	var info SystemDetails
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return strings.TrimSpace(string(data))
	}
	for line := range strings.Lines(read("/etc/os-release")) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && key == "PRETTY_NAME" {
			info.OSVersion = strings.Trim(value, `"'`)
			break
		}
	}
	if info.OSVersion == "" {
		info.OSVersion, _ = commandOutput("uname", "-r")
	}
	for line := range strings.Lines(read("/proc/cpuinfo")) {
		key, value, ok := strings.Cut(line, ":")
		if ok && (strings.TrimSpace(key) == "model name" || strings.TrimSpace(key) == "Hardware") {
			info.CPU = strings.TrimSpace(value)
			break
		}
	}
	var system unix.Sysinfo_t
	if unix.Sysinfo(&system) == nil {
		info.RAMBytes = uint64(system.Totalram) * max(1, uint64(system.Unit))
	}
	var gpu []string
	if out, err := commandOutput("lspci", "-nn"); err == nil {
		for line := range strings.Lines(out) {
			if strings.Contains(line, "[0300]") || strings.Contains(line, "[0302]") || strings.Contains(line, "[0380]") {
				_, name, ok := strings.Cut(strings.TrimSpace(line), "]: ")
				if ok {
					gpu = append(gpu, strings.TrimSpace(name))
				}
			}
		}
	}
	if len(gpu) == 0 {
		devices, _ := filepath.Glob("/sys/class/drm/card*/device")
		for _, device := range devices {
			vendor, id := read(filepath.Join(device, "vendor")), read(filepath.Join(device, "device"))
			if _, err := strconv.ParseUint(vendor, 0, 32); err == nil && id != "" {
				gpu = append(gpu, vendor+":"+id)
			}
		}
	}
	info.GPU = strings.Join(gpu, ", ")
	return info
}
