package ytdlp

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
	"time"

	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const alternateResolverID = "io." + compat.LegacyNamespace + ".ytdl"
const ytdlpReleaseChecksums = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/SHA2-256SUMS"
const ytdlpReleaseAssets = "https://github.com/yt-dlp/yt-dlp/releases/download/"

var ErrYTDLPManagedByPlugin = errors.New("another plugin is handling online media")

type Status struct {
	Installed       bool
	Path            string
	Version         string
	ManagedByPlugin bool
}

// DownloadProgress reports downloaded bytes and the total from Content-Length.
// The total is -1 when the server does not advertise a length.
type DownloadProgress func(downloaded, total int64)

// Manager manages an optional binary. Set its options before use and
// share the same manager for concurrent downloads to a given application dir.
type Manager struct {
	SearchPath  string
	DataDir     string
	DownloadURL string
	// DownloadSHA256 is required with a custom DownloadURL.
	DownloadSHA256  string
	Client          *http.Client
	ManagedByPlugin bool

	installMu  sync.Mutex
	LegacyPath string
}

// Resolve finds an executable without running it or contacting the network.
func (m *Manager) Resolve() string {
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
	if m.DataDir != "" {
		if path := executablePath(filepath.Join(m.DataDir, name)); path != "" {
			return path
		}
	}
	if path := executablePath(m.LegacyPath); path != "" {
		return path
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return executablePath(path)
}

func executablePath(path string) string {
	if path == "" {
		return ""
	}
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

func (m *Manager) Status() Status {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return m.StatusContext(ctx)
}

func (m *Manager) StatusContext(ctx context.Context) Status {
	path := m.Resolve()
	status := Status{Installed: path != "", Path: path, ManagedByPlugin: m.ManagedByPlugin}
	if path != "" && !status.ManagedByPlugin {
		command := exec.CommandContext(ctx, path, "--ignore-config", "--version")
		command.WaitDelay = time.Second
		if data, err := command.Output(); err == nil {
			status.Version = strings.TrimSpace(string(data))
		}
	}
	return status
}

// DownloadLatest installs the current release into destDir (or DataDir if
// omitted). The previous binary remains usable until the replacement is ready.
func (m *Manager) DownloadLatest(ctx context.Context, destDir string, onProgress DownloadProgress) (string, error) {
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

func (m *Manager) download(ctx context.Context, dir string, onProgress DownloadProgress) (string, error) {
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
	if (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Hostname() == "" || req.URL.User != nil {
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

// The official checksum asset redirects through a versioned release URL.
// Pin the executable to that same tag even if a new release appears mid-download.
func resolveYTDLPRelease(ctx context.Context, client *http.Client, asset string) (ytdlpReleaseAsset, error) {
	if client == nil {
		client = defaultYTDLPClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ytdlpReleaseChecksums, nil)
	if err != nil {
		return ytdlpReleaseAsset{}, err
	}
	req.Header.Set("User-Agent", "BeePlayer")
	resp, err := client.Do(req)
	if err != nil {
		return ytdlpReleaseAsset{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ytdlpReleaseAsset{}, fmt.Errorf("yt-dlp release checksums returned HTTP %d", resp.StatusCode)
	}
	var version string
	for current := resp.Request; current != nil && current.Response != nil; current = current.Response.Request {
		if current.URL.Scheme != "https" {
			return ytdlpReleaseAsset{}, errors.New("insecure yt-dlp checksum redirect")
		}
		if current.Response.Request != nil && current.Response.Request.URL.String() == ytdlpReleaseChecksums {
			rel, ok := strings.CutPrefix(current.URL.String(), ytdlpReleaseAssets)
			if tag, valid := strings.CutSuffix(rel, "/SHA2-256SUMS"); ok && valid {
				version = tag
			}
			break
		}
	}
	if !ytdlpVersionPattern.MatchString(version) {
		return ytdlpReleaseAsset{}, errors.New("invalid yt-dlp release tag")
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return ytdlpReleaseAsset{}, err
	}
	if len(data) > limit {
		return ytdlpReleaseAsset{}, errors.New("yt-dlp checksum list exceeds size limit")
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == asset && validYTDLPChecksum(fields[0]) {
			return ytdlpReleaseAsset{version: version, url: ytdlpReleaseAssets + version + "/" + asset, sha256: fields[0]}, nil
		}
	}
	return ytdlpReleaseAsset{}, fmt.Errorf("yt-dlp release %s has no valid SHA-256 for %s", version, asset)
}
