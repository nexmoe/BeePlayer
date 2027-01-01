package app

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestPlaybackStorePlugins(t *testing.T) {
	t.Run("user installs playback plugins and keeps independent choices after restart", func(t *testing.T) {
		// Given a clean profile, both playback tools appear once in the official store.
		profile := t.TempDir()
		a := newV2App(t, profile)
		store := sourceplugin.Store()
		entries, err := store.Fetch(t.Context())
		checkPluginE2E(t, err)
		for _, id := range []string{extman.YTDLP, extman.HDRScopes} {
			count := 0
			for _, entry := range entries {
				if entry.ID == id && entry.IsOfficial() {
					count++
				}
			}
			if count != 1 || a.Plugins.Plugin(id) != nil || slices.ContainsFunc(a.Plugins.BuiltinPlugins(), func(p *plugin.ManagedPlugin) bool { return p.Manifest.Identifier == id }) {
				t.Fatalf("%s should be available exclusively in the store, got %d official entries", id, count)
			}
			// When installing and reloading each plugin using the ordinary package lifecycle.
			p, err := store.InstallBundled(t.Context(), id, a.Plugins)
			checkPluginE2E(t, err)
			if p.Builtin || !p.Enabled || p.State != plugin.StateActive || p.Manifest.Identifier != id || p.Text("en", p.Manifest.Name) == p.Text("zh-Hans", p.Manifest.Name) {
				t.Fatalf("expected an active, localized package for %s, got %+v", id, p)
			}
			checkPluginE2E(t, a.Plugins.Reload(id))
		}
		checkPluginE2E(t, a.Plugins.Disable(extman.YTDLP))
		checkPluginE2E(t, a.Shutdown())
		// Then the disabled resolver and active scopes survive a restart and can be removed independently.
		b := newV2App(t, profile)
		if p := b.Plugins.Plugin(extman.YTDLP); p == nil || p.Enabled || b.Plugins.State(extman.HDRScopes) != plugin.StateActive {
			t.Fatal("playback plugin preferences did not survive restart")
		}
		checkPluginE2E(t, b.Plugins.Enable(extman.YTDLP))
		checkPluginE2E(t, b.Plugins.Uninstall(extman.HDRScopes))
		if b.Plugins.Plugin(extman.HDRScopes) != nil || b.Plugins.State(extman.YTDLP) != plugin.StateActive {
			t.Fatal("removing scopes affected the resolver")
		}
	})
}

func TestLegacyPlaybackPlugins(t *testing.T) {
	t.Run("user keeps the old resolver and disabled scopes without reinstalling removed plugins", func(t *testing.T) {
		// Given an old profile with two verified packages and disabled scopes.
		profile := t.TempDir()
		legacy, err := extman.NewManager(extman.Options{Directory: filepath.Join(profile, "extensions")})
		checkPluginE2E(t, err)
		var executable string
		for _, id := range []string{extman.YTDLP, extman.HDRScopes} {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			name := "hdr-scopes.glsl"
			if id == extman.YTDLP {
				name = "yt-dlp"
				if runtime.GOOS == "windows" {
					name += ".exe"
				}
			}
			header := &zip.FileHeader{Name: name}
			header.SetMode(0700)
			f, err := z.CreateHeader(header)
			checkPluginE2E(t, err)
			_, err = f.Write([]byte("legacy asset"))
			checkPluginE2E(t, err)
			checkPluginE2E(t, z.Close())
			archive := filepath.Join(t.TempDir(), "package.zip")
			checkPluginE2E(t, os.WriteFile(archive, buf.Bytes(), 0600))
			pkg, err := legacy.InstallFromFile(t.Context(), extman.Descriptor{ID: id, Version: "1.2.3", Platform: "any", MinApp: "0.2.0", ABI: 1,
				Size: int64(buf.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))}, archive)
			checkPluginE2E(t, err)
			if id == extman.YTDLP {
				executable = filepath.Join(pkg.Directory, name)
			}
		}
		checkPluginE2E(t, os.MkdirAll(filepath.Join(profile, "plugins"), 0700))
		checkPluginE2E(t, os.WriteFile(filepath.Join(profile, "plugins", ".builtins.json"),
			[]byte(`{"beeplayer.ext.hdr-scopes":{"installed":true,"enabled":false}}`), 0600))
		// When opening BeePlayer after upgrading, the old tools use the store lifecycle.
		a := newV2App(t, profile)
		if scopes := a.Plugins.Plugin(extman.HDRScopes); scopes == nil || scopes.Enabled || scopes.Builtin {
			t.Fatalf("disabled scopes were not preserved: %+v", scopes)
		}
		if a.Plugins.State(extman.YTDLP) != plugin.StateActive || a.resolver.Status(t.Context(), false).Path != executable {
			t.Fatalf("the installed resolver was lost: %q", a.resolver.Status(t.Context(), false).Path)
		}
		// Then disabling drops the managed binary immediately, and removal persists after restart.
		checkPluginE2E(t, a.Plugins.Disable(extman.YTDLP))
		a.pluginsChanged()
		if a.resolver.Status(t.Context(), false).Path != "" {
			t.Fatal("disabled resolver is still in use")
		}
		checkPluginE2E(t, a.Plugins.Uninstall(extman.YTDLP))
		checkPluginE2E(t, a.Plugins.Enable(extman.HDRScopes))
		checkPluginE2E(t, a.Shutdown())
		b := newV2App(t, profile)
		if b.Plugins.Plugin(extman.YTDLP) != nil || b.Plugins.State(extman.HDRScopes) != plugin.StateActive {
			t.Fatal("legacy installation overrode subsequent changes")
		}
	})
}

func TestLivePlaybackStorePlugins(t *testing.T) {
	t.Run("user changes playback plugins without restarting the player", func(t *testing.T) {
		// Given a running player with both preferences on and neither plugin installed.
		a := newV2App(t, t.TempDir())
		configureV2Player(t, a)
		checkPluginE2E(t, a.Config.Set(config.KeyHdrScopesEnabled, true))
		core := a.Players.NewPlayerCore()
		checkPluginE2E(t, core.Start())
		_, ytdlErr := core.MPV.GetString("option-info/ytdl/type")
		if ytdlErr != nil {
			t.Logf("this libmpv build has no ytdl hook: %v", ytdlErr)
		}
		expectTools := func(resolver string, scopes int) {
			t.Helper()
			if ytdlErr == nil {
				got, err := core.MPV.GetString("options/ytdl")
				checkPluginE2E(t, err)
				if got != resolver {
					t.Fatalf("yt-dlp option = %q, want %q", got, resolver)
				}
			}
			stack, err := core.MPV.ShaderStack()
			checkPluginE2E(t, err)
			if len(stack) != scopes {
				t.Fatalf("expected %d scopes shaders, got %v", scopes, stack)
			}
		}
		expectTools("no", 0)
		// When installing the store packages, both capabilities become available immediately.
		for _, id := range []string{extman.YTDLP, extman.HDRScopes} {
			_, err := sourceplugin.Store().InstallBundled(t.Context(), id, a.Plugins)
			checkPluginE2E(t, err)
		}
		a.pluginsChanged()
		expectTools("yes", 1)
		exe, err := os.Executable()
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.setPluginSetting(extman.YTDLP, "searchPath", exe))
		checkPluginE2E(t, a.setPluginSetting(extman.YTDLP, "rawOptions", "format=best"))
		if opts := a.resolver.Options(); !opts.Enabled || opts.RawOptions != "format=best" || !strings.HasPrefix(opts.SearchPath, exe+string(os.PathListSeparator)) {
			t.Fatalf("plugin settings not applied: %+v", opts)
		}
		if ytdlErr == nil {
			got, err := core.MPV.GetString("options/ytdl-raw-options")
			checkPluginE2E(t, err)
			if got != "format=best" {
				t.Fatalf("raw options = %q", got)
			}
		}
		if _, err := core.MPV.GetString("option-info/script-opts/type"); err == nil {
			checkPluginE2E(t, a.Config.Set(config.KeyUserOptions, [][]string{{"script-opts", "test-option=keep"}}))
			raw, err := core.MPV.GetNode("options/script-opts")
			checkPluginE2E(t, err)
			options, _ := raw.(map[string]any)
			if options["test-option"] != "keep" || options["ytdl_hook-ytdl_path"] != a.resolver.Options().SearchPath {
				t.Fatalf("script options lost: %v", raw)
			}
		}
		checkPluginE2E(t, a.setPluginSetting(extman.YTDLP, "enabled", false))
		expectTools("no", 1)
		checkPluginE2E(t, a.setPluginSetting(extman.YTDLP, "enabled", true))
		expectTools("yes", 1)
		// Then disabling the resolver and removing scopes affect only the selected tool.
		checkPluginE2E(t, a.Plugins.Disable(extman.YTDLP))
		a.pluginsChanged()
		expectTools("no", 1)
		checkPluginE2E(t, a.Plugins.Uninstall(extman.HDRScopes))
		a.pluginsChanged()
		expectTools("no", 0)
	})
}

func TestPluginPlaybackDependencies(t *testing.T) {
	t.Run("user sees the current store installation in plugins that check legacy dependencies", func(t *testing.T) {
		// Given a plugin using the published extension query API.
		dir := t.TempDir()
		const id = "org.example.tools"
		installV2(t, dir, id, false, map[string]any{
			"permissions":        []string{"extman-call"},
			"requiredExtensions": []map[string]any{{"id": extman.YTDLP, "optional": true}, {"id": extman.HDRScopes, "optional": true}},
		}, "")
		a := v2App(t, dir, id)
		js := a.Plugins.GlobalInstance(id)
		for _, tool := range []string{extman.YTDLP, extman.HDRScopes} {
			check := func(method string, want any) {
				t.Helper()
				value, err := js.Eval(fmt.Sprintf("beeplayer.extman.call(%q, %q)", tool, method))
				checkPluginE2E(t, err)
				if value != want {
					t.Fatalf("%s %s = %v, want %v", tool, method, value, want)
				}
			}
			// When installing the optional dependency from the plugin store.
			check("isInstalled", false)
			p, err := sourceplugin.Store().InstallBundled(t.Context(), tool, a.Plugins)
			checkPluginE2E(t, err)
			// Then the plugin sees the package version and notices its removal.
			check("isInstalled", true)
			check("version", p.Manifest.Version)
			checkPluginE2E(t, a.Plugins.Uninstall(tool))
			check("isInstalled", false)
		}
	})
}

func TestResolverPluginSettings(t *testing.T) {
	t.Run("user keeps old paths and arguments in the plugin and can change them independently", func(t *testing.T) {
		// Given legacy user overrides, including a deliberate opt-out.
		profile := t.TempDir()
		cfg, err := config.OpenStore(filepath.Join(profile, "preferences.json"))
		checkPluginE2E(t, err)
		exe, err := os.Executable()
		checkPluginE2E(t, err)
		checkPluginE2E(t, cfg.Set("ytdlEnabled", false))
		checkPluginE2E(t, cfg.Set("ytdlSearchPath", exe))
		checkPluginE2E(t, cfg.Set("ytdlRawOptions", "format=best"))
		// When opening the updated application, custom settings move to the resolver.
		a := newV2App(t, profile)
		prefs, err := a.Plugins.PreferencesSnapshot(extman.YTDLP)
		checkPluginE2E(t, err)
		if prefs["enabled"] != false || prefs["searchPath"] != exe || prefs["rawOptions"] != "format=best" {
			t.Fatalf("settings not migrated: %v", prefs)
		}
		for _, k := range []config.Key{"ytdlEnabled", "ytdlSearchPath", "ytdlRawOptions"} {
			if a.Config.HasOverride(k) {
				t.Fatalf("legacy override %s remained", k)
			}
		}
		// Then later edits survive a restart and uninstall does not recreate the plugin.
		checkPluginE2E(t, a.setPluginSetting(extman.YTDLP, "rawOptions", "format=worst"))
		checkPluginE2E(t, a.Shutdown())
		b := newV2App(t, profile)
		prefs, err = b.Plugins.PreferencesSnapshot(extman.YTDLP)
		checkPluginE2E(t, err)
		if prefs["rawOptions"] != "format=worst" {
			t.Fatalf("plugin setting was overwritten: %v", prefs)
		}
		checkPluginE2E(t, b.Plugins.Uninstall(extman.YTDLP))
		checkPluginE2E(t, b.Shutdown())
		if newV2App(t, profile).Plugins.Plugin(extman.YTDLP) != nil {
			t.Fatal("uninstalled resolver came back")
		}
	})
}

func TestResolverPluginWebPlayback(t *testing.T) {
	t.Run("user plays a web page through a real resolver and the bundled player", func(t *testing.T) {
		// Given a local HTML video page and a real yt-dlp executable.
		exe := os.Getenv("BEEPLAYER_TEST_YTDLP")
		if exe == "" {
			var err error
			exe, err = exec.LookPath("yt-dlp")
			if err != nil {
				t.Skip("set BEEPLAYER_TEST_YTDLP to exercise web playback")
			}
		}
		audio := pluginE2EWave()
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/track.wav" {
				w.Header().Set("Content-Type", "audio/wav")
				http.ServeContent(w, r, "track.wav", time.Time{}, bytes.NewReader(audio))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><title>Online test</title></head><body><video controls src="/track.wav"></video></body></html>`)
		}))
		defer site.Close()
		a := newV2App(t, t.TempDir())
		configureV2Player(t, a)
		_, err := sourceplugin.Store().InstallBundled(t.Context(), extman.YTDLP, a.Plugins)
		checkPluginE2E(t, err)
		a.pluginsChanged()
		checkPluginE2E(t, a.setPluginSetting(extman.YTDLP, "searchPath", exe))
		if opts := a.resolver.Options(); !opts.Enabled || !strings.HasPrefix(opts.SearchPath, exe+string(os.PathListSeparator)) {
			t.Fatalf("resolver unavailable: %+v", opts)
		}
		w := a.newSettingsWindow("test", "", &UpdateController{config: a.Config})
		defer w.Close()
		w.SelectPage("plugin:" + extman.YTDLP)
		view := ui.NewTester(w.View(), 1120, 920)
		defer view.Close()
		view.Frame()
		if !view.HasText(exe) {
			t.Fatalf("custom executable missing from plugin settings: %v", view.Texts())
		}
		checkPluginE2E(t, view.Click(i18n.T("common.check")))
		if !awaitPluginCondition(20*time.Second, func() bool {
			view.Frame()
			for _, label := range view.Texts() {
				if len(label) >= 10 && label[4] == '.' && label[7] == '.' && strings.HasPrefix(label, "20") {
					return true
				}
			}
			return false
		}) {
			t.Fatalf("version check did not finish: %v", view.Texts())
		}
		// When the user opens a page rather than the media file itself.
		c := a.Players.NewPlayerCoreWithOptions(map[string]string{"pause": "yes"})
		checkPluginE2E(t, c.Start())
		if c.OpenURLs([]string{site.URL + "/watch"}) != 1 {
			t.Fatal("could not open web page")
		}
		// Then libmpv has decoded the media referenced by the page.
		changed := make(chan struct{}, 1)
		defer c.Info.OnChange(func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})()
		deadline := time.NewTimer(40 * time.Second)
		defer deadline.Stop()
		for {
			s := c.Info.Snapshot()
			if s.Duration > 0 && (s.State == model.StatePaused || s.State == model.StatePlaying) {
				return
			}
			select {
			case <-changed:
			case <-deadline.C:
				t.Fatalf("page did not resolve: %v, duration %v", s.State, s.Duration)
			}
		}
	})
}

func TestResolverPluginIsolation(t *testing.T) {
	t.Run("user opens an old profile in safe mode before migrating to the store", func(t *testing.T) {
		// Given an explicit path saved by an older version of BeePlayer.
		dir := t.TempDir()
		exe, err := os.Executable()
		checkPluginE2E(t, err)
		cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
		checkPluginE2E(t, err)
		checkPluginE2E(t, cfg.Set("ytdlSearchPath", exe))
		// When starting in safe mode, neither migration nor a native resolver runs.
		safe, err := newApplication(dir, true)
		checkPluginE2E(t, err)
		if safe.Plugins.Plugin(extman.YTDLP) != nil || safe.resolver.Options().Enabled || safe.Config.String("ytdlSearchPath") != exe {
			t.Fatal("safe mode changed the resolver installation")
		}
		checkPluginE2E(t, safe.Shutdown())
		// Then a normal start imports the executable and uninstall removes access.
		app := newV2App(t, dir)
		if got := app.resolver.Status(t.Context(), false).Path; got != exe {
			t.Fatalf("custom path after migration = %q", got)
		}
		checkPluginE2E(t, app.Plugins.Uninstall(extman.YTDLP))
		app.pluginsChanged()
		if app.resolver.Options().Enabled || app.resolver.Status(t.Context(), false).Path != "" {
			t.Fatal("uninstalled plugin retained the executable")
		}
	})
	t.Run("user importing a different plugin with the same ID keeps old settings private", func(t *testing.T) {
		// Given a local plugin with a matching identifier and existing resolver preferences.
		dir := t.TempDir()
		installV2(t, dir, extman.YTDLP, false, map[string]any{"activationEvents": []string{"onStartup"}}, "")
		cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
		checkPluginE2E(t, err)
		checkPluginE2E(t, cfg.Set("ytdlRawOptions", "format=best"))
		// When the imported plugin activates, it does not receive the resolver's settings.
		a := v2App(t, dir, extman.YTDLP)
		prefs, err := a.Plugins.PreferencesSnapshot(extman.YTDLP)
		checkPluginE2E(t, err)
		// Then the old profile is intact and the native executable remains unavailable.
		if prefs["rawOptions"] != nil || !a.Config.HasOverride("ytdlRawOptions") || a.resolver.Options().Enabled {
			t.Fatal("local package took over native resolver settings")
		}
	})
}
