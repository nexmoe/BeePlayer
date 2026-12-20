package netutil

import (
	"net"
	"strconv"
	"strings"
)

func parseScutilProxy(output string) proxySettings {
	var settings proxySettings
	values := make(map[string]string)
	var depth, exceptionsDepth int
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "}" {
			if depth == exceptionsDepth {
				exceptionsDepth = 0
			}
			depth--
			continue
		}
		key, value, found := strings.Cut(line, " : ")
		if strings.HasSuffix(line, "{") {
			if depth == 1 && key == "ExceptionsList" && value == "<array> {" {
				exceptionsDepth = depth + 1
			}
			depth++
			continue
		}
		if !found {
			continue
		}
		if depth == exceptionsDepth && exceptionsDepth != 0 {
			settings.bypass = append(settings.bypass, value)
		} else if depth == 1 {
			values[key] = value
		}
	}
	settings.http = scutilEndpoint(values, "HTTP", "http")
	// macOS's Secure Web Proxy names the destination protocol. It uses
	// HTTP CONNECT over a plain connection to the configured proxy.
	settings.https = scutilEndpoint(values, "HTTPS", "http")
	settings.socks = scutilEndpoint(values, "SOCKS", "socks5")
	return settings
}

func scutilEndpoint(values map[string]string, key, scheme string) string {
	host := strings.Trim(values[key+"Proxy"], "[]")
	port := values[key+"Port"]
	if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 ||
		host == "" || values[key+"Enable"] != "1" {
		return ""
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}
