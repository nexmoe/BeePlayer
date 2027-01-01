package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
)

type welcomePlaybackCoreKey struct{}

func (a *Application) playWelcomeURL(raw string) {
	u, err := url.Parse(raw)
	tracked := err == nil && (u.Scheme == "beeplayer-file" || u.Scheme == "beeplayer-vfs")
	if !a.uiReady {
		if tracked {
			mediaWarning("open welcome playback", a.playWelcomeMedia(context.Background(), u))
		} else {
			a.openFiles([]string{raw}, false)
		}
		return
	}
	mygo.App.WhenReady(func() {
		if a.closing.Load() {
			return
		}
		location, _ := model.NormalizeFilePath(raw)
		if !tracked {
			if _, install := model.PluginPackagePath(location); install || isDroppedSubtitleFile(location) || strings.HasPrefix(location, "beeplayer://") || location == "" {
				a.performCommand("open welcome playback", a.openFilesWithResult([]string{raw}, false))
				return
			}
		}
		newWindow := !platform.IsTVOrBigScreen() && a.Config.Bool(config.KeyAlwaysOpenInNewWindow) && (!tracked || !platform.IsSingleWindow())
		if !tracked && newWindow && !a.Config.Bool(config.KeyGroupSimultaneousOpensInPlaylist) && !a.Config.Bool(config.KeyAllowDuplicatePlayers) {
			if existing := a.Players.PlayingURL(location); existing != nil {
				a.Players.SetActive(existing)
				a.presentOpenSession(existing)
				return
			}
		}
		core := a.selectPlaybackCore()
		if newWindow || core == nil || core.Info.State() >= model.StateShuttingDown {
			// The core-created handler presents new sessions.
			core = a.Players.NewPlayerCore()
		} else {
			session := a.session(core)
			if !platform.IsSingleWindow() && core.Info.Snapshot().InMiniPlayer {
				if win := session.Mini.Window(); win != nil && !win.IsDestroyed() {
					win.Hide()
				}
				core.Info.Update(func(s *player.Snapshot) { s.InMiniPlayer = false })
			}
			a.presentOpenSession(core)
		}
		a.prepareWelcomePlayback(a.session(core), func(ctx context.Context) error {
			if tracked {
				return a.playWelcomeMedia(ctx, u)
			}
			return a.playWelcomeLocation(ctx, core, raw)
		})
	})
}

func (a *Application) prepareWelcomePlayback(session *PlayerSession, load func(context.Context) error) {
	if a.closing.Load() {
		return
	}
	ctx, finish := session.Main.BeginPlaybackPreparation(func() { a.prepareWelcomePlayback(session, load) })
	ctx = context.WithValue(ctx, welcomePlaybackCoreKey{}, session.Core)
	go func() {
		err := load(ctx)
		if ctx.Err() != nil {
			return
		}
		mediaWarning("open welcome playback", err)
		mygo.App.WhenReady(func() { finish(err) })
	}()
}

func (a *Application) playWelcomeMedia(ctx context.Context, u *url.URL) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if u.Scheme == "beeplayer-file" {
		err = a.playIndexedURL(ctx, u)
	} else {
		ctx, err = a.catalogPlaybackContext(ctx, u)
		if err == nil {
			err = a.PlayVFS(ctx, u.Query().Get("source"), u.Query().Get("path"))
		}
	}
	if err == nil {
		return nil
	}
	if model.PlaybackSourcePinned(u) {
		return fmt.Errorf("%w: %w", model.ErrPlaybackSourceUnavailable, err)
	}
	return a.recoverHistoryPlayback(ctx, u, err)
}

func (a *Application) playWelcomeLocation(ctx context.Context, core *player.Core, location string) error {
	paths, _, _ := prepareOpenedPaths([]string{location})
	if len(paths) == 0 {
		return fs.ErrNotExist
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := core.Start(); err != nil {
		return err
	}
	return a.commitPlayback(ctx, func() error {
		if core.OpenURLs(paths) != len(paths) {
			return fmt.Errorf("could not open media beginning with %q", paths[0])
		}
		return nil
	})
}
