package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// UtilitiesPageState tracks live cache sizes, CLI status, and utility feedback
// shared by Storage and Advanced settings pages.
type UtilitiesPageState struct {
	w                 *SettingsWindow
	thumbCacheMB      *ui.Signal[string]
	subCacheMB        *ui.Signal[string]
	artworkCacheMB    *ui.Signal[string]
	pluginTempCacheMB *ui.Signal[string]
	segmentMB         *ui.Signal[string]
	totalCacheMB      *ui.Signal[string]
	cliPath           *ui.Signal[string]
	cliStatus         *ui.Signal[string]
	statusMsg         *ui.Signal[string]
	statusIsErr       *ui.Signal[bool]
}

func newUtilitiesPageState(w *SettingsWindow) *UtilitiesPageState {
	us := &UtilitiesPageState{
		w:                 w,
		thumbCacheMB:      ui.NewSignal("0.00 MB"),
		subCacheMB:        ui.NewSignal("0.00 MB"),
		artworkCacheMB:    ui.NewSignal("0.00 MB"),
		segmentMB:         ui.NewSignal("0.00 MB"),
		pluginTempCacheMB: ui.NewSignal("0.00 MB"),
		totalCacheMB:      ui.NewSignal("0.00 MB"),
		cliPath:           ui.NewSignal(""),
		cliStatus:         ui.NewSignal(i18n.T("settings.utilities.cliNotInPath")),
		statusMsg:         ui.NewSignal(""),
		statusIsErr:       ui.NewSignal(false),
	}
	// Defer filesystem walks across cache directories (artwork, thumbnails,
	// subtitles, stream segments, PATH) until Storage/Advanced is opened in a
	// live desktop session.
	if !mygo.App.IsReady() {
		us.RefreshStats()
	}
	return us
}

func (us *UtilitiesPageState) setStatus(msg string, isErr bool) {
	us.statusIsErr.Set(isErr)
	us.statusMsg.Set(msg)
	if msg == "" {
		return
	}
	if isErr {
		us.w.toastError(msg)
		return
	}
	us.w.toastSuccess(msg)
}

// RefreshStats recomputes thumbnail cache MB, subtitle cache MB, artwork cache MB,
// plugin temporary cache MB, total cache MB, and beeplayer-cli PATH status.
func (us *UtilitiesPageState) RefreshStats() {
	var thumbBytes, subBytes, artworkBytes, pluginTempBytes int64
	if us.w.deps.ThumbCache != nil {
		if n, err := us.w.deps.ThumbCache.SizeBytes(); err == nil {
			thumbBytes = n
		}
	}
	us.thumbCacheMB.Set(formatMB(thumbBytes))

	if us.w.deps.SubCacheDir != "" {
		subBytes = dirSizeBytes(us.w.deps.SubCacheDir)
	}
	us.subCacheMB.Set(formatMB(subBytes))

	if us.w.deps.Library != nil && us.w.deps.Library.Artwork != nil {
		if n, err := us.w.deps.Library.Artwork.SizeBytes(); err == nil {
			artworkBytes = n
		}
	} else if us.w.deps.ArtworkCacheDir != "" {
		artworkBytes = dirSizeBytes(us.w.deps.ArtworkCacheDir)
	}
	us.artworkCacheMB.Set(formatMB(artworkBytes))

	for _, dir := range us.w.pluginTempDirs() {
		pluginTempBytes += dirSizeBytes(dir)
	}
	us.pluginTempCacheMB.Set(formatMB(pluginTempBytes))
	segmentBytes := player.StreamDiskCache(us.w.deps.Config).Bytes()
	us.segmentMB.Set(formatMB(segmentBytes))
	us.totalCacheMB.Set(formatMB(segmentBytes + thumbBytes + subBytes + artworkBytes + pluginTempBytes))

	if !isMobileSettings() {
		if path, err := exec.LookPath("beeplayer-cli"); err == nil {
			us.cliPath.Set(path)
			us.cliStatus.Set(i18n.Tf("settings.utilities.cliInstalledAt", map[string]any{"path": path}))
		} else {
			us.cliPath.Set("")
			us.cliStatus.Set(i18n.T("settings.utilities.cliNotInPath"))
		}
	} else {
		us.cliPath.Set("")
		us.cliStatus.Set("")
	}
}

func (w *SettingsWindow) pluginTempDirs() []string {
	seen := make(map[string]struct{}, 2)
	var dirs []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}
	if w.deps.PluginsDir != "" {
		add(filepath.Join(w.deps.PluginsDir, ".tmp"))
	}
	if w.deps.PluginTempDir != "" {
		add(w.deps.PluginTempDir)
	}
	return dirs
}

func (w *SettingsWindow) clearArtworkCache() error {
	if w.deps.Library != nil && w.deps.Library.Artwork != nil {
		return w.deps.Library.Artwork.Clear()
	}
	if w.deps.ArtworkCacheDir != "" {
		return clearDirectoryContents(w.deps.ArtworkCacheDir)
	}
	return nil
}

func (w *SettingsWindow) clearPluginTempCache() error {
	return clearPluginTempDirs(w.pluginTempDirs()...)
}

func (w *SettingsWindow) clearAllCaches() error {
	var errs []error
	if err := w.clearArtworkCache(); err != nil {
		errs = append(errs, err)
	}
	if w.deps.ThumbCache != nil {
		if err := w.deps.ThumbCache.Clear(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := clearDirectoryContents(w.deps.SubCacheDir); err != nil {
		errs = append(errs, err)
	}
	if err := w.clearPluginTempCache(); err != nil {
		errs = append(errs, err)
	}
	if err := player.StreamDiskCache(w.deps.Config).Clear(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// clearPluginTempDirs clears cached files inside per-plugin temp directories
// while keeping each plugin's root directory intact so open os.Root sandboxes stay valid.
func clearPluginTempDirs(dirs ...string) error {
	var errs []error
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, e := range entries {
			target := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if err := clearDirectoryContents(target); err != nil {
					errs = append(errs, err)
				}
				continue
			}
			if err := os.RemoveAll(target); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func formatMB(n int64) string {
	return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
}

func dirSizeBytes(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, e := d.Info(); e == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func clearDirectoryContents(dir string) error {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
