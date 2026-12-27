// Adapted from github.com/yetone/alma/server-go/internal/sysproxy.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package sysproxy

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// winInet is registered by the Windows loader.
var winInet func() (WinInet, error)

func load() Config {
	switch runtime.GOOS {
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output(); err == nil {
			return ParseScutil(string(out))
		}
	case "windows":
		if settings, err := winInet(); err == nil {
			return FromWinInet(settings)
		}
	default:
		return FromEnv(os.Getenv)
	}
	return Config{}
}

var system = configCache{load: load, now: time.Now}

type configCache struct {
	mu      sync.Mutex
	config  Config
	expires time.Time
	load    func() Config
	now     func() time.Time
}

func (c *configCache) get() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.now().Before(c.expires) {
		c.config = c.load()
		c.expires = c.now().Add(15 * time.Second)
	}
	return c.config
}

// The first lookup is deferred until a child launch or network request.
func systemConfig() Config {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return system.get()
	}
	return load()
}
