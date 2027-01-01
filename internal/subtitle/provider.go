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
	MediaPath       string   `json:"-"`
	Prepared        bool     `json:"-"`
	SourceIDs       []string `json:"-"`
	Query           string   `json:"query,omitempty"`
	Title           string   `json:"title,omitempty"`
	Aliases         []string `json:"aliases,omitempty"`
	Year            int      `json:"year,omitempty"`
	Season          int      `json:"season,omitempty"`
	Episode         int      `json:"episode,omitempty"`
	HasSeason       bool     `json:"hasSeason,omitempty"`
	HasEpisode      bool     `json:"hasEpisode,omitempty"`
	Languages       []string `json:"languages,omitempty"`
	AnyLanguage     bool     `json:"anyLanguage,omitempty"`
	PreferBilingual bool     `json:"preferBilingual,omitempty"`
	Format          string   `json:"format,omitempty"`
	Release         string   `json:"release,omitempty"`
	Source          string   `json:"source,omitempty"`
	Edition         string   `json:"edition,omitempty"`
	ReleaseGroup    string   `json:"releaseGroup,omitempty"`
	IMDbID          string   `json:"imdbId,omitempty"`
	TMDBID          string   `json:"tmdbId,omitempty"`
	FPS             float64  `json:"fps,omitempty"`
	Duration        float64  `json:"duration,omitempty"`
}

// Candidate describes one result. Some results contain more than one file.
type Candidate struct {
	ProviderID           string   `json:"providerId"`
	ProviderName         string   `json:"providerName,omitempty"`
	ID                   string   `json:"-"`
	Handle               string   `json:"id,omitempty"`
	Name                 string   `json:"name"`
	Title                string   `json:"title,omitempty"`
	Language             string   `json:"language,omitempty"`
	Languages            []string `json:"languages,omitempty"`
	Bilingual            bool     `json:"bilingual,omitempty"`
	HearingImpaired      bool     `json:"hearingImpaired,omitempty"`
	HearingImpairedKnown bool     `json:"hearingImpairedKnown,omitempty"`
	Description          string   `json:"description,omitempty"`
	UploadDate           string   `json:"uploadDate,omitempty"`
	Downloads            int      `json:"downloads,omitempty"`
	FPS                  float64  `json:"fps,omitempty"`
	Year                 int      `json:"year,omitempty"`
	Season               int      `json:"season,omitempty"`
	Episode              int      `json:"episode,omitempty"`
	HasSeason            bool     `json:"hasSeason,omitempty"`
	HasEpisode           bool     `json:"hasEpisode,omitempty"`
	SeasonPack           bool     `json:"seasonPack,omitempty"`
	IMDbID               string   `json:"imdbId,omitempty"`
	TMDBID               string   `json:"tmdbId,omitempty"`
	Release              string   `json:"release,omitempty"`
	Source               string   `json:"source,omitempty"`
	Edition              string   `json:"edition,omitempty"`
	ReleaseGroup         string   `json:"releaseGroup,omitempty"`
	Format               string   `json:"format,omitempty"`
	Confidence           string   `json:"confidence,omitempty"`
	Evidence             []string `json:"evidence,omitempty"`
	AutoEligible         bool     `json:"autoEligible,omitempty"`
	// HashMatch is trusted only from a provider whose native adapter
	// verifies that its response identified the queried file fingerprint.
	HashMatch    bool          `json:"-"`
	Registration uint64        `json:"-"`
	Delay        time.Duration `json:"-"`
	Files        []RemoteFile  `json:"-"`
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
	Fingerprint string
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
	revisions map[string]uint64
	next      uint64
	search    searchLimits
}

func NewRegistry(builtins ...Provider) *Registry {
	r := &Registry{providers: make(map[string]Provider), revisions: make(map[string]uint64)}
	for _, provider := range builtins {
		if provider != nil && provider.Origin() == BuiltinOrigin && provider.ID() != "" {
			r.add(provider)
		}
	}
	return r
}

// RegisterBuiltinProvider attaches one generation of a native subtitle
// plugin. The returned cleanup cannot withdraw a later registration.
func (r *Registry) RegisterBuiltinProvider(p Provider) (func(), error) {
	if p == nil || p.Origin() != BuiltinOrigin || !strings.HasPrefix(p.ID(), ":") {
		return nil, errors.New("a built-in subtitle provider is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := p.ID()
	if r.providers[id] != nil {
		return nil, fmt.Errorf("subtitle provider %q already registered", id)
	}
	r.add(p)
	version := r.revisions[id]
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.revisions[id] == version {
			delete(r.providers, id)
			delete(r.revisions, id)
		}
	}, nil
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
	r.add(provider)
	return nil
}

func (r *Registry) add(provider Provider) {
	if r.providers == nil {
		r.providers = make(map[string]Provider)
		r.revisions = make(map[string]uint64)
	}
	r.next++
	r.providers[provider.ID()] = provider
	r.revisions[provider.ID()] = r.next
}

func (r *Registry) UnregisterPluginProvider(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers[id] == nil || !strings.HasPrefix(id, "plugin:") {
		return false
	}
	delete(r.providers, id)
	delete(r.revisions, id)
	return true
}

func (r *Registry) UnregisterPlugin(pluginID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.providers {
		if strings.HasPrefix(id, "plugin:"+pluginID+":") {
			delete(r.providers, id)
			delete(r.revisions, id)
		}
	}
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

// Versioned returns the provider and the identity of its current registration.
func (r *Registry) Versioned(id string) (Provider, uint64) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.providers[id], r.revisions[id]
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
	if title := strings.TrimSpace(r.Title); title != "" {
		return title
	}
	if r.Prepared {
		return ""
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
