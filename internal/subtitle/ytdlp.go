package subtitle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const YTDLPPluginID = "io.iina.ytdl"
const ytdlpRelease = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/"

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
	SearchPath      string
	DataDir         string
	DownloadURL     string
	Client          *http.Client
	ManagedByPlugin bool

	installMu sync.Mutex
}

func ShouldUseBuiltinYTDL(prefEnabled, hasYTDLPlugin bool) bool {
	return prefEnabled && !hasYTDLPlugin
}

// Resolve finds an executable without running it or contacting the network.
func (m *YTDLPManager) Resolve() string {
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

var defaultYTDLPClient = &http.Client{Timeout: 15 * time.Minute}

func (m *YTDLPManager) download(ctx context.Context, dir string, onProgress DownloadProgress) (string, error) {
	if dir == "" {
		return "", errors.New("yt-dlp destination directory is required")
	}
	endpoint := m.DownloadURL
	if endpoint == "" {
		asset, err := ytdlpAsset(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return "", err
		}
		endpoint = ytdlpRelease + asset
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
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
	temp, err := os.CreateTemp(dir, ".yt-dlp-*.download")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()

	writer := &progressWriter{writer: temp, total: resp.ContentLength, notify: onProgress}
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
	if err := temp.Chmod(0755); err != nil {
		return "", err
	}
	if err := temp.Sync(); err != nil {
		return "", err
	}
	if err := temp.Close(); err != nil {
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
		if goarch == "arm64" || goarch == "amd64" {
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
