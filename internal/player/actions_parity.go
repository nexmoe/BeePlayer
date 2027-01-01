package player

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// HandleBindingCommand dispatches a key binding through the player and, for window
// and application commands, the action handler supplied by the app.
func (c *Core) HandleBindingCommand(command string) bool {
	if handled, err := c.PerformPlaybackCommand(command); handled {
		return err == nil
	}
	if c.Input.AppCommand != nil && c.Input.AppCommand(command) {
		return true
	}
	if command == "toggle-pip" && c.Input.PIP != nil {
		c.Input.PIP()
		return true
	}
	return false
}

// PerformPlaybackCommand runs the commands that can work without a window.
func (c *Core) PerformPlaybackCommand(command string) (bool, error) {
	switch command {
	case "reset-speed":
		return true, c.ResetSpeed()
	case "ab-loop":
		return true, c.ABLoop()
	case "toggle-pause":
		return true, c.TogglePause()
	case "flip", "toggle-flip":
		return true, c.ToggleFlipVertical()
	case "mirror", "toggle-mirror":
		return true, c.ToggleFlipHorizontal()
	case "reset-current-sub-delay":
		sn := c.Info.Snapshot()
		if sn.SID <= 0 && sn.SecondSID > 0 {
			return true, c.setDouble("secondary-sub-delay", 0, model.OSDSubDelay)
		}
		return true, c.SetSubDelay(0)
	default:
		return false, nil
	}
}

// CurrentLocalMediaPath returns the filesystem path to the current media.
func (c *Core) CurrentLocalMediaPath() string {
	raw := c.Info.Snapshot().CurrentURL
	if c.MPV != nil {
		if path, err := c.MPV.GetString("path"); err == nil && path != "" {
			raw = path
		}
	}
	return localPath(raw)
}

// DeleteCurrentMedia applies the requested removal (trash or permanent) to the
// current local file, then removes the corresponding playlist entry.
func (c *Core) DeleteCurrentMedia(remove func(string) error) error {
	path := c.CurrentLocalMediaPath()
	if path == "" {
		return errors.New("no local media file is playing")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return errors.New("current media is not a regular file")
	}
	if err := c.requireMPV(); err != nil {
		return err
	}
	index, err := c.MPV.GetInt("playlist-pos")
	if err != nil || index < 0 {
		return errors.New("no current playlist entry")
	}
	if err := remove(path); err != nil {
		return err
	}
	// End-of-file may have advanced the playlist during filesystem I/O.
	// Remove the original entry only if it still occupies the same index.
	if filename, _ := c.MPV.GetString("playlist/" + strconv.Itoa(int(index)) + "/filename"); localPath(filename) == path {
		return c.RemovePlaylistItem(int(index))
	}
	return nil
}

// DownloadedSubtitlePath identifies the selected subtitle downloaded into a
// download directory used by the subtitle chooser or player.
func (c *Core) DownloadedSubtitlePath() (string, error) {
	sn := c.Info.Snapshot()
	selected := sn.SID
	if selected <= 0 {
		selected = sn.SecondSID
	}
	for _, track := range sn.SubTracks {
		if track.ID != selected || !track.External || track.ExternalFilename == "" {
			continue
		}
		path := filepath.Clean(track.ExternalFilename)
		c.lifecycleMu.Lock()
		source := c.convertedSubtitles[filepath.Dir(mediaIdentity(path))]
		c.lifecycleMu.Unlock()
		if source != "" {
			path = source
		}
		if root, err := filepath.EvalSymlinks(c.onlineSubtitleCacheDir()); err == nil {
			if actual, err := filepath.EvalSymlinks(path); err == nil {
				rel, err := filepath.Rel(root, actual)
				if info, statErr := os.Lstat(actual); err == nil && statErr == nil && filepath.IsLocal(rel) && info.Mode().IsRegular() {
					return actual, nil
				}
			}
		}
		dir := filepath.Dir(path)
		folder := filepath.Base(dir)
		if folder != "beeplayer-subtitles" && !strings.HasPrefix(folder, "beeplayer-subtitles-") {
			continue
		}
		root, rootErr := filepath.EvalSymlinks(os.TempDir())
		actualDir, dirErr := filepath.EvalSymlinks(dir)
		info, err := os.Lstat(path)
		if rootErr == nil && dirErr == nil && actualDir == filepath.Join(root, folder) && err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", errors.New("select a downloaded subtitle before saving")
}
