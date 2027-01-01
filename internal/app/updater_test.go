package app

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestUpdaterOptions(t *testing.T) {
	cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Bool(config.KeyAutoCheckUpdates) || !cfg.Bool(config.KeyAutoDownloadUpdates) ||
		cfg.Int(config.KeyAutoUpdateIntervalHours) != 24 {
		t.Fatal("unexpected auto-update defaults")
	}
	controller := &UpdateController{config: cfg}
	opts := controller.updaterOptions()
	if opts.Interval != 24*time.Hour || opts.DisableAutomaticChecks || !opts.OfferRelaunch || opts.ErrorDetail == nil {
		t.Fatalf("unexpected updater options: %+v", opts)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(opts.Icon)); err != nil {
		t.Fatalf("updater icon: %v", err)
	}
	for _, tt := range []struct {
		hours any
		want  time.Duration
	}{{0, time.Hour}, {60, 60 * time.Hour}, {999, 168 * time.Hour}, {"invalid", 24 * time.Hour}} {
		setStoragePreference(t, cfg, config.KeyAutoUpdateIntervalHours, tt.hours)
		if got := controller.updaterOptions().Interval; got != tt.want {
			t.Errorf("interval for %v = %v, want %v", tt.hours, got, tt.want)
		}
	}
	setStoragePreference(t, cfg, config.KeyAutoCheckUpdates, false)
	if !controller.updaterOptions().DisableAutomaticChecks {
		t.Fatal("stored automatic checks preference ignored")
	}
}

func TestUpdaterPreferenceSync(t *testing.T) {
	if os.Getenv(storageDesktopTest) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestUpdaterPreferenceSync$", "-test.v")
		cmd.Env = append(os.Environ(), storageDesktopTest+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fake updater desktop: %v\n%s", err, out)
		}
		return
	}

	dir := t.TempDir()
	mygo.App.SetPath(mygo.PathUserData, dir)
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"receiveBetaUpdate":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := NewApplication(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown() })
	mygo.Updater.SetPrereleases(true)
	var controller *UpdateController
	mygo.RunOnMain(func() { controller = a.configureUpdater("dev") })
	if !updater.AutomaticChecks() || !updater.AutomaticDownloads() || mygo.Updater.Prereleases() {
		t.Fatal("updater failed to apply startup preferences or left prereleases enabled")
	}
	setStoragePreference(t, a.Config, config.KeyAutoCheckUpdates, false)
	setStoragePreference(t, a.Config, config.KeyAutoDownloadUpdates, false)
	if updater.AutomaticChecks() || updater.AutomaticDownloads() || mygo.Updater.Prereleases() {
		t.Fatal("auto-update settings did not apply cleanly")
	}

	updater.SetAutomaticChecks(true)
	updater.SetAutomaticDownloads(true)
	deadline := time.Now().Add(3 * time.Second)
	for !a.Config.Bool(config.KeyAutoCheckUpdates) || !a.Config.Bool(config.KeyAutoDownloadUpdates) {
		if time.Now().After(deadline) {
			t.Fatal("native updater choices did not propagate to BeePlayer")
		}
		time.Sleep(time.Millisecond)
	}
	saved, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
	if err != nil || !saved.Bool(config.KeyAutoCheckUpdates) || !saved.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("native updater choices were not persisted: %v", err)
	}

	proxy1 := testReleaseProxy(t, "v0.2.0")
	proxy2 := testReleaseProxy(t, "v0.3.0")
	client := controller.client.Load()
	for _, tt := range []struct{ proxy, tag string }{{proxy1.URL, "v0.2.0"}, {proxy2.URL, "v0.3.0"}} {
		setStoragePreference(t, a.Config, config.KeyHttpProxy, tt.proxy)
		refreshed := controller.client.Load()
		if refreshed == client || refreshed.Timeout != 0 {
			t.Fatal("proxy change did not reconfigure the updater with a timeout-free transport")
		}
		client = refreshed
		// The proxy serves a local HTTP request without access to the Internet.
		response, err := client.Get("http://updates.invalid/releases")
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.Header.Get("X-Test-Tag") != tt.tag {
			t.Fatalf("request did not use the configured proxy for %s: %v", tt.tag, response.Header)
		}
	}
}

func testReleaseProxy(t *testing.T, tag string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "updates.invalid" {
			t.Errorf("unexpected proxy request %v", r.URL)
		}
		w.Header().Set("X-Test-Tag", tag)
	}))
	t.Cleanup(server.Close)
	return server
}

type releaseTestTransport struct{ target *url.URL }

func (transport releaseTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != "https" || request.URL.Host != "api.github.com" {
		return nil, fmt.Errorf("unexpected release API request: %s", request.URL)
	}
	clone := request.Clone(request.Context())
	clone.URL.Scheme = transport.target.Scheme
	clone.URL.Host = transport.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestCheckGitHubRelease(t *testing.T) {
	for _, tt := range []struct {
		name, current, latest, list, want string
		newer, failed                     bool
	}{
		{name: "stable latest", current: "0.2.0-beta.9", latest: `{"tag_name":"v0.2.0","body":"Release notes"}`, want: "v0.2.0", newer: true},
		{name: "equal despite build metadata", current: "0.2.0+local", latest: `{"tag_name":"v0.2.0"}`, want: "v0.2.0"},
		{name: "stable list fallback", current: "v0.3.0-beta.1",
			list: `[{"tag_name":"v0.4.0-beta.1"},{"tag_name":"v0.5.0","prerelease":true},{"tag_name":"v9.0.0","draft":true},{"tag_name":"v0.2.0"}]`, want: "v0.2.0"},
		{name: "no stable release", current: "dev", list: `[{"tag_name":"v0.3.0-beta.1","prerelease":true}]`},
		{name: "API failure", current: "dev", latest: "rate limited", failed: true},
		{name: "malformed response", current: "dev", latest: `{"tag_name":`, failed: true},
		{name: "invalid current version", current: "1.02.0", failed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept") != "application/vnd.github+json" {
					t.Errorf("missing GitHub media type: %v", r.Header)
				}
				switch r.URL.Path {
				case "/repos/nexmoe/BeePlayer/releases/latest":
					if tt.latest == "" {
						http.NotFound(w, r)
						return
					}
					if tt.latest == "rate limited" {
						w.WriteHeader(http.StatusTooManyRequests)
					}
					_, _ = w.Write([]byte(tt.latest))
				case "/repos/nexmoe/BeePlayer/releases":
					if r.URL.Query().Get("page") != "1" {
						t.Errorf("unexpected pagination: %s", r.URL)
					}
					_, _ = w.Write([]byte(tt.list))
				default:
					t.Errorf("unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			target, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: releaseTestTransport{target}}
			got, err := CheckGitHubRelease(t.Context(), updateRepository, tt.current, client)
			switch {
			case tt.failed:
				if err == nil {
					t.Fatal("expected a release lookup error")
				}
			case err != nil:
				t.Fatal(err)
			case tt.want == "":
				if got != nil {
					t.Fatalf("unexpected release: %+v", got)
				}
			case got == nil || got.TagName != tt.want || got.Version != strings.TrimPrefix(tt.want, "v") || got.Newer != tt.newer:
				t.Fatalf("release = %+v, want %s, newer = %t", got, tt.want, tt.newer)
			}
		})
	}
}

func TestReleaseSemVer(t *testing.T) {
	ordered := []string{
		"0.0.0", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta",
		"1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.99999999999999999999", "2.0.0",
	}
	for i, value := range ordered {
		v, ok := parseReleaseVersion(value)
		if !ok {
			t.Fatalf("rejected SemVer %q", value)
		}
		if i > 0 {
			prev, _ := parseReleaseVersion(ordered[i-1])
			if compareReleaseVersions(prev, v) >= 0 || compareReleaseVersions(v, prev) <= 0 {
				t.Errorf("%s did not sort after %s", value, ordered[i-1])
			}
		}
	}
	for _, value := range []string{"1.0", "01.2.3", "1.2.3-beta.01", "1.2.3-", "1.2.3+", "1.2.3+bad_meta"} {
		if _, ok := parseReleaseVersion(value); ok {
			t.Errorf("recognized malformed version %q", value)
		}
	}
}
