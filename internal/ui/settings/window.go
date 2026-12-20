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
		Width:         820,
		Height:        640,
		MinWidth:      680,
		MinHeight:     480,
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
		colors := func() settingsColors {
			return resolveSettingsColors(themeSig.Get(), c.Theme().Dark)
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
				sc := colors()
				return s.Of(
					s.Background(sc.contentBg),
					s.TextColor(sc.textPrimary),
				)
			}),
		).Children(func() {
			// Left Sidebar (210px wide — exact 1:1 match to /tmp/iina_settings.png)
			ui.Column().Style(
				s.Width(210),
				s.Height(s.Fill),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.sidebarBg),
						s.BorderWidth(0, 1, 0, 0),
						s.BorderColor(sc.sidebarDivider),
					)
				}),
			).Children(func() {
				// Draggable top spacer clearing macOS traffic lights cleanly
				ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
					top := max(titleBar.Get().Bottom, float32(28))
					return s.Of(s.Width(s.Fill), s.Height(top+10), s.NoShrink(true))
				}))

				// Rounded Search Pill (s.Radius(14))
				ui.Box().Style(s.Width(s.Fill), s.Padding(0, 10, 10, 10)).Children(func() {
					ui.SearchField(w.searchQuery).
						Placeholder("Search").
						Label("Search Settings").
						Style(s.Width(s.Fill), settingsSearchStyle(colors))
				})

				// Scrollable 11 category rows + inline vertical sub-section timeline indicator
				ui.ScrollView().Label("Settings Categories").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(0, 10, 14, 10), s.Gap(2)).Children(func() {
						for _, p := range w.pages {
							page := p
							w.renderSidebarCategoryRow(page, colors)
						}
					})
				})
			})

			// Right Content Area: Page Title + Inset Grouped Sections or Search Results
			ui.Column().Style(
				s.Grow(1),
				s.Height(s.Fill),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().contentBg)
				}),
			).Children(func() {
				// Draggable top title area (bold 20px Page Title — exact match to /tmp/iina_settings.png)
				ui.Row().DragWindow().Style(
					s.Width(s.Fill),
					s.Align(s.End),
					s.Dynamic(func() s.Attr {
						b := titleBar.Get()
						topPad := max(b.Height-22, float32(22))
						return s.Of(
							s.Padding(topPad, b.Right+28, 8, 28),
						)
					}),
				).Children(func() {
					ui.Dynamic(func() {
						q := strings.TrimSpace(w.searchQuery.Get())
						if q != "" {
							ui.Text(fmt.Sprintf("Search Results for %q", q)).Style(
								s.FontSize(20),
								s.FontWeight(s.Bold),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
							)
							return
						}
						cur := w.pagesByID[w.selectedPage.Get()]
						if cur == nil {
							return
						}
						ui.Text(cur.Title).Style(
							s.FontSize(20),
							s.FontWeight(s.Bold),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
						)
					})
				})

				// Scrollable page content or instant search results
				ui.Dynamic(func() {
					q := strings.TrimSpace(w.searchQuery.Get())
					if q != "" {
						w.renderSearchResults(q, colors)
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
						s.Padding(8, 28, 28, 28),
						s.Gap(20),
					).Children(func() {
						for _, sec := range cur.Sections {
							w.renderSection(sec, palette, colors)
						}
					})
				})
			})
		})
	}
}

// renderSidebarCategoryRow renders a single Settings category row and, when active,
// IINA's signature vertical sub-section timeline indicator directly beneath it.
func (w *SettingsWindow) renderSidebarCategoryRow(page *Page, colors func() settingsColors) {
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.ButtonBase().
			Label(page.Title).
			OnClick(func() {
				w.selectedPage.Set(page.ID)
				w.selectedSec.Set("")
				w.highlightKey.Set("")
				w.searchQuery.Set("")
			}).
			Style(
				s.Width(s.Fill),
				s.Height(36),
				s.Padding(0, 10, 0, 8),
				s.Radius(8),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(8),
				s.Cursor(s.CursorPointer),
				ui.Animate(settingsNavTransition),
				s.Pressed(s.Scale(0.97)),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if w.selectedPage.Get() == page.ID {
						return s.Of(
							s.Background(sc.sidebarSelected),
							s.TextColor(sc.textPrimary),
						)
					}
					return s.Of(
						s.TextColor(sc.textPrimary),
						s.Hover(s.Background(sc.sidebarHover)),
					)
				}),
			).
			Children(func() {
				ui.Box().Style(
					s.Width(3),
					s.Height(16),
					s.Radius(1.5),
					s.NoShrink(true),
					ui.Animate(settingsIndicatorTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if w.selectedPage.Get() == page.ID {
							return s.Of(s.Background(sc.accent), s.ScaleY(1))
						}
						return s.Of(s.Background(s.Color{}), s.ScaleY(0.35))
					}),
				)
				ui.Box().Style(s.Width(20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Icon(setIcon(page.Icon)).Style(s.Width(18), s.Height(18), s.Dynamic(func() s.Attr {
						return s.TextColor(colors().iconPrimary)
					}))
				})
				ui.Text(page.Title).Style(
					s.FontSize(13),
					s.FontWeight(s.Bold),
					s.SingleLine(true),
				)
			})

		// Signature IINA Vertical Sub-Section Timeline Indicator directly below active page row!
		if page.ShowSubSections && len(page.Sections) > 1 {
			ui.Show(func() bool {
				return w.selectedPage.Get() == page.ID && strings.TrimSpace(w.searchQuery.Get()) == ""
			}, func() {
				titled := make([]*Section, 0, len(page.Sections))
				for _, sec := range page.Sections {
					if sec != nil && sec.Title != "" {
						titled = append(titled, sec)
					}
				}
				if len(titled) <= 1 {
					return
				}

				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(6, 6, 8, 10),
				).Children(func() {
					for i, sec := range titled {
						idx := i
						secID := sec.ID
						secTitle := sec.Title
						isFirst := idx == 0
						isLast := idx == len(titled)-1

						ui.ButtonBase().
							Label("Jump to " + secTitle).
							OnClick(func() {
								w.selectedSec.Set(secID)
								w.highlightKey.Set("")
							}).
							Style(
								s.Width(s.Fill),
								s.Height(24),
								s.Radius(6),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Gap(10),
								s.Cursor(s.CursorPointer),
								ui.Animate(settingsNavTransition),
								s.Pressed(s.Scale(0.98)),
								s.Dynamic(func() s.Attr {
									return s.Hover(s.Background(colors().sidebarHover))
								}),
							).
							Children(func() {
								// Vertical 1px timeline track (20px wide, centered under the 18px icon above)
								// with an 8px filled dot aligned with the active section!
								ui.Box().
									Style(s.Width(20), s.Height(24), s.NoShrink(true)).
									Draw(func(p *ui.Painter, r ui.Rect) {
										sc := colors()
										curSec := w.selectedSec.Get()
										active := curSec == secID || (curSec == "" && isFirst)

										cx := r.X + r.W/2
										cy := r.Y + r.H/2
										lineTop := r.Y
										lineBot := r.Y + r.H
										if isFirst {
											lineTop = r.Y + 4
										}
										if isLast {
											lineBot = r.Y + r.H - 4
										}
										p.Fill(ui.Rect{X: cx - 0.5, Y: lineTop, W: 1, H: max(lineBot-lineTop, 0)}, sc.timelineLine, 0)
										if active {
											p.Fill(ui.Rect{X: cx - 4, Y: cy - 4, W: 8, H: 8}, sc.timelineDot, 4)
										}
									})

								ui.Text(secTitle).Style(
									s.FontSize(12),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										sc := colors()
										curSec := w.selectedSec.Get()
										active := curSec == secID || (curSec == "" && isFirst)
										if active {
											return s.Of(s.FontWeight(s.Semibold), s.TextColor(sc.textPrimary))
										}
										return s.Of(s.FontWeight(s.Regular), s.TextColor(sc.textSecondary))
									}),
								)
							})
					}
				})
			})
		}
	})
}

func (w *SettingsWindow) renderSection(sec *Section, palette func() theme.Palette, colors func() settingsColors) {
	secID := sec.ID
	var secElem ui.Element

	// Split section items into visual card groups wherever CardBreak() appears.
	var groups [][]*Item
	var current []*Item
	for _, it := range sec.Items {
		if it == nil {
			continue
		}
		if it.IsCardBreak {
			if len(current) > 0 {
				groups = append(groups, current)
				current = nil
			}
			continue
		}
		if it.Render == nil {
			continue
		}
		current = append(current, it)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}

	ui.Column().Ref(&secElem).Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		if sec.Title != "" {
			ui.Text(sec.Title).Style(
				s.FontSize(13),
				s.FontWeight(s.Semibold),
				s.Padding(0, 2),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.TextColor(sc.textSecondary)
				}),
			)
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			rc := &renderCtx{
				palette:      palette,
				colors:       colors,
				highlightKey: w.highlightKey,
				disabled:     sec.Disabled,
			}

			for _, grp := range groups {
				items := grp
				ui.Column().Style(
					s.Width(s.Fill),
					s.Radius(10),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.Background(sc.cardBg),
							s.BorderColor(sc.cardBorder),
						)
					}),
				).Children(func() {
					for i, item := range items {
						if i > 0 {
							inset := float32(14)
							if item.Icon != "" || items[i-1].Icon != "" {
								inset = 44
							}
							renderInsetHairline(rc, inset)
						}
						item.Render(rc)
					}
				})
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

func (w *SettingsWindow) renderSearchResults(query string, colors func() settingsColors) {
	results := w.searchIndex.Search(query)
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Padding(8, 28, 28, 28), s.Gap(10)).Children(func() {
		if len(results) == 0 {
			ui.Column().Style(s.Width(s.Fill), s.Padding(32, 16), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text("No matching settings").Style(s.FontSize(14), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
					return s.TextColor(colors().textPrimary)
				}))
				ui.Text("Try another keyword such as \"HDR\", \"yt-dlp\", \"screenshot\", or \"shortcut\".").Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
				)
			})
			return
		}

		ui.Text(fmt.Sprintf("%d matching settings", len(results))).Style(
			s.FontSize(12),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
		)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
			for i, entry := range results {
				if i > 0 {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Dynamic(func() s.Attr {
						return s.Background(colors().hairline)
					}))
				}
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
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsNavTransition),
					s.Pressed(s.Scale(0.99)),
					s.Dynamic(func() s.Attr {
						return s.Hover(s.Background(colors().sidebarHover))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Text(e.Title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
								return s.TextColor(colors().textPrimary)
							}))
							if e.Description != "" {
								ui.Text(e.Description).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
									return s.TextColor(colors().textSecondary)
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
	})
}

func sectionID(pageID, title string) string {
	return pageID + ":" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}
