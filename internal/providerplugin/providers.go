// Package providerplugin owns the host-backed scraper and subtitle plugins.
// Site adapters keep their native types, including optional metadata lookups
// and verified fingerprint matches. Manifests never contain credentials.
package providerplugin

import (
	"embed"
	"slices"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

//go:embed icons/*.png
var providerIcons embed.FS

type Host struct {
	Config        *config.Store
	Scrapers      *library.ScraperRegistry
	Subtitles     *subtitle.Registry
	Language      func() string
	Secret        func(string) (string, error)
	Changed       func()
	ResetSubtitle func(string)
	Warn          func(string, error)
	refresh       map[string]func() bool
}

// Plugins is called once, before discovery. Each installation has its own
// subscriptions. Refreshing a credential can never install a removed plugin.
func (h *Host) Plugins() []plugin.NativeProvider {
	h.refresh = make(map[string]func() bool)
	var out []plugin.NativeProvider
	for _, s := range h.scrapers() {
		out = append(out, h.scraperPlugin(s))
	}
	for _, s := range subtitles() {
		out = append(out, h.subtitlePlugin(s))
	}
	return out
}

// Refresh loads a saved scraper credential only after the library opens,
// or when the user changes it. It also handles sync and locale changes.
func (h *Host) Refresh(id string) bool {
	if h != nil && h.refresh[id] != nil {
		return h.refresh[id]()
	}
	return false
}

func manifest(cat plugin.PluginCategory, id, desc string) plugin.Manifest {
	slug := strings.TrimPrefix(id, ":")
	return plugin.Manifest{
		Identifier: "io.beeplayer." + string(cat) + "." + slug,
		Category:   string(cat), Name: "$t:settings.plugin.provider." + slug + ".name", Description: "$t:" + desc,
		Icon:    "icons/" + slug + ".png",
		Version: "1.0.0", Author: plugin.Author{Name: "BeePlayer"},
	}
}

type scraper struct {
	id, description string
	enabled, mirror config.Key
	secret          string
	open            func(key string) (library.ScraperProvider, error)
}

func (h *Host) scrapers() []scraper {
	cfg := h.Config
	return []scraper{
		{id: library.DoubanID, description: "settings.library.scraperDoubanDesc", enabled: config.KeyScraperDoubanEnabled, mirror: config.KeyDoubanMirrorURL,
			open: func(string) (library.ScraperProvider, error) {
				return library.NewDouban(library.DoubanOptions{BaseURL: cfg.String(config.KeyDoubanMirrorURL)})
			}},
		{id: library.BangumiID, description: "settings.library.scraperBangumiDesc", enabled: config.KeyScraperBangumiEnabled, mirror: config.KeyBangumiMirrorURL,
			open: func(string) (library.ScraperProvider, error) {
				return library.NewBangumi(library.BangumiOptions{BaseURL: cfg.String(config.KeyBangumiMirrorURL)})
			}},
		{id: library.TVmazeID, description: "settings.library.scraperTVmazeDesc", enabled: config.KeyScraperTVmazeEnabled,
			open: func(string) (library.ScraperProvider, error) { return library.NewTVmaze(library.TVmazeOptions{}) }},
		{id: library.ITunesID, description: "settings.library.scraperITunesDesc", enabled: config.KeyScraperITunesEnabled,
			open: func(string) (library.ScraperProvider, error) { return library.NewITunes(library.ITunesOptions{}) }},
		{id: library.YouTubeID, description: "settings.plugin.provider.youtube",
			open: func(string) (library.ScraperProvider, error) {
				return library.NewYouTubeScraper(library.WebVideoScraperOptions{})
			}},
		{id: library.BilibiliID, description: "settings.plugin.provider.bilibili",
			open: func(string) (library.ScraperProvider, error) {
				return library.NewBilibiliScraper(library.WebVideoScraperOptions{})
			}},
		{id: library.TMDBID, description: "settings.network.tmdbApiKeyDesc", secret: config.TMDBAPIKeySecret,
			open: func(key string) (library.ScraperProvider, error) {
				return library.NewTMDB(library.TMDBOptions{APIKey: key, BaseURL: cfg.String(config.KeyTmdbMirrorURL), ImageBaseURL: cfg.String(config.KeyTmdbImageMirrorURL), Language: h.Language()})
			}},
		{id: library.OMDbID, description: "settings.library.omdbApiKeyDesc", secret: config.OMDBAPIKeySecret,
			open: func(key string) (library.ScraperProvider, error) {
				return library.NewOMDb(library.OMDbOptions{APIKey: key, BaseURL: cfg.String(config.KeyOmdbMirrorURL)})
			}},
	}
}

func (h *Host) scraperPlugin(s scraper) plugin.NativeProvider {
	var mu sync.Mutex
	var ready func(bool)
	unlocked := s.secret == ""
	remove := func() {
		_ = h.Scrapers.UnregisterProvider(s.id)
		ready(false)
	}
	update := func() bool {
		if ready == nil || !unlocked {
			return false
		}
		if s.enabled != "" && !h.Config.Bool(s.enabled) {
			remove()
			return false
		}
		var key string
		if s.secret != "" {
			var value string
			var err error
			if h.Secret != nil {
				value, err = h.Secret(s.secret)
			}
			if err != nil {
				if h.Warn != nil {
					h.Warn("read "+s.id+" credential", err)
				}
				return false
			}
			if value == "" {
				remove()
				return false
			}
			key = value
		}
		p, err := s.open(key)
		if err == nil {
			err = h.Scrapers.ReplaceProvider(p)
		}
		if err != nil {
			if h.Warn != nil {
				h.Warn("configure "+s.id, err)
			}
			return false
		}
		ready(true)
		return true
	}
	refresh := func() bool {
		mu.Lock()
		defer mu.Unlock()
		unlocked = true
		return update()
	}
	h.refresh[s.id] = refresh
	return plugin.NativeProvider{
		Manifest: manifest(plugin.CategoryScraper, s.id, s.description), IconFS: providerIcons, ProviderID: s.id, RequiresKey: s.secret != "",
		Start: func(active func(bool)) (func(), error) {
			var off []func()
			for _, key := range []config.Key{s.enabled, s.mirror} {
				if key != "" {
					off = append(off, h.Config.Subscribe(key, func(config.Key, any) {
						refresh()
						if h.Changed != nil {
							h.Changed()
						}
					}))
				}
			}
			mu.Lock()
			ready = active
			update()
			mu.Unlock()
			return func() {
				for _, cancel := range off {
					cancel()
				}
				mu.Lock()
				remove()
				ready = nil
				mu.Unlock()
			}, nil
		},
	}
}

type subtitleSource struct {
	id, name string
	open     func() subtitle.Provider
}

func subtitles() []subtitleSource {
	return []subtitleSource{
		{subtitle.ShooterID, "Shooter", func() subtitle.Provider { return subtitle.NewShooterProvider("", nil) }},
		{subtitle.SubF2MID, "SubF2M", func() subtitle.Provider { return subtitle.NewSubF2MProvider("", nil) }},
		{subtitle.SubVaultID, "SubVault", func() subtitle.Provider { return subtitle.NewSubVaultProvider("", nil) }},
		{subtitle.OpenSubID, "OpenSubtitles", func() subtitle.Provider { return subtitle.NewOpenSubProvider("", "", "BeePlayer", nil) }},
		{subtitle.AssrtID, "Assrt", func() subtitle.Provider { return subtitle.NewAssrtProvider("", "", nil) }},
		{subtitle.SubDLID, "SubDL", func() subtitle.Provider { return subtitle.NewSubDLProvider("", "", nil) }},
		{subtitle.SubSourceID, "SubSource", func() subtitle.Provider { return subtitle.NewSubSourceProvider("", nil) }},
	}
}

// SubtitleSecret returns a stable host-only keychain entry, never a plugin preference.
func SubtitleSecret(id string) string {
	switch id {
	case subtitle.OpenSubID:
		return "opensubtitles.apiKey"
	case subtitle.AssrtID:
		return "assrt.token"
	case subtitle.SubDLID:
		return "subdl.apiKey"
	case subtitle.SubSourceID:
		return "subsource.apiKey"
	default:
		return ""
	}
}

func (h *Host) subtitlePlugin(s subtitleSource) plugin.NativeProvider {
	v := manifest(plugin.CategorySubtitle, s.id, "settings.plugin.provider."+strings.TrimPrefix(s.id, ":"))
	v.SubProviders = []map[string]string{{"id": s.id, "name": s.name}}
	secret := SubtitleSecret(s.id)
	var mu sync.Mutex
	var ready func(bool)
	update := func() bool {
		if ready == nil {
			return false
		}
		enabled := slices.Contains(config.OnlineSubtitleProviderIDs(h.Config), s.id)
		if enabled && secret != "" {
			var value string
			if h.Secret != nil {
				value, _ = h.Secret(secret)
			}
			enabled = value != "" || s.id == subtitle.AssrtID && h.Config.String(config.KeyAssrtToken) != ""
		}
		ready(enabled)
		return enabled
	}
	refresh := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return update()
	}
	h.refresh[s.id] = refresh
	return plugin.NativeProvider{
		Manifest: v, IconFS: providerIcons, ProviderID: s.id, RequiresKey: secret != "",
		Start: func(active func(bool)) (func(), error) {
			release, err := h.Subtitles.RegisterBuiltinProvider(s.open())
			if err != nil {
				return nil, err
			}
			onConfig := func(config.Key, any) { refresh() }
			off := h.Config.Subscribe(config.KeyOnlineSubProviders, onConfig)
			legacy := h.Config.Subscribe(config.KeyOnlineSubProvider, onConfig)
			mu.Lock()
			ready = active
			update()
			mu.Unlock()
			return func() {
				off()
				legacy()
				mu.Lock()
				ready = nil
				mu.Unlock()
				release()
				if h.ResetSubtitle != nil {
					h.ResetSubtitle(s.id)
				}
			}, nil
		},
	}
}
