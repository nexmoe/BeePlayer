// Package plugin contains the BeePlayer plugin infrastructure.
package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin/skin"
)

type Author struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

type Manifest struct {
	dormant             bool                   // every inferred activation entry was filtered on this host
	HostCapabilities    CapabilityRequirements `json:"hostCapabilities,omitzero"`
	Features            map[string]Feature     `json:"features,omitzero"`
	OptionalPermissions []string               `json:"optionalPermissions,omitempty"`
	MinBeePlayerVersion string                 `json:"minBeePlayerVersion,omitempty"`
	I18n                I18n                   `json:"i18n,omitempty,omitzero"`
	Dependencies        map[string]string      `json:"dependencies,omitempty"`
	RequiredExtensions  []RequiredExtension    `json:"requiredExtensions,omitempty"`
	ActivationEvents    []string               `json:"activationEvents,omitempty"`
	Contributes         Contributes            `json:"contributes,omitzero"`
	SettingsSchema      *SettingsSchema        `json:"settingsSchema,omitempty"`
	BeePlayerAPIVersion int                    `json:"beeplayerApiVersion,omitempty"`
	Name                string                 `json:"name"`
	Identifier          string                 `json:"identifier"`
	Category            string                 `json:"category,omitempty"`
	Version             string                 `json:"version"`
	Author              Author                 `json:"author"`
	Description         string                 `json:"description,omitempty"`
	Screenshots         []string               `json:"screenshots,omitempty"`
	Changelog           string                 `json:"changelog,omitempty"`
	Icon                string                 `json:"icon,omitempty"`
	Entry               string                 `json:"entry"`
	GlobalEntry         string                 `json:"globalEntry,omitempty"`
	PreferencesPage     string                 `json:"preferencesPage,omitempty"`
	HelpPage            string                 `json:"helpPage,omitempty"`
	Permissions         []string               `json:"permissions,omitempty"`
	AllowedDomains      []string               `json:"allowedDomains,omitempty"`
	SidebarTab          map[string]string      `json:"sidebarTab,omitempty"`
	SubProviders        []map[string]string    `json:"subtitleProviders,omitempty"`
	GHRepo              string                 `json:"ghRepo,omitempty"`
	GHVersion           *int                   `json:"ghVersion,omitempty"`
	PreferenceDefaults  map[string]any         `json:"preferenceDefaults,omitempty"`
}

var identifierPattern = regexp.MustCompile(`^[\w-]+(?:\.[\w-]+)+$`)
var githubRepoPattern = regexp.MustCompile(`^[\w-]+/[\w-]+$`)

var errUnsupportedAPI = errors.New("BeePlayer plugins must declare beeplayerApiVersion 1 or 2")

func ParseManifest(r io.Reader) (Manifest, error) {
	var m Manifest
	// V1 plugins could use v2 field names for their own metadata.
	var data json.RawMessage
	dec := json.NewDecoder(r)
	if err := dec.Decode(&data); err != nil {
		return Manifest{}, fmt.Errorf("%s: Info.json: %w", ERR_MANIFEST_INVALID, err)
	}
	if dec.Decode(new(json.RawMessage)) != io.EOF {
		return Manifest{}, fmt.Errorf("%s: trailing data in Info.json", ERR_MANIFEST_INVALID)
	}
	var header struct {
		API int `json:"beeplayerApiVersion"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, err)
	}
	if header.API > BeePlayerAPIVersionV2 {
		return Manifest{}, fmt.Errorf("%s: %w (got %d)", ERR_API_UNSUPPORTED, errUnsupportedAPI, header.API)
	}
	if header.API != BeePlayerAPIVersion && header.API != BeePlayerAPIVersionV2 {
		return Manifest{}, fmt.Errorf("%s: %w (got %d)", ERR_MANIFEST_INVALID, errUnsupportedAPI, header.API)
	}
	if header.API == BeePlayerAPIVersionV2 {
		if err := json.Unmarshal(data, &m); err != nil {
			return Manifest{}, fmt.Errorf("%s: Info.json: %w", ERR_MANIFEST_INVALID, err)
		}
	} else {
		// Shadow only the v2 keys, letting encoding/json decode legacy
		// fields in exactly the same order as the original manifest.
		legacy := struct {
			*Manifest
			Screenshots         json.RawMessage `json:"screenshots"`
			Changelog           json.RawMessage `json:"changelog"`
			HostCapabilities    json.RawMessage `json:"hostCapabilities"`
			Features            json.RawMessage `json:"features"`
			OptionalPermissions json.RawMessage `json:"optionalPermissions"`
			MinBeePlayerVersion json.RawMessage `json:"minBeePlayerVersion"`
			I18n                json.RawMessage `json:"i18n"`
			Dependencies        json.RawMessage `json:"dependencies"`
			RequiredExtensions  json.RawMessage `json:"requiredExtensions"`
			ActivationEvents    json.RawMessage `json:"activationEvents"`
			Contributes         json.RawMessage `json:"contributes"`
			SettingsSchema      json.RawMessage `json:"settingsSchema"`
		}{Manifest: &m}
		if err := json.Unmarshal(data, &legacy); err != nil {
			return Manifest{}, fmt.Errorf("%s: Info.json: %w", ERR_MANIFEST_INVALID, err)
		}
		// Older packages may have unrelated private fields with these names.
		var shots []string
		if json.Unmarshal(legacy.Screenshots, &shots) == nil && validateScreenshotPaths(shots) == nil {
			m.Screenshots = shots
		}
		_ = json.Unmarshal(legacy.Changelog, &m.Changelog)
		var localization I18n
		if len(legacy.I18n) != 0 && json.Unmarshal(legacy.I18n, &localization) == nil {
			m.I18n = localization
		}
	}
	if m.I18n.DefaultLocale != "" && !localeTag.MatchString(m.I18n.DefaultLocale) {
		return m, fmt.Errorf("%s: invalid i18n.defaultLocale", ERR_MANIFEST_INVALID)
	}
	if m.I18n.Dir != "" && (!fs.ValidPath(m.I18n.Dir) || strings.ContainsAny(m.I18n.Dir, ":\\")) {
		return m, fmt.Errorf("%s: invalid i18n.dir", ERR_MANIFEST_INVALID)
	}
	if m.Name == "" || m.Author.Name == "" || m.Entry == "" || m.Version == "" || !identifierPattern.MatchString(m.Identifier) {
		return m, fmt.Errorf("%s: invalid BeePlayer plugin manifest (name, author.name, entry, version or identifier)", ERR_MANIFEST_INVALID)
	}
	if m.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && m.Icon != "" && !validPluginIconPath(m.Icon) {
		return m, fmt.Errorf("%s: icon must be a PNG or JPEG path inside the plugin", ERR_MANIFEST_INVALID)
	}
	if m.GHRepo != "" && !githubRepoPattern.MatchString(m.GHRepo) {
		return m, fmt.Errorf("%s: invalid ghRepo", ERR_MANIFEST_INVALID)
	}
	if m.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
		if err := validateScreenshotPaths(m.Screenshots); err != nil {
			return m, fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, err)
		}
		if err := m.validateV2(); err != nil {
			return m, fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, err)
		}
	}
	return m, nil
}

// backendOnly uses the regular entry point globally for an extension whose
// manifest has no dedicated global script. Mixed plugins can supply both.
func (m Manifest) backendOnly() bool {
	return m.GlobalEntry == "" && m.BeePlayerAPIVersion == BeePlayerAPIVersion &&
		(m.HasPermission(PermissionBeePlayerScraper) || m.HasPermission(PermissionBeePlayerSource) ||
			m.HasPermission(PermissionBeePlayerDanmaku) || m.HasPermission(PermissionBeePlayerLibrary))
}

type I18n struct {
	DefaultLocale string `json:"defaultLocale"`
	Dir           string `json:"dir"`
}

type RequiredExtension struct {
	ID       string `json:"id"`
	Optional bool   `json:"optional,omitempty"`
	Version  string `json:"version,omitempty"`
}

type SurfaceSpec struct {
	Mode  string `json:"mode"`
	Entry string `json:"entry,omitempty"`
	ID    string `json:"id,omitempty"`
}

type Placement struct {
	Position string `json:"position,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Anchor   string `json:"anchor,omitempty"`
	Group    string `json:"group,omitempty"`
}

// Contribution is the union of the static catalog entries. No JS objects
// are needed to construct a navigation item, slot or command.
type Contribution struct {
	RequiresCapability string            `json:"requiresCapability,omitempty"`
	ID                 string            `json:"id,omitempty"`
	Group              string            `json:"group,omitempty"`
	Title              string            `json:"title,omitempty"`
	Icon               string            `json:"icon,omitempty"`
	Route              string            `json:"route,omitempty"`
	Surface            SurfaceSpec       `json:"surface,omitzero"`
	TopLevel           bool              `json:"topLevel,omitempty"`
	Slot               string            `json:"slot,omitempty"`
	SlotID             string            `json:"slotId,omitempty"`
	Anchor             string            `json:"anchor,omitempty"`
	OverflowPriority   int               `json:"overflowPriority,omitempty"`
	DefaultShortcut    string            `json:"defaultShortcut,omitempty"`
	When               string            `json:"when,omitempty"`
	Command            string            `json:"command,omitempty"`
	Label              string            `json:"label,omitempty"`
	Base               string            `json:"base,omitempty"`
	Tokens             map[string]string `json:"tokens,omitempty"`
	Layout             skin.Layout       `json:"layout,omitzero"`
	File               string            `json:"file,omitempty"`
	Name               string            `json:"name,omitempty"`
	Path               string            `json:"path,omitempty"`
	ShowInSidebar      bool              `json:"showInSidebar,omitempty"`
	Kind               string            `json:"kind,omitempty"`
	TargetAnchor       string            `json:"targetAnchor,omitempty"`
	Placement          Placement         `json:"placement,omitzero"`
}

type Contributes struct {
	WelcomeNav          []Contribution `json:"welcomeNav,omitempty"`
	WelcomeHomeSections []Contribution `json:"welcomeHomeSections,omitempty"`
	MainSidebarTabs     []Contribution `json:"mainSidebarTabs,omitempty"`
	OSCControls         []Contribution `json:"oscControls,omitempty"`
	Commands            []Contribution `json:"commands,omitempty"`
	Themes              []Contribution `json:"themes,omitempty"`
	AgentSkills         []Contribution `json:"agentSkills,omitempty"`
	SettingsPages       []Contribution `json:"settingsPages,omitempty"`
	SlotMutations       []Contribution `json:"slotMutations,omitempty"`
}

type SettingsSchema struct {
	Page     SettingsPage      `json:"page"`
	Sections []SettingsSection `json:"sections"`
}

type SettingsPage struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
	Group string `json:"group,omitempty"`
}

type SettingsSection struct {
	ID    string         `json:"id"`
	Title string         `json:"title"`
	Items []SettingsItem `json:"items"`
}

type CollectionListPreset struct {
	ID           string `json:"id,omitempty"`
	Collection   string `json:"collection"`
	Label        string `json:"label"`
	Presentation string `json:"presentation,omitempty"`
	Default      bool   `json:"default,omitempty"`
}

type CollectionListConfig struct {
	PresetsKey      string                 `json:"presetsKey,omitempty"`
	Presets         []CollectionListPreset `json:"presets,omitempty"`
	Presentations   []string               `json:"presentations,omitempty"`
	MaxItems        int                    `json:"maxItems,omitempty"`
	IDPattern       string                 `json:"idPattern,omitempty"`
	LinkPattern     string                 `json:"linkPattern,omitempty"`
	AllowCustom     bool                   `json:"allowCustom,omitempty"`
	AddLabel        string                 `json:"addLabel,omitempty"`
	CustomLabel     string                 `json:"customLabel,omitempty"`
	LinkPlaceholder string                 `json:"linkPlaceholder,omitempty"`
	NamePlaceholder string                 `json:"namePlaceholder,omitempty"`
	LinkError       string                 `json:"linkError,omitempty"`
}

type SettingsItem struct {
	Key            string                `json:"key"`
	Type           string                `json:"type"`
	Title          string                `json:"title"`
	Description    string                `json:"description,omitempty"`
	LinkURL        string                `json:"linkUrl,omitempty"`
	LinkLabel      string                `json:"linkLabel,omitempty"`
	Keywords       []string              `json:"keywords,omitempty"`
	Min            float64               `json:"min"`
	Max            float64               `json:"max"`
	Step           float64               `json:"step,omitempty"`
	Default        any                   `json:"default,omitempty"`
	Options        []any                 `json:"options,omitempty"`
	Placeholder    string                `json:"placeholder,omitempty"`
	Action         string                `json:"action,omitempty"`
	CollectionList *CollectionListConfig `json:"collectionList,omitempty"`
	Syncable       bool                  `json:"syncable,omitempty"`
	Sensitive      bool                  `json:"sensitive,omitempty"`
}

func (s *SettingsItem) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if _, forbidden := raw["icon"]; forbidden {
		return errors.New("settingsSchema item icon is not allowed")
	}
	type settingsItemAlias SettingsItem
	var decoded settingsItemAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = SettingsItem(decoded)
	return nil
}

func (m Manifest) validateV2() error {
	if !versionPattern.MatchString(m.Version) {
		return fmt.Errorf("invalid version %q", m.Version)
	}
	if m.MinBeePlayerVersion != "" && !versionPattern.MatchString(m.MinBeePlayerVersion) {
		return fmt.Errorf("invalid minBeePlayerVersion %q", m.MinBeePlayerVersion)
	}
	if err := m.validateCapabilities(); err != nil {
		return err
	}
	for n, p := range m.Permissions {
		if _, ok := LookupPermission(p); !ok {
			return fmt.Errorf("permissions[%d]: unknown permission %q", n, p)
		}
	}
	for name, v := range m.Dependencies {
		if !identifierPattern.MatchString(name) || !validRange(v) {
			return fmt.Errorf("dependencies.%s: invalid identifier or range %q", name, v)
		}
	}
	for n, e := range m.RequiredExtensions {
		if !extensionID.MatchString(e.ID) {
			return fmt.Errorf("requiredExtensions[%d].id is invalid", n)
		}
	}
	for n, event := range m.ActivationEvents {
		if !strings.HasPrefix(event, "on") || len(event) <= 2 || strings.HasSuffix(event, ":") {
			return fmt.Errorf("activationEvents[%d] is invalid", n)
		}
	}
	for _, file := range []string{m.Entry, m.GlobalEntry, m.I18n.Dir} {
		if file != "" {
			if _, err := modulePath("", file); err != nil {
				return err
			}
		}
	}
	c := m.Contributes
	for _, group := range [][]Contribution{c.WelcomeNav, c.WelcomeHomeSections, c.MainSidebarTabs, c.OSCControls, c.Commands, c.Themes, c.AgentSkills, c.SettingsPages, c.SlotMutations} {
		for _, v := range group {
			if v.ID == "" && v.Name == "" {
				return fmt.Errorf("contributes: id or name required")
			}
			for _, s := range []string{v.Surface.Entry, v.File, v.Path} {
				if s != "" && (!fs.ValidPath(s) || strings.ContainsAny(s, ":\\")) {
					return fmt.Errorf("contributes.%s: unsafe path %q", v.ID, s)
				}
			}
			if v.Surface.Mode == "webview" && !validDetailFile(v.Surface.Entry) {
				return fmt.Errorf("contributes.%s.surface.entry must be HTML", v.ID)
			}
		}
	}
	if m.SettingsSchema != nil {
		seen := map[string]bool{}
		for s, section := range m.SettingsSchema.Sections {
			for n, item := range section.Items {
				field := fmt.Sprintf("settingsSchema.sections[%d].items[%d]", s, n)
				if (item.Key == "" && item.Type != "button" && item.Type != "note") || (item.Key != "" && seen[item.Key]) {
					return fmt.Errorf("%s.key missing or duplicate", field)
				}
				seen[item.Key] = true
				switch item.Type {
				case "toggle", "select", "input", "textarea", "secret", "path", "button", "color":
				case "note":
					if item.Key != "" || item.Default != nil || strings.TrimSpace(item.Title) == "" {
						return fmt.Errorf("%s: notes require a title and cannot have a preference key or default", field)
					}
				case "collection-list":
					if cfg := item.CollectionList; cfg != nil {
						if cfg.MaxItems < 0 || cfg.MaxItems > 200 {
							return fmt.Errorf("%s.collectionList.maxItems out of range", field)
						}
						if cfg.IDPattern != "" {
							if _, err := regexp.Compile(cfg.IDPattern); err != nil {
								return fmt.Errorf("%s.collectionList.idPattern invalid: %w", field, err)
							}
						}
						if cfg.LinkPattern != "" {
							re, err := regexp.Compile(cfg.LinkPattern)
							if err != nil {
								return fmt.Errorf("%s.collectionList.linkPattern invalid: %w", field, err)
							}
							if re.NumSubexp() < 1 {
								return fmt.Errorf("%s.collectionList.linkPattern must include a capture group", field)
							}
						}
					}
				case "number", "slider":
					if item.Step < 0 || item.Max != 0 && item.Max < item.Min {
						return fmt.Errorf("%s invalid range", field)
					}
				default:
					return fmt.Errorf("%s.type: unsupported %q", field, item.Type)
				}
			}
		}
	}
	return nil
}
