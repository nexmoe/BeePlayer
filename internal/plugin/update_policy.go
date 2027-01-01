package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

var (
	ErrPlanChanged      = errors.New("plugin installation changed, review again")
	ErrPackageMismatch  = errors.New("plugin package does not match its catalog entry")
	ErrUpdateQueued     = errors.New("plugin update queued until idle")
	ErrApprovalRequired = errors.New("review plugin permissions and version changes in Settings")
)

type storeHTTPError struct {
	code    int
	message string
}

func (e *storeHTTPError) Error() string { return e.message }

func Retryable(err error) bool {
	var status *storeHTTPError
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &status) && (status.code == 429 || status.code >= 500) || errors.As(err, &ne) && ne.Timeout()
}

// UpdatePermissionDiff compares effective domain coverage, including nested
// wildcards. *.example.org covers *.sub.example.org but never example.org.
func UpdatePermissionDiff(old, next Manifest) PermissionDiff {
	d := DiffPermissions(old.Permissions, next.Permissions)
	normalize := func(s string) string { return strings.ToLower(strings.TrimSuffix(s, ".")) }
	for _, domain := range next.AllowedDomains {
		target := normalize(domain)
		covered := slices.ContainsFunc(old.AllowedDomains, func(pattern string) bool {
			p := normalize(pattern)
			return p == "*" || p == target || strings.HasPrefix(p, "*.") && len(p) > 2 && strings.HasSuffix(target, p[1:]) && len(target) > len(p)-1
		})
		if !covered && !slices.Contains(d.AddedDomains, domain) {
			d.AddedDomains = append(d.AddedDomains, domain)
		}
	}
	return d
}
func NeedsUpdateApproval(old, next Manifest) bool {
	d := UpdatePermissionDiff(old, next)
	return len(d.Added)+len(d.AddedDomains) > 0
}

type updateRecord struct {
	Source          string          `json:"source,omitempty"`
	Digest          string          `json:"digest,omitempty"`
	InstalledDigest string          `json:"installedDigest,omitempty"`
	Failed          []string        `json:"failed,omitempty"`
	Withdrawn       map[string]bool `json:"withdrawn,omitempty"`
}
type queuedUpdate struct {
	plan   *InstallPlan
	cancel context.CancelFunc
}

type updateState struct {
	mu             sync.Mutex
	records        map[string]updateRecord
	pending        map[string]*queuedUpdate
	busy           func() bool
	closed         bool
	pauseWithdrawn bool
}

func (m *Manager) updateRecordsLocked() (map[string]updateRecord, error) {
	if m.updates.records != nil {
		return m.updates.records, nil
	}
	var r map[string]updateRecord
	data, err := os.ReadFile(filepath.Join(m.dir, ".updates.json"))
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if r == nil {
		r = make(map[string]updateRecord)
	}
	m.updates.records = r
	return r, nil
}

func (m *Manager) updateRecord(id string) updateRecord {
	m.updates.mu.Lock()
	defer m.updates.mu.Unlock()
	r, _ := m.updateRecordsLocked()
	return r[id]
}

func (m *Manager) changeRecord(id string, fn func(*updateRecord)) error {
	m.updates.mu.Lock()
	defer m.updates.mu.Unlock()
	if m.SafeMode || m.updates.closed || id == "" {
		return ErrPlanChanged
	}
	records, err := m.updateRecordsLocked()
	if err != nil {
		return err
	}
	old, ok := records[id]
	if fn == nil {
		delete(records, id)
	} else {
		r := old
		fn(&r)
		records[id] = r
	}
	if err := writeJSON(filepath.Join(m.dir, ".updates.json"), records); err != nil {
		if ok {
			records[id] = old
		} else {
			delete(records, id)
		}
		return err
	}
	return nil
}

func (m *Manager) recordFailedUpdate(id, digest string) {
	digest = strings.ToLower(digest)
	if digest == "" {
		return
	}
	if err := m.changeRecord(id, func(r *updateRecord) {
		if !slices.Contains(r.Failed, digest) {
			r.Failed = append(slices.Clone(r.Failed), digest)
		}
	}); err != nil {
		m.report(id, "update", err)
	}
}
func (m *Manager) forgetUpdate(id string) {
	_ = m.CancelUpdate(id)
	if err := m.changeRecord(id, nil); err != nil {
		m.report(id, "update", err)
	}
}

func (m *Manager) SetBusyCheck(busy func() bool) {
	m.updates.mu.Lock()
	defer m.updates.mu.Unlock()
	m.updates.busy = busy
}
func (m *Manager) Busy() bool {
	m.updates.mu.Lock()
	f := m.updates.busy
	m.updates.mu.Unlock()
	return f != nil && f()
}

func (m *Manager) PendingUpdate(id string) string {
	m.updates.mu.Lock()
	defer m.updates.mu.Unlock()
	if p := m.updates.pending[id]; p != nil {
		return p.plan.Manifest.Version
	}
	return ""
}

func (m *Manager) CancelUpdate(id string) error {
	m.updates.mu.Lock()
	p := m.updates.pending[id]
	delete(m.updates.pending, id)
	m.updates.mu.Unlock()
	if p != nil {
		p.discard()
	}
	return nil
}

// Only the worker may clean up files once commit has started.
func (q *queuedUpdate) discard() {
	if q.cancel != nil {
		q.cancel()
	} else {
		q.plan.Close()
	}
}

func (m *Manager) stopUpdates() {
	m.updates.mu.Lock()
	m.updates.closed = true
	pending := m.updates.pending
	m.updates.pending = nil
	m.updates.mu.Unlock()
	for _, p := range pending {
		p.discard()
	}
}

// Enqueue transfers ownership of all private archives. The confirmation
// dialog may now be closed, including its original plan and context.
func (m *Manager) enqueue(p *InstallPlan) error {
	m.updates.mu.Lock()
	defer m.updates.mu.Unlock()
	if m.updates.closed || p.archive == "" {
		return ErrPlanChanged
	}
	if m.updates.pending == nil {
		m.updates.pending = make(map[string]*queuedUpdate)
	}
	if m.updates.pending[p.Manifest.Identifier] != nil {
		return fmt.Errorf("plugin already queued")
	}
	copyPlan := *p
	m.updates.pending[p.Manifest.Identifier] = &queuedUpdate{plan: &copyPlan}
	p.archive = ""
	p.children = nil
	return ErrUpdateQueued
}

// ApplyPending runs on the application worker. A failed check invalidates
// stale consent. No network or UI callbacks run under the queue mutex.
func (m *Manager) ApplyPending(ctx context.Context) bool {
	changed := m.pauseWithdrawn()
	for ctx.Err() == nil {
		m.updates.mu.Lock()
		empty := len(m.updates.pending) == 0
		m.updates.mu.Unlock()
		if empty || m.Busy() {
			break
		}
		m.updates.mu.Lock()
		var running *queuedUpdate
		var work context.Context
		for _, item := range m.updates.pending {
			if item.cancel != nil {
				continue
			}
			running = item
			work, item.cancel = context.WithCancel(ctx)
			break
		}
		m.updates.mu.Unlock()
		if running == nil {
			break
		}
		id := running.plan.Manifest.Identifier
		_, _, err := running.plan.commit(work)
		running.cancel()
		m.updates.mu.Lock()
		if m.updates.pending[id] == running {
			delete(m.updates.pending, id)
		}
		m.updates.mu.Unlock()
		running.plan.Close()
		changed = true
		if err != nil && !errors.Is(err, context.Canceled) {
			m.report(id, "update", err)
		}
	}
	return changed
}
