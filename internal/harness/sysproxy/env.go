// Adapted from github.com/yetone/alma/server-go/internal/sysproxy.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package sysproxy

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

var proxyKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"}

// FromEnv resolves per-scheme proxy variables, using ALL_PROXY as a fallback.
func FromEnv(getenv func(string) string) Config {
	get := func(k string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return getenv(strings.ToLower(k))
	}
	c := Config{
		HTTP:     ParseProxy(get("HTTP_PROXY"), "http"),
		HTTPS:    ParseProxy(get("HTTPS_PROXY"), "http"),
		Fallback: ParseProxy(get("ALL_PROXY"), "http"),
		Bypass:   parseRules(get("NO_PROXY"), true),
	}
	if c.HTTP == nil && c.HTTPS == nil && c.Fallback == nil {
		c.Fallback = ParseProxy(getenv("SOCKS_SERVER"), "socks5")
	}
	return c
}

// ProxyEnv returns environment additions for an ACP child process.
func ProxyEnv(base []string) map[string]string {
	return proxyEnv(base, systemConfig)
}

// WithEnv uses this config for environment additions without querying the OS.
func (c Config) WithEnv(base []string) map[string]string {
	return proxyEnv(base, func() Config { return c })
}

func proxyEnv(base []string, load func() Config) map[string]string {
	env := make(map[string]string, len(base))
	for _, entry := range base {
		if k, v, ok := strings.Cut(entry, "="); ok {
			env[k] = v
		}
	}
	explicit := false
	for _, key := range proxyKeys {
		for k := range env {
			if strings.EqualFold(k, key) {
				explicit = true
			}
		}
	}
	var config Config
	if !explicit {
		config = load()
	}
	add := make(map[string]string)
	for i, key := range proxyKeys {
		lower := strings.ToLower(key)
		upperValue, upperSet := env[key]
		lowerValue, lowerSet := env[lower]
		switch {
		case upperSet && !lowerSet:
			add[lower] = upperValue
		case lowerSet && !upperSet:
			add[key] = lowerValue
		case !upperSet && !lowerSet:
			proxy := config.Single
			switch i {
			case 0:
				proxy = config.forScheme("http")
			case 1:
				proxy = config.forScheme("https")
			case 2:
				if proxy == nil {
					proxy = config.Fallback
				}
			}
			if proxy != nil {
				add[key], add[lower] = proxy.URI(), proxy.URI()
			}
		}
	}
	bypass := []string{"127.0.0.1", "localhost", "::1"}
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		bypass = append(bypass, strings.Split(env[key], ",")...)
	}
	for _, r := range config.Bypass {
		// NO_PROXY has no scheme-specific syntax. Keep those rules in ProxyFunc.
		if r.Scheme != "" {
			continue
		}
		switch {
		case r.Local:
			bypass = append(bypass, "<local>")
		case r.Net != nil:
			bypass = append(bypass, r.Net.String())
		case r.Port != 0:
			bypass = append(bypass, net.JoinHostPort(r.Host, strconv.Itoa(r.Port)))
		default:
			bypass = append(bypass, r.Host)
		}
	}
	seen := make(map[string]bool)
	unique := bypass[:0]
	for _, value := range bypass {
		value = strings.TrimSpace(value)
		if k := strings.ToLower(value); k != "" && !seen[k] {
			seen[k] = true
			unique = append(unique, value)
		}
	}
	add["NO_PROXY"] = strings.Join(unique, ",")
	add["no_proxy"] = add["NO_PROXY"]
	return add
}

// ProxyFunc is suitable for http.Transport.Proxy. Explicit environment
// proxies take precedence over the system configuration.
func ProxyFunc() func(*http.Request) (*url.URL, error) {
	return proxyFunc(os.Getenv, systemConfig)
}

func proxyFunc(getenv func(string) string, load func() Config) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		scheme := req.URL.Scheme
		if (scheme != "http" && scheme != "https") || implicit(strings.ToLower(req.URL.Hostname())) {
			return nil, nil
		}
		env := FromEnv(getenv)
		if env.forScheme(scheme) != nil {
			if scheme == "http" && env.HTTP != nil && getenv("REQUEST_METHOD") != "" {
				return nil, fmt.Errorf("refusing HTTP_PROXY in a CGI environment")
			}
			return configProxyURL(env, req)
		}
		system := load()
		system.Bypass = append(append([]Rule(nil), env.Bypass...), system.Bypass...)
		return configProxyURL(system, req)
	}
}

func configProxyURL(c Config, req *http.Request) (*url.URL, error) {
	if proxy := c.For(req.URL.String()); proxy != "" {
		return url.Parse(proxy)
	}
	return nil, nil
}
