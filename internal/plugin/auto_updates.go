package plugin

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// HasAutomaticUpdates avoids polling a remote catalog when no installed
// store plugin on this device has a verified installation record.
func (m *Manager) HasAutomaticUpdates() bool {
	if m.SafeMode {
		return false
	}
	for _, p := range m.Plugins() {
		if p.EffectiveOrigin() != OriginStore {
			continue
		}
		r := m.updateRecord(p.Manifest.Identifier)
		if r.Source != "" && r.InstalledDigest != "" {
			return true
		}
	}
	return false
}

func (m *Manager) autoEligible(e StoreEntry) bool {
	p := m.Plugin(e.ID)
	if p == nil || p.EffectiveOrigin() != OriginStore || !e.trusted() || e.blocked() || e.Manifest == nil ||
		!versionPattern.MatchString(p.Manifest.Version) || !IsNewerVersion(e.Version, p.Manifest.Version) || prerelease(e.Version) != "" {
		return false
	}
	r := m.updateRecord(e.ID)
	if r.Source != e.sourceID() || r.InstalledDigest == "" ||
		slices.Contains(r.Failed, strings.ToLower(e.SHA256)) || m.withdrawn(e.ID, e.SHA256) || e.Manifest.GHRepo != p.Manifest.GHRepo {
		return false
	}
	if NeedsUpdateApproval(p.Manifest, *e.Manifest) || !usable(e.preview(m)) {
		return false
	}
	if p.Manifest.Features != nil {
		lost, known := LostFeatures(p.Manifest, *e.Manifest, m.HostProfile(), m.GrantedPermissions(e.ID))
		return known && len(lost) == 0
	}
	return true
}

// CheckUpdates only considers the configured trusted source and stable
// releases. Skip an unsafe latest version and keep searching older fixes.
func (s StoreClient) CheckUpdates(ctx context.Context, m *Manager) (bool, error) {
	if m == nil || !m.HasAutomaticUpdates() {
		return false, nil
	}
	entries, err := s.FetchFor(ctx, m)
	if err != nil {
		return false, err
	}
	changed := false
	for _, e := range entries {
		if ctx.Err() != nil {
			return changed, ctx.Err()
		}
		if m.PendingUpdate(e.ID) != "" {
			continue
		}
		for _, c := range e.candidates() {
			if !m.autoEligible(c) {
				continue
			}
			p := m.Plugin(c.ID)
			if p == nil {
				break
			}
			identity, err := treeChecksum(p.Root)
			if err != nil || m.updateRecord(c.ID).InstalledDigest != identity {
				break
			}
			plan, err := s.prepareOne(ctx, c, m)
			if err == nil {
				plan.automatic = true
				_, _, err = plan.Apply(ctx, false)
				plan.Close()
			}
			if err == nil || errors.Is(err, ErrUpdateQueued) {
				changed = true
			} else {
				m.report(c.ID, "update", err)
				if errors.Is(err, ErrPackageMismatch) {
					m.recordFailedUpdate(c.ID, c.SHA256)
				}
			}
			break
		}
	}
	return changed, nil
}
