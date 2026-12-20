package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func (a *Application) handleCommand(c *player.Core, cmd string) bool {
	if c == nil {
		return false
	}
	if handled, err := c.PerformIINAPlaybackCommand(cmd); handled {
		a.performCommand(cmd, err)
		return err == nil
	}
	switch cmd {
	case "open-file":
		if a.Actions.OpenFileDialog != nil {
			a.Actions.OpenFileDialog(false)
		}
	case "open-url":
		if a.Actions.OpenURLWindow != nil {
			a.Actions.OpenURLWindow(false)
		}
	case "toggle-music-mode":
		if a.Actions.ToggleMusicMode != nil {
			a.Actions.ToggleMusicMode(c)
		}
	case "toggle-pip":
		if a.Actions.TogglePIP != nil {
			a.Actions.TogglePIP(c)
		} else if c.Input.PIP != nil {
			c.Input.PIP()
		}
	case "toggle-fullscreen":
		if a.Actions.ToggleFullScreen != nil {
			a.Actions.ToggleFullScreen(c)
		}
	case "video-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarVideo)
		}
	case "audio-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarAudio)
		}
	case "sub-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarSubtitles)
		}
	case "playlist-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarPlaylist)
		}
	case "transcript-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarTranscript)
		}
	case "chapter-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarChapters)
		}
	case "plugin-panel":
		if a.Actions.ToggleSidebar != nil {
			a.Actions.ToggleSidebar(c, beeui.SidebarPlugins)
		}
	case "open-settings":
		if a.Actions.OpenSettingsWindow != nil {
			a.Actions.OpenSettingsWindow("")
		}
	case "show-inspector":
		if a.Actions.OpenInspectorWindow != nil {
			a.Actions.OpenInspectorWindow()
		}
	case "show-history":
		if a.Actions.OpenHistoryWindow != nil {
			a.Actions.OpenHistoryWindow()
		}
	case "show-log":
		if a.Actions.OpenLogWindow != nil {
			a.Actions.OpenLogWindow()
		}
	case "bigger-window":
		if c.Input.WindowScale != nil {
			c.Input.WindowScale(1.1)
		}
	case "smaller-window":
		if c.Input.WindowScale != nil {
			c.Input.WindowScale(1 / 1.1)
		}
	case "fit-to-screen":
		if s := a.Sessions[c.ID]; s != nil {
			if w := s.Main.Window(); w != nil && !w.IsDestroyed() && !w.IsFullScreen() {
				area := mygo.Screen.DisplayMatching(w.Bounds()).WorkArea
				snap := c.Info.Snapshot()
				videoW, videoH := snap.DisplayWidth, snap.DisplayHeight
				if videoW <= 0 || videoH <= 0 {
					videoW, videoH = snap.VideoWidth, snap.VideoHeight
				}
				if area.Width > 0 && area.Height > 0 && videoW > 0 && videoH > 0 {
					scale := min(float64(area.Width)/float64(videoW), float64(area.Height)/float64(videoH))
					width, height := int(float64(videoW)*scale), int(float64(videoH)*scale)
					w.SetBounds(mygo.Rectangle{X: area.X + (area.Width-width)/2, Y: area.Y + (area.Height-height)/2, Width: width, Height: height})
				}
			}
		}
	case "save-playlist":
		if a.Actions.SavePlaylistDialog != nil {
			a.Actions.SavePlaylistDialog(c)
		}
	case "delete-current-file":
		if a.Actions.DeleteCurrentFile != nil {
			a.Actions.DeleteCurrentFile(c)
		}
	case "delete-current-file-hard":
		a.performCommand(cmd, c.DeleteCurrentMedia(os.Remove))
	case "find-online-subs":
		if a.Actions.ShowOnlineSubChooser != nil {
			a.Actions.ShowOnlineSubChooser(c)
		}
	case "save-downloaded-sub":
		if a.uiReady {
			path, err := c.DownloadedSubtitlePath()
			if err == nil {
				_, err = mygo.Dialog.SaveCopy(path, filepath.Base(path))
			}
			a.performCommand(cmd, err)
		}
	case "show-current-file-in-finder":
		if path := c.CurrentLocalMediaPath(); path != "" && a.Actions.ShowExternalFile != nil {
			a.Actions.ShowExternalFile(path)
		}
	case "toggle-ontop":
		if a.uiReady {
			a.session(c).Main.ToggleOnTop()
		}
	case "interactive-crop":
		if a.Actions.EnterInteractiveCrop != nil {
			a.Actions.EnterInteractiveCrop(c)
		}
	case "screenshot":
		a.performCommand(cmd, c.Screenshot(a.Config.Bool(config.KeyScreenshotIncludeSubtitle)))
	case "live-text":
		_ = a.Config.Set(config.KeyEnableLiveText, !a.Config.Bool(config.KeyEnableLiveText))
	default:
		return false
	}
	return true
}

func (a *Application) performCommand(command string, err error) {
	if err == nil {
		return
	}
	logger.Default().Logf(logger.General, logger.LevelWarning, "%s: %v", command, err)
	if a.uiReady {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{
			Type: mygo.MessageError, Title: "BeePlayer",
			Message: i18n.Tf("app.error.commandFailed", map[string]any{"error": err.Error()}),
		})
	}
}

func (a *Application) showOnlineSubtitleChooser(c *player.Core) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if err := a.prepareSubtitleProvider(ctx); err != nil {
			mygo.RunOnMain(func() { a.performCommand("find-online-subs", err) })
			return
		}
		candidates, err := c.SearchOnlineSubtitles(ctx)
		if err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "subtitle search: %v", err)
			return
		}
		if len(candidates) == 0 {
			return
		}
		mygo.RunOnMain(func() {
			a.showSubtitleCandidates(c, candidates)
		})
	}()
}

func (a *Application) prepareSubtitleProvider(ctx context.Context) error {
	provider, _ := a.Subtitles.Get(a.Config.String(config.KeyOnlineSubProvider))
	switch p := provider.(type) {
	case *subtitle.AssrtProvider:
		token, err := a.Secrets.Get("assrt.token")
		if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return err
		}
		value := strings.TrimSpace(string(token))
		if value == "" {
			value = a.Config.String(config.KeyAssrtToken)
		}
		if value == "" {
			value = os.Getenv("ASSRT_API_TOKEN")
		}
		p.SetToken(value)
	case *subtitle.OpenSubProvider:
		if username := a.Config.String(config.KeyOpenSubUsername); username != "" && !p.LoggedIn() {
			password, err := a.Secrets.Get("opensubtitles.password")
			if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
				return err
			}
			if len(password) > 0 {
				return p.Login(ctx, username, string(password))
			}
		}
	}
	return nil
}
