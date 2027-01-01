package welcome

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// meMediaCardAction is shared by the corner buttons, context menu and TV menu.
type meMediaCardAction struct {
	Label   string
	Tooltip string
	Icon    string
	Danger  bool
	OnClick func()
}

// meMediaCardBadge describes a compact overlay pill rendered inside a card's
// 16:9 preview thumbnail (top-left status pill or bottom-right metric pill).
type meMediaCardBadge struct {
	Label string
	Text  string
	Tone  string // "", "brand", "positive", "danger"
}

// meMediaCardConfig configures a single card rendered by renderMeMediaCard,
// standardized on BeePlayer's Recents 16:9 grid card layout and motion language.
type meMediaCardConfig struct {
	FocusID          string
	Label            string
	Tooltip          string
	ThumbLabel       string
	TitleLabel       string
	PlayOverlayLabel string
	PlayLabel        string // Set when clicking the card starts playback.
	DetailID         string // Linked library item for history and downloads.
	Favorite         *MediaCard
	OnClick          func(btn ui.Element)

	Thumb        *ui.Signal[artworkSlot]
	FallbackIcon string

	TopLeftBadge     *meMediaCardBadge
	BottomRightBadge *meMediaCardBadge
	ProgressRatio    float32
	ProgressTone     string // "", "brand", "muted"

	Title          string
	Subtitle       string
	SubtitleDanger bool

	Actions        []meMediaCardAction
	AlwaysShowActs bool
}

func (w *WelcomeWindow) attachMeCardMenu(card, btn ui.Element, cfg meMediaCardConfig, activate func()) {
	var mediaMenu func(*ui.Menu)
	if cfg.Favorite != nil && cfg.Favorite.ID != "" {
		mediaMenu = w.mediaCardMenu(btn, *cfg.Favorite)
	}
	card.ContextMenu(func(m *ui.Menu) {
		hasItems := false
		if mediaMenu != nil {
			mediaMenu(m)
			hasItems = true
		}
		if cfg.PlayLabel != "" {
			m.Item(cfg.PlayLabel).OnClick(activate)
			hasItems = true
		}
		if cfg.DetailID != "" && w.deps.Library != nil {
			m.Item(i18n.T("welcome.spotlight.details")).OnClick(func() { w.OpenDetail(cfg.DetailID) })
			hasItems = true
		}
		for _, act := range cfg.Actions {
			if act.Danger && hasItems {
				m.Separator()
			}
			item := m.Item(firstNonEmptyStr(act.Tooltip, act.Label)).OnClick(act.OnClick)
			if act.Danger {
				item.Danger()
			}
			hasItems = true
		}
	})
}

// Clearing a collection needs a deliberate second choice. After the trigger
// disappears, return to the current tab, even if the list is now empty.
func (w *WelcomeWindow) meClearButton(key, label string, colors func() studio.Colors, clear func()) ui.Element {
	if !w.isBigScreen() {
		return ui.ButtonBase().Label(label).OnClick(clear)
	}
	open := ui.NewSignal(false)
	btn := w.tvButton("header:"+key, func() { open.Set(true) }).Label(label)
	studio.AttachMenu(btn, open, label+" Menu", 340, colors, func(m *studio.MenuBuilder) {
		m.BindTVItems(w.bindTVMenu(open))
		m.Item(i18n.T("common.cancel"), false, func() {})
		m.Item(label, true, func() {
			scope := w.currentFocusScope()
			w.rememberFocus(scope, "tab:Me Section Tabs:"+string(w.meTab.Peek()))
			w.tvPending = scope
			clear()
		})
	})
	return btn.Role(ui.RoleButton).OnKey(w.tvKey)
}

func (w *WelcomeWindow) meTVActions(key, title string, actions []meMediaCardAction, colors func() studio.Colors) {
	open := ui.NewSignal(false)
	label := i18n.T("welcome.detail.moreActions") + " " + title
	btn := w.tvButton("more:"+key, func() { open.Set(true) }).Label(label).
		Style(tvTactileIconBtnStyle(colors), s.Width(46), s.Height(46), s.MinHeight(46), s.Radius(23))
	btn.Children(func() { welcomeMoreDotsIcon(21, studio.PrimaryIconColor) })
	studio.AttachMenu(btn, open, label+" Menu", 340, colors, func(m *studio.MenuBuilder) {
		m.BindTVItems(w.bindTVMenu(open))
		if actions[0].Danger {
			m.Item(i18n.T("common.cancel"), false, func() {})
		}
		for _, act := range actions {
			m.Item(firstNonEmptyStr(act.Tooltip, act.Label), act.Danger, func() {
				if act.Danger {
					scope := w.currentFocusScope()
					w.rememberFocus(scope, key)
					w.tvPending = scope
				}
				act.OnClick()
			})
		}
	})
	btn.Role(ui.RoleButton).OnKey(w.tvKey)
}

// resolveMeCardArtwork resolves a 16:9 card thumbnail using WelcomeWindow's
// shared artwork cache, preferring hero/backdrop artwork, then poster artwork,
// and finally a local history frame thumbnail.
func (w *WelcomeWindow) resolveMeCardArtwork(
	viewCtx context.Context,
	backdropKey string,
	posterKey string,
	histEntry *model.HistoryEntry,
) *ui.Signal[artworkSlot] {
	if backdropKey != "" {
		return w.loadHeroArtwork(viewCtx, backdropKey, true)
	}
	if posterKey != "" {
		return w.loadCardArtwork(viewCtx, posterKey)
	}
	if histEntry != nil {
		return w.loadHistoryArtwork(viewCtx, *histEntry)
	}
	return ui.NewSignal(artworkSlot{})
}

// renderMeMediaGrid renders a responsive Recents-standard 16:9 media card section
// shared across Recents, Favorites, and Offline Downloads on the Me page.
func (w *WelcomeWindow) renderMeMediaGrid(
	gridLabel string,
	sectionTitle string,
	count int,
	actionLabel string,
	onAction func(),
	colors func() studio.Colors,
	renderCards func(),
) {
	renderGrid := func() {
		ui.Box().
			Label(gridLabel).
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(150))),
							s.GapX(10),
							s.GapY(12),
						)
					}
					if tk := w.layoutTokens(); tk.BigScreen {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(tk.Card.VideoWidth))),
							s.GapX(tk.Space.GridGap),
							s.GapY(tk.Space.GridGap),
						)
					}
					return s.Of(
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(190))),
						s.GapX(12),
						s.GapY(12),
					)
				}),
			).Children(renderCards)
	}

	if sectionTitle == "" {
		renderGrid()
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		w.sectionHeader(sectionTitle, count, actionLabel, onAction, colors)
		renderGrid()
	})
}

func renderMeCardBadgePill(badge *meMediaCardBadge, posAttr s.Attr, colors func() studio.Colors, layoutTokens func() studio.LayoutTokens) {
	if badge == nil || badge.Text == "" {
		return
	}
	box := ui.Box().
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			posAttr,
			s.ZIndex(2),
			s.Padding(1.5, 5),
			s.Radius(4),
			s.Dynamic(func() s.Attr {
				sc := colors()
				switch badge.Tone {
				case "brand":
					return s.Background(sc.Brand.Alpha(0.88))
				case "positive":
					return s.Background(sc.Positive.Alpha(0.88))
				case "danger":
					return s.Background(sc.Danger.Alpha(0.88))
				default:
					return s.Background(s.RGBA(0, 0, 0, 0.58))
				}
			}),
		)
	if badge.Label != "" {
		box.Label(badge.Label)
	}
	box.Children(func() {
		ui.Text(badge.Text).
			Role(ui.RoleNone).
			Style(
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.TextColor(s.RGBA(255, 255, 255, 0.94)),
				s.Dynamic(func() s.Attr {
					if tk := layoutTokens(); tk.BigScreen {
						return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
					}
					return s.FontSize(10)
				}),
			)
	})
}

// renderMeMediaCard renders one unified 16:9 media card matching BeePlayer's
// Recents visual standard: 16:9 preview frame, subtle bottom scrim, optional
// Liquid Glass play indicator, overlay pills, 2.5px bottom progress track,
// 2-line title + 1-line muted subtitle, and top-right circular micro-actions.
func (w *WelcomeWindow) renderMeMediaCard(cfg meMediaCardConfig, colors func() studio.Colors) {
	ratio := cfg.ProgressRatio
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}

	label := cfg.Label
	if label == "" {
		label = cfg.Title
	}
	tooltip := cfg.Tooltip
	if tooltip == "" {
		tooltip = cfg.Title
	}
	fallbackIcon := cfg.FallbackIcon
	if fallbackIcon == "" {
		fallbackIcon = "video"
	}

	key := "media:" + cfg.FocusID
	tvActions := w.isBigScreen() && len(cfg.Actions) > 0
	wrapperStyle, buttonStyle := s.Attr{}, s.Width(s.Fill)
	if tvActions {
		wrapperStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10))
		buttonStyle = s.Of(s.Grow(1), s.Basis(0))
	}
	cardHovered := ui.NewSignal(false)
	cardFocused := ui.NewSignal(false)

	card := ui.Box().
		OnHover(cardHovered.Set).
		Style(wrapperStyle,
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.MinWidth(0),
		)
	card.Children(func() {
		var cardBtn ui.Element
		activate := func() {
			if cfg.OnClick != nil {
				cfg.OnClick(cardBtn)
			}
		}
		cardBtn = ui.ButtonBase().FocusRing(false).Label(label).OnClick(activate)
		// Include the corner buttons, which are siblings of the main button.
		w.bindAgentCard(cardBtn, cfg.Title)
		w.attachMeCardMenu(card, cardBtn, cfg, activate)
		w.registerFocusElement(w.currentFocusScope(), key, cardBtn, false, activate)
		if !w.isBigScreenPeek() {
			cardBtn.Tooltip(tooltip)
		}
		cardBtn.OnFocus(func(in bool) {
			cardFocused.Set(in)
			if in && w.isBigScreenPeek() {
				w.rememberFocus(w.currentFocusScope(), key)
				// Cancelling or retrying moves the same task into a different section.
				w.scrollFocusedIntoView(cardBtn)
			}
		}).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				buttonStyle,
				s.MinWidth(0),
				s.Gap(6),
				s.Cursor(s.CursorPointer),
				ui.Animate(detailCardTransition),
				s.Dynamic(func() s.Attr {
					return studio.BigScreenFocusCardLiftAttr(w.layoutTokens(), cardFocused.Get())
				}),
			).Children(func() {
			// 16:9 Thumbnail preview surface
			thumbBox := ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(8),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						if tk.BigScreen && cardFocused.Get() {
							return s.Of(
								s.Radius(tk.Card.Radius),
								s.BorderWidth(0),
								s.Background(sc.TileSurface),
								studio.BigScreenFocusShadow(sc, tk),
							)
						}
						if cardHovered.Get() {
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				)
			if cfg.ThumbLabel != "" {
				thumbBox.Label(cfg.ThumbLabel)
			}
			thumbBox.Children(func() {
				hasThumb := func() bool {
					return cfg.Thumb != nil && cfg.Thumb.Get().Ready()
				}
				ui.Show(hasThumb, func() {
					ui.Image(func() ui.ImageSource { return cfg.Thumb.Get().bmp }).
						Fit(ui.Cover).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					ui.Show(func() bool { return cfg.Thumb != nil && cfg.Thumb.Get().Loading() }, func() {
						artworkSpinner(20)
					}, func() {
						welcomeLineIcon(fallbackIcon, 20, 1.5, studio.SubtleIconColor)
					})
				})

				// Bottom dark gradient scrim (only over artwork so placeholders stay crisp)
				ui.Show(hasThumb, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(44),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.56), At: 1.0},
								},
							}),
						)
				})

				// Center Liquid Glass play indicator for direct-playback cards
				if cfg.PlayLabel != "" && cfg.PlayOverlayLabel != "" {
					w.renderCardPlayOverlay(cfg.PlayOverlayLabel, cardHovered.Get, 38)
				}

				if cfg.TopLeftBadge != nil {
					renderMeCardBadgePill(cfg.TopLeftBadge, s.Of(s.Top(5), s.Left(5)), colors, w.layoutTokens)
				}

				if cfg.BottomRightBadge != nil {
					bottomInset := float32(5)
					if ratio > 0 {
						bottomInset = 7
					}
					renderMeCardBadgePill(cfg.BottomRightBadge, s.Of(s.Right(5), s.Bottom(bottomInset)), colors, w.layoutTokens)
				}

				if ratio > 0 {
					pct := max(ratio*100, float32(3))
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.ZIndex(3),
							s.Height(2.5),
							s.Background(s.RGBA(0, 0, 0, 0.35)),
						).Children(func() {
						ui.Box().Style(
							s.Width(s.Percent(pct)),
							s.Height(2.5),
							s.Dynamic(func() s.Attr {
								sc := colors()
								switch cfg.ProgressTone {
								case "brand":
									return s.Background(sc.Brand)
								case "muted":
									return s.Background(sc.TextMuted.Alpha(0.70))
								default:
									return s.Background(studio.AccentBlue)
								}
							}),
						)
					})
				}

				studio.RenderBigScreenFocusRingOverlay(
					func() bool { return w.isBigScreen() && cardFocused.Get() },
					func() float32 { return w.layoutTokens().Card.Radius },
					colors,
				)
			})

			// Bottom text metadata: 2-line title + 1-line subtitle
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Overflow(s.Clip), s.Align(s.Start), s.Gap(2)).Children(func() {
				titleEl := ui.Text(cfg.Title).
					Role(ui.RoleNone).
					Style(
						s.Width(s.Fill),
						s.LineHeight(1.32),
						s.MaxLines(2),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(12.5)
							if w.isBigScreen() {
								fs = w.scaleTokens().CardTitleFontSize
							}
							if cardHovered.Get() || w.isBigScreen() {
								return s.Of(s.FontSize(fs), s.FontWeight(s.Semibold), s.TextColor(colors().TextPrimary))
							}
							return s.Of(s.FontSize(fs), s.FontWeight(s.Medium), s.TextColor(colors().TextPrimary))
						}),
					)
				if cfg.TitleLabel != "" {
					titleEl.Label(cfg.TitleLabel)
				}
				if cfg.Subtitle != "" {
					ui.Text(cfg.Subtitle).Style(
						s.Width(s.Fill),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.FontFeatures("tnum"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11)
							if w.isBigScreen() {
								fs = w.scaleTokens().SecondaryFontSize
							}
							if cfg.SubtitleDanger {
								return s.Of(s.FontSize(fs), s.TextColor(colors().Danger))
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
						}),
					)
				}
			})
		})

		if tvActions {
			w.meTVActions(key, cfg.Title, cfg.Actions, colors)
			return
		}

		// Top-right circular micro-actions (Recents standard)
		if len(cfg.Actions) > 0 {
			ui.Row().
				Style(
					s.Position(s.Absolute),
					s.Top(6),
					s.Right(6),
					s.ZIndex(3),
					s.Gap(4),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						if cfg.AlwaysShowActs || cardHovered.Get() {
							return s.Opacity(1)
						}
						return s.Opacity(0)
					}),
				).Children(func() {
				for _, action := range cfg.Actions {
					act := action
					tip := act.Tooltip
					if tip == "" {
						tip = act.Label
					}
					ui.ButtonBase().
						FocusRing(false).
						Label(act.Label).
						Tooltip(tip).
						OnClick(func() {
							if act.OnClick != nil {
								act.OnClick()
							}
						}).
						Style(
							s.Width(20),
							s.Height(20),
							s.Radius(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if act.Danger {
									return s.Of(
										s.Background(s.RGBA(0, 0, 0, 0.60)),
										s.Hover(s.Background(colors().Danger.Alpha(0.88))),
									)
								}
								return s.Of(
									s.Background(s.RGBA(0, 0, 0, 0.60)),
									s.Hover(s.Background(s.RGBA(0, 0, 0, 0.80))),
								)
							}),
						).Children(func() {
						welcomeLineIcon(act.Icon, 11, 1.8, func(bool) s.Color { return s.Hex("#FFFFFF") })
					})
				}
			})
		}
	})
}
