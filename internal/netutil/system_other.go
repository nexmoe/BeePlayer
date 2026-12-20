//go:build !darwin && !windows

package netutil

func readSystemProxy() proxySettings { return proxySettings{} }
