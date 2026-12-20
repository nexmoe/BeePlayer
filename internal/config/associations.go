package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
)

type CustomFileAssociation struct {
	Extension   string `json:"extension"`
	Description string `json:"description"`
	IconStyle   string `json:"iconStyle,omitempty"`
}

type AutoPlayOptions struct {
	Video, Audio, AudioCD, VCD, SVCD, DVD, BluRay bool
}

type FileAssociationConfig struct {
	Extensions           []string
	CustomExtensions     []CustomFileAssociation
	IconStyle            string
	OpenDialogExtensions []string
	FolderContextMenu    bool
	ShowPlaylistMenu     bool
	ShowPlayMenu         bool
	AutoPlay             AutoPlayOptions
}

type AssociationEntry struct {
	Extension   string
	Category    string
	Description string
}

var associationExtensionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+-]{0,31}$`)

// NormalizeExtension accepts an extension with or without its leading dot.
func NormalizeExtension(raw string) (string, error) {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "."))
	if !associationExtensionPattern.MatchString(ext) {
		return "", fmt.Errorf("invalid file extension %q", raw)
	}
	return ext, nil
}

// DefaultAssociatedExtensions returns the built-in video, audio, and playlist extensions.
func DefaultAssociatedExtensions() []string {
	exts := slices.Concat(model.VideoExtensions, model.AudioExtensions, model.PlaylistExtensions)
	slices.Sort(exts)
	return slices.Compact(exts)
}

// AllKnownAssociationExtensions returns the catalog sorted by extension.
// Built-in types retain their category if also present in custom.
func AllKnownAssociationExtensions(custom []CustomFileAssociation) []AssociationEntry {
	catalog := make(map[string]AssociationEntry)
	for _, group := range []struct {
		category   string
		extensions []string
	}{
		{"video", model.VideoExtensions},
		{"audio", model.AudioExtensions},
		{"subtitle", model.SubtitleExtensions},
		{"playlist", model.PlaylistExtensions},
	} {
		for _, ext := range group.extensions {
			catalog[ext] = AssociationEntry{ext, group.category, strings.ToUpper(ext) + " " + group.category}
		}
	}
	for _, entry := range custom {
		ext, err := NormalizeExtension(entry.Extension)
		if err != nil {
			continue
		}
		if _, exists := catalog[ext]; !exists {
			description := entry.Description
			if description == "" {
				description = strings.ToUpper(ext) + " file"
			}
			catalog[ext] = AssociationEntry{ext, "custom", description}
		}
	}
	entries := make([]AssociationEntry, 0, len(catalog))
	for _, ext := range slices.Sorted(maps.Keys(catalog)) {
		entries = append(entries, catalog[ext])
	}
	return entries
}

// ReadFileAssociations reads all association preferences from the same store snapshot.
func ReadFileAssociations(cfg *Store) FileAssociationConfig {
	cfg.mu.Lock()
	values := cfg.values // Store replaces the map on commit.
	cfg.mu.Unlock()

	assoc := FileAssociationConfig{
		IconStyle:         associationValue[string](values, KeyAssocIconStyle),
		FolderContextMenu: associationValue[bool](values, KeyAssocFolderContextMenu),
		ShowPlaylistMenu:  associationValue[bool](values, KeyAssocShowPlaylistMenu),
		ShowPlayMenu:      associationValue[bool](values, KeyAssocShowPlayMenu),
		AutoPlay: AutoPlayOptions{
			Video:   associationValue[bool](values, KeyAssocAutoPlayVideo),
			Audio:   associationValue[bool](values, KeyAssocAutoPlayAudio),
			AudioCD: associationValue[bool](values, KeyAssocAutoPlayAudioCD),
			VCD:     associationValue[bool](values, KeyAssocAutoPlayVCD),
			SVCD:    associationValue[bool](values, KeyAssocAutoPlaySVCD),
			DVD:     associationValue[bool](values, KeyAssocAutoPlayDVD),
			BluRay:  associationValue[bool](values, KeyAssocAutoPlayBluRay),
		},
	}
	if !validAssociationIconStyle(assoc.IconStyle) {
		assoc.IconStyle = "default"
	}
	for _, raw := range associationValue[[]string](values, KeyAssocExtensions) {
		if ext, err := NormalizeExtension(raw); err == nil {
			assoc.Extensions = append(assoc.Extensions, ext)
		}
	}
	slices.Sort(assoc.Extensions)
	assoc.Extensions = slices.Compact(assoc.Extensions)
	if len(assoc.Extensions) == 0 {
		assoc.Extensions = DefaultAssociatedExtensions()
	}

	assoc.OpenDialogExtensions = []string{}
	for _, raw := range associationValue[[]string](values, KeyAssocOpenDialogExtensions) {
		if ext, err := NormalizeExtension(raw); err == nil {
			assoc.OpenDialogExtensions = append(assoc.OpenDialogExtensions, ext)
		}
	}
	slices.Sort(assoc.OpenDialogExtensions)
	assoc.OpenDialogExtensions = slices.Compact(assoc.OpenDialogExtensions)

	assoc.CustomExtensions = []CustomFileAssociation{}
	for _, entry := range associationValue[[]CustomFileAssociation](values, KeyAssocCustomExtensions) {
		ext, err := NormalizeExtension(entry.Extension)
		if err != nil {
			continue
		}
		entry.Extension = ext
		if !validAssociationIconStyle(entry.IconStyle) {
			entry.IconStyle = ""
		}
		assoc.CustomExtensions = append(assoc.CustomExtensions, entry)
	}
	assoc.CustomExtensions = sortCustomAssociations(assoc.CustomExtensions)
	return assoc
}

func associationValue[T any](values map[Key]json.RawMessage, key Key) T {
	var value T
	_ = json.Unmarshal(preferenceDefaults[key], &value)
	if raw, ok := values[key]; ok {
		next := value
		if json.Unmarshal(raw, &next) == nil {
			value = next
		}
	}
	return value
}

func validAssociationIconStyle(style string) bool {
	return style == "default" || style == "minimal" || style == "classic"
}

func normalizeAssociationExtensions(raw []string) ([]string, error) {
	exts := make([]string, 0, len(raw))
	for _, value := range raw {
		ext, err := NormalizeExtension(value)
		if err != nil {
			return nil, err
		}
		exts = append(exts, ext)
	}
	slices.Sort(exts)
	return slices.Compact(exts), nil
}

func sortCustomAssociations(entries []CustomFileAssociation) []CustomFileAssociation {
	slices.SortStableFunc(entries, func(a, b CustomFileAssociation) int {
		return strings.Compare(a.Extension, b.Extension)
	})
	return slices.CompactFunc(entries, func(a, b CustomFileAssociation) bool {
		return a.Extension == b.Extension
	})
}

// WriteFileAssociations validates and saves all association preferences in one commit.
func WriteFileAssociations(cfg *Store, assoc FileAssociationConfig) error {
	var err error
	assoc.Extensions, err = normalizeAssociationExtensions(assoc.Extensions)
	if err != nil {
		return err
	}
	if len(assoc.Extensions) == 0 {
		assoc.Extensions = nil
	}
	assoc.OpenDialogExtensions, err = normalizeAssociationExtensions(assoc.OpenDialogExtensions)
	if err != nil {
		return err
	}
	if assoc.IconStyle == "" {
		assoc.IconStyle = "default"
	}
	if !validAssociationIconStyle(assoc.IconStyle) {
		return fmt.Errorf("invalid association icon style %q", assoc.IconStyle)
	}
	custom := make([]CustomFileAssociation, 0, len(assoc.CustomExtensions))
	for _, entry := range assoc.CustomExtensions {
		entry.Extension, err = NormalizeExtension(entry.Extension)
		if err != nil {
			return err
		}
		if entry.IconStyle != "" && !validAssociationIconStyle(entry.IconStyle) {
			return fmt.Errorf("invalid association icon style %q for .%s", entry.IconStyle, entry.Extension)
		}
		custom = append(custom, entry)
	}
	assoc.CustomExtensions = sortCustomAssociations(custom)

	values := encodeDefaults(associationPreferences(assoc))
	for key, value := range values {
		if bytes.Equal(value, preferenceDefaults[key]) {
			values[key] = nil
		}
	}
	return commitAssociationPreferences(cfg, values)
}

// ResetFileAssociations clears only file association overrides in one commit.
func ResetFileAssociations(cfg *Store) error {
	values := make(map[Key]json.RawMessage)
	for key := range associationPreferences(FileAssociationConfig{}) {
		values[key] = nil
	}
	return commitAssociationPreferences(cfg, values)
}

func associationPreferences(assoc FileAssociationConfig) map[Key]any {
	return map[Key]any{
		KeyAssocExtensions:           assoc.Extensions,
		KeyAssocCustomExtensions:     assoc.CustomExtensions,
		KeyAssocIconStyle:            assoc.IconStyle,
		KeyAssocOpenDialogExtensions: assoc.OpenDialogExtensions,
		KeyAssocFolderContextMenu:    assoc.FolderContextMenu,
		KeyAssocShowPlaylistMenu:     assoc.ShowPlaylistMenu,
		KeyAssocShowPlayMenu:         assoc.ShowPlayMenu,
		KeyAssocAutoPlayVideo:        assoc.AutoPlay.Video,
		KeyAssocAutoPlayAudio:        assoc.AutoPlay.Audio,
		KeyAssocAutoPlayAudioCD:      assoc.AutoPlay.AudioCD,
		KeyAssocAutoPlayVCD:          assoc.AutoPlay.VCD,
		KeyAssocAutoPlaySVCD:         assoc.AutoPlay.SVCD,
		KeyAssocAutoPlayDVD:          assoc.AutoPlay.DVD,
		KeyAssocAutoPlayBluRay:       assoc.AutoPlay.BluRay,
	}
}

func commitAssociationPreferences(cfg *Store, values map[Key]json.RawMessage) error {
	return cfg.commit(func(old map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key) {
		next := make(map[Key]json.RawMessage, len(old)+len(values))
		maps.Copy(next, old)
		var changed []Key
		for _, key := range slices.Sorted(maps.Keys(values)) {
			value := values[key]
			if bytes.Equal(old[key], value) {
				continue
			}
			if value == nil {
				delete(next, key)
			} else {
				next[key] = value
			}
			changed = append(changed, key)
		}
		return next, changed
	})
}
