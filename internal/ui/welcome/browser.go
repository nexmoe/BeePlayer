package welcome

import (
	"context"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cloud"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/nas"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	jfAuthModeAccount = "account"
	jfAuthModeAPIKey  = "apikey"

	plexAuthIdle       = "idle"
	plexAuthStarting   = "starting"
	plexAuthWaiting    = "waiting"
	plexAuthAuthorized = "authorized"

	defaultPlexPollInterval = 2 * time.Second
	defaultPlexAuthTimeout  = 15 * time.Minute
)

type sourceFormState struct {
	editingID       *ui.Signal[string]
	kind            *ui.Signal[string]
	legacyMarket    string
	browseOnly      *ui.Signal[bool]
	driveChoosing   *ui.Signal[bool]
	driveLocation   *ui.Signal[string]
	name            *ui.Signal[string]
	localPath       *ui.Signal[string]
	endpoint        *ui.Signal[string]
	region          *ui.Signal[string]
	bucket          *ui.Signal[string]
	prefix          *ui.Signal[string]
	forcePathStyle  *ui.Signal[bool]
	accessKeyID     *ui.Signal[string]
	secretAccessKey *ui.Signal[string]
	publicBaseURL   *ui.Signal[string]
	host            *ui.Signal[string]
	port            *ui.Signal[string]
	share           *ui.Signal[string]
	exportPath      *ui.Signal[string]
	username        *ui.Signal[string]
	password        *ui.Signal[string]
	privateKeyPath  *ui.Signal[string]
	guest           *ui.Signal[bool]
	useTLS          *ui.Signal[bool]
	url             *ui.Signal[string]
	apiKey          *ui.Signal[string]
	userID          *ui.Signal[string]
	token           *ui.Signal[string]
	providerKey     *ui.Signal[string]
	pluginID        *ui.Signal[string]
	pluginMu        sync.Mutex
	pluginFields    map[string]*ui.Signal[string]
	pluginBools     map[string]*ui.Signal[bool]
	errMsg          *ui.Signal[string]

	// Jellyfin / Emby account sign-in state
	jfAuthMode  *ui.Signal[string]
	jfSigningIn *ui.Signal[bool]
	jfSignedIn  *ui.Signal[bool]
	jfAuthErr   *ui.Signal[string]

	// Plex OAuth PIN sign-in state
	plexState        *ui.Signal[string]
	plexPINCode      *ui.Signal[string]
	plexAuthURL      *ui.Signal[string]
	plexErr          *ui.Signal[string]
	plexServers      *ui.Signal[[]PlexDiscoveredServer]
	plexSelectedURL  *ui.Signal[string]
	plexPollInterval time.Duration

	authMu         sync.Mutex
	jfAuthCancel   context.CancelFunc
	plexPollCancel context.CancelFunc
	jfAuthSeq      atomic.Uint64
	plexAuthSeq    atomic.Uint64
}

func newSourceFormState() *sourceFormState {
	return &sourceFormState{
		editingID:        ui.NewSignal(""),
		kind:             ui.NewSignal(string(SourceLocal)),
		browseOnly:       ui.NewSignal(false),
		driveChoosing:    ui.NewSignal(false),
		name:             ui.NewSignal(""),
		localPath:        ui.NewSignal(""),
		endpoint:         ui.NewSignal(""),
		region:           ui.NewSignal("auto"),
		bucket:           ui.NewSignal(""),
		prefix:           ui.NewSignal(""),
		forcePathStyle:   ui.NewSignal(true),
		accessKeyID:      ui.NewSignal(""),
		secretAccessKey:  ui.NewSignal(""),
		publicBaseURL:    ui.NewSignal(""),
		host:             ui.NewSignal(""),
		port:             ui.NewSignal(""),
		share:            ui.NewSignal(""),
		exportPath:       ui.NewSignal(""),
		username:         ui.NewSignal(""),
		password:         ui.NewSignal(""),
		privateKeyPath:   ui.NewSignal(""),
		guest:            ui.NewSignal(false),
		useTLS:           ui.NewSignal(false),
		url:              ui.NewSignal(""),
		apiKey:           ui.NewSignal(""),
		userID:           ui.NewSignal(""),
		token:            ui.NewSignal(""),
		providerKey:      ui.NewSignal(""),
		pluginID:         ui.NewSignal(""),
		pluginFields:     make(map[string]*ui.Signal[string]),
		pluginBools:      make(map[string]*ui.Signal[bool]),
		errMsg:           ui.NewSignal(""),
		jfAuthMode:       ui.NewSignal(jfAuthModeAPIKey),
		jfSigningIn:      ui.NewSignal(false),
		jfSignedIn:       ui.NewSignal(false),
		jfAuthErr:        ui.NewSignal(""),
		plexState:        ui.NewSignal(plexAuthIdle),
		plexPINCode:      ui.NewSignal(""),
		plexAuthURL:      ui.NewSignal(""),
		plexErr:          ui.NewSignal(""),
		plexServers:      ui.NewSignalFunc([]PlexDiscoveredServer(nil), nil),
		plexSelectedURL:  ui.NewSignal(""),
		plexPollInterval: defaultPlexPollInterval,
	}
}

// cancelMediaAuth cancels any in-flight Jellyfin sign-in or Plex PIN polling goroutine.
// It touches no reactive signals so it is safe to call from ui.Watch / ui.OnCleanup.
func (f *sourceFormState) cancelMediaAuth() {
	f.jfAuthSeq.Add(1)
	f.plexAuthSeq.Add(1)
	f.authMu.Lock()
	jfCancel := f.jfAuthCancel
	f.jfAuthCancel = nil
	plexCancel := f.plexPollCancel
	f.plexPollCancel = nil
	f.authMu.Unlock()
	if jfCancel != nil {
		jfCancel()
	}
	if plexCancel != nil {
		plexCancel()
	}
}

func (f *sourceFormState) resetAuthUI(defaultJFMode string) {
	f.cancelMediaAuth()
	if defaultJFMode == "" {
		defaultJFMode = jfAuthModeAPIKey
	}
	f.jfAuthMode.Set(defaultJFMode)
	f.jfSigningIn.Set(false)
	f.jfSignedIn.Set(false)
	f.jfAuthErr.Set("")
	f.plexState.Set(plexAuthIdle)
	f.plexPINCode.Set("")
	f.plexAuthURL.Set("")
	f.plexErr.Set("")
	f.plexServers.Set(nil)
	f.plexSelectedURL.Set("")
}

func pluginFormScope(id, key string) string {
	if key == "" {
		return id
	}
	return id + "/" + key
}
func pluginFieldMapKey(pluginID, fieldKey string) string {
	return pluginID + "::" + fieldKey
}

func (f *sourceFormState) getPluginFieldSig(pluginID, fieldKey, defVal string) *ui.Signal[string] {
	k := pluginFieldMapKey(pluginID, fieldKey)
	f.pluginMu.Lock()
	defer f.pluginMu.Unlock()
	if sig, ok := f.pluginFields[k]; ok {
		return sig
	}
	sig := ui.NewSignal(defVal)
	f.pluginFields[k] = sig
	return sig
}

func (f *sourceFormState) getPluginBoolSig(pluginID, fieldKey string, defVal bool) *ui.Signal[bool] {
	k := pluginFieldMapKey(pluginID, fieldKey)
	f.pluginMu.Lock()
	defer f.pluginMu.Unlock()
	if sig, ok := f.pluginBools[k]; ok {
		return sig
	}
	sig := ui.NewSignal(defVal)
	f.pluginBools[k] = sig
	return sig
}

// Use the same predicate for rendering, validation and submission. Only
// selectors may control visibility, never secret values.
func (f *sourceFormState) fieldVisible(schema PluginSourceSchema, field PluginSourceField, watch bool) bool {
	cond := field.VisibleWhen
	if cond == nil {
		return true
	}
	for _, selector := range schema.Fields {
		if selector.Key != cond.Key || !strings.EqualFold(selector.Type, "select") {
			continue
		}
		sig := f.getPluginFieldSig(pluginFormScope(schema.PluginID, schema.ProviderKey), selector.Key, selectDefault(selector))
		value := sig.Peek()
		if watch {
			value = sig.Get()
		}
		return slices.Contains(cond.Values, value)
	}
	return false
}

func selectDefault(field PluginSourceField) string {
	if field.Default != "" {
		return field.Default
	}
	if len(field.Choices) != 0 {
		return field.Choices[0].Value
	}
	if len(field.Options) != 0 {
		return field.Options[0]
	}
	return ""
}

func (f *sourceFormState) seedPluginDefaults(schema PluginSourceSchema) {
	if f.name.Peek() == "" {
		f.name.Set(firstNonEmptyStr(schema.DefaultName, schema.Label))
	}
	for _, fld := range schema.Fields {
		ft := strings.ToLower(strings.TrimSpace(fld.Type))
		if ft == "toggle" || ft == "bool" || ft == "switch" {
			_ = f.getPluginBoolSig(pluginFormScope(schema.PluginID, schema.ProviderKey), fld.Key, strings.EqualFold(strings.TrimSpace(fld.Default), "true"))
		} else {
			def := fld.Default
			if ft == "select" {
				def = selectDefault(fld)
			}
			_ = f.getPluginFieldSig(pluginFormScope(schema.PluginID, schema.ProviderKey), fld.Key, def)
		}
	}
}

func (f *sourceFormState) resetForNew(kind SourceKind, hasMediaAuth bool) {
	if kind == "" {
		kind = SourceLocal
	}
	f.editingID.Set("")
	f.kind.Set(string(kind))
	f.name.Set("")
	f.localPath.Set("")
	f.endpoint.Set("")
	f.region.Set("auto")
	f.bucket.Set("")
	f.prefix.Set("")
	f.forcePathStyle.Set(true)
	f.accessKeyID.Set("")
	f.secretAccessKey.Set("")
	f.publicBaseURL.Set("")
	f.host.Set("")
	f.port.Set("")
	f.share.Set("")
	f.exportPath.Set("")
	f.username.Set("")
	f.password.Set("")
	f.privateKeyPath.Set("")
	f.guest.Set(false)
	f.useTLS.Set(false)
	f.url.Set("")
	f.browseOnly.Set(false)
	f.driveChoosing.Set(false)
	f.legacyMarket = ""
	if d, ok := cloud.Lookup(kind); ok {
		f.name.Set(d.DisplayName())
		f.url.Set(d.DefaultURL)
	}
	if kind.IsNASShare() || kind.IsNASMedia() {
		f.name.Set(nas.DisplayName(kind))
	}
	if kind.IsNASShare() {
		f.port.Set(nas.DefaultPort)
	}
	if kind.IsStreaming() {
		f.name.Set(kind.StreamingName())
	}
	f.apiKey.Set("")
	f.userID.Set("")
	f.token.Set("")
	f.pluginID.Set("")
	f.providerKey.Set("")
	f.pluginMu.Lock()
	clear(f.pluginFields)
	clear(f.pluginBools)
	f.pluginMu.Unlock()
	f.errMsg.Set("")
	defaultMode := jfAuthModeAPIKey
	if hasMediaAuth {
		defaultMode = jfAuthModeAccount
	}
	f.resetAuthUI(defaultMode)
}

func (f *sourceFormState) loadFrom(src SourceItem) {
	c := src.Config
	kind := c.Kind
	if kind == "" {
		kind = src.Kind
	}
	f.resetForNew(kind, false)
	f.editingID.Set(src.ID)
	// A retired plugin subscription may not have an installed form schema.
	// Show its recovery instructions before the user attempts to save it.
	f.errMsg.Set(strings.TrimSpace(src.LastError))
	name := c.Name
	if name == "" {
		name = src.Name
	}
	f.name.Set(name)
	f.localPath.Set(c.LocalPath)
	if c.Endpoint != "" {
		f.endpoint.Set(c.Endpoint)
	} else if kind == SourceS3 {
		f.endpoint.Set(src.Endpoint)
	}
	if c.Region != "" {
		f.region.Set(c.Region)
	}
	f.bucket.Set(c.Bucket)
	f.prefix.Set(c.Prefix)
	f.forcePathStyle.Set(c.ForcePathStyle)
	f.accessKeyID.Set(c.AccessKeyID)
	f.secretAccessKey.Set(c.SecretAccessKey)
	f.publicBaseURL.Set(c.PublicBaseURL)
	f.host.Set(c.Host)
	f.port.Set(c.Port)
	f.share.Set(c.Share)
	f.exportPath.Set(c.ExportPath)
	if kind.IsNASShare() {
		f.exportPath.Set(nasFolderPath(c))
		if c.Port == "" {
			f.port.Set(nas.DefaultPort)
		}
	}
	f.browseOnly.Set(c.BrowseOnly)
	f.legacyMarket = c.Market
	f.username.Set(c.Username)
	f.password.Set(c.Password)
	f.privateKeyPath.Set(c.PrivateKeyPath)
	f.guest.Set(c.Guest)
	f.useTLS.Set(c.UseTLS)
	if c.URL != "" {
		f.url.Set(c.URL)
	} else if kind.IsWebDAVDrive() && src.Endpoint != "" {
		f.url.Set(src.Endpoint)
	} else if kind == SourceWebDAV || kind.IsMediaServer() {
		f.url.Set(src.Endpoint)
	}
	f.apiKey.Set(c.APIKey)
	f.userID.Set(c.UserID)
	f.token.Set(c.Token)
	if kind == SourcePlugin {
		f.pluginID.Set(c.PluginID)
		f.providerKey.Set(c.ProviderKey)
		scope := pluginFormScope(c.PluginID, c.ProviderKey)
		for k, v := range c.PluginFields {
			f.getPluginFieldSig(scope, k, v).Set(v)
			if strings.EqualFold(v, "true") || strings.EqualFold(v, "false") {
				f.getPluginBoolSig(scope, k, strings.EqualFold(v, "true")).Set(strings.EqualFold(v, "true"))
			}
		}
	}
}

func (f *sourceFormState) toConfig(schemas []PluginSourceSchema) SourceConfig {
	kind := SourceKind(f.kind.Peek())
	if kind.IsNASShare() || kind.IsNASMedia() {
		return f.nasConfig(kind)
	}
	if kind.IsWebDAVDrive() {
		return SourceConfig{
			Name: strings.TrimSpace(f.name.Peek()), Kind: kind, BrowseOnly: f.browseOnly.Peek(),
			URL: strings.TrimSpace(f.url.Peek()), ExportPath: strings.TrimSpace(f.exportPath.Peek()),
			Username: strings.TrimSpace(f.username.Peek()), Password: f.password.Peek(),
		}
	}
	if kind.IsStreaming() {
		return SourceConfig{Name: strings.TrimSpace(f.name.Peek()), Kind: kind, Market: f.legacyMarket}
	}
	region := strings.TrimSpace(f.region.Peek())
	if kind == SourceS3 && region == "" {
		region = "auto"
	}
	cfg := SourceConfig{
		Name:            strings.TrimSpace(f.name.Peek()),
		Kind:            kind,
		LocalPath:       strings.TrimSpace(f.localPath.Peek()),
		Endpoint:        strings.TrimSpace(f.endpoint.Peek()),
		Region:          region,
		Bucket:          strings.TrimSpace(f.bucket.Peek()),
		Prefix:          strings.TrimSpace(f.prefix.Peek()),
		ForcePathStyle:  f.forcePathStyle.Peek(),
		AccessKeyID:     strings.TrimSpace(f.accessKeyID.Peek()),
		SecretAccessKey: f.secretAccessKey.Peek(),
		PublicBaseURL:   strings.TrimSpace(f.publicBaseURL.Peek()),
		Host:            strings.TrimSpace(f.host.Peek()),
		Port:            strings.TrimSpace(f.port.Peek()),
		Share:           strings.TrimSpace(f.share.Peek()),
		ExportPath:      strings.TrimSpace(f.exportPath.Peek()),
		Username:        strings.TrimSpace(f.username.Peek()),
		Password:        f.password.Peek(),
		PrivateKeyPath:  strings.TrimSpace(f.privateKeyPath.Peek()),
		Guest:           f.guest.Peek(),
		UseTLS:          f.useTLS.Peek(),
		URL:             strings.TrimSpace(f.url.Peek()),
		APIKey:          strings.TrimSpace(f.apiKey.Peek()),
		UserID:          strings.TrimSpace(f.userID.Peek()),
		Token:           strings.TrimSpace(f.token.Peek()),
	}
	if (kind == SourceJellyfin || kind == SourceEmby || kind == SourceFnOS) && cfg.APIKey != "" {
		// Once an access token / API key is obtained, avoid persisting raw password.
		cfg.Password = ""
	}
	if kind == SourcePlugin {
		pid := strings.TrimSpace(f.pluginID.Peek())
		cfg.PluginID = pid
		cfg.ProviderKey = f.providerKey.Peek()
		scope := pluginFormScope(pid, cfg.ProviderKey)
		fields := make(map[string]string)
		var matched *PluginSourceSchema
		for i := range schemas {
			if schemas[i].PluginID == pid && schemas[i].ProviderKey == cfg.ProviderKey {
				matched = &schemas[i]
				break
			}
		}
		if matched != nil {
			for _, fld := range matched.Fields {
				if !f.fieldVisible(*matched, fld, false) {
					continue
				}
				ft := strings.ToLower(strings.TrimSpace(fld.Type))
				if ft == "toggle" || ft == "bool" || ft == "switch" {
					if f.getPluginBoolSig(scope, fld.Key, strings.EqualFold(fld.Default, "true")).Peek() {
						fields[fld.Key] = "true"
					} else {
						fields[fld.Key] = "false"
					}
				} else {
					val := f.getPluginFieldSig(scope, fld.Key, fld.Default).Peek()
					if ft != "secret" && ft != "password" {
						val = strings.TrimSpace(val)
					}
					fields[fld.Key] = val
				}
			}
		} else {
			prefix := scope + "::"
			f.pluginMu.Lock()
			for k, sig := range f.pluginFields {
				if strings.HasPrefix(k, prefix) {
					fields[strings.TrimPrefix(k, prefix)] = strings.TrimSpace(sig.Peek())
				}
			}
			for k, sig := range f.pluginBools {
				if strings.HasPrefix(k, prefix) {
					if sig.Peek() {
						fields[strings.TrimPrefix(k, prefix)] = "true"
					} else {
						fields[strings.TrimPrefix(k, prefix)] = "false"
					}
				}
			}
			f.pluginMu.Unlock()
		}
		cfg.PluginFields = fields
	}
	return cfg
}

func (w *WelcomeWindow) builtinSourceKinds() []SourceKind {
	if w.deps.BuiltinSourceKinds == nil {
		return nil
	}
	return w.deps.BuiltinSourceKinds()
}

func (w *WelcomeWindow) storeSourceKinds() []SourceKind {
	if w.deps.StoreSourceKinds == nil {
		return nil
	}
	return w.deps.StoreSourceKinds()
}

func (w *WelcomeWindow) showSourceChoices() {
	// From Library and other pages, show the overview even if the user
	// previously scrolled to the providers. Only drill down from Sources.
	if w.selectedNav.Peek() != NavSources {
		w.SelectNav(NavSources)
		w.scrollFor(NavSources).ScrollTo(0, 0)
		return
	}
	if len(w.builtinSourceKinds()) == 0 && len(w.storeSourceKinds()) == 0 && len(w.pluginSourceSchemas()) == 0 {
		w.openPluginsSettings()
		return
	}
	w.sourceChoicesTarget.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
	if w.isBigScreenPeek() {
		w.focusFirstSourceChoice()
	}
}

func (w *WelcomeWindow) openAddSourceModalForKind(kind SourceKind) {
	if kind == "" {
		kind = SourceLocal
	}
	if kind.IsStreaming() {
		for _, src := range w.sources() {
			if src.Kind == kind {
				w.OpenSource(src.ID)
				return
			}
		}
		// Indexes have no setup fields. Keep the normal save and navigation
		// flow and only show the sheet if saving failed.
		w.sourceForm.resetForNew(kind, false)
		w.finalizeSubmitSourceForm()
		if w.sourceForm.errMsg.Peek() != "" {
			w.sourceModalOpen.Set(true)
		}
		return
	}
	w.sourceForm.resetForNew(kind, w.deps.MediaAuth != nil)
	if kind == SourceS3 && strings.TrimSpace(w.sourceForm.region.Peek()) == "" {
		w.sourceForm.region.Set("auto")
	}
	w.sourceModalOpen.Set(true)
}

func (w *WelcomeWindow) openAddPluginSourceModal(schema PluginSourceSchema) {
	w.sourceForm.resetForNew(SourcePlugin, w.deps.MediaAuth != nil)
	w.selectPluginSource(schema)
	w.sourceModalOpen.Set(true)
}

func (w *WelcomeWindow) selectPluginSource(schema PluginSourceSchema) {
	w.sourceForm.kind.Set(string(SourcePlugin))
	w.sourceForm.pluginID.Set(schema.PluginID)
	w.sourceForm.providerKey.Set(schema.ProviderKey)
	w.sourceForm.seedPluginDefaults(schema)
	w.sourceForm.errMsg.Set("")
	w.sourceForm.resetAuthUI(jfAuthModeAPIKey)
}

func (w *WelcomeWindow) openEditSourceModal(src SourceItem) {
	if w.prepareSavedSource(src, func() { w.showEditSourceModal(src) }) {
		return
	}
	w.showEditSourceModal(src)
}

func (w *WelcomeWindow) showEditSourceModal(src SourceItem) {
	// Subscriptions saved before multi-provider support have no provider key.
	// Never silently choose the first protocol of an ambiguous plugin.
	if id := src.Config.PluginID; id != "" && src.Config.ProviderKey == "" {
		var key string
		count := 0
		for _, schema := range w.pluginSourceSchemas() {
			if schema.PluginID == id {
				key = schema.ProviderKey
				count++
			}
		}
		if count == 1 {
			src.Config.ProviderKey = key
		}
	}
	w.sourceForm.loadFrom(src)
	w.sourceModalOpen.Set(true)
}

func (w *WelcomeWindow) closeSourceModal() {
	w.sourceForm.cancelMediaAuth()
	w.sourceModalOpen.Set(false)
}

func (w *WelcomeWindow) startJellyfinSignIn(onSuccess func()) {
	f := w.sourceForm
	if w.deps.MediaAuth == nil || f.jfSigningIn.Peek() {
		return
	}
	kind := SourceKind(f.kind.Peek())
	serverURL := strings.TrimSpace(f.url.Peek())
	username := strings.TrimSpace(f.username.Peek())
	password := f.password.Peek()
	if serverURL == "" || username == "" {
		f.jfAuthErr.Set(i18n.T("welcome.sourceForm.jfErrCredentialsRequired"))
		return
	}

	f.authMu.Lock()
	if f.jfAuthCancel != nil {
		f.jfAuthCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.jfAuthCancel = cancel
	f.authMu.Unlock()

	seq := f.jfAuthSeq.Add(1)
	f.jfSigningIn.Set(true)
	f.jfSignedIn.Set(false)
	f.jfAuthErr.Set("")
	f.errMsg.Set("")

	go func() {
		defer cancel()
		userID, token, err := w.deps.MediaAuth.AuthenticateJellyfin(ctx, kind, serverURL, username, password)
		if ctx.Err() == context.Canceled {
			return
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		w.poster.post(func() {
			if seq != f.jfAuthSeq.Load() {
				return
			}
			f.jfSigningIn.Set(false)
			if err != nil {
				f.jfAuthErr.Set(err.Error())
				return
			}
			if kind.IsNASMedia() && (serverURL != strings.TrimSpace(f.url.Peek()) || username != strings.TrimSpace(f.username.Peek()) || password != f.password.Peek()) {
				f.jfAuthErr.Set(i18n.T("welcome.sourceForm.nasChanged"))
				return
			}
			f.userID.Set(userID)
			f.apiKey.Set(token)
			if kind.IsNASMedia() {
				defer f.apiKey.Set("")
			}
			f.jfSignedIn.Set(true)
			f.jfAuthErr.Set("")
			f.errMsg.Set("")
			if onSuccess != nil {
				onSuccess()
			}
		})
	}()
}

func (w *WelcomeWindow) startPlexAuth() {
	f := w.sourceForm
	if w.deps.MediaAuth == nil {
		return
	}
	f.cancelMediaAuth()
	ctx, cancel := context.WithTimeout(context.Background(), defaultPlexAuthTimeout)
	f.authMu.Lock()
	f.plexPollCancel = cancel
	f.authMu.Unlock()

	seq := f.plexAuthSeq.Add(1)
	f.plexState.Set(plexAuthStarting)
	f.plexErr.Set("")
	f.plexPINCode.Set("")
	f.plexAuthURL.Set("")
	f.plexServers.Set(nil)
	f.plexSelectedURL.Set("")

	interval := f.plexPollInterval
	if interval <= 0 {
		interval = defaultPlexPollInterval
	}

	go func() {
		defer cancel()
		pinID, code, authURL, err := w.deps.MediaAuth.StartPlexPIN(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			w.poster.post(func() {
				if seq != f.plexAuthSeq.Load() {
					return
				}
				f.plexState.Set(plexAuthIdle)
				f.plexErr.Set(err.Error())
			})
			return
		}
		w.poster.post(func() {
			if seq != f.plexAuthSeq.Load() {
				return
			}
			f.plexPINCode.Set(code)
			f.plexAuthURL.Set(authURL)
			f.plexState.Set(plexAuthWaiting)
			if authURL != "" && w.deps.Actions.OpenExternalURL != nil {
				w.deps.Actions.OpenExternalURL(authURL)
			}
		})

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				tok, servers, ready, err := w.deps.MediaAuth.PollPlexPIN(ctx, pinID)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					w.poster.post(func() {
						if seq != f.plexAuthSeq.Load() {
							return
						}
						f.plexState.Set(plexAuthIdle)
						f.plexErr.Set(err.Error())
					})
					return
				}
				if !ready {
					continue
				}
				w.poster.post(func() {
					if seq != f.plexAuthSeq.Load() {
						return
					}
					f.plexServers.Set(servers)
					f.plexState.Set(plexAuthAuthorized)
					f.plexErr.Set("")
					f.errMsg.Set("")
					if tok != "" {
						f.token.Set(tok)
					}
					if len(servers) == 1 {
						w.selectPlexServer(servers[0])
					}
				})
				return
			}
		}
	}()
}

func (w *WelcomeWindow) cancelPlexAuth() {
	f := w.sourceForm
	f.plexAuthSeq.Add(1)
	f.authMu.Lock()
	cancel := f.plexPollCancel
	f.plexPollCancel = nil
	f.authMu.Unlock()
	if cancel != nil {
		cancel()
	}
	f.plexState.Set(plexAuthIdle)
	f.plexPINCode.Set("")
	f.plexAuthURL.Set("")
	f.plexErr.Set("")
}

func (w *WelcomeWindow) selectPlexServer(srv PlexDiscoveredServer) {
	f := w.sourceForm
	if strings.TrimSpace(f.name.Peek()) == "" && strings.TrimSpace(srv.Name) != "" {
		f.name.Set(strings.TrimSpace(srv.Name))
	}
	if strings.TrimSpace(srv.URL) != "" {
		f.url.Set(strings.TrimSpace(srv.URL))
		f.plexSelectedURL.Set(strings.TrimSpace(srv.URL))
	}
	if strings.TrimSpace(srv.Token) != "" {
		f.token.Set(strings.TrimSpace(srv.Token))
	}
	f.errMsg.Set("")
}

func (w *WelcomeWindow) submitSourceForm() {
	if w.sourceForm.driveChoosing.Peek() {
		return
	}
	w.sourceForm.errMsg.Set("")
	schemas := w.pluginSourceSchemas()
	cfg := w.sourceForm.toConfig(schemas)
	if cfg.Name == "" {
		w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errNameRequired"))
		return
	}
	if cfg.Kind.IsNASShare() || cfg.Kind.IsNASMedia() {
		w.submitNAS(cfg)
		return
	}
	if d, ok := cloud.Lookup(cfg.Kind); ok {
		if msg := validateDriveForm(d, cfg, w.sourceForm.editingID.Peek() != ""); msg != "" {
			w.sourceForm.errMsg.Set(msg)
			return
		}
	}
	switch cfg.Kind {
	case SourceLocal:
		if cfg.LocalPath == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errPathRequired"))
			return
		}
	case SourceS3:
		if cfg.Endpoint == "" || cfg.Bucket == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errS3Required"))
			return
		}
	case SourceSMB:
		if cfg.Host == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errHostRequired"))
			return
		}
	case SourceNFS, SourceSFTP, SourceFTP:
		if cfg.Host == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errHostRequired"))
			return
		}
	case SourceWebDAV, SourceJellyfin, SourceEmby, SourcePlex, SourceFnOS:
		if cfg.URL == "" {
			w.sourceForm.errMsg.Set(i18n.T("welcome.sourceForm.errURLRequired"))
			return
		}
	case SourcePlugin:
		for _, sch := range schemas {
			if sch.PluginID != cfg.PluginID || sch.ProviderKey != cfg.ProviderKey {
				continue
			}
			for _, fld := range sch.Fields {
				if !fld.Required || !w.sourceForm.fieldVisible(sch, fld, false) {
					continue
				}
				if strings.TrimSpace(cfg.PluginFields[fld.Key]) == "" {
					lbl := firstNonEmptyStr(fld.Label, fld.Key)
					w.sourceForm.errMsg.Set(i18n.Tf("welcome.sourceForm.required", map[string]any{"field": lbl}))
					return
				}
			}
			break
		}
	}

	if (cfg.Kind == SourceJellyfin || cfg.Kind == SourceEmby || cfg.Kind == SourceFnOS) &&
		w.deps.MediaAuth != nil &&
		w.sourceForm.jfAuthMode.Peek() == jfAuthModeAccount &&
		cfg.APIKey == "" &&
		cfg.Username != "" {
		w.startJellyfinSignIn(func() {
			w.finalizeSubmitSourceForm()
		})
		return
	}

	w.finalizeSubmitSourceForm()
}

func (w *WelcomeWindow) finalizeSubmitSourceForm() {
	cfg := w.sourceForm.toConfig(w.pluginSourceSchemas())
	if w.deps.Sources == nil {
		w.closeSourceModal()
		return
	}

	editID := w.sourceForm.editingID.Peek()
	var (
		saved SourceItem
		err   error
	)
	if editID != "" {
		saved, err = w.deps.Sources.UpdateSource(editID, cfg)
	} else {
		saved, err = w.deps.Sources.AddSource(cfg)
	}
	if err != nil {
		w.sourceForm.errMsg.Set(err.Error())
		return
	}
	w.closeSourceModal()
	// Refresh is asynchronous. Invalidate the cached source list for the
	// scan watcher and for navigation after editing an existing source.
	w.sourceProvider = nil
	if saved.ID != "" && !saved.ScanDisabled && !saved.Kind.IsStreaming() && !cfg.BrowseOnly {
		w.watchSourceScan(saved.ID)
	}
	w.Refresh()
	if editID == "" && !saved.Kind.IsStreaming() {
		w.SelectNav(NavAllMedia)
	} else if saved.ID != "" && (editID == "" || w.selectedNav.Peek() != NavSources) {
		w.OpenSource(saved.ID)
	}
}

func cleanBrowserPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.Trim(p, "/")
	if p == "." {
		return ""
	}
	return p
}

func parentBrowserPath(p string) string {
	p = cleanBrowserPath(p)
	if p == "" {
		return ""
	}
	dir := path.Dir(p)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}

// BreadcrumbSegments splits a normalized POSIX browser path into cumulative segments.
func BreadcrumbSegments(dirPath string) []struct {
	Label string
	Path  string
} {
	clean := cleanBrowserPath(dirPath)
	if clean == "" {
		return nil
	}
	parts := strings.Split(clean, "/")
	out := make([]struct {
		Label string
		Path  string
	}, 0, len(parts))
	cur := ""
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		out = append(out, struct {
			Label string
			Path  string
		}{Label: seg, Path: cur})
	}
	return out
}

func (w *WelcomeWindow) openSourceDir(sourceID, dirPath string) {
	clean := cleanBrowserPath(dirPath)
	prev, sameSource := w.browserPath.Peek(), w.browserSourceID.Peek() == sourceID
	w.browserSourceID.Set(sourceID)
	w.browserPath.Set(clean)
	w.browserError.Set("")
	if w.isBigScreenPeek() {
		scope := "nav:" + SourceNavID(sourceID)
		w.tvPending = scope
		// Empty or failed directories should focus their path, never Rescan.
		w.rememberFocus(scope, "header:breadcrumb:"+clean)
		w.scrollFor(SourceNavID(sourceID)).ScrollTo(0, 0)
	}
	if w.deps.Sources == nil {
		w.browserEntries.Set(nil)
		return
	}
	w.browserLoading.Set(true)
	entries, err := w.deps.Sources.ListDir(context.Background(), sourceID, clean)
	w.browserLoading.Set(false)
	if err != nil {
		w.browserError.Set(err.Error())
		w.browserEntries.Set(nil)
		return
	}
	if w.isBigScreenPeek() && len(entries) > 0 {
		// A breadcrumb may skip multiple levels. Restore the direct child
		// on that path, falling back to the first row if it disappeared.
		target := entries[0].Path
		if sameSource && prev != "" {
			for _, entry := range entries {
				if entry.IsDir && strings.HasPrefix(prev+"/", cleanBrowserPath(entry.Path)+"/") {
					target = entry.Path
					break
				}
			}
		}
		w.rememberFocus("nav:"+SourceNavID(sourceID), "entry:"+target)
	}
	w.browserEntries.Set(entries)
}

func (w *WelcomeWindow) findSource(sourceID string) (SourceItem, bool) {
	for _, src := range w.sources() {
		if src.ID == sourceID {
			return src, true
		}
	}
	return SourceItem{}, false
}

func (w *WelcomeWindow) renderBrowserHeaderLeft(sourceID string, colors func() studio.Colors) {
	type browserHeaderKey struct {
		found    bool
		id       string
		name     string
		kind     SourceKind
		pluginID string
		curPath  string
		tv       bool
	}
	ui.DynamicOn(func() browserHeaderKey {
		_ = w.dataRev.Get()
		curPath := cleanBrowserPath(w.browserPath.Get())
		src, ok := w.findSource(sourceID)
		if !ok {
			return browserHeaderKey{curPath: curPath}
		}
		return browserHeaderKey{
			found:    true,
			id:       src.ID,
			name:     src.Name,
			kind:     src.Kind,
			pluginID: src.Config.PluginID,
			curPath:  curPath,
			tv:       w.isBigScreen(),
		}
	}, func(k browserHeaderKey) {
		curPath := k.curPath
		if curPath != "" && !k.tv {
			w.renderMinimalBackButton(colors)
		}
		if !k.found {
			return
		}
		segs := BreadcrumbSegments(curPath)
		rootFont, segmentFont := float32(13.5), float32(13)
		iconSize, separatorSize := float32(16), float32(12)
		var crumbStyle s.Attr
		if k.tv {
			tk := studio.BigScreenLayoutTokens(viewportWidthPeek())
			rootFont, segmentFont = tk.Type.Control, tk.Type.Control
			iconSize, separatorSize = tk.Chrome.CircleBtnIcon, tk.Type.Meta
			// The horizontal scroller clips lifted or scaled focus rings.
			crumbStyle = s.Of(s.Height(tk.Chrome.TabPillHeight), s.Radius(12), s.Padding(0, 14),
				s.NoShrink(true), s.MaxWidth(300), s.Focused(s.Scale(1), s.Y(0)))
		}
		scroll := ui.NewScrollState()
		ui.Row().
			Role(ui.RoleNone).
			Label("Browser Breadcrumb Bar").
			Scrollbars(false).
			TrackScroll(scroll).
			OnScroll(w.shelfScrollHandler(scroll, nil)).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(4),
				s.Overflow(s.ScrollX),
			).
			Children(func() {
				w.tvButton("header:breadcrumb:", func() { w.openSourceDir(k.id, "") }).
					Label("Breadcrumb Root "+k.name).
					Style(
						s.Height(28),
						s.Padding(0, 8, 0, 0),
						s.Radius(8),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Gap(6),
						s.Cursor(s.CursorPointer),
						crumbStyle,
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							col := sc.TextPrimary
							if len(segs) > 0 {
								col = sc.TextSecondary
							}
							return s.Of(
								s.TextColor(col),
								s.Hover(s.TextColor(sc.TextPrimary)),
							)
						}),
					).Children(func() {
					renderSourceTile(w.sourcePluginIcon(k.kind, k.pluginID), "Breadcrumb "+k.id, iconSize, nil, colors)
					ui.Text(k.name).Style(
						s.FontSize(rootFont),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.TextAlign(s.Start),
					)
				})

				for i, seg := range segs {
					target := seg.Path
					lbl := seg.Label
					isLast := i == len(segs)-1
					welcomeLineIcon("chevron-right", separatorSize, 1.7, studio.SubtleIconColor)
					w.tvButton("header:breadcrumb:"+target, func() { w.openSourceDir(k.id, target) }).
						Label("Breadcrumb "+lbl).
						Style(
							s.Height(26),
							s.Padding(0, 7),
							s.Radius(7),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Cursor(s.CursorPointer),
							crumbStyle,
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								sc := colors()
								col := sc.TextSecondary
								if isLast {
									col = sc.TextPrimary
								}
								return s.Of(
									s.TextColor(col),
									s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
								)
							}),
						).Children(func() {
						weight := s.Medium
						if isLast {
							weight = s.Semibold
						}
						ui.Text(lbl).Style(s.FontSize(segmentFont), s.FontWeight(weight), s.SingleLine(true), s.TextAlign(s.Start))
					})
				}
			})
	})
}

func (w *WelcomeWindow) renderBrowserHeaderRight(sourceID string, colors func() studio.Colors) {
	ui.Dynamic(func() {
		_ = w.dataRev.Get()
		src, hasSrc := w.findSource(sourceID)
		if !hasSrc {
			return
		}
		refreshSize, moreSize, menuWidth := float32(15), float32(16), float32(184)
		if w.isBigScreen() {
			refreshSize, moreSize, menuWidth = 26, 26, 340
		}
		if src.Status != SourceScanning {
			rescanLabel := i18n.T("welcome.action.rescan")
			w.browserScanButton("header:rescan", func() { w.triggerRescanSource(sourceID) }).
				Label(rescanLabel).
				Tooltip(rescanLabel).
				Style(minimalHeaderIconBtnStyle(colors, nil)).
				Children(func() {
					welcomeLineIcon("refresh", refreshSize, 1.9, studio.PrimaryIconColor)
				})
		}

		moreOpen := ui.NewSignal(false)
		moreBtn := ui.ButtonBase().
			Label("Source Actions").
			Tooltip(i18n.T("welcome.detail.moreActions")).
			Style(minimalHeaderIconBtnStyle(colors, nil)).
			Children(func() {
				welcomeMoreDotsIcon(moreSize, studio.PrimaryIconColor)
			})
		w.registerFocusElement(w.currentFocusScope(), "header:actions", moreBtn, false, func() { moreOpen.Set(true) })
		studio.AttachMenu(moreBtn, moreOpen, "Source Actions Menu", menuWidth, colors, func(m *studio.MenuBuilder) {
			m.BindTVItems(w.bindTVMenu(moreOpen))
			m.Item(i18n.T("welcome.sources.editBtn"), false, func() {
				w.openEditSourceModal(src)
			}, func() {
				welcomeLineIcon("sliders", 14.5, 1.75, studio.MutedIconColor)
				ui.Text(i18n.T("welcome.sources.editBtn")).Role(ui.RoleNone).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true))
			})
			m.Item(i18n.T("welcome.sources.removeBtn"), true, func() {
				w.openDeleteSourceDialog(src)
			}, func() {
				welcomeLineIcon("trash", 14.5, 1.75, func(dark bool) s.Color { return colors().Danger })
				ui.Text(i18n.T("welcome.sources.removeBtn")).Role(ui.RoleNone).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.SingleLine(true))
			})
			w.appendPluginBrowserActions(m, sourceID)
		})
	})
}

func (w *WelcomeWindow) renderSourceBrowserView(viewCtx context.Context, sourceID string, colors func() studio.Colors) {
	scroll := w.scrollFor(SourceNavID(sourceID))
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Source Browser "+sourceID).
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				return s.Padding(PagePadTop, effectivePagePadRight(), w.pageBottomPadding(), effectivePagePadLeft())
			}),
		).Children(emptystate.Viewport(s.Gap(14), func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			if _, ok := w.findSource(sourceID); !ok {
				w.renderEmptyState(emptystate.Config{
					Label:        "Source Missing Card",
					FillHeight:   true,
					Illustration: emptystate.FolderIllustration(),
					Title:        i18n.T("welcome.browser.notFound"),
					Colors:       studio.EmptyStatePalette(colors),
				})
			}
		})

		// Per-source scan error banner with Retry Scan action
		w.renderSourceErrorBannerSlot(sourceID, colors)

		// Per-source scan completion confirmation banner (auto-dismisses after ~5s)
		w.renderScanDoneBannerSlot(sourceID, colors)

		// TMDB setup hint banner (when source is scannable, not scanning, and movie/TV items await metadata)
		w.renderTMDBSetupHintSlot("Browser TMDB Setup Hint", func() bool {
			src, ok := w.findSource(sourceID)
			return ok && !src.ScanDisabled && src.Status != SourceScanning
		}, colors)

		// Directory listing card
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			src, ok := w.findSource(sourceID)
			if !ok {
				return
			}

			if errStr := w.browserError.Get(); errStr != "" {
				studio.StudioCard("Browser Error Card", colors, s.Padding(16, studio.CardPadX), func() {
					ui.Text(errStr).Style(
						s.Width(s.Fill),
						s.FontSize(12.5),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
					)
				})
				return
			}

			entries := w.browserEntries.Get()
			if len(entries) == 0 {
				w.renderEmptyState(emptystate.Config{
					Label:        "Browser Empty Card",
					FillHeight:   true,
					Illustration: emptystate.FolderIllustration(),
					Title:        i18n.T("welcome.browser.emptyDir"),
					Colors:       studio.EmptyStatePalette(colors),
				})
				return
			}

			// TV rows keep metadata in the focusable button. Desktop uses a table.
			tk := studio.ResolveLayoutTokens(w.isBigScreen(), viewportWidthPeek())
			studio.StudioCard("Browser Entries Card", colors, s.Attr{}, func() {
				if tk.BigScreen {
					for i, entry := range entries {
						if i > 0 {
							w.cardDivider(colors)
						}
						w.renderBrowserEntryRow(viewCtx, src, entry, tk, colors)
					}
					return
				}
				// Column header row
				ui.Row().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Gap(12),
					s.Dynamic(func() s.Attr {
						px := studio.CardPadX
						if isCompactLayout() {
							px = 12
						}
						return s.Of(
							s.Padding(8, px),
							s.Background(colors().TileSurface),
						)
					}),
				).Children(func() {
					ui.Text(i18n.T("welcome.browser.colName")).
						Role(ui.RoleNone).
						Label("Browser Col Name").
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					ui.Show(func() bool { return !isCompactLayout() }, func() {
						ui.Text(i18n.T("welcome.browser.colType")).Style(
							s.Width(76),
							s.NoShrink(true),
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					})
					ui.Text(i18n.T("welcome.browser.colSize")).Style(
						s.NoShrink(true),
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							wCol := float32(74)
							if isCompactLayout() {
								wCol = 64
							}
							return s.Of(s.Width(wCol), s.TextColor(colors().TextMuted))
						}),
					)
					ui.Show(func() bool { return !isCompactLayout() }, func() {
						ui.Text(i18n.T("welcome.browser.colDate")).Style(
							s.Width(96),
							s.NoShrink(true),
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					})
					ui.Box().Style(s.Width(32), s.NoShrink(true))
				})

				for _, entry := range entries {
					e := entry
					w.cardDivider(colors)
					w.renderBrowserEntryRow(viewCtx, src, e, tk, colors)
				}
			})
		})
	}))
}

// Scan controls can disappear during a refresh or when the success notice expires.
// Only restore the listing if the user has not already moved elsewhere.
func (w *WelcomeWindow) browserScanButton(key string, action func()) ui.Element {
	scope := w.currentFocusScope()
	restore := func() {
		if !w.isBigScreenPeek() || w.tvScope() != scope || w.tvFocused(scope).scope == railScope {
			return
		}
		if saved, _ := w.focusMemory.Restore(scope); saved != key {
			return
		}
		target, _ := w.focusMemory.Restore(w.resultsScope(scope))
		if len(w.browserEntries.Peek()) == 0 {
			target = "header:breadcrumb:" + w.browserPath.Peek()
		}
		w.rememberFocus(scope, target)
		w.tvPending = scope
	}
	btn := w.tvButton(key, func() {
		restore()
		action()
	})
	if key != "header:rescan" {
		// Header controls rebuild on every revision. Only the banners are
		// mounted for precisely the duration of the corresponding status.
		ui.OnCleanup(restore)
	}
	return btn
}

func (w *WelcomeWindow) renderSourceErrorBannerSlot(sourceID string, colors func() studio.Colors) {
	ui.Show(func() bool {
		_ = w.dataRev.Get()
		src, ok := w.findSource(sourceID)
		return ok && src.Status == SourceError && strings.TrimSpace(src.LastError) != ""
	}, func() {
		titleSize, detailSize, controlSize, icon, height := float32(12.5), float32(12), float32(11.5), float32(12), float32(26)
		if w.isBigScreenPeek() {
			tk := studio.BigScreenLayoutTokens(viewportWidthPeek())
			titleSize, detailSize, controlSize, icon, height = tk.Type.Body, tk.Type.Meta, tk.Type.Control, 24, tk.Chrome.CircleBtnSize
		}
		ui.Column().
			Role(ui.RoleNone).
			Label("Browser Source Error Banner").
			Style(
				s.Width(s.Fill),
				s.Radius(12),
				s.BorderWidth(studio.CardBorderWidth),
				s.Padding(10, studio.CardPadX),
				ui.Animate(studio.OverlayTransition),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Danger.Alpha(0.08)),
						s.BorderColor(sc.Danger.Alpha(0.28)),
					)
				}),
			).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(10)).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(6),
						s.Height(6),
						s.Radius(3),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.Background(colors().Danger) }),
					)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
					ui.Text(i18n.T("welcome.sources.errorTitle")).Style(
						s.FontSize(titleSize),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
					)
					ui.Text(func() string {
						_ = w.dataRev.Get()
						src, ok := w.findSource(sourceID)
						if !ok {
							return ""
						}
						return strings.TrimSpace(src.LastError)
					}).Style(
						s.Width(s.Fill),
						s.FontSize(detailSize),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				// The filter section lies between the fixed header and file rows.
				w.browserScanButton("filter:retry-scan", func() { w.triggerRescanSource(sourceID) }).
					Label(i18n.T("welcome.action.retryScan")).
					Style(
						studio.SecondaryBtnStyle(colors),
						s.Height(height),
						s.MinHeight(height),
						s.Padding(0, 10),
						s.Gap(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					welcomeLineIcon("refresh", icon, 1.75, studio.MutedIconColor)
					ui.Text(i18n.T("welcome.action.retryScan")).Style(s.FontSize(controlSize), s.FontWeight(s.Medium), s.SingleLine(true))
				})
			})
		})
	})
}

func (w *WelcomeWindow) renderScanDoneBannerSlot(sourceID string, colors func() studio.Colors) {
	ui.Show(func() bool {
		_ = w.dataRev.Get()
		src, ok := w.findSource(sourceID)
		if !ok || src.Status != SourceOnline {
			return false
		}
		_, hasNotice := w.scanDoneFor(sourceID)
		return hasNotice
	}, func() {
		font, icon, size := float32(12.5), float32(12), float32(22)
		if w.isBigScreenPeek() {
			tk := studio.BigScreenLayoutTokens(viewportWidthPeek())
			font, icon, size = tk.Type.Body, 24, tk.Chrome.CircleBtnSize
		}
		ui.Row().
			Role(ui.RoleNone).
			Label("Browser Scan Done Banner").
			Style(
				s.Width(s.Fill),
				s.Radius(12),
				s.BorderWidth(studio.CardBorderWidth),
				s.Padding(10, studio.CardPadX),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(8),
				ui.Animate(studio.OverlayTransition),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Positive.Alpha(0.09)),
						s.BorderColor(sc.Positive.Alpha(0.28)),
					)
				}),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(6),
					s.Height(6),
					s.Radius(3),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr { return s.Background(colors().Positive) }),
				)
			ui.Text(func() string {
				_ = w.dataRev.Get()
				notice, ok := w.scanDoneFor(sourceID)
				if !ok {
					return ""
				}
				if notice.itemCount > 0 {
					return i18n.Tf("welcome.progress.scanDoneCount", map[string]any{"count": notice.itemCount})
				}
				return i18n.T("welcome.progress.scanDone")
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(font),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			w.browserScanButton("filter:dismiss-scan", func() { w.dismissScanDone(sourceID) }).
				Label(i18n.T("welcome.quickOpen.dismiss")).
				Tooltip(i18n.T("welcome.quickOpen.dismiss")).
				Style(
					s.Width(size),
					s.Height(size),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
				).Children(func() {
				welcomeLineIcon("x", icon, 1.75, studio.SubtleIconColor)
			})
		})
	})
}

func (w *WelcomeWindow) renderBrowserEntryRow(viewCtx context.Context, src SourceItem, e BrowserEntry, tk studio.LayoutTokens, colors func() studio.Colors) {
	icon := "video"
	typeLabel := i18n.T("welcome.browser.kindFile")
	if e.IsDir {
		icon = "folder"
		typeLabel = i18n.T("welcome.browser.kindFolder")
	} else {
		switch e.MediaKind {
		case MediaVideo, MediaMovie, MediaSeries:
			icon = "video"
			typeLabel = i18n.T("welcome.browser.kindVideo")
		case MediaAudio:
			icon = "music"
			typeLabel = i18n.T("welcome.browser.kindAudio")
		case MediaSubtitle:
			icon = "subtitles"
			typeLabel = i18n.T("welcome.browser.kindSubtitle")
		}
	}

	dateStr := "—"
	if !e.ModTime.IsZero() {
		dateStr = e.ModTime.Format("2006-01-02")
	}

	artKey := strings.TrimSpace(e.ArtworkURL)
	var artSig *ui.Signal[artworkSlot]
	if artKey != "" {
		artSig = w.loadCardArtwork(viewCtx, artKey)
	}

	rowMinH := float32(42)
	if artKey != "" || strings.TrimSpace(e.Subtitle) != "" {
		rowMinH = 52
	}

	title, meta, glyph, artwork, iconBox := float32(13), float32(11.5), float32(16), float32(36), float32(studio.CardIconBoxSize)
	badgeH, badgeSize := float32(18), float32(10)
	var rowStyle s.Attr
	if tk.BigScreen {
		title, meta, glyph = tk.Type.Body, tk.Type.Meta, tk.Chrome.CircleBtnIcon
		artwork, iconBox = 50, 42
		badgeH, badgeSize = 28, tk.Type.Badge
		rowStyle = s.Of(s.MinHeight(tk.Chrome.RowMinHeight), s.Padding(8, 14), s.Radius(tk.Card.Radius),
			s.Focused(s.Scale(1), s.Y(0)))
	}

	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(rowMinH),
		s.Align(s.Center),
		s.Gap(12),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			px := studio.CardPadX
			if tk.BigScreen {
				px = 8
			} else if isCompactLayout() {
				px = 12
			}
			return s.Of(
				s.Padding(6, px),
				s.Hover(s.Background(colors().HoverBg)),
			)
		}),
	).Children(func() {
		var rowBtn ui.Element
		rowBtn = w.tvButton("entry:"+e.Path, func() {
			if e.IsDir {
				w.openSourceDir(src.ID, e.Path)
				return
			}
			w.capturePlayerLaunchOrigin(rowBtn, 10)
			if e.PlayURL != "" {
				w.playURL(e.PlayURL)
			} else {
				w.playURL(e.Path)
			}
		}).
			Label(e.Name).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(studio.CardIconGap),
				rowStyle,
				s.Cursor(s.CursorPointer),
			).Children(func() {
			if artSig != nil {
				ui.Box().
					Role(ui.RoleNone).
					Label("Browser Row Artwork "+e.Name).
					Style(
						s.Width(artwork),
						s.Height(artwork),
						s.Radius(8),
						s.Overflow(s.Clip),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
					).Children(func() {
					ui.Dynamic(func() {
						if artSig.Get().Loading() {
							artworkSpinner(16)
							return
						}
						if bmp := artSig.Get().bmp; bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(s.Width(artwork), s.Height(artwork), s.Radius(8))
							return
						}
						welcomeLineIcon(icon, glyph, 1.65, studio.MutedIconColor)
					})
				})
			} else {
				ui.Box().
					Role(ui.RoleNone).
					Label("Browser Row Icon "+e.Name).
					Style(
						s.Width(iconBox),
						s.Height(iconBox),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					welcomeLineIcon(icon, glyph, 1.65, studio.MutedIconColor)
				})
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(e.Name).
					Role(ui.RoleNone).
					Label("Browser Row Name "+e.Name).
					Style(
						s.Width(s.Fill),
						s.MinWidth(0),
						s.FontSize(title),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				if sub := strings.TrimSpace(e.Subtitle); sub != "" {
					ui.Text(sub).
						Role(ui.RoleNone).
						Style(
							s.Width(s.Fill),
							s.MinWidth(0),
							s.FontSize(meta),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
				}
			})
			if tk.BigScreen {
				info := []string{typeLabel}
				if !e.IsDir {
					info = append(info, formatBytes(e.Size))
				}
				if !e.ModTime.IsZero() {
					info = append(info, dateStr)
				}
				ui.Text(strings.Join(info, "  ·  ")).Role(ui.RoleNone).Style(
					s.FontSize(meta), s.SingleLine(true), s.NoShrink(true), s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
			if e.IsOffline {
				ui.Badge(i18n.T("welcome.badge.offline")).Style(studio.BadgeStyle(colors, "positive"), s.Height(badgeH), s.FontSize(badgeSize))
			} else if e.IsDownloading {
				ui.Badge(i18n.T("welcome.badge.downloading")).Style(studio.BadgeStyle(colors, "brand"), s.Height(badgeH), s.FontSize(badgeSize))
			}
		})

		if tk.BigScreen {
			if !e.IsDir && src.Kind != SourceLocal && w.deps.Downloads != nil {
				w.renderTVBrowserDownload(src, e, glyph, colors)
			}
			return
		}
		ui.Show(func() bool { return !isCompactLayout() }, func() {
			ui.Text(typeLabel).Style(
				s.Width(76),
				s.NoShrink(true),
				s.FontSize(11.5),
				s.SingleLine(true),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
		})
		sizeStr := "—"
		if !e.IsDir {
			sizeStr = formatBytes(e.Size)
		}
		ui.Text(sizeStr).Style(
			s.NoShrink(true),
			s.FontSize(11.5),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr {
				wCol := float32(74)
				if isCompactLayout() {
					wCol = 64
				}
				return s.Of(s.Width(wCol), s.TextColor(colors().TextSecondary))
			}),
		)
		ui.Show(func() bool { return !isCompactLayout() }, func() {
			ui.Text(dateStr).Style(
				s.Width(96),
				s.NoShrink(true),
				s.FontSize(11.5),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
			)
		})

		ui.Box().Style(s.Width(32), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			if !e.IsDir && src.Kind != SourceLocal && w.deps.Downloads != nil {
				switch {
				case e.IsOffline:
					ui.ButtonBase().
						Label(i18n.T("welcome.downloads.stateCompleted")+" "+e.Name).
						Tooltip(i18n.T("welcome.downloads.stateCompleted")).
						OnClick(func() { w.SelectNav(NavDownloads) }).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
						).Children(func() {
						welcomeLineIcon("check", 14, 2.0, detailPositiveIconColor)
					})
				case e.IsDownloading:
					ui.ButtonBase().
						Label(i18n.T("welcome.badge.downloading")+" "+e.Name).
						Tooltip(i18n.T("welcome.badge.downloading")).
						OnClick(func() { w.SelectNav(NavDownloads) }).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
						).Children(func() {
						welcomeLineIcon("download", 14, 1.85, detailBrandIconColor)
					})
				default:
					ui.ButtonBase().
						Label(i18n.T("welcome.browser.download")+" "+e.Name).
						Tooltip(i18n.T("welcome.browser.download")).
						OnClick(func() {
							_ = w.deps.Downloads.Enqueue(src.ID, e.Path, e.Name)
							w.Refresh()
						}).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
						).Children(func() {
						welcomeLineIcon("download", 14, 1.75, studio.MutedIconColor)
					})
				}
			}
		})
	})
}

func (w *WelcomeWindow) renderTVBrowserDownload(src SourceItem, e BrowserEntry, glyph float32, colors func() studio.Colors) {
	key := "download:" + e.Path
	label, icon, tint := i18n.T("welcome.browser.download"), "download", studio.MutedIconColor
	if e.IsOffline {
		label, icon, tint = i18n.T("welcome.downloads.stateCompleted"), "check", detailPositiveIconColor
	} else if e.IsDownloading {
		label, tint = i18n.T("welcome.badge.downloading"), detailBrandIconColor
	}
	w.tvButton(key, func() {
		if e.IsOffline || e.IsDownloading {
			w.SelectNav(NavDownloads)
			w.restoreRememberedFocus()
			return
		}
		if err := w.deps.Downloads.Enqueue(src.ID, e.Path, e.Name); err != nil {
			return
		}
		// Reflect the queued task without issuing another remote directory read.
		entries := slices.Clone(w.browserEntries.Peek())
		for i := range entries {
			if entries[i].Path == e.Path {
				entries[i].IsDownloading = true
				break
			}
		}
		scope := w.currentFocusScope()
		w.rememberFocus(scope, key)
		w.tvPending = scope
		w.browserEntries.Set(entries)
		w.Refresh()
	}).Label(label + " " + e.Name).Tooltip(label).Style(tvTactileIconBtnStyle(colors)).Children(func() {
		welcomeLineIcon(icon, glyph, 1.85, tint)
	})
}

func (w *WelcomeWindow) renderSourceModal(colors func() studio.Colors) {
	f := w.sourceForm
	// Cancel any in-flight media server auth / Plex PIN polling whenever the dialog closes
	// (including via Escape key or backdrop click) or unmounts.
	ui.OnCleanup(func() {
		f.cancelMediaAuth()
	})
	ui.Watch(w.sourceModalOpen.Get, func(open, _ bool) {
		if !open {
			f.cancelMediaAuth()
		}
	})
	ui.Watch(f.driveChoosing.Get, func(choosing, wasChoosing bool) {
		if wasChoosing && !choosing && w.isBigScreenPeek() {
			w.poster.post(func() {
				if w.sourceModalOpen.Peek() && !f.driveChoosing.Peek() {
					w.focusElMu.Lock()
					choose := w.focusEls[sourceDialogScope+"|drive:choose"]
					w.focusElMu.Unlock()
					if choose.Valid() {
						choose.Focus(ui.FocusOptions{FocusVisible: true})
					}
				}
			})
		}
	})
	studio.ModalDialog(w.sourceModalOpen, colors, studio.DialogOptions{
		Label: "Add Source Sheet",
		TitleFn: func() string {
			if k := SourceKind(f.kind.Get()); k.IsStreaming() {
				return i18n.Tf("welcome.streaming.title", map[string]any{"platform": k.StreamingName()})
			}
			if f.editingID.Get() != "" {
				return i18n.T("welcome.sourceForm.editTitle")
			}
			if k := SourceKind(f.kind.Get()); k.IsWebDAVDrive() || k.IsNASShare() || k.IsMediaServer() {
				return i18n.Tf("welcome.sourceForm.connectBrand", map[string]any{"brand": sourceKindBadgeLabel(k)})
			}
			return i18n.T("welcome.sourceForm.addTitle")
		},
		ShowClose:  true,
		CloseLabel: i18n.T("welcome.sourceForm.close"),
		OnClose:    w.closeSourceModal,
		BindClose:  func(el ui.Element) { w.bindSourceAction("form:close", el, w.closeSourceModal, false, colors) },
		Width:      560,
		MaxHeight:  640,
		ScrollBody: true,
		BodyGap:    14,
		Body: func() {
			// Display Name
			w.formInputRow(i18n.T("welcome.sourceForm.nameLabel"), i18n.T("welcome.sourceForm.namePlaceholder"), f.name, false, colors)

			// Protocol-specific fields
			ui.Dynamic(func() {
				kind := SourceKind(f.kind.Get())
				if kind.IsNASMedia() || kind.IsNASShare() {
					w.renderNASFields(kind, colors)
					return
				}
				if d, ok := cloud.Lookup(kind); ok {
					w.renderDriveFields(d, colors)
					return
				}
				if kind.IsStreaming() {
					w.streamingIndexHint(colors)
					return
				}
				switch kind {
				case SourceLocal:
					ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(4)).Children(func() {
						ui.Text(i18n.T("welcome.sourceForm.localPath")).Style(
							s.Width(s.Fill),
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
							inp := ui.TextInput(f.localPath)
							inp.
								Label(i18n.T("welcome.sourceForm.localPath")).
								Placeholder("/Volumes/Media/Movies").
								Style(s.Grow(1), s.MinWidth(0), studio.InputStyle(colors))
							w.bindSourceInput(inp, i18n.T("welcome.sourceForm.localPath"), f.localPath, false, colors)
							if w.deps.Actions.ChooseFolder != nil {
								w.sourceActionButton(i18n.T("common.choose"), colors, func() {
									if p, ok := w.deps.Actions.ChooseFolder(); ok && p != "" {
										f.localPath.Set(p)
									}
								}).
									Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
									Children(func() {
										ui.Text(i18n.T("common.choose")).Style(s.FontSize(12))
									})
							}
						})
					})

				case SourceS3:
					w.formInputRow(i18n.T("welcome.sourceForm.s3Endpoint"), "https://<account>.r2.cloudflarestorage.com", f.endpoint, false, colors)
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.s3Bucket"), "my-media-bucket", f.bucket, false, colors)
						})
						ui.Column().Style(s.Width(130), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.s3Region"), "auto", f.region, false, colors)
						})
					})
					w.formInputRow(i18n.T("welcome.sourceForm.s3Prefix"), "movies/", f.prefix, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.s3AccessKey"), "Access Key ID", f.accessKeyID, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.s3SecretKey"), "Secret Access Key", f.secretAccessKey, true, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.s3PublicURL"), "https://cdn.example.com", f.publicBaseURL, false, colors)
					w.formSwitchRow(i18n.T("welcome.sourceForm.s3PathStyle"), f.forcePathStyle, colors)

				case SourceSMB:
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.host"), "192.168.1.10", f.host, false, colors)
						})
						ui.Column().Style(s.Width(100), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.port"), "445", f.port, false, colors)
						})
					})
					w.formInputRow(i18n.T("welcome.sourceForm.smbShare"), "Media", f.share, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.username"), "user", f.username, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
					w.formSwitchRow(i18n.T("welcome.sourceForm.smbGuest"), f.guest, colors)

				case SourceWebDAV:
					w.formInputRow(i18n.T("welcome.sourceForm.url"), "https://nas.local/dav", f.url, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.username"), "user", f.username, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)

				case SourceNFS:
					w.formInputRow(i18n.T("welcome.sourceForm.host"), "192.168.1.10", f.host, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.nfsExport"), "/export/media", f.exportPath, false, colors)

				case SourceSFTP:
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.host"), "files.example.com", f.host, false, colors)
						})
						ui.Column().Style(s.Width(100), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.port"), "22", f.port, false, colors)
						})
					})
					w.formInputRow(i18n.T("welcome.sourceForm.username"), "user", f.username, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.sftpKeyPath"), "~/.ssh/id_ed25519", f.privateKeyPath, false, colors)

				case SourceFTP:
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.host"), "ftp.example.com", f.host, false, colors)
						})
						ui.Column().Style(s.Width(100), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
							w.formInputRow(i18n.T("welcome.sourceForm.port"), "21", f.port, false, colors)
						})
					})
					w.formInputRow(i18n.T("welcome.sourceForm.username"), "anonymous", f.username, false, colors)
					w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
					w.formSwitchRow(i18n.T("welcome.sourceForm.ftpTLS"), f.useTLS, colors)

				case SourceJellyfin, SourceEmby, SourceFnOS:
					w.renderJellyfinSourceFields(colors)

				case SourcePlex:
					w.renderPlexSourceFields(colors)

				case SourcePlugin:
					_ = w.pluginRev.Get()
					pid := f.pluginID.Get()
					var schema *PluginSourceSchema
					for _, sch := range w.pluginSourceSchemas() {
						if sch.PluginID == pid && sch.ProviderKey == f.providerKey.Get() {
							cp := sch
							schema = &cp
							break
						}
					}
					if schema == nil {
						break
					}
					for _, fld := range schema.Fields {
						if !f.fieldVisible(*schema, fld, true) {
							continue
						}
						field := fld
						label := firstNonEmptyStr(field.Label, field.Key)
						ft := strings.ToLower(strings.TrimSpace(field.Type))
						switch ft {
						case "secret", "password":
							sig := f.getPluginFieldSig(pluginFormScope(schema.PluginID, schema.ProviderKey), field.Key, field.Default)
							w.formInputRow(label, field.Placeholder, sig, true, colors)
						case "toggle", "bool", "switch":
							sig := f.getPluginBoolSig(pluginFormScope(schema.PluginID, schema.ProviderKey), field.Key, strings.EqualFold(strings.TrimSpace(field.Default), "true"))
							w.formSwitchRow(label, sig, colors)
						case "select":
							var vals []string
							lbls := make(map[string]string)
							if len(field.Choices) > 0 {
								for _, ch := range field.Choices {
									vals = append(vals, ch.Value)
									lbls[ch.Value] = firstNonEmptyStr(ch.Label, ch.Value)
								}
							} else {
								for _, opt := range field.Options {
									vals = append(vals, opt)
									lbls[opt] = opt
								}
							}
							sig := f.getPluginFieldSig(pluginFormScope(schema.PluginID, schema.ProviderKey), field.Key, selectDefault(field))
							if v := sig.Peek(); field.LegacyLabels[v] != "" && !slices.Contains(vals, v) {
								vals = append(vals, v)
								lbls[v] = field.LegacyLabels[v]
							}
							ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(4)).Children(func() {
								ui.Text(label).Style(
									s.Width(s.Fill),
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
								var opts []studio.SelectOpt
								var open *ui.Signal[bool]
								if w.isBigScreenPeek() {
									open = ui.NewSignal(false)
									opts = append(opts, studio.WithSelectOpen(open), studio.WithSelectTV(studio.TVControls{Popup: w.bindTVMenu}))
								}
								picker := studio.SelectNamed(sig, vals, func(v string) string {
									if l, ok := lbls[v]; ok {
										return l
									}
									return v
								}, colors, opts...).Label(label).Style(s.Width(s.Fill))
								if open != nil {
									w.bindSourceAction("select:"+field.Key, picker.Element(), func() { open.Set(true) }, false, colors)
								}
							})
						case "path", "folder", "file":
							sig := f.getPluginFieldSig(pluginFormScope(schema.PluginID, schema.ProviderKey), field.Key, field.Default)
							ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(4)).Children(func() {
								ui.Text(label).Style(
									s.Width(s.Fill),
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
								)
								ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
									inp := ui.TextInput(sig)
									inp.
										Label(label).
										Placeholder(field.Placeholder).
										Style(s.Grow(1), s.MinWidth(0), studio.InputStyle(colors))
									w.bindSourceInput(inp, label, sig, false, colors)
									if w.deps.Actions.ChooseFolder != nil {
										w.sourceActionButton(i18n.T("common.choose")+" "+label, colors, func() {
											if p, ok := w.deps.Actions.ChooseFolder(); ok && p != "" {
												sig.Set(p)
											}
										}).
											Style(studio.SecondaryBtnStyle(colors), s.Align(s.Center), s.Justify(s.Center)).
											Children(func() {
												ui.Text(i18n.T("common.choose")).Style(s.FontSize(12))
											})
									}
								})
							})
						default: // "text", "input", "number", ""
							sig := f.getPluginFieldSig(pluginFormScope(schema.PluginID, schema.ProviderKey), field.Key, field.Default)
							w.formInputRow(label, field.Placeholder, sig, false, colors)
						}
					}
				}
			})

			ui.Show(func() bool {
				if f.editingID.Get() == "" {
					return false
				}
				kind := SourceKind(f.kind.Get())
				return kind != SourceLocal && kind != SourceNFS && !kind.IsStreaming()
			}, func() {
				ui.Text(i18n.T("welcome.sourceForm.keepCredentialsHint")).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
				)
			})

			studio.DialogErrorBanner(f.errMsg.Get, colors, "")
		},
		FooterLeading: func() {
			ui.Show(func() bool { return f.editingID.Get() != "" }, func() {
				removeLabel := i18n.T("welcome.sources.removeBtn")
				w.sourceActionButton("Modal Remove Source", colors, func() {
					editID := f.editingID.Peek()
					if editID == "" {
						return
					}
					src, ok := w.findSource(editID)
					if !ok {
						src = SourceItem{
							ID:   editID,
							Name: strings.TrimSpace(f.name.Peek()),
							Kind: SourceKind(f.kind.Peek()),
						}
					}
					w.closeSourceModal()
					w.openDeleteSourceDialog(src)
				}).
					Style(studio.DangerBtnStyle(colors), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).
					Children(func() {
						welcomeLineIcon("trash", 14, 1.8, func(dark bool) s.Color { return colors().Danger })
						ui.Text(removeLabel).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))
					})
			})
		},
		Footer: func() {
			cancel := studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, colors, w.closeSourceModal)
			w.bindSourceAction("form:cancel", cancel, w.closeSourceModal, false, colors)
			save := studio.Button(i18n.T("welcome.sourceForm.save"), studio.ButtonPrimary, colors, w.submitSourceForm).
				Disabled(func() bool { return f.jfSigningIn.Get() || f.driveChoosing.Get() })
			w.bindSourceAction("form:save", save, func() {
				if !f.jfSigningIn.Peek() && !f.driveChoosing.Peek() {
					w.submitSourceForm()
				}
			}, false, colors)
		},
	})
}

func (w *WelcomeWindow) renderJellyfinSourceFields(colors func() studio.Colors) {
	f := w.sourceForm
	addressPlaceholder := "https://media.example.com"
	if SourceKind(f.kind.Peek()) == SourceFnOS {
		addressPlaceholder = "http://192.168.1.10:8005"
	}
	if w.deps.MediaAuth != nil {
		initialMode := 0
		if f.jfAuthMode.Peek() == jfAuthModeAPIKey {
			initialMode = 1
		}
		modeIdx := ui.NewSignal(initialMode)
		ui.Watch(f.jfAuthMode.Get, func(cur, _ string) {
			want := 0
			if cur == jfAuthModeAPIKey {
				want = 1
			}
			if modeIdx.Peek() != want {
				modeIdx.Set(want)
			}
		})
		seg := studio.Segmented(modeIdx, []string{
			i18n.T("welcome.sourceForm.jfModeAccount"),
			i18n.T("welcome.sourceForm.jfModeAPIKey"),
		}, colors).
			Label("Jellyfin Auth Mode").
			Style(s.Width(s.Fill)).
			OnChange(func() {
				if modeIdx.Peek() == 1 {
					f.jfAuthMode.Set(jfAuthModeAPIKey)
				} else {
					f.jfAuthMode.Set(jfAuthModeAccount)
				}
				f.jfAuthErr.Set("")
				f.errMsg.Set("")
			})
		seg.Choice(0).Style(s.Grow(1), s.MinWidth(0))
		seg.Choice(1).Style(s.Grow(1), s.MinWidth(0))
		for i, mode := range []string{jfAuthModeAccount, jfAuthModeAPIKey} {
			w.bindSourceAction("auth:"+mode, seg.Choice(i), func() { f.jfAuthMode.Set(mode); f.jfAuthErr.Set(""); f.errMsg.Set("") }, false, colors)
		}
	}

	ui.Dynamic(func() {
		if w.deps.MediaAuth != nil && f.jfAuthMode.Get() == jfAuthModeAccount {
			w.formInputRow(i18n.T("welcome.sourceForm.serverURL"), addressPlaceholder, f.url, false, colors)
			w.formInputRow(i18n.T("welcome.sourceForm.username"), "username", f.username, false, colors)
			w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(10), s.Padding(2, 0, 0, 0)).Children(func() {
				w.sourceActionButton(i18n.T("welcome.sourceForm.jfSignIn"), colors, func() { w.startJellyfinSignIn(nil) }).
					Disabled(func() bool { return f.jfSigningIn.Get() }).
					Style(
						studio.SecondaryBtnStyle(colors),
						s.Height(30),
						s.MinHeight(30),
						s.Padding(0, 12),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					ui.Text(func() string {
						if f.jfSigningIn.Get() {
							return i18n.T("welcome.sourceForm.jfSigningIn")
						}
						return i18n.T("welcome.sourceForm.jfSignIn")
					}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.SingleLine(true))
				})

				ui.Show(func() bool { return f.jfSignedIn.Get() }, func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(6),
								s.Height(6),
								s.Radius(3),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.Background(colors().Positive) }),
							)
						ui.Text(i18n.T("welcome.sourceForm.jfSignedInReady")).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().Positive) }),
						)
					})
				})
			})

			ui.Show(func() bool { return f.jfAuthErr.Get() != "" }, func() {
				ui.Text(f.jfAuthErr.Get).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
				)
			})
			return
		}

		w.formInputRow(i18n.T("welcome.sourceForm.serverURL"), addressPlaceholder, f.url, false, colors)
		w.formInputRow(i18n.T("welcome.sourceForm.userID"), "", f.userID, false, colors)
		w.formInputRow(i18n.T("welcome.sourceForm.apiKey"), "API Key", f.apiKey, true, colors)
	})
}

func (w *WelcomeWindow) renderPlexSourceFields(colors func() studio.Colors) {
	f := w.sourceForm
	if w.deps.MediaAuth != nil {
		ui.Column().
			Role(ui.RoleNone).
			Label("Plex Auth Card").
			Style(
				s.Width(s.Fill),
				s.Padding(12, 14),
				s.Radius(10),
				s.BorderWidth(1),
				s.Align(s.Stretch),
				s.Gap(10),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.TileSurface), s.BorderColor(sc.CardBorder))
				}),
			).Children(func() {
			ui.Dynamic(func() {
				switch f.plexState.Get() {
				case plexAuthWaiting:
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
							ui.Text(i18n.T("welcome.sourceForm.plexAuthTitle")).Style(
								s.FontSize(12.5),
								s.FontWeight(s.Semibold),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
							ui.Text(i18n.T("welcome.sourceForm.plexWaiting")).Style(
								s.FontSize(11.5),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						})

						ui.Box().
							Role(ui.RoleNone).
							Label("Plex PIN Code").
							Style(
								s.Padding(5, 12),
								s.Radius(999),
								s.BorderWidth(1),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									sc := colors()
									return s.Of(
										s.Background(sc.Brand.Alpha(0.14)),
										s.BorderColor(sc.Brand.Alpha(0.32)),
									)
								}),
							).Children(func() {
							ui.Text(f.plexPINCode.Get).Style(
								s.FontSize(15),
								s.FontWeight(s.Bold),
								s.LetterSpacing(2.2),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }),
							)
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
						w.sourceActionButton(i18n.T("welcome.sourceForm.plexOpenAuthPage"), colors, func() {
							if rawURL := f.plexAuthURL.Peek(); rawURL != "" && w.deps.Actions.OpenExternalURL != nil {
								w.deps.Actions.OpenExternalURL(rawURL)
							}
						}).
							Style(
								studio.PrimaryBtnStyle(colors),
								s.Height(28),
								s.MinHeight(28),
								s.Padding(0, 12),
								s.Gap(6),
								s.Align(s.Center),
								s.Justify(s.Center),
							).Children(func() {
							ui.Text(i18n.T("welcome.sourceForm.plexOpenAuthPage")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
						})

						w.sourceActionButton("Cancel Plex Auth", colors, func() { w.cancelPlexAuth() }).
							Style(
								studio.SecondaryBtnStyle(colors),
								s.Height(28),
								s.MinHeight(28),
								s.Padding(0, 10),
								s.Align(s.Center),
								s.Justify(s.Center),
							).Children(func() {
							ui.Text(i18n.T("common.cancel")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
						})
					})

				case plexAuthAuthorized:
					servers := f.plexServers.Get()
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
							ui.Box().
								Role(ui.RoleNone).
								Style(
									s.Width(6),
									s.Height(6),
									s.Radius(3),
									s.NoShrink(true),
									s.Dynamic(func() s.Attr { return s.Background(colors().Positive) }),
								)
							msg := i18n.T("welcome.sourceForm.plexAuthorized")
							if len(servers) == 0 {
								msg = i18n.T("welcome.sourceForm.plexAuthorizedNoServers")
							}
							ui.Text(msg).Style(
								s.Grow(1),
								s.MinWidth(0),
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().Positive) }),
							)
						})

						w.sourceActionButton(i18n.T("welcome.sourceForm.plexSignInAgain"), colors, func() { w.startPlexAuth() }).
							Style(
								studio.SecondaryBtnStyle(colors),
								s.Height(24),
								s.MinHeight(24),
								s.Padding(0, 8),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
							).Children(func() {
							ui.Text(i18n.T("welcome.sourceForm.plexSignInAgain")).Style(s.FontSize(11), s.FontWeight(s.Medium), s.SingleLine(true))
						})
					})

					if len(servers) > 0 {
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(6)).Children(func() {
							for _, server := range servers {
								srv := server
								w.sourceActionButton("Plex Server "+srv.Name, colors, func() { w.selectPlexServer(srv) }).
									Style(
										s.Width(s.Fill),
										s.Padding(8, 10),
										s.Radius(8),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Justify(s.Start),
										s.Gap(10),
										s.Cursor(s.CursorPointer),
										ui.Animate(studio.RowTransition),
										s.Dynamic(func() s.Attr {
											sc := colors()
											if srv.URL != "" && f.plexSelectedURL.Get() == srv.URL {
												return s.Of(
													s.Background(sc.Brand.Alpha(0.10)),
													s.BorderColor(sc.Brand.Alpha(0.45)),
												)
											}
											return s.Of(
												s.Background(sc.CardBg),
												s.BorderColor(sc.CardBorder),
												s.Hover(s.Background(sc.HoverBg)),
											)
										}),
									).Children(func() {
									welcomeLineIcon("server", 15, 1.7, studio.MutedIconColor)
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
										ui.Text(srv.Name).Style(
											s.Width(s.Fill),
											s.FontSize(12.5),
											s.FontWeight(s.Semibold),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextAlign(s.Start),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
										)
										if srv.URL != "" {
											ui.Text(srv.URL).Style(
												s.Width(s.Fill),
												s.FontSize(11),
												s.FontFeatures("tnum"),
												s.SingleLine(true),
												s.Ellipsis("…"),
												s.TextAlign(s.Start),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
											)
										}
									})
									badgeText := i18n.T("welcome.sourceForm.plexSharedBadge")
									badgeTone := ""
									if srv.Owned {
										badgeText = i18n.T("welcome.sourceForm.plexOwnedBadge")
										badgeTone = "brand"
									}
									ui.Badge(badgeText).Style(studio.BadgeStyle(colors, badgeTone), s.Height(18), s.FontSize(10), s.NoShrink(true))
									ui.Show(func() bool { return srv.URL != "" && f.plexSelectedURL.Get() == srv.URL }, func() {
										ui.Badge(i18n.T("welcome.sourceForm.plexSelectedBadge")).Style(studio.BadgeStyle(colors, "positive"), s.Height(18), s.FontSize(10), s.NoShrink(true))
									})
								})
							}
						})
					}

				default:
					starting := f.plexState.Get() == plexAuthStarting
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
							ui.Text(i18n.T("welcome.sourceForm.plexAuthTitle")).Style(
								s.FontSize(12.5),
								s.FontWeight(s.Semibold),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
							ui.Text(i18n.T("welcome.sourceForm.plexAuthDesc")).Style(
								s.Width(s.Fill),
								s.FontSize(11.5),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						})

						btnLabel := i18n.T("welcome.sourceForm.plexSignInBtn")
						if starting {
							btnLabel = i18n.T("welcome.sourceForm.plexStarting")
						}
						w.sourceActionButton("Sign in with Plex", colors, func() { w.startPlexAuth() }).
							Disabled(starting).
							Style(
								studio.SecondaryBtnStyle(colors),
								s.Height(30),
								s.MinHeight(30),
								s.Padding(0, 12),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
							).Children(func() {
							ui.Text(btnLabel).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.SingleLine(true))
						})
					})
				}
			})

			ui.Show(func() bool { return f.plexErr.Get() != "" }, func() {
				ui.Text(f.plexErr.Get).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
				)
			})
		})
	}

	w.formInputRow(i18n.T("welcome.sourceForm.serverURL"), "https://plex.example.com:32400", f.url, false, colors)
	w.formInputRow(i18n.T("welcome.sourceForm.plexToken"), "X-Plex-Token", f.token, true, colors)
}

func (w *WelcomeWindow) formInputRow(label, placeholder string, sig *ui.Signal[string], secret bool, colors func() studio.Colors) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(4)).Children(func() {
		var inp *ui.TextInputElement
		ui.Text(label).OnClick(func() { inp.Focus() }).Style(
			s.Width(s.Fill),
			w.sourceTextSize(12, true),
			s.FontWeight(s.Medium),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
		)
		inp = ui.TextInput(sig).Placeholder(placeholder)
		if secret {
			inp.Password(true)
		}
		inp.Label(label).Style(s.Width(s.Fill), studio.InputStyle(colors))
		w.bindSourceInput(inp, label, sig, secret, colors)
	})
}

func (w *WelcomeWindow) formSwitchRow(label string, sig *ui.Signal[bool], colors func() studio.Colors) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(12), s.Padding(4, 0)).Children(func() {
		ui.Text(label).OnClick(func() { sig.Set(!sig.Peek()) }).Style(
			s.Grow(1),
			s.MinWidth(0),
			w.sourceTextSize(12.5, true),
			s.FontWeight(s.Medium),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
		)
		toggle := studio.Switch(sig, "", colors).Label(label)
		w.bindSourceAction("toggle:"+label, toggle, func() { sig.Set(!sig.Peek()) }, false, colors)
	})
}
