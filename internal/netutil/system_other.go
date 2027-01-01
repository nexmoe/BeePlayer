//go:build (!darwin || ios) && !windows

package netutil

func readSystemProxy() proxySettings { return proxySettings{} }
