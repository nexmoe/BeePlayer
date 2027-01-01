package plugin

import (
	"context"
	"maps"
	"strings"
)

// FetchFor reconciles withdrawals only from the verified installation's
// own catalog. A listing without a digest cannot disable anything.
func (s StoreClient) FetchFor(ctx context.Context, m *Manager) ([]StoreEntry, error) {
	entries, err := s.Fetch(ctx)
	if err != nil || m == nil || m.SafeMode {
		return entries, err
	}
	for _, e := range entries {
		if !e.Official || e.catalog == "" || e.sourceID() == "" || len(e.Releases) == 0 {
			continue
		}
		prior := m.updateRecord(e.ID)
		if prior.Source != e.sourceID() {
			continue
		}
		for _, r := range e.Releases {
			if !r.Withdrawn || !validDigest(r.SHA256) {
				continue
			}
			digest := strings.ToLower(r.SHA256)
			if disable, seen := prior.Withdrawn[digest]; seen && (disable || !r.DisableInstalled) {
				continue
			}
			if err = m.changeRecord(e.ID, func(rec *updateRecord) {
				if rec.Source != e.sourceID() {
					return
				}
				rec.Withdrawn = maps.Clone(rec.Withdrawn)
				if rec.Withdrawn == nil {
					rec.Withdrawn = map[string]bool{}
				}
				rec.Withdrawn[digest] = rec.Withdrawn[digest] || r.DisableInstalled
			}); err != nil {
				return entries, err
			}
			if r.DisableInstalled && digest == prior.Digest {
				m.updates.mu.Lock()
				m.updates.pauseWithdrawn = true
				m.updates.mu.Unlock()
			}
		}
	}
	return entries, nil
}

func (m *Manager) withdrawn(id, digest string) bool {
	if digest == "" {
		return false
	}
	_, found := m.updateRecord(id).Withdrawn[strings.ToLower(digest)]
	return found
}

// Finish active media sessions before removing registrations. Neither
// the package nor the user's enablement preference is deleted.
func (m *Manager) pauseWithdrawn() bool {
	m.updates.mu.Lock()
	pending := m.updates.pauseWithdrawn
	m.updates.mu.Unlock()
	if !pending || m.Busy() {
		return false
	}
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	if m.Busy() {
		return false
	}
	m.updates.mu.Lock()
	m.updates.pauseWithdrawn = false
	m.updates.mu.Unlock()
	h := m.HostProfile()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	for id, p := range m.plugins {
		if p.EffectiveOrigin() != OriginStore {
			continue
		}
		r := m.updateRecord(id)
		if r.Withdrawn[r.Digest] {
			p.withdrawn = true
		}
	}
	var stop []string
	for id, p := range m.plugins {
		if p.Builtin {
			continue
		}
		report := m.checkCompatibilityLocked(p.Manifest, h, false)
		for _, issue := range report.Issues {
			if issue.Code == "ERR_RELEASE_WITHDRAWN" {
				p.Compatibility = report
				if p.Available() {
					stop = append(stop, id)
				}
				break
			}
		}
	}
	m.mu.Unlock()
	for _, id := range stop {
		if err := m.stopPlugin(id); err != nil {
			m.report(id, "update", err)
		}
	}
	return true
}
