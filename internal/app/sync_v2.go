package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var _ settings.SyncV2Controller = (*SyncV2Manager)(nil)
var _ syncv2.LocalStore = (*SyncV2Manager)(nil)

const (
	masterKeyRef     = "syncv2.master_key"
	masterKeyAccount = "master-key"
	localSyncState   = "local-v2"
)

// Settings displays these errors verbatim. Preserve the underlying protocol
// errors for callers without including their technical text in the UI.
type syncVaultError struct {
	cause   error
	message string
}

func (e syncVaultError) Error() string { return e.message }
func (e syncVaultError) Unwrap() error { return e.cause }

var errSyncKeychainUnavailable = errors.New("synchronizable keychain unavailable")

type syncKeychain interface {
	Get(context.Context, string) ([]byte, error)
	Set(context.Context, string, []byte) error
	Delete(context.Context, string) error
}

type platformSyncKeychain struct{}

// Apply sources before their credentials and playback references.
var syncDomains = [...]syncv2.Domain{
	syncv2.DomainLibrary, syncv2.DomainPlayback, syncv2.DomainSettings,
	syncv2.DomainPluginsReview, syncv2.DomainSecrets,
}

// SyncV2Manager owns the engine across configuration changes. run serializes
// reconfiguration and explicit requests. Engine callbacks only require local
// (projection and merge) or mu (scheduling and status), never run.
type SyncV2Manager struct {
	app              *Application
	db               *library.DB
	clock            *syncv2.Clock
	device           syncv2.DeviceInfo
	factory          func() syncv2.SyncTransport
	pollInterval     time.Duration
	wakeup           syncv2.LANWakeupBackend
	keychain         syncKeychain
	run              sync.Mutex
	lifecycle        sync.Mutex
	local            sync.Mutex
	mu               sync.Mutex
	foreground       bool
	engine           *syncv2.Engine
	transport        syncv2.SyncTransport
	domains          syncv2.DomainSet
	started, closed  bool
	scans            int
	checkpoints      map[string]uint64
	quick, playback  *time.Timer
	status           syncv2.StatusSnapshot
	listeners        map[int]func(syncv2.StatusSnapshot)
	next             int
	echo             map[config.Key]string
	remotePlaying    map[string]syncv2.NowPlayingPayload
	publishedPlaying *syncv2.NowPlayingPayload
	staleSelfPlaying bool
	nowPlayingTimer  *time.Timer
}

func newSyncV2Manager(a *Application, db *library.DB, device string, factory func() syncv2.SyncTransport) (*SyncV2Manager, error) {
	c, err := syncv2.NewClock(device)
	if err != nil {
		return nil, err
	}
	name := friendlyDeviceName()
	m := &SyncV2Manager{app: a, db: db, clock: c, factory: factory, keychain: platformSyncKeychain{},
		foreground:    true,
		device:        syncv2.DeviceInfo{DeviceID: device, Name: name, Platform: runtime.GOOS, AppVersion: Version},
		checkpoints:   map[string]uint64{},
		listeners:     map[int]func(syncv2.StatusSnapshot){},
		echo:          map[config.Key]string{},
		remotePlaying: map[string]syncv2.NowPlayingPayload{}}
	m.loadPersistedNowPlaying(context.Background())
	if factory == nil {
		m.factory = func() syncv2.SyncTransport { return syncv2.NewICloudTransport() }
		m.pollInterval = syncv2.DefaultForegroundPollInterval
		m.wakeup = syncv2.NewPlatformLANWakeupBackend()
		if mygo.App.IsReady() || a.startupAsync.Load() {
			// Lazy media initialization holds the media lock. Query activation
			// on the UI loop without waiting for it while holding that lock.
			m.foreground = false
			mygo.App.WhenReady(func() {
				active := mygo.App.IsActive()
				m.mu.Lock()
				m.foreground = active
				started := m.started && !m.closed
				m.mu.Unlock()
				if started {
					a.mediaBackground(func(context.Context) { m.applyForeground() })
				}
			})
		}
	}
	m.status.Channel = "off"
	m.status.CurrentDeviceID = device
	if m.online() {
		m.status.Channel = "icloud"
	}
	for _, k := range append(config.PortablePreferenceKeys(), config.KeyReviewFavoriteLUTs) {
		a.media.settingsOff = append(a.media.settingsOff, a.Config.Subscribe(k, m.preferenceChanged))
	}
	a.media.settingsOff = append(a.media.settingsOff, mygo.App.OnDidBecomeActive(m.NotifyForeground),
		mygo.App.OnDidResignActive(m.background), mygo.Power.OnResume(m.NotifyForeground), mygo.Power.OnSuspend(m.suspend))
	return m, nil
}

func (m *SyncV2Manager) domainEnabled(d syncv2.Domain) bool {
	return d.Valid() && (d != syncv2.DomainSecrets || m.HasEncryptionKey())
}

func (m *SyncV2Manager) enabled() syncv2.DomainSet {
	d := syncv2.DomainSet{}
	for _, domain := range syncDomains {
		if m.domainEnabled(domain) {
			d[domain] = true
		}
	}
	return d
}

func (m *SyncV2Manager) online() bool {
	return config.CloudSyncFeatureEnabled && m.app.Config.Bool(config.KeyCloudSyncEnabled) && m.app.Config.String(config.KeySyncV2Transport) == "icloud"
}

func (m *SyncV2Manager) Status() syncv2.StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	s.CurrentDeviceID = m.device.DeviceID
	s.Devices = slices.Clone(s.Devices)
	s.ClockDriftWarn = m.clock.DriftWarning()
	return s
}

func (m *SyncV2Manager) SubscribeStatus(fn func(syncv2.StatusSnapshot)) func() {
	if fn == nil {
		return func() {}
	}
	m.mu.Lock()
	m.next++
	id := m.next
	m.listeners[id] = fn
	m.mu.Unlock()
	fn(m.Status())
	return func() { m.mu.Lock(); delete(m.listeners, id); m.mu.Unlock() }
}

func (m *SyncV2Manager) publish(s syncv2.StatusSnapshot) {
	if s.CurrentDeviceID == "" {
		s.CurrentDeviceID = m.device.DeviceID
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.status = s
	listeners := slices.Collect(maps.Values(m.listeners))
	m.mu.Unlock()
	for _, f := range listeners {
		f(s)
	}
}

func (m *SyncV2Manager) dropEngine() {
	m.mu.Lock()
	old := m.engine
	m.engine = nil
	m.started = false
	m.transport = nil
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (m *SyncV2Manager) getTransport() syncv2.SyncTransport {
	if m.transport == nil {
		m.transport = m.factory()
	}
	return m.transport
}

func newVaultSalt() string {
	var salt [16]byte
	rand.Read(salt[:])
	return base64.StdEncoding.EncodeToString(salt[:])
}

func (m *SyncV2Manager) configureVault(ctx context.Context, opts *syncv2.EngineOptions) error {
	cfg := m.app.Config
	vault, err := opts.Transport.FetchVaultMeta(ctx)
	fresh := errors.Is(err, syncv2.ErrRecordNotFound)
	if err != nil && !fresh {
		return err
	}
	if fresh {
		// Reuse metadata from explicit offline setup or a previous failed start.
		vault.VaultID = cfg.String(config.KeySyncV2VaultID)
		if vault.VaultID == "" {
			vault.VaultID = "vlt_" + mediaID()
		}
		vault.KDF = syncv2.KDFParams{Algorithm: syncv2.KDFRecoveryKey, SaltB64: cfg.String(config.KeySyncV2VaultSalt)}
		if vault.KDF.SaltB64 == "" {
			vault.KDF.SaltB64 = newVaultSalt()
		} else if cfg.String(config.KeySyncV2KDFMode) == "passphrase" {
			vault.KDF.Algorithm = syncv2.KDFPBKDF2
			vault.KDF.Iterations = syncv2.DefaultPBKDF2Iterations
		}
	}
	opts.VaultID = vault.VaultID
	if vault.KDF.Algorithm == syncv2.EncNone {
		// An existing plaintext vault cannot be upgraded in place. Never
		// silently downgrade an encrypted client or erase the other devices.
		id := cfg.String(config.KeySyncV2VaultID)
		if cfg.Bool(config.KeySyncV2E2EEEnabled) || id != "" && id != vault.VaultID {
			return syncVaultError{syncv2.ErrVaultMismatch, "The existing iCloud vault is unencrypted. Back up your data before resetting it to enable encryption."}
		}
		return cfg.Set(config.KeySyncV2VaultID, vault.VaultID)
	}
	mode := syncv2.KDFRecoveryKey
	switch vault.KDF.Algorithm {
	case syncv2.KDFRecoveryKey:
		if vault.KDF.Iterations != 0 {
			return syncv2.ErrVaultMismatch
		}
	case syncv2.KDFPBKDF2:
		if vault.KDF.Iterations != syncv2.DefaultPBKDF2Iterations {
			return syncv2.ErrVaultMismatch
		}
		mode = "passphrase"
	default:
		return syncv2.ErrVaultMismatch
	}
	salt, err := base64.StdEncoding.DecodeString(vault.KDF.SaltB64)
	if err != nil || len(salt) != 16 {
		return syncv2.ErrInvalidKey
	}
	key, err := m.resolveMasterKey(ctx, opts.Transport, vault, salt, fresh)
	if err != nil {
		return err
	}
	defer clear(key)
	keys, err := syncv2.DeriveSubkeys(key, salt)
	if err != nil {
		return err
	}
	if err := m.storeMasterKey(ctx, key, vault.VaultID, vault.KDF.SaltB64, mode); err != nil {
		return err
	}
	for _, account := range []string{masterKeyAccount + "." + vault.VaultID, masterKeyAccount} {
		err := m.writeMasterKey(ctx, account, key)
		if errors.Is(err, errSyncKeychainUnavailable) {
			break // The local copy is sufficient on unsigned and non-Apple builds.
		}
		if err != nil {
			return err
		}
	}
	opts.Keys, opts.KDF = &keys, vault.KDF
	return nil
}

// Only an absent manifest permits generating a key. A second device may see
// CloudKit data before iCloud Keychain has delivered the matching credential.
func (m *SyncV2Manager) resolveMasterKey(ctx context.Context, t syncv2.SyncTransport, vault syncv2.VaultManifest, salt []byte, fresh bool) ([]byte, error) {
	scoped := masterKeyAccount + "." + vault.VaultID
	accounts := []string{scoped, masterKeyAccount, masterKeyRef}
	if fresh {
		accounts = accounts[1:]
		if vault.KDF.Algorithm == syncv2.KDFPBKDF2 {
			// An explicitly set passphrase is bound to this local salt.
			accounts = []string{masterKeyRef}
		}
	}
	// Fetch one authenticated sample for all candidates, only if needed.
	sample := sync.OnceValues(func() (*syncv2.Envelope, error) {
		return vaultSample(ctx, t, vault)
	})
	for _, account := range accounts {
		key, err := m.readMasterKey(ctx, account)
		if errors.Is(err, errSyncKeychainUnavailable) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if key == nil {
			continue
		}
		if fresh {
			return key, nil
		}
		env, err := sample()
		if err != nil {
			clear(key)
			return nil, err
		}
		if env != nil {
			if err := verifyVaultKey(*env, vault.VaultID, salt, key); err != nil {
				clear(key)
				if errors.Is(err, syncv2.ErrInvalidKey) {
					continue
				}
				return nil, err
			}
			return key, nil
		}
		// A completely empty vault has no authenticated payload yet. Don't
		// join it with an unverified key known to belong to another vault.
		id := m.app.Config.String(config.KeySyncV2VaultID)
		if account == scoped || id == "" || id == vault.VaultID {
			return key, nil
		}
		clear(key)
	}
	if vault.KDF.Algorithm == syncv2.KDFPBKDF2 {
		return nil, syncv2.ErrEncryptionRequired
	}
	if !fresh {
		return nil, syncVaultError{syncv2.ErrEncryptionRequired, "Turn on iCloud Keychain in System Settings on both devices, then try again once the encryption key syncs automatically."}
	}
	return syncv2.GenerateRecoveryKey()
}

func (m *SyncV2Manager) connect(ctx context.Context) (*syncv2.Engine, error) {
	if !m.online() {
		return nil, syncv2.ErrICloudUnavailable
	}
	m.mu.Lock()
	e, closed := m.engine, m.closed
	m.mu.Unlock()
	if closed {
		return nil, fs.ErrClosed
	}
	if e != nil && maps.Equal(m.enabled(), m.domains) {
		return e, nil
	}
	if e != nil {
		m.dropEngine()
	}
	t := m.getTransport()
	if err := t.Available(ctx); err != nil {
		m.publish(syncv2.SyncState{Channel: t.ID(), ICloudReason: err.Error(), LastError: err.Error()})
		return nil, err
	}
	opts := syncv2.EngineOptions{Device: m.device, Store: m, Clock: m.clock, Transport: t,
		ForegroundPollInterval: m.pollInterval, Wakeup: m.wakeup}
	if err := m.configureVault(ctx, &opts); err != nil {
		return nil, err
	}
	// Bootstrap may have just installed the key required by the secrets domain.
	opts.Domains = m.enabled()
	if opts.Keys != nil && !opts.Domains.Enabled(syncv2.DomainSecrets) {
		return nil, syncv2.ErrEncryptionRequired
	}
	e, err := syncv2.NewEngine(opts)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.stopReconnectTimers()
	m.engine, m.domains = e, opts.Domains
	for range m.scans {
		e.BeginLibraryScan()
	}
	m.mu.Unlock()
	e.SubscribeStatus(m.publish)
	return e, nil
}

func (m *SyncV2Manager) ReloadConfig(ctx context.Context) error {
	m.run.Lock()
	defer m.run.Unlock()
	m.dropEngine()
	if !m.online() {
		m.publish(syncv2.SyncState{Channel: "off"})
		return nil
	}
	return m.sync(ctx, true)
}

func (m *SyncV2Manager) SyncNow(ctx context.Context) error {
	m.run.Lock()
	defer m.run.Unlock()
	return m.sync(ctx, true)
}

func (m *SyncV2Manager) sync(ctx context.Context, manual bool) (err error) {
	defer func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			s := m.Status()
			s.LastError = err.Error()
			m.publish(s)
		}
	}()
	e, err := m.connect(ctx)
	if err != nil {
		return err
	}
	// Reconcile existing rows before the first pull. Unset defaults on a new
	// device must never be interpreted as edits to the user's preferences.
	first := !m.started
	if first || manual {
		for _, domain := range syncDomains {
			// A fresh plugin installation carries defaults. Give a previously
			// synced enabled state and public preferences a chance to arrive first.
			if first && domain == syncv2.DomainPluginsReview {
				continue
			}
			if m.domains.Enabled(domain) {
				if err = m.capture(ctx, domain, nil); err != nil {
					return err
				}
			}
		}
		if m.domains.Enabled(syncv2.DomainLibrary) {
			if err = m.seedIndexes(ctx); err != nil {
				return err
			}
		}
	}
	if first {
		if err = e.Register(ctx); err != nil {
			// A competing first writer may have won. Re-read its vault on retry.
			m.dropEngine()
			return err
		}
		m.mu.Lock()
		m.started = true
		m.mu.Unlock()
		m.applyForeground()
		if err = e.PullRemote(ctx); err != nil {
			e.NotifyForeground()
			return err
		}
		if m.domains.Enabled(syncv2.DomainPluginsReview) {
			if err = m.capture(ctx, syncv2.DomainPluginsReview, nil); err != nil {
				return err
			}
		}
		if err = e.PushPending(ctx); err != nil {
			return err
		}
	} else if manual {
		if err = e.SyncNow(ctx); err != nil {
			return err
		}
	} else {
		e.NotifyForeground()
		if n, err := m.PendingCount(ctx, m.domains); err == nil && n > 0 {
			e.NotifyQuickChange()
		}
	}
	return m.pushIndexes(ctx, e)
}

// Apply the latest state even if activation, suspension and startup overlapped.
// Native discovery can call back through the UI loop. Keep it off that loop
// and outside mu so Status never waits for a plugin call.
func (m *SyncV2Manager) applyForeground() {
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	m.mu.Lock()
	e, started, active := m.engine, m.started, m.foreground
	m.mu.Unlock()
	if started {
		e.SetForeground(active)
	}
}

func (m *SyncV2Manager) NotifyForeground() {
	m.mu.Lock()
	m.foreground = true
	m.mu.Unlock()
	m.requestSync()
}

// Launch and disconnected edits also use this path. A retry while suspended
// must not count as activation or restart discovery.
func (m *SyncV2Manager) requestSync() {
	if !m.online() {
		return
	}
	m.app.mediaBackground(func(ctx context.Context) {
		m.applyForeground()
		m.run.Lock()
		defer m.run.Unlock()
		mediaWarning("sync foreground", m.sync(ctx, false))
	})
}

func (m *SyncV2Manager) NotifyPlaybackEvent(event string) {
	switch event {
	case syncv2.PlaybackStart, syncv2.PlaybackPause, syncv2.PlaybackEpisodeChange, syncv2.PlaybackExit, syncv2.PlaybackBackground:
	default:
		return
	}
	m.mu.Lock()
	if m.closed || !m.online() {
		m.mu.Unlock()
		return
	}
	if m.engine != nil {
		m.engine.NotifyPlaybackEvent(event)
		m.mu.Unlock()
		return
	}
	// A launch without iCloud access has no engine yet. Retry on the next
	// actual playback event, with the same debounce as a connected engine.
	if event == syncv2.PlaybackPause || event == syncv2.PlaybackStart {
		if m.playback != nil {
			m.playback.Stop()
		}
		m.playback = time.AfterFunc(syncv2.PlaybackDebounce, m.requestSync)
		m.mu.Unlock()
		return
	}
	m.stopReconnectTimers()
	m.mu.Unlock()
	m.requestSync()
}

func (m *SyncV2Manager) NotifyQuickChange() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || !m.online() {
		return
	}
	if m.engine != nil {
		m.engine.NotifyQuickChange()
		return
	}
	if m.quick != nil {
		m.quick.Stop()
	}
	m.quick = time.AfterFunc(syncv2.QuickChangeDebounce, m.requestSync)
}

func (m *SyncV2Manager) background() {
	m.mu.Lock()
	m.foreground = false
	m.mu.Unlock()
	m.app.mediaBackground(func(ctx context.Context) {
		m.applyForeground()
		if !m.online() {
			return
		}
		for _, d := range []syncv2.Domain{syncv2.DomainPlayback, syncv2.DomainSettings, syncv2.DomainPluginsReview, syncv2.DomainSecrets} {
			if m.domainEnabled(d) {
				mediaWarning("capture before suspend", m.capture(ctx, d, nil))
			}
		}
		m.NotifyPlaybackEvent(syncv2.PlaybackBackground)
	})
}

func (m *SyncV2Manager) suspend() {
	m.mu.Lock()
	m.foreground = false
	m.mu.Unlock()
	m.app.mediaBackground(func(ctx context.Context) {
		m.applyForeground()
		if !m.online() {
			return
		}
		mediaWarning("clear now playing before suspend", m.UpdateNowPlaying(ctx, nil))
		for _, d := range []syncv2.Domain{syncv2.DomainPlayback, syncv2.DomainSettings, syncv2.DomainPluginsReview, syncv2.DomainSecrets} {
			if m.domainEnabled(d) {
				mediaWarning("capture before suspend", m.capture(ctx, d, nil))
			}
		}
		m.NotifyPlaybackEvent(syncv2.PlaybackBackground)
	})
}

// Caller holds mu.
func (m *SyncV2Manager) stopReconnectTimers() {
	if m.quick != nil {
		m.quick.Stop()
		m.quick = nil
	}
	if m.playback != nil {
		m.playback.Stop()
		m.playback = nil
	}
	if m.nowPlayingTimer != nil {
		m.nowPlayingTimer.Stop()
		m.nowPlayingTimer = nil
	}
}

func (m *SyncV2Manager) close() {
	m.run.Lock()
	defer m.run.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	mediaWarning("clear now playing on close", m.clearNowPlayingBeforeClose(ctx))
	m.mu.Lock()
	m.closed = true
	m.stopReconnectTimers()
	clear(m.listeners)
	e := m.engine
	m.mu.Unlock()
	if e != nil && m.started && m.online() {
		if n, _ := m.PendingCount(ctx, m.domains); n > 0 {
			mediaWarning("flush sync", e.PushPending(ctx))
		}
	}
	m.dropEngine()
}

func (m *SyncV2Manager) RemoveDevice(ctx context.Context, id string) error {
	m.run.Lock()
	defer m.run.Unlock()
	if _, err := m.connect(ctx); err != nil {
		return err
	}
	if err := m.transport.RemoveDevice(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	_, removedPlaying := m.remotePlaying[id]
	delete(m.remotePlaying, id)
	snapshot := maps.Clone(m.remotePlaying)
	m.armNowPlayingTimerLocked()
	m.mu.Unlock()
	if removedPlaying {
		mediaWarning("persist remote now playing", m.saveRemoteNowPlaying(ctx, snapshot))
		m.app.media.changes.notifyUI()
	}
	s := m.Status()
	s.Devices = slices.DeleteFunc(s.Devices, func(d syncv2.DeviceInfo) bool { return d.DeviceID == id })
	m.publish(s)
	return nil
}

func (m *SyncV2Manager) ResetRemoteVault(ctx context.Context) error {
	m.run.Lock()
	defer m.run.Unlock()
	t := m.getTransport()
	m.dropEngine()
	if err := t.Available(ctx); err != nil {
		return err
	}
	if err := t.ResetVault(ctx); err != nil {
		return err
	}
	if err := m.app.Config.Set(config.KeySyncV2VaultID, "vlt_"+mediaID()); err != nil {
		return err
	}
	m.mu.Lock()
	clear(m.remotePlaying)
	m.publishedPlaying = nil
	m.staleSelfPlaying = false
	if m.nowPlayingTimer != nil {
		m.nowPlayingTimer.Stop()
		m.nowPlayingTimer = nil
	}
	m.mu.Unlock()
	_ = m.SetCursor(ctx, "now-playing", "remote", "")
	for _, domain := range syncDomains {
		if err := m.SetCursor(ctx, localSyncState, string(domain), ""); err != nil {
			return err
		}
	}
	m.publish(syncv2.SyncState{Channel: t.ID(), ICloudAvailable: true})
	return nil
}

func (m *SyncV2Manager) HasEncryptionKey() bool {
	if !m.app.Config.Bool(config.KeySyncV2E2EEEnabled) || m.app.Secrets == nil {
		return false
	}
	key, err := m.app.Secrets.Get(masterKeyRef)
	defer clear(key)
	return err == nil && len(key) == 32
}

func (m *SyncV2Manager) GenerateRecoveryKey() (string, error) {
	key, err := syncv2.GenerateRecoveryKey()
	if err != nil {
		return "", err
	}
	defer clear(key)
	return syncv2.FormatRecoveryKey(key), nil
}

func (m *SyncV2Manager) SetRecoveryKey(ctx context.Context, formatted string) error {
	key, err := syncv2.ParseRecoveryKey(formatted)
	if err != nil {
		return err
	}
	defer clear(key)
	return m.setKey(ctx, key, "")
}

func (m *SyncV2Manager) SetPassphrase(ctx context.Context, passphrase string) error {
	if strings.TrimSpace(passphrase) == "" {
		return syncv2.ErrInvalidKey
	}
	return m.setKey(ctx, nil, passphrase)
}

// Use an existing authenticated envelope even if the local cursor is current.
func vaultSample(ctx context.Context, t syncv2.SyncTransport, manifest syncv2.VaultManifest) (*syncv2.Envelope, error) {
	cursor := ""
	for {
		page, err := t.PullDeltas(ctx, cursor, 100)
		if err != nil {
			return nil, err
		}
		if len(page.Batches) > 0 {
			return &page.Batches[0].Envelope, nil
		}
		// Bootstrap reads only vault-meta. Keep a checkpoint from the change
		// stream for key verification even when the vault has no delta batches.
		if len(manifest.Checkpoints) == 0 && len(page.Checkpoints) > 0 {
			manifest.Checkpoints = page.Checkpoints
		}
		if !page.HasMore {
			if len(manifest.Checkpoints) == 0 {
				if page.ResyncRequired {
					return nil, syncv2.ErrResyncRequired
				}
				return nil, nil
			}
			env, err := t.PullCheckpoint(ctx, manifest.Checkpoints[0].Scope)
			return &env, err
		}
		if page.NextCursor == cursor || page.NextCursor == "" {
			return nil, syncv2.ErrInvalidRecord
		}
		cursor = page.NextCursor
	}
}

func verifyVaultKey(env syncv2.Envelope, vaultID string, salt, key []byte) error {
	if env.VaultID != vaultID || env.Enc != syncv2.EncAES256GCMHKDF {
		return syncv2.ErrVaultMismatch
	}
	keys, err := syncv2.DeriveSubkeys(key, salt)
	if err != nil {
		return err
	}
	raw, err := syncv2.OpenEnvelope(&keys, env)
	clear(raw)
	if err != nil {
		return syncv2.ErrInvalidKey
	}
	return nil
}

func (m *SyncV2Manager) setKey(ctx context.Context, key []byte, passphrase string) error {
	m.run.Lock()
	defer m.run.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	cfg := m.app.Config
	mode, algorithm := syncv2.KDFRecoveryKey, syncv2.KDFRecoveryKey
	if passphrase != "" {
		mode, algorithm = "passphrase", syncv2.KDFPBKDF2
	}
	var existing *syncv2.VaultManifest
	id, saltText := cfg.String(config.KeySyncV2VaultID), cfg.String(config.KeySyncV2VaultSalt)
	if m.online() {
		t := m.getTransport()
		if err := t.Available(ctx); err == nil {
			remote, err := t.FetchManifest(ctx)
			if err == nil {
				// Vault metadata is immutable. Switching modes requires the explicit
				// reset action, never an implicit delete of other devices' records.
				if remote.KDF.Algorithm != algorithm || remote.KDF.SaltB64 == "" || algorithm == syncv2.KDFPBKDF2 && remote.KDF.Iterations != syncv2.DefaultPBKDF2Iterations {
					return syncv2.ErrVaultMismatch
				}
				id, saltText = remote.VaultID, remote.KDF.SaltB64
				existing = &remote
			} else if !errors.Is(err, syncv2.ErrRecordNotFound) {
				return err
			}
		}
	}
	if id == "" {
		id = "vlt_" + mediaID()
	}
	if saltText == "" {
		saltText = newVaultSalt()
	}
	salt, err := base64.StdEncoding.DecodeString(saltText)
	if err != nil || len(salt) != 16 {
		return syncv2.ErrInvalidKey
	}
	if passphrase != "" {
		key, err = syncv2.DeriveMasterKeyFromPassphrase(passphrase, salt, syncv2.DefaultPBKDF2Iterations)
		if err != nil {
			return err
		}
		defer clear(key)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if existing != nil {
		env, err := vaultSample(ctx, m.getTransport(), *existing)
		if err != nil {
			return err
		}
		if env != nil {
			if err := verifyVaultKey(*env, id, salt, key); err != nil {
				return err
			}
		}
	}
	m.dropEngine()
	// Offline keys stay local until connect can check the remote manifest.
	return m.storeMasterKey(ctx, key, id, saltText, mode)
}

// Missing and malformed items cannot unlock a vault. Propagate other errors
// (for example a locked keychain) so they can never trigger key generation.
func (m *SyncV2Manager) readMasterKey(ctx context.Context, account string) ([]byte, error) {
	var key []byte
	var err error
	if account == masterKeyRef {
		if m.app.Secrets == nil {
			return nil, syncv2.ErrEncryptionRequired
		}
		key, err = m.app.Secrets.Get(masterKeyRef)
	} else {
		key, err = m.keychain.Get(ctx, account)
	}
	if err == nil && len(key) == 32 {
		return key, nil
	}
	clear(key)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, mygo.ErrSecretNotFound) || errors.Is(err, syncv2.ErrInvalidKey) {
		return nil, nil
	}
	return nil, err
}

// Avoid publishing identical Keychain updates to every device on each launch.
func (m *SyncV2Manager) writeMasterKey(ctx context.Context, account string, key []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	saved, err := m.readMasterKey(ctx, account)
	if err != nil {
		return err
	}
	defer clear(saved)
	if hmac.Equal(saved, key) {
		return nil
	}
	if account == masterKeyRef {
		return m.app.Secrets.Set(masterKeyRef, key)
	}
	return m.keychain.Set(ctx, account, key)
}

func (m *SyncV2Manager) storeMasterKey(ctx context.Context, key []byte, id, saltText, mode string) error {
	if err := m.writeMasterKey(ctx, masterKeyRef, key); err != nil {
		return err
	}
	for _, kv := range []struct {
		k config.Key
		v any
	}{{config.KeySyncV2VaultID, id}, {config.KeySyncV2VaultSalt, saltText}, {config.KeySyncV2KDFMode, mode}, {config.KeySyncV2E2EEEnabled, true}} {
		if err := m.app.Config.Set(kv.k, kv.v); err != nil {
			return err
		}
	}
	return nil
}

func (m *SyncV2Manager) DisableEncryption(ctx context.Context) error {
	m.run.Lock()
	defer m.run.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.dropEngine()
	for _, k := range []config.Key{config.KeySyncV2DomainSecrets, config.KeySyncV2E2EEEnabled} {
		if err := m.app.Config.Set(k, false); err != nil {
			return err
		}
	}
	if err := m.app.Secrets.Delete(masterKeyRef); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		return err
	}
	return m.app.Config.Set(config.KeySyncV2VaultSalt, "")
}

// Revision metadata supplements the database's live clocks for resources such
// as profiles and keychain entries that have no local timestamp. Only digests
// and clocks go to SQLite. Secret values are resolved just before sealing.
type syncRevision struct {
	HLC     syncv2.HLC `json:"hlc"`
	Hash    string     `json:"hash,omitempty"`
	Deleted bool       `json:"deleted,omitempty"`
}
type syncRevisions map[string]syncRevision

func entity(op syncv2.SyncOp) string { return op.Kind + "\x00" + op.EntityKey }
func (m *SyncV2Manager) revisions(ctx context.Context, d syncv2.Domain) (syncRevisions, error) {
	s, err := m.GetCursor(ctx, localSyncState, string(d))
	r := syncRevisions{}
	if err == nil && s != "" {
		err = json.Unmarshal([]byte(s), &r)
	}
	return r, err
}

func (m *SyncV2Manager) saveRevisions(ctx context.Context, d syncv2.Domain, r syncRevisions) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return m.SetCursor(ctx, localSyncState, string(d), string(b))
}

func (m *SyncV2Manager) digest(op syncv2.SyncOp) (string, error) {
	if op.Domain == syncv2.DomainSecrets {
		key, err := m.app.Secrets.Get(masterKeyRef)
		if err != nil {
			return "", err
		}
		defer clear(key)
		mac := hmac.New(sha256.New, key)
		mac.Write(op.Payload)
		return hex.EncodeToString(mac.Sum(nil)), nil
	}
	h := sha256.Sum256(op.Payload)
	return hex.EncodeToString(h[:]), nil
}

func fromRow(row library.OutboxEntry) (syncv2.SyncOp, error) {
	h, err := syncv2.ParseHLC(row.HLC)
	return syncv2.SyncOp{ID: row.ID, Domain: syncv2.Domain(row.Domain), Kind: row.Kind, EntityKey: row.EntityKey, HLC: h, Deleted: row.Deleted, Payload: row.Payload}, err
}

func toRow(op syncv2.SyncOp) library.OutboxEntry {
	return library.OutboxEntry{ID: op.ID, Domain: string(op.Domain), Kind: op.Kind, EntityKey: op.EntityKey, HLC: op.HLC.String(), Deleted: op.Deleted, Payload: op.Payload}
}

func (m *SyncV2Manager) enqueue(ctx context.Context, op syncv2.SyncOp) error {
	if op.Deleted && op.Kind != syncv2.KindNowPlaying {
		if err := m.db.RecordSyncTombstoneV2(ctx, string(op.Domain), op.Kind, op.EntityKey, op.HLC.String(), time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	if op.Domain == syncv2.DomainSecrets {
		op.Payload = nil
	}
	return m.db.EnqueueSyncOp(ctx, toRow(op))
}

func (m *SyncV2Manager) GetCursor(ctx context.Context, t, s string) (string, error) {
	return m.db.GetSyncCursor(ctx, t, s)
}

func (m *SyncV2Manager) SetCursor(ctx context.Context, t, s, v string) error {
	return m.db.SetSyncCursor(ctx, t, s, v)
}

func (m *SyncV2Manager) GCTombstones(ctx context.Context, before int64) error {
	m.local.Lock()
	defer m.local.Unlock()
	if _, err := m.db.GCTombstonesV2(ctx, before); err != nil {
		return err
	}
	for _, domain := range syncDomains {
		r, err := m.revisions(ctx, domain)
		if err != nil {
			return err
		}
		n := len(r)
		maps.DeleteFunc(r, func(_ string, x syncRevision) bool { return x.Deleted && int64(x.HLC.PhysicalMS) < before })
		if n != len(r) {
			if err = m.saveRevisions(ctx, domain, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *SyncV2Manager) AckOutbox(ctx context.Context, sent []syncv2.SyncOp) error {
	rows := make([]library.OutboxEntry, 0, len(sent))
	for _, op := range sent {
		rows = append(rows, toRow(op))
	}
	return m.db.DeleteSyncOutboxKeys(ctx, rows)
}

func (m *SyncV2Manager) PendingCount(ctx context.Context, domains syncv2.DomainSet) (int, error) {
	rows, err := m.db.ListSyncOutbox(ctx, 0)
	n := 0
	for _, row := range rows {
		if domains.Enabled(syncv2.Domain(row.Domain)) {
			n++
		}
	}
	return n, err
}

func (m *SyncV2Manager) ReadOutbox(ctx context.Context, domains syncv2.DomainSet, limit int) ([]syncv2.SyncOp, error) {
	if domains.Enabled(syncv2.DomainSecrets) && !m.HasEncryptionKey() {
		return nil, syncv2.ErrEncryptionRequired
	}
	rows, err := m.db.ListSyncOutbox(ctx, 0)
	if err != nil {
		return nil, err
	}
	var out []syncv2.SyncOp
	var secrets map[string]json.RawMessage
	enabled := m.enabled()
	for _, row := range rows {
		d := syncv2.Domain(row.Domain)
		if !domains.Enabled(d) || !enabled.Enabled(d) {
			continue
		}
		op, err := fromRow(row)
		if err != nil {
			return nil, err
		}
		if !allowedOp(op) {
			continue
		}
		if d == syncv2.DomainSecrets && !op.Deleted {
			if secrets == nil {
				ops, err := m.secretOps(ctx)
				if err != nil {
					return nil, err
				}
				secrets = map[string]json.RawMessage{}
				for _, o := range ops {
					secrets[o.EntityKey] = o.Payload
				}
			}
			op.Payload = secrets[op.EntityKey]
			if len(op.Payload) == 0 {
				continue
			}
		}
		out = append(out, op)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out, nil
}

func portable(k config.Key) bool {
	return config.IsPortableKey(k) && !config.IsProtectedKey(k) && !config.IsSecretKey(k)
}

// Keep the existing sync entity so previously recorded revisions still apply.
func preferenceSyncID(k config.Key) string {
	if k == config.KeySubtitleMatching {
		return compat.LegacySubtitlePreference
	}
	return string(k)
}

func preferenceKeyForSync(id string) config.Key {
	if id == compat.LegacySubtitlePreference {
		return config.KeySubtitleMatching
	}
	return config.Key(id)
}

func allowedOp(op syncv2.SyncOp) bool {
	k := op.EntityKey
	if k == "" || strings.ContainsRune(k, 0) {
		return false
	}
	switch op.Domain {
	case syncv2.DomainPlayback:
		if op.Kind == syncv2.KindNowPlaying {
			if !syncv2.ValidDeviceID(k) {
				return false
			}
			if op.Deleted {
				return true
			}
			var np syncv2.NowPlayingPayload
			return json.Unmarshal(op.Payload, &np) == nil && np.Valid(k)
		}
		return !strings.ContainsAny(k, "/\\") && (op.Kind == library.SyncKindWatch || op.Kind == library.SyncKindFavorite || op.Kind == library.SyncKindCatalog || op.Kind == library.SyncKindCatalogPlay)
	case syncv2.DomainLibrary:
		if op.Kind == library.SyncKindWork || op.Kind == library.SyncKindWorkSeason {
			return !op.Deleted && !strings.ContainsAny(k, "/\\")
		}
		if op.Kind != library.SyncKindSource {
			return false
		}
		var s library.SyncSourceValue
		return op.Deleted || json.Unmarshal(op.Payload, &s) == nil && library.IsConfigSyncableSourceKind(s.Kind)
	case syncv2.DomainSettings:
		switch op.Kind {
		case "preference":
			return portable(preferenceKeyForSync(k))
		case "keybinding":
			return !keybind.IsBuiltin(k) && !strings.ContainsAny(k, "/\\")
		case "ai_memory":
			return validAIMemoryOp(op)
		case "ai_memory_enabled":
			if k != "enabled" {
				return false
			}
			if op.Deleted {
				return true
			}
			var enabled bool
			return json.Unmarshal(op.Payload, &enabled) == nil
		case "ai_skill":
			return validAISkillOp(op)
		case "ai_skill_pref":
			return validAISkillPrefOp(op)
		case "ai_skill_extraction":
			if k != "config" {
				return false
			}
			if op.Deleted {
				return true
			}
			var opt harness.SkillExtraction
			return json.Unmarshal(op.Payload, &opt) == nil && opt.MinToolCalls >= 3 && opt.MinToolCalls <= 15
		case "ai_permission_mode":
			if k != "default" {
				return false
			}
			if op.Deleted {
				return true
			}
			var mode string
			return json.Unmarshal(op.Payload, &mode) == nil && harness.ParseObservedPermissionMode(mode) != ""
		case "ai_provider":
			return validAIProviderOp(op)
		case "ai_mcp_server":
			return validAIMCPServerOp(op)
		}
		return false
	case syncv2.DomainPluginsReview:
		return op.Kind == "plugin" || op.Kind == "review_clips" || op.Kind == "review_subclips" || op.Kind == "review_markers" || op.Kind == "lut_favorites" && k == string(config.KeyReviewFavoriteLUTs)
	case syncv2.DomainSecrets:
		return op.Kind == "credential" && (slices.Contains(serviceSecrets, k) || strings.HasPrefix(k, "source:") || strings.HasPrefix(k, "byok:") || strings.HasPrefix(k, "mcp:"))
	}
	return false
}

// capture diffs a local projection against the last observed revisions. A
// selective event must not publish unrelated in-progress playback positions.
func (m *SyncV2Manager) capture(ctx context.Context, d syncv2.Domain, selectOp func(syncv2.SyncOp) bool) error {
	m.local.Lock()
	defer m.local.Unlock()
	if !m.domainEnabled(d) {
		return nil
	}
	ops, err := m.project(ctx, d)
	if err != nil {
		return err
	}
	rev, err := m.revisions(ctx, d)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	changed := false
	record := func(op syncv2.SyncOp) error {
		id := entity(op)
		seen[id] = true
		if !allowedOp(op) || selectOp != nil && !selectOp(op) {
			return nil
		}
		hash, err := m.digest(op)
		if err != nil {
			return err
		}
		prev, ok := rev[id]
		if ok && prev.Deleted == op.Deleted && (op.Deleted || prev.Hash == hash) {
			return nil
		}
		if !ok && op.Deleted {
			return nil
		}
		if ok {
			m.clock.Receive(prev.HLC)
		}
		if op.HLC.NodeID == "legacy" && op.HLC.PhysicalMS > 0 {
			m.clock.Receive(op.HLC)
		}
		op.HLC = m.clock.Now()
		if err := m.enqueue(ctx, op); err != nil {
			return err
		}
		rev[id] = syncRevision{op.HLC, hash, op.Deleted}
		changed = true
		return nil
	}
	for _, op := range ops {
		if err = record(op); err != nil {
			return err
		}
	}
	for id, prev := range rev {
		if seen[id] || prev.Deleted {
			continue
		}
		kind, key, _ := strings.Cut(id, "\x00")
		// Credentials may arrive before the source configuration. Only an
		// explicit local source edit/removal can delete them.
		if kind == library.SyncKindWork || kind == library.SyncKindWorkSeason || kind == "plugin" || kind == syncv2.KindNowPlaying || d == syncv2.DomainSecrets && strings.HasPrefix(key, "source:") && selectOp == nil {
			continue
		}
		if err = record(syncv2.SyncOp{Domain: d, Kind: kind, EntityKey: key, Deleted: true}); err != nil {
			return err
		}
	}
	if changed {
		return m.saveRevisions(ctx, d, rev)
	}
	return nil
}

func (m *SyncV2Manager) preferenceChanged(k config.Key, value any) {
	data, _ := json.Marshal(value)
	m.mu.Lock()
	suppressed := m.echo[k] == string(data) || m.closed
	m.mu.Unlock()
	if suppressed {
		return
	}
	d := syncv2.DomainSettings
	if k == config.KeyReviewFavoriteLUTs {
		d = syncv2.DomainPluginsReview
	} else if !portable(k) {
		return
	}
	if !m.domainEnabled(d) {
		return
	}
	err := m.capture(context.Background(), d, func(op syncv2.SyncOp) bool {
		return op.EntityKey == preferenceSyncID(k) || k == config.KeyCurrentInputConfigName && op.Kind == "keybinding"
	})
	mediaWarning("enqueue preference", err)
	m.NotifyQuickChange()
}

func (m *SyncV2Manager) setPreference(k config.Key, raw json.RawMessage) error {
	var value any
	if len(raw) > 0 {
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return err
		}
	} else {
		// Set(nil) emits the effective default, which may be any JSON type.
		value = nil
	}
	if code, ok := value.(string); ok {
		switch {
		case k == config.KeyCurrentInputConfigName:
			value = keybind.CanonicalProfileName(code)
		case k == config.KeySubtitleMatching && strings.EqualFold(code, compat.LegacyNamespace):
			value = int(config.SubtitleMatchingBeePlayer)
		}
	}
	effective := value
	if value == nil {
		effective, _ = config.DefaultValue(k)
	}
	data, _ := json.Marshal(effective)
	m.mu.Lock()
	m.echo[k] = string(data)
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.echo, k); m.mu.Unlock() }()
	return m.app.Config.Set(k, value)
}

type watchLanguages struct {
	Audio string `json:"audio_lang,omitempty"`
	Sub   string `json:"sub_lang,omitempty"`
}
type watchValue struct {
	library.SyncWatchValue
	watchLanguages
}

func (m *SyncV2Manager) languages(ctx context.Context, key string) watchLanguages {
	s, _ := m.GetCursor(ctx, "watch-languages", key)
	var v watchLanguages
	_ = json.Unmarshal([]byte(s), &v)
	return v
}

func (m *SyncV2Manager) preferredTrackLanguages(ctx context.Context, keys []string, fallback string) watchLanguages {
	for _, key := range keys {
		if langs := m.languages(ctx, key); langs != (watchLanguages{}) {
			return langs
		}
	}
	if !slices.Contains(keys, fallback) {
		return m.languages(ctx, fallback)
	}
	return watchLanguages{}
}

func (m *SyncV2Manager) remember(ctx context.Context, key string, v watchLanguages) error {
	if len(v.Audio) > 32 || len(v.Sub) > 32 || strings.ContainsAny(v.Audio+v.Sub, "/\\:?") {
		return syncv2.ErrInvalidRecord
	}
	b, _ := json.Marshal(v)
	return m.SetCursor(ctx, "watch-languages", key, string(b))
}

func (m *SyncV2Manager) project(ctx context.Context, d syncv2.Domain) ([]syncv2.SyncOp, error) {
	var ops []syncv2.SyncOp
	add := func(kind, key string, v any) error {
		b, err := json.Marshal(v)
		if err == nil {
			ops = append(ops, syncv2.SyncOp{Domain: d, Kind: kind, EntityKey: key, Payload: b})
		}
		return err
	}
	switch d {
	case syncv2.DomainPlayback, syncv2.DomainLibrary:
		export := m.db.ExportPlayback
		if d == syncv2.DomainLibrary {
			export = m.db.ExportLibrarySources
		}
		rows, err := export(ctx)
		if err == nil && d == syncv2.DomainLibrary {
			var records []library.OutboxEntry
			records, err = m.db.ExportWorkRecords(ctx)
			rows = append(rows, records...)
		}
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			op, err := fromRow(r)
			if err != nil {
				return nil, err
			}
			if !allowedOp(op) {
				continue
			}
			if op.Kind == library.SyncKindWatch && !op.Deleted {
				var v watchValue
				if err := json.Unmarshal(op.Payload, &v); err != nil {
					return nil, err
				}
				v.watchLanguages = m.languages(ctx, op.EntityKey)
				op.Payload, _ = json.Marshal(v)
			}
			ops = append(ops, op)
		}
	case syncv2.DomainSettings:
		if m.app.Keybinds != nil {
			names, err := m.app.Keybinds.Names()
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				if keybind.IsBuiltin(name) {
					continue
				}
				mappings, err := m.app.Keybinds.Load(name)
				if err != nil {
					return nil, err
				}
				if err = add("keybinding", name, keybind.FormatInputConf(mappings)); err != nil {
					return nil, err
				}
			}
		}
		for _, k := range config.PortablePreferenceKeys() {
			if portable(k) && m.app.Config.HasOverride(k) {
				if err := add("preference", preferenceSyncID(k), m.app.Config.Get(k)); err != nil {
					return nil, err
				}
			}
		}
		if err := m.projectAgentSettings(ctx, add); err != nil {
			return nil, err
		}
	case syncv2.DomainPluginsReview:
		if err := m.pluginsReview(ctx, add); err != nil {
			return nil, err
		}
	case syncv2.DomainSecrets:
		return m.secretOps(ctx)
	default:
		return nil, syncv2.ErrInvalidRecord
	}
	return ops, nil
}

func (m *SyncV2Manager) ApplyOps(ctx context.Context, ops []syncv2.SyncOp) error {
	m.local.Lock()
	defer m.local.Unlock()
	groups := map[syncv2.Domain][]syncv2.SyncOp{}
	enabled := m.enabled()
	for _, op := range ops {
		if op.Domain == syncv2.DomainSecrets && !m.HasEncryptionKey() {
			return syncv2.ErrEncryptionRequired
		}
		if !enabled.Enabled(op.Domain) || !allowedOp(op) {
			continue
		}
		if op.HLC.Validate() != nil || op.Deleted && len(op.Payload) > 0 || len(op.Payload) > 0 && !json.Valid(op.Payload) {
			return syncv2.ErrInvalidRecord
		}
		m.clock.Receive(op.HLC)
		groups[op.Domain] = append(groups[op.Domain], op)
	}
	refresh := false
	for _, domain := range syncDomains {
		if len(groups[domain]) == 0 {
			continue
		}
		if err := m.applyGroup(ctx, domain, groups[domain]); err != nil {
			return err
		}
		refresh = refresh || domain == syncv2.DomainSecrets || domain == syncv2.DomainLibrary && slices.ContainsFunc(groups[domain], func(op syncv2.SyncOp) bool { return op.Kind == library.SyncKindSource })
	}
	if refresh {
		m.refreshSources()
	}
	if !refresh && len(groups) > 0 {
		m.app.media.changes.notify()
	}
	return nil
}

func (m *SyncV2Manager) refreshSources() {
	m.app.media.changes.notify()
	m.app.mediaBackground(func(ctx context.Context) { m.app.restoreSources(ctx, false) })
}

func (m *SyncV2Manager) applyGroup(ctx context.Context, d syncv2.Domain, ops []syncv2.SyncOp) error {
	rev, err := m.revisions(ctx, d)
	if err != nil {
		return err
	}
	current := map[string]syncv2.SyncOp{}
	if d == syncv2.DomainPlayback || d == syncv2.DomainLibrary {
		local, err := m.project(ctx, d)
		if err != nil {
			return err
		}
		for _, op := range local {
			current[entity(op)] = op
		}
	}
	var accepted []syncv2.SyncOp
	for _, op := range ops {
		id := entity(op)
		prev := current[id]
		if r, ok := rev[id]; ok {
			if r.HLC == op.HLC && r.Deleted == op.Deleted {
				continue
			}
			prev.Kind, prev.Domain, prev.EntityKey = op.Kind, d, op.EntityKey
			prev.HLC, prev.Deleted = r.HLC, r.Deleted
		}
		// ShouldApplyOp also runs ShouldRejectWatchRollback in timestamp
		// order, including when the older progress arrived second.
		apply := syncv2.ShouldApplyOp(prev, op)
		if op.Kind == library.SyncKindWork {
			oldEdit, newEdit := library.WorkEditedAt(prev.Payload), library.WorkEditedAt(op.Payload)
			if oldEdit != newEdit {
				apply = newEdit > oldEdit
			}
			// A later edit owns the shared identity and lock, but another device
			// can still have a translation or season we have never seen.
			apply = apply || library.WorkAddsTranslations(prev.Payload, op.Payload)
		}
		if !apply {
			continue
		}
		hash, err := m.digest(op)
		if err != nil {
			return err
		}
		revision := syncRevision{op.HLC, hash, op.Deleted}
		if op.Kind == library.SyncKindWork && syncv2.CompareHLC(prev.HLC, op.HLC) > 0 {
			revision.HLC = prev.HLC
		}
		rev[id] = revision
		current[id] = op
		accepted = append(accepted, op)
	}
	if len(accepted) == 0 {
		return nil
	}
	if d == syncv2.DomainPlayback {
		rows := make([]library.OutboxEntry, 0, len(accepted))
		for _, op := range accepted {
			if op.Kind == syncv2.KindNowPlaying {
				continue
			}
			rows = append(rows, toRow(op))
		}
		if len(rows) > 0 {
			if err = m.db.ApplyPlayback(ctx, rows); err != nil {
				return err
			}
		}
	}
	var workRecords []library.OutboxEntry
	var nowPlayingUpdated bool
	for _, op := range accepted {
		switch d {
		case syncv2.DomainLibrary:
			if op.Kind != library.SyncKindSource {
				workRecords = append(workRecords, toRow(op))
				continue
			}
			err = m.db.ApplyLibrarySource(ctx, toRow(op))
			if err == nil && !op.Deleted && m.HasEncryptionKey() {
				err = m.linkPendingCredential(ctx, op.EntityKey)
			}
		case syncv2.DomainPlayback:
			if op.Kind == syncv2.KindNowPlaying {
				m.applyRemoteNowPlayingOp(op)
				nowPlayingUpdated = true
				continue
			}
			if op.Kind == library.SyncKindWatch {
				var langs watchLanguages
				if !op.Deleted {
					err = json.Unmarshal(op.Payload, &langs)
				}
				if err == nil {
					err = m.remember(ctx, op.EntityKey, langs)
				}
			}
		case syncv2.DomainSettings:
			switch op.Kind {
			case "keybinding":
				if op.Deleted {
					err = m.app.Keybinds.Delete(op.EntityKey)
					if errors.Is(err, fs.ErrNotExist) {
						err = nil
					}
				} else {
					var conf string
					if err = json.Unmarshal(op.Payload, &conf); err == nil {
						err = m.app.Keybinds.Save(op.EntityKey, keybind.ParseInputConf(conf))
					}
				}
			case "ai_memory":
				err = m.applyAIMemory(ctx, op)
			case "ai_memory_enabled":
				err = m.applyAIMemoryEnabled(ctx, op)
			case "ai_skill":
				err = m.applyAISkill(ctx, op)
			case "ai_skill_pref":
				err = m.applyAISkillPref(ctx, op)
			case "ai_skill_extraction":
				err = m.applyAISkillExtraction(ctx, op)
			case "ai_permission_mode":
				err = m.applyAIPermissionMode(ctx, op)
			case "ai_provider":
				err = m.applyAIProvider(ctx, op)
			case "ai_mcp_server":
				err = m.applyAIMCPServer(ctx, op)
			default:
				if k := preferenceKeyForSync(op.EntityKey); portable(k) {
					err = m.setPreference(k, op.Payload)
				}
			}
		case syncv2.DomainPluginsReview:
			err = m.applyPluginReview(ctx, op)
		case syncv2.DomainSecrets:
			err = m.applySecret(ctx, op)
		}
		if err != nil {
			return err
		}
		if op.Deleted && op.Kind != syncv2.KindNowPlaying {
			if err = m.db.RecordSyncTombstoneV2(ctx, string(d), op.Kind, op.EntityKey, op.HLC.String(), time.Now().UnixMilli()); err != nil {
				return err
			}
		}
	}
	if len(workRecords) > 0 {
		if err = m.db.ApplyWorkRecords(ctx, workRecords); err != nil {
			return err
		}
		m.app.media.catalog.workRecordsChanged()
	}
	if nowPlayingUpdated {
		m.mu.Lock()
		snapshot := maps.Clone(m.remotePlaying)
		m.armNowPlayingTimerLocked()
		m.mu.Unlock()
		if err := m.saveRemoteNowPlaying(ctx, snapshot); err != nil {
			return err
		}
	}
	// Some stores canonicalize timestamps and omit private fields. Remember the
	// effective representation to avoid echoing that normalization on next sync.
	local, err := m.project(ctx, d)
	if err != nil {
		return err
	}
	changed := map[string]bool{}
	for _, op := range accepted {
		changed[entity(op)] = true
	}
	for _, op := range local {
		id := entity(op)
		if !changed[id] {
			continue
		}
		if op.Kind == library.SyncKindWork && library.WorkAddsTranslations(current[id].Payload, op.Payload) {
			// The merged row also contains local translations. Keep the remote
			// digest so the next capture publishes the union exactly once.
			continue
		}
		r := rev[id]
		r.Hash, err = m.digest(op)
		if err != nil {
			return err
		}
		rev[id] = r
	}
	if err := m.saveRevisions(ctx, d, rev); err != nil {
		return err
	}
	pending, err := m.db.ListSyncOutbox(ctx, 0)
	if err != nil {
		return err
	}
	var obsolete []library.OutboxEntry
	for _, row := range pending {
		if row.Domain == string(d) && changed[row.Kind+"\x00"+row.EntityKey] {
			obsolete = append(obsolete, row)
		}
	}
	return m.db.DeleteSyncOutboxKeys(ctx, obsolete)
}

func (m *SyncV2Manager) BeginLibraryScan() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scans++
	if m.engine != nil {
		m.engine.BeginLibraryScan()
	}
}

func (m *SyncV2Manager) EndLibraryScan(sourceID string) {
	m.endScans([]string{sourceID})
}

func (m *SyncV2Manager) endScans(ids []string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.scans == 0 {
		m.mu.Unlock()
		return
	}
	m.scans--
	for _, id := range ids {
		if id != "" {
			m.checkpoints[id]++
			mediaWarning("mark index pending", m.SetCursor(context.Background(), "index-dirty", id, "1"))
		}
	}
	if m.engine != nil {
		m.engine.EndLibraryScan()
	}
	finished := m.scans == 0
	m.mu.Unlock()
	if !finished || !m.domainEnabled(syncv2.DomainLibrary) {
		return
	}
	m.app.mediaBackground(func(ctx context.Context) {
		m.run.Lock()
		defer m.run.Unlock()
		if m.online() && m.engine == nil {
			mediaWarning("start after scan", m.sync(ctx, false))
			return
		}
		if err := m.capture(ctx, syncv2.DomainLibrary, nil); err != nil {
			mediaWarning("capture sources", err)
			return
		}
		if m.online() && m.engine != nil {
			mediaWarning("upload scanned indexes", m.pushIndexes(ctx, m.engine))
		}
	})
}

func (m *SyncV2Manager) seedIndexes(ctx context.Context) error {
	rows, err := m.db.ListSources(ctx)
	if err != nil {
		return err
	}
	counts, err := m.db.CountMediaFilesBySource(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if !library.IsIndexSyncableSourceKind(row.Kind) {
			continue
		}
		prev, err := m.GetCursor(ctx, m.transport.ID(), "checkpoint:"+m.app.Config.String(config.KeySyncV2VaultID)+":library:"+row.ID)
		if err != nil {
			return err
		}
		dirty, err := m.GetCursor(ctx, "index-dirty", row.ID)
		if err != nil {
			return err
		}
		if dirty == "1" || prev == "" && counts[row.ID] > 0 && dirty != "restored" {
			m.mu.Lock()
			m.checkpoints[row.ID]++
			m.mu.Unlock()
		}
	}
	return nil
}

func (m *SyncV2Manager) pushIndexes(ctx context.Context, e *syncv2.Engine) error {
	if !m.domains.Enabled(syncv2.DomainLibrary) {
		return nil
	}
	m.mu.Lock()
	if m.scans > 0 {
		m.mu.Unlock()
		return nil
	}
	pending := maps.Clone(m.checkpoints)
	m.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(pending)) {
		row, err := m.db.GetSource(ctx, id)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if library.IsIndexSyncableSourceKind(row.Kind) {
			if err = e.PushLibraryCheckpoint(ctx, id); err != nil {
				return err
			}
		}
		// A subsequent scan can finish while the asset is uploading.
		m.mu.Lock()
		if m.checkpoints[id] == pending[id] {
			if err := m.SetCursor(ctx, "index-dirty", id, ""); err != nil {
				m.mu.Unlock()
				return err
			}
			delete(m.checkpoints, id)
		}
		m.mu.Unlock()
	}
	return nil
}

func (m *SyncV2Manager) ExportDomainCheckpoint(ctx context.Context, d syncv2.Domain, sourceID string) (syncv2.CheckpointPayload, error) {
	p := syncv2.CheckpointPayload{Domain: d, SourceID: sourceID}
	if d == syncv2.DomainSecrets && !m.HasEncryptionKey() {
		return p, syncv2.ErrEncryptionRequired
	}
	if !m.domainEnabled(d) || sourceID != "" && d != syncv2.DomainLibrary {
		return p, syncv2.ErrInvalidRecord
	}
	m.local.Lock()
	defer m.local.Unlock()
	ops, err := m.project(ctx, d)
	if err != nil {
		return p, err
	}
	rev, err := m.revisions(ctx, d)
	if err != nil {
		return p, err
	}
	for _, op := range ops {
		if sourceID != "" && sourceID != op.EntityKey {
			continue
		}
		hash, err := m.digest(op)
		if err != nil {
			return p, err
		}
		if r, ok := rev[entity(op)]; ok && r.Hash == hash && r.Deleted == op.Deleted {
			op.HLC = r.HLC
		} else if op.HLC.NodeID == "" || op.HLC.NodeID == "legacy" {
			op.HLC = m.clock.Now()
		}
		p.Ops = append(p.Ops, op)
	}
	if d == syncv2.DomainLibrary {
		var indexes []byte
		for _, op := range p.Ops {
			var source library.SyncSourceValue
			if op.Kind != library.SyncKindSource || op.Deleted || json.Unmarshal(op.Payload, &source) != nil || !library.IsIndexSyncableSourceKind(source.Kind) {
				continue
			}
			idx, err := m.db.ExportLibraryIndexCheckpoint(ctx, op.EntityKey)
			if err != nil {
				return p, err
			}
			encoded, err := json.Marshal(idx)
			if err != nil {
				return p, err
			}
			if sourceID != "" {
				p.Data = encoded
				return p, nil
			}
			// Release each decoded source index after encoding it. A full
			// backup only keeps the serialized payloads of preceding sources.
			if len(indexes) == 0 {
				indexes = append(indexes, '[')
			} else {
				indexes = append(indexes, ',')
			}
			indexes = append(indexes, encoded...)
		}
		if sourceID != "" {
			return p, syncv2.ErrInvalidRecord
		}
		if len(indexes) > 0 {
			p.Data = append(indexes, ']')
		}
	}
	return p, err
}

func (m *SyncV2Manager) ImportDomainCheckpoint(ctx context.Context, p syncv2.CheckpointPayload) error {
	if p.Domain == syncv2.DomainSecrets && !m.HasEncryptionKey() {
		return syncv2.ErrEncryptionRequired
	}
	if !m.domainEnabled(p.Domain) {
		return nil
	}
	for _, op := range p.Ops {
		if op.Domain != p.Domain || p.SourceID != "" && op.EntityKey != p.SourceID {
			return syncv2.ErrInvalidRecord
		}
	}
	var indexes []library.LibrarySourceIndex
	if len(p.Data) > 0 {
		if p.Domain != syncv2.DomainLibrary {
			return syncv2.ErrInvalidRecord
		}
		if p.SourceID != "" {
			var index library.LibrarySourceIndex
			if json.Unmarshal(p.Data, &index) != nil || index.SourceID != p.SourceID {
				return syncv2.ErrInvalidRecord
			}
			indexes = append(indexes, index)
		} else if err := json.Unmarshal(p.Data, &indexes); err != nil {
			return err
		}
	}
	if err := m.ApplyOps(ctx, p.Ops); err != nil {
		return err
	}
	for _, idx := range indexes {
		if !library.IsIndexSyncableSourceKind(idx.SourceKind) {
			continue
		}
		if err := m.db.ImportLibraryIndexCheckpoint(ctx, idx); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		if p.SourceID == "" {
			if err := m.SetCursor(ctx, "index-dirty", idx.SourceID, "restored"); err != nil {
				return err
			}
			m.mu.Lock()
			delete(m.checkpoints, idx.SourceID)
			m.mu.Unlock()
		}
	}
	if len(indexes) > 0 {
		m.refreshSources()
	}
	return nil
}

func (m *SyncV2Manager) ExportBackupToPath(ctx context.Context, path string, key syncv2.BackupKeyMaterial) error {
	m.run.Lock()
	defer m.run.Unlock()
	domains := map[syncv2.Domain]json.RawMessage{}
	for _, domain := range syncDomains {
		if !m.domainEnabled(domain) {
			continue
		}
		p, err := m.ExportDomainCheckpoint(ctx, domain, "")
		if err != nil {
			return err
		}
		domains[domain], err = json.Marshal(p)
		if err != nil {
			return err
		}
	}
	data, err := syncv2.ExportBackup(ctx, syncv2.BackupOptions{KeyMaterial: key, VaultID: m.app.Config.String(config.KeySyncV2VaultID)}, domains)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".beebackup-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (m *SyncV2Manager) ImportBackupFromPath(ctx context.Context, path string, key syncv2.BackupKeyMaterial) error {
	m.run.Lock()
	defer m.run.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	archive, err := syncv2.ImportBackup(ctx, data, key)
	if err != nil {
		return err
	}
	enabled := m.enabled()
	var pending []syncv2.CheckpointPayload
	for _, domain := range syncDomains {
		b, ok := archive.Domains[domain]
		if !ok || !enabled.Enabled(domain) {
			continue
		}
		if domain == syncv2.DomainSecrets && !m.HasEncryptionKey() {
			return syncv2.ErrEncryptionRequired
		}
		var p syncv2.CheckpointPayload
		if json.Unmarshal(b, &p) != nil || p.Domain != domain {
			return syncv2.ErrInvalidBackup
		}
		pending = append(pending, p)
	}
	for _, p := range pending {
		if err = m.ImportDomainCheckpoint(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

var serviceSecrets = []string{config.TMDBAPIKeySecret, config.OMDBAPIKeySecret, "assrt.token", "opensubtitles.password"}

type syncAIMemory struct {
	Category string `json:"category"`
	Key      string `json:"key"`
	Content  string `json:"content"`
}

func aiMemoryEntityKey(category, key string) string {
	return category + "\t" + key
}

func validAIMemoryOp(op syncv2.SyncOp) bool {
	cat, key, ok := strings.Cut(op.EntityKey, "\t")
	if !ok || !harness.ValidMemoryIdentity(cat, key) {
		return false
	}
	if op.Deleted {
		return true
	}
	var v syncAIMemory
	return json.Unmarshal(op.Payload, &v) == nil && v.Category == cat && v.Key == key && harness.ValidMemoryContent(v.Content)
}

func (m *SyncV2Manager) agentForProject() (*agent.Service, error) {
	if svc := m.app.Agent(); svc != nil {
		return svc, nil
	}
	if m.app.dataDir == "" {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(m.app.dataDir, "agent", "agent.sqlite")); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return m.app.EnsureAgent()
}

const maxSyncedSkillBytes = 256 * 1024

type syncAISkill struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type syncAISkillPref struct {
	SkillName     string `json:"skillName"`
	Enabled       bool   `json:"enabled"`
	ShowInSidebar bool   `json:"showInSidebar"`
	SortOrder     int    `json:"sortOrder"`
}

func validAISkillOp(op syncv2.SyncOp) bool {
	if !skills.ValidName(op.EntityKey) {
		return false
	}
	if op.Deleted {
		return true
	}
	var v syncAISkill
	return json.Unmarshal(op.Payload, &v) == nil && v.Name == op.EntityKey && len(v.Content) <= maxSyncedSkillBytes && skills.ValidMarkdown(v.Name, v.Content)
}

func validAISkillPrefOp(op syncv2.SyncOp) bool {
	if !skills.ValidName(op.EntityKey) {
		return false
	}
	if op.Deleted {
		return true
	}
	var v syncAISkillPref
	return json.Unmarshal(op.Payload, &v) == nil && v.SkillName == op.EntityKey
}

func validAIProviderOp(op syncv2.SyncOp) bool {
	if strings.ContainsAny(op.EntityKey, "/\\") {
		return false
	}
	if op.Deleted {
		return true
	}
	var p harness.ProviderConfig
	return json.Unmarshal(op.Payload, &p) == nil && p.ID == op.EntityKey && p.Kind == harness.ProviderBYOK && p.CLICommand == "" && p.SecretRef == ""
}

func validAIMCPServerOp(op syncv2.SyncOp) bool {
	if op.EntityKey == harness.BeePlayerMCPServerID || strings.ContainsAny(op.EntityKey, "/\\") {
		return false
	}
	if op.Deleted {
		return true
	}
	var srv harness.MCPServerConfig
	if json.Unmarshal(op.Payload, &srv) != nil || srv.ID != op.EntityKey || srv.SecretRef != "" {
		return false
	}
	_, remote, hasHeaders := harness.RemoteMCPServer(srv)
	return remote && !hasHeaders
}

func (m *SyncV2Manager) projectAgentSettings(ctx context.Context, add func(string, string, any) error) error {
	svc, err := m.agentForProject()
	if err != nil || svc == nil {
		return err
	}
	enabled, set, err := svc.MemoryEnabledState(ctx)
	if err != nil {
		return err
	}
	if set {
		if err := add("ai_memory_enabled", "enabled", enabled); err != nil {
			return err
		}
	}
	rows, err := svc.ListMemories(ctx)
	if err != nil {
		return err
	}
	for _, mem := range rows {
		if err := add("ai_memory", aiMemoryEntityKey(mem.Category, mem.Key), syncAIMemory{
			Category: mem.Category,
			Key:      mem.Key,
			Content:  mem.Content,
		}); err != nil {
			return err
		}
	}
	for _, sk := range svc.ListSkills() {
		if sk.Source != skills.Personal || sk.Error != "" {
			continue
		}
		content, err := svc.ReadPersonalSkill(sk.Name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if len(content) > maxSyncedSkillBytes || !skills.ValidMarkdown(sk.Name, content) {
			continue
		}
		if err := add("ai_skill", sk.Name, syncAISkill{Name: sk.Name, Content: content}); err != nil {
			return err
		}
	}
	prefs, err := svc.ListSkillPrefs(ctx)
	if err != nil {
		return err
	}
	for _, pref := range prefs {
		if !skills.ValidName(pref.SkillName) {
			continue
		}
		if err := add("ai_skill_pref", pref.SkillName, syncAISkillPref{
			SkillName:     pref.SkillName,
			Enabled:       pref.Enabled,
			ShowInSidebar: pref.ShowInSidebar,
			SortOrder:     pref.SortOrder,
		}); err != nil {
			return err
		}
	}
	if opt, set, err := svc.SkillExtractionState(ctx); err != nil {
		return err
	} else if set {
		if err := add("ai_skill_extraction", "config", opt); err != nil {
			return err
		}
	}
	if mode, set, err := svc.DefaultPermissionModeState(ctx); err != nil {
		return err
	} else if set {
		if err := add("ai_permission_mode", "default", mode); err != nil {
			return err
		}
	}
	providers, err := svc.ListProviders(ctx)
	if err != nil {
		return err
	}
	for _, p := range providers {
		if p.Kind != harness.ProviderBYOK || p.SecretRef != "" || p.CLICommand != "" {
			continue
		}
		p.UpdatedAt = time.Time{}
		if err := add("ai_provider", p.ID, p); err != nil {
			return err
		}
	}
	servers, err := svc.ListMCPServers(ctx)
	if err != nil {
		return err
	}
	for _, srv := range servers {
		_, remote, hasHeaders := harness.RemoteMCPServer(srv)
		if !remote || hasHeaders {
			continue
		}
		srv.SecretRef = ""
		srv.UpdatedAt = time.Time{}
		if err := add("ai_mcp_server", srv.ID, srv); err != nil {
			return err
		}
	}
	return nil
}

func (m *SyncV2Manager) applyAISkill(ctx context.Context, op syncv2.SyncOp) error {
	if !skills.ValidName(op.EntityKey) {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		return svc.DeleteSyncedSkill(op.EntityKey)
	}
	var v syncAISkill
	if json.Unmarshal(op.Payload, &v) != nil || v.Name != op.EntityKey || len(v.Content) > maxSyncedSkillBytes || !skills.ValidMarkdown(v.Name, v.Content) {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.ApplySyncedSkill(v.Name, v.Content)
}

func (m *SyncV2Manager) applyAISkillPref(ctx context.Context, op syncv2.SyncOp) error {
	if !skills.ValidName(op.EntityKey) {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		return svc.DeleteSyncedSkillPref(ctx, op.EntityKey)
	}
	var v syncAISkillPref
	if json.Unmarshal(op.Payload, &v) != nil || v.SkillName != op.EntityKey {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.ApplySyncedSkillPref(ctx, harness.SkillPref{
		SkillName:     v.SkillName,
		Enabled:       v.Enabled,
		ShowInSidebar: v.ShowInSidebar,
		SortOrder:     v.SortOrder,
	})
}

func (m *SyncV2Manager) applyAISkillExtraction(ctx context.Context, op syncv2.SyncOp) error {
	if op.EntityKey != "config" {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		return svc.SetSyncedSkillExtraction(ctx, harness.SkillExtraction{Enabled: true, MinToolCalls: 5})
	}
	var opt harness.SkillExtraction
	if json.Unmarshal(op.Payload, &opt) != nil || opt.MinToolCalls < 3 || opt.MinToolCalls > 15 {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.SetSyncedSkillExtraction(ctx, opt)
}

func (m *SyncV2Manager) applyAIPermissionMode(ctx context.Context, op syncv2.SyncOp) error {
	if op.EntityKey != "default" {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		return svc.SetSyncedDefaultPermissionMode(ctx, harness.PermissionModeAuto)
	}
	var mode string
	if json.Unmarshal(op.Payload, &mode) != nil || harness.ParseObservedPermissionMode(mode) == "" {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.SetSyncedDefaultPermissionMode(ctx, mode)
}

func (m *SyncV2Manager) applyAIProvider(ctx context.Context, op syncv2.SyncOp) error {
	if strings.ContainsAny(op.EntityKey, "/\\") {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		existing, err := svc.Store.GetProvider(ctx, op.EntityKey)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		// Do not delete CLI providers or providers that now carry a credential in DomainSecrets.
		if existing.Kind != harness.ProviderBYOK || existing.SecretRef != "" {
			return nil
		}
		return svc.DeleteSyncedProvider(ctx, op.EntityKey)
	}
	var p harness.ProviderConfig
	if json.Unmarshal(op.Payload, &p) != nil || p.ID != op.EntityKey || p.Kind != harness.ProviderBYOK || p.CLICommand != "" || p.SecretRef != "" {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.ApplySyncedProvider(ctx, p, "")
}

func (m *SyncV2Manager) applyAIMCPServer(ctx context.Context, op syncv2.SyncOp) error {
	if op.EntityKey == harness.BeePlayerMCPServerID || strings.ContainsAny(op.EntityKey, "/\\") {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		existing, err := svc.Store.GetMCPServer(ctx, op.EntityKey)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		// Do not delete local stdio servers or authenticated servers owned by DomainSecrets.
		if _, remote, hasHeaders := harness.RemoteMCPServer(existing); !remote || hasHeaders {
			return nil
		}
		return svc.DeleteSyncedMCPServer(ctx, op.EntityKey)
	}
	var srv harness.MCPServerConfig
	if json.Unmarshal(op.Payload, &srv) != nil || srv.ID != op.EntityKey || srv.SecretRef != "" {
		return syncv2.ErrInvalidRecord
	}
	if _, remote, hasHeaders := harness.RemoteMCPServer(srv); !remote || hasHeaders {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.ApplySyncedMCPServer(ctx, srv)
}

func (m *SyncV2Manager) applyAIMemory(ctx context.Context, op syncv2.SyncOp) error {
	cat, key, ok := strings.Cut(op.EntityKey, "\t")
	if !ok || !harness.ValidMemoryIdentity(cat, key) {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		return svc.DeleteSyncedMemory(ctx, cat, key)
	}
	var v syncAIMemory
	if json.Unmarshal(op.Payload, &v) != nil || v.Category != cat || v.Key != key || !harness.ValidMemoryContent(v.Content) {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	var updatedAt time.Time
	if op.HLC.PhysicalMS > 0 {
		updatedAt = time.UnixMilli(int64(op.HLC.PhysicalMS)).UTC()
	}
	return svc.ApplySyncedMemory(ctx, harness.Memory{
		Category:  v.Category,
		Key:       v.Key,
		Content:   v.Content,
		UpdatedAt: updatedAt,
	})
}

func (m *SyncV2Manager) applyAIMemoryEnabled(ctx context.Context, op syncv2.SyncOp) error {
	if op.EntityKey != "enabled" {
		return syncv2.ErrInvalidRecord
	}
	if op.Deleted {
		svc, err := m.agentForProject()
		if err != nil || svc == nil {
			return err
		}
		return svc.SetSyncedMemoryEnabled(ctx, true)
	}
	var enabled bool
	if err := json.Unmarshal(op.Payload, &enabled); err != nil {
		return syncv2.ErrInvalidRecord
	}
	svc, err := m.app.EnsureAgent()
	if err != nil {
		return err
	}
	return svc.SetSyncedMemoryEnabled(ctx, enabled)
}

type credential struct {
	Value    []byte                  `json:"value"`
	Provider *harness.ProviderConfig `json:"provider,omitempty"`
}

func (m *SyncV2Manager) secretOps(ctx context.Context) ([]syncv2.SyncOp, error) {
	if !m.HasEncryptionKey() {
		return nil, syncv2.ErrEncryptionRequired
	}
	a := m.app
	var ops []syncv2.SyncOp
	add := func(id, ref string, p *harness.ProviderConfig) error {
		b, err := a.Secrets.Get(ref)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		defer clear(b)
		if len(b) == 0 {
			return nil
		}
		data, err := json.Marshal(credential{b, p})
		if err != nil {
			return err
		}
		ops = append(ops, syncv2.SyncOp{Domain: syncv2.DomainSecrets, Kind: "credential", EntityKey: id, Payload: data})
		return nil
	}
	for _, ref := range serviceSecrets {
		if err := add(ref, ref, nil); err != nil {
			return nil, err
		}
	}
	sources, err := m.db.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sources {
		if !library.IsConfigSyncableSourceKind(s.Kind) || vfs.SourceKind(s.Kind).LocalCredentialsOnly() {
			continue
		}
		id := "source:" + s.ID
		ref := firstNonempty(s.SecretRef, id)
		if !strings.HasPrefix(ref, "vfs.source."+s.ID+".") && ref != id {
			continue
		}
		if err = add(id, ref, nil); err != nil {
			return nil, err
		}
	}
	svc, err := m.agentForProject()
	if err != nil {
		return nil, err
	}
	if svc == nil {
		return ops, nil
	}
	providers, err := svc.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range providers {
		if p.Kind != harness.ProviderBYOK || !strings.HasPrefix(p.SecretRef, "provider.") {
			continue
		}
		ref := "agent." + p.SecretRef
		p.SecretRef, p.CLICommand = "", ""
		p.UpdatedAt = time.Time{}
		if err = add("byok:"+p.ID, ref, &p); err != nil {
			return nil, err
		}
	}
	servers, err := svc.ListMCPServers(ctx)
	if err != nil {
		return nil, err
	}
	for _, srv := range servers {
		_, remote, hasHeaders := harness.RemoteMCPServer(srv)
		if !remote || !hasHeaders {
			continue
		}
		srv.SecretRef = ""
		srv.UpdatedAt = time.Time{}
		raw, err := json.Marshal(srv)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(credential{Value: raw})
		if err != nil {
			return nil, err
		}
		ops = append(ops, syncv2.SyncOp{Domain: syncv2.DomainSecrets, Kind: "credential", EntityKey: "mcp:" + srv.ID, Payload: data})
	}
	return ops, nil
}

func (m *SyncV2Manager) applySecret(ctx context.Context, op syncv2.SyncOp) error {
	if !m.HasEncryptionKey() {
		return syncv2.ErrEncryptionRequired
	}
	var c credential
	if !op.Deleted && (json.Unmarshal(op.Payload, &c) != nil || len(c.Value) == 0) {
		return syncv2.ErrInvalidRecord
	}
	defer clear(c.Value)
	a := m.app
	id := op.EntityKey
	if provider, ok := strings.CutPrefix(id, "byok:"); ok {
		if op.Deleted {
			svc, err := m.agentForProject()
			if err != nil || svc == nil {
				return err
			}
			p, err := svc.Store.GetProvider(ctx, provider)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if p.Kind != harness.ProviderBYOK || !strings.HasPrefix(p.SecretRef, "provider.") {
				return nil
			}
			return svc.DeleteSyncedProvider(ctx, provider)
		}
		if c.Provider == nil || c.Provider.ID != provider || c.Provider.Kind != harness.ProviderBYOK || c.Provider.CLICommand != "" || c.Provider.SecretRef != "" {
			return syncv2.ErrInvalidRecord
		}
		svc, err := a.EnsureAgent()
		if err != nil {
			return err
		}
		return svc.ApplySyncedProvider(ctx, *c.Provider, string(c.Value))
	}
	if serverID, ok := strings.CutPrefix(id, "mcp:"); ok {
		if serverID == "" || serverID == harness.BeePlayerMCPServerID || strings.ContainsAny(serverID, "/\\") {
			return syncv2.ErrInvalidRecord
		}
		if op.Deleted {
			svc, err := m.agentForProject()
			if err != nil || svc == nil {
				return err
			}
			existing, err := svc.Store.GetMCPServer(ctx, serverID)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if _, remote, hasHeaders := harness.RemoteMCPServer(existing); !remote || !hasHeaders {
				return nil
			}
			return svc.DeleteSyncedMCPServer(ctx, serverID)
		}
		var srv harness.MCPServerConfig
		if json.Unmarshal(c.Value, &srv) != nil || srv.ID != serverID || srv.SecretRef != "" {
			return syncv2.ErrInvalidRecord
		}
		if _, remote, hasHeaders := harness.RemoteMCPServer(srv); !remote || !hasHeaders {
			return syncv2.ErrInvalidRecord
		}
		svc, err := a.EnsureAgent()
		if err != nil {
			return err
		}
		return svc.ApplySyncedMCPServer(ctx, srv)
	}
	if !slices.Contains(serviceSecrets, id) && !strings.HasPrefix(id, "source:") {
		return syncv2.ErrInvalidRecord
	}
	if source, ok := strings.CutPrefix(id, "source:"); ok {
		if source == "" || strings.ContainsAny(source, "/\\") {
			return syncv2.ErrInvalidRecord
		}
		row, err := m.db.GetSource(ctx, source)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if row.ID != "" && (!library.IsConfigSyncableSourceKind(row.Kind) || vfs.SourceKind(row.Kind).LocalCredentialsOnly()) {
			return nil
		}
		// A local edit may already own a keychain slot. Never follow a
		// reference outside this source's namespace.
		ref := id
		if strings.HasPrefix(row.SecretRef, "vfs.source."+source+".") {
			ref = row.SecretRef
		}
		if op.Deleted {
			if err := a.Secrets.Delete(ref); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
				return err
			}
			ref = ""
		} else if err := a.Secrets.Set(ref, c.Value); err != nil {
			return err
		}
		if row.ID == "" {
			return nil
		}
		return m.bindCredential(ctx, row, ref)
	}
	if op.Deleted {
		if err := a.Secrets.Delete(id); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return err
		}
	} else if err := a.Secrets.Set(id, c.Value); err != nil {
		return err
	}
	if id == config.TMDBAPIKeySecret {
		a.configureTMDB()
	}
	if id == config.OMDBAPIKeySecret {
		a.configureOMDb()
	}
	if id == "assrt.token" {
		a.resetOnlineSubtitleSources(subtitle.AssrtID)
	}
	if id == "opensubtitles.password" {
		a.resetOnlineSubtitleSources(subtitle.OpenSubID)
	}
	return nil
}

// Library and secrets can travel on separate change pages in either order.
func (m *SyncV2Manager) linkPendingCredential(ctx context.Context, source string) error {
	row, err := m.db.GetSource(ctx, source)
	if errors.Is(err, fs.ErrNotExist) || row.SecretRef != "" || vfs.SourceKind(row.Kind).LocalCredentialsOnly() || vfs.SourceKind(row.Kind).IsStreaming() {
		return nil
	}
	if err != nil {
		return err
	}
	ref := "source:" + source
	r, err := m.revisions(ctx, syncv2.DomainSecrets)
	if err != nil {
		return err
	}
	if prev, ok := r["credential\x00"+ref]; !ok || prev.Deleted {
		return nil
	}
	key, err := m.app.Secrets.Get(ref)
	defer clear(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.bindCredential(ctx, row, ref)
}

func (m *SyncV2Manager) bindCredential(ctx context.Context, row library.Source, ref string) error {
	if row.SecretRef != ref {
		row.SecretRef = ref
		if err := m.db.PutSource(ctx, row); err != nil {
			return err
		}
	}
	m.app.media.sourceMu.Lock()
	delete(m.app.media.liveSources, row.ID)
	m.app.media.sourceMu.Unlock()
	return nil
}

type syncPlugin struct {
	ID          string         `json:"plugin_id"`
	Source      string         `json:"install_source"`
	URL         string         `json:"url,omitempty"`
	Version     string         `json:"version"`
	Preferences map[string]any `json:"preferences,omitempty"`
	// Older receivers need this fixed value to keep restored packages available.
	LegacyEnabled bool `json:"enabled,omitempty"`
}

func bundledStore(id string) *plugin.StoreClient {
	for _, catalog := range []*plugin.StoreClient{sourceplugin.Store(), sourceplugin.BundledPackages()} {
		for _, entry := range catalog.BundledEntries {
			if entry.ID == id {
				return catalog
			}
		}
	}
	return nil
}

func syncPluginSource(p *plugin.ManagedPlugin) string {
	if p == nil || p.Development || p.IsExternal || p.Origin == plugin.OriginLocal || p.Origin == plugin.OriginDev {
		return ""
	}
	if p.Builtin || bundledStore(p.Manifest.Identifier) != nil {
		return "bundled"
	}
	if p.Origin == "github" || p.Origin == "url" {
		return string(p.Origin)
	}
	if p.Origin == plugin.OriginStore {
		if p.Manifest.GHRepo != "" {
			return "github"
		}
		return "store"
	}
	return ""
}

func syncPluginKeys(p *plugin.ManagedPlugin) map[string]bool {
	keys := map[string]bool{}
	if p.Manifest.SettingsSchema == nil {
		return keys
	}
	for _, s := range p.Manifest.SettingsSchema.Sections {
		for _, i := range s.Items {
			if i.Key == "" || i.Sensitive || slices.Contains([]string{"secret", "password", "path", "action", "button", "file", "directory", "note"}, strings.ToLower(i.Type)) {
				continue
			}
			if !i.Syncable && !legacyPluginSyncKey(p, i) {
				continue
			}
			name := strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "").Replace(i.Key))
			if slices.ContainsFunc([]string{"token", "secret", "password", "passwd", "apikey", "credential", "cookie", "auth", "path", "directory", "privatekey"}, func(s string) bool { return strings.Contains(name, s) }) {
				continue
			}
			keys[i.Key] = true
		}
	}
	return keys
}

// These shipped versions already stored the same portable settings before the
// package manifests declared them. Keep those installations eligible too.
func legacyPluginSyncKey(p *plugin.ManagedPlugin, item plugin.SettingsItem) bool {
	if p.Origin != plugin.OriginStore {
		return false
	}
	switch p.Manifest.Identifier {
	case "org.beeplayer.douban-watch-history":
		return p.Manifest.Version == "1.1.0" && item.Type == "input" && item.Key == "userId"
	case "io.beeplayer.skip-intro":
		return p.Manifest.Version == "1.0.0" && item.Type == "toggle" && (item.Key == "detectChapters" || item.Key == "reuseSeries")
	default:
		return false
	}
}

func lutNames(paths []string) []string {
	names := []string{}
	for _, path := range paths {
		name := filepath.Base(strings.ReplaceAll(path, "\\", "/"))
		if name != "." && name != ".." && name != "/" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func (m *SyncV2Manager) pluginsReview(ctx context.Context, add func(string, string, any) error) error {
	a := m.app
	if a.Plugins != nil && !a.SafeMode {
		for _, p := range a.Plugins.Plugins() {
			origin := syncPluginSource(p)
			if origin == "" {
				continue
			}
			id := p.Manifest.Identifier
			v := syncPlugin{ID: id, Version: p.Manifest.Version, Source: origin, LegacyEnabled: true}
			if repo := p.Manifest.GHRepo; fs.ValidPath(repo) && strings.Count(repo, "/") == 1 && !strings.ContainsAny(repo, "?#@:%\\") {
				v.URL = "https://github.com/" + repo
			} else if origin == "store" || origin == "url" {
				for _, entry := range a.pluginStore().StoreCatalog() {
					if entry.ID != id {
						continue
					}
					u, err := url.Parse(entry.URL)
					if err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" {
						v.URL = u.String()
					}
				}
			}
			if keys := syncPluginKeys(p); len(keys) > 0 {
				prefs, err := a.Plugins.SavedPreferencesSnapshot(id)
				if err != nil {
					mediaWarning("read synchronized plugin preferences", err)
					continue
				}
				v.Preferences = map[string]any{}
				for key := range keys {
					if val, ok := prefs[key]; ok {
						v.Preferences[key] = val
					}
				}
			}
			if err := add("plugin", id, v); err != nil {
				return err
			}
		}
	}
	if a.Config.HasOverride(config.KeyReviewFavoriteLUTs) {
		if err := add("lut_favorites", string(config.KeyReviewFavoriteLUTs), lutNames(a.Config.ReviewFavoriteLUTs())); err != nil {
			return err
		}
	}
	a.reviewMu.Lock()
	active := a.Review != nil
	a.reviewMu.Unlock()
	if !active {
		if _, err := os.Stat(filepath.Join(a.dataDir, "review.db")); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
	}
	svc := a.EnsureReviewService()
	if svc == nil {
		return fs.ErrClosed
	}
	db, err := svc.Store()
	if err != nil {
		return err
	}
	clips, err := db.ListClips(ctx, store.ClipFilter{IncludeRejected: true})
	if err != nil {
		return err
	}
	for _, clip := range clips {
		clip.AssignedLUT = ""
		if clip.SourceID == "" || filepath.IsAbs(clip.Path) || strings.Contains(clip.Path, "://") {
			clip.Path = filepath.Base(strings.ReplaceAll(clip.Path, "\\", "/"))
		}
		if err = add("review_clips", clip.ID, clip); err != nil {
			return err
		}
		subs, err := db.ListSubclips(ctx, clip.ID)
		if err != nil {
			return err
		}
		for _, s := range subs {
			if err = add("review_subclips", s.ID, s); err != nil {
				return err
			}
		}
		markers, err := db.ListMarkers(ctx, clip.ID)
		if err != nil {
			return err
		}
		for _, v := range markers {
			if err = add("review_markers", v.ID, v); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *SyncV2Manager) applyPlugin(ctx context.Context, op syncv2.SyncOp) error {
	a := m.app
	if a.Plugins == nil || a.SafeMode || op.Deleted {
		return nil
	}
	var v syncPlugin
	if json.Unmarshal(op.Payload, &v) != nil || v.ID != op.EntityKey {
		return syncv2.ErrInvalidRecord
	}
	switch v.Source {
	case "bundled", "store", "github", "url":
	default:
		return nil
	}
	p := a.Plugins.Plugin(v.ID)
	if p == nil {
		// Never use an incoming URL or filesystem path as an installer. Only
		// packages identified by the local trusted catalog can be auto-restored.
		if v.Source != "bundled" && v.Source != "store" {
			return nil
		}
		var err error
		if catalog := bundledStore(v.ID); catalog != nil {
			p, _, err = catalog.InstallOrUpgradeBundled(ctx, v.ID, a.Plugins)
		} else {
			return m.queueStoreRestore(ctx, v, op)
		}
		if err != nil {
			if isLocalPluginRestoreRefusal(err) {
				mediaWarning("skipping synchronized plugin on this device", err)
				return nil
			}
			return err
		}
		defer a.pluginHosts.onUI(a.pluginsChanged)
	}
	if syncPluginSource(p) == "" {
		return nil
	}
	keys := syncPluginKeys(p)
	applied := map[string]any{}
	for key, val := range v.Preferences {
		if keys[key] {
			if err := a.Plugins.SetPreference(v.ID, key, val); err != nil {
				return err
			}
			applied[key] = val
		}
	}
	if len(applied) > 0 {
		a.pluginHosts.onUI(func() {
			if w := a.SettingsWindow; w != nil {
				w.RefreshPluginPreferences(p, applied)
			}
			if w := a.WelcomeWindow; w != nil {
				w.RefreshPluginLayout()
			}
		})
	}
	return nil
}

func isLocalPluginRestoreRefusal(err error) bool {
	switch err := err.(type) {
	case nil:
		return false
	case plugin.CompatibilityError, plugin.PermissionError:
		return true
	case interface{ Unwrap() []error }:
		// A failed rollback is significant even when activation was refused.
		causes := err.Unwrap()
		for _, cause := range causes {
			if !isLocalPluginRestoreRefusal(cause) {
				return false
			}
		}
		return len(causes) > 0
	default:
		return err == plugin.ErrApprovalRequired || isLocalPluginRestoreRefusal(errors.Unwrap(err))
	}
}

func (m *SyncV2Manager) queueStoreRestore(ctx context.Context, v syncPlugin, op syncv2.SyncOp) error {
	if strings.ContainsAny(v.ID, "/\\:") || v.ID == "" {
		return syncv2.ErrInvalidRecord
	}
	m.app.mediaBackground(func(ctx context.Context) {
		catalog := m.app.pluginStore()
		entries, err := catalog.Fetch(ctx)
		if err != nil {
			mediaWarning("look up synchronized plugin", err)
			return
		}
		for _, entry := range entries {
			if entry.ID != v.ID || !entry.IsOfficial() || m.app.Plugins.Plugin(v.ID) != nil {
				continue
			}
			entry, _ = catalog.Recommend(entry, m.app.Plugins)
			u, err := url.Parse(entry.URL)
			if err != nil || u.Scheme != "https" || u.User != nil || !entry.TrustedRelease() {
				continue
			}
			// Use local catalog identity, never the URL from the incoming change.
			plan, err := catalog.Prepare(ctx, entry, m.app.Plugins)
			if err == nil {
				defer plan.Close()
				if m.app.Plugins.Plugin(v.ID) != nil {
					return
				}
				err = m.finishStoreRestore(ctx, op, plan)
			}
			mediaWarning("restore store plugin", err)
			return
		}
	})
	return ctx.Err()
}

func (m *SyncV2Manager) finishStoreRestore(ctx context.Context, op syncv2.SyncOp, plan *plugin.InstallPlan) error {
	m.local.Lock()
	defer m.local.Unlock()
	revs, err := m.revisions(ctx, op.Domain)
	if err != nil {
		return err
	}
	r := revs[entity(op)]
	if r.HLC != op.HLC || r.Deleted || !m.domainEnabled(op.Domain) {
		return nil
	}
	if plan != nil {
		if plan.Manifest.Identifier != op.EntityKey || m.app.Plugins.Plugin(op.EntityKey) != nil {
			return syncv2.ErrInvalidRecord
		}
		if _, _, err := plan.Apply(ctx, false); err != nil {
			return err
		}
	}
	p := m.app.Plugins.Plugin(op.EntityKey)
	if p == nil || p.Development || p.IsExternal || p.Origin == plugin.OriginLocal || p.Origin == plugin.OriginDev {
		return nil
	}
	if err := m.app.Plugins.SetInstallOrigin(op.EntityKey, plugin.OriginStore); err != nil {
		return err
	}
	if err := m.applyPlugin(ctx, op); err != nil {
		return err
	}
	// A trusted store may have restored a newer version than the sender.
	// Keep that local representation as the baseline for future edits.
	ops, err := m.project(ctx, op.Domain)
	if err != nil {
		return err
	}
	for _, installed := range ops {
		if entity(installed) == entity(op) {
			r.Hash, err = m.digest(installed)
			if err != nil {
				return err
			}
			revs[entity(op)] = r
			return m.saveRevisions(ctx, op.Domain, revs)
		}
	}
	return nil
}

func (m *SyncV2Manager) applyPluginReview(ctx context.Context, op syncv2.SyncOp) error {
	switch op.Kind {
	case "plugin":
		return m.applyPlugin(ctx, op)
	case "lut_favorites":
		if op.Deleted {
			return m.setPreference(config.KeyReviewFavoriteLUTs, nil)
		}
		var names []string
		if err := json.Unmarshal(op.Payload, &names); err != nil {
			return err
		}
		data, _ := json.Marshal(lutNames(names))
		return m.setPreference(config.KeyReviewFavoriteLUTs, data)
	}
	svc := m.app.EnsureReviewService()
	if svc == nil {
		return fs.ErrClosed
	}
	db, err := svc.Store()
	if err != nil {
		return err
	}
	if op.Deleted {
		switch op.Kind {
		case "review_clips":
			err = db.DeleteClip(ctx, op.EntityKey)
		case "review_subclips":
			err = db.DeleteSubclip(ctx, op.EntityKey)
		case "review_markers":
			err = db.DeleteMarker(ctx, op.EntityKey)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	switch op.Kind {
	case "review_clips":
		var c store.Clip
		if json.Unmarshal(op.Payload, &c) != nil || c.ID != op.EntityKey || !fs.ValidPath(c.Path) || strings.ContainsAny(c.Path, "\\:") {
			return syncv2.ErrInvalidRecord
		}
		c.AssignedLUT = ""
		if old, err := db.GetClip(ctx, c.ID); err == nil {
			c.Path, c.AssignedLUT = old.Path, old.AssignedLUT
		}
		return db.UpsertClip(ctx, c)
	case "review_subclips":
		var v store.Subclip
		if json.Unmarshal(op.Payload, &v) != nil || v.ID != op.EntityKey {
			return syncv2.ErrInvalidRecord
		}
		err = db.UpdateSubclip(ctx, v)
		if errors.Is(err, fs.ErrNotExist) {
			_, err = db.CreateSubclip(ctx, v)
		}
	case "review_markers":
		var v store.Marker
		if json.Unmarshal(op.Payload, &v) != nil || v.ID != op.EntityKey {
			return syncv2.ErrInvalidRecord
		}
		err = db.UpdateMarker(ctx, v)
		if errors.Is(err, fs.ErrNotExist) {
			_, err = db.CreateMarker(ctx, v)
		}
	}
	return err
}

func (a *Application) syncChanged(d syncv2.Domain) {
	a.media.mu.Lock()
	m := a.SyncV2
	a.media.mu.Unlock()
	if m == nil || !m.domainEnabled(d) {
		return
	}
	a.mediaBackground(func(ctx context.Context) {
		mediaWarning("enqueue "+string(d), m.capture(ctx, d, nil))
		m.NotifyQuickChange()
	})
}

func (m *SyncV2Manager) sourceChanged(row library.Source) {
	if !library.IsConfigSyncableSourceKind(row.Kind) {
		return
	}
	m.app.syncChanged(syncv2.DomainLibrary)
	if !vfs.SourceKind(row.Kind).LocalCredentialsOnly() && m.domainEnabled(syncv2.DomainSecrets) {
		m.app.mediaBackground(func(ctx context.Context) {
			mediaWarning("enqueue source credential", m.capture(ctx, syncv2.DomainSecrets, func(op syncv2.SyncOp) bool {
				return op.EntityKey == "source:"+row.ID
			}))
			m.NotifyQuickChange()
		})
	}
}

func (m *SyncV2Manager) favoriteChanged(ctx context.Context) {
	mediaWarning("enqueue favorites", m.capture(ctx, syncv2.DomainPlayback, func(o syncv2.SyncOp) bool {
		return o.Kind == library.SyncKindFavorite || o.Kind == library.SyncKindCatalog
	}))
	m.NotifyQuickChange()
}

func (m *SyncV2Manager) playbackChanged(ctx context.Context, key, event string) {
	if event != syncv2.PlaybackPause && event != syncv2.PlaybackExit && event != syncv2.PlaybackEpisodeChange {
		return
	}
	mediaWarning("enqueue playback", m.capture(ctx, syncv2.DomainPlayback, func(o syncv2.SyncOp) bool {
		return o.Kind == library.SyncKindCatalog || o.EntityKey == key && (o.Kind == library.SyncKindCatalogPlay || o.Kind == library.SyncKindWatch)
	}))
	m.NotifyPlaybackEvent(event)
}

func (m *SyncV2Manager) LocalDevice() syncv2.DeviceInfo {
	return m.device
}

func (m *SyncV2Manager) hasStaleSelfPlaying() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.staleSelfPlaying
}

func sameNowPlaying(a, b *syncv2.NowPlayingPayload) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.MediaKey == b.MediaKey && a.MediaID == b.MediaID && a.EpisodeID == b.EpisodeID && a.DeviceName == b.DeviceName
}

func (m *SyncV2Manager) loadPersistedNowPlaying(ctx context.Context) {
	if m.db == nil {
		return
	}
	raw, err := m.GetCursor(ctx, "now-playing", "remote")
	now := time.Now()
	if err == nil && raw != "" {
		var saved map[string]syncv2.NowPlayingPayload
		if json.Unmarshal([]byte(raw), &saved) == nil {
			m.mu.Lock()
			for id, np := range saved {
				if id != m.device.DeviceID && np.Valid(id) && np.IsFresh(now) {
					m.remotePlaying[id] = np
				}
			}
			m.armNowPlayingTimerLocked()
			m.mu.Unlock()
		}
	}
	if revs, err := m.revisions(ctx, syncv2.DomainPlayback); err == nil {
		id := syncv2.KindNowPlaying + "\x00" + m.device.DeviceID
		if r, ok := revs[id]; ok && !r.Deleted {
			m.mu.Lock()
			m.staleSelfPlaying = true
			m.mu.Unlock()
		}
	}
}

func (m *SyncV2Manager) saveRemoteNowPlaying(ctx context.Context, snapshot map[string]syncv2.NowPlayingPayload) error {
	if m.db == nil {
		return nil
	}
	if len(snapshot) == 0 {
		return m.SetCursor(ctx, "now-playing", "remote", "")
	}
	b, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return m.SetCursor(ctx, "now-playing", "remote", string(b))
}

func (m *SyncV2Manager) applyRemoteNowPlayingOp(op syncv2.SyncOp) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if op.EntityKey == m.device.DeviceID {
		if !op.Deleted && m.publishedPlaying == nil {
			m.staleSelfPlaying = true
		} else if op.Deleted {
			m.staleSelfPlaying = false
		}
		return
	}
	if op.Deleted {
		delete(m.remotePlaying, op.EntityKey)
		return
	}
	var np syncv2.NowPlayingPayload
	if json.Unmarshal(op.Payload, &np) == nil && np.Valid(op.EntityKey) && np.IsFresh(time.Now()) {
		m.remotePlaying[op.EntityKey] = np
	} else {
		delete(m.remotePlaying, op.EntityKey)
	}
}

// Caller holds m.mu.
func (m *SyncV2Manager) armNowPlayingTimerLocked() {
	if m.nowPlayingTimer != nil {
		m.nowPlayingTimer.Stop()
		m.nowPlayingTimer = nil
	}
	if m.closed || len(m.remotePlaying) == 0 {
		return
	}
	var earliest time.Time
	for _, np := range m.remotePlaying {
		exp := np.ExpiresAt()
		if exp.IsZero() {
			continue
		}
		if earliest.IsZero() || exp.Before(earliest) {
			earliest = exp
		}
	}
	if earliest.IsZero() {
		return
	}
	delay := max(time.Until(earliest)+time.Second, time.Second)
	m.nowPlayingTimer = time.AfterFunc(delay, m.pruneExpiredNowPlaying)
}

func (m *SyncV2Manager) pruneExpiredNowPlaying() {
	now := time.Now()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	pruned := false
	for id, np := range m.remotePlaying {
		if !np.IsFresh(now) {
			delete(m.remotePlaying, id)
			pruned = true
		}
	}
	snapshot := maps.Clone(m.remotePlaying)
	m.armNowPlayingTimerLocked()
	m.mu.Unlock()
	if pruned {
		m.app.mediaBackground(func(ctx context.Context) {
			_ = m.saveRemoteNowPlaying(ctx, snapshot)
		})
		m.app.media.changes.notifyUI()
	}
}

func formatSyncPlatformName(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "darwin", "macos":
		return "Mac"
	case "ios":
		return "iPhone"
	case "tvos":
		return "Apple TV"
	case "windows":
		return "Windows"
	case "android":
		return "Android"
	case "linux":
		return "Linux"
	default:
		return strings.TrimSpace(platform)
	}
}

func (m *SyncV2Manager) ActiveRemotePlaybacks() []syncv2.NowPlayingPayload {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.remotePlaying) == 0 {
		return nil
	}
	deviceNames := make(map[string]string, len(m.status.Devices))
	for _, dev := range m.status.Devices {
		if name := strings.TrimSpace(dev.Name); name != "" {
			deviceNames[dev.DeviceID] = name
		}
	}
	out := make([]syncv2.NowPlayingPayload, 0, len(m.remotePlaying))
	for id, np := range m.remotePlaying {
		if id == m.device.DeviceID || !np.IsFresh(now) {
			continue
		}
		if strings.TrimSpace(np.DeviceName) == "" {
			if name := deviceNames[id]; name != "" {
				np.DeviceName = name
			} else if plat := formatSyncPlatformName(np.Platform); plat != "" {
				np.DeviceName = plat
			} else {
				np.DeviceName = id
			}
		}
		out = append(out, np)
	}
	slices.SortFunc(out, func(a, b syncv2.NowPlayingPayload) int {
		if a.UpdatedAt > b.UpdatedAt {
			return -1
		}
		if a.UpdatedAt < b.UpdatedAt {
			return 1
		}
		return strings.Compare(a.DeviceID, b.DeviceID)
	})
	return out
}

func (m *SyncV2Manager) clearNowPlayingBeforeClose(ctx context.Context) error {
	m.mu.Lock()
	hasPublished := m.publishedPlaying != nil || m.staleSelfPlaying
	m.mu.Unlock()
	if !hasPublished {
		return nil
	}
	return m.writeNowPlayingOp(ctx, nil)
}

// UpdateNowPlaying publishes or clears this device's active portable playback
// session. Identical sessions are ignored so steady playback emits zero cloud
// requests.
func (m *SyncV2Manager) UpdateNowPlaying(ctx context.Context, session *syncv2.NowPlayingPayload) error {
	if !m.domainEnabled(syncv2.DomainPlayback) {
		return nil
	}
	var normalized *syncv2.NowPlayingPayload
	if session != nil {
		cp := *session
		cp.DeviceID = m.device.DeviceID
		if strings.TrimSpace(cp.DeviceName) == "" {
			cp.DeviceName = m.device.Name
		}
		if strings.TrimSpace(cp.Platform) == "" {
			cp.Platform = m.device.Platform
		}
		if cp.UpdatedAt <= 0 {
			cp.UpdatedAt = time.Now().UnixMilli()
		}
		if cp.Valid(m.device.DeviceID) {
			normalized = &cp
		}
	}
	m.mu.Lock()
	closed := m.closed
	unchanged := sameNowPlaying(m.publishedPlaying, normalized) && (normalized != nil || !m.staleSelfPlaying)
	m.mu.Unlock()
	if closed || unchanged {
		return nil
	}
	if err := m.writeNowPlayingOp(ctx, normalized); err != nil {
		return err
	}
	if normalized != nil {
		// Sync online catalog card & episode mapping alongside now_playing so
		// other devices can display newly-started catalog items immediately.
		mediaWarning("enqueue catalog for now playing", m.capture(ctx, syncv2.DomainPlayback, func(o syncv2.SyncOp) bool {
			return o.Kind == library.SyncKindCatalog || o.EntityKey == normalized.MediaKey && o.Kind == library.SyncKindCatalogPlay
		}))
		m.NotifyPlaybackEvent(syncv2.PlaybackStart)
	} else {
		m.NotifyPlaybackEvent(syncv2.PlaybackExit)
	}
	return nil
}

func (m *SyncV2Manager) writeNowPlayingOp(ctx context.Context, session *syncv2.NowPlayingPayload) error {
	m.local.Lock()
	defer m.local.Unlock()
	m.mu.Lock()
	unchanged := sameNowPlaying(m.publishedPlaying, session) && (session != nil || !m.staleSelfPlaying)
	m.mu.Unlock()
	if unchanged {
		return nil
	}
	rev, err := m.revisions(ctx, syncv2.DomainPlayback)
	if err != nil {
		return err
	}
	op := syncv2.SyncOp{
		Domain:    syncv2.DomainPlayback,
		Kind:      syncv2.KindNowPlaying,
		EntityKey: m.device.DeviceID,
	}
	id := entity(op)
	if prev, ok := rev[id]; ok {
		m.clock.Receive(prev.HLC)
	}
	op.HLC = m.clock.Now()
	if session == nil {
		op.Deleted = true
	} else {
		data, err := json.Marshal(*session)
		if err != nil {
			return err
		}
		op.Payload = data
	}
	hash, err := m.digest(op)
	if err != nil {
		return err
	}
	if err := m.enqueue(ctx, op); err != nil {
		return err
	}
	rev[id] = syncRevision{op.HLC, hash, op.Deleted}
	if err := m.saveRevisions(ctx, syncv2.DomainPlayback, rev); err != nil {
		return err
	}
	var saved *syncv2.NowPlayingPayload
	if session != nil {
		cp := *session
		saved = &cp
	}
	m.mu.Lock()
	m.publishedPlaying = saved
	m.staleSelfPlaying = false
	m.mu.Unlock()
	return nil
}
