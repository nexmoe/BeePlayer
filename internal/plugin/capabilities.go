package plugin

import (
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// This is a protocol floor, not the current application version. Do not bump it
// on subsequent releases: older v2 hosts silently ignore additive fields.
const CapabilityHostVersion = "1.3.18"
const CapabilityPattern = `^[A-Za-z][A-Za-z0-9_-]*(?:\.[A-Za-z][A-Za-z0-9_-]*)*@[1-9][0-9]*$`

var capabilityName = regexp.MustCompile(CapabilityPattern)

type CapabilityRequirements struct {
	Required []string `json:"required,omitempty"`
	Optional []string `json:"optional,omitempty"`
}

type Feature struct {
	Title    string   `json:"title"`
	Requires []string `json:"requires"`
}

// Nil means not collected. Keep empty inventories in serialized profiles.
type HostProfile struct {
	Plugins              map[string]ProfilePlugin `json:"plugins,omitzero"`
	NativeSources        []string                 `json:"nativeSources"`
	Version              string                   `json:"version"`
	APIs                 []int                    `json:"apis"`
	Capabilities         []string                 `json:"capabilities"`
	Platform             string                   `json:"platform"`
	Arch                 string                   `json:"arch"`
	Extensions           map[string]string        `json:"extensions"`
	ExtensionsIncomplete bool                     `json:"extensionsIncomplete,omitempty"`
}

type CompatibilityIssue struct {
	Code       string `json:"code"`
	Path       string `json:"path,omitempty"`
	Capability string `json:"capability,omitempty"`
	Feature    string `json:"feature,omitempty"`
	Required   string `json:"required,omitempty"`
	Actual     string `json:"actual,omitempty"`
	Action     string `json:"action,omitempty"`
}

type CompatibilityReport struct {
	Status string               `json:"status"`
	Issues []CompatibilityIssue `json:"issues"`
}

// Each capability has a single source for host discovery, manifest checks,
// generated docs and the JS permission gate. Never infer service availability
// from the mere presence of a binding on the JS object.
type capabilitySpec struct {
	permission string
	present    func(InstanceOptions) bool
}

var capabilityRegistry = map[string]capabilitySpec{
	"vfs.catalog@1":          {PermissionBeePlayerSource, func(o InstanceOptions) bool { return o.VFS != nil }},
	"vfs.registerProvider@1": {PermissionBeePlayerSource, func(o InstanceOptions) bool { return o.VFS != nil || o.Source != nil }},
	"downloads.enqueue@1":    {PermissionDownloads, func(o InstanceOptions) bool { return o.Downloads != nil }},
	"utils.exec@1":           {PermissionExec, func(o InstanceOptions) bool { return !platform.IsMobile() }},
	"stage.hud@1":            {PermissionUISlots, func(o InstanceOptions) bool { return o.Stage != nil }},
	"ui.layout@1":            {PermissionUIModify, func(o InstanceOptions) bool { return o.UI != nil && o.Theme != nil }},
	"theme.styles@1":         {PermissionThemeOverride, func(o InstanceOptions) bool { return o.Theme != nil }},
	"ui.render@1":            {PermissionUISlots, func(o InstanceOptions) bool { return o.UI != nil }},
	"windows.open@1":         {PermissionUIWindows, func(o InstanceOptions) bool { return o.Windows != nil }},
	"danmaku.replace@1":      {PermissionBeePlayerDanmaku, func(o InstanceOptions) bool { return o.Stage != nil }},
	"player.skipSegments@1":  {PermissionPlaybackControl, func(o InstanceOptions) bool { return o.Playback != nil }},
	// The Cast companion is available to the official desktop store package only.
	"store.cast@1": {PermissionNetwork, func(o InstanceOptions) bool {
		return !platform.IsMobile() && o.Playback != nil && o.UI != nil
	}},
	"player.snapshot@1":    {PermissionPlaybackRead, func(o InstanceOptions) bool { return o.Playback != nil }},
	"player.control@1":     {PermissionPlaybackControl, func(o InstanceOptions) bool { return o.Playback != nil }},
	"transcript.getCues@1": {PermissionTranscriptRead, func(o InstanceOptions) bool { return o.Transcript != nil }},
	"library.query@1":      {PermissionLibraryRead, func(o InstanceOptions) bool { return o.LibraryV2 != nil }},
	"agent.registerTool@1": {PermissionAgentExtend, func(o InstanceOptions) bool { return o.Agent != nil }},
	"mpv.shaders@1":        {PermissionMPVShaders, func(o InstanceOptions) bool { return o.Shaders != nil }},
	"extman.call@1":        {PermissionExtManCall, func(o InstanceOptions) bool { return o.ExtMan != nil }},
}

func CapabilityPermissions() map[string]string {
	out := make(map[string]string, len(capabilityRegistry))
	for id, spec := range capabilityRegistry {
		out[id] = spec.permission
	}
	return out
}

// Permissions with a complete grant, revocation and live-call enforcement path.
func OptionalPermissions() []string { return []string{PermissionDownloads} }

func RuntimeProfile(opts InstanceOptions) HostProfile {
	h := HostProfile{Version: opts.BeePlayerVersion, APIs: []int{BeePlayerAPIVersion, BeePlayerAPIVersionV2},
		Platform: runtime.GOOS, Arch: runtime.GOARCH, Capabilities: []string{}}
	if !versionPattern.MatchString(h.Version) {
		h.Version = ""
	}
	for id, spec := range capabilityRegistry {
		if spec.present(opts) {
			h.Capabilities = append(h.Capabilities, id)
		}
	}
	slices.Sort(h.Capabilities)
	if opts.ExtensionVersions != nil {
		h.Extensions = maps.Clone(opts.ExtensionVersions())
	}
	return h
}

func (m Manifest) contributionGroups() map[string][]Contribution {
	c := m.Contributes
	return map[string][]Contribution{
		"welcomeNav": c.WelcomeNav, "welcomeHomeSections": c.WelcomeHomeSections, "mainSidebarTabs": c.MainSidebarTabs,
		"oscControls": c.OSCControls, "commands": c.Commands, "themes": c.Themes, "agentSkills": c.AgentSkills,
		"settingsPages": c.SettingsPages, "slotMutations": c.SlotMutations,
	}
}

func (m Manifest) validateCapabilities() error {
	strict := versionMatches(m.MinBeePlayerVersion, ">="+CapabilityHostVersion)
	for i, p := range m.OptionalPermissions {
		if !slices.Contains(OptionalPermissions(), p) || m.HasPermission(p) || slices.Contains(m.OptionalPermissions[:i], p) {
			return fmt.Errorf("optionalPermissions[%d]: permission %q is unavailable or duplicated", i, p)
		}
	}
	declared := map[string]bool{}
	used := map[string]bool{}
	for _, group := range []struct {
		name string
		ids  []string
	}{
		{"required", m.HostCapabilities.Required}, {"optional", m.HostCapabilities.Optional},
	} {
		for i, id := range group.ids {
			if !capabilityName.MatchString(id) || declared[id] {
				return fmt.Errorf("hostCapabilities.%s[%d]: invalid or duplicate capability %q", group.name, i, id)
			}
			declared[id] = true
			if perm := capabilityRegistry[id].permission; perm != "" && !m.HasPermission(perm) {
				if group.name == "required" || !slices.Contains(m.OptionalPermissions, perm) {
					return fmt.Errorf("hostCapabilities.%s[%d] requires %s", group.name, i, perm)
				}
				used[perm] = true
			}
		}
	}
	for i, p := range m.OptionalPermissions {
		if !used[p] {
			return fmt.Errorf("optionalPermissions[%d]: %s needs an optional capability", i, p)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(m.Features)) {
		f := m.Features[id]
		if !extensionID.MatchString(id) || strings.TrimSpace(f.Title) == "" || f.Requires == nil {
			return fmt.Errorf("features.%s: expected a stable ID, title and requires array", id)
		}
		for i, req := range f.Requires {
			if !declared[req] || slices.Contains(f.Requires[:i], req) {
				return fmt.Errorf("features.%s.requires[%d]: undeclared or duplicate capability %q", id, i, req)
			}
		}
	}
	needsFloor := len(m.HostCapabilities.Required)+len(m.OptionalPermissions) > 0
	groups := m.contributionGroups()
	for _, k := range slices.Sorted(maps.Keys(groups)) {
		for i, c := range groups[k] {
			if c.RequiresCapability == "" {
				continue
			}
			needsFloor = true
			if !declared[c.RequiresCapability] {
				return fmt.Errorf("contributes.%s[%d].requiresCapability: undeclared %q", k, i, c.RequiresCapability)
			}
		}
	}
	if needsFloor && !strict {
		return fmt.Errorf("minBeePlayerVersion must be at least %s for required capabilities, gated contributions or optional permissions", CapabilityHostVersion)
	}
	if strict {
		for i, ext := range m.RequiredExtensions {
			if ext.Version != "" && !validRange(ext.Version) {
				return fmt.Errorf("requiredExtensions[%d].version: invalid range %q", i, ext.Version)
			}
		}
	}
	return nil
}

func (r *CompatibilityReport) add(status string, issue CompatibilityIssue) {
	priorities := []string{"compatible", "degraded", "unknown", "blocked"}
	if slices.Index(priorities, status) > slices.Index(priorities, r.Status) {
		r.Status = status
	}
	r.Issues = append(r.Issues, issue)
}

// Evaluate compares a parsed manifest to a target without starting JS or
// opening services. Package identity, dependencies and consent belong to the
// change plan, not a device-specific compatibility decision.
func Evaluate(v Manifest, h HostProfile) CompatibilityReport {
	r := CompatibilityReport{Status: "compatible", Issues: []CompatibilityIssue{}}
	api := v.BeePlayerAPIVersion
	if (api != BeePlayerAPIVersion && api != BeePlayerAPIVersionV2) || (h.APIs != nil && !slices.Contains(h.APIs, api)) {
		r.add("blocked", CompatibilityIssue{Code: ERR_API_UNSUPPORTED, Path: "beeplayerApiVersion", Required: strconv.Itoa(api), Action: "updateHost"})
	} else if h.APIs == nil {
		r.add("unknown", CompatibilityIssue{Code: "APIS_UNKNOWN", Path: "beeplayerApiVersion", Action: "checkHost"})
	}
	if api != BeePlayerAPIVersionV2 {
		return r
	}
	if min := v.MinBeePlayerVersion; min != "" {
		if !versionPattern.MatchString(h.Version) {
			r.add("unknown", CompatibilityIssue{Code: "HOST_VERSION_UNKNOWN", Path: "minBeePlayerVersion", Required: min, Action: "checkHost"})
		} else if !versionMatches(h.Version, ">="+min) {
			r.add("blocked", CompatibilityIssue{Code: ERR_HOST_TOO_OLD, Path: "minBeePlayerVersion", Required: min, Actual: h.Version, Action: "updateHost"})
		}
	}
	// The shipped source packages delegate to a native adapter. Check
	// the registered factory, even before the first-ever activation.
	source, native := strings.CutPrefix(v.Identifier, "io.beeplayer.source.")
	kind := vfs.SourceKind(source)
	if native && (kind.IsMediaServer() || kind.IsNASShare() || kind.IsWebDAVDrive() || kind.IsStreaming()) {
		if h.NativeSources == nil {
			r.add("unknown", CompatibilityIssue{Code: "CAPABILITIES_UNKNOWN", Path: "nativeSources", Required: v.Identifier, Action: "checkHost"})
		} else if !slices.Contains(h.NativeSources, v.Identifier) {
			r.add("blocked", CompatibilityIssue{Code: ERR_CAPABILITY_REQUIRED, Path: "nativeSources", Required: v.Identifier, Capability: "nativeSource." + string(kind) + "@1", Actual: "unavailable", Action: "viewDevices"})
		}
	}
	if h.Capabilities == nil && len(v.HostCapabilities.Required)+len(v.HostCapabilities.Optional) > 0 {
		r.add("unknown", CompatibilityIssue{Code: "CAPABILITIES_UNKNOWN", Path: "hostCapabilities", Action: "checkHost"})
	} else {
		for _, group := range []struct {
			name string
			ids  []string
		}{
			{"required", v.HostCapabilities.Required}, {"optional", v.HostCapabilities.Optional},
		} {
			for i, key := range group.ids {
				if slices.Contains(h.Capabilities, key) {
					continue
				}
				issue := CompatibilityIssue{Code: ERR_CAPABILITY_REQUIRED, Path: fmt.Sprintf("hostCapabilities.%s[%d]", group.name, i), Capability: key, Actual: "unavailable", Action: "viewDevices"}
				for _, id := range slices.Sorted(maps.Keys(v.Features)) {
					if slices.Contains(v.Features[id].Requires, key) {
						issue.Feature = id
						break
					}
				}
				if group.name == "optional" {
					issue.Code, issue.Action = "WARN_CAPABILITY_UNAVAILABLE", "continueWithoutFeature"
					r.add("degraded", issue)
				} else {
					r.add("blocked", issue)
				}
			}
		}
	}
	for i, ext := range v.RequiredExtensions {
		version, ok := h.Extensions[ext.ID]
		if ok && (ext.Version == "" || versionMatches(version, ext.Version)) {
			continue
		}
		issue := CompatibilityIssue{Code: ERR_EXTENSION_REQUIRED, Path: fmt.Sprintf("requiredExtensions[%d]", i), Required: ext.ID, Actual: version, Action: "viewDependencies"}
		strict := !ext.Optional && versionMatches(v.MinBeePlayerVersion, ">="+CapabilityHostVersion)
		if h.Extensions == nil || (!ok && h.ExtensionsIncomplete) || ok && !versionPattern.MatchString(version) {
			issue.Code, issue.Action = "EXTENSIONS_UNKNOWN", "checkHost"
			if strict {
				r.add("unknown", issue)
			} else {
				r.add("degraded", issue)
			}
		} else if strict {
			r.add("blocked", issue)
		} else {
			issue.Code = "WARN_EXTENSION_UNAVAILABLE"
			r.add("degraded", issue)
		}
	}
	return r
}

func (v Manifest) hasCapability(id string, h HostProfile, granted []string) bool {
	if !slices.Contains(h.Capabilities, id) {
		return false
	}
	perm := capabilityRegistry[id].permission
	return perm == "" || v.HasPermission(perm) || slices.Contains(v.OptionalPermissions, perm) && slices.Contains(granted, perm)
}

// LostFeatures compares stable IDs, never labels or raw protocol versions.
func LostFeatures(current, next Manifest, h HostProfile, granted []string) ([]string, bool) {
	if current.Features == nil || next.Features == nil {
		return nil, false
	}
	for _, v := range []Manifest{current, next} {
		if s := Evaluate(v, h).Status; s != "compatible" && s != "degraded" {
			return nil, false
		}
	}
	works := func(v Manifest, f Feature) bool {
		for _, id := range f.Requires {
			if !v.hasCapability(id, h, granted) {
				return false
			}
		}
		return true
	}
	var lost []string
	for id, old := range current.Features {
		f, ok := next.Features[id]
		if works(current, old) && (!ok || !works(next, f)) {
			lost = append(lost, id)
		}
	}
	slices.Sort(lost)
	return lost, true
}

// EffectiveContributions never modifies the original slices in the registry.
// All paths and protected slots must first be validated on the unfiltered data.
func (v Manifest) EffectiveContributions(h HostProfile, granted []string) Manifest {
	if v.BeePlayerAPIVersion != BeePlayerAPIVersionV2 {
		return v
	}
	hadEvents := len(v.events()) > 0
	c := &v.Contributes
	for _, group := range []*[]Contribution{&c.WelcomeNav, &c.WelcomeHomeSections, &c.MainSidebarTabs, &c.OSCControls, &c.Commands, &c.Themes, &c.AgentSkills, &c.SettingsPages, &c.SlotMutations} {
		remove := func(item Contribution) bool {
			return item.RequiresCapability != "" && !v.hasCapability(item.RequiresCapability, h, granted)
		}
		if slices.ContainsFunc(*group, remove) {
			*group = slices.DeleteFunc(slices.Clone(*group), remove)
		}
	}
	if hadEvents && len(v.events()) == 0 {
		v.dormant = true
	}
	return v
}
