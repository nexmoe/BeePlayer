package settings

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// UtilitiesPageState tracks live cache sizes, CLI status, and utility feedback
// shared by Storage, Library, and Advanced settings pages.
type UtilitiesPageState struct {
	w              *SettingsWindow
	thumbCacheMB   *ui.Signal[string]
	subCacheMB     *ui.Signal[string]
	artworkCacheMB *ui.Signal[string]
	cliPath        *ui.Signal[string]
	cliStatus      *ui.Signal[string]
	statusMsg      *ui.Signal[string]
	statusIsErr    *ui.Signal[bool]
}

func newUtilitiesPageState(w *SettingsWindow) *UtilitiesPageState {
	us := &UtilitiesPageState{
		w:              w,
		thumbCacheMB:   ui.NewSignal("0.00 MB"),
		subCacheMB:     ui.NewSignal("0.00 MB"),
		artworkCacheMB: ui.NewSignal("0.00 MB"),
		cliPath:        ui.NewSignal(""),
		cliStatus:      ui.NewSignal(i18n.T("settings.utilities.cliNotInPath")),
		statusMsg:      ui.NewSignal(""),
		statusIsErr:    ui.NewSignal(false),
	}
	us.RefreshStats()
	return us
}

func (us *UtilitiesPageState) setStatus(msg string, isErr bool) {
	us.statusIsErr.Set(isErr)
	us.statusMsg.Set(msg)
}

// RefreshStats recomputes thumbnail cache MB, subtitle cache MB, artwork cache MB,
// and beeplayer-cli PATH status.
func (us *UtilitiesPageState) RefreshStats() {
	if us.w.deps.ThumbCache != nil {
		if n, err := us.w.deps.ThumbCache.SizeBytes(); err == nil {
			us.thumbCacheMB.Set(formatMB(n))
		}
	}
	if us.w.deps.SubCacheDir != "" {
		us.subCacheMB.Set(formatMB(dirSizeBytes(us.w.deps.SubCacheDir)))
	}
	if us.w.deps.Library != nil && us.w.deps.Library.Artwork != nil {
		if n, err := us.w.deps.Library.Artwork.SizeBytes(); err == nil {
			us.artworkCacheMB.Set(formatMB(n))
		}
	} else if us.w.deps.ArtworkCacheDir != "" {
		us.artworkCacheMB.Set(formatMB(dirSizeBytes(us.w.deps.ArtworkCacheDir)))
	} else {
		us.artworkCacheMB.Set("0.00 MB")
	}
	if path, err := exec.LookPath("beeplayer-cli"); err == nil {
		us.cliPath.Set(path)
		us.cliStatus.Set(i18n.Tf("settings.utilities.cliInstalledAt", map[string]any{"path": path}))
	} else {
		us.cliPath.Set("")
		us.cliStatus.Set(i18n.T("settings.utilities.cliNotInPath"))
	}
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
