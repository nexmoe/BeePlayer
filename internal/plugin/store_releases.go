package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"strings"
)

// The manifest in the index is only a preview. Installation checks it again
// against the signed-off bytes, even when a digest is present.
type StoreRelease struct {
	Version          string    `json:"version"`
	URL              string    `json:"url"`
	Channel          string    `json:"channel,omitempty"`
	SHA256           string    `json:"sha256"`
	PublishedAt      string    `json:"publishedAt,omitempty"`
	Notes            string    `json:"notes,omitempty"`
	Description      string    `json:"description,omitempty"`
	Screenshots      []string  `json:"screenshots,omitempty"`
	Manifest         *Manifest `json:"manifest,omitempty"`
	Withdrawn        bool      `json:"withdrawn,omitempty"`
	DisableInstalled bool      `json:"disableInstalled,omitempty"`
}

func (e StoreEntry) Release(r StoreRelease) StoreEntry {
	e.Version, e.URL, e.SHA256, e.Manifest = r.Version, r.URL, r.SHA256, r.Manifest
	if !e.selected {
		e.catalogDescription = e.Description
	}
	e.Description = e.catalogDescription
	e.selected, e.withdrawn = true, r.Withdrawn
	e.Notes, e.PublishedAt, e.Screenshots = r.Notes, r.PublishedAt, r.Screenshots
	if strings.TrimSpace(r.Description) != "" {
		e.Description = r.Description
	} else if r.Manifest != nil && plainLabel(r.Manifest.Description) != "" {
		e.Description = r.Manifest.Description
	}
	e.bundleFiles, e.bundleText = nil, nil
	e.Bundle = ""
	return e
}

func readBundleMetadata(packages fs.FS, e StoreEntry) StoreEntry {
	data, err := fs.ReadFile(packages, e.Bundle)
	if err != nil {
		return e
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || validateArchiveEntries(z.File) != nil {
		return e
	}
	f, err := z.Open("Info.json")
	if err != nil {
		return e
	}
	defer f.Close()
	v, err := ParseManifest(f)
	if err != nil || v.Identifier != e.ID || e.Version != "" && v.Version != e.Version {
		return e
	}
	e.Manifest = &v
	e.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	return e
}

func packageSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func validDigest(digest string) bool {
	b, err := hex.DecodeString(digest)
	return err == nil && len(b) == sha256.Size
}

func (e StoreEntry) sourceID() string {
	if e.Bundle != "" {
		return "bundled"
	}
	u, err := url.Parse(e.catalog)
	if err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		return fmt.Sprintf("catalog:%x", sha256.Sum256([]byte(e.catalog)))
	}
	return ""
}

func (e StoreEntry) trusted() bool {
	if e.Bundle != "" {
		return true
	}
	u, err := url.Parse(e.URL)
	return e.sourceID() != "" && e.Official && e.selected && validDigest(e.SHA256) && err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

func (e StoreEntry) blocked() bool {
	if e.withdrawn || e.SHA256 != "" && !validDigest(e.SHA256) {
		return true
	}
	if e.selected && (e.ID == "" || e.Version == "" || e.URL == "" || !validDigest(e.SHA256)) {
		return true
	}
	if e.Manifest != nil && (e.ID != e.Manifest.Identifier || e.Version != e.Manifest.Version) {
		return true
	}
	for _, r := range e.Releases {
		if r.Withdrawn && (r.Version == e.Version || e.SHA256 != "" && strings.EqualFold(r.SHA256, e.SHA256)) {
			return true
		}
	}
	return false
}

func (e StoreEntry) candidates() []StoreEntry {
	if e.selected || len(e.Releases) == 0 {
		return []StoreEntry{e}
	}
	var available []StoreEntry
	for _, r := range e.Releases {
		if r.Channel != "" && r.Channel != "stable" || !versionPattern.MatchString(r.Version) || prerelease(r.Version) != "" {
			continue
		}
		available = append(available, e.Release(r))
	}
	slices.SortStableFunc(available, func(a, b StoreEntry) int {
		if IsNewerVersion(a.Version, b.Version) {
			return -1
		}
		if IsNewerVersion(b.Version, a.Version) {
			return 1
		}
		return 0
	})
	return available
}

func unavailableRelease() CompatibilityReport {
	return CompatibilityReport{Status: "blocked", Issues: []CompatibilityIssue{{Code: "ERR_RELEASE_UNAVAILABLE", Action: "chooseVersion"}}}
}

func (e StoreEntry) preview(m *Manager) CompatibilityReport {
	if e.blocked() {
		return unavailableRelease()
	}
	if m != nil && e.Manifest == nil {
		if report, blocked := m.downgradeBlock(e.ID, e.Version); blocked {
			return report
		}
	}
	if e.Manifest == nil || m == nil {
		return CompatibilityReport{Status: "unknown", Issues: []CompatibilityIssue{{Code: "MANIFEST_UNKNOWN", Action: "checkPackage"}}}
	}
	b, err := json.Marshal(e.Manifest)
	if err != nil {
		return unavailableRelease()
	}
	v, err := ParseManifest(bytes.NewReader(b))
	if err != nil {
		return unavailableRelease()
	}
	return m.CheckInstallCompatibility(v)
}

func usable(r CompatibilityReport) bool { return r.Status == "compatible" || r.Status == "degraded" }

// Recommend never downloads a package. Prefer a proven non-regressing
// upgrade, then a manual candidate requiring review. Do not substitute a
// downgrade, another channel or another source for a selected archive.
func (s StoreClient) Recommend(e StoreEntry, m *Manager) (StoreEntry, CompatibilityReport) {
	if e.selected || len(e.Releases) == 0 {
		return e, e.preview(m)
	}
	var installed *ManagedPlugin
	if m != nil {
		installed = m.Plugin(e.ID)
	}
	var best StoreEntry
	var report CompatibilityReport
	priority := -1
	for _, c := range e.candidates() {
		r := c.preview(m)
		rank := 0
		if r.Status == "unknown" {
			rank = 1
		}
		if usable(r) {
			if installed == nil {
				return c, r
			}
			rank = 2
			if IsNewerVersion(c.Version, installed.Manifest.Version) {
				lost, known := LostFeatures(installed.Manifest, *c.Manifest, m.HostProfile(), m.GrantedPermissions(e.ID))
				if (installed.Manifest.Features == nil || known) && len(lost) == 0 {
					return c, r
				}
				rank = 3
			} else if c.Version == installed.Manifest.Version {
				rank = 3
			}
		}
		if rank > priority {
			best, report, priority = c, r, rank
		}
	}
	if priority < 0 {
		e.withdrawn = true
		return e, unavailableRelease()
	}
	return best, report
}

// TrustedRelease is true only for an available local bundle or an
// identifiable official archive from the configured HTTPS catalog.
func (e StoreEntry) TrustedRelease() bool { return e.trusted() && !e.blocked() }
