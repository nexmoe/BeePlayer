package netutil

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

func readSystemProxy() proxySettings {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return proxySettings{}
	}
	defer key.Close()
	enabled, _, _ := key.GetIntegerValue("ProxyEnable")
	if enabled == 0 {
		return proxySettings{}
	}
	server, _, _ := key.GetStringValue("ProxyServer")
	override, _, _ := key.GetStringValue("ProxyOverride")
	return parseWindowsProxy(server, override)
}

func parseWindowsProxy(server, override string) proxySettings {
	settings := proxySettings{bypass: strings.Split(override, ";")}
	if !strings.Contains(server, "=") {
		settings.all = strings.TrimSpace(server)
		return settings
	}
	for item := range strings.SplitSeq(server, ";") {
		scheme, value, _ := strings.Cut(item, "=")
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(scheme)) {
		case "http":
			settings.http = value
		case "https":
			settings.https = value
		case "socks":
			if value != "" && !strings.Contains(value, "://") {
				value = "socks5://" + value
			}
			settings.socks = value
		}
	}
	return settings
}
