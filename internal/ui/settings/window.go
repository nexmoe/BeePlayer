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
)

// Shared layout rail constants (in DIPs) keeping the sidebar, header, cards, and nested rows pixel-aligned.
const (
	settingsSidebarWidth        float32 = 236
	settingsSidebarTopGap       float32 = 20 // Breathing room between macOS traffic lights and sidebar Search box
	settingsSidebarInnerPadX    float32 = 10 // Shared inner left/right padding inside Search box and all 11 category pills
	settingsSidebarIconBoxSize  float32 = 20 // Fixed 20x20 icon slot shared by Search icon and all 11 category icons
	settingsSidebarIconGap      float32 = 10 // Shared gap between icon slot and label/placeholder
	settingsDefaultControlsLeft float32 = 20 // Default traffic-light left X when TitleBar.ControlsLeft == 0 (fullscreen / non-macOS)

	settingsContentPadX     float32 = 28 // Shared right-pane outer rail for card outer borders
	settingsCardBorderWidth float32 = 1  // 1 DIP rounded border on every settings card
	settingsCardPadX        float32 = 16 // Shared inner horizontal padding inside every settings card
	settingsCardInnerRailX  float32 = settingsCardBorderWidth + settingsCardPadX
	settingsCardIconBoxSize float32 = 20 // Fixed 20x20 icon slot inside settings card rows
	settingsCardIconGap     float32 = 12 // Fixed gap between row icon slot and row title column
	settingsCardIconInset   float32 = settingsCardPadX + settingsCardIconBoxSize + settingsCardIconGap
)

// sidebarOuterPadLeft returns the sidebar outer left/right padding aligned directly
// with the macOS red traffic light's leftmost edge (TitleBar.ControlsLeft).
func sidebarOuterPadLeft(tb ui.TitleBar) float32 {
	if tb.ControlsLeft > 0 {
		return tb.ControlsLeft
	}
	return settingsDefaultControlsLeft
}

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

// SettingsWindow manages BeePlayer's 11-page preferences window.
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
		Height:        660,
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

		// Track OS dark mode outside ui.Themed so ThemeSystem responds live to OS changes.
		sysDark := ui.NewMemo(func() bool { return c.Theme().Dark })
		themeSig := bindPref(w.deps.Config, config.KeyThemeMaterial,
			func() config.Theme { return config.Theme(w.deps.Config.Int(config.KeyThemeMaterial)) },
			func(v config.Theme) { _ = w.deps.Config.Set(config.KeyThemeMaterial, v) },
		)
		uiTheme := ui.NewMemo(func() *ui.Theme {
			return resolveKubaiTheme(themeSig.Get(), sysDark.Get())
		})
		colors := func() kubaiColors {
			return resolveKubaiColors(themeSig.Get(), sysDark.Get())
		}

		pageScrolls := make(map[string]*ui.ScrollState, len(w.pages))
		for _, p := range w.pages {
			pageScrolls[p.ID] = ui.NewScrollState()
		}

		// Wrap the entire Settings window in ui.Themed so every native MyGo control,
		// popup, select, table, switch, slider, number input, and dialog shares the exact Kubai palette.
		ui.Themed(uiTheme).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.canvas),
					s.TextColor(sc.textPrimary),
				)
			}),
		).Children(func() {
			// Left Sidebar Rail (224px wide — icons.kubai.design calm neutral rail)
			ui.Column().Style(
				s.Width(settingsSidebarWidth),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.sidebarBg),
						s.BorderWidth(0, 1, 0, 0),
						s.BorderColor(sc.sidebarBorder),
					)
				}),
			).Children(func() {
				// Draggable top spacer clearing macOS traffic lights cleanly
				ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
					top := max(titleBar.Get().Bottom, float32(28))
					return s.Of(s.Width(s.Fill), s.Height(top+settingsSidebarTopGap), s.NoShrink(true))
				}))

				// Kubai recessed search field — outer box left/right edges align directly
				// with the macOS red traffic light leftmost edge and all sidebar category pills.
				ui.Box().Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						padX := sidebarOuterPadLeft(titleBar.Get())
						return s.Padding(0, padX, 12, padX)
					}),
				).Children(func() {
					w.renderSidebarSearchField(colors)
				})

				// Scrollable flat list of 11 top-level category rows
				ui.ScrollView().Label("Settings Categories").Style(
					s.Grow(1),
					s.MinHeight(0),
					s.Width(s.Fill),
				).Children(func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Gap(2),
						s.Dynamic(func() s.Attr {
							padX := sidebarOuterPadLeft(titleBar.Get())
							return s.Padding(0, padX, 16, padX)
						}),
					).Children(func() {
						for _, p := range w.pages {
							page := p
							w.renderSidebarCategoryRow(page, colors)
						}
					})
				})
			})

			// Right Content Canvas: Calm Page Header + Grouped Studio Cards / Search Results
			ui.Column().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(0),
				s.Height(s.Fill),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().canvas)
				}),
			).Children(func() {
				// Compact, calm draggable top titlebar header aligned with macOS traffic lights
				ui.Row().
					Label("Settings Header").
					DragWindow().
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							b := titleBar.Get()
							headerH := max(b.Height, float32(48))
							return s.Of(
								s.Height(headerH),
								s.Padding(0, b.Right+settingsContentPadX, 0, settingsContentPadX+settingsCardInnerRailX),
							)
						}),
					).Children(func() {
					ui.Text(func() string {
						if q := strings.TrimSpace(w.searchQuery.Get()); q != "" {
							return fmt.Sprintf("Search Results for %q", q)
						}
						if cur := w.pagesByID[w.selectedPage.Get()]; cur != nil {
							return cur.Title
						}
						return ""
					}).Label("Settings Page Title").Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(16),
						s.FontWeight(s.Semibold),
						s.LetterSpacing(-0.2),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
					)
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
						s.MinHeight(0),
						s.Width(s.Fill),
						s.Padding(6, settingsContentPadX, 32, settingsContentPadX),
						s.Gap(20),
					).Children(func() {
						for _, sec := range cur.Sections {
							w.renderSection(sec, colors)
						}
					})
				})
			})
		})
	}
}

// renderSidebarSearchField renders a native recessed search input whose outer box
// aligns with the macOS red traffic light's leftmost edge and sidebar category pills,
// and whose inner 20x20 icon slot and text rail match every sidebar category row identically.
func (w *SettingsWindow) renderSidebarSearchField(colors func() kubaiColors) {
	// BorderWidth(1) occupies 1 DIP on the left, so innerLeft = 9 DIP puts the
	// 20x20 icon slot at exactly settingsSidebarInnerPadX (10 DIP) from the outer edge.
	const (
		searchIconLeft    = settingsSidebarInnerPadX - 1
		searchTextPadLeft = searchIconLeft + settingsSidebarIconBoxSize + settingsSidebarIconGap
	)

	inp := ui.TextInput(w.searchQuery).
		Search().
		Placeholder("Search settings…").
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			return true
		})
	inp.Label("Search Settings")

	inp.Style(
		s.Width(s.Fill),
		s.Height(34),
		s.MinHeight(34),
		s.Padding(6, 26, 6, searchTextPadLeft),
		s.Radius(10),
		s.BorderWidth(1),
		s.FontSize(12.5),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.wellBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.wellHoverBg), s.BorderColor(sc.wellHoverBorder)),
				s.Focused(s.Background(sc.wellFocusBg), s.BorderColor(sc.ring)),
			)
		}),
	)

	inp.Children(func() {
		// Centered 20x20 magnifying glass slot aligned identically with sidebar category icons.
		ui.Box().
			Role(ui.RoleNone).
			Label("Settings Search Icon").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(searchIconLeft),
				s.Width(settingsSidebarIconBoxSize),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			kubaiLineIconView("search", 16, 1.65, kubaiSubtleIconColor)
		})

		// Clear button when query is non-empty.
		ui.Show(func() bool { return w.searchQuery.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(7),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label("Clear Search").
					OnClick(func() {
						w.searchQuery.Set("")
						inp.Focus()
					}).
					Style(
						s.Width(18),
						s.Height(18),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(colors().hoverBg))
						}),
					).Children(func() {
					kubaiLineIconView("circle-x", 14, 1.75, kubaiSubtleIconColor)
				})
			})
		})
	})
}

// renderSidebarCategoryRow renders one calm Kubai sidebar category row with a 20 DIP
// animated layered Kubai icon sharing the exact outer box, inner icon slot, and label rails
// of the sidebar search field.
func (w *SettingsWindow) renderSidebarCategoryRow(page *Page, colors func() kubaiColors) {
	var rowHovered bool
	var iconEl ui.Element

	btn := ui.ButtonBase().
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
			s.Padding(0, settingsSidebarInnerPadX, 0, settingsSidebarInnerPadX),
			s.Radius(10),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(settingsSidebarIconGap),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsNavTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if w.selectedPage.Get() == page.ID {
					return s.Of(
						s.Background(sc.mutedBg),
						s.TextColor(sc.textPrimary),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.textSecondary),
					s.Hover(s.Background(sc.hoverBg), s.TextColor(sc.textPrimary)),
				)
			}),
		)

	btn.OnHover(func(in bool) {
		rowHovered = in
		if iconEl.Valid() {
			iconEl.Repaint()
		}
	})

	btn.Children(func() {
		iconEl = kubaiPageIconView(page.Icon, settingsSidebarIconBoxSize, func() bool { return rowHovered }).
			Role(ui.RoleNone).
			Label("Sidebar Icon " + page.ID)
		ui.Text(page.Title).
			Role(ui.RoleNone).
			Label("Sidebar Label " + page.ID).
			Style(
				s.FontSize(13),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					if w.selectedPage.Get() == page.ID {
						return s.FontWeight(s.Semibold)
					}
					return s.FontWeight(s.Medium)
				}),
			)
	})
}

func (w *SettingsWindow) renderSection(sec *Section, colors func() kubaiColors) {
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
			ui.Box().Style(
				s.Width(s.Fill),
				s.Padding(0, 0, 0, settingsCardInnerRailX),
			).Children(func() {
				ui.Text(sec.Title).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.3),
					s.Dynamic(func() s.Attr {
						return s.TextColor(colors().textSecondary)
					}),
				)
			})
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			rc := &renderCtx{
				colors:       colors,
				highlightKey: w.highlightKey,
				disabled:     sec.Disabled,
			}

			for gi, grp := range groups {
				items := grp
				hasIcons := false
				for _, it := range items {
					if it.Icon != "" {
						hasIcons = true
						break
					}
				}
				cardRC := *rc
				cardRC.iconColumn = hasIcons
				inset := settingsCardPadX
				if hasIcons {
					inset = settingsCardIconInset
				}
				ui.Column().
					Role(ui.RoleNone).
					Label(fmt.Sprintf("Settings Card %s %d", secID, gi)).
					Style(
						s.Width(s.Fill),
						s.Radius(12),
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
							renderInsetHairline(&cardRC, inset, item.Title)
						}
						item.Render(&cardRC)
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

func (w *SettingsWindow) renderSearchResults(query string, colors func() kubaiColors) {
	results := w.searchIndex.Search(query)
	ui.ScrollView().Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Padding(6, settingsContentPadX, 32, settingsContentPadX),
		s.Gap(12),
	).Children(func() {
		if len(results) == 0 {
			ui.Column().
				Role(ui.RoleNone).
				Label("Settings Search Empty Card").
				Style(
					s.Width(s.Fill),
					s.Padding(40, 20),
					s.Radius(12),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
				kubaiPageIconView("search", 28, nil)
				ui.Text("No matching settings").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
					return s.TextColor(colors().textPrimary)
				}))
				ui.Text("Try another keyword such as \"HDR\", \"yt-dlp\", \"screenshot\", or \"shortcut\".").Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
				)
			})
			return
		}

		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(8),
			s.Padding(0, 0, 0, settingsCardInnerRailX),
		).Children(func() {
			ui.Text(fmt.Sprintf("%d matching settings", len(results))).
				Label("Settings Search Results Count").
				Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
				)
		})

		ui.Column().
			Role(ui.RoleNone).
			Label("Settings Search Results Card").
			Style(
				s.Width(s.Fill),
				s.Radius(12),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
			for i, entry := range results {
				if i > 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(0, settingsCardPadX, 0, settingsCardIconInset)).Children(func() {
						ui.Divider().Style(s.Dynamic(func() s.Attr {
							return s.Background(colors().hairline)
						}))
					})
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
					s.Padding(12, settingsCardPadX),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						return s.Hover(s.Background(colors().hoverBg))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
						ui.Box().Style(
							s.Width(settingsCardIconBoxSize),
							s.Height(settingsCardIconBoxSize),
							s.Align(s.Start),
							s.Justify(s.Center),
							s.NoShrink(true),
						).Children(func() {
							kubaiPageIconView(e.PageIcon, 18, nil)
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(e.Title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
								return s.TextColor(colors().textPrimary)
							}))
							if e.Description != "" {
								ui.Text(e.Description).Style(s.FontSize(11.5), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
									return s.TextColor(colors().textSecondary)
								}))
							}
						})
						crumb := e.PageTitle
						if e.Section != "" {
							crumb += " › " + e.Section
						}
						ui.Badge(crumb).Style(kubaiBadgeStyle(colors, ""), s.NoShrink(true))
					})
				})
			}
		})
	})
}

func sectionID(pageID, title string) string {
	return pageID + ":" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(title), " ", "-"))
}
