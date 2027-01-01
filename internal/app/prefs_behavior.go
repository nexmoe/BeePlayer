package app

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func (a *Application) bindThumbnailCacheLimit() {
	a.cachePrefOff = a.Config.Subscribe(config.KeyMaxThumbnailPreviewCacheSize, func(config.Key, any) {
		if err := a.ThumbnailCache.SetLimitMB(a.Config.Int(config.KeyMaxThumbnailPreviewCacheSize)); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "set thumbnail cache limit: %v", err)
		}
	})
}

func (u *UpdateController) bindPreferences() func() {
	applyChecks := func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.lastChecks = u.config.Bool(config.KeyAutoCheckUpdates)
		if updater.AutomaticChecks() != u.lastChecks {
			updater.SetAutomaticChecks(u.lastChecks)
		}
	}
	applyDownloads := func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.lastDownloads = u.config.Bool(config.KeyAutoDownloadUpdates)
		if updater.AutomaticDownloads() != u.lastDownloads {
			updater.SetAutomaticDownloads(u.lastDownloads)
		}
	}
	offChecks := u.config.Subscribe(config.KeyAutoCheckUpdates, func(config.Key, any) { applyChecks() })
	offDownloads := u.config.Subscribe(config.KeyAutoDownloadUpdates, func(config.Key, any) { applyDownloads() })
	offProxy := u.config.Subscribe(config.KeyHttpProxy, func(config.Key, any) { u.refreshHTTPClient() })
	mygo.Updater.SetPrereleases(false)
	applyChecks()
	applyDownloads()
	u.refreshHTTPClient()
	offNative := updater.OnChange(u.syncNativePreferences)
	return func() {
		offNative()
		offChecks()
		offDownloads()
		offProxy()
		if client := u.client.Load(); client != nil {
			client.CloseIdleConnections()
		}
	}
}

func (u *UpdateController) syncNativePreferences() {
	u.mu.Lock()
	checks, downloads := updater.AutomaticChecks(), updater.AutomaticDownloads()
	saveChecks := checks != u.lastChecks && u.config.Bool(config.KeyAutoCheckUpdates) == u.lastChecks
	saveDownloads := downloads != u.lastDownloads && u.config.Bool(config.KeyAutoDownloadUpdates) == u.lastDownloads
	u.mu.Unlock()

	// Store notifications can call back into the updater synchronously.
	if saveChecks {
		u.saveNativePreference(config.KeyAutoCheckUpdates, checks)
	}
	if saveDownloads {
		u.saveNativePreference(config.KeyAutoDownloadUpdates, downloads)
	}
}

func (u *UpdateController) saveNativePreference(key config.Key, value bool) {
	if err := u.config.Set(key, value); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "save software update preference %s: %v", key, err)
	}
}

func themeSourceForPref(pref config.Theme) mygo.ThemeSource {
	switch pref {
	case config.ThemeLight:
		return mygo.ThemeLight
	case config.ThemeSystem:
		return mygo.ThemeSystem
	default:
		return mygo.ThemeDark
	}
}

func (a *Application) bindTheme() {
	a.bindThemeWith(mygo.Theme.SetSource)
}

func (a *Application) bindThemeWith(setSource func(mygo.ThemeSource)) {
	apply := func() {
		pref := config.ThemeDark
		if a.Config != nil {
			pref = config.Theme(a.Config.Int(config.KeyThemeMaterial))
		}
		if setSource != nil {
			setSource(themeSourceForPref(pref))
		}
	}
	apply()
	if a.Config != nil {
		a.themePrefOff = a.Config.Subscribe(config.KeyThemeMaterial, func(config.Key, any) {
			apply()
		})
	}
}

func (a *Application) bindLanguage() {
	if choice := i18n.NormalizeChoice(a.Config.String(config.KeyAppLanguage)); choice != i18n.LangSystem {
		i18n.ApplyLocale(choice)
	}
	a.langPrefOff = a.Config.Subscribe(config.KeyAppLanguage, func(config.Key, any) {
		i18n.ApplyLocale(a.Config.String(config.KeyAppLanguage))
	})
	a.localeOff = mygo.App.OnLocaleChanged(func(string) {
		a.refreshLocalizedChrome()
	})
}

func (a *Application) refreshLocalizedChrome() {
	if a.Menu != nil {
		a.Menu.Refresh()
	}
	if a.SettingsWindow != nil {
		a.SettingsWindow.UpdateTitle()
	}
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.UpdateTitle()
		a.WelcomeWindow.Refresh()
	}
	if a.InspectorWindow != nil {
		a.InspectorWindow.UpdateTitle()
	}
	if a.VideoFilterWindow != nil {
		a.VideoFilterWindow.UpdateTitle()
	}
	if a.AudioFilterWindow != nil {
		a.AudioFilterWindow.UpdateTitle()
	}
	if a.HistoryWindow != nil {
		a.HistoryWindow.UpdateTitle()
	}
	if a.OpenURLWindow != nil {
		a.OpenURLWindow.UpdateTitle()
	}
	if a.SubChooseWindow != nil {
		a.SubChooseWindow.UpdateTitle()
	}
	if a.LogWindow != nil {
		a.LogWindow.UpdateTitle()
	}
	if a.AboutWindow != nil {
		a.AboutWindow.UpdateTitle()
	}
	if a.GuideWindow != nil {
		a.GuideWindow.UpdateTitle()
	}
	for _, sess := range a.Sessions {
		if sess != nil && sess.Mini != nil {
			sess.Mini.UpdateTitle()
		}
	}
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
		a.showSubtitleCandidates(c, candidates)
	})
}
