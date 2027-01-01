package keybind

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

const (
	BeePlayerDefault = "BeePlayer Default"
	MPVDefault       = "mpv Default"
	VLCDefault       = "VLC Default"
	MovistDefault    = "Movist Default"
)

//go:embed presets/*.conf
var presetFiles embed.FS

var presets = map[string]string{
	BeePlayerDefault: "beeplayer-default-input.conf",
	MPVDefault:       "input.conf",
	VLCDefault:       "vlc-default-input.conf",
	MovistDefault:    "movist-default-input.conf",
}

func PresetNames() []string { return []string{BeePlayerDefault, MPVDefault, VLCDefault, MovistDefault} }

func BuiltinPreset(name string) ([]KeyMapping, bool) {
	file, ok := presets[CanonicalProfileName(name)]
	if !ok {
		return nil, false
	}
	data, err := presetFiles.ReadFile("presets/" + file)
	if err != nil {
		panic(err)
	}
	return ParseInputConf(string(data)), true
}

// Manager keeps custom profiles as named .conf files under its directory.
type Manager struct{ dir string }

func NewManager(dir string) *Manager { return &Manager{dir: dir} }

func (m *Manager) Names() ([]string, error) {
	names := PresetNames()
	files, err := os.ReadDir(m.dir)
	if os.IsNotExist(err) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range files {
		name, ok := strings.CutSuffix(entry.Name(), ".conf")
		if ok && entry.Type().IsRegular() && validName(name) && !isBuiltin(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names[len(presets):])
	return names, nil
}

func (m *Manager) Load(name string) ([]KeyMapping, error) {
	if profile, ok := BuiltinPreset(name); ok {
		return profile, nil
	}
	path, err := m.customPath(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseInputConf(string(data)), nil
}

// LoadForPlatform applies the platform's primary modifier to built-in profiles.
// Imported and edited profiles keep the exact keys chosen by the user.
func (m *Manager) LoadForPlatform(name, goos string) ([]KeyMapping, error) {
	profile, err := m.Load(name)
	if err != nil || !isBuiltin(name) || goos == "darwin" {
		return profile, err
	}
	for i := range profile {
		m := &profile[i]
		if strings.Contains(m.NormalizedKey, "Meta+") {
			m.RawKey = MapKeyPlatform(m.RawKey, "darwin", goos)
			m.NormalizedKey = m.RawKey
		}
	}
	return profile, nil
}

func (m *Manager) Save(name string, mappings []KeyMapping) error {
	path, err := m.customPath(name)
	if err != nil {
		return err
	}
	return writeProfile(path, FormatInputConf(mappings), true)
}

func (m *Manager) Delete(name string) error {
	path, err := m.customPath(name)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func IsBuiltin(name string) bool { return isBuiltin(name) }

func (m *Manager) Duplicate(source, name string) error {
	path, err := m.customPath(name)
	if err != nil {
		return err
	}
	profile, err := m.profileText(source)
	if err != nil {
		return err
	}
	return writeProfile(path, profile, false)
}

func (m *Manager) Import(name, path string) error {
	dest, err := m.customPath(name)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return writeProfile(dest, string(data), false)
}

func (m *Manager) Export(name, path string) error {
	profile, err := m.profileText(name)
	if err != nil {
		return err
	}
	return writeProfile(path, profile, true)
}

func (m *Manager) profileText(name string) (string, error) {
	if file, ok := presets[CanonicalProfileName(name)]; ok {
		data, err := presetFiles.ReadFile("presets/" + file)
		return string(data), err
	}
	path, err := m.customPath(name)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

func (m *Manager) customPath(name string) (string, error) {
	if !validName(name) {
		return "", fmt.Errorf("invalid keybinding profile name %q", name)
	}
	if isBuiltin(name) {
		return "", fmt.Errorf("built-in profile %q is read-only", name)
	}
	return filepath.Join(m.dir, name+".conf"), nil
}

// CanonicalProfileName maps the previous built-in name to the current preset.
func CanonicalProfileName(name string) string {
	if strings.EqualFold(name, compat.LegacyDefaultProfile) {
		return BeePlayerDefault
	}
	return name
}

func isBuiltin(name string) bool {
	name = CanonicalProfileName(name)
	return slices.ContainsFunc(PresetNames(), func(preset string) bool { return strings.EqualFold(name, preset) })
}

func validName(name string) bool {
	if name == "" || name != strings.TrimSpace(name) || strings.HasSuffix(name, ".") ||
		strings.ContainsAny(name, "<>:\"/\\|?*\x00\r\n\t") {
		return false
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return false
	}
	return len(base) != 4 || (base[:3] != "COM" && base[:3] != "LPT") || base[3] < '0' || base[3] > '9'
}

func writeProfile(path, text string, overwrite bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".keybindings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.WriteString(text); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if overwrite {
		return os.Rename(temp.Name(), path)
	}
	if err := os.Link(temp.Name(), path); err != nil {
		return fmt.Errorf("create profile %s: %w", path, err)
	}
	return nil
}

type Conflict struct {
	Key     string
	Section string
	// Indices are zero-based positions in the input profile.
	Indices []int
}

// FindConflicts reports repeated keys within the same mpv input section.
func FindConflicts(mappings []KeyMapping) []Conflict {
	type binding struct{ key, section string }
	var groups []Conflict
	groupIndex := make(map[binding]int)
	for index, m := range mappings {
		key := m.RawKey
		if key == "" {
			key = m.NormalizedKey
		}
		key = NormalizeKey(key)
		if key == "" || key == "default-bindings" {
			continue
		}
		section := m.Section
		if section == "default" {
			section = ""
		}
		pair := binding{key, section}
		group, ok := groupIndex[pair]
		if !ok {
			group = len(groups)
			groupIndex[pair] = group
			groups = append(groups, Conflict{Key: key, Section: section})
		}
		groups[group].Indices = append(groups[group].Indices, index)
	}
	return slices.DeleteFunc(groups, func(c Conflict) bool { return len(c.Indices) < 2 })
}
