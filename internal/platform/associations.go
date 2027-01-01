package platform

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/config"
)

// ErrAssociationCancelled means the user declined a system confirmation.
var ErrAssociationCancelled = errors.New("file association change cancelled")

// FileAssociationRequest describes what to register with the operating system.
// Custom extensions are registered alongside the selected extensions.
type FileAssociationRequest struct {
	Extensions        []string
	CustomExtensions  []config.CustomFileAssociation
	IconStyle         string
	FolderContextMenu bool
	ShowPlaylistMenu  bool
	ShowPlayMenu      bool
	AutoPlay          config.AutoPlayOptions
}

// FileAssociationExtras is the optional file association capability of PlatformExtras.
type FileAssociationExtras interface {
	ApplyFileAssociations(FileAssociationRequest) error
	RefreshFileIcons() error
	OpenDefaultAppsSettings() error
	// QueryDefaultExtensions returns the status of each valid extension under
	// its normalized spelling. Invalid extensions are skipped.
	QueryDefaultExtensions([]string) map[string]bool
}

var _ FileAssociationExtras = platformExtras{}

// ApplyFileAssociations applies the request using the optional platform capability.
func ApplyFileAssociations(extras PlatformExtras, req FileAssociationRequest) error {
	if associations, ok := extras.(FileAssociationExtras); ok {
		return associations.ApplyFileAssociations(req)
	}
	return ErrUnsupported
}

func RefreshFileIcons(extras PlatformExtras) error {
	if associations, ok := extras.(FileAssociationExtras); ok {
		return associations.RefreshFileIcons()
	}
	return ErrUnsupported
}

func OpenDefaultAppsSettings(extras PlatformExtras) error {
	if associations, ok := extras.(FileAssociationExtras); ok {
		return associations.OpenDefaultAppsSettings()
	}
	return ErrUnsupported
}

func QueryDefaultExtensions(extras PlatformExtras, exts []string) map[string]bool {
	if associations, ok := extras.(FileAssociationExtras); ok {
		return associations.QueryDefaultExtensions(exts)
	}
	return queryNormalizedExtensions(exts, func(string) bool { return false })
}

var associationApplyMu sync.Mutex

func (platformExtras) ApplyFileAssociations(req FileAssociationRequest) error {
	req, err := normalizeAssociationRequest(req)
	if err != nil {
		return err
	}
	associationApplyMu.Lock()
	defer associationApplyMu.Unlock()
	return applyFileAssociations(req)
}

func normalizeAssociationRequest(req FileAssociationRequest) (FileAssociationRequest, error) {
	exts := make(map[string]struct{}, len(req.Extensions)+len(req.CustomExtensions))
	for _, raw := range req.Extensions {
		ext, err := config.NormalizeExtension(raw)
		if err != nil {
			return FileAssociationRequest{}, err
		}
		exts[ext] = struct{}{}
	}
	custom := make(map[string]config.CustomFileAssociation, len(req.CustomExtensions))
	for _, entry := range req.CustomExtensions {
		ext, err := config.NormalizeExtension(entry.Extension)
		if err != nil {
			return FileAssociationRequest{}, err
		}
		if strings.ContainsRune(entry.Description, 0) {
			return FileAssociationRequest{}, fmt.Errorf("invalid association description for .%s", ext)
		}
		if _, exists := custom[ext]; !exists {
			entry.Extension = ext
			custom[ext] = entry
		}
		exts[ext] = struct{}{}
	}
	req.Extensions = slices.Sorted(maps.Keys(exts))
	req.CustomExtensions = make([]config.CustomFileAssociation, 0, len(custom))
	for _, ext := range slices.Sorted(maps.Keys(custom)) {
		req.CustomExtensions = append(req.CustomExtensions, custom[ext])
	}
	return req, nil
}

func queryNormalizedExtensions(exts []string, query func(string) bool) map[string]bool {
	result := make(map[string]bool, len(exts))
	for _, raw := range exts {
		ext, err := config.NormalizeExtension(raw)
		if err != nil {
			continue
		}
		if _, queried := result[ext]; !queried {
			result[ext] = query(ext)
		}
	}
	return result
}

type associationCommandRunner func(name string, args ...string) (string, error)
