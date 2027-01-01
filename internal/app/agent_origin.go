package app

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
)

func (a *Application) openAgentOrigin(origin harness.ThreadOrigin, mediaKey string) error {
	unavailable := i18n.T("sidebar.agent.history.originUnavailable")
	if a.closing.Load() {
		return errors.New(unavailable)
	}
	if !agentpane.IsVideoHistoryOrigin(origin, mediaKey) {
		if a.WelcomeWindow == nil {
			return errors.New(unavailable)
		}
		a.mediaLinkRevision.Add(1)
		a.showWelcome()
		return a.WelcomeWindow.OpenAgentOrigin(origin)
	}
	if mediaKey != "" {
		for _, core := range a.Players.All() {
			snapshot := core.Info.Snapshot()
			if snapshot.State != model.StateIdle && snapshot.State < model.StateStopping &&
				snapshot.CurrentURL != "" && agent.MediaKeyForSnapshot(snapshot) == mediaKey {
				a.Players.SetActive(core)
				if session := a.embeddedSession(); session != nil && session.Core == core {
					a.showWelcome()
					a.WelcomeWindow.RestorePlayer()
					core.Info.Update(func(s *player.Snapshot) { s.InMiniPlayer = false })
				} else {
					if !platform.IsSingleWindow() && snapshot.InMiniPlayer && a.Actions.ToggleMusicMode != nil {
						a.Actions.ToggleMusicMode(core)
					}
					a.presentOpenSession(core)
				}
				return nil
			}
		}
	}
	if location := a.agentHistoryPlaybackLocation(mediaKey); location != "" {
		a.playWelcomeURL(location)
		return nil
	}
	return errors.New(i18n.T("sidebar.agent.history.videoUnavailable"))
}

func (a *Application) agentHistoryPlaybackLocation(mediaKey string) string {
	if mediaKey == "" {
		return ""
	}
	if local := agentHistoryLocalVideo(mediaKey); local != "" {
		return local
	}
	if a.History != nil {
		for _, entry := range a.History.Entries() {
			u, err := url.Parse(entry.URL)
			if err != nil || (historyProgressKey(u, entry.URL) != mediaKey && agent.MediaKeyForURL(entry.URL) != mediaKey) {
				continue
			}
			switch u.Scheme {
			case "beeplayer-file", "beeplayer-vfs":
				return entry.URL
			case "http", "https", "rtsp":
				if u.Host != "" {
					return entry.URL
				}
			default:
				if local := agentHistoryLocalVideo(entry.URL); local != "" {
					return local
				}
			}
		}
	}
	if db, ctx, ok := (welcomeBridge{app: a}).db(); ok {
		if file, err := db.GetMediaFile(ctx, mediaKey); err == nil {
			return filePlayURL(file)
		}
	}
	return ""
}

func agentHistoryLocalVideo(location string) string {
	path, local := model.NormalizeFilePath(location)
	if local && filepath.IsAbs(path) && isPlayableLocalMediaFile(path) {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}
