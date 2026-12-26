package netutil

import (
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestScutilProxy(t *testing.T) {
	t.Run("user inherits enabled macOS proxies and system exceptions", func(t *testing.T) {
		// Given macOS has separate web and SOCKS proxy endpoints.
		output := `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : 192.168.0.0/16
    2 : *.local
    3 : <local>
  }
  HTTPEnable : 1
  HTTPPort : 8000
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 8001
  HTTPSProxy : ::1
  SOCKSEnable : 1
  SOCKSPort : 8002
  SOCKSProxy : 127.0.0.1
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      HTTPPort : 9999
    }
  }
}`
		// When BeePlayer reads the active configuration.
		settings := parseScutilProxy(output)
		// Then the active endpoints are available and bypassed hosts stay direct.
		want := proxySettings{
			http: "http://127.0.0.1:8000", https: "http://[::1]:8001", socks: "socks5://127.0.0.1:8002",
			bypass: []string{"127.0.0.1", "192.168.0.0/16", "*.local", "<local>"},
		}
		if !reflect.DeepEqual(settings, want) {
			t.Fatalf("got %+v, want %+v", settings, want)
		}
		for _, host := range []string{"127.0.0.1", "192.168.1.2", "printer.local", "printer"} {
			if !bypassProxy(&url.URL{Scheme: "https", Host: host}, settings.bypass) {
				t.Errorf("%s should bypass the proxy", host)
			}
		}
		if bypassProxy(&url.URL{Scheme: "https", Host: "github.com"}, settings.bypass) {
			t.Error("github.com should use the proxy")
		}

		// Disabling both web proxies should switch HTTPS requests to SOCKS.
		output = strings.NewReplacer("HTTPEnable : 1", "HTTPEnable : 0", "HTTPSPort : 8001", "HTTPSPort : 0").Replace(output)
		settings = parseScutilProxy(output)
		if settings.http != "" || settings.https != "" || settings.forScheme("https") != want.socks {
			t.Fatalf("disabled and invalid web proxies should be ignored: %+v", settings)
		}
	})
}

func TestProxyPreference(t *testing.T) {
	t.Run("user changes the BeePlayer proxy while the app is running", func(t *testing.T) {
		// Given an environment proxy, with the destination listed in NO_PROXY.
		clearProxyEnvironment(t)
		t.Setenv("HTTPS_PROXY", "http://environment.example:3128")
		t.Setenv("NO_PROXY", "github.com")
		prefs, err := config.OpenStore(filepath.Join(t.TempDir(), "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(BindProxyPreference(func() string { return prefs.String(config.KeyHttpProxy) }))
		target := &url.URL{Scheme: "https", Host: "github.com"}
		// When the user changes their explicit preference in the same config store.
		for _, test := range []struct{ input, want string }{
			{"127.0.0.1:7897", "http://127.0.0.1:7897"},
			{"http://127.0.0.1:7897", "http://127.0.0.1:7897"},
			{"https://127.0.0.1:7897", "https://127.0.0.1:7897"},
			{"socks5://127.0.0.1:7897", "socks5://127.0.0.1:7897"},
			{"socks5h://127.0.0.1:7897", "socks5h://127.0.0.1:7897"},
			{"", ""},
		} {
			if err := prefs.Set(config.KeyHttpProxy, test.input); err != nil {
				t.Fatal(err)
			}
			// Then the next request uses that proxy, or returns to automatic routing when cleared.
			assertProxy(t, target, test.want)
		}
		if err := prefs.Set(config.KeyHttpProxy, "file:///invalid"); err != nil {
			t.Fatal(err)
		}
		if proxy, err := proxyForURL(target); proxy != nil || err == nil {
			t.Fatalf("invalid explicit preference should fail, got %v, %v", proxy, err)
		}
	})
}

func TestProxyEnvironment(t *testing.T) {
	t.Run("user inherits environment proxies and destination exclusions", func(t *testing.T) {
		// Given environment variables for HTTP, HTTPS and all-protocol proxies.
		clearProxyEnvironment(t)
		t.Setenv("http_proxy", "http://web.example:8080")
		t.Setenv("HTTPS_PROXY", "https://secure.example:8443")
		t.Setenv("all_proxy", "socks5h://socks.example:1080")
		t.Setenv("no_proxy", "example.net,.internal.example,example.com:8443,192.168.0.0/16,[fd00::1]:443")
		// When the user requests these HTTP and HTTPS destinations.
		for _, test := range []struct{ address, want string }{
			{"http://github.com", "http://web.example:8080"},
			{"https://github.com", "https://secure.example:8443"},
			{"https://example.com", "https://secure.example:8443"},
			{"https://example.com:8443", ""},
			{"http://api.example.net", ""},
			{"http://a.internal.example", ""},
			{"http://internal.example", "http://web.example:8080"},
			{"http://192.168.50.1", ""},
			{"https://[fd00::1]", ""},
			{"https://localhost", ""},
			{"http://127.0.0.1", ""},
		} {
			target, err := url.Parse(test.address)
			if err != nil {
				t.Fatal(err)
			}
			// Then each URL uses its scheme's proxy unless the host and port are excluded.
			assertProxy(t, target, test.want)
		}
		t.Setenv("HTTPS_PROXY", "")
		assertProxy(t, &url.URL{Scheme: "https", Host: "github.com"}, "socks5h://socks.example:1080")
		t.Setenv("NO_PROXY", "*")
		assertProxy(t, &url.URL{Scheme: "https", Host: "github.com"}, "")
	})
}

func clearProxyEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "REQUEST_METHOD"} {
		t.Setenv(key, "")
		t.Setenv(strings.ToLower(key), "")
	}
}

func assertProxy(t *testing.T, target *url.URL, want string) {
	t.Helper()
	proxy, err := proxyForURL(target)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	if proxy != nil {
		got = proxy.String()
	}
	if got != want {
		t.Fatalf("proxy for %s = %q, want %q", target, got, want)
	}
}

func TestMandatoryLANBypass(t *testing.T) {
	const configured = "http://custom.example:3128"
	const inherited = "http://environment.example:8080"
	clearProxyEnvironment(t)
	t.Setenv("HTTP_PROXY", inherited)
	t.Setenv("HTTPS_PROXY", inherited)
	local := []string{
		"http://LOCALHOST.:8080", "http://127.0.0.1", "http://127.255.255.254", "https://[::1]:443",
		"http://10.255.255.255", "http://172.16.0.0", "http://172.31.255.255", "https://192.168.50.1",
		"http://[fc00::1]", "http://[fdff::10]", "http://[fe80::1%25en0]:8080", "http://[febf::1]",
		"http://[::ffff:172.19.4.2]", "http://[::ffff:127.8.1.2]", "http://169.254.1.2",
		"http://LivingRoom.NAS.LOCAL.", "http://printer:9000", "http://NAS.",
	}
	public := []string{
		"http://172.15.255.255", "http://172.32.0.0", "http://192.169.0.1", "http://11.0.0.1",
		"http://128.0.0.1", "http://[fec0::1]", "https://example.local.com",
		"https://account.r2.cloudflarestorage.com", "https://media.s3.amazonaws.com",
		"https://api.themoviedb.org", "https://github.com",
	}
	for _, test := range []struct{ preference, want string }{
		{"", inherited}, {configured, configured}, {"invalid://proxy", ""},
	} {
		t.Run(test.preference, func(t *testing.T) {
			defer BindProxyPreference(func() string { return test.preference })()
			for _, raw := range local {
				req, err := http.NewRequest(http.MethodGet, raw, nil)
				if err != nil {
					t.Fatal(err)
				}
				if proxy, err := ProxyFunc(req); err != nil || proxy != nil {
					t.Errorf("%s used proxy %v, %v", raw, proxy, err)
				}
			}
			for _, raw := range public {
				u, err := url.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				if test.want == "" {
					if _, err := proxyForURL(u); err == nil {
						t.Errorf("%s ignored invalid custom proxy", raw)
					}
				} else {
					assertProxy(t, u, test.want)
				}
			}
		})
	}
}
