package settings

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	bui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// SettingsDeps bundles all application services consumed by the 11 settings pages.
type SettingsDeps struct {
	Config            *config.Store
	Secrets           *config.SecretsStore
	History           *config.HistoryStore
	Keybinds          *keybind.Manager
	KeybindsDir       string
	Subtitles         *subtitle.Registry
	YTDLP             *subtitle.YTDLPManager
	Plugins           *plugin.Manager
	PluginsDir        string
	PluginStore       *plugin.StoreClient
	ThumbCache        *ffmpeg.CacheManager
	SubCacheDir       string
	LogDir            string
	Logger            *logger.Logger
	Extras            platform.PlatformExtras
	Players           *player.Manager
	Actions           bui.AppActions
	OnKeybindsChanged func(profile string)
	OnPluginsChanged  func()
}

// SettingsWindow manages BeePlayer's 11-page IINA-compatible preferences window.
type SettingsWindow struct {
	deps SettingsDeps

	mu  sync.Mutex
	win *mygo.Window

	pages       []*Page
	pagesByID   map[string]*Page
	searchIndex *SearchIndex

	selectedPage   *ui.Signal[string]
	selectedSec    *ui.Signal[string]
	searchQuery    *ui.Signal[string]
	highlightKey   *ui.Signal[string]
	keybindState   *KeyBindingsState
	pluginState    *PluginPageState
	utilitiesState *UtilitiesPageState
	networkState   *NetworkPageState
}

// New constructs a SettingsWindow with all 11 settings pages and full-text search index.
func New(deps SettingsDeps) *SettingsWindow {
	if deps.Config == nil {
		deps.Config, _ = config.OpenStore("")
	}
	if deps.Secrets == nil {
		deps.Secrets = config.NewMemorySecretsStore()
	}
	if deps.Extras == nil {
		deps.Extras = platform.NewPlatformExtras()
	}
	if deps.PluginStore == nil {
		deps.PluginStore = &plugin.StoreClient{}
	}

	w := &SettingsWindow{
		deps:         deps,
		pagesByID:    make(map[string]*Page, 11),
		selectedPage: ui.NewSignal(PageGeneral),
		selectedSec:  ui.NewSignal(""),
		searchQuery:  ui.NewSignal(""),
		highlightKey: ui.NewSignal(""),
	}
	w.keybindState = newKeyBindingsState(w)
	w.pluginState = newPluginPageState(w)
	w.utilitiesState = newUtilitiesPageState(w)
	w.networkState = newNetworkPageState(w)

	w.pages = []*Page{
		w.buildPageGeneral(),
		w.buildPageUI(),
		w.buildPageVideo(),
		w.buildPageAudio(),
		w.buildPageSubtitles(),
		w.buildPageNetwork(),
		w.buildPageControl(),
		w.buildPageKeyBindings(),
		w.buildPageAdvanced(),
		w.buildPagePlugin(),
		w.buildPageUtilities(),
	}
	for _, p := range w.pages {
		w.pagesByID[p.ID] = p
	}
	w.searchIndex = NewSearchIndex(w.pages)
	return w
}

// Open opens or focuses the Settings window, optionally navigating to pageID.
func (w *SettingsWindow) Open(pageID string) {
	if pageID != "" {
		w.SelectPage(pageID)
	}
	w.mu.Lock()
	existing := w.win
	w.mu.Unlock()
	if existing != nil {
		existing.Show()
		existing.Focus()
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         "Settings",
		Width:         880,
		Height:        640,
		MinWidth:      720,
		MinHeight:     500,
		StateKey:      "beeplayer-settings",
		TitleBarStyle: mygo.TitleBarHiddenInset,
		Content:       ui.View(w.View()),
	})
	win.OnClose(func(*mygo.CloseEvent) {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()
}

// Close closes the settings window if it is currently open.
func (w *SettingsWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil {
		win.Close()
	}
}

// Window returns the underlying *mygo.Window, or nil when closed.
func (w *SettingsWindow) Window() *mygo.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win
}

// Pages returns all 11 settings pages in display order.
func (w *SettingsWindow) Pages() []*Page {
	return append([]*Page(nil), w.pages...)
}

// Search performs real-time full-text search across all 11 settings pages.
func (w *SettingsWindow) Search(query string) []SearchEntry {
	return w.searchIndex.Search(query)
}

// SelectPage navigates to the specified page ID if it exists.
func (w *SettingsWindow) SelectPage(pageID string) {
	if _, ok := w.pagesByID[pageID]; ok {
		w.selectedPage.Set(pageID)
		w.selectedSec.Set("")
		w.highlightKey.Set("")
	}
}

// KeyBindings returns the keybinding page controller for testing and integration.
func (w *SettingsWindow) KeyBindings() *KeyBindingsState { return w.keybindState }

// Plugins returns the plugin page controller for testing and integration.
func (w *SettingsWindow) Plugins() *PluginPageState { return w.pluginState }

// View returns the root MyGo native UI view for the Settings window.
func (w *SettingsWindow) View() func() {
	return func() {
		c := ui.Current()
		titleBar := c.TitleBar()

		themeSig := bindPref(w.deps.Config, config.KeyThemeMaterial,
			func() config.Theme { return config.Theme(w.deps.Config.Int(config.KeyThemeMaterial)) },
			func(v config.Theme) { _ = w.deps.Config.Set(config.KeyThemeMaterial, v) },
		)
		palette := func() theme.Palette {
			return theme.ResolvePalette(themeSig.Get(), c.Theme().Dark)
		}

		pageScrolls := make(map[string]*ui.ScrollState, len(w.pages))
		for _, p := range w.pages {
			pageScrolls[p.ID] = ui.NewScrollState()
		}

		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				return s.Background(palette().WindowBg)
			}),
		).Children(func() {
			// Left Sidebar: Search + 11 Category Icons & Titles + Sub-section jump indicators
			ui.Column().Style(
				s.Width(232),
				s.Height(s.Fill),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					p := palette()
					top := max(titleBar.Get().Bottom, float32(12))
					return s.Of(
						s.Background(p.SurfaceBg),
						s.BorderWidth(0, 1, 0, 0),
						s.BorderColor(p.BorderSubtle),
						s.Padding(top+8, 10, 12, 10),
						s.Gap(10),
					)
				}),
			).Children(func() {
				ui.SearchField(w.searchQuery).
					Placeholder("Search Settings").
					Label("Search Settings").
					Style(s.Width(s.Fill))

				ui.Sidebar(w.selectedPage, func() {
					for _, p := range w.pages {
						page := p
						ui.SidebarItem(page.ID, theme.Icon(page.Icon), page.Title)
					}
				}).Label("Settings Categories").Style(s.Width(s.Fill), s.Grow(1))

				// Sub-section jump indicator under selected page
				ui.Dynamic(func() {
					if strings.TrimSpace(w.searchQuery.Get()) != "" {
						return
					}
					cur := w.pagesByID[w.selectedPage.Get()]
					if cur == nil || !cur.ShowSubSections || len(cur.Sections) <= 1 {
						return
					}
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(8, 6, 4, 6),
						s.Gap(3),
						s.Dynamic(func() s.Attr {
							return s.Of(
								s.BorderWidth(1, 0, 0, 0),
								s.BorderColor(palette().BorderSubtle),
							)
						}),
					).Children(func() {
						ui.Text("SECTIONS").Style(
							s.FontSize(10),
							s.FontWeight(s.Semibold),
							s.LetterSpacing(0.8),
							s.Padding(0, 6, 2, 6),
							s.Dynamic(func() s.Attr { return s.TextColor(palette().TextMuted) }),
						)
						for _, sec := range cur.Sections {
							secID := sec.ID
							secTitle := sec.Title
							if secTitle == "" {
								continue
							}
							ui.ButtonBase().Label("Jump to " + secTitle).OnClick(func() {
								w.selectedSec.Set(secID)
								w.highlightKey.Set("")
							}).Style(
								s.Width(s.Fill),
								s.Padding(4, 8),
								s.Radius(6),
								s.Justify(s.Start),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									p := palette()
									if w.selectedSec.Get() == secID {
										return s.Of(s.Background(p.Accent.Alpha(0.18)), s.TextColor(p.Accent))
									}
									return s.Of(s.TextColor(p.TextSecondary), s.Hover(s.Background(p.ControlHoverBg)))
								}),
							).Children(func() {
								ui.Text(secTitle).Style(s.FontSize(12), s.SingleLine(true))
							})
						}
					})
				})
			})

			// Right Content Area: Scrollable page view or instant search results
			ui.Column().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				// Draggable top title area
				ui.Row().DragWindow().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Dynamic(func() s.Attr {
						b := titleBar.Get()
						p := palette()
						return s.Of(
							s.Height(max(b.Height, float32(44))),
							s.Padding(0, b.Right+20, 0, 20),
							s.BorderWidth(0, 0, 1, 0),
							s.BorderColor(p.BorderSubtle),
						)
					}),
				).Children(func() {
					ui.Dynamic(func() {
						q := strings.TrimSpace(w.searchQuery.Get())
						if q != "" {
							ui.Text(fmt.Sprintf("Search Results for %q", q)).Style(
								s.FontSize(15),
								s.FontWeight(s.Semibold),
								s.Dynamic(func() s.Attr { return s.TextColor(palette().TextPrimary) }),
							)
							return
						}
						cur := w.pagesByID[w.selectedPage.Get()]
						if cur == nil {
							return
						}
						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Icon(theme.Icon(cur.Icon)).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
								return s.TextColor(palette().Accent)
							}))
							ui.Text(cur.Title).Style(
								s.FontSize(16),
								s.FontWeight(s.Semibold),
								s.Dynamic(func() s.Attr { return s.TextColor(palette().TextPrimary) }),
							)
						})
					})
				})

				ui.Dynamic(func() {
					q := strings.TrimSpace(w.searchQuery.Get())
					if q != "" {
						w.renderSearchResults(q, palette)
						return
					}
					pageID := w.selectedPage.Get()
					cur := w.pagesByID[pageID]
					if cur == nil {
						return
					}
					scroll := pageScrolls[pageID]
					if scroll == nil {
						scroll = ui.NewScrollState()
						pageScrolls[pageID] = scroll
					}
					ui.ScrollView().TrackScroll(scroll).Style(
						s.Grow(1),
						s.Width(s.Fill),
						s.Padding(18, 22, 28, 22),
						s.Gap(18),
					).Children(func() {
						for _, sec := range cur.Sections {
							w.renderSectionCard(sec, palette)
						}
					})
				})
			})
		})
	}
}

func (w *SettingsWindow) renderSectionCard(sec *Section, palette func() theme.Palette) {
	secID := sec.ID
	var secElem ui.Element
	ui.Column().Ref(&secElem).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		if sec.Title != "" {
			ui.Text(sec.Title).Style(
				s.FontSize(13),
				s.FontWeight(s.Semibold),
				s.Padding(0, 4),
				s.Dynamic(func() s.Attr {
					p := palette()
					if w.selectedSec.Get() == secID && secID != "" {
						return s.TextColor(p.Accent)
					}
					return s.TextColor(p.TextSecondary)
				}),
			)
		}
		ui.Column().Style(
			s.Width(s.Fill),
			s.Radius(10),
			s.BorderWidth(1),
			s.Dynamic(func() s.Attr {
				p := palette()
				border := p.BorderSubtle
				if w.selectedSec.Get() == secID && secID != "" {
					border = p.Accent.Alpha(0.7)
				}
				return s.Of(
					s.Background(p.SurfaceBg),
					s.BorderColor(border),
				)
			}),
		).Children(func() {
			rc := &renderCtx{
				palette:      palette,
				highlightKey: w.highlightKey,
				disabled:     sec.Disabled,
			}
			for i, item := range sec.Items {
				if item == nil || item.Render == nil {
					continue
				}
				if i > 0 {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Dynamic(func() s.Attr {
						return s.Background(palette().BorderSubtle)
					}))
				}
				item.Render(rc)
			}
		})
	})

	if secID != "" {
		ui.Watch(w.selectedSec.Get, func(cur, _ string) {
			if cur == secID {
				secElem.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
			}
		})
	}
}

func (w *SettingsWindow) renderSearchResults(query string, palette func() theme.Palette) {
	results := w.searchIndex.Search(query)
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(16, 22, 24, 22), s.Gap(10)).Children(func() {
		if len(results) == 0 {
			ui.Column().Style(s.Width(s.Fill), s.Padding(32, 16), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text("No matching settings").Style(s.FontSize(14), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
					return s.TextColor(palette().TextPrimary)
				}))
				ui.Text("Try another keyword such as \"HDR\", \"yt-dlp\", \"screenshot\", or \"shortcut\".").Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(palette().TextMuted) }),
				)
			})
			return
		}

		ui.Text(fmt.Sprintf("%d matching settings", len(results))).Style(
			s.FontSize(12),
			s.Dynamic(func() s.Attr { return s.TextColor(palette().TextMuted) }),
		)

		for _, entry := range results {
			e := entry
			ui.ButtonBase().Label(e.Title + " — " + e.PageTitle).OnClick(func() {
				w.selectedPage.Set(e.PageID)
				w.selectedSec.Set(sectionID(e.PageID, e.Section))
				if e.PrefKey != "" {
					w.highlightKey.Set(string(e.PrefKey))
				} else {
					w.highlightKey.Set(e.Title)
				}
				w.searchQuery.Set("")
			}).Style(
				s.Width(s.Fill),
				s.Padding(10, 14),
				s.Radius(10),
				s.BorderWidth(1),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					p := palette()
					return s.Of(
						s.Background(p.SurfaceBg),
						s.BorderColor(p.BorderSubtle),
						s.Hover(s.Background(p.ElevatedBg), s.BorderColor(p.Accent.Alpha(0.5))),
					)
				}),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
						ui.Text(e.Title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
							return s.TextColor(palette().TextPrimary)
						}))
						if e.Description != "" {
							ui.Text(e.Description).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
								return s.TextColor(palette().TextSecondary)
							}))
						}
					})
					crumb := e.PageTitle
					if e.Section != "" {
						crumb += " › " + e.Section
					}
					ui.Badge(crumb).Style(s.NoShrink(true))
				})
			})
		}
	})
}

func sectionID(pageID, title string) string {
	return pageID + ":" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}
