package player

import (
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/model"
	"os"
	"strconv"
	"strings"
)

func (c *Core) PlayPlaylistIndex(i int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.SetInt("playlist-pos", int64(i))
}
func (c *Core) PlaylistNext() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.PlaylistNext()
}
func (c *Core) PlaylistPrev() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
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
func (c *Core) NextChapter() error { return c.PlayChapter(c.Info.Snapshot().CurrentChapterIndex + 1) }
func (c *Core) PrevChapter() error { return c.PlayChapter(c.Info.Snapshot().CurrentChapterIndex - 1) }

func (c *Core) ToggleShuffle() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	s := c.Info.Snapshot()
	command := "playlist-shuffle"
	if s.Shuffle {
		command = "playlist-unshuffle"
	}
	if err := c.MPV.Command(command); err != nil {
		return err
	}
	c.Info.Update(func(v *Snapshot) { v.Shuffle = !s.Shuffle })
	c.osd(model.OSDCustom, "Shuffle: "+strconv.FormatBool(!s.Shuffle))
	return nil
}
func (c *Core) SavePlaylist(path string) error {
	if path == "" {
		return fmt.Errorf("empty playlist path")
	}
	items := c.Info.Snapshot().Playlist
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
