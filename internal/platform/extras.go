package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

var (
	ErrUnsupported = errors.ErrUnsupported
	// ErrUserActionRequired indicates that system Settings opened for the user
	// to confirm the file associations.
	ErrUserActionRequired = errors.New("choose BeePlayer in the system default-app settings")
)

type Capabilities struct {
	LiveText, ForceTouch, TouchBar, LegacyFullScreen bool
}

// TextRegion describes recognized text using normalized image coordinates with
// the origin at the top left.
type TextRegion struct {
	Text                string
	X, Y, Width, Height float64
	Confidence          float32
}

type SystemDetails struct {
	OS, OSVersion, CPU, GPU string
	LogicalCPUs             int
	RAMBytes                uint64
}

type PlatformExtras interface {
	Capabilities() Capabilities
	SupportsLiveText() bool
	RecognizeText(rgba []byte, w, h int) ([]TextRegion, error)
	RecognizeTextContext(context.Context, []byte, int, int) ([]TextRegion, error)
	SupportsForceTouch() bool
	SupportsTouchBar() bool
	SupportsLegacyFullScreen() bool
	OpenInFileManager(path string) error
	MoveToTrash(path string) error
	SetAsDefaultPlayer(exts []string) error
	IsDarkSystemTheme() bool
	SystemInfo() SystemDetails
}

type platformExtras struct{}

func NewPlatformExtras() PlatformExtras { return platformExtras{} }

func (p platformExtras) Capabilities() Capabilities {
	return Capabilities{
		LiveText: p.SupportsLiveText(), ForceTouch: p.SupportsForceTouch(),
		TouchBar: p.SupportsTouchBar(), LegacyFullScreen: p.SupportsLegacyFullScreen(),
	}
}

func checkedPath(path string) (string, error) {
	if path == "" {
		return "", &os.PathError{Op: "desktop", Path: path, Err: os.ErrInvalid}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	_, err = os.Lstat(abs)
	return abs, err
}

// OpenInFileManager reveals an existing item through the running MyGo app.
func (platformExtras) OpenInFileManager(path string) error {
	abs, err := checkedPath(path)
	if err != nil {
		return err
	}
	if !mygo.App.IsReady() {
		return errors.New("MyGo is not ready to open the file manager")
	}
	return mygo.Shell.RevealItem(abs)
}

// MoveToTrash uses the running MyGo app's recoverable trash operation.
func (platformExtras) MoveToTrash(path string) error {
	abs, err := checkedPath(path)
	if err != nil {
		return err
	}
	if !mygo.App.IsReady() {
		return errors.New("MyGo is not ready to move items to trash")
	}
	return mygo.Shell.TrashItem(abs)
}

func (platformExtras) SetAsDefaultPlayer(exts []string) error {
	if len(exts) == 0 {
		return errors.New("no media extensions supplied")
	}
	var normalized []string
	for _, ext := range exts {
		ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
		if ext == "" || len(ext) > 32 || strings.ContainsFunc(ext, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '+' && r != '-'
		}) {
			return fmt.Errorf("invalid media extension %q", ext)
		}
		if !slices.Contains(normalized, ext) {
			normalized = append(normalized, ext)
		}
	}
	return setDefaultPlayer(normalized)
}

var hostDetails = sync.OnceValue(func() SystemDetails {
	info := readSystemDetails()
	info.OS, info.LogicalCPUs = runtime.GOOS, runtime.NumCPU()
	if info.OSVersion == "" {
		info.OSVersion = runtime.GOOS
	}
	if info.CPU == "" {
		info.CPU = runtime.GOARCH
	}
	if info.GPU == "" {
		info.GPU = "unknown"
	}
	return info
})

func (platformExtras) SystemInfo() SystemDetails { return hostDetails() }

func commandOutput(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return strings.TrimSpace(string(data)), nil
}
