package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

const maxPackageSize = 256 << 20

const (
	PackageExtension      = ".beeplugin"
	DevelopmentLinkSuffix = ".beeplugin-dev"
	installedBundleSuffix = ".beeplugin"
)

// PackPlugin writes a .beeplugin ZIP archive. Symlinks and
// special files are rejected so the package cannot capture outside files.
func PackPlugin(srcDir, outPath string) (err error) {
	if !strings.EqualFold(filepath.Ext(outPath), PackageExtension) {
		return fmt.Errorf("plugin package filename must end in %s", PackageExtension)
	}
	src, err := filepath.Abs(srcDir)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(outPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(src, out)
	if err != nil {
		return err
	}
	if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return fmt.Errorf("package output must be outside source")
	}
	if stat, e := os.Lstat(src); e != nil || !stat.IsDir() {
		return fmt.Errorf("source must be a plugin directory")
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	if stat, e := root.Lstat("Info.json"); e != nil || !stat.Mode().IsRegular() {
		return fmt.Errorf("invalid plugin manifest file")
	}
	info, err := root.Open("Info.json")
	if err != nil {
		return err
	}
	_, err = ParseManifest(info)
	_ = info.Close()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(out)
		}
	}()
	remaining := int64(maxPackageSize)
	z := zip.NewWriter(f)
	err = filepath.WalkDir(src, func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == src {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink in plugin: %s", name)
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("unsupported file: %s", name)
		}
		rel, e := filepath.Rel(src, name)
		if e != nil {
			return e
		}
		if info.IsDir() {
			return nil
		}
		if strings.ContainsAny(filepath.ToSlash(rel), ":\\") {
			return fmt.Errorf("invalid package path %q", rel)
		}
		if info.Size() > remaining {
			return fmt.Errorf("package too large")
		}
		w, e := z.Create(filepath.ToSlash(rel))
		if e != nil {
			return e
		}
		in, e := root.Open(rel)
		if e != nil {
			return e
		}
		n, e := io.Copy(w, io.LimitReader(in, remaining+1))
		remaining -= n
		if remaining < 0 {
			e = fmt.Errorf("package too large")
		}
		closeErr := in.Close()
		if e != nil {
			return e
		}
		return closeErr
	})
	zerr := z.Close()
	ferr := f.Close()
	if err != nil {
		return err
	}
	if zerr != nil {
		return zerr
	}
	return ferr
}

var githubInstallRepo = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

// Install downloads a plugin from a GitHub repository or direct archive URL.
// The archive is validated and installed without starting the plugin.
func (s StoreClient) Install(ctx context.Context, input, pluginsDir string) (string, error) {
	if pluginsDir == "" {
		return "", fmt.Errorf("plugins directory is not configured")
	}
	return s.install(ctx, input, func(archive string) (string, error) {
		return InstallPlugin(archive, pluginsDir)
	})
}

// InstallManaged installs and enables a new downloaded plugin. If activation
// fails, it returns the installed plugin along with the error.
func (s StoreClient) InstallManaged(ctx context.Context, input string, manager *Manager) (*ManagedPlugin, error) {
	if manager == nil {
		return nil, errors.New("plugin manager unavailable")
	}
	var installed *ManagedPlugin
	_, err := s.install(ctx, input, func(archive string) (string, error) {
		manager.activationMu.Lock()
		defer manager.activationMu.Unlock()

		p, err := manager.InstallPackage(archive)
		if err != nil {
			return "", err
		}
		id := p.Manifest.Identifier
		err = manager.activate(id, false, true)
		installed = manager.Plugin(id)
		return p.Root, err
	})
	return installed, err
}

// InstallOrUpgradeManaged downloads a plugin from a GitHub repository or direct
// archive URL, installs or atomically upgrades it in the running manager, and
// activates it when enable is true.
func (s StoreClient) InstallOrUpgradeManaged(ctx context.Context, input string, manager *Manager, enable bool) (*ManagedPlugin, bool, error) {
	if manager == nil {
		return nil, false, errors.New("plugin manager unavailable")
	}
	var (
		installed *ManagedPlugin
		upgraded  bool
	)
	_, err := s.install(ctx, input, func(archive string) (string, error) {
		if !enable && manager.Plugin(manifestIDFromArchive(archive)) == nil {
			p, e := manager.InstallPackage(archive)
			if e != nil {
				return "", e
			}
			installed = p
			return p.Root, nil
		}
		p, up, e := manager.InstallOrUpgradePackage(archive)
		if p != nil {
			installed = p
			upgraded = up
		}
		if e != nil {
			return "", e
		}
		if !enable && p != nil && p.Enabled {
			if de := manager.Disable(p.Manifest.Identifier); de != nil {
				return "", de
			}
			installed = manager.Plugin(p.Manifest.Identifier)
		}
		return p.Root, nil
	})
	return installed, upgraded, err
}

func manifestIDFromArchive(archive string) string {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return ""
	}
	defer z.Close()
	for _, f := range z.File {
		base := path.Base(f.Name)
		if base != "Info.json" || f.FileInfo().IsDir() {
			continue
		}
		if strings.Count(strings.Trim(f.Name, "/"), "/") > 1 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		m, err := ParseManifest(rc)
		_ = rc.Close()
		if err == nil {
			return m.Identifier
		}
	}
	return ""
}

// InstallBundled installs a package shipped with the plugin store.
func (s StoreClient) InstallBundled(ctx context.Context, id string, m *Manager) (*ManagedPlugin, error) {
	installed, _, err := s.InstallOrUpgradeBundled(ctx, id, m, true)
	return installed, err
}

// InstallOrUpgradeBundled installs or upgrades a bundled store package and
// optionally leaves it disabled when enable is false.
func (s StoreClient) InstallOrUpgradeBundled(ctx context.Context, id string, m *Manager, enable bool) (*ManagedPlugin, bool, error) {
	var upgraded bool
	installed, err := s.withBundledPackage(ctx, id, m, func(archive string) (*ManagedPlugin, error) {
		if !enable && m.Plugin(id) == nil {
			return m.InstallPackage(archive)
		}
		p, up, e := m.InstallOrUpgradePackage(archive)
		upgraded = up
		if e != nil {
			return p, e
		}
		if !enable && p != nil && p.Enabled {
			if de := m.Disable(p.Manifest.Identifier); de != nil {
				return p, de
			}
			return m.Plugin(p.Manifest.Identifier), nil
		}
		return p, nil
	})
	return installed, upgraded, err
}

// MigrateBuiltin converts an installed legacy tool once, after RestoreEnabled.
// Keep a migration record so uninstalling the plugin also survives a restart.
func (s StoreClient) MigrateBuiltin(ctx context.Context, id string, m *Manager) error {
	if m == nil {
		return fs.ErrNotExist
	}
	m.mu.Lock()
	pref, known := m.builtinPrefs[id]
	skip := m.SafeMode || pref.Migrated
	m.mu.Unlock()
	if skip {
		return nil
	}
	if !known {
		pref = builtinPreference{Installed: true, Enabled: true}
	}
	if m.Plugin(id) == nil {
		if _, err := s.withBundledPackage(ctx, id, m, m.InstallPackage); err != nil {
			return err
		}
		if pref.Enabled {
			if err := m.Enable(id); err != nil {
				return err
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	pref.Migrated = true
	return m.saveBuiltinPreferenceLocked(id, pref)
}

// MigrateBundled replaces a known legacy version with its bundled update before
// RestoreEnabled reads the user's activation preferences.
func (s StoreClient) MigrateBundled(ctx context.Context, id, fromVersion string, m *Manager) error {
	if m == nil {
		return fs.ErrNotExist
	}
	old := m.Plugin(id)
	if old == nil || old.IsExternal || old.Development || old.Manifest.Version != fromVersion {
		return nil
	}
	_, err := s.withBundledPackage(ctx, id, m, func(archive string) (*ManagedPlugin, error) {
		installed, _, err := m.installOrUpgradePackage(archive, id, fromVersion)
		return installed, err
	})
	return err
}

func (s StoreClient) withBundledPackage(ctx context.Context, id string, m *Manager, install func(string) (*ManagedPlugin, error)) (*ManagedPlugin, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.BundledPackages == nil || m == nil {
		return nil, fs.ErrNotExist
	}
	for _, entry := range s.BundledEntries {
		if entry.ID != id || !fs.ValidPath(entry.Bundle) {
			continue
		}
		data, err := fs.ReadFile(s.BundledPackages, entry.Bundle)
		if err != nil {
			return nil, err
		}
		file, err := os.CreateTemp("", "beeplayer-store-*"+PackageExtension)
		if err != nil {
			return nil, err
		}
		defer os.Remove(file.Name())
		_, err = file.Write(data)
		if err = errors.Join(err, file.Close()); err != nil {
			return nil, err
		}
		return install(file.Name())
	}
	return nil, fs.ErrNotExist
}

func (s StoreClient) install(ctx context.Context, input string, install func(string) (string, error)) (string, error) {
	input = strings.TrimSpace(input)
	repo := strings.Trim(input, "/")
	u, err := url.Parse(input)
	if err != nil {
		return "", fmt.Errorf("invalid plugin URL: %w", err)
	}
	if u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") {
		repo = strings.Trim(u.Path, "/")
	}
	if githubInstallRepo.MatchString(repo) && path.Clean(repo) == repo {
		archive, err := s.releaseArchive(ctx, repo)
		if err != nil {
			return "", err
		}
		if archive == "" {
			archive = "https://github.com/" + repo + "/archive/HEAD.zip"
		}
		return s.installDownload(ctx, archive, install)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", fmt.Errorf("enter a GitHub repository (owner/repo) or an HTTP(S) plugin archive URL")
	}
	if strings.EqualFold(path.Ext(u.Path), compat.LegacyArchiveExtension) {
		return "", fmt.Errorf("This plugin archive format is no longer supported")
	}
	return s.installDownload(ctx, u.String(), install)
}

func (s StoreClient) releaseArchive(ctx context.Context, repo string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "BeePlayer")
	resp, err := s.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusForbidden, http.StatusTooManyRequests:
		// A public repository can have a source archive even if it has
		// no release, or the API limit for anonymous requests was reached.
		return "", nil
	case http.StatusOK:
	default:
		return "", fmt.Errorf("find plugin release: HTTP %s", resp.Status)
	}
	var release struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&release); err != nil {
		return "", fmt.Errorf("read plugin release: %w", err)
	}
	for _, asset := range release.Assets {
		if strings.EqualFold(path.Ext(asset.Name), PackageExtension) {
			u, err := url.Parse(asset.URL)
			if err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") && u.User == nil {
				return u.String(), nil
			}
		}
	}
	return "", nil
}

func (s StoreClient) installDownload(ctx context.Context, archive string, install func(string) (string, error)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archive, nil)
	if err != nil {
		return "", err
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download plugin: HTTP %s", resp.Status)
	}
	tmp, err := os.CreateTemp("", "beeplayer-plugin-*"+PackageExtension)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	const maxDownload = 128 << 20
	size, err := io.Copy(tmp, io.LimitReader(resp.Body, maxDownload+1))
	closeErr := tmp.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if size > maxDownload {
		return "", fmt.Errorf("plugin download too large")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return install(tmp.Name())
}

// PackagePreview holds validated metadata extracted from a local .beeplugin
// archive without extracting or installing it.
type PackagePreview struct {
	ArchivePath string
	Manifest    Manifest
	icon        image.Image
	localizer   *Localizer
	contentDir  string
}

// Text resolves a $t:key manifest label in locale using the package's locale files.
func (p *PackagePreview) Text(locale, label string) string {
	if p == nil {
		return label
	}
	return p.localizer.Text(locale, label)
}

// IconImage returns the decoded icon declared by the package, if any.
func (p *PackagePreview) IconImage() image.Image {
	if p == nil {
		return nil
	}
	return p.icon
}

// EffectiveCategory returns the canonical functional category for the package.
func (p *PackagePreview) EffectiveCategory() PluginCategory {
	if p == nil {
		return CategoryPlayback
	}
	return p.Manifest.EffectiveCategory()
}

// ReadmeIn reads the best matching localized README for locale from the archive.
func (p *PackagePreview) ReadmeIn(locale string) string {
	if p == nil || p.ArchivePath == "" {
		return ""
	}
	z, err := zip.OpenReader(p.ArchivePath)
	if err != nil {
		return ""
	}
	defer z.Close()
	contentFS := fs.FS(&z.Reader)
	if p.contentDir != "" {
		sub, err := fs.Sub(contentFS, p.contentDir)
		if err != nil {
			return ""
		}
		contentFS = sub
	}
	return pluginReadmeForLocale(contentFS, locale, p.Manifest.I18n)
}

func validateArchiveEntries(files []*zip.File) error {
	var total uint64
	for _, f := range files {
		n := f.Name
		if n == "" || strings.Contains(n, ":") || strings.Contains(n, "\\") || strings.HasPrefix(n, "/") || path.Clean(n) != strings.TrimSuffix(n, "/") || !fs.ValidPath(strings.TrimSuffix(n, "/")) {
			return fmt.Errorf("invalid package path %q", n)
		}
		if f.Mode()&os.ModeSymlink != 0 || (!f.FileInfo().IsDir() && !f.Mode().IsRegular()) {
			return fmt.Errorf("unsupported package entry %q", n)
		}
		total += f.UncompressedSize64
		if total > maxPackageSize || f.UncompressedSize64 > maxPackageSize {
			return fmt.Errorf("package too large")
		}
	}
	return nil
}

func archiveLocalizer(config I18n, archivePath, contentDir string) *Localizer {
	return NewLocalizer(config, func(name string) ([]byte, error) {
		clean := path.Clean(name)
		if !fs.ValidPath(clean) || clean == "." {
			return nil, os.ErrInvalid
		}
		z, err := zip.OpenReader(archivePath)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		contentFS := fs.FS(&z.Reader)
		if contentDir != "" {
			sub, err := fs.Sub(contentFS, contentDir)
			if err != nil {
				return nil, err
			}
			contentFS = sub
		}
		info, err := fs.Stat(contentFS, clean)
		if err != nil || !info.Mode().IsRegular() {
			return nil, os.ErrInvalid
		}
		file, err := contentFS.Open(clean)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		const limit = 1 << 20
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if len(data) > limit {
			return nil, os.ErrInvalid
		}
		return data, err
	})
}

// InspectPackage validates a local .beeplugin archive and reads its manifest,
// icon, and localization metadata without extracting or installing it.
func InspectPackage(archive string) (*PackagePreview, error) {
	if strings.EqualFold(filepath.Ext(archive), compat.LegacyArchiveExtension) {
		return nil, fmt.Errorf("This plugin archive format is no longer supported")
	}
	absPath := archive
	if resolved, err := filepath.Abs(archive); err == nil {
		absPath = resolved
	}
	z, err := zip.OpenReader(absPath)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	if err := validateArchiveEntries(z.File); err != nil {
		return nil, err
	}
	contentFS := fs.FS(&z.Reader)
	contentDir := ""
	entries, err := fs.ReadDir(contentFS, ".")
	if err != nil {
		return nil, err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		sub, err := fs.Sub(contentFS, entries[0].Name())
		if err != nil {
			return nil, err
		}
		contentDir = entries[0].Name()
		contentFS = sub
	}
	infoStat, err := fs.Stat(contentFS, "Info.json")
	if err != nil {
		return nil, err
	}
	if !infoStat.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid plugin manifest file")
	}
	manifestFile, err := contentFS.Open("Info.json")
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(manifestFile)
	_ = manifestFile.Close()
	if err != nil {
		return nil, err
	}
	if m.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && m.GlobalEntry != "" {
		globalPath, err := modulePath("", m.GlobalEntry)
		if err != nil {
			return nil, fmt.Errorf("invalid globalEntry")
		}
		if info, err := fs.Stat(contentFS, globalPath); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("invalid globalEntry")
		}
	}
	entryPath, err := modulePath("", m.Entry)
	if err != nil {
		return nil, fmt.Errorf("plugin entry: %w", err)
	}
	entryStat, err := fs.Stat(contentFS, entryPath)
	if err != nil {
		return nil, fmt.Errorf("plugin entry: %w", err)
	}
	if !entryStat.Mode().IsRegular() {
		return nil, fmt.Errorf("plugin entry is not a regular file")
	}
	var icon image.Image
	if m.Icon != "" && validPluginIconPath(m.Icon) {
		if iconStat, err := fs.Stat(contentFS, m.Icon); err == nil && iconStat.Mode().IsRegular() {
			if f, err := contentFS.Open(m.Icon); err == nil {
				icon = decodePluginIcon(f)
				_ = f.Close()
			}
		}
	}
	return &PackagePreview{
		ArchivePath: absPath,
		Manifest:    m,
		icon:        icon,
		localizer:   archiveLocalizer(m.I18n, absPath, contentDir),
		contentDir:  contentDir,
	}, nil
}

// InstallPlugin installs a package to a new directory under pluginsDir.
func InstallPlugin(archive, pluginsDir string) (string, error) {
	return installPlugin(archive, pluginsDir, nil)
}

func stagePlugin(archive, pluginsDir string) (string, Manifest, func(), error) {
	if strings.EqualFold(filepath.Ext(archive), compat.LegacyArchiveExtension) {
		return "", Manifest{}, nil, fmt.Errorf("This plugin archive format is no longer supported")
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return "", Manifest{}, nil, err
	}
	defer z.Close()
	if err = os.MkdirAll(pluginsDir, 0700); err != nil {
		return "", Manifest{}, nil, err
	}
	tmp, err := os.MkdirTemp(pluginsDir, ".install-")
	if err != nil {
		return "", Manifest{}, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	ok := false
	defer func() {
		if !ok {
			cleanup()
		}
	}()
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return "", Manifest{}, nil, err
	}
	defer root.Close()
	const maxSize = maxPackageSize
	var total uint64
	for _, f := range z.File {
		n := f.Name
		if n == "" || strings.Contains(n, ":") || strings.Contains(n, "\\") || strings.HasPrefix(n, "/") || path.Clean(n) != strings.TrimSuffix(n, "/") || !fs.ValidPath(strings.TrimSuffix(n, "/")) {
			return "", Manifest{}, nil, fmt.Errorf("invalid package path %q", n)
		}
		if f.Mode()&os.ModeSymlink != 0 || (!f.FileInfo().IsDir() && !f.Mode().IsRegular()) {
			return "", Manifest{}, nil, fmt.Errorf("unsupported package entry %q", n)
		}
		total += f.UncompressedSize64
		if total > maxSize || f.UncompressedSize64 > maxSize {
			return "", Manifest{}, nil, fmt.Errorf("package too large")
		}
		if f.FileInfo().IsDir() {
			if err = root.MkdirAll(n, 0700); err != nil {
				return "", Manifest{}, nil, err
			}
			continue
		}
		if err = root.MkdirAll(path.Dir(n), 0700); err != nil {
			return "", Manifest{}, nil, err
		}
		in, e := f.Open()
		if e != nil {
			return "", Manifest{}, nil, e
		}
		out, e := root.OpenFile(n, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			in.Close()
			return "", Manifest{}, nil, e
		}
		_, e = io.Copy(out, io.LimitReader(in, int64(f.UncompressedSize64)+1))
		ce := out.Close()
		ie := in.Close()
		if e != nil {
			return "", Manifest{}, nil, e
		}
		if ce != nil {
			return "", Manifest{}, nil, ce
		}
		if ie != nil {
			return "", Manifest{}, nil, ie
		}
	}
	// GitHub source archives wrap the repository in a single directory.
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return "", Manifest{}, nil, err
	}
	contentDir := tmp
	if len(entries) == 1 && entries[0].IsDir() {
		sub, err := root.OpenRoot(entries[0].Name())
		if err != nil {
			return "", Manifest{}, nil, err
		}
		defer sub.Close()
		root = sub
		contentDir = sub.Name()
	}
	manifestFile, err := root.Open("Info.json")
	if err != nil {
		return "", Manifest{}, nil, err
	}
	m, err := ParseManifest(manifestFile)
	_ = manifestFile.Close()
	if err != nil {
		return "", Manifest{}, nil, err
	}
	if m.BeePlayerAPIVersion == BeePlayerAPIVersionV2 && m.GlobalEntry != "" {
		if info, err := root.Stat(m.GlobalEntry); err != nil || !info.Mode().IsRegular() {
			return "", Manifest{}, nil, fmt.Errorf("invalid globalEntry")
		}
	}
	entry, err := root.Stat(m.Entry)
	if err != nil {
		return "", Manifest{}, nil, fmt.Errorf("plugin entry: %w", err)
	}
	if !entry.Mode().IsRegular() {
		return "", Manifest{}, nil, fmt.Errorf("plugin entry is not a regular file")
	}
	if err = os.Chmod(contentDir, 0700); err != nil {
		return "", Manifest{}, nil, err
	}
	ok = true
	return contentDir, m, cleanup, nil
}

func installPlugin(archive, pluginsDir string, register func(Manifest) error) (string, error) {
	contentDir, m, cleanup, err := stagePlugin(archive, pluginsDir)
	if err != nil {
		return "", err
	}
	defer cleanup()
	if register != nil {
		if err = register(m); err != nil {
			return "", err
		}
	}
	entries, err := os.ReadDir(contentDir)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(pluginsDir, m.Identifier+installedBundleSuffix)
	// Reserve the destination before moving files; never replace an existing plugin.
	if err = os.Mkdir(dest, 0700); err != nil {
		return "", err
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.RemoveAll(dest)
		}
	}()
	for _, entry := range entries {
		if err = os.Rename(filepath.Join(contentDir, entry.Name()), filepath.Join(dest, entry.Name())); err != nil {
			return "", err
		}
	}
	installed = true
	return dest, nil
}
