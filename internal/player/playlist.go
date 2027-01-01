package player

import (
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"os"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func (c *Core) PlayPlaylistIndex(i int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	c.flushCurrentPlaylistProgress(false)
	c.saveResumePosition()
	return c.MPV.SetInt("playlist-pos", int64(i))
}
func (c *Core) PlaylistNext() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	c.flushCurrentPlaylistProgress(false)
	c.saveResumePosition()
	return c.MPV.PlaylistNext()
}
func (c *Core) PlaylistPrev() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	c.flushCurrentPlaylistProgress(false)
	c.saveResumePosition()
	return c.MPV.PlaylistPrev()
}
func (c *Core) AppendToPlaylist(paths ...string) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	c.behavior.openMu.Lock()
	if c.behavior.manual == nil {
		c.behavior.manual = make(map[string]bool)
	}
	for _, p := range paths {
		if err := c.MPV.Command("loadfile", p, "append"); err != nil {
			c.behavior.openMu.Unlock()
			return err
		}
		c.behavior.manual[mediaIdentity(p)] = true
	}
	c.behavior.openMu.Unlock()
	if c.Info.published().Shuffle {
		_ = c.setPlaylistShuffle(true)
	}
	c.osd(model.OSDAddToPlaylist, strconv.Itoa(len(paths)))
	return nil
}
func (c *Core) RemovePlaylistItem(i int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.PlaylistRemove(i)
}
func (c *Core) MovePlaylistItem(a, b int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.PlaylistMove(a, b)
}
func (c *Core) ClearPlaylist() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.PlaylistClear(); err != nil {
		return err
	}
	c.osd(model.OSDClearPlaylist, "")
	return nil
}
func (c *Core) PlayChapter(i int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.SetInt("chapter", int64(i)); err != nil {
		return err
	}
	c.osd(model.OSDChapter, strconv.Itoa(i))
	return nil
}
func (c *Core) NextChapter() error { return c.PlayChapter(c.Info.published().CurrentChapterIndex + 1) }
func (c *Core) PrevChapter() error { return c.PlayChapter(c.Info.published().CurrentChapterIndex - 1) }

func (c *Core) ToggleShuffle() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	on := !c.Info.published().Shuffle
	if err := c.setPlaylistShuffle(on); err != nil {
		return err
	}
	notice, state := model.OSDShuffleOff, i18n.T("common.off")
	if on {
		notice, state = model.OSDShuffleOn, i18n.T("common.on")
	}
	c.osd(notice, i18n.Tf("osd.shuffle", map[string]any{"state": state}))
	return nil
}
func (c *Core) setPlaylistShuffle(on bool) error {
	c.behavior.shuffleMu.Lock()
	defer c.behavior.shuffleMu.Unlock()
	count, err := c.MPV.GetInt("playlist-count")
	if err != nil {
		return err
	}
	currentlyOn := c.Info.published().Shuffle
	if currentlyOn == on && (!on || c.behavior.shuffleCount == count) {
		return nil
	}
	if on {
		// Preserve mpv's original-order baseline when a shuffled list grows.
		if currentlyOn {
			if err := c.MPV.Command("playlist-unshuffle"); err != nil {
				return err
			}
		}
		pos, _ := c.MPV.GetInt("playlist-pos")
		if err := c.MPV.Command("playlist-shuffle"); err != nil {
			return err
		}
		// Start a new shuffled list with the explicitly opened item.
		if newPos, err := c.MPV.GetInt("playlist-pos"); pos == 0 && err == nil && newPos > 0 {
			_ = c.MovePlaylistItem(int(newPos), 0)
		}
	} else if err := c.MPV.Command("playlist-unshuffle"); err != nil {
		return err
	}
	c.behavior.shuffleCount = count
	c.Info.updateScalars(true, func(s *Snapshot) { s.Shuffle = on })
	return nil
}

func (c *Core) SavePlaylist(path string) error {
	if path == "" {
		return fmt.Errorf("empty playlist path")
	}
	items := c.Info.published().Playlist
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, v := range items {
		if strings.ContainsAny(v.Filename, "\r\n") {
			return fmt.Errorf("invalid playlist filename")
		}
		b.WriteString(v.Filename)
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0600)
}
