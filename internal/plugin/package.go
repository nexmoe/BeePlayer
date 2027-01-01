package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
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

// InstallManaged installs a downloaded plugin and makes it available in the
// running manager without enabling it.
func (s StoreClient) InstallManaged(ctx context.Context, input string, manager *Manager) (string, error) {
	return s.install(ctx, input, func(archive string) (string, error) {
		installed, err := manager.InstallPackage(archive)
		if err != nil {
			return "", err
		}
		return installed.Root, nil
	})
}

// InstallBundled installs a package shipped with the plugin store.
func (s StoreClient) InstallBundled(ctx context.Context, id string, m *Manager) (*ManagedPlugin, error) {
	return s.withBundledPackage(ctx, id, m, func(archive string) (*ManagedPlugin, error) {
		installed, _, err := m.InstallOrUpgradePackage(archive)
		return installed, err
	})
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
	if strings.EqualFold(path.Ext(u.Path), ".iinaplgz") {
		return "", fmt.Errorf("IINA plugin packages are no longer supported")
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

// InstallPlugin installs a package to a new directory under pluginsDir.
func InstallPlugin(archive, pluginsDir string) (string, error) {
	return installPlugin(archive, pluginsDir, nil)
}

func stagePlugin(archive, pluginsDir string) (string, Manifest, func(), error) {
	if strings.EqualFold(filepath.Ext(archive), ".iinaplgz") {
		return "", Manifest{}, nil, fmt.Errorf("IINA plugin packages are no longer supported")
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
