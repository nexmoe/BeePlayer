package providerplugin

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func TestHostProvidersLifecycleAndRefresh(t *testing.T) {
	cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	var secretMu sync.Mutex
	secrets := map[string]string{}
	var scrapers library.ScraperRegistry
	subs := subtitle.NewRegistry()
	var host Host
	host = Host{
		Config:    cfg,
		Scrapers:  &scrapers,
		Subtitles: subs,
		Language:  func() string { return "en-US" },
		Secret: func(key string) (string, error) {
			secretMu.Lock()
			defer secretMu.Unlock()
			return secrets[key], nil
		},
		ResetSubtitle: func(id string) {
			// Must never deadlock when called during uninstall teardown.
			host.Refresh(id)
		},
	}
	mgr, err := plugin.DiscoverManager(t.TempDir(), plugin.InstanceOptions{
		BuiltinProviders: host.Plugins(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	// 8 native scrapers + 7 native subtitle providers are all core built-in
	// plugins; keyless adapters start active while keyed adapters wait for credentials.
	if got := len(mgr.Plugins()); got != 15 {
		t.Fatalf("core built-in native providers = %d, want 15", got)
	}
	for _, b := range mgr.BuiltinPlugins() {
		if !b.Builtin || b.CanUninstall() {
			t.Fatalf("core built-in provider %s must not be uninstallable", b.Manifest.Identifier)
		}
		img := b.IconImage()
		if img == nil {
			t.Fatalf("built-in provider %s missing embedded icon", b.Manifest.Identifier)
		}
		if dx, dy := img.Bounds().Dx(), img.Bounds().Dy(); dx != 256 || dy != 256 {
			t.Fatalf("built-in provider %s icon size = %dx%d, want 256x256", b.Manifest.Identifier, dx, dy)
		}
		for _, loc := range []string{"en", "zh-Hans", "ja", "ko"} {
			gotName := b.Text(loc, b.Manifest.Name)
			if gotName == "" || gotName == b.Manifest.Name || gotName == "settings.plugin.provider."+b.Manifest.Identifier {
				t.Fatalf("provider %s missing localized name in %s: %q", b.Manifest.Identifier, loc, gotName)
			}
		}
	}
	for _, tc := range []struct{ pid, providerID string }{
		{"io.beeplayer.scraper.tmdb", library.TMDBID},
		{"io.beeplayer.scraper.omdb", library.OMDbID},
		{"io.beeplayer.subtitle.opensubtitles", subtitle.OpenSubID},
		{"io.beeplayer.subtitle.assrt", subtitle.AssrtID},
		{"io.beeplayer.subtitle.subdl", subtitle.SubDLID},
		{"io.beeplayer.subtitle.subsource", subtitle.SubSourceID},
	} {
		p := mgr.Plugin(tc.pid)
		if p == nil || !p.Builtin || p.CanUninstall() {
			t.Fatalf("keyed provider %s should be registered as core built-in", tc.pid)
		}
		if mgr.Active(tc.pid) {
			t.Fatalf("keyed provider %s should remain inactive without credentials", tc.pid)
		}
		if gotID, keyed := p.ProviderInfo(); gotID != tc.providerID || !keyed {
			t.Fatalf("%s ProviderInfo() = (%q, %v)", tc.pid, gotID, keyed)
		}
	}

	// Keyed subtitle plugins stay core built-in and track credentials via Refresh.
	const subdlPlugin = "io.beeplayer.subtitle.subdl"
	if err := cfg.Set(config.KeyOnlineSubProviders, []string{subtitle.SubDLID, subtitle.ShooterID}); err != nil {
		t.Fatal(err)
	}
	if mgr.Active(subdlPlugin) {
		t.Fatal("subdl active without API key")
	}
	secretMu.Lock()
	secrets[SubtitleSecret(subtitle.SubDLID)] = "subdl-key"
	secretMu.Unlock()
	if !host.Refresh(subtitle.SubDLID) || !mgr.Active(subdlPlugin) {
		t.Fatal("subdl did not become active after credential refresh")
	}
	secretMu.Lock()
	delete(secrets, SubtitleSecret(subtitle.SubDLID))
	secretMu.Unlock()
	if host.Refresh(subtitle.SubDLID) || mgr.Active(subdlPlugin) {
		t.Fatal("subdl stayed active after credential removal")
	}
	if err := mgr.Uninstall(subdlPlugin); err == nil {
		t.Fatal("core built-in subtitle provider accepted uninstall")
	}

	// Keyed scrapers stay core built-in and activate/deactivate with credentials.
	const tmdbPlugin = "io.beeplayer.scraper.tmdb"
	secretMu.Lock()
	secrets[config.TMDBAPIKeySecret] = "tmdb-key"
	secretMu.Unlock()
	if !host.Refresh(library.TMDBID) || !mgr.Active(tmdbPlugin) {
		t.Fatal("tmdb did not activate on refresh")
	}
	if err := mgr.Uninstall(tmdbPlugin); err == nil {
		t.Fatal("core built-in scraper accepted uninstall")
	}
	secretMu.Lock()
	delete(secrets, config.TMDBAPIKeySecret)
	secretMu.Unlock()
	if host.Refresh(library.TMDBID) || mgr.Active(tmdbPlugin) {
		t.Fatal("tmdb stayed active after credential removal")
	}
	if _, ok := scrapers.Get(library.TMDBID); ok {
		t.Fatal("tmdb still registered without credentials")
	}
}
