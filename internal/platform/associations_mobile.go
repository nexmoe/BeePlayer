//go:build ios || android

package platform

func applyFileAssociations(FileAssociationRequest) error { return ErrUnsupported }
func setDefaultPlayer([]string) error                    { return ErrUnsupported }
func (platformExtras) RefreshFileIcons() error           { return ErrUnsupported }
func (platformExtras) OpenDefaultAppsSettings() error    { return ErrUnsupported }
func (platformExtras) QueryDefaultExtensions(exts []string) map[string]bool {
	return queryNormalizedExtensions(exts, func(string) bool { return false })
}
