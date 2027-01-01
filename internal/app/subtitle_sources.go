package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/providerplugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func subtitleWorkAlias(idx *welcomeLibraryIndex, id, original string) string {
	if work := idx.works[id]; work != nil {
		for _, locale := range []string{"en-US", "en-GB", "en"} {
			if title := work.Translations[locale].Title; isLatinSubtitleTitle(title) {
				return title
			}
		}
	}
	return original
}

func (a *Application) resolveSubtitleEnglishTitle(ctx context.Context, query subtitle.SearchRequest) (string, int) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return "", 0
	}
	defer done()
	return lookupSubtitleEnglishTitle(ctx, &a.media.scrapers, a.scrapeLanguage(), query)
}

func lookupSubtitleEnglishTitle(ctx context.Context, scrapers *library.ScraperRegistry, locale string, query subtitle.SearchRequest) (string, int) {
	kind := "movie"
	if query.HasSeason || query.HasEpisode {
		kind = "series"
	}
	name := subtitleTitleKey(query.Title)
	if name == "" {
		return "", 0
	}
	for _, id := range []string{library.TMDBID, library.DoubanID, library.TVmazeID, library.BangumiID} {
		provider, ok := scrapers.Get(id)
		if !ok || !slices.Contains(provider.Kinds(), kind) || ctx.Err() != nil {
			continue
		}
		found, err := provider.Search(ctx, library.ScrapeQuery{Kind: kind, Title: query.Title, Year: query.Year, Language: locale})
		if err != nil {
			continue
		}
		var match library.ScrapeCandidate
		for _, candidate := range found {
			if candidate.ExternalID == "" || (query.Year > 0 && candidate.Year > 0 && candidate.Year != query.Year) ||
				(subtitleTitleKey(candidate.Title) != name && subtitleTitleKey(candidate.OriginalTitle) != name) {
				continue
			}
			if match.ExternalID != "" && candidate.ExternalID != match.ExternalID {
				match = library.ScrapeCandidate{}
				break
			}
			match = candidate
		}
		if match.ExternalID == "" {
			continue
		}
		if id == library.TMDBID {
			detail, err := provider.GetDetail(ctx, library.DetailRequest{Kind: kind, ExternalID: match.ExternalID, Language: "en-US"})
			if err == nil && subtitleTitleKey(detail.Title) != name && isLatinSubtitleTitle(detail.Title) {
				return detail.Title, match.Year
			}
		}
		for _, title := range []string{match.OriginalTitle, match.Title} {
			if subtitleTitleKey(title) != name && isLatinSubtitleTitle(title) {
				return title, match.Year
			}
		}
	}
	return "", 0
}

func subtitleTitleKey(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, model.NormalizeWorkTitle(title))
}

func isLatinSubtitleTitle(title string) bool {
	return strings.ContainsFunc(title, func(r rune) bool { return unicode.IsLetter(r) && unicode.Is(unicode.Latin, r) }) &&
		!strings.ContainsFunc(title, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) })
}

func (a *Application) providerSecret(key string) (string, error) {
	value, err := a.Secrets.Get(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", nil
	}
	return strings.TrimSpace(string(value)), err
}

func (a *Application) prepareOnlineSubtitleProvider(ctx context.Context, provider subtitle.Provider) error {
	switch p := provider.(type) {
	case *subtitle.AssrtProvider:
		token, err := a.providerSecret(providerplugin.SubtitleSecret(subtitle.AssrtID))
		if err != nil {
			return err
		}
		if token == "" {
			token = a.Config.String(config.KeyAssrtToken)
		}
		p.SetToken(token)
		if !p.LoggedIn() {
			return subtitle.ErrSourceNotConfigured
		}
	case *subtitle.OpenSubProvider:
		key, err := a.providerSecret(providerplugin.SubtitleSecret(subtitle.OpenSubID))
		if err != nil {
			return err
		}
		p.SetAPIKey(key)
		if key == "" {
			return subtitle.ErrSourceNotConfigured
		}
		if username := a.Config.String(config.KeyOpenSubUsername); username != "" && !p.LoggedIn() {
			password, err := a.providerSecret("opensubtitles.password")
			if err != nil {
				return err
			}
			if password != "" {
				return p.Login(ctx, username, password)
			}
		}
	case subtitle.APIKeyProvider:
		key, err := a.providerSecret(providerplugin.SubtitleSecret(p.ID()))
		if err != nil {
			return err
		}
		p.SetAPIKey(key)
		if !p.LoggedIn() {
			return subtitle.ErrSourceNotConfigured
		}
	}
	return nil
}

func (a *Application) subtitleSourceConfiguration(id string) settings.SubtitleSourceConfiguration {
	key := providerplugin.SubtitleSecret(id)
	state := settings.SubtitleSourceConfiguration{RequiresKey: key != "", Account: id == subtitle.OpenSubID}
	if key != "" {
		value, _ := a.providerSecret(key)
		state.KeySaved = value != "" || id == subtitle.AssrtID && a.Config.String(config.KeyAssrtToken) != ""
	}
	if state.Account {
		state.Username = a.Config.String(config.KeyOpenSubUsername)
		password, _ := a.providerSecret("opensubtitles.password")
		state.PasswordSaved = password != ""
	}
	return state
}

func (a *Application) configureOnlineSubtitleProvider(ctx context.Context, id string, draft settings.SubtitleSourceDraft) (err error) {
	defer func() {
		if err == nil {
			a.resetOnlineSubtitleSources(id)
		}
	}()
	provider, ok := a.Subtitles.Get(id)
	if !ok {
		return errors.New("subtitle source is unavailable")
	}
	keyName := providerplugin.SubtitleSecret(id)
	if keyName == "" {
		return nil
	}
	oldKey, err := a.providerSecret(keyName)
	if err != nil {
		return err
	}
	var oldPass string
	if id == subtitle.OpenSubID {
		if oldPass, err = a.providerSecret("opensubtitles.password"); err != nil {
			return err
		}
	}
	key := strings.TrimSpace(draft.Key)
	if key == "" {
		key = oldKey
		if key == "" && id == subtitle.AssrtID {
			key = a.Config.String(config.KeyAssrtToken)
		}
	}
	if key == "" {
		return subtitle.ErrSourceNotConfigured
	}
	username := strings.TrimSpace(draft.Username)
	password := draft.Password
	if password == "" && username == a.Config.String(config.KeyOpenSubUsername) {
		password = oldPass
	}
	switch p := provider.(type) {
	case *subtitle.OpenSubProvider:
		err = p.ValidateCredentials(ctx, key, username, password)
	case *subtitle.AssrtProvider:
		err = p.ValidateToken(ctx, key)
	case subtitle.APIKeyProvider:
		err = p.ValidateAPIKey(ctx, key)
	default:
		return errors.New("subtitle source does not support direct credential configuration")
	}
	if err != nil {
		// Upstream messages can contain the submitted credential.
		if errors.Is(err, subtitle.ErrSourceNotConfigured) {
			return err
		}
		var response *subtitle.HTTPError
		if errors.As(err, &response) {
			return &subtitle.HTTPError{Status: response.Status, RetryAfter: response.RetryAfter}
		}
		var assrt *subtitle.AssrtError
		if errors.As(err, &assrt) {
			switch assrt.Status {
			case 20001:
				return &subtitle.HTTPError{Status: http.StatusUnauthorized}
			case 30900:
				return &subtitle.HTTPError{Status: http.StatusTooManyRequests}
			}
		}
		return errors.New("could not validate subtitle source")
	}
	if err := a.Secrets.Set(keyName, []byte(key)); err != nil {
		return err
	}
	if id == subtitle.OpenSubID {
		if err := a.Secrets.Set("opensubtitles.password", []byte(password)); err != nil {
			return errors.Join(err, a.restoreSubtitleSecret(keyName, oldKey))
		}
		if err := a.Config.Set(config.KeyOpenSubUsername, username); err != nil {
			return errors.Join(err, a.restoreSubtitleSecret(keyName, oldKey), a.restoreSubtitleSecret("opensubtitles.password", oldPass))
		}
		if p, ok := provider.(*subtitle.OpenSubProvider); ok {
			p.ClearSession()
		}
	}
	return nil
}

func (a *Application) restoreSubtitleSecret(key, value string) error {
	if value != "" {
		return a.Secrets.Set(key, []byte(value))
	}
	err := a.Secrets.Delete(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return err
}

func (a *Application) clearOnlineSubtitleProvider(id string) (err error) {
	defer func() {
		if err == nil {
			a.resetOnlineSubtitleSources(id)
		}
	}()
	if name := providerplugin.SubtitleSecret(id); name != "" {
		if err := a.Secrets.Delete(name); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return err
		}
	}
	switch id {
	case subtitle.AssrtID:
		return a.Config.Set(config.KeyAssrtToken, nil)
	case subtitle.OpenSubID:
		if err := a.Secrets.Delete("opensubtitles.password"); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return err
		}
		if provider, ok := a.Subtitles.Get(id); ok {
			if p, ok := provider.(*subtitle.OpenSubProvider); ok {
				p.ClearSession()
			}
		}
		return a.Config.Set(config.KeyOpenSubUsername, nil)
	}
	return nil
}

func (a *Application) resetOnlineSubtitleSources(id string) {
	a.providers.Refresh(id)
	value, _ := a.subtitleSourceRevisions.LoadOrStore(id, &atomic.Uint64{})
	value.(*atomic.Uint64).Add(1)
	if a.Players != nil {
		for _, core := range a.Players.All() {
			core.ResetOnlineSubtitleSources(id)
		}
	}
}

func (a *Application) resetSubtitleProviderSettingsForPlugin(pluginID string) {
	if a.Subtitles == nil {
		return
	}
	for _, provider := range a.Subtitles.Providers() {
		if adapter, ok := provider.(subtitle.PluginProvider); ok && adapter.PluginID == pluginID {
			a.resetOnlineSubtitleSources(adapter.ID())
		}
	}
}

func (a *Application) subtitleSourceConfigurationRevisions() map[string]uint64 {
	revisions := make(map[string]uint64)
	a.subtitleSourceRevisions.Range(func(key, value any) bool {
		revisions[key.(string)] = value.(*atomic.Uint64).Load()
		return true
	})
	return revisions
}

func (a *Application) openOnlineSubtitleSettings(core *player.Core, id string, onReturn func([]string)) {
	s := a.session(core)
	if s == nil {
		a.showSettings(settings.PageSubtitles)
		if a.SettingsWindow != nil {
			a.SettingsWindow.OpenOnlineSubtitleSettings(id, nil)
		}
		return
	}
	welcome := a.WelcomeWindow
	embedded := welcome != nil && a.embeddedSession() == s && welcome.IsPlayerFullScreen()
	if embedded {
		welcome.MinimizePlayer()
	}
	a.showSettings(settings.PageSubtitles)
	if a.SettingsWindow == nil {
		return
	}
	before := a.subtitleSourceConfigurationRevisions()
	a.SettingsWindow.OpenOnlineSubtitleSettings(id, func() {
		if embedded && a.embeddedSession() == s {
			welcome.RestorePlayer()
		} else if win := s.Main.Window(); win != nil && !win.IsDestroyed() {
			win.Focus()
		}
		if onReturn != nil {
			var changed []string
			for providerID, revision := range a.subtitleSourceConfigurationRevisions() {
				if revision != before[providerID] {
					changed = append(changed, providerID)
				}
			}
			slices.Sort(changed)
			onReturn(changed)
		}
	})
}

func (a *Application) showAutomaticSubtitleSidebarResults(ctx context.Context, c *player.Core, location string, result subtitle.SearchResult) {
	mygo.App.WhenReady(func() {
		if ctx.Err() != nil || c.Info.Snapshot().CurrentURL != location {
			return
		}
		if s := a.Sessions[c.ID]; s != nil {
			s.Sidebar.SetOnlineSubtitleResults(result)
		}
	})
}
