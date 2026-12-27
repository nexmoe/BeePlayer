package sysproxy

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestScutilManualProxy(t *testing.T) {
	cfg := ParseScutil(`<dictionary> {
  HTTPEnable : 1
  HTTPProxy : proxy.example
  HTTPPort : 7897
  HTTPSEnable : 1
  HTTPSProxy : secure.example
  HTTPSPort : 7898
  SOCKSEnable : 1
  SOCKSProxy : ::1
  SOCKSPort : 1081
  ExcludeSimpleHostnames : 1
  ExceptionsList : <array> {
    0 : *.example.test
    1 : 169.254/16
  }
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      HTTPEnable : 0
      HTTPSProxy : unrelated.example
    }
  }
}`)
	for target, want := range map[string]string{
		"http://example.org":      "http://proxy.example:7897",
		"wss://example.org":       "http://secure.example:7898",
		"ftp://example.org":       "socks5://[::1]:1081",
		"http://sub.example.test": "",
		"http://169.254.20.1":     "",
		"https://simple-host":     "",
		"http://[::1]:7000":       "",
		"https://127.0.0.2":       "",
		"https://localhost.":      "",
	} {
		if got := cfg.For(target); got != want {
			t.Errorf("proxy for %s = %q, want %q", target, got, want)
		}
	}
	env := cfg.WithEnv([]string{"no_proxy=existing.example"})
	for key, want := range map[string]string{
		"HTTP_PROXY":  "http://proxy.example:7897",
		"http_proxy":  "http://proxy.example:7897",
		"HTTPS_PROXY": "http://secure.example:7898",
		"https_proxy": "http://secure.example:7898",
		"ALL_PROXY":   "socks5://[::1]:1081",
		"all_proxy":   "socks5://[::1]:1081",
	} {
		if env[key] != want {
			t.Errorf("%s = %q, want %q", key, env[key], want)
		}
	}
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		for _, bypass := range []string{"127.0.0.1", "localhost", "::1", "existing.example", "*.example.test", "169.254.0.0/16", "<local>"} {
			if !slices.Contains(strings.Split(env[key], ","), bypass) {
				t.Errorf("%s missing %q: %s", key, bypass, env[key])
			}
		}
	}
}

func TestExplicitProxyPrecedesSystem(t *testing.T) {
	env := proxyEnv([]string{"HTTPS_PROXY=", "http_proxy=http://explicit:8080", "ALL_PROXY=socks5://explicit:1080"}, func() Config {
		t.Fatal("loaded system settings despite explicit variables")
		return Config{}
	})
	if env["HTTP_PROXY"] != "http://explicit:8080" || env["all_proxy"] != "socks5://explicit:1080" || env["https_proxy"] != "" {
		t.Fatal(env)
	}
	for _, key := range []string{"HTTPS_PROXY", "http_proxy", "ALL_PROXY"} {
		if _, ok := env[key]; ok {
			t.Errorf("explicit setting %s was replaced", key)
		}
	}
}

func TestWindowsManualProxy(t *testing.T) {
	w := WinInet{Enable: true, Server: "http=proxy:8080;https=proxy:8081;socks=socks:1080", Override: "<local>;*.example.test;<-loopback>"}
	for target, want := range map[string]string{
		"http://public.example":   "http://proxy:8080",
		"https://public.example":  "http://proxy:8081",
		"ftp://public.example":    "socks5://socks:1080",
		"http://sub.example.test": "",
		"https://intranet":        "",
		"http://127.0.0.1":        "",
	} {
		if got := FromWinInet(w).For(target); got != want {
			t.Errorf("proxy for %s = %q, want %q", target, got, want)
		}
	}
	w.Server = "proxy:9090"
	if got := FromWinInet(w).For("https://public.example"); got != "http://proxy:9090" {
		t.Fatal(got)
	}
	w.Enable = false
	if got := FromWinInet(w).For("https://public.example"); got != "" {
		t.Fatal(got)
	}
}

func TestProxyFunc(t *testing.T) {
	env := map[string]string{"https_proxy": "http://user:p%40ss@explicit.example:8080", "NO_PROXY": "example.test"}
	systemCalls := 0
	proxy := proxyFunc(func(k string) string { return env[k] }, func() Config {
		systemCalls++
		return FromWinInet(WinInet{Enable: true, Server: "proxy:8080", Override: "*.local.net"})
	})
	for target, want := range map[string]string{
		"https://public.example":    "http://user:p%40ss@explicit.example:8080",
		"https://sub.example.test":  "",
		"https://falseexample.test": "http://user:p%40ss@explicit.example:8080",
		"http://public.example":     "http://proxy:8080",
		"http://host.local.net":     "",
		"http://127.0.0.1":          "",
		"https://[::1]":             "",
	} {
		u, _ := url.Parse(target)
		got, err := proxy(&http.Request{URL: u})
		var address string
		if got != nil {
			address = got.String()
		}
		if err != nil || address != want {
			t.Errorf("proxy for %s = %v, %v, want %q", target, got, err, want)
		}
	}
	if systemCalls != 2 {
		t.Fatalf("system lookups = %d", systemCalls)
	}
}

func TestConfigCache(t *testing.T) {
	now := time.Unix(1, 0)
	loads := 0
	cache := configCache{now: func() time.Time { return now }, load: func() Config {
		loads++
		return Config{Single: &Proxy{Scheme: "http", Host: "proxy", Port: 8080 + loads}}
	}}
	if first, second := cache.get(), cache.get(); first.Single.Port != 8081 || first.Single != second.Single || loads != 1 {
		t.Fatalf("cache did not reuse the first result: %d", loads)
	}
	now = now.Add(15 * time.Second)
	if fresh := cache.get(); fresh.Single.Port != 8082 || loads != 2 {
		t.Fatalf("cache did not refresh: %d", loads)
	}
}
