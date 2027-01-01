// Package plugincompat is an executable design example. It is not linked into BeePlayer.
package plugincompat

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Input from a normalized host snapshot. An empty version or a nil list means
// unknown. An empty non-nil list means the host supports none of those features.
type host struct {
	Version      string
	APIs         []int
	Capabilities []string
}

// The proposed hostCapabilities fields sit beside an already parsed manifest
// here so that exercising the proposal requires no change to the public SDK.
type release struct {
	Manifest           plugin.Manifest
	Required, Optional []string
}

type issue struct{ Code, Subject string }
type report struct {
	Status string
	Issues []issue
}

// Only the host checks are modeled. Package integrity, permissions, dependency
// resolution and activation remain separate checks in the design.
func assess(h host, r release) report {
	out := report{Status: "compatible"}
	priority := []string{"compatible", "degraded", "unknown", "blocked"}
	add := func(status, code, subject string) {
		out.Issues = append(out.Issues, issue{code, subject})
		if slices.Index(priority, status) > slices.Index(priority, out.Status) {
			out.Status = status
		}
	}
	api := r.Manifest.BeePlayerAPIVersion
	if (api != 1 && api != 2) || (h.APIs != nil && !slices.Contains(h.APIs, api)) {
		add("blocked", "ERR_API_UNSUPPORTED", strconv.Itoa(api))
	} else if h.APIs == nil {
		add("unknown", "APIS_UNKNOWN", "")
	}
	if api != 2 {
		return out
	}
	if min := r.Manifest.MinBeePlayerVersion; min != "" {
		if h.Version == "" {
			add("unknown", "HOST_VERSION_UNKNOWN", "")
		} else if plugin.IsNewerVersion(min, h.Version) {
			add("blocked", "ERR_HOST_TOO_OLD", min)
		}
	}
	if h.Capabilities == nil && len(r.Required)+len(r.Optional) != 0 {
		add("unknown", "CAPABILITIES_UNKNOWN", "")
		return out
	}
	for _, key := range r.Required {
		if !slices.Contains(h.Capabilities, key) {
			add("blocked", "ERR_CAPABILITY_REQUIRED", key)
		}
	}
	for _, key := range r.Optional {
		if !slices.Contains(h.Capabilities, key) {
			add("degraded", "WARN_CAPABILITY_UNAVAILABLE", key)
		}
	}
	return out
}

// Choose among otherwise eligible releases from the same trusted source. A
// manual installation may also offer degraded releases with an explanation.
func recommend(h host, installed plugin.Manifest, candidates []release) string {
	var best string
	for _, r := range candidates {
		v := r.Manifest.Version
		base, _, _ := strings.Cut(v, "+")
		if r.Manifest.Identifier != installed.Identifier || strings.Contains(base, "-") || !plugin.IsNewerVersion(v, installed.Version) {
			continue
		}
		if assess(h, r).Status == "compatible" && (best == "" || plugin.IsNewerVersion(v, best)) {
			best = v
		}
	}
	return best
}
