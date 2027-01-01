package subtitle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const YTDLPPluginID = "io.iina.ytdl"
const ytdlpReleaseAPI = "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest"
const ytdlpReleaseAssets = "https://github.com/yt-dlp/yt-dlp/releases/download/"

var ErrYTDLPManagedByPlugin = errors.New("yt-dlp is managed by the io.iina.ytdl plugin")

type YTDLPStatus struct {
	Installed       bool
	Path            string
	Version         string
	ManagedByPlugin bool
}

// DownloadProgress reports downloaded bytes and the total from Content-Length.
// The total is -1 when the server does not advertise a length.
type DownloadProgress func(downloaded, total int64)

// YTDLPManager manages an optional binary. Set its options before use and
// share the same manager for concurrent downloads to a given application dir.
type YTDLPManager struct {
	SearchPath  string
	DataDir     string
	DownloadURL string
	// DownloadSHA256 is required with a custom DownloadURL.
	DownloadSHA256  string
	Client          *http.Client
	ManagedByPlugin bool

	installMu         sync.Mutex
	managedExecutable atomic.Pointer[string]
}

func ShouldUseBuiltinYTDL(prefEnabled, hasYTDLPlugin bool) bool {
	return builtinYTDL(prefEnabled, hasYTDLPlugin, platform.IsMobile())
}

func builtinYTDL(prefEnabled, hasYTDLPlugin, mobile bool) bool {
	return !mobile && prefEnabled && !hasYTDLPlugin
}

// SetManagedExecutable selects the currently active extension package.
func (m *YTDLPManager) SetManagedExecutable(path string) {
	m.managedExecutable.Store(&path)
}

func (m *YTDLPManager) ResolveManaged() string {
	if platform.IsMobile() {
		return ""
	}
	if path := m.managedExecutable.Load(); path != nil {
		return executablePath(*path)
	}
	return ""
}

// Resolve finds an executable without running it or contacting the network.
func (m *YTDLPManager) Resolve() string {
	if platform.IsMobile() {
		return ""
	}
	name := ytdlpName(runtime.GOOS)
	for _, raw := range filepath.SplitList(m.SearchPath) {
		candidate := strings.TrimSpace(raw)
		if candidate == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(candidate, "~"+string(filepath.Separator)); ok {
			if home, err := os.UserHomeDir(); err == nil {
				candidate = filepath.Join(home, rest)
			}
		}
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			candidate = filepath.Join(candidate, name)
		}
		if path := executablePath(candidate); path != "" {
			return path
		}
	}
	if path := m.ResolveManaged(); path != "" {
		return path
	}
	if m.DataDir != "" {
		if path := executablePath(filepath.Join(m.DataDir, name)); path != "" {
			return path
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return executablePath(path)
}

func executablePath(path string) string {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(filepath.Ext(path), ".exe") {
			return ""
		}
	} else if info.Mode().Perm()&0111 == 0 {
		return ""
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return absolute
}

func (m *YTDLPManager) Status() YTDLPStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return m.StatusContext(ctx)
}

func (m *YTDLPManager) StatusContext(ctx context.Context) YTDLPStatus {
	path := m.Resolve()
	status := YTDLPStatus{Installed: path != "", Path: path, ManagedByPlugin: m.ManagedByPlugin}
	if path != "" && !status.ManagedByPlugin {
		command := exec.CommandContext(ctx, path, "--ignore-config", "--version")
		command.WaitDelay = time.Second
		if data, err := command.Output(); err == nil {
			status.Version = strings.TrimSpace(string(data))
		}
	}
	return status
}

// EnsureInstalled resolves an existing executable or downloads one on demand.
func (m *YTDLPManager) EnsureInstalled(ctx context.Context, onProgress DownloadProgress) (string, error) {
	if platform.IsMobile() {
		return "", errors.ErrUnsupported
	}
	if m.ManagedByPlugin {
		return "", ErrYTDLPManagedByPlugin
	}
	m.installMu.Lock()
	defer m.installMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if path := m.Resolve(); path != "" {
		return path, nil
	}
	return m.download(ctx, m.DataDir, onProgress)
}

// DownloadLatest installs the current release into destDir (or DataDir if
// omitted). The previous binary remains usable until the replacement is ready.
func (m *YTDLPManager) DownloadLatest(ctx context.Context, destDir string, onProgress DownloadProgress) (string, error) {
	if platform.IsMobile() {
		return "", errors.ErrUnsupported
	}
	if m.ManagedByPlugin {
		return "", ErrYTDLPManagedByPlugin
	}
	m.installMu.Lock()
	defer m.installMu.Unlock()
	if destDir == "" {
		destDir = m.DataDir
	}
	return m.download(ctx, destDir, onProgress)
}

var defaultYTDLPClient = netutil.NewClient(15 * time.Minute)

func (m *YTDLPManager) download(ctx context.Context, dir string, onProgress DownloadProgress) (string, error) {
	if dir == "" {
		return "", errors.New("yt-dlp destination directory is required")
	}
	release := ytdlpReleaseAsset{url: m.DownloadURL, sha256: m.DownloadSHA256}
	if release.url == "" {
		asset, err := ytdlpAsset(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return "", err
		}
		release, err = resolveYTDLPRelease(ctx, m.Client, asset)
		if err != nil {
			return "", err
		}
	}
	if !validYTDLPChecksum(release.sha256) {
		return "", errors.New("yt-dlp download requires a valid SHA-256 checksum")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, release.url, nil)
	if err != nil {
		return "", err
	}
	if !validHTTPURL(req.URL) {
		return "", errors.New("invalid yt-dlp download URL")
	}
	client := m.Client
	if client == nil {
		client = defaultYTDLPClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("yt-dlp download returned HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	target, err := filepath.Abs(filepath.Join(dir, ytdlpName(runtime.GOOS)))
	if err != nil {
		return "", err
	}
	suffix := ".download"
	if runtime.GOOS == "windows" {
		suffix += ".exe"
	}
	temp, err := os.CreateTemp(dir, ".yt-dlp-*"+suffix)
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()

	checksum := sha256.New()
	writer := &progressWriter{writer: io.MultiWriter(temp, checksum), total: resp.ContentLength, notify: onProgress}
	if onProgress != nil {
		onProgress(0, writer.total)
	}
	const maxDownloadSize = 256 << 20
	if resp.ContentLength > maxDownloadSize {
		return "", errors.New("yt-dlp download exceeds size limit")
	}
	count, err := io.Copy(writer, io.LimitReader(resp.Body, maxDownloadSize+1))
	if err != nil {
		return "", err
	}
	if count > maxDownloadSize {
		return "", errors.New("yt-dlp download exceeds size limit")
	}
	if count == 0 || (resp.ContentLength > 0 && count != resp.ContentLength) {
		return "", errors.New("incomplete yt-dlp download")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !strings.EqualFold(hex.EncodeToString(checksum.Sum(nil)), release.sha256) {
		return "", errors.New("yt-dlp download failed SHA-256 verification")
	}
	if err := temp.Chmod(0755); err != nil {
		return "", err
	}
	if err := temp.Sync(); err != nil {
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	versionCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tempPath, err := filepath.Abs(temp.Name())
	if err != nil {
		return "", err
	}
	command := exec.CommandContext(versionCtx, tempPath, "--ignore-config", "--version")
	command.WaitDelay = time.Second
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("could not run downloaded yt-dlp: %w", err)
	}
	version := strings.TrimSpace(string(output))
	if !ytdlpVersionPattern.MatchString(version) || (release.version != "" && release.version != version) {
		return "", errors.New("downloaded yt-dlp reported an unexpected version")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return "", err
	}
	return target, nil
}

type progressWriter struct {
	writer      io.Writer
	done, total int64
	notify      DownloadProgress
}

func (p *progressWriter) Write(data []byte) (int, error) {
	n, err := p.writer.Write(data)
	p.done += int64(n)
	if p.notify != nil && n > 0 {
		p.notify(p.done, p.total)
	}
	return n, err
}

func ytdlpName(goos string) string {
	if goos == "windows" {
		return "yt-dlp.exe"
	}
	return "yt-dlp"
}

func ytdlpAsset(goos, goarch string) (string, error) {
	switch goos {
	case "darwin":
		if goarch == "arm64" || goarch == "amd64" {
			return "yt-dlp_macos", nil
		}
	case "windows":
		switch goarch {
		case "arm64":
			return "yt-dlp_arm64.exe", nil
		case "amd64":
			return "yt-dlp.exe", nil
		}
	case "linux":
		switch goarch {
		case "amd64":
			return "yt-dlp_linux", nil
		case "arm64":
			return "yt-dlp_linux_aarch64", nil
		}
	}
	return "", fmt.Errorf("no managed yt-dlp download for %s/%s", goos, goarch)
}

type ytdlpReleaseAsset struct {
	version string
	url     string
	sha256  string
}

var ytdlpVersionPattern = regexp.MustCompile(`^[0-9]{4}\.[0-9]{2}\.[0-9]{2}(\.[0-9]+)?$`)

func validYTDLPChecksum(checksum string) bool {
	raw, err := hex.DecodeString(checksum)
	return err == nil && len(raw) == sha256.Size
}

func resolveYTDLPRelease(ctx context.Context, client *http.Client, asset string) (ytdlpReleaseAsset, error) {
	headers := http.Header{"Accept": {"application/vnd.github+json"}, "User-Agent": {"BeePlayer"}}
	var response struct {
		Version string `json:"tag_name"`
		Assets  []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := requestJSON(ctx, client, http.MethodGet, ytdlpReleaseAPI, nil, headers, &response); err != nil {
		return ytdlpReleaseAsset{}, fmt.Errorf("resolve latest yt-dlp release: %w", err)
	}
	if !ytdlpVersionPattern.MatchString(response.Version) {
		return ytdlpReleaseAsset{}, errors.New("GitHub returned an invalid yt-dlp release tag")
	}
	for _, file := range response.Assets {
		if file.Name != asset {
			continue
		}
		checksum, ok := strings.CutPrefix(file.Digest, "sha256:")
		if !ok || !validYTDLPChecksum(checksum) || file.URL != ytdlpReleaseAssets+response.Version+"/"+asset {
			return ytdlpReleaseAsset{}, errors.New("GitHub returned invalid yt-dlp download metadata")
		}
		return ytdlpReleaseAsset{version: response.Version, url: file.URL, sha256: checksum}, nil
	}
	return ytdlpReleaseAsset{}, fmt.Errorf("GitHub release %s has no %s asset", response.Version, asset)
}
