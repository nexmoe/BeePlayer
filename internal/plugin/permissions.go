package plugin

import (
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"strings"
)

const (
	PermissionNetwork          = "network-request"
	PermissionFileSystem       = "file-system"
	PermissionVideoOverlay     = "video-overlay"
	PermissionShowOSD          = "show-osd"
	PermissionShowAlert        = "show-alert"
	PermissionBeePlayerScraper = "beeplayer-scraper"
	PermissionBeePlayerSource  = "beeplayer-source"
	PermissionBeePlayerDanmaku = "beeplayer-danmaku"
	PermissionBeePlayerLibrary = "beeplayer-library"

	BeePlayerAPIVersion = 1
)

func (m Manifest) HasPermission(permission string) bool {
	if spec, ok := LookupPermission(permission); ok && spec.Level == L0 {
		return true
	}
	for _, p := range m.Permissions {
		if p == permission {
			return true
		}
	}
	return false
}

// DeclaresPermission includes optional requests for tooling only. A running
// instance must use hasPermission to check the current grant.
func (m Manifest) DeclaresPermission(name string) bool {
	return m.HasPermission(name) || slices.Contains(m.OptionalPermissions, name)
}

func (i *PluginInstance) hasPermission(name string) bool {
	if i.opts.Manifest.HasPermission(name) {
		return true
	}
	granted, _ := i.optionalDecision(name)
	return granted
}

// AllowsNetwork must also be checked on each HTTP redirect.
func (m Manifest) AllowsNetwork(rawURL string) bool {
	if !m.HasPermission(PermissionNetwork) {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, domain := range m.AllowedDomains {
		domain = strings.ToLower(strings.TrimSuffix(domain, "."))
		if domain == "*" || domain == host {
			return true
		}
		if strings.HasPrefix(domain, "*.") && len(domain) > 2 && strings.HasSuffix(host, domain[1:]) && len(host) > len(domain)-1 {
			return true
		}
	}
	return false
}

const (
	BeePlayerAPIVersionV2     = 2
	PermissionUISlots         = "ui-slots"
	PermissionUIModify        = "ui-modify"
	PermissionUIWindows       = "ui-windows"
	PermissionThemeOverride   = "theme-override"
	PermissionCommands        = "commands"
	PermissionStorageDB       = "storage-db"
	PermissionSecrets         = "secrets"
	PermissionPlaybackRead    = "playback-read"
	PermissionPlaybackControl = "playback-control"
	PermissionLibraryRead     = "library-read"
	PermissionLibraryWrite    = "library-write"
	PermissionTranscriptRead  = "transcript-read"
	PermissionTranscriptWrite = "transcript-write"
	PermissionDownloads       = "downloads"
	PermissionMPVShaders      = "mpv-shaders"
	PermissionOAuthCallback   = "oauth-callback"
	PermissionExtManCall      = "extman-call"
	PermissionAgentExtend     = "agent-extend"
	PermissionExec            = "exec"
)

type PermissionLevel uint8

const (
	L0 PermissionLevel = iota
	L1
	L2
	L3
	L4
)

type PermissionSpec struct {
	Name        string          `json:"name"`
	Level       PermissionLevel `json:"level"`
	Description string          `json:"description"`
}

var permissionSpecs = []PermissionSpec{
	{"preferences", L0, "Plugin preferences"},
	{"console", L0, "Diagnostic output"},
	{"theme-read", L0, "Read theme"},
	{"sidebar", L0, "Plugin sidebar"},
	{PermissionUISlots, L1, "Add controls and pages"},
	{PermissionUIWindows, L1, "Open plugin windows"},
	{PermissionCommands, L1, "Register commands"},
	{PermissionStorageDB, L1, "Private SQLite store"},
	{PermissionShowOSD, L1, "Show playback notifications"},
	{PermissionShowAlert, L1, "Show dialogs"},
	{PermissionVideoOverlay, L1, "Display video overlay"},
	{PermissionUIModify, L2, "Change built-in controls"},
	{PermissionThemeOverride, L2, "Override application theme"},
	{PermissionBeePlayerScraper, L3, "Register metadata providers"},
	{PermissionBeePlayerSource, L3, "Provide media sources"},
	{PermissionBeePlayerDanmaku, L3, "Render danmaku"},
	{PermissionBeePlayerLibrary, L3, "Provide library sections"},
	{PermissionPlaybackRead, L3, "Read playback and capture frames"},
	{PermissionPlaybackControl, L3, "Control playback"},
	{PermissionLibraryRead, L3, "Read library and watch history"},
	{PermissionLibraryWrite, L3, "Change library collections"},
	{PermissionTranscriptRead, L3, "Read transcript"},
	{PermissionTranscriptWrite, L3, "Provide or annotate transcripts"},
	{PermissionDownloads, L3, "Manage downloads"},
	{PermissionMPVShaders, L3, "Load bundled shaders"},
	{PermissionAgentExtend, L3, "Provide agent skills and tools"},
	{PermissionNetwork, L4, "Access allowed network domains"},
	{PermissionFileSystem, L4, "Use sandboxed files"},
	{PermissionSecrets, L4, "Use system keychain"},
	{PermissionOAuthCallback, L4, "Receive OAuth callbacks"},
	{PermissionExtManCall, L4, "Invoke installed extensions"},
	{PermissionExec, L4, "Execute programs"},
}

func AllPermissions() []PermissionSpec { return append([]PermissionSpec(nil), permissionSpecs...) }
func LookupPermission(name string) (PermissionSpec, bool) {
	for _, p := range permissionSpecs {
		if p.Name == name {
			return p, true
		}
	}
	return PermissionSpec{}, false
}

type PermissionDiff struct {
	AddedDomains []string `json:"addedDomains,omitempty"`
	Added        []string `json:"added"`
	Removed      []string `json:"removed"`
	AddedL2      []string `json:"addedL2"`
	AddedL4      []string `json:"addedL4"`
}

func DiffPermissions(oldPerms, newPerms []string) (d PermissionDiff) {
	difference := func(a, b []string) (out []string) {
		seen := map[string]bool{}
		for _, s := range b {
			seen[s] = true
		}
		for _, s := range a {
			if !seen[s] {
				out = append(out, s)
				seen[s] = true
			}
		}
		return
	}
	d.Added = difference(newPerms, oldPerms)
	d.Removed = difference(oldPerms, newPerms)
	for _, s := range d.Added {
		spec, _ := LookupPermission(s)
		switch spec.Level {
		case L2:
			d.AddedL2 = append(d.AddedL2, s)
		case L4:
			d.AddedL4 = append(d.AddedL4, s)
		}
	}
	return
}

// PermissionError is a denial from the plugin permission gate.
type PermissionError string

func (e PermissionError) Error() string { return string(e) }
func (e PermissionError) Unwrap() error { return fs.ErrPermission }

func (i *PluginInstance) checkPermission(name string) error {
	if name == "" || i.hasPermission(name) {
		return nil
	}
	spec, _ := LookupPermission(name)
	e := PermissionError(fmt.Sprintf("%s: %s (L%d): %v", ERR_PERMISSION_MISSING, name, spec.Level, fs.ErrPermission))
	hint := fmt.Sprintf("Declare %q (L%d) in Info.json permissions.", name, spec.Level)
	if slices.Contains(i.opts.Manifest.OptionalPermissions, name) {
		hint = "Check beeplayer.capabilities.status before calling the service. Request consent only from a user action."
	}
	i.diagnose(DiagRecord{Level: "error", Source: "permission", Code: ERR_PERMISSION_MISSING, Msg: e.Error(), Hint: hint})
	return e
}
