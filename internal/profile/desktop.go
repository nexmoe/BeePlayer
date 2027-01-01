// Package profile selects the desktop data and IPC namespace for BeePlayer and its CLIs.
package profile

import (
	"os"
	"path/filepath"
)

// IsDevelopment reports whether mygo dev launched the app or a CLI opted in.
func IsDevelopment() bool {
	return os.Getenv("MYGO_ENV") == "development"
}

func DesktopName() string {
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
