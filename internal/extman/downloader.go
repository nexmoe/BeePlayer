package extman

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/platform"
)

var ErrChecksum = errors.New("extension SHA-256 verification failed")

type ProgressFunc func(done, total int64)

type Options struct {
	Directory, AppVersion, Platform, CatalogURL string
	ABI                                         int
	Client                                      *http.Client
	MirrorTimeout, StallTimeout                 time.Duration
}

type Manager struct {
	opts    Options
	client  *http.Client
	mu      sync.Mutex
	playing bool
	install sync.Mutex
}

type Installed struct {
	Descriptor Descriptor
	Directory  string
	Deferred   bool
}

type installState struct {
	Active  *Descriptor `json:"active,omitempty"`
	Pending *Descriptor `json:"pending,omitempty"`
}

func NewManager(opts Options) (*Manager, error) {
	if opts.Platform == "" {
		opts.Platform = CurrentPlatform()
	}
	if opts.AppVersion == "" {
		opts.AppVersion = "0.2.0"
	}
	if opts.ABI == 0 {
		opts.ABI = 1
	}
	if opts.MirrorTimeout <= 0 {
		opts.MirrorTimeout = 10 * time.Minute
	}
	if opts.StallTimeout <= 0 {
		opts.StallTimeout = 15 * time.Second
	}
	m := &Manager{opts: opts}
	if m.mobile() {
		return m, nil
	}
	if opts.Directory == "" || !parseVersion(opts.AppVersion).valid || opts.ABI < 1 {
		return nil, fs.ErrInvalid
	}
	dir, err := filepath.Abs(opts.Directory)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	m.opts.Directory = dir
	m.client = extensionClient(opts.Client)
	if err = m.SetPlaybackActive(false); err != nil {
		return nil, err
	}
	return m, nil
}

// Platform returns the configured target platform (e.g., darwin-arm64).
func (m *Manager) Platform() string { return m.opts.Platform }

// AppVersion returns the configured application version used for minApp compatibility checks.
func (m *Manager) AppVersion() string { return m.opts.AppVersion }

// ABI returns the configured extension ABI version.
func (m *Manager) ABI() int { return m.opts.ABI }

// Remove uninstalls an extension and deletes its staged and active package directories.
func (m *Manager) Remove(id string) error {
	if m.mobile() {
		return errors.ErrUnsupported
	}
	if !validID(id) {
		return fs.ErrInvalid
	}
	m.install.Lock()
	defer m.install.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	return os.RemoveAll(m.extensionDir(id))
}

// MatchArchiveDescriptor finds the compatible published catalog descriptor whose size
// and SHA-256 match filename.
func (m *Manager) MatchArchiveDescriptor(catalog Catalog, filename string) (Descriptor, error) {
	if m.mobile() {
		return Descriptor{}, errors.ErrUnsupported
	}
	f, err := os.Open(filename)
	if err != nil {
		return Descriptor{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Descriptor{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBundleBytes {
		return Descriptor{}, ErrChecksum
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(f, info.Size()+1)); err != nil {
		return Descriptor{}, err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	var best Descriptor
	for _, d := range catalog.Extensions {
		if m.compatible(d) != nil {
			continue
		}
		if d.Size != info.Size() || !strings.EqualFold(d.SHA256, digest) {
			continue
		}
		if best.ID == "" || d.Platform == m.opts.Platform {
			best = d
		}
	}
	if best.ID == "" {
		return Descriptor{}, ErrNoCompatibleRelease
	}
	return best, nil
}

func (m *Manager) mobile() bool {
	osName, _, _ := strings.Cut(m.opts.Platform, "-")
	return platform.IsMobile() || osName == "ios" || osName == "android"
}

func (m *Manager) Catalog(ctx context.Context) (Catalog, error) {
	if m.mobile() {
		return Catalog{}, nil
	}
	return FetchCatalog(ctx, m.opts.CatalogURL, m.opts.Client)
}

func (m *Manager) CheckUpdates(ctx context.Context) ([]Descriptor, error) {
	catalog, warning := m.Catalog(ctx)
	latest := make(map[string]bool)
	var updates []Descriptor
	for _, entry := range catalog.Extensions {
		if latest[entry.ID] {
			continue
		}
		latest[entry.ID] = true
		next, err := catalog.Select(entry.ID, m.opts.Platform, m.opts.AppVersion, m.opts.ABI)
		if err != nil {
			continue
		}
		installed, err := m.Installed(entry.ID)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if compareVersion(parseVersion(next.Version), parseVersion(installed.Descriptor.Version)) > 0 {
			updates = append(updates, next)
		}
	}
	return updates, warning
}

func (m *Manager) compatible(d Descriptor) error {
	if m.mobile() {
		return errors.ErrUnsupported
	}
	if err := d.validate(); err != nil {
		return err
	}
	if !d.Published() || d.ABI != m.opts.ABI || (d.Platform != m.opts.Platform && d.Platform != "any") ||
		compareVersion(parseVersion(m.opts.AppVersion), parseVersion(d.MinApp)) < 0 {
		return ErrNoCompatibleRelease
	}
	return nil
}

func (m *Manager) extensionDir(id string) string { return filepath.Join(m.opts.Directory, id) }

func (m *Manager) packageDir(d Descriptor) string {
	return filepath.Join(m.extensionDir(d.ID), "packages", strings.ToLower(d.SHA256))
}

func (m *Manager) state(id string) (installState, error) {
	f, err := os.Open(filepath.Join(m.extensionDir(id), "install.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return installState{}, nil
	}
	if err != nil {
		return installState{}, err
	}
	defer f.Close()
	var state installState
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&state); err != nil {
		return installState{}, err
	}
	for _, d := range []*Descriptor{state.Active, state.Pending} {
		if d != nil && (d.ID != id || d.validate() != nil || !d.Published()) {
			return installState{}, errors.New("invalid extension installation state")
		}
	}
	return state, nil
}

func (m *Manager) writeState(id string, state installState) error {
	dir := m.extensionDir(id)
	temp, err := os.CreateTemp(dir, ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	err = json.NewEncoder(temp).Encode(state)
	if err == nil {
		err = temp.Sync()
	}
	err = errors.Join(err, temp.Close())
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(dir, "install.json"))
}

func (m *Manager) Installed(id string) (Installed, error) {
	if m.mobile() {
		return Installed{}, fs.ErrNotExist
	}
	if !validID(id) {
		return Installed{}, fs.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state, err := m.state(id)
	if err != nil {
		return Installed{}, err
	}
	if state.Active == nil {
		return Installed{}, fs.ErrNotExist
	}
	if err := m.compatible(*state.Active); err != nil {
		return Installed{}, err
	}
	dir := m.packageDir(*state.Active)
	info, err := os.Stat(dir)
	if err != nil {
		return Installed{}, err
	}
	if !info.IsDir() {
		return Installed{}, fs.ErrInvalid
	}
	return Installed{Descriptor: *state.Active, Directory: dir}, nil
}

func (m *Manager) SetPlaybackActive(active bool) error {
	if m.mobile() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.playing = active
	if active {
		return nil
	}
	rows, err := os.ReadDir(m.opts.Directory)
	if err != nil {
		return err
	}
	var failures error
	for _, row := range rows {
		if !row.IsDir() || !validID(row.Name()) {
			continue
		}
		state, err := m.state(row.Name())
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if state.Pending == nil {
			continue
		}
		if err := m.compatible(*state.Pending); err != nil {
			continue
		}
		info, err := os.Stat(m.packageDir(*state.Pending))
		if err != nil || !info.IsDir() {
			if err == nil {
				err = fs.ErrInvalid
			}
			failures = errors.Join(failures, err)
			continue
		}
		state.Active, state.Pending = state.Pending, nil
		failures = errors.Join(failures, m.writeState(row.Name(), state))
	}
	return failures
}

func (m *Manager) Install(ctx context.Context, d Descriptor, progress ProgressFunc) (Installed, error) {
	if err := m.compatible(d); err != nil {
		return Installed{}, err
	}
	m.install.Lock()
	defer m.install.Unlock()
	dir := m.extensionDir(d.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Installed{}, err
	}
	part := filepath.Join(dir, ".download-"+strings.ToLower(d.SHA256)+".part")
	if err := m.download(ctx, d, part, progress); err != nil {
		return Installed{}, err
	}
	result, err := m.extractAndActivate(ctx, d, part)
	if err == nil {
		_ = os.Remove(part)
	}
	return result, err
}

// InstallFromFile imports a ZIP with the expected size and digest supplied by
// a trusted BeePlayer catalog descriptor.
func (m *Manager) InstallFromFile(ctx context.Context, d Descriptor, filename string) (Installed, error) {
	if err := m.compatible(d); err != nil {
		return Installed{}, err
	}
	m.install.Lock()
	defer m.install.Unlock()
	dir := m.extensionDir(d.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Installed{}, err
	}
	f, err := os.Open(filename)
	if err != nil {
		return Installed{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Installed{}, err
	}
	if !info.Mode().IsRegular() || info.Size() != d.Size {
		return Installed{}, ErrChecksum
	}
	temp, err := os.CreateTemp(dir, ".import-*.zip")
	if err != nil {
		return Installed{}, err
	}
	defer os.Remove(temp.Name())
	_, err = io.Copy(temp, io.LimitReader(contextReader{ctx, f}, d.Size+1))
	err = errors.Join(err, temp.Close())
	if err != nil {
		return Installed{}, err
	}
	return m.extractAndActivate(ctx, d, temp.Name())
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}

func verifyFile(ctx context.Context, f *os.File, d Descriptor) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != d.Size {
		return ErrChecksum
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader{ctx, io.LimitReader(f, d.Size+1)}); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), d.SHA256) {
		return ErrChecksum
	}
	return nil
}

func (m *Manager) download(ctx context.Context, d Descriptor, filename string, progress ProgressFunc) error {
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return err
	} else if info.Size() == d.Size {
		err = verifyFile(ctx, f, d)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrChecksum) {
			return err
		}
		if err = f.Truncate(0); err != nil {
			return err
		}
	} else if info.Size() > d.Size {
		if err = f.Truncate(0); err != nil {
			return err
		}
	}
	urls := append([]string{d.URL}, d.Mirrors...)
	var failures error
	for _, raw := range urls {
		if raw == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.downloadMirror(ctx, raw, d, f, progress); err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		err = verifyFile(ctx, f, d)
		if err == nil {
			return f.Sync()
		}
		if !errors.Is(err, ErrChecksum) {
			return err
		}
		failures = errors.Join(failures, err)
		// A mixed-source partial may be stale. Retry this mirror once
		// from zero before falling back to another URL.
		if err = f.Truncate(0); err != nil {
			return err
		}
		if err = m.downloadMirror(ctx, raw, d, f, progress); err == nil {
			err = verifyFile(ctx, f, d)
		}
		if err == nil {
			return f.Sync()
		}
		failures = errors.Join(failures, err)
		if errors.Is(err, ErrChecksum) {
			if err = f.Truncate(0); err != nil {
				return err
			}
		}
	}
	if failures == nil {
		return ErrNoCompatibleRelease
	}
	return failures
}

func (m *Manager) downloadMirror(parent context.Context, raw string, d Descriptor, f *os.File, progress ProgressFunc) error {
	ctx, cancel := context.WithTimeout(parent, m.opts.MirrorTimeout)
	defer cancel()
	stall := time.AfterFunc(m.opts.StallTimeout, cancel)
	defer stall.Stop()
	offset, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if offset >= d.Size {
		if offset == d.Size {
			return nil
		}
		return ErrChecksum
	}
	headers := http.Header{"Accept-Encoding": {"identity"}}
	if offset > 0 {
		headers.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := fetch(ctx, m.client, raw, headers)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		start, end, total, ok := extensionRange(resp.Header.Get("Content-Range"))
		if !ok || start != offset || end != d.Size-1 || total != d.Size {
			return errors.New("invalid extension Content-Range")
		}
	case http.StatusOK:
		if offset > 0 {
			if err = f.Truncate(0); err != nil {
				return err
			}
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			offset = 0
		}
	default:
		return fmt.Errorf("extension mirror HTTP status %d", resp.StatusCode)
	}
	remaining := d.Size - offset
	if resp.ContentLength >= 0 && resp.ContentLength != remaining {
		return errors.New("extension response has unexpected size")
	}
	if progress != nil {
		progress(offset, d.Size)
	}
	buf := make([]byte, 64<<10)
	for remaining > 0 {
		n, readErr := resp.Body.Read(buf[:min(remaining, int64(len(buf)))])
		if n > 0 {
			stall.Reset(m.opts.StallTimeout)
			if _, err = f.Write(buf[:n]); err != nil {
				return err
			}
			remaining -= int64(n)
			if progress != nil {
				progress(d.Size-remaining, d.Size)
			}
		}
		if readErr != nil {
			if readErr == io.EOF && remaining == 0 {
				return nil
			}
			if readErr == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return readErr
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	if resp.ContentLength < 0 {
		if n, err := resp.Body.Read(buf[:1]); n != 0 || err != io.EOF {
			return errors.New("extension response exceeded expected size")
		}
	}
	return nil
}

func extensionRange(raw string) (from, to, total int64, ok bool) {
	value, ok := strings.CutPrefix(raw, "bytes ")
	span, length, slash := strings.Cut(value, "/")
	a, b, dash := strings.Cut(span, "-")
	if !ok || !slash || !dash {
		return 0, 0, 0, false
	}
	from, e1 := strconv.ParseInt(a, 10, 64)
	to, e2 := strconv.ParseInt(b, 10, 64)
	total, e3 := strconv.ParseInt(length, 10, 64)
	return from, to, total, e1 == nil && e2 == nil && e3 == nil && from >= 0 && to >= from && to < total
}

func (m *Manager) extractAndActivate(ctx context.Context, d Descriptor, filename string) (Installed, error) {
	f, err := os.Open(filename)
	if err != nil {
		return Installed{}, err
	}
	defer f.Close()
	if err = verifyFile(ctx, f, d); err != nil {
		return Installed{}, err
	}
	reader, err := zip.NewReader(f, d.Size)
	if err != nil {
		return Installed{}, err
	}
	packages := filepath.Dir(m.packageDir(d))
	if err = os.MkdirAll(packages, 0700); err != nil {
		return Installed{}, err
	}
	temp, err := os.MkdirTemp(packages, ".stage-")
	if err != nil {
		return Installed{}, err
	}
	defer os.RemoveAll(temp)
	if err = extractZIP(ctx, reader, temp); err != nil {
		return Installed{}, err
	}
	directory := m.packageDir(d)
	if info, err := os.Stat(directory); errors.Is(err, fs.ErrNotExist) {
		if err = os.Rename(temp, directory); err != nil {
			return Installed{}, err
		}
	} else if err != nil || !info.IsDir() {
		if err == nil {
			err = fs.ErrInvalid
		}
		return Installed{}, err
	}
	if err := ctx.Err(); err != nil {
		return Installed{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state, err := m.state(d.ID)
	if err != nil {
		return Installed{}, err
	}
	deferred := m.playing && state.Active != nil && !strings.EqualFold(state.Active.SHA256, d.SHA256)
	if deferred {
		state.Pending = &d
	} else {
		state.Active, state.Pending = &d, nil
	}
	if err = m.writeState(d.ID, state); err != nil {
		return Installed{}, err
	}
	return Installed{d, directory, deferred}, nil
}

func extractZIP(ctx context.Context, archive *zip.Reader, directory string) error {
	const limit = 2 << 30
	if len(archive.File) == 0 || len(archive.File) > 10000 {
		return errors.New("invalid extension ZIP entry count")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	var total uint64
	seen := make(map[string]bool)
	files := 0
	for _, row := range archive.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(row.Name, "/")
		native, err := filepath.Localize(name)
		if err != nil || strings.ContainsAny(name, "\\:\x00") || seen[strings.ToLower(name)] {
			return errors.New("unsafe extension ZIP path")
		}
		seen[strings.ToLower(name)] = true
		mode := row.Mode()
		if mode.IsDir() {
			if err := root.MkdirAll(native, 0700); err != nil {
				return err
			}
			continue
		}
		if !mode.IsRegular() || row.UncompressedSize64 > limit-total {
			return errors.New("unsafe extension ZIP entry")
		}
		total += row.UncompressedSize64
		if err := root.MkdirAll(filepath.Dir(native), 0700); err != nil {
			return err
		}
		if err := extractFile(ctx, root, native, row); err != nil {
			return err
		}
		files++
	}
	if files == 0 {
		return errors.New("extension ZIP contains no files")
	}
	return nil
}

func extractFile(ctx context.Context, root *os.Root, name string, row *zip.File) error {
	reader, err := row.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	mode := fs.FileMode(0600)
	if row.Mode().Perm()&0111 != 0 {
		mode = 0700
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	count, err := io.Copy(f, io.LimitReader(contextReader{ctx, reader}, int64(row.UncompressedSize64)+1))
	if err == nil && uint64(count) != row.UncompressedSize64 {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
