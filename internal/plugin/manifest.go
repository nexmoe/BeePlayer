// Package plugin contains the IINA-compatible plugin infrastructure.
package plugin

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
)

type Author struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

type Manifest struct {
	BeePlayerAPIVersion int                 `json:"beeplayerApiVersion,omitempty"`
	Name                string              `json:"name"`
	Identifier          string              `json:"identifier"`
	Version             string              `json:"version"`
	Author              Author              `json:"author"`
	Description         string              `json:"description,omitempty"`
	Entry               string              `json:"entry"`
	GlobalEntry         string              `json:"globalEntry,omitempty"`
	PreferencesPage     string              `json:"preferencesPage,omitempty"`
	HelpPage            string              `json:"helpPage,omitempty"`
	Permissions         []string            `json:"permissions,omitempty"`
	AllowedDomains      []string            `json:"allowedDomains,omitempty"`
	SidebarTab          map[string]string   `json:"sidebarTab,omitempty"`
	SubProviders        []map[string]string `json:"subtitleProviders,omitempty"`
	GHRepo              string              `json:"ghRepo,omitempty"`
	GHVersion           *int                `json:"ghVersion,omitempty"`
	PreferenceDefaults  map[string]any      `json:"preferenceDefaults,omitempty"`
}

var identifierPattern = regexp.MustCompile(`^[\w-]+(?:\.[\w-]+)+$`)
var githubRepoPattern = regexp.MustCompile(`^[\w-]+/[\w-]+$`)

func ParseManifest(r io.Reader) (Manifest, error) {
	var raw struct {
		Manifest
		Global string `json:"global"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return Manifest{}, err
	}
	m := raw.Manifest
	if m.GlobalEntry == "" {
		m.GlobalEntry = raw.Global
	}
	if m.Name == "" || m.Author.Name == "" || m.Entry == "" || m.Version == "" || !identifierPattern.MatchString(m.Identifier) {
		return m, fmt.Errorf("invalid IINA plugin manifest")
	}
	if m.GHRepo != "" && !githubRepoPattern.MatchString(m.GHRepo) {
		return m, fmt.Errorf("invalid ghRepo")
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
