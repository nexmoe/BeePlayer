package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"github.com/nexmoe/BeePlayer/internal/vfs/nfs3"
)

type sourceCredentials struct {
	Username, Password, APIKey, Token, AccessKeyID, SecretAccessKey, SessionToken, Passphrase string
	PrivateKey                                                                                []byte
}

func sourceConfig(cfg welcome.SourceConfig) (welcome.SourceConfig, sourceCredentials, error) {
	secrets := sourceCredentials{Username: cfg.Username, Password: cfg.Password, APIKey: cfg.APIKey,
		Token: cfg.Token, AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey,
		SessionToken: cfg.SessionToken, Passphrase: cfg.Passphrase}
	if cfg.PrivateKeyPath != "" {
		info, err := os.Stat(cfg.PrivateKeyPath)
		if err != nil {
			return cfg, secrets, err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return cfg, secrets, fs.ErrInvalid
		}
		secrets.PrivateKey, err = os.ReadFile(cfg.PrivateKeyPath)
		if err != nil {
			return cfg, secrets, err
		}
	}
	cfg.Username, cfg.Password, cfg.APIKey, cfg.Token = "", "", "", ""
	cfg.AccessKeyID, cfg.SecretAccessKey, cfg.PrivateKeyPath, cfg.SessionToken, cfg.Passphrase = "", "", "", "", ""
	cfg.Name = strings.TrimSpace(cfg.Name)
	if cfg.Kind == "r2" {
		cfg.Kind = welcome.SourceS3
	}
	if cfg.Name == "" {
		return cfg, secrets, errors.New("source name is required")
	}
	if cfg.Kind == welcome.SourceLocal {
		if cfg.LocalPath == "" {
			return cfg, secrets, fs.ErrInvalid
		}
		var err error
		cfg.LocalPath, err = filepath.Abs(cfg.LocalPath)
		if err != nil {
			return cfg, secrets, err
		}
	}
	return cfg, secrets, nil
}

func (a *Application) providerForSource(ctx context.Context, id string, cfg welcome.SourceConfig, auth sourceCredentials) (vfs.Provider, error) {
	var address string
	if cfg.Host != "" {
		if strings.ContainsAny(cfg.Host, "/\\@?# \x00") {
			return nil, fs.ErrInvalid
		}
		address = cfg.Host
		if cfg.Port != "" {
			if port, err := strconv.ParseUint(cfg.Port, 10, 16); err != nil || port == 0 {
				return nil, fs.ErrInvalid
			}
			address = net.JoinHostPort(strings.Trim(cfg.Host, "[]"), cfg.Port)
		}
	}
	token := firstNonempty(auth.Token, auth.APIKey)
	switch cfg.Kind {
	case welcome.SourceLocal:
		return vfs.NewLocal(id, cfg.LocalPath)
	case welcome.SourceS3:
		return vfs.NewS3(vfs.S3Config{ID: id, Endpoint: cfg.Endpoint, Region: cfg.Region,
			Bucket: cfg.Bucket, Prefix: cfg.Prefix, ForcePathStyle: cfg.ForcePathStyle, PublicBaseURL: cfg.PublicBaseURL,
			AccessKeyID: auth.AccessKeyID, SecretAccessKey: auth.SecretAccessKey, SessionToken: auth.SessionToken})
	case welcome.SourceSMB:
		return vfs.NewSMB(vfs.SMBConfig{ID: id, Address: address, Share: cfg.Share, Root: cfg.ExportPath,
			Username: auth.Username, Password: auth.Password, Guest: cfg.Guest})
	case welcome.SourceWebDAV:
		return vfs.NewWebDAV(vfs.WebDAVConfig{ID: id, URL: cfg.URL, Username: auth.Username, Password: auth.Password, BearerToken: token})
	case welcome.SourceNFS:
		port, _ := strconv.ParseUint(cfg.Port, 10, 16)
		return vfs.NewNFS(ctx, id, nfs3.Config{Host: strings.Trim(cfg.Host, "[]"), Export: cfg.ExportPath, NFSPort: uint16(port)})
	case welcome.SourceSFTP:
		known := cfg.KnownHostsPath
		if known == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			known = filepath.Join(home, ".ssh", "known_hosts")
		}
		return vfs.NewSFTP(vfs.SFTPConfig{ID: id, Address: address, Root: cfg.ExportPath, Username: auth.Username,
			Password: auth.Password, Passphrase: auth.Passphrase, PrivateKey: auth.PrivateKey, KnownHosts: []string{known}})
	case welcome.SourceFTP:
		return vfs.NewFTP(vfs.FTPConfig{ID: id, Address: address, Root: cfg.ExportPath, Username: auth.Username, Password: auth.Password, ExplicitTLS: cfg.UseTLS})
	case welcome.SourceJellyfin, welcome.SourceEmby:
		server := vfs.JellyfinConfig{ID: id, URL: cfg.URL, Token: token, UserID: cfg.UserID,
			MaxBitrateMbps: a.Config.Int(config.KeyMediaServerMaxBitrateMbps)}
		if cfg.Kind == welcome.SourceEmby {
			return vfs.NewEmby(server)
		}
		return vfs.NewJellyfin(server)
	case welcome.SourcePlex:
		return vfs.NewPlex(vfs.PlexConfig{ID: id, URL: cfg.URL, Token: token})
	default:
		return nil, fmt.Errorf("unsupported source kind %q", cfg.Kind)
	}
}

func (a *Application) AuthenticateJellyfinSource(ctx context.Context, kind welcome.SourceKind, serverURL, username, password string) (vfs.JellyfinAuthResult, error) {
	if kind != welcome.SourceJellyfin && kind != welcome.SourceEmby {
		return vfs.JellyfinAuthResult{}, fs.ErrInvalid
	}
	deviceID, err := a.syncDeviceID()
	if err != nil {
		return vfs.JellyfinAuthResult{}, err
	}
	return vfs.AuthenticateJellyfin(ctx, vfs.SourceKind(kind), serverURL, username, password, deviceID, nil)
}

func (a *Application) plexAuth() (*vfs.PlexAuth, error) {
	clientID, err := a.syncDeviceID()
	if err != nil {
		return nil, err
	}
	return vfs.NewPlexAuth(clientID, "", nil)
}

func (a *Application) StartPlexAuthPIN(ctx context.Context) (vfs.PlexPIN, string, error) {
	auth, err := a.plexAuth()
	if err != nil {
		return vfs.PlexPIN{}, "", err
	}
	pin, err := auth.CreatePIN(ctx)
	if err != nil {
		return vfs.PlexPIN{}, "", err
	}
	loginURL, err := auth.AuthorizationURL(pin, "")
	return pin, loginURL, err
}

func (a *Application) PollPlexAuthPIN(ctx context.Context, pinID int64) (token string, servers []vfs.PlexServer, ready bool, err error) {
	auth, err := a.plexAuth()
	if err != nil {
		return "", nil, false, err
	}
	pin, err := auth.PollPIN(ctx, pinID)
	if err != nil || pin.AuthToken == "" {
		return "", nil, false, err
	}
	servers, err = auth.ListServers(ctx, pin.AuthToken)
	return pin.AuthToken, servers, true, err
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (a *Application) AddVFSSource(ctx context.Context, cfg welcome.SourceConfig) (library.Source, error) {
	return a.saveVFSSource(ctx, "", cfg)
}

func (a *Application) UpdateVFSSource(ctx context.Context, id string, cfg welcome.SourceConfig) (library.Source, error) {
	if id == "" {
		return library.Source{}, fs.ErrInvalid
	}
	return a.saveVFSSource(ctx, id, cfg)
}

func (a *Application) saveVFSSource(ctx context.Context, id string, cfg welcome.SourceConfig) (library.Source, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return library.Source{}, err
	}
	defer done()
	if cfg.Kind == welcome.SourcePlugin && cfg.PluginID != "" && a.pluginHosts != nil {
		return a.configurePluginSource(ctx, id, cfg)
	}
	m := &a.media
	m.sourceMu.Lock()
	defer m.changes.notify()
	defer m.sourceMu.Unlock()
	if err := m.ctx.Err(); err != nil {
		return library.Source{}, err
	}
	isNew := id == ""
	var old library.Source
	if !isNew {
		var err error
		old, err = a.LibraryDB.GetSource(ctx, id)
		if err != nil {
			return old, err
		}
		if old.Kind == string(vfs.SourcePlugin) || id == "beeplayer.offline" || string(cfg.Kind) != old.Kind && !(cfg.Kind == "r2" && old.Kind == "s3") {
			return old, fs.ErrInvalid
		}
		if m.scans[id] != nil {
			return old, errors.New("source scan is in progress")
		}
	} else {
		id = mediaID()
	}
	cfg, supplied, err := sourceConfig(cfg)
	if err != nil {
		return old, err
	}
	var auth sourceCredentials
	if old.SecretRef != "" {
		if data, err := a.Secrets.Get(old.SecretRef); err == nil {
			if err := json.Unmarshal(data, &auth); err != nil {
				return old, err
			}
		} else if !errors.Is(err, mygo.ErrSecretNotFound) {
			return old, err
		}
	}
	auth = mergeCredentials(auth, supplied)
	p, err := a.providerForSource(ctx, id, cfg, auth)
	if err != nil {
		return old, err
	}
	settings, err := json.Marshal(cfg)
	if err != nil {
		p.Close()
		return old, err
	}
	ref := ""
	data, _ := json.Marshal(auth)
	empty, _ := json.Marshal(sourceCredentials{})
	if string(data) != string(empty) {
		ref = "vfs.source." + id + "." + mediaID()
		if err := a.Secrets.Set(ref, data); err != nil {
			p.Close()
			return old, err
		}
	}
	row := library.Source{ID: id, Kind: string(p.Kind()), Name: cfg.Name,
		Endpoint:   firstNonempty(cfg.URL, cfg.Endpoint, cfg.LocalPath, cfg.Host),
		ConfigJSON: string(settings), SecretRef: ref, ScanEnabled: true}
	if err := a.LibraryDB.PutSource(ctx, row); err != nil {
		p.Close()
		if ref != "" {
			_ = a.Secrets.Delete(ref)
		}
		return old, err
	}
	if previous := m.sources.Replace(p); previous != nil {
		mediaWarning("close replaced source", previous.Close())
	}
	if old.SecretRef != "" {
		mediaWarning("delete replaced source credential", a.Secrets.Delete(old.SecretRef))
	}
	delete(m.sourceErrors, id)
	m.liveSources[id] = row
	a.Downloads.Wake()
	if row.ScanEnabled && (isNew || a.Config.Bool(config.KeyLibraryAutoScan)) {
		scanCtx, done, err := a.startMediaWork()
		if err == nil {
			scan := m.beginSourceScan(id)
			go func() {
				defer done()
				_, err := a.runSourceScan(scanCtx, id, scan)
				mediaWarning("scan source", err)
			}()
		}
	}
	return row, nil
}

// Blank credential fields on edit keep the current keychain values.
func mergeCredentials(old, update sourceCredentials) sourceCredentials {
	old.Username = firstNonempty(update.Username, old.Username)
	old.Password = firstNonempty(update.Password, old.Password)
	old.APIKey = firstNonempty(update.APIKey, old.APIKey)
	old.Token = firstNonempty(update.Token, old.Token)
	if update.AccessKeyID != "" || update.SecretAccessKey != "" || update.SessionToken != "" {
		old.AccessKeyID = firstNonempty(update.AccessKeyID, old.AccessKeyID)
		old.SecretAccessKey = firstNonempty(update.SecretAccessKey, old.SecretAccessKey)
		old.SessionToken = update.SessionToken
	}
	old.Passphrase = firstNonempty(update.Passphrase, old.Passphrase)
	if len(update.PrivateKey) != 0 {
		old.PrivateKey = update.PrivateKey
	}
	return old
}

func (a *Application) DeleteVFSSource(ctx context.Context, id string) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	m := &a.media
	m.sourceMu.Lock()
	defer m.changes.notify()
	defer m.sourceMu.Unlock()
	row, err := a.LibraryDB.GetSource(ctx, id)
	if err != nil {
		return err
	}
	if m.scans[id] != nil || id == "beeplayer.offline" {
		return fs.ErrInvalid
	}
	if row.Kind == string(vfs.SourcePlugin) {
		a.deletePluginSource(ctx, row)
	}
	tasks, err := a.LibraryDB.ListDownloads(ctx)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task.SourceID == id && task.ParentID == "" {
			if err := a.Downloads.Delete(ctx, task.ID); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	if err := a.LibraryDB.DeleteSource(ctx, id); err != nil {
		return err
	}
	if p := m.sources.Remove(id); p != nil {
		mediaWarning("close source", p.Close())
	}
	delete(m.sourceErrors, id)
	delete(m.liveSources, id)
	delete(m.scanTimes, id)
	if row.SecretRef != "" {
		mediaWarning("delete source credential", a.Secrets.Delete(row.SecretRef))
	}
	return nil
}

func sourceSettings(row library.Source) (welcome.SourceConfig, error) {
	var cfg welcome.SourceConfig
	if row.ConfigJSON != "" {
		if err := json.Unmarshal([]byte(row.ConfigJSON), &cfg); err != nil {
			return cfg, err
		}
	}
	cfg.Name, cfg.Kind = row.Name, welcome.SourceKind(row.Kind)
	switch cfg.Kind {
	case welcome.SourceLocal:
		cfg.LocalPath = firstNonempty(cfg.LocalPath, row.Endpoint)
	case welcome.SourceS3:
		cfg.Endpoint = firstNonempty(cfg.Endpoint, row.Endpoint)
	case welcome.SourceWebDAV, welcome.SourceJellyfin, welcome.SourceEmby, welcome.SourcePlex:
		cfg.URL = firstNonempty(cfg.URL, row.Endpoint)
	default:
		cfg.Host = firstNonempty(cfg.Host, row.Endpoint)
	}
	return cfg, nil
}

func sameSourceSettings(a, b library.Source) bool {
	return a.Kind == b.Kind && a.ConfigJSON == b.ConfigJSON && a.Endpoint == b.Endpoint && a.SecretRef == b.SecretRef
}

func (a *Application) restoreSources(ctx context.Context, autoScan bool) {
	rows, err := a.LibraryDB.ListSources(ctx)
	if err != nil {
		mediaWarning("load sources", err)
		return
	}
	for _, row := range rows {
		if row.ID == "beeplayer.offline" {
			continue
		}
		if row.Kind == string(vfs.SourcePlugin) {
			if a.restorePluginSource(ctx, row) && autoScan && row.ScanEnabled && a.Config.Bool(config.KeyLibraryAutoScan) {
				rowID := row.ID
				a.mediaBackground(func(ctx context.Context) { _, err := a.ScanSource(ctx, rowID); mediaWarning("scan source", err) })
			}
			continue
		}
		a.restoreSource(ctx, row)
		if autoScan && row.ScanEnabled && a.Config.Bool(config.KeyLibraryAutoScan) {
			a.mediaBackground(func(ctx context.Context) { _, err := a.ScanSource(ctx, row.ID); mediaWarning("scan source", err) })
		}
	}
	m := &a.media
	m.sourceMu.Lock()
	for id, row := range m.liveSources {
		if _, err := a.LibraryDB.GetSource(ctx, id); errors.Is(err, fs.ErrNotExist) {
			if p := m.sources.Remove(id); p != nil {
				mediaWarning("close deleted source", p.Close())
			}
			if row.SecretRef != "" {
				mediaWarning("delete synchronized source credential", a.Secrets.Delete(row.SecretRef))
			}
			delete(m.liveSources, id)
			delete(m.sourceErrors, id)
		}
	}
	m.sourceMu.Unlock()
	m.changes.notify()
}

func (a *Application) restoreSource(ctx context.Context, row library.Source) {
	m := &a.media
	m.sourceMu.Lock()
	unchanged := sameSourceSettings(m.liveSources[row.ID], row)
	m.sourceMu.Unlock()
	if unchanged {
		return
	}
	dialCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cfg, err := sourceSettings(row)
	var auth sourceCredentials
	if err == nil && row.SecretRef != "" {
		var data []byte
		data, err = a.Secrets.Get(row.SecretRef)
		if err == nil {
			err = json.Unmarshal(data, &auth)
		}
	}
	var provider vfs.Provider
	if err == nil {
		provider, err = a.providerForSource(dialCtx, row.ID, cfg, auth)
	}
	m.sourceMu.Lock()
	defer m.changes.notify()
	defer m.sourceMu.Unlock()
	current, readErr := a.LibraryDB.GetSource(ctx, row.ID)
	if readErr != nil || !sameSourceSettings(current, row) || sameSourceSettings(m.liveSources[row.ID], row) {
		if err == nil {
			provider.Close()
		}
		return
	}
	if err != nil {
		if old := m.sources.Remove(row.ID); old != nil {
			mediaWarning("close unavailable source", old.Close())
		}
		delete(m.liveSources, row.ID)
		m.sourceErrors[row.ID] = err
		return
	}
	if previous := m.sources.Replace(provider); previous != nil {
		mediaWarning("close replaced source", previous.Close())
	}
	m.liveSources[row.ID] = row
	delete(m.sourceErrors, row.ID)
	a.Downloads.Wake()
}

func (a *Application) sourceProvider(ctx context.Context, id string) (vfs.Provider, error) {
	if a.Plugins != nil {
		_ = a.Plugins.TriggerActivation("onSource:" + id)
	}
	if p, ok := a.VFSRegistry.Get(id); ok {
		return p, nil
	}
	row, err := a.LibraryDB.GetSource(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.Kind == string(vfs.SourcePlugin) {
		if a.restorePluginSource(ctx, row) {
			if p, ok := a.VFSRegistry.Get(id); ok {
				return p, nil
			}
		}
		return nil, fs.ErrNotExist
	}
	if row.ID != "beeplayer.offline" {
		a.restoreSource(ctx, row)
		if p, ok := a.VFSRegistry.Get(id); ok {
			return p, nil
		}
		a.media.sourceMu.Lock()
		err = a.media.sourceErrors[id]
		a.media.sourceMu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return nil, fs.ErrNotExist
}

func (a *Application) ensureProviderRow(ctx context.Context, p vfs.Provider) error {
	if p.Kind() != vfs.SourcePlugin {
		return nil
	}
	if _, err := a.LibraryDB.GetSource(ctx, p.ID()); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return a.LibraryDB.PutSource(ctx, library.Source{ID: p.ID(), Name: providerName(p), Kind: string(p.Kind()), ScanEnabled: true})
}

func providerName(p vfs.Provider) string {
	if named, ok := p.(interface{ Name() string }); ok {
		return named.Name()
	}
	return p.ID()
}

func (a *Application) probeLibraryMedia(ctx context.Context, provider vfs.Provider, entry vfs.Entry) (*library.ProbedMedia, error) {
	local, ok := provider.(*vfs.Local)
	if !ok || a.FFmpeg == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	filename, err := local.PlaybackPath(ctx, entry.Path)
	if err != nil {
		return nil, err
	}
	metadata, err := a.FFmpeg.ProbeMediaMetadata(ctx, filename)
	if err != nil {
		return nil, err
	}
	probed := library.ProbedMedia(*metadata)
	return &probed, nil
}

type sourceScan struct {
	done   chan struct{}
	result library.ScanResult
	err    error
}

// beginSourceScan reserves the run while sourceMu is held.
func (m *mediaPlatform) beginSourceScan(id string) *sourceScan {
	scan := &sourceScan{done: make(chan struct{})}
	m.scans[id] = scan
	m.scanProgress[id] = library.ScanProgress{Phase: "scanning"}
	return scan
}

func (a *Application) ScanSource(ctx context.Context, id string) (library.ScanResult, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return library.ScanResult{}, err
	}
	defer done()
	if row, err := a.LibraryDB.GetSource(ctx, id); err == nil && !row.ScanEnabled && row.Kind != string(vfs.SourcePlugin) {
		return library.ScanResult{}, nil
	}
	m := &a.media
	m.sourceMu.Lock()
	if scan := m.scans[id]; scan != nil {
		m.sourceMu.Unlock()
		select {
		case <-ctx.Done():
			return library.ScanResult{}, ctx.Err()
		case <-scan.done:
			return scan.result, scan.err
		}
	}
	scan := m.beginSourceScan(id)
	m.sourceMu.Unlock()
	m.changes.notify()
	return a.runSourceScan(ctx, id, scan)
}

func (a *Application) runSourceScan(ctx context.Context, id string, scan *sourceScan) (result library.ScanResult, err error) {
	m := &a.media
	defer func() {
		m.sourceMu.Lock()
		if err == nil {
			delete(m.sourceErrors, id)
			m.scanTimes[id] = time.Now()
		} else {
			m.sourceErrors[id] = err
		}
		scan.result, scan.err = result, err
		delete(m.scans, id)
		delete(m.scanProgress, id)
		close(scan.done)
		m.sourceMu.Unlock()
		if a.pluginHosts != nil && err == nil {
			a.pluginHosts.emit("library.onScanFinished", map[string]any{"sourceId": id, "result": result})
		}
		m.changes.notify()
	}()
	p, err := a.sourceProvider(ctx, id)
	if err != nil {
		return library.ScanResult{}, err
	}
	if err := a.ensureProviderRow(ctx, p); err != nil {
		return library.ScanResult{}, err
	}
	var lastNotify time.Time
	var firstItemPublished bool
	result, err = a.Library.Scan(ctx, id, "", func(progress library.ScanProgress) {
		m.sourceMu.Lock()
		phaseChanged := m.scanProgress[id].Phase != progress.Phase
		m.scanProgress[id] = progress
		m.sourceMu.Unlock()
		now := time.Now()
		complete := progress.Phase == "scraping" && progress.ScrapeDone == progress.ScrapeTotal
		firstItem := progress.Updated > 0 && !firstItemPublished
		if firstItem || phaseChanged || complete || now.Sub(lastNotify) >= 150*time.Millisecond {
			firstItemPublished = firstItemPublished || firstItem
			lastNotify = now
			m.changes.notify()
		}
	})
	if result.ScrapeErr != nil {
		mediaWarning("scrape source metadata", result.ScrapeErr)
	}
	return result, err
}

func (a *Application) SourceScanProgress(id string) (library.ScanProgress, bool) {
	m := &a.media
	m.sourceMu.Lock()
	defer m.sourceMu.Unlock()
	progress, ok := m.scanProgress[id]
	return progress, ok
}

// ScanAllSources incrementally scans every enabled library source and plugin source.
func (a *Application) ScanAllSources(ctx context.Context) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	rows, err := a.LibraryDB.ListSources(ctx)
	if err != nil {
		return err
	}
	var scanErr error
	seen := make(map[string]bool)
	scanned := 0
	for _, row := range rows {
		seen[row.ID] = true
		if row.ID == "" || row.ID == "beeplayer.offline" || !row.ScanEnabled {
			continue
		}
		scanned++
		if _, err := a.ScanSource(ctx, row.ID); err != nil {
			scanErr = errors.Join(scanErr, err)
		}
	}
	for _, p := range a.VFSRegistry.List() {
		if p.Kind() == vfs.SourcePlugin && p.ID() != "" && !seen[p.ID()] {
			scanned++
			if _, err := a.ScanSource(ctx, p.ID()); err != nil {
				scanErr = errors.Join(scanErr, err)
			}
		}
	}
	if scanned == 0 {
		return errors.New(i18n.T("settings.library.scanNoSources"))
	}
	return scanErr
}
