package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// InstallPlan owns the reviewed archive until Close or transfer to the
// idle queue. Every approval is scoped to one package and one installation.
type InstallPlan struct {
	Manifest                       Manifest
	SHA256                         string
	Compatibility                  CompatibilityReport
	LostFeatures                   []string
	FeaturesKnown                  bool
	AddedPermissions, AddedDomains []string
	Dependencies                   []Manifest
	NeedsApproval                  bool

	preview                                          *PackagePreview
	manager                                          *Manager
	store                                            StoreClient
	entry                                            StoreEntry
	archive, localPath                               string
	installedVersion, installedDigest, installedTree string
	sourceChanged                                    bool
	children                                         []*InstallPlan
	approved, automatic                              bool
}

func (p *InstallPlan) Close() {
	if p == nil {
		return
	}
	if p.archive != "" {
		_ = os.Remove(p.archive)
		p.archive = ""
	}
	for _, c := range p.children {
		c.Close()
	}
	p.children = nil
}

func PrepareLocal(path string, m *Manager) (*InstallPlan, error) {
	if !strings.EqualFold(filepath.Ext(path), PackageExtension) {
		return nil, ErrPackageMismatch
	}
	p, err := (StoreClient{}).planArchive(context.Background(), path, StoreEntry{}, m)
	if err == nil {
		p.localPath = path
	}
	return p, err
}

func (s StoreClient) planArchive(ctx context.Context, path string, e StoreEntry, m *Manager) (*InstallPlan, error) {
	if m == nil {
		return nil, errors.New("plugin manager unavailable")
	}
	m.updates.mu.Lock()
	_, policyErr := m.updateRecordsLocked()
	m.updates.mu.Unlock()
	if policyErr != nil {
		return nil, policyErr
	}
	src, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	f, err := os.CreateTemp("", "beeplayer-review-*"+PackageExtension)
	if err != nil {
		return nil, err
	}
	p := &InstallPlan{archive: f.Name(), manager: m, store: s, entry: e}
	complete := false
	defer func() {
		if !complete {
			p.Close()
		}
	}()
	n, err := io.Copy(f, io.LimitReader(src, maxPackageSize+1))
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return nil, err
	}
	if n > maxPackageSize {
		return nil, ErrPackageMismatch
	}
	preview, err := InspectPackage(p.archive)
	if err != nil {
		return nil, err
	}
	p.preview = preview
	v := preview.Manifest
	if m.withdrawn(v.Identifier, preview.SHA256) || e.ID != "" && v.Identifier != e.ID || e.Version != "" && v.Version != e.Version ||
		e.SHA256 != "" && !strings.EqualFold(e.SHA256, preview.SHA256) || e.blocked() {
		return nil, ErrPackageMismatch
	}
	if e.Manifest != nil {
		advertised, adErr := json.Marshal(e.Manifest)
		actual, parseErr := json.Marshal(v)
		if adErr != nil || parseErr != nil || string(advertised) != string(actual) {
			return nil, ErrPackageMismatch
		}
	}
	p.Manifest, p.SHA256 = v, preview.SHA256
	id := v.Identifier
	if current := m.Plugin(id); current != nil && (current.Builtin || current.IsExternal || current.Development) {
		return nil, ErrPlanChanged
	}
	p.installedDigest = m.InstalledDigest(id)
	p.Compatibility = m.CheckInstallCompatibility(v)
	var previous Manifest
	p.FeaturesKnown = true
	if current := m.Plugin(id); current != nil {
		previous = current.Manifest
		p.installedVersion = previous.Version
		p.installedTree, err = treeChecksum(current.Root)
		if err != nil {
			return nil, err
		}
		p.sourceChanged = (e.URL == "" && e.Bundle == "") != (current.EffectiveOrigin() == OriginLocal) ||
			current.EffectiveOrigin() == OriginStore && (e.sourceID() == "" || m.updateRecord(id).Source != e.sourceID()) ||
			previous.GHRepo != v.GHRepo
		p.LostFeatures, p.FeaturesKnown = p.featureChanges(previous)
		p.NeedsApproval = len(p.LostFeatures) > 0 || (previous.Features != nil && !p.FeaturesKnown) || !IsNewerVersion(v.Version, previous.Version)
		if p.sourceChanged {
			p.NeedsApproval = true
		}
	}
	diff := UpdatePermissionDiff(previous, v)
	p.AddedPermissions, p.AddedDomains = diff.Added, diff.AddedDomains
	p.NeedsApproval = p.NeedsApproval || len(p.AddedPermissions)+len(p.AddedDomains) > 0
	if p.installedDigest != m.InstalledDigest(id) {
		return nil, ErrPlanChanged
	}
	complete = true
	return p, nil
}

func (s StoreClient) prepareOne(ctx context.Context, e StoreEntry, m *Manager) (*InstallPlan, error) {
	if e.blocked() {
		return nil, ErrPackageMismatch
	}
	var plan *InstallPlan
	read := func(archive string) error {
		var err error
		plan, err = s.planArchive(ctx, archive, e, m)
		return err
	}
	if e.Bundle != "" {
		_, err := s.withBundledPackage(ctx, e.ID, m, func(path string) (*ManagedPlugin, error) { return nil, read(path) })
		return plan, err
	}
	_, err := s.install(ctx, e.URL, func(path string) (string, error) { return "", read(path) })
	return plan, err
}

// Prepare resolves only missing dependencies from this trusted catalog.
// Incompatible installed dependencies require a separate decision.
func (s StoreClient) Prepare(ctx context.Context, e StoreEntry, m *Manager) (*InstallPlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e, _ = s.Recommend(e, m)
	p, err := s.prepareOne(ctx, e, m)
	if err != nil {
		return nil, err
	}
	if !e.trusted() || !slices.ContainsFunc(p.Compatibility.Issues, func(i CompatibilityIssue) bool { return i.Code == "ERR_DEPENDENCY_MISSING" }) {
		return p, nil
	}
	entries, err := s.FetchFor(ctx, m)
	if err != nil {
		p.Close()
		return nil, err
	}
	planned := map[string]Manifest{p.Manifest.Identifier: p.Manifest}
	var collect func(Manifest) error
	collect = func(parent Manifest) error {
		for _, id := range slices.Sorted(maps.Keys(parent.Dependencies)) {
			if _, ok := planned[id]; ok || m.Plugin(id) != nil {
				continue
			}
			for _, item := range entries {
				if item.ID != id {
					continue
				}
				for _, candidate := range item.candidates() {
					if !candidate.trusted() || candidate.blocked() || candidate.Manifest == nil || !versionMatches(candidate.Version, parent.Dependencies[id]) || !usable(Evaluate(*candidate.Manifest, m.HostProfile())) {
						continue
					}
					if len(planned) > 64 {
						return errors.New("too many plugin dependencies")
					}
					dep, err := s.prepareOne(ctx, candidate, m)
					if err != nil {
						return err
					}
					planned[id] = dep.Manifest
					if err = collect(dep.Manifest); err != nil {
						dep.Close()
						return err
					}
					p.Dependencies = append(p.Dependencies, dep.Manifest)
					p.children = append(p.children, dep)
					p.NeedsApproval = true
					break
				}
				break
			}
		}
		return nil
	}
	if err = collect(p.Manifest); err != nil {
		p.Close()
		return nil, err
	}
	p.Compatibility = m.CheckCompatibilityWith(p.Manifest, planned)
	return p, nil
}

func (p *InstallPlan) Apply(ctx context.Context, approved bool) (*ManagedPlugin, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if p.archive == "" {
		return nil, false, ErrPlanChanged
	}
	if err := p.Compatibility.activationError(); err != nil {
		return nil, false, err
	}
	if p.NeedsApproval && !approved {
		return nil, false, ErrApprovalRequired
	}
	p.approved = approved
	if p.installedVersion != "" && p.manager.Busy() {
		return nil, false, p.manager.enqueue(p)
	}
	return p.commit(ctx)
}

func (p *InstallPlan) featureChanges(old Manifest) ([]string, bool) {
	next := p.Manifest
	// A source change revokes all inherited optional grants. Compute old
	// features with the old grants, and new features without them.
	if p.sourceChanged {
		next.OptionalPermissions = nil
	}
	return LostFeatures(old, next, p.manager.HostProfile(), p.manager.GrantedPermissions(old.Identifier))
}

func (p *InstallPlan) revalidate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.localPath != "" {
		if d, err := packageSHA256(p.localPath); err != nil || d != p.SHA256 {
			return ErrPackageMismatch
		}
	}
	if p.manager.InstalledDigest(p.Manifest.Identifier) != p.installedDigest {
		return ErrPlanChanged
	}
	if p.installedVersion != "" {
		old := p.manager.Plugin(p.Manifest.Identifier)
		if old == nil {
			return ErrPlanChanged
		}
		tree, err := treeChecksum(old.Root)
		if err != nil || tree != p.installedTree || p.automatic && tree != p.manager.updateRecord(p.Manifest.Identifier).InstalledDigest {
			return ErrPlanChanged
		}
	}
	if p.entry.catalog != "" && p.entry.selected {
		entries, err := p.store.FetchFor(ctx, p.manager)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.ID != p.entry.ID || e.catalog != p.entry.catalog {
				continue
			}
			for _, r := range e.Releases {
				if r.Version == p.Manifest.Version && strings.EqualFold(r.SHA256, p.SHA256) && r.URL == p.entry.URL && !e.Release(r).blocked() && (!p.automatic || e.Official && (r.Channel == "" || r.Channel == "stable")) {
					return nil
				}
			}
		}
		return ErrPackageMismatch
	}
	return nil
}

func (p *InstallPlan) commit(ctx context.Context) (*ManagedPlugin, bool, error) {
	if err := p.revalidate(ctx); err != nil {
		return nil, false, err
	}
	m := p.manager
	var installed []*ManagedPlugin
	undo := func(err error) error {
		for i := len(installed) - 1; i >= 0; i-- {
			dep := installed[i]
			if now := m.Plugin(dep.Manifest.Identifier); now != nil && now.Root == dep.Root && now.Manifest.Version == dep.Manifest.Version {
				err = errors.Join(err, m.Uninstall(dep.Manifest.Identifier))
			}
		}
		return err
	}
	for _, c := range p.children {
		c.approved = p.approved
		dep, _, err := c.commit(ctx)
		if err != nil {
			return nil, false, undo(err)
		}
		installed = append(installed, dep)
	}
	id := p.Manifest.Identifier
	result, upgraded, err := m.ApplyPackage(p.archive, ApplyOptions{
		plan:     p,
		Approved: p.approved, ExpectedID: id, ExpectedVersion: p.Manifest.Version, Digest: p.SHA256,
		InstalledVersion: p.installedVersion, InstalledDigest: p.installedDigest, ResetOptionalPermissions: p.sourceChanged,
		Validate: func() bool {
			if ctx.Err() != nil || p.installedVersion != "" && m.Busy() {
				return false
			}
			if p.installedVersion != "" {
				old := m.Plugin(id)
				if old == nil {
					return false
				}
				lost, known := p.featureChanges(old.Manifest)
				if known != p.FeaturesKnown || !slices.Equal(lost, p.LostFeatures) {
					return false
				}
			}
			return !p.automatic || m.autoEligible(p.entry)
		},
	})
	if err != nil && result == nil {
		return nil, upgraded, undo(err)
	}
	return result, upgraded, err
}

// Called under activationMu so an overlapping replacement cannot inherit the
// previous install's trusted source metadata.
func (p *InstallPlan) saveInstallation(root string) error {
	id, m := p.Manifest.Identifier, p.manager
	origin := OriginStore
	if p.localPath != "" {
		origin = OriginLocal
	}
	if err := m.setInstallOrigin(id, origin); err != nil {
		return err
	}
	identity := ""
	if p.entry.trusted() {
		var err error
		identity, err = treeChecksum(root)
		if err != nil {
			return err
		}
	}
	return m.changeRecord(id, func(r *updateRecord) {
		r.Digest, r.Source, r.InstalledDigest = p.SHA256, p.entry.sourceID(), identity
	})
}
