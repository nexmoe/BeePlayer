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
	// Stable feature ID to validated capability requirements. Nil means unknown.
	Features map[string][]string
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

// This example assumes permissions are already granted and every requirement
// is declared in Required or Optional. An empty set is distinct from no data.
func workingFeatures(h host, r release) map[string]bool {
	if r.Features == nil {
		return nil
	}
	status := assess(h, r).Status
	if status != "compatible" && status != "degraded" {
		return nil
	}
	working := make(map[string]bool)
	unavailable := func(key string) bool { return !slices.Contains(h.Capabilities, key) }
	for id, needs := range r.Features {
		if slices.ContainsFunc(needs, unavailable) {
			continue
		}
		working[id] = true
	}
	return working
}

// Compare stable feature IDs on one device, including features removed entirely
// from a later release. Candidates are already eligible by source and policy.
func recommend(h host, installed release, candidates []release) string {
	current := workingFeatures(h, installed)
	if current == nil {
		return ""
	}
	var best string
candidate:
	for _, r := range candidates {
		v := r.Manifest.Version
		base, _, _ := strings.Cut(v, "+")
		if r.Manifest.Identifier != installed.Manifest.Identifier || strings.Contains(base, "-") || !plugin.IsNewerVersion(v, installed.Manifest.Version) {
			continue
		}
		next := workingFeatures(h, r)
		if next == nil {
			continue
		}
		for feature := range current {
			if !next[feature] {
				continue candidate
			}
		}
		if best == "" || plugin.IsNewerVersion(v, best) {
			best = v
		}
	}
	return best
}
