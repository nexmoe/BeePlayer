// Package ytdlp implements the native companion of the store resolver.
// The package owns its executable, preferences and playback policy.
package ytdlp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

const ID = extman.YTDLP

type Plugin struct {
	plugins   *plugin.Manager
	dataDir   string
	store     *plugin.StoreClient
	legacy    string
	updateMu  sync.Mutex
	refreshMu sync.Mutex
	active    atomic.Pointer[session]
}

type session struct {
	instance *plugin.PluginInstance
	tool     Manager
	options  plugin.ResolverOptions
}

func New(plugins *plugin.Manager, dataDir string, store *plugin.StoreClient) *Plugin {
	return &Plugin{plugins: plugins, dataDir: dataDir, store: store}
}

// An identifier alone cannot grant a locally imported script the right to
// select a native executable. Only the shipped manifest and entry qualify.
func (p *Plugin) official() bool {
	installed := p.plugins.Plugin(ID)
	if installed == nil || installed.IsExternal || installed.Development {
		return false
	}
	data, err := fs.ReadFile(p.store.BundledPackages, "ytdlp.beeplugin")
	if err != nil {
		return false
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(installed.Root)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, name := range []string{"Info.json", "main.js"} {
		expected, err := fs.ReadFile(archive, name)
		if err != nil {
			return false
		}
		f, err := root.Open(name)
		if err != nil {
			return false
		}
		actual, err := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
		f.Close()
		if err != nil || !bytes.Equal(expected, actual) {
			return false
		}
	}
	return true
}

// Migrate only imports an old installation, download or explicit user settings.
// A fresh profile never installs the resolver or scans PATH.
func (p *Plugin) Migrate(cfg *config.Store, legacyDir string) error {
	if p.plugins.SafeMode {
		return nil
	}
	if legacyDir != "" {
		p.legacy = filepath.Join(legacyDir, ytdlpName(runtime.GOOS))
	}
	if p.legacy == "" {
		p.legacy = executablePath(filepath.Join(p.dataDir, ytdlpName(runtime.GOOS)))
	}
	keys := map[config.Key]string{"ytdlEnabled": "enabled", "ytdlSearchPath": "searchPath", "ytdlRawOptions": "rawOptions"}
	hasOverrides := false
	for key := range keys {
		hasOverrides = hasOverrides || cfg.HasOverride(key)
	}
	if p.legacy == "" && !hasOverrides {
		return nil
	}
	if err := p.store.MigrateBuiltin(context.Background(), ID, p.plugins); err != nil {
		return err
	}
	if !hasOverrides || !p.official() {
		return nil
	}
	var existing map[string]any
	raw, err := os.ReadFile(filepath.Join(p.dataDir, "plugins", ".preferences", ID+".json"))
	if err == nil {
		if err = json.Unmarshal(raw, &existing); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for key, name := range keys {
		if !cfg.HasOverride(key) {
			continue
		}
		if _, ok := existing[name]; !ok {
			if err := p.plugins.SetPreference(ID, name, cfg.Get(key)); err != nil {
				return err
			}
		}
		if err := cfg.Set(key, nil); err != nil {
			return err
		}
	}
	return nil
}

// Refresh publishes one immutable view for all players, including those that
// were open before the plugin was installed.
func (p *Plugin) Refresh() {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	if !p.plugins.Active(ID) || !p.official() {
		p.active.Store(nil)
		return
	}
	i := p.plugins.GlobalInstance(ID)
	prefs, err := p.plugins.PreferencesSnapshot(ID)
	if i == nil || err != nil {
		p.active.Store(nil)
		return
	}
	s := &session{instance: i}
	s.tool.DataDir = filepath.Join(p.dataDir, "plugin-tools", ID)
	s.tool.LegacyPath = p.legacy
	s.tool.SearchPath, _ = prefs["searchPath"].(string)
	s.tool.ManagedByPlugin = p.plugins.Active(alternateResolverID)
	if enabled, _ := prefs["enabled"].(bool); enabled && !s.tool.ManagedByPlugin {
		s.options.Enabled = true
		s.options.RawOptions, _ = prefs["rawOptions"].(string)
		if path := s.tool.Resolve(); path != "" {
			if err := i.CallExport(i.Context(), "searchPath", &s.options.SearchPath, path, string(os.PathListSeparator)); err != nil {
				s.options = plugin.ResolverOptions{}
			}
		}
	}
	p.active.Store(s)
}

func (p *Plugin) current() *session {
	s := p.active.Load()
	if s == nil || s.instance.Context().Err() != nil || !p.plugins.Active(ID) {
		return nil
	}
	return s
}

func (p *Plugin) Options() plugin.ResolverOptions {
	if s := p.current(); s != nil {
		return s.options
	}
	return plugin.ResolverOptions{}
}

func (p *Plugin) Status(ctx context.Context, probe bool) plugin.ToolStatus {
	s := p.current()
	if s == nil {
		return plugin.ToolStatus{}
	}
	if !probe {
		return plugin.ToolStatus{Path: s.tool.Resolve(), Conflict: s.tool.ManagedByPlugin}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	defer context.AfterFunc(s.instance.Context(), cancel)()
	status := s.tool.StatusContext(ctx)
	return plugin.ToolStatus{Path: status.Path, Version: status.Version, Conflict: status.ManagedByPlugin}
}

func (p *Plugin) Update(ctx context.Context, progress func(int64, int64)) error {
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	s := p.current()
	if s == nil {
		return fs.ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.instance.Context(), cancel)()
	_, err := s.tool.DownloadLatest(ctx, "", progress)
	return err
}

// Resolve handles failed HTTP media opens when libmpv lacks its Lua resolver.
// Only the explicitly selected tool can run, and it never receives local files.
func (p *Plugin) Resolve(ctx context.Context, raw string) (plugin.ResolvedStream, error) {
	var result plugin.ResolvedStream
	s := p.current()
	if s == nil || !s.options.Enabled || !webLink(raw) {
		return result, fs.ErrNotExist
	}
	path := s.tool.Resolve()
	if path == "" {
		return result, fs.ErrNotExist
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	defer context.AfterFunc(s.instance.Context(), cancel)()
	var args []string
	if err := s.instance.CallExport(ctx, "arguments", &args, s.options.RawOptions); err != nil {
		return result, err
	}
	args = append(args, "--", raw)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, err
	}
	if err = cmd.Start(); err != nil {
		return result, err
	}
	const limit = 16 << 20
	output, err := io.ReadAll(io.LimitReader(stdout, limit+1))
	if err != nil || len(output) > limit {
		cancel()
		_ = cmd.Wait()
		return result, errors.New("invalid resolver output")
	}
	if err = cmd.Wait(); err != nil {
		return result, err
	}
	if err = s.instance.CallExport(ctx, "stream", &result, string(output)); err != nil {
		return result, err
	}
	if p.current() != s || !webLink(result.URL) || strings.ContainsAny(result.UserAgent+result.Referrer, "\r\n\x00") {
		return plugin.ResolvedStream{}, errors.New("invalid media stream")
	}
	return result, nil
}

func webLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}
