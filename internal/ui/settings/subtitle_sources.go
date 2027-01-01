package settings

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type SubtitleSourceConfiguration struct {
	RequiresKey, KeySaved, Account, PasswordSaved bool
	Username                                      string
}

type SubtitleSourceDraft struct {
	Key, Username, Password string
}

func (w *SettingsWindow) OpenOnlineSubtitleSettings(providerID string, onReturn func()) {
	w.subtitleSourceTarget.Set(providerID)
	w.subtitleSourceReturn.Set(onReturn)
	highlight := ""
	if providerID != "" {
		highlight = "subtitle-source:" + providerID
	}
	w.openCompactDetail(PageSubtitles, sectionID(PageSubtitles, "Online Subtitles"), highlight)
}

func (w *SettingsWindow) returnFromOnlineSubtitleSettings() bool {
	onReturn := w.subtitleSourceReturn.Peek()
	if onReturn == nil {
		return false
	}
	w.subtitleSourceReturn.Set(nil)
	w.subtitleSourceTarget.Set("")
	onReturn()
	return true
}

func (w *SettingsWindow) onlineSubtitleProviderRow() *Item {
	return w.subtitleProviderRow("")
}

// A plugin page uses the exact same credential, selection and validation
// flow as the online subtitle panel, scoped to a single provider.
func (w *SettingsWindow) subtitleProviderRow(onlyID string) *Item {
	rowIcon := "network"
	if onlyID != "" {
		rowIcon = ""
	}
	item := &Item{
		Title:       i18n.T("settings.subtitles.sourceList"),
		Description: i18n.T("settings.subtitles.providerDesc"),
		Icon:        rowIcon,
		Keywords:    []string{"opensubtitles", "shooter", "assrt", "subdl", "subsource", "subvault", "subf2m", "online", "provider"},
		PrefKey:     config.KeyOnlineSubProviders,
	}
	item.Render = func(rc *renderCtx) {
		cfg := w.deps.Config
		enabled := ui.NewSignalFunc(config.OnlineSubtitleProviderIDs(cfg), slices.Equal[[]string])
		dispatch := uiDispatcher()
		var disposed atomic.Bool
		ui.OnCleanup(func() { disposed.Store(true) })
		for _, setting := range []config.Key{config.KeyOnlineSubProvider, config.KeyOnlineSubProviders} {
			ui.OnCleanup(cfg.Subscribe(setting, func(config.Key, any) {
				ids := config.OnlineSubtitleProviderIDs(cfg)
				dispatch(func() {
					if !disposed.Load() {
						enabled.Set(ids)
					}
				})
			}))
		}
		localError := ui.NewSignal("")
		toggle := func(id string, on bool) {
			ids := slices.Clone(config.OnlineSubtitleProviderIDs(cfg))
			if on && !slices.Contains(ids, id) {
				ids = append(ids, id)
			} else if !on {
				ids = slices.DeleteFunc(ids, func(current string) bool { return current == id })
			}
			if err := cfg.Set(config.KeyOnlineSubProviders, append([]string{}, ids...)); err != nil {
				localError.Set(i18n.T("settings.subtitles.sourceSaveFailed"))
				return
			}
			localError.Set("")
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Show(func() bool { return onlyID == "" && w.subtitleSourceReturn.Get() != nil }, func() {
				renderSubtitleSettingsButton(rc, "subtitle-source-return", i18n.T("settings.subtitles.sourceReturn"), func() {
					w.returnFromOnlineSubtitleSettings()
				})
			})
			if w.deps.Subtitles == nil {
				return
			}
			type pendingProviderState struct {
				id    string
				saved *ui.Signal[SubtitleSourceConfiguration]
			}
			var pendingLoads []pendingProviderState
			asyncSecrets := w.shouldLoadSecretsAsync()
			for _, p := range w.deps.Subtitles.Providers() {
				id, name := p.ID(), p.Name()
				if onlyID != "" && onlyID != id {
					continue
				}
				pluginSettings := w.subtitlePluginSettings(p)
				readState := func() SubtitleSourceConfiguration {
					if w.deps.SubtitleSourceConfiguration != nil {
						return w.deps.SubtitleSourceConfiguration(id)
					}
					return SubtitleSourceConfiguration{}
				}
				initialState := SubtitleSourceConfiguration{}
				if w.deps.SubtitleSourceConfiguration != nil && !asyncSecrets {
					initialState = readState()
				}
				saved := ui.NewSignal(initialState)
				if w.deps.SubtitleSourceConfiguration != nil && asyncSecrets {
					pendingLoads = append(pendingLoads, pendingProviderState{id: id, saved: saved})
				}
				state := saved.Get
				renderCompactInlineRowShell(rc, rowIcon, name, "", "", func() {
					active := func() bool { return slices.Contains(enabled.Get(), id) }
					status := func() string {
						if state().RequiresKey && !state().KeySaved {
							return i18n.T("settings.subtitles.sourceNeedsSetup")
						}
						if active() {
							return i18n.T("settings.subtitles.sourceReady")
						}
						return i18n.T("settings.subtitles.sourceDisabled")
					}
					ui.Text(status).Style(s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }))
					if onlyID != "" {
						return
					}
					action := func() {
						if state().RequiresKey {
							if w.subtitleSourceTarget.Peek() == id {
								w.subtitleSourceTarget.Set("")
							} else {
								w.subtitleSourceTarget.Set(id)
							}
							return
						}
						toggle(id, !active())
					}
					key := "subtitle-source:" + id
					button := ui.Button(func() string {
						if state().RequiresKey {
							return i18n.T("common.edit")
						}
						if active() {
							return i18n.T("settings.subtitles.sourceDisable")
						}
						return i18n.T("settings.subtitles.sourceEnable")
					}).Label(name).OnClick(action).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true), s.Dynamic(rc.bigScreenPillFocusAttr))
					rc.registerTV(key, button, action)
					if pluginSettings != nil {
						renderSubtitleSettingsButton(rc, key+":preferences", i18n.T("settings.plugin.preferencesTitle"), pluginSettings)
					}
				})
				ui.Show(func() bool { return (onlyID == id || w.subtitleSourceTarget.Get() == id) && state().RequiresKey }, func() {
					w.renderSubtitleSourceCredentials(rc, id, state, readState, func(next SubtitleSourceConfiguration) {
						if !disposed.Load() {
							saved.Set(next)
						}
					}, func(on bool) { toggle(id, on) }, func() bool { return slices.Contains(enabled.Get(), id) })
				})
			}
			if len(pendingLoads) > 0 && w.deps.SubtitleSourceConfiguration != nil {
				loadFn := w.deps.SubtitleSourceConfiguration
				go func() {
					results := make([]SubtitleSourceConfiguration, len(pendingLoads))
					for i, entry := range pendingLoads {
						if disposed.Load() {
							return
						}
						results[i] = loadFn(entry.id)
					}
					w.postMainAsync(func() {
						if disposed.Load() {
							return
						}
						for i, entry := range pendingLoads {
							entry.saved.Set(results[i])
						}
					})
				}()
			}
			ui.Text(localError.Get).Style(s.Width(s.Fill))
			if onlyID != "" {
				return
			}
			renderSubtitleSettingsButton(rc, "subtitle-source-store", i18n.T("settings.subtitles.sourceMore"), func() {
				w.showProviderPlugins(storeCategorySubtitle)
			})
		})
	}
	return item
}

func (w *SettingsWindow) subtitlePluginSettings(provider subtitle.Provider) func() {
	adapter, ok := provider.(subtitle.PluginProvider)
	if !ok || w.deps.Plugins == nil {
		return nil
	}
	plug := w.deps.Plugins.Plugin(adapter.PluginID)
	if plug == nil || !plug.Available() {
		return nil
	}
	if plug.Manifest.SettingsSchema != nil {
		return func() {
			if id := w.schemaPageID(adapter.PluginID); id != "" {
				w.searchQuery.Set("")
				w.SelectPage(id)
			}
		}
	}
	if page := strings.TrimSpace(plug.Manifest.PreferencesPage); page != "" {
		return func() { w.pluginState.openPluginPageSheet(plug, page, true) }
	}
	return nil
}

func (w *SettingsWindow) renderSubtitleSourceCredentials(rc *renderCtx, id string, state func() SubtitleSourceConfiguration, readState func() SubtitleSourceConfiguration, applyState func(SubtitleSourceConfiguration), enable func(bool), active func() bool) {
	initial := state()
	key := ui.NewSignal("")
	username := ui.NewSignal(initial.Username)
	password := ui.NewSignal("")
	busy := ui.NewSignal(false)
	status := ui.NewSignal("")
	var disposed atomic.Bool
	ui.OnCleanup(func() { disposed.Store(true) })
	submit := func() {
		if busy.Peek() || w.deps.ConfigureSubtitleSource == nil {
			return
		}
		busy.Set(true)
		draft := SubtitleSourceDraft{Key: key.Peek(), Username: username.Peek(), Password: password.Peek()}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			err := w.deps.ConfigureSubtitleSource(ctx, id, draft)
			var nextState SubtitleSourceConfiguration
			if err == nil && readState != nil {
				nextState = readState()
			}
			deliver := func() {
				if disposed.Load() {
					return
				}
				busy.Set(false)
				if err != nil {
					status.Set(subtitleConfigurationError(err))
					return
				}
				key.Set("")
				password.Set("")
				if applyState != nil {
					applyState(nextState)
				}
				enable(true)
				status.Set(i18n.T("settings.subtitles.sourceSaved"))
			}
			w.postMain(deliver)
		}()
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 16), s.Gap(8)).Children(func() {
		keyLabel := i18n.T("settings.subtitles.apiKey")
		if id == subtitle.AssrtID {
			keyLabel = i18n.T("settings.subtitles.apiTokenPlaceholder")
		}
		keyPlaceholder := func() string {
			if state().KeySaved {
				return i18n.T("settings.subtitles.sourceKeySaved")
			}
			return keyLabel
		}
		renderSubtitleSourceInput(rc, id+":key", keyLabel, keyPlaceholder, key, true)
		if initial.Account {
			renderSubtitleSourceInput(rc, id+":username", i18n.T("win.openURL.username"), nil, username, false)
			renderSubtitleSourceInput(rc, id+":password", i18n.T("win.openURL.password"), func() string {
				if state().PasswordSaved {
					return i18n.T("settings.subtitles.sourceKeySaved")
				}
				return i18n.T("win.openURL.password")
			}, password, true)
		}

		ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			if site := subtitleCredentialPage(id); site != "" && w.deps.OpenExternalURL != nil {
				renderSubtitleSettingsButton(rc, id+":get-key", i18n.T("settings.subtitles.sourceGetKey"), func() { w.deps.OpenExternalURL(site) })
			}
			renderSubtitleSettingsButton(rc, id+":verify", i18n.T("settings.subtitles.sourceVerify"), submit)
			ui.Show(active, func() {
				renderSubtitleSettingsButton(rc, id+":disable", i18n.T("settings.subtitles.sourceDisable"), func() { enable(false) })
			})
			if w.deps.ClearSubtitleSource != nil {
				ui.Show(func() bool { return state().KeySaved || state().PasswordSaved }, func() {
					renderSubtitleSettingsButton(rc, id+":clear", i18n.T("settings.subtitles.sourceRemoveKey"), func() {
						if busy.Peek() {
							return
						}
						applyClear := func(err error, nextState SubtitleSourceConfiguration) {
							if disposed.Load() {
								return
							}
							busy.Set(false)
							if err != nil {
								status.Set(i18n.T("settings.subtitles.sourceSaveFailed"))
								return
							}
							if applyState != nil {
								applyState(nextState)
							}
							key.Set("")
							password.Set("")
							username.Set("")
							enable(false)
							status.Set("")
						}
						if !w.shouldLoadSecretsAsync() {
							err := w.deps.ClearSubtitleSource(id)
							var nextState SubtitleSourceConfiguration
							if err == nil && readState != nil {
								nextState = readState()
							}
							applyClear(err, nextState)
							return
						}
						busy.Set(true)
						go func() {
							err := w.deps.ClearSubtitleSource(id)
							var nextState SubtitleSourceConfiguration
							if err == nil && readState != nil {
								nextState = readState()
							}
							w.postMainAsync(func() { applyClear(err, nextState) })
						}()
					})
				})
			}
		})
		ui.Text(func() string {
			if busy.Get() {
				return i18n.T("settings.subtitles.sourceVerifying")
			}
			return status.Get()
		}).Style(s.Width(s.Fill))
	})
}

func renderSubtitleSourceInput(rc *renderCtx, id, label string, placeholder func() string, value *ui.Signal[string], secret bool) {
	if placeholder == nil {
		placeholder = func() string { return label }
	}
	inp := ui.TextInput(value).Password(secret)
	inp.Placeholder(placeholder)
	inp.Label(label).Style(s.Width(s.Fill), kubaiInputStyle(rc.sc))
	if rc.embedded && rc.tvControl.RegisterInput != nil {
		rc.tvControl.RegisterInput("setting:subtitle-source:"+id, inp, value, secret)
	}
}

func renderSubtitleSettingsButton(rc *renderCtx, key, label string, action func()) {
	btn := ui.Button(label).OnClick(action).Style(kubaiSecondaryBtnStyle(rc.sc), s.Dynamic(rc.bigScreenPillFocusAttr))
	rc.registerTV(key, btn, action)
}

func subtitleConfigurationError(err error) string {
	var response *subtitle.HTTPError
	if errors.As(err, &response) {
		switch response.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return i18n.T("settings.subtitles.sourceUnauthorized")
		case http.StatusTooManyRequests:
			return i18n.T("settings.subtitles.sourceRateLimited")
		}
	}
	if errors.Is(err, subtitle.ErrSourceNotConfigured) {
		return i18n.T("settings.subtitles.sourceNeedsSetup")
	}
	return i18n.T("settings.subtitles.sourceValidateFailed")
}

func subtitleCredentialPage(id string) string {
	switch strings.TrimSpace(id) {
	case subtitle.OpenSubID:
		return "https://www.opensubtitles.com/consumers"
	case subtitle.AssrtID:
		return "https://assrt.net/usercp.php"
	case subtitle.SubDLID:
		return "https://subdl.com/panel"
	case subtitle.SubSourceID:
		return "https://subsource.net/api-docs"
	default:
		return ""
	}
}
