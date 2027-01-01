package plugin

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// ApplyOptions binds an approval to both the package that was inspected and
// the generation it would replace.
type ApplyOptions struct {
	plan                                *InstallPlan
	Approved                            bool
	ResetOptionalPermissions            bool
	ExpectedID, ExpectedVersion, Digest string
	InstalledVersion, InstalledDigest   string
	Validate                            func() bool
}

func (m *Manager) InstalledDigest(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.installedDigestLocked(id)
}

func (m *Manager) installedDigestLocked(id string) string {
	p := m.plugins[id]
	if p == nil {
		return "absent"
	}
	h := sha256.New()
	_ = json.NewEncoder(h).Encode([]any{p.Manifest, p.Root, p.EffectiveOrigin(), p.generation, p.revision, m.grantedPermissionsLocked(id)})
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Copy first. Opening a path a second time after checking its digest would
// let a changed download inherit approval for a different package.
func (m *Manager) stageVerified(archive string, opts ApplyOptions) (string, Manifest, string, func(), error) {
	src, err := os.Open(archive)
	if err != nil {
		return "", Manifest{}, "", nil, err
	}
	defer src.Close()
	f, err := os.CreateTemp(m.dir, ".review-*"+filepath.Ext(archive))
	if err != nil {
		return "", Manifest{}, "", nil, err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, f), io.LimitReader(src, maxPackageSize+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return "", Manifest{}, "", nil, err
	}
	sum := fmt.Sprintf("%x", h.Sum(nil))
	if n > maxPackageSize || opts.Digest != "" && !strings.EqualFold(opts.Digest, sum) {
		return "", Manifest{}, "", nil, ErrPackageMismatch
	}
	root, v, cleanup, err := stagePlugin(f.Name(), m.dir)
	if err != nil {
		return "", Manifest{}, "", nil, err
	}
	if opts.ExpectedID != "" && opts.ExpectedID != v.Identifier || opts.ExpectedVersion != "" && opts.ExpectedVersion != v.Version {
		cleanup()
		return "", Manifest{}, "", nil, ErrPackageMismatch
	}
	if _, err = readReplacement(root, v); err != nil {
		cleanup()
		return "", Manifest{}, "", nil, fmt.Errorf("%s: %w", ERR_MANIFEST_INVALID, err)
	}
	return root, v, sum, cleanup, nil
}

// InstallOrUpgradePackage installs an archive, allowing interactive permission review.
func (m *Manager) InstallOrUpgradePackage(archive string) (*ManagedPlugin, bool, error) {
	return m.installOrUpgradePackage(archive, "", "")
}

func (m *Manager) installOrUpgradePackage(archive, migrationID, fromVersion string) (*ManagedPlugin, bool, error) {
	opts := ApplyOptions{ExpectedID: migrationID, InstalledVersion: fromVersion}
	return m.applyPackage(archive, opts, migrationID != "", true)
}

func (m *Manager) ApplyPackage(archive string, opts ApplyOptions) (*ManagedPlugin, bool, error) {
	return m.applyPackage(archive, opts, false, false)
}

func (m *Manager) applyPackage(archive string, opts ApplyOptions, migrating, interactive bool) (*ManagedPlugin, bool, error) {
	if opts.Approved && (opts.Digest == "" || opts.InstalledDigest == "") {
		return nil, false, ErrPlanChanged
	}
	content, v, digest, cleanup, err := m.stageVerified(archive, opts)
	if err != nil {
		return nil, false, err
	}
	defer cleanup()
	id := v.Identifier
	m.mu.Lock()
	old := m.plugins[id]
	review := m.opts.ReviewPermissions
	prior := m.installedDigestLocked(id)
	m.mu.Unlock()
	if opts.InstalledDigest != "" && opts.InstalledDigest != prior || opts.InstalledVersion != "" && (old == nil || old.Manifest.Version != opts.InstalledVersion) {
		return nil, false, ErrPlanChanged
	}
	if old != nil && IsNewerVersion(old.Manifest.Version, v.Version) {
		return nil, false, ErrDowngrade
	}
	if old != nil && !opts.Approved && NeedsUpdateApproval(old.Manifest, v) {
		if err = m.CheckCompatibility(v).activationError(); err != nil {
			return nil, false, err
		}
		if !interactive || migrating || review == nil || !review(id, UpdatePermissionDiff(old.Manifest, v)) {
			return nil, false, fmt.Errorf("%s: %w", ERR_PERMISSION_MISSING, ErrApprovalRequired)
		}
	}
	h := m.HostProfile()
	m.activationMu.Lock()
	defer m.activationMu.Unlock()
	if m.withdrawn(id, digest) {
		return nil, false, ErrPackageMismatch
	}
	if opts.Validate != nil && !opts.Validate() {
		return nil, false, ErrPlanChanged
	}
	m.mu.Lock()
	if m.closed || m.SafeMode || m.plugins[id] != old || prior != m.installedDigestLocked(id) {
		m.mu.Unlock()
		return nil, false, ErrPlanChanged
	}
	if migrating && (old == nil || old.Available() || !IsNewerVersion(v.Version, old.Manifest.Version)) {
		m.mu.Unlock()
		return nil, false, errors.New("bundled migration does not match the installed plugin")
	}
	if old != nil && (old.Builtin || old.Development || old.IsExternal || old.stopping || len(old.starting) > 0) {
		m.mu.Unlock()
		return nil, false, errors.New("cannot replace a built-in, linked or busy plugin")
	}
	report := m.checkCompatibilityLocked(v, h, true)
	if err = report.activationError(); err != nil {
		m.mu.Unlock()
		return nil, false, err
	}
	dest := filepath.Join(m.dir, id+installedBundleSuffix)
	if old != nil {
		dest = old.Root
	}
	next := m.managed(v, dest, false)
	next.Compatibility = report
	if old != nil {
		next.hosts = maps.Clone(old.hosts)
		next.generation = old.generation + 1
		next.Origin = old.Origin
	}
	next.resetGrants = opts.ResetOptionalPermissions || old != nil && old.Manifest.GHRepo != v.GHRepo
	granted := m.grantedPermissionsLocked(id)
	if next.resetGrants {
		granted = nil
	}
	effective := v.EffectiveContributions(h, granted)
	if old != nil && old.Available() && effective.lazy() {
		if err = m.checkBindingsLocked(next); err != nil {
			m.mu.Unlock()
			return nil, false, err
		}
	}
	sideBySide := old != nil && old.Available() && old.State == StateActive && !effective.lazy() && canFork(old.Manifest) && canFork(v)
	m.mu.Unlock()

	if old == nil {
		if err = m.addPackage(content, next, digest); err != nil {
			return nil, false, err
		}
	} else {
		if err = m.replacePackage(content, old, next, digest, sideBySide, migrating); err != nil {
			return nil, false, err
		}
	}
	if opts.plan != nil {
		if err := opts.plan.saveInstallation(dest); err != nil {
			return m.Plugin(id), old != nil, err
		}
	}
	m.recheckBlocked(id)
	m.Record(DiagRecord{PluginID: id, PluginVersion: v.Version, Instance: "host", Source: "lifecycle", Msg: "Plugin installed"})
	return m.Plugin(id), old != nil, nil
}

func (m *Manager) addPackage(content string, next *ManagedPlugin, digest string) error {
	id := next.Manifest.Identifier
	if _, err := os.Lstat(next.Root); !errors.Is(err, os.ErrNotExist) {
		return errors.New("plugin destination already exists")
	}
	// A failed reinstall must preserve data left behind by an uninstall.
	tx, err := m.beginUpdate(nil, next, digest)
	if err != nil {
		return err
	}
	if err = os.Rename(content, next.Root); err != nil {
		_ = os.RemoveAll(m.updateDir(id))
		return err
	}
	m.mu.Lock()
	if m.closed {
		err = ErrPlanChanged
	} else {
		m.plugins[id] = next
		err = m.forgetGrantsLocked(id)
	}
	m.mu.Unlock()
	if err == nil {
		err = m.finishUpdate(tx, "pending")
	}
	if err == nil {
		err = m.activate(id, false)
	}
	if err == nil {
		return nil
	}
	if latest, e := m.readUpdate(id); e == nil && latest.Phase != "restored" {
		return errors.Join(err, m.abortUpdate(latest, false, false))
	}
	return err
}

// A private database, filesystem handles and exclusive service registrations
// need quiescence. Pure JS, state and preferences support a staged generation.
func canFork(v Manifest) bool {
	return v.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && !v.HasPermission(PermissionStorageDB) && !v.HasPermission(PermissionFileSystem) && !v.HasPermission(PermissionBeePlayerSource)
}

func (m *Manager) replacePackage(content string, old, next *ManagedPlugin, digest string, sideBySide, migrating bool) error {
	id := next.Manifest.Identifier
	m.mu.Lock()
	running := old.Available()
	m.mu.Unlock()
	if running && !sideBySide {
		if err := m.stopPlugin(id); err != nil {
			return errors.Join(err, m.activate(id, false))
		}
	}
	tx, err := m.beginUpdate(old, next, digest)
	if err != nil {
		if running && !sideBySide {
			err = errors.Join(err, m.activate(id, false))
		}
		return err
	}
	// The durable journal now owns the rollback point. Recovery remains
	// possible even if the process exits between the two renames.
	if err = os.Rename(old.Root, filepath.Join(tx.work, "replaced")); err == nil {
		err = os.Rename(content, next.Root)
	}
	if err == nil {
		err = m.migrateData(tx)
	}
	if err != nil {
		return errors.Join(err, m.abortUpdate(tx, sideBySide, running))
	}
	if sideBySide {
		files, e := reloadFingerprint(next.Root, next.Manifest)
		if e == nil {
			e = m.hotReload(id, ReloadManifest, next, nil, &reloadConsent{m.InstalledDigest(id), files})
		}
		if e != nil {
			m.recordFailedUpdate(id, digest)
			return errors.Join(e, m.abortUpdate(tx, true, false))
		}
		if err = m.finishUpdate(tx, "verified"); err != nil {
			return errors.Join(err, m.abortUpdate(tx, false, running))
		}
		return nil
	}

	m.mu.Lock()
	if next.resetGrants {
		if err = m.forgetGrantsLocked(id); err != nil {
			m.mu.Unlock()
			return errors.Join(err, m.abortUpdate(tx, false, running))
		}
		next.resetGrants = false
	}
	m.plugins[id] = next
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return errors.Join(ErrPlanChanged, m.abortUpdate(tx, false, false))
	}
	if err = m.finishUpdate(tx, "pending"); err != nil {
		return errors.Join(err, m.abortUpdate(tx, false, running))
	}
	if migrating {
		return nil
	}
	return m.activate(id, false)
}
