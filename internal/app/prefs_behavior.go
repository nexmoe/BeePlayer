package app

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/windows"
)

func (a *Application) bindThumbnailCacheLimit() {
	a.cachePrefOff = a.Config.Subscribe(config.KeyMaxThumbnailPreviewCacheSize, func(config.Key, any) {
		if err := a.ThumbnailCache.SetLimitMB(a.Config.Int(config.KeyMaxThumbnailPreviewCacheSize)); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "set thumbnail cache limit: %v", err)
		}
	})
}

func (a *Application) bindUpdateChannel() {
	apply := func() { mygo.Updater.SetPrereleases(a.Config.Bool(config.KeyReceiveBetaUpdate)) }
	a.updatePrefOff = a.Config.Subscribe(config.KeyReceiveBetaUpdate, func(config.Key, any) { apply() })
	apply()
}

func (a *Application) autoEnterMusicMode(c *player.Core, location string) {
	mygo.App.WhenReady(func() {
		s := c.Info.Snapshot()
		if s.CurrentURL == location && s.IsAudioOnly == model.MediaIsAudio && !s.InMiniPlayer &&
			(s.State == model.StatePlaying || s.State == model.StatePaused) && a.Config.Bool(config.KeyAutoSwitchToMusicMode) {
			a.Actions.ToggleMusicMode(c)
		}
	})
}

func (a *Application) showAutomaticSubtitleResults(ctx context.Context, c *player.Core, location string, candidates []subtitle.Candidate) {
	mygo.App.WhenReady(func() {
		if ctx.Err() != nil || !c.CanAutoSearchSubtitles(location) {
			return
		}
		a.SubChooseWindow = windows.NewSubChooseWindow(c, a.Subtitles, a.Config, "")
		a.SubChooseWindow.SetCandidates(candidates)
		a.SubChooseWindow.Show()
	})
}
