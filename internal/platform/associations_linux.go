//go:build linux && !android

package platform

import (
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
)

const (
	beePlayerDesktopID  = "beeplayer.desktop"
	beePlayerMIMEPrefix = "application/x-beeplayer-"
)

func applyFileAssociations(req FileAssociationRequest) error {
	desktop, err := currentLinuxAssociationDesktop()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return desktop.apply(exe, req)
}

type linuxAssociationDesktop struct {
	dataHome string
	dataDirs []string
	lookPath func(string) (string, error)
	run      associationCommandRunner
}

func currentLinuxAssociationDesktop() (linuxAssociationDesktop, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return linuxAssociationDesktop{}, err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	dirs := []string{dataHome}
	for _, dir := range filepath.SplitList(dataDirs) {
		if filepath.IsAbs(dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return linuxAssociationDesktop{dataHome: dataHome, dataDirs: dirs, lookPath: exec.LookPath, run: commandOutput}, nil
}

func (d linuxAssociationDesktop) apply(exe string, req FileAssociationRequest) error {
	kinds := d.mimeTypes()
	customTypes := make(map[string]string)
	types := make(map[string]struct{}, len(req.Extensions))
	for _, ext := range req.Extensions {
		kind, known := kinds[ext]
		if !known {
			kind = beePlayerMIMEPrefix + ext
			customTypes[ext] = strings.ToUpper(ext) + " file"
		}
		types[kind] = struct{}{}
	}
	for _, entry := range req.CustomExtensions {
		if _, unknown := customTypes[entry.Extension]; unknown && entry.Description != "" {
			customTypes[entry.Extension] = entry.Description
		}
	}

	desktopPath := filepath.Join(d.dataHome, "applications", beePlayerDesktopID)
	entry, err := d.loadDesktopEntry(exe)
	if err != nil {
		return err
	}
	mimeTypes := slices.Sorted(maps.Keys(types))
	entry, err = setDesktopMIMETypes(entry, mimeTypes)
	if err != nil {
		return err
	}
	if err := d.updateMIMEPackage(customTypes); err != nil {
		return err
	}
	if err := replaceLinuxAssociationFile(desktopPath, entry); err != nil {
		return err
	}
	cacheErr := d.updateDesktopDatabase()
	if len(mimeTypes) == 0 {
		return cacheErr
	}
	xdgMime, err := d.lookPath("xdg-mime")
	if err != nil {
		return errors.Join(cacheErr, fmt.Errorf("xdg-mime is needed to set default applications: %w", ErrUnsupported))
	}
	if _, err := d.run(xdgMime, append([]string{"default", beePlayerDesktopID}, mimeTypes...)...); err != nil {
		return errors.Join(cacheErr, err)
	}
	var errs []error
	errs = append(errs, cacheErr)
	for _, kind := range mimeTypes {
		active, err := d.run(xdgMime, "query", "default", kind)
		if err != nil {
			errs = append(errs, err)
		} else if active != beePlayerDesktopID {
			errs = append(errs, fmt.Errorf("desktop default for %s is %q", kind, active))
		}
	}
	return errors.Join(errs...)
}

func (d linuxAssociationDesktop) loadDesktopEntry(exe string) ([]byte, error) {
	for _, dir := range d.dataDirs {
		data, err := os.ReadFile(filepath.Join(dir, "applications", beePlayerDesktopID))
		if !errors.Is(err, fs.ErrNotExist) {
			return data, err
		}
	}
	const entry = "[Desktop Entry]\nType=Application\nName=BeePlayer\nIcon=beeplayer\nTerminal=false\nCategories=AudioVideo;Player;\n"
	// Exec quoting is applied before the desktop entry's string escaping.
	exe = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`", "%", "%%").Replace(exe)
	exe = strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(exe)
	return []byte(entry + `Exec="` + exe + "\" %F\n"), nil
}

func setDesktopMIMETypes(entry []byte, types []string) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(string(entry), "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != "[Desktop Entry]" {
			continue
		}
		updated := append([]string(nil), lines[:i+1]...)
		if len(types) > 0 {
			updated = append(updated, "MimeType="+strings.Join(types, ";")+";")
		}
		for j := i + 1; j < len(lines); j++ {
			line := strings.TrimSpace(lines[j])
			if strings.HasPrefix(line, "[") {
				updated = append(updated, lines[j:]...)
				break
			}
			key, _, _ := strings.Cut(line, "=")
			if strings.TrimSpace(key) != "MimeType" {
				updated = append(updated, lines[j])
			}
		}
		return []byte(strings.TrimSuffix(strings.Join(updated, "\n"), "\n") + "\n"), nil
	}
	return nil, errors.New("beeplayer.desktop is missing the Desktop Entry group")
}

// mimeTypes reads extension globs without launching programs or creating files.
func (d linuxAssociationDesktop) mimeTypes() map[string]string {
	kinds := make(map[string]string)
	weights := make(map[string]int)
	for _, dir := range d.dataDirs {
		f, err := os.Open(filepath.Join(dir, "mime", "globs2"))
		if err != nil {
			continue
		}
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			fields := strings.SplitN(lines.Text(), ":", 4)
			if len(fields) < 3 || !strings.HasPrefix(fields[2], "*.") || strings.HasPrefix(fields[1], beePlayerMIMEPrefix) {
				continue
			}
			ext, err := config.NormalizeExtension(fields[2][2:])
			weight, weightErr := strconv.Atoi(fields[0])
			if err != nil || weightErr != nil || weight < 0 || !strings.Contains(fields[1], "/") || fields[1] == "application/octet-stream" {
				continue
			}
			if _, exists := kinds[ext]; !exists || weight > weights[ext] {
				kinds[ext], weights[ext] = fields[1], weight
			}
		}
		f.Close()
	}
	return kinds
}

type linuxMIMEPackage struct {
	XMLName xml.Name        `xml:"http://www.freedesktop.org/standards/shared-mime-info mime-info"`
	Types   []linuxMIMEType `xml:"mime-type"`
}

type linuxMIMEType struct {
	Type    string        `xml:"type,attr"`
	Comment string        `xml:"comment"`
	Glob    linuxMIMEGlob `xml:"glob"`
}

type linuxMIMEGlob struct {
	Pattern string `xml:"pattern,attr"`
}

func (d linuxAssociationDesktop) updateMIMEPackage(custom map[string]string) error {
	mimeDir := filepath.Join(d.dataHome, "mime")
	path := filepath.Join(mimeDir, "packages", "beeplayer.xml")
	previous, previousErr := os.ReadFile(path)
	if previousErr != nil && !errors.Is(previousErr, fs.ErrNotExist) {
		return previousErr
	}
	if len(custom) == 0 && errors.Is(previousErr, fs.ErrNotExist) {
		return nil
	}
	updater, err := d.lookPath("update-mime-database")
	if err != nil {
		return fmt.Errorf("update-mime-database is needed for unrecognized file types: %w", ErrUnsupported)
	}

	if len(custom) == 0 {
		if err := os.Remove(path); err != nil {
			return err
		}
	} else {
		var pkg linuxMIMEPackage
		for _, ext := range slices.Sorted(maps.Keys(custom)) {
			pkg.Types = append(pkg.Types, linuxMIMEType{Type: beePlayerMIMEPrefix + ext, Comment: custom[ext], Glob: linuxMIMEGlob{Pattern: "*." + ext}})
		}
		data, err := xml.MarshalIndent(pkg, "", "  ")
		if err != nil {
			return err
		}
		if err := replaceLinuxAssociationFile(path, append(data, '\n')); err != nil {
			return err
		}
	}
	if _, err = d.run(updater, mimeDir); err != nil {
		// Restore the package so a later apply can retry rebuilding the cache.
		if previousErr == nil {
			return errors.Join(err, replaceLinuxAssociationFile(path, previous))
		}
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func replaceLinuxAssociationFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".beeplayer-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, writeErr := file.Write(data); writeErr != nil {
		return errors.Join(writeErr, file.Close())
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (platformExtras) RefreshFileIcons() error {
	desktop, err := currentLinuxAssociationDesktop()
	if err != nil {
		return err
	}
	return desktop.refreshIcons()
}

func (d linuxAssociationDesktop) updateDesktopDatabase() error {
	updater, err := d.lookPath("update-desktop-database")
	if err != nil {
		return nil
	}
	dir := filepath.Join(d.dataHome, "applications")
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	_, err = d.run(updater, dir)
	return err
}

func (d linuxAssociationDesktop) refreshIcons() error {
	dbErr := d.updateDesktopDatabase()
	updater, err := d.lookPath("gtk-update-icon-cache")
	if err != nil {
		return dbErr
	}
	iconDir := filepath.Join(d.dataHome, "icons")
	themes, err := os.ReadDir(iconDir)
	if errors.Is(err, fs.ErrNotExist) {
		return dbErr
	}
	if err != nil {
		return errors.Join(dbErr, err)
	}
	errs := []error{dbErr}
	for _, theme := range themes {
		path := filepath.Join(iconDir, theme.Name())
		if _, err := os.Stat(filepath.Join(path, "index.theme")); err == nil {
			_, err := d.run(updater, "-f", path)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (platformExtras) OpenDefaultAppsSettings() error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return ErrUnsupported
	}
	return openLinuxDefaultAppsSettings(os.Getenv("XDG_CURRENT_DESKTOP"), exec.LookPath, func(name string, args ...string) error {
		cmd := exec.Command(name, args...)
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
		return nil
	})
}

func openLinuxDefaultAppsSettings(desktop string, lookPath func(string) (string, error), start func(string, ...string) error) error {
	commands := [][]string{
		{"gnome-control-center", "default-apps"},
		{"kcmshell6", "componentchooser"},
		{"kcmshell5", "componentchooser"},
		{"xfce4-mime-settings"},
		{"exo-preferred-applications"},
		{"cinnamon-settings", "preferred"},
		{"mate-default-applications-properties"},
		{"lxqt-config-file-associations"},
	}
	for _, name := range strings.Split(strings.ToLower(desktop), ":") {
		var preferred []string
		switch name {
		case "gnome", "ubuntu", "unity":
			preferred = []string{"gnome-control-center"}
		case "kde":
			preferred = []string{"kcmshell6", "kcmshell5"}
		case "xfce":
			preferred = []string{"xfce4-mime-settings", "exo-preferred-applications"}
		case "cinnamon", "x-cinnamon":
			preferred = []string{"cinnamon-settings"}
		case "mate":
			preferred = []string{"mate-default-applications-properties"}
		case "lxqt":
			preferred = []string{"lxqt-config-file-associations"}
		}
		if len(preferred) != 0 {
			slices.SortStableFunc(commands, func(a, b []string) int {
				return preferredSettingsRank(preferred, a[0]) - preferredSettingsRank(preferred, b[0])
			})
			break
		}
	}
	var errs []error
	for _, candidate := range commands {
		path, err := lookPath(candidate[0])
		if err != nil {
			continue
		}
		if err := start(path, candidate[1:]...); err == nil {
			return nil
		} else {
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, ErrUnsupported)...)
}

func preferredSettingsRank(preferred []string, command string) int {
	if idx := slices.Index(preferred, command); idx >= 0 {
		return idx
	}
	return len(preferred)
}

func (platformExtras) QueryDefaultExtensions(exts []string) map[string]bool {
	desktop, err := currentLinuxAssociationDesktop()
	if err != nil {
		return queryNormalizedExtensions(exts, func(string) bool { return false })
	}
	return desktop.query(exts)
}

func (d linuxAssociationDesktop) query(exts []string) map[string]bool {
	xdgMime, err := d.lookPath("xdg-mime")
	if err != nil {
		return queryNormalizedExtensions(exts, func(string) bool { return false })
	}
	kinds := d.mimeTypes()
	defaults := make(map[string]bool)
	return queryNormalizedExtensions(exts, func(ext string) bool {
		kind, ok := kinds[ext]
		if !ok {
			kind = beePlayerMIMEPrefix + ext
		}
		if active, queried := defaults[kind]; queried {
			return active
		}
		active, err := d.run(xdgMime, "query", "default", kind)
		defaults[kind] = err == nil && active == beePlayerDesktopID
		return defaults[kind]
	})
}
