//go:build darwin && !ios

package netutil

import (
	"context"
	"os/exec"
	"time"
)

func readSystemProxy() proxySettings {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return proxySettings{}
	}
	return parseScutilProxy(string(data))
}
