// Package subtitle searches, downloads, matches and decodes subtitles.
package subtitle

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	OpenSubID = ":opensubtitles"
	ShooterID = ":shooter"
	AssrtID   = ":assrt"
)

type Origin string

const (
	BuiltinOrigin Origin = "builtin"
	PluginOrigin  Origin = "plugin"
)

type SearchRequest struct {
	MediaPath string
	Query     string
	Languages []string
}

// Candidate describes one result. Some results contain more than one file.
type Candidate struct {
	ProviderID  string
	ID          string
	Name        string
	Language    string
	Description string
	UploadDate  string
	Downloads   int
	FPS         float64
	Year        int
	Delay       time.Duration
	Files       []RemoteFile
}

type RemoteFile struct {
	Name string
	URL  string
}

type DownloadedFile struct {
	Name  string
	Data  []byte
	Delay time.Duration
}

type Provider interface {
	ID() string
	Name() string
	Origin() Origin
	Search(context.Context, SearchRequest) ([]Candidate, error)
	Download(context.Context, Candidate) ([]DownloadedFile, error)
	Logout(context.Context) error
	LoggedIn() bool
}

// PluginProvider adapts callbacks supplied by a plugin's runtime bridge. The
// bridge owns dispatch to the plugin's JavaScript event loop.
type PluginProvider struct {
	PluginID    string
	ProviderID  string
	DisplayName string
	OnSearch    func(context.Context, SearchRequest) ([]Candidate, error)
	OnDownload  func(context.Context, Candidate) ([]DownloadedFile, error)
	OnLogout    func(context.Context) error
	IsLoggedIn  func() bool
}

func (p PluginProvider) ID() string     { return "plugin:" + p.PluginID + ":" + p.ProviderID }
func (p PluginProvider) Name() string   { return p.DisplayName }
func (p PluginProvider) Origin() Origin { return PluginOrigin }
func (p PluginProvider) Search(ctx context.Context, request SearchRequest) ([]Candidate, error) {
	if p.OnSearch == nil {
		return nil, errors.New("plugin subtitle search is unavailable")
	}
	results, err := p.OnSearch(ctx, request)
	if err != nil {
		return nil, err
	}
	for i := range results {
		results[i].ProviderID = p.ID()
	}
	return results, nil
}

func (p PluginProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	if p.OnDownload == nil {
		return nil, errors.New("plugin subtitle download is unavailable")
	}
	return p.OnDownload(ctx, c)
}

func (p PluginProvider) Logout(ctx context.Context) error {
	if p.OnLogout != nil {
		return p.OnLogout(ctx)
	}
	return nil
}

func (p PluginProvider) LoggedIn() bool { return p.IsLoggedIn != nil && p.IsLoggedIn() }

// Registry starts with the supplied built-ins. Registering or unloading a
// plugin does not hold the lock while a search or download is in progress.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

func NewRegistry(builtins ...Provider) *Registry {
	r := &Registry{providers: make(map[string]Provider)}
	for _, provider := range builtins {
		if provider != nil && provider.Origin() == BuiltinOrigin && provider.ID() != "" {
			r.providers[provider.ID()] = provider
		}
	}
	return r
}

func (r *Registry) RegisterPluginProvider(provider Provider) error {
	if provider == nil || provider.Origin() != PluginOrigin {
		return errors.New("a plugin subtitle provider is required")
	}
	id := provider.ID()
	parts := strings.Split(id, ":")
	if len(parts) != 3 || parts[0] != "plugin" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
		return fmt.Errorf("invalid plugin provider ID %q", id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers[id] != nil {
		return fmt.Errorf("subtitle provider %q already registered", id)
	}
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	r.providers[id] = provider
	return nil
}

func (r *Registry) UnregisterPluginProvider(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers[id] == nil || !strings.HasPrefix(id, "plugin:") {
		return false
	}
	delete(r.providers, id)
	return true
}

func (r *Registry) UnregisterPlugin(pluginID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.providers {
		if strings.HasPrefix(id, "plugin:"+pluginID+":") {
			delete(r.providers, id)
		}
	}
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

func (r *Registry) Providers() []Provider {
	r.mu.RLock()
	result := make([]Provider, 0, len(r.providers))
	for _, provider := range r.providers {
		result = append(result, provider)
	}
	r.mu.RUnlock()
	sort.Slice(result, func(i, j int) bool { return result[i].ID() < result[j].ID() })
	return result
}

func matchProvider(p Provider, c Candidate) error {
	if c.ProviderID != "" && c.ProviderID != p.ID() {
		return fmt.Errorf("candidate belongs to provider %q", c.ProviderID)
	}
	return nil
}

func (r SearchRequest) query() string {
	if request := strings.TrimSpace(r.Query); request != "" {
		return request
	}
	if local := localMediaPath(r.MediaPath); local != "" {
		return strings.TrimSuffix(filepath.Base(local), filepath.Ext(local))
	}
	if parsed, err := url.Parse(r.MediaPath); err == nil {
		name := path.Base(parsed.Path)
		if name != "." && name != "/" {
			return strings.TrimSuffix(name, path.Ext(name))
		}
	}
	return ""
}

func localMediaPath(location string) string {
	if !strings.Contains(location, "://") {
		return location
	}
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return ""
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return filepath.FromSlash("//" + u.Host + u.Path)
	}
	p := u.Path
	if filepath.Separator == '\\' && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}
