//go:build !darwin

package app

import (
	"context"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

func friendlyDeviceName() string {
	if mobilebridge.Available() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if name, err := mobilebridge.DeviceName(ctx); err == nil {
			name = strings.TrimSpace(name)
			if name != "" && !strings.EqualFold(name, "localhost") {
				return name
			}
		}
	}
	fallback := "Desktop"
	switch runtime.GOOS {
	case "ios":
		fallback = "iPhone"
	case "android":
		fallback = "Android"
	case "windows":
		fallback = "Windows PC"
	case "linux":
		fallback = "Linux"
	}
	return cleanHostnameFallback(fallback)
}

func cleanHostnameFallback(fallback string) string {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(host, ".local")
	if host == "" || strings.EqualFold(host, "localhost") {
		return fallback
	}
	return host
}
