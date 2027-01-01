// Package profile selects the desktop data and IPC namespace for BeePlayer and its CLIs.
package profile

import (
	"os"
	"path/filepath"
)

// Set at link time by scripts/test-desktop.sh so relaunches stay isolated.
var desktopTest string

func IsDesktopTest() bool {
	return desktopTest == "1" || os.Getenv("BEEPLAYER_DESKTOP_TEST") == "1"
}

// IsDevelopment reports whether mygo dev launched the app or a CLI opted in.
func IsDevelopment() bool {
	return !IsDesktopTest() && os.Getenv("MYGO_ENV") == "development"
}

func DesktopName() string {
	if IsDesktopTest() {
		return "BeePlayer Test"
	}
	if IsDevelopment() {
		return "BeePlayer Dev"
	}
	return "BeePlayer"
}

func DataDir() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, DesktopName()), nil
}
