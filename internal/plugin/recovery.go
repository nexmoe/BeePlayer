package plugin

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

// All paths in the journal are relative, single-component names. Private
// storage paths are re-derived from manager options, never read from disk.
type updateJournal struct {
	ID, Bundle, Snapshot, Version, Candidate, Digest, Phase string
	API, NextAPI                                            int
	Checksum                                                string
	Origin                                                  InstallOrigin
	PriorSource, PriorDigest, PriorIdentity                 string
	work                                                    string
}

func (m *Manager) updateDir(id string) string { return filepath.Join(m.dir, ".rollback", id) }

func (m *Manager) readUpdate(id string) (*updateJournal, error) {
	if !identifierPattern.MatchString(id) {
		return nil, ErrPlanChanged
	}
	b, err := os.ReadFile(filepath.Join(m.updateDir(id), "journal.json"))
	if err != nil {
		return nil, err
	}
	var tx updateJournal
	if err = json.Unmarshal(b, &tx); err != nil {
		return nil, err
	}
	if tx.ID != id || filepath.Base(tx.Bundle) != tx.Bundle || !filepath.IsLocal(tx.Bundle) ||
		!(strings.HasSuffix(tx.Bundle, installedBundleSuffix) || strings.HasSuffix(tx.Bundle, compat.LegacyBundleExtension)) ||
		!strings.HasPrefix(tx.Snapshot, "snapshot-") || filepath.Base(tx.Snapshot) != tx.Snapshot || !filepath.IsLocal(tx.Snapshot) {
		return nil, errors.New("invalid plugin update journal")
	}
	tx.work = filepath.Join(m.updateDir(id), tx.Snapshot)
	return &tx, nil
}

func (m *Manager) writeUpdate(tx *updateJournal, phase string) error {
	tx.Phase = phase
	return writeJSON(filepath.Join(m.updateDir(tx.ID), "journal.json"), tx)
}

func (m *Manager) finishUpdate(tx *updateJournal, phase string) error {
	if err := m.writeUpdate(tx, phase); err != nil {
		return err
	}
	if tx.Version == "" && phase != "pending" {
		return os.RemoveAll(m.updateDir(tx.ID))
	}
	_ = os.RemoveAll(filepath.Join(tx.work, "replaced"))
	entries, _ := os.ReadDir(m.updateDir(tx.ID))
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "snapshot-") && entry.Name() != tx.Snapshot {
			_ = os.RemoveAll(filepath.Join(m.updateDir(tx.ID), entry.Name()))
		}
	}
	return nil
}

func (m *Manager) updateData(id string, api int) string {
	m.mu.Lock()
	base := m.opts.DataDir
	m.mu.Unlock()
	return m.dataPath(Manifest{Identifier: id, BeePlayerAPIVersion: api}, base)
}

func (m *Manager) preferencePath(id string) string {
	return filepath.Join(m.dir, ".preferences", id+".json")
}

// Refuse symlinks and special files, including a symlink as the tree's root.
// An upgrade must never copy or later restore data outside the plugin sandbox.
func treeChecksum(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%d:%s:%t", len(rel), rel, d.IsDir())
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("unsupported file in plugin backup")
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		sum := sha256.New()
		_, err = io.Copy(sum, f)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		h.Write(sum.Sum(nil))
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func copyPrivate(src, dest string) error {
	st, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.IsDir() {
		if _, err = treeChecksum(src); err != nil {
			return err
		}
		if err = os.MkdirAll(dest, 0700); err != nil {
			return err
		}
		return os.CopyFS(dest, os.DirFS(src))
	}
	if !st.Mode().IsRegular() {
		return errors.New("unsupported plugin data")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0600)
}

// The application closes all plugin database connections before taking a
// snapshot. Copy the whole private directory, including SQLite sidecars.
func (m *Manager) beginUpdate(old, next *ManagedPlugin, digest string) (*updateJournal, error) {
	id := next.Manifest.Identifier
	if old == nil {
		old = &ManagedPlugin{Manifest: Manifest{Identifier: id, BeePlayerAPIVersion: next.Manifest.BeePlayerAPIVersion}, Root: next.Root}
	}
	if filepath.Clean(filepath.Dir(old.Root)) != filepath.Clean(m.dir) {
		return nil, ErrPlanChanged
	}
	if err := os.MkdirAll(m.updateDir(id), 0700); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(m.updateDir(id), "snapshot-")
	if err != nil {
		return nil, err
	}
	saved := false
	defer func() {
		if !saved {
			_ = os.RemoveAll(work)
		}
	}()
	tx := &updateJournal{ID: id, Bundle: filepath.Base(old.Root), Snapshot: filepath.Base(work), work: work,
		Version: old.Manifest.Version, Candidate: next.Manifest.Version, Digest: digest,
		API: old.Manifest.BeePlayerAPIVersion, NextAPI: next.Manifest.BeePlayerAPIVersion, Origin: next.Origin}
	m.mu.Lock()
	tx.Origin = m.origins[id]
	m.mu.Unlock()
	prior := m.updateRecord(id)
	tx.PriorSource, tx.PriorDigest, tx.PriorIdentity = prior.Source, prior.Digest, prior.InstalledDigest
	backup := filepath.Join(work, "original")
	if err = os.Mkdir(backup, 0700); err != nil {
		return nil, err
	}
	data, other := m.updateData(id, tx.API), m.updateData(id, tx.NextAPI)
	originals := map[string]string{"bundle": old.Root, "preferences": m.preferencePath(id), "data": data}
	if tx.Version == "" {
		delete(originals, "bundle")
	}
	if data != other {
		originals["alternate"] = other
	}
	// Another replacement may arrive before the pending package's first
	// activation. Preserve the last known good restore point in that case.
	previous, e := m.readUpdate(id)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if previous != nil && tx.Version != "" && previous.Version != "" && previous.Phase == "pending" {
		if err = previous.validate(); err != nil {
			return nil, err
		}
		tx.Version, tx.API = previous.Version, previous.API
		tx.Origin = previous.Origin
		tx.PriorSource, tx.PriorDigest, tx.PriorIdentity = previous.PriorSource, previous.PriorDigest, previous.PriorIdentity
		originals = map[string]string{"": filepath.Join(previous.work, "original")}
	}
	for name, path := range originals {
		if err = copyPrivate(path, filepath.Join(backup, name)); err != nil {
			return nil, err
		}
	}
	tx.Checksum, err = treeChecksum(backup)
	if err != nil {
		return nil, err
	}
	if err = tx.validate(); err != nil {
		return nil, err
	}
	if err = m.writeUpdate(tx, "switching"); err != nil {
		return nil, err
	}
	saved = true
	return tx, nil
}

func (tx *updateJournal) validate() error {
	backup := filepath.Join(tx.work, "original")
	sum, err := treeChecksum(backup)
	if err != nil {
		return err
	}
	if sum != tx.Checksum {
		return errors.New("plugin recovery snapshot changed")
	}
	if tx.Version == "" {
		if tx.Bundle != tx.ID+installedBundleSuffix {
			return ErrPlanChanged
		}
		return nil
	}
	v, err := readBundleManifest(filepath.Join(backup, "bundle"))
	if err != nil || v.Identifier != tx.ID || v.Version != tx.Version || v.BeePlayerAPIVersion != tx.API {
		return errors.New("plugin recovery manifest mismatch")
	}
	return nil
}

func (m *Manager) migrateData(tx *updateJournal) error {
	src, dest := m.updateData(tx.ID, tx.API), m.updateData(tx.ID, tx.NextAPI)
	if src == dest {
		return nil
	}
	if _, err := os.Lstat(dest); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return copyPrivate(src, dest)
}

func restorePrivate(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	ready := filepath.Join(tmp, "ready")
	if err = copyPrivate(src, ready); err != nil {
		return err
	}
	prior := filepath.Join(tmp, "prior")
	if err = os.Rename(dest, prior); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err = os.Lstat(ready); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err = os.Rename(ready, dest); err != nil {
		_ = os.Rename(prior, dest)
		return err
	}
	return nil
}

func (m *Manager) restoreUpdate(tx *updateJournal, keepGeneration bool) error {
	if m.withdrawn(tx.ID, tx.PriorDigest) {
		return ErrPackageMismatch
	}
	if err := tx.validate(); err != nil {
		return err
	}
	root := filepath.Join(m.dir, tx.Bundle)
	if installed, e := readBundleManifest(root); e == nil && installed.Identifier != tx.ID {
		return ErrPlanChanged
	}
	if err := m.writeUpdate(tx, "restoring"); err != nil {
		return err
	}
	original := filepath.Join(tx.work, "original")
	if !keepGeneration {
		data, other := m.updateData(tx.ID, tx.API), m.updateData(tx.ID, tx.NextAPI)
		if err := restorePrivate(filepath.Join(original, "data"), data); err != nil {
			return err
		}
		if data != other {
			if err := restorePrivate(filepath.Join(original, "alternate"), other); err != nil {
				return err
			}
		}
		if err := restorePrivate(filepath.Join(original, "preferences"), m.preferencePath(tx.ID)); err != nil {
			return err
		}
	}
	if err := restorePrivate(filepath.Join(original, "bundle"), root); err != nil {
		return err
	}
	if err := m.restoreMetadata(tx); err != nil {
		return err
	}
	return m.finishUpdate(tx, "restored")
}

// A rollback must not turn a local package into a trusted store install.
// Restore provenance, keeping recorded failed digests.
func (m *Manager) restoreMetadata(tx *updateJournal) error {
	id := tx.ID
	m.mu.Lock()
	var err error
	if tx.Origin != m.origins[id] {
		err = m.setInstallOriginLocked(id, tx.Origin, true)
	}
	if tx.Version == "" {
		delete(m.plugins, id)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	record := m.updateRecord(id)
	if record.Source == tx.PriorSource && record.Digest == tx.PriorDigest && record.InstalledDigest == tx.PriorIdentity {
		return nil
	}
	return m.changeRecord(id, func(r *updateRecord) {
		r.Source, r.Digest, r.InstalledDigest = tx.PriorSource, tx.PriorDigest, tx.PriorIdentity
	})
}

func (m *Manager) recoveryFailure(id string, err error) {
	m.mu.Lock()
	key := "recovery-" + id
	m.issues[key] = discoveryProblem{DiscoveryIssue: DiscoveryIssue{key, id, "ERR_RECOVERY_FAILED", "Restore failed. Backup retained."}}
	if p := m.plugins[id]; p != nil && !p.Builtin {
		p.State = StateFaulted
	}
	m.mu.Unlock()
	m.report(id, "recovery", err)
}

// recoverUpdates runs before discovery. A pending lazy candidate
// has not crashed. Only interrupted file switches and activations are undone.
func (m *Manager) recoverUpdates() {
	entries, err := os.ReadDir(filepath.Join(m.dir, ".rollback"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.report("", "recovery", err)
		return
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !identifierPattern.MatchString(id) {
			continue
		}
		tx, err := m.readUpdate(id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			switch tx.Phase {
			case "verified", "restored":
				continue
			case "pending":
				err = tx.validate()
			case "switching", "restoring", "activating":
				err = m.restoreUpdate(tx, false)
				if err == nil {
					m.recordFailedUpdate(id, tx.Digest)
				}
			default:
				err = errors.New("unknown plugin update phase")
			}
		}
		if err != nil {
			m.recoveryFailure(id, err)
		}
	}
}

func (m *Manager) abortUpdate(tx *updateJournal, keepGeneration, restart bool) error {
	id := tx.ID
	if !keepGeneration {
		_ = m.stopPlugin(id)
	}
	if err := m.restoreUpdate(tx, keepGeneration); err != nil {
		if keepGeneration {
			_ = m.stopPlugin(id)
		}
		m.recoveryFailure(id, err)
		return err
	}
	if keepGeneration || tx.Version == "" {
		return nil
	}
	root := filepath.Join(m.dir, tx.Bundle)
	v, err := readBundleManifest(root)
	if err != nil {
		return err
	}
	restored := m.managed(v, root, false)
	h := m.HostProfile()
	m.mu.Lock()
	restored.Compatibility = m.checkCompatibilityLocked(v, h, false)
	if p := m.plugins[id]; p != nil {
		restored.hosts = maps.Clone(p.hosts)
		restored.generation = p.generation + 1
	}
	restored.Origin = tx.Origin
	m.plugins[id] = restored
	m.mu.Unlock()
	if restart {
		return m.activate(id, false)
	}
	return nil
}

func (m *Manager) pendingUpdate(id string) *updateJournal {
	p := m.Plugin(id)
	if p == nil || p.Builtin || p.Development || p.IsExternal {
		return nil
	}
	tx, err := m.readUpdate(id)
	if err != nil || tx.Phase != "pending" && tx.Phase != "activating" || tx.Candidate != p.Manifest.Version || tx.Bundle != filepath.Base(p.Root) {
		return nil
	}
	return tx
}

func (m *Manager) settlePending(id string, activation error) error {
	tx := m.pendingUpdate(id)
	if tx == nil {
		return activation
	}
	if activation != nil {
		m.recordFailedUpdate(id, tx.Digest)
		return errors.Join(activation, m.abortUpdate(tx, false, true))
	}
	if m.Active(id) {
		if err := m.finishUpdate(tx, "verified"); err != nil {
			return errors.Join(err, m.abortUpdate(tx, false, true))
		}
	}
	return nil
}

func (m *Manager) RestoredVersion(id string) string {
	tx, err := m.readUpdate(id)
	if err == nil && tx.Phase == "restored" {
		return tx.Version
	}
	return ""
}
