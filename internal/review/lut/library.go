package lut

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Roots can point to a fixture tree for any OS. Only SystemRoots reads
// environment variables. System is the filesystem root or Windows drive root.
type Roots struct {
	OS, System, Home                   string
	ProgramData, ProgramFiles, AppData string
}

func SystemRoots() Roots {
	home, _ := os.UserHomeDir()
	root := filepath.VolumeName(home) + string(filepath.Separator)
	return Roots{runtime.GOOS, root, home, os.Getenv("ProgramData"), os.Getenv("ProgramFiles"), os.Getenv("APPDATA")}
}

// Discover only indexes existing directories and never installs or modifies LUTs.
func Discover(roots Roots) []string {
	var dirs []string
	add := func(base string, paths ...string) {
		if base == "" {
			return
		}
		for _, p := range paths {
			dir := filepath.Join(base, p)
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				dirs = append(dirs, dir)
			}
		}
	}
	adobe := func(base string) {
		add(base, "Adobe/Common/LUTs/Technical", "Adobe/Common/LUTs/Creative", "Adobe/Common/LUTs/Input")
	}
	under := func(base, path string) string {
		if base == "" {
			return ""
		}
		return filepath.Join(base, path)
	}
	// Look inside installed versions without walking entire application trees.
	premiere := func(base string) {
		if base == "" {
			return
		}
		apps, _ := os.ReadDir(base)
		for _, app := range apps {
			name := app.Name()
			if !app.IsDir() || !strings.HasPrefix(name, "Adobe Premiere") {
				continue
			}
			dir := filepath.Join(base, name)
			if roots.OS == "darwin" {
				if !strings.HasSuffix(name, ".app") {
					dir = filepath.Join(dir, name+".app")
				}
				dir = filepath.Join(dir, "Contents")
			}
			add(dir, "Lumetri/LUTs/Technical", "Lumetri/LUTs/Creative", "Lumetri/LUTs/Input")
		}
	}
	switch roots.OS {
	case "darwin":
		premiere(under(roots.System, "Applications"))
		for _, base := range []string{roots.System, roots.Home} {
			support := under(base, "Library/Application Support")
			add(support, "Blackmagic Design/DaVinci Resolve/LUT", "Blackmagic Design/DaVinci Resolve/Support/LUT", "ProApps/Camera LUTs", "ProApps/Custom LUTs")
			adobe(support)
		}
	case "windows":
		data := cmp.Or(roots.ProgramData, under(roots.System, "ProgramData"))
		programs := cmp.Or(roots.ProgramFiles, under(roots.System, "Program Files"))
		roaming := cmp.Or(roots.AppData, under(roots.Home, "AppData/Roaming"))
		premiere(under(programs, "Adobe"))
		for _, base := range []string{data, roaming} {
			add(base, "Blackmagic Design/DaVinci Resolve/Support/LUT", "Blackmagic Design/DaVinci Resolve/LUT")
		}
		adobe(programs)
		adobe(roaming)
	case "linux":
		add(roots.System, "opt/resolve/LUT", "opt/resolve/Support/LUT", "home/resolve/LUT")
		add(roots.Home, ".local/share/DaVinciResolve/LUT", ".local/share/DaVinciResolve/Support/LUT", ".local/share/Blackmagic Design/DaVinci Resolve/LUT")
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// Library is user-owned, serializable state. Discovered paths are transient.
type Library struct {
	Directories []string `json:"directories"`
	Favorites   []string `json:"favorites"`
	Recent      []string `json:"recent"`
}

func (l *Library) AddDirectory(dir string) error {
	if dir == "" {
		return fs.ErrInvalid
	}
	dir = filepath.Clean(dir)
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%q is not a directory", dir)
	}
	if !slices.Contains(l.Directories, dir) {
		l.Directories = append(l.Directories, dir)
	}
	return nil
}

func without(paths []string, path string) []string {
	return slices.DeleteFunc(paths, func(s string) bool { return s == path })
}

func (l *Library) RemoveDirectory(dir string) {
	l.Directories = without(l.Directories, filepath.Clean(dir))
}

func (l *Library) SetFavorite(path string, on bool) {
	if path == "" {
		return
	}
	path = filepath.Clean(path)
	l.Favorites = without(l.Favorites, path)
	if on {
		l.Favorites = append(l.Favorites, path)
	}
}

func (l *Library) RecordRecent(path string, limit int) {
	if limit <= 0 {
		l.Recent = nil
		return
	}
	if path == "" {
		return
	}
	path = filepath.Clean(path)
	l.Recent = append([]string{path}, without(l.Recent, path)...)
	l.Recent = l.Recent[:min(limit, len(l.Recent))]
}

type Entry struct {
	Path, Name string
	Favorite   bool
}

// Scan indexes by filename without decoding large tables. ParseFile validates
// the selection on load. Accessible entries survive errors in other folders.
func (l Library) Scan(discovered []string, query string) ([]Entry, error) {
	var entries []Entry
	var issues []error
	seen := map[string]bool{}
	query = strings.ToLower(strings.TrimSpace(query))
	for _, root := range append(slices.Clone(l.Directories), discovered...) {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				issues = append(issues, err)
				return nil
			}
			if seen[path] {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			seen[path] = true
			if !d.Type().IsRegular() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			if (ext == ".cube" || ext == ".3dl") && strings.Contains(strings.ToLower(d.Name()), query) {
				entries = append(entries, Entry{path, d.Name(), slices.Contains(l.Favorites, path)})
			}
			return nil
		})
		if err != nil {
			issues = append(issues, err)
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		if a.Favorite != b.Favorite {
			if a.Favorite {
				return -1
			}
			return 1
		}
		if order := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); order != 0 {
			return order
		}
		return strings.Compare(a.Path, b.Path)
	})
	return entries, errors.Join(issues...)
}
