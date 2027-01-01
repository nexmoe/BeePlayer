package player

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const preparedOnlineSubtitleIndex = "prepared.json"

type cachedOnlineSubtitleChoice struct {
	File     string `json:"file"`
	Language string `json:"language,omitempty"`
}

// Keep the selection index inside the subtitle cache so clearing the cache
// removes both the files and their playback associations.
func onlineSubtitleSelectionDir(media onlineSubtitleMedia) string {
	if media.url == "" {
		return ""
	}
	version := media.remoteVersion()
	if path := localPath(media.url); path != "" {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
		version = fmt.Sprintf("%s\x00%d:%d", mediaIdentity(path), info.Size(), info.ModTime().UnixNano())
	}
	key := sha256.Sum256([]byte(version))
	return filepath.Join("selections-v1", hex.EncodeToString(key[:16]))
}

func isOnlineSubtitleCachePath(path string) bool {
	if !filepath.IsLocal(path) || path != filepath.Clean(path) {
		return false
	}
	parts := strings.Split(path, string(filepath.Separator))
	if len(parts) != 3 || strings.HasPrefix(parts[2], ".") {
		return false
	}
	for _, dir := range parts[:2] {
		if _, err := hex.DecodeString(dir); len(dir) != 32 || err != nil {
			return false
		}
	}
	return true
}

func (c *Core) rememberCachedOnlineSubtitle(snap Snapshot, kind model.TrackType, track model.Track) error {
	if snap.Live {
		return nil
	}
	dir := onlineSubtitleSelectionDir(onlineSubtitleMediaIn(&snap))
	if dir == "" {
		return nil
	}
	cache := mediaIdentity(c.onlineSubtitleCacheDir())
	index := filepath.Join(cache, dir, string(kind)+".json")
	if track.External && track.ExternalFilename != "" {
		path := mediaIdentity(track.ExternalFilename)
		c.lifecycleMu.Lock()
		source := c.convertedSubtitles[filepath.Dir(path)]
		c.lifecycleMu.Unlock()
		if source != "" {
			path = source
		}
		if relative, err := filepath.Rel(cache, path); err == nil && isOnlineSubtitleCachePath(relative) {
			return writeCachedOnlineSubtitleChoice(index, relative, track.Lang)
		}
	}
	// Turning the slot off or choosing an embedded or local subtitle cancels
	// the online restoration for this video and slot.
	if err := os.Remove(index); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeCachedOnlineSubtitleChoice(index, relative, language string) error {
	data, err := json.Marshal(cachedOnlineSubtitleChoice{File: filepath.ToSlash(relative), Language: language})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(index), 0700); err != nil {
		return err
	}
	return writeOnlineSubtitleCacheFile(index, data)
}

func readCachedOnlineSubtitle(root *os.Root, index string) (cachedOnlineSubtitleChoice, bool) {
	var choice cachedOnlineSubtitleChoice
	file, err := root.Open(index)
	if err != nil {
		return choice, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return choice, false
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &choice) != nil {
		return choice, false
	}
	choice.File = filepath.FromSlash(choice.File)
	if !isOnlineSubtitleCachePath(choice.File) {
		return choice, false
	}
	content, err := root.Open(choice.File)
	if err != nil {
		return choice, false
	}
	defer content.Close()
	const limit = 8 << 20
	info, err = content.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return choice, false
	}
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(content, limit+1))
	return choice, err == nil && size > 0 && size <= limit &&
		hex.EncodeToString(digest.Sum(nil)[:16]) == filepath.Base(filepath.Dir(choice.File))
}

func (c *Core) restoreCachedOnlineSubtitles(media onlineSubtitleMedia, loadedPath string, snap *Snapshot) {
	if snap.Live {
		return
	}
	dir := onlineSubtitleSelectionDir(media)
	if dir == "" {
		return
	}
	cache := c.onlineSubtitleCacheDir()
	root, err := os.OpenRoot(cache)
	if err != nil {
		return
	}
	defer root.Close()
	primary, hasPrimary := readCachedOnlineSubtitle(root, filepath.Join(dir, string(model.TrackSub)+".json"))
	secondary, hasSecondary := readCachedOnlineSubtitle(root, filepath.Join(dir, string(model.TrackSecondSub)+".json"))
	prepared, hasPrepared := readCachedOnlineSubtitle(root, filepath.Join(dir, preparedOnlineSubtitleIndex))
	if !hasPrimary && !hasSecondary && !hasPrepared {
		return
	}

	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	// This runs on FileLoaded, before CurrentURL and the next generation
	// are published. Check the path from the event and reject a racing open.
	loadedMediaMatches := func() bool {
		now := c.Info.published()
		if now.PlaybackGeneration != snap.PlaybackGeneration || now.SourceRevision != snap.SourceRevision || now.CurrentURL != snap.CurrentURL {
			return false
		}
		path := c.currentTrackedPlaylistKey()
		if path == "" {
			path, _ = c.MPV.GetString("path")
		}
		return path != "" && mediaIdentity(path) == mediaIdentity(loadedPath)
	}
	if !loadedMediaMatches() {
		return
	}
	c.subMemory.mu.Lock()
	primaryUnchanged := c.subMemory.manualPrimary != media.generation
	secondaryUnchanged := c.subMemory.manualSecondary != media.generation
	c.subMemory.mu.Unlock()
	attach := func(choice cachedOnlineSubtitleChoice, name, other, visible string) bool {
		path := filepath.Join(cache, choice.File)
		id, added, err := c.ensureOnlineSubtitleTrack(path, filepath.Base(choice.File), choice.Language)
		if err != nil {
			return false
		}
		if !loadedMediaMatches() || c.selectSubtitleTrackLocked(name, other, visible, id) != nil {
			c.removeUncommittedOnlineSubtitle(path, id, added)
			return false
		}
		selected, err := c.MPV.GetInt(name)
		return err == nil && selected == int64(id)
	}
	primaryRestored := hasPrimary && primaryUnchanged && attach(primary, "sid", "secondary-sid", "sub-visibility")
	secondaryRestored := hasSecondary && secondaryUnchanged && (!primaryRestored || secondary.File != primary.File) &&
		attach(secondary, "secondary-sid", "sid", "secondary-sub-visibility")
	if primaryRestored || secondaryRestored {
		c.subMemory.mu.Lock()
		if primaryRestored {
			c.subMemory.manualPrimary = media.generation
		}
		if secondaryRestored {
			c.subMemory.manualSecondary = media.generation
		}
		c.subMemory.mu.Unlock()
	} else if hasPrepared {
		if id, _, err := c.attachPreparedOnlineSubtitle(filepath.Join(cache, prepared.File), prepared.Language); err == nil {
			c.markPreparedOnlineSubtitle(media.generation, id)
		}
	}
}

func (c *Core) offerPreparedOnlineSubtitle(ctx context.Context, entry onlineSubtitleCandidate, file subtitle.ValidatedSubtitle, location string) (subtitle.AppliedSubtitle, error) {
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	if err := ctx.Err(); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if !c.onlineSubtitleMPVMatches(entry.media) || !c.deps.Config.Bool(config.KeyAutoSearchOnlineSub) {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleMediaChanged
	}
	if _, _, err := c.onlineSubtitleCandidate(entry.candidate.Handle); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	cache := mediaIdentity(c.onlineSubtitleCacheDir())
	relative, err := filepath.Rel(cache, mediaIdentity(location))
	directory := onlineSubtitleSelectionDir(entry.media)
	if err != nil || directory == "" || !isOnlineSubtitleCachePath(relative) {
		return subtitle.AppliedSubtitle{}, errors.New("subtitle could not be associated with the current video")
	}
	// Save the association before publishing a track. Closing this player
	// immediately after the track appears must still allow offline reuse.
	if err := writeCachedOnlineSubtitleChoice(filepath.Join(cache, directory, preparedOnlineSubtitleIndex), relative, file.Language); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if err := ctx.Err(); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if !c.onlineSubtitleMPVMatches(entry.media) {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleMediaChanged
	}
	id, added, err := c.attachPreparedOnlineSubtitle(location, file.Language)
	if err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	committed := false
	defer func() {
		if !committed {
			c.removeUncommittedOnlineSubtitle(location, id, added)
		}
	}()
	if err := ctx.Err(); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if !c.onlineSubtitleMPVMatches(entry.media) {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleMediaChanged
	}
	if _, _, err := c.onlineSubtitleCandidate(entry.candidate.Handle); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	committed = true
	c.markPreparedOnlineSubtitle(entry.media.generation, id)
	c.propertyChanged("track-list", nil)
	c.syncTrackSelection()
	return subtitle.AppliedSubtitle{Handle: entry.candidate.Handle, Path: location, Language: file.Language, TrackID: id}, nil
}

// An inactive download is attached only when no embedded or external track
// exists. Keep both slots off if mpv's automatic track choice selects it.
func (c *Core) attachPreparedOnlineSubtitle(path, language string) (int, bool, error) {
	tracks, err := c.onlineSubtitleTracks()
	if err != nil {
		return 0, false, err
	}
	if len(tracks) > 0 {
		return 0, false, ErrOnlineSubtitleTrackChanged
	}
	id, added, err := c.ensureOnlineSubtitleTrack(path, filepath.Base(path), language)
	if err != nil {
		return 0, added, err
	}
	for _, slot := range []string{"sid", "secondary-sid"} {
		if selected, _ := c.MPV.GetInt(slot); selected == int64(id) {
			if err := c.MPV.SetString(slot, "no"); err != nil {
				c.removeUncommittedOnlineSubtitle(path, id, added)
				return 0, added, err
			}
		}
	}
	return id, added, nil
}

func (c *Core) markPreparedOnlineSubtitle(generation uint64, id int) {
	c.subMemory.mu.Lock()
	if c.subMemory.generation == generation {
		c.subMemory.preparedTrackID = id
	}
	c.subMemory.mu.Unlock()
}
