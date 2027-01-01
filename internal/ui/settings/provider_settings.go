package settings

import (
	"context"
	"errors"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func hasPluginSettingsPage(p *plugin.ManagedPlugin) bool {
	if p == nil || !p.Available() {
		return false
	}
	_, keyed := p.ProviderInfo()
	return keyed || p.Manifest.SettingsSchema != nil
}

func (w *SettingsWindow) openPluginSettings(id string) {
	if page := w.schemaPageID(id); page != "" {
		w.ClosePluginDialog()
		w.searchQuery.Set("")
		w.SelectPage(page)
	}
}

func (w *SettingsWindow) showProviderPlugins(category int) {
	w.searchQuery.Set("")
	w.pluginState.storeFilter.Set(pluginFilterNone)
	w.pluginState.storeQuery.Set("")
	w.pluginState.storeCategory.Set(category)
	w.SelectPage(PagePlugin)
}

func (w *SettingsWindow) providerSettingsPage(p *plugin.ManagedPlugin, id, locale string, used map[string]*Page) *Page {
	v := p.Manifest
	pageID := allocatePluginPageID("", v.Identifier, used)
	name := p.Text(locale, v.Name)
	desc := p.Text(locale, v.Description)
	section := &Section{ID: sectionID(pageID, "provider"), Title: pluginCategoryLabel(p.EffectiveCategory())}
	if p.EffectiveCategory() == plugin.CategorySubtitle {
		row := w.subtitleProviderRow(id)
		row.Title = name
		row.Description = desc
		row.Keywords = []string{name, "subtitle", "token", "api key"}
		section.Items = []*Item{row}
	} else {
		field := i18n.T("settings.network.tmdbApiKey")
		if id == library.OMDbID {
			field = i18n.T("settings.library.omdbApiKey")
		}
		section.Items = []*Item{CustomRow(name, desc, func(rc *renderCtx) {
			w.renderScraperCredentials(rc, id, field)
		}, name, "api key", "scraper", "metadata")}
		section.Items = append(section.Items, w.scraperMirrorRows(id)...)
	}
	fallbackIcon := "plugins"
	if p.EffectiveCategory() == plugin.CategorySubtitle {
		fallbackIcon = "subtitles"
	}
	return &Page{
		ID:             pageID,
		schemaPluginID: v.Identifier,
		Title:          name,
		Icon:           fallbackIcon,
		IconImage:      w.pluginPageIconImage(p),
		Group:          pluginSettingsGroup(locale),
		Sections:       []*Section{section},
	}
}

func (w *SettingsWindow) scraperMirrorRows(id string) []*Item {
	cfg := w.deps.Config
	if id == library.OMDbID {
		return []*Item{TextModalRow(cfg, config.KeyOmdbMirrorURL, i18n.T("settings.library.omdbMirror"), "",
			"https://www.omdbapi.com", i18n.T("common.default"), "omdb", "imdb", "mirror", "proxy", "metadata", "scraper")}
	}
	return []*Item{
		TextModalRow(cfg, config.KeyTmdbMirrorURL, i18n.T("settings.network.tmdbMirror"), "",
			"https://api.themoviedb.org/3", i18n.T("common.default"), "tmdb", "mirror", "proxy", "metadata", "scraper"),
		TextModalRow(cfg, config.KeyTmdbImageMirrorURL, i18n.T("settings.network.tmdbImageMirror"), "",
			"https://image.tmdb.org/t/p", i18n.T("common.default"), "tmdb", "image", "poster", "mirror", "proxy", "metadata", "scraper"),
	}
}

func (w *SettingsWindow) renderScraperCredentials(rc *renderCtx, id, field string) {
	ls := w.libraryState
	site := "https://www.themoviedb.org/settings/api"
	load, stored, test, save := ls.EnsureTMDBKeyLoaded, ls.tmdbKey, ls.runTMDBTest, ls.SaveTMDBAPIKey
	if id == library.OMDbID {
		site = "https://www.omdbapi.com/apikey.aspx"
		load, stored, test, save = ls.EnsureOMDbKeyLoaded, ls.omdbKey, ls.runOMDbTest, ls.SaveOMDbAPIKey
	}
	load()
	// Only the replacement is editable. Never put a saved secret in the field.
	draft := ui.NewSignal("")
	status := ui.NewSignal("")
	busy := ui.NewSignal(false)
	saved := func() bool { return stored.Get() != "" }
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	submit := func() {
		if busy.Peek() {
			return
		}
		raw := strings.TrimSpace(draft.Peek())
		busy.Set(true)
		go func() {
			deadline, done := context.WithTimeout(ctx, 15*time.Second)
			defer done()
			result, _, err := test(deadline, raw)
			w.postMainAsync(func() {
				if ctx.Err() != nil {
					return
				}
				busy.Set(false)
				if err != nil {
					// Responses and transport errors may echo a query-string API key.
					if errors.Is(err, library.ErrTMDBUnauthorized) || errors.Is(err, library.ErrOMDbUnauthorized) {
						status.Set(i18n.T("settings.subtitles.sourceUnauthorized"))
					} else if raw == "" && !saved() {
						status.Set(i18n.T("settings.subtitles.sourceNeedsSetup"))
					} else {
						status.Set(i18n.T("settings.plugin.provider.verifyFailed"))
					}
					return
				}
				if raw != "" {
					if err := save(raw); err != nil {
						status.Set(i18n.T("settings.plugin.provider.saveFailed"))
						return
					}
					draft.Set("")
				}
				status.Set(result)
			})
		}()
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		renderSubtitleSourceInput(rc, id+":key", field, func() string {
			if saved() {
				return i18n.T("settings.subtitles.sourceKeySaved")
			}
			return field
		}, draft, true)
		ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			if w.deps.OpenExternalURL != nil {
				renderSubtitleSettingsButton(rc, id+":get-key", i18n.T("settings.subtitles.sourceGetKey"), func() { w.deps.OpenExternalURL(site) })
			}
			renderSubtitleSettingsButton(rc, id+":verify", i18n.T("settings.subtitles.sourceVerify"), submit)
			ui.Show(saved, func() {
				renderSubtitleSettingsButton(rc, id+":clear", i18n.T("settings.subtitles.sourceRemoveKey"), func() {
					if busy.Peek() {
						return
					}
					if err := save(""); err != nil {
						status.Set(i18n.T("settings.plugin.provider.saveFailed"))
						return
					}
					draft.Set("")
					status.Set("")
				})
			})
		})
		ui.Text(func() string {
			if busy.Get() {
				return i18n.T("settings.subtitles.sourceVerifying")
			}
			if text := status.Get(); text != "" {
				return text
			}
			if saved() {
				return i18n.T("common.configured")
			}
			return i18n.T("settings.subtitles.sourceNeedsSetup")
		}).Style(s.Width(s.Fill))
	})
}
