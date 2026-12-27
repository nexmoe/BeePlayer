package welcome

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	welcomeSourcePluginDocsURL = "https://github.com/nexmoe/BeePlayer/blob/main/skills/beeplayer-plugin-dev/SKILL.md"
)

func sourcesT(key, fallbackEN, fallbackZH string) string {
	v := i18n.T(key)
	if v == "" || v == key {
		return welcomeText(fallbackEN, fallbackZH)
	}
	return v
}

func (w *WelcomeWindow) openPluginsSettings() {
	if w.deps.Actions.OpenSettingsWindow != nil {
		w.deps.Actions.OpenSettingsWindow("plugin")
	}
}

func sourcesIconWellBg(sc studio.Colors) s.Color {
	if sc.Dark {
		return s.RGBA(255, 255, 255, 0.06)
	}
	return s.RGBA(0, 0, 0, 0.05)
}

func (w *WelcomeWindow) renderSourcesView(_ context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavSources)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Sources Hub").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Gap(24),
			s.Dynamic(func() s.Attr {
				px := currentPagePadX()
				return s.Padding(PagePadTop, px, PagePadBottom, px)
			}),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			srcs := w.sources()
			schemas := w.pluginSourceSchemas()

			ui.Column().Style(s.Width(s.Fill), s.Gap(24)).Children(func() {
				if len(srcs) == 0 {
					w.renderSourcesPageIntro(colors)
				} else {
					w.renderSourcesConnectedGrid(srcs, colors)
				}

				w.renderSourcesQuickConnectGrid(len(srcs) == 0, colors)
				w.renderSourcesPluginSection(schemas, colors)
			})
		})
	})
}

// renderSourcesPageIntro renders a clean editorial title row when no sources are configured yet.
func (w *WelcomeWindow) renderSourcesPageIntro(colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Sources Page Intro").
		Style(
			s.Width(s.Fill),
			s.Padding(4, 0, 0, 0),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(16),
			s.Wrap(true),
		).Children(func() {
		ui.Column().Style(
			s.Grow(1),
			s.Align(s.Start),
			s.Gap(5),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.MinWidth(200)
				}
				return s.MinWidth(260)
			}),
		).Children(func() {
			ui.Text(sourcesT("welcome.sources.heroTitle", "Media Sources", "媒体片源")).Style(
				s.FontSize(22),
				s.FontWeight(s.Bold),
				s.LetterSpacing(-0.35),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			ui.Text(sourcesT(
				"welcome.sources.heroDesc",
				"Connect local folders, cloud storage, NAS shares, media servers, or source plugins to build your poster wall.",
				"连接本地文件夹、云存储、NAS、媒体服务器或片源插件，自动构建统一海报墙。",
			)).Style(
				s.FontSize(13),
				s.LineHeight(1.48),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
		})

		addLabel := sourcesT("welcome.sources.addBtn", "Add Source", "添加片源")
		ui.ButtonBase().
			Label(addLabel).
			OnClick(func() { w.openAddSourceModal() }).
			Style(aboutPrimaryPillStyle(colors), s.Height(34), s.MinHeight(34), s.Radius(17), s.Padding(0, 16)).
			Children(func() {
				welcomeLineIcon("plus", 14, 2.0, func(dark bool) s.Color {
					if dark {
						return studio.DarkColors.PrimaryText
					}
					return studio.LightColors.PrimaryText
				})
				ui.Text(addLabel).Role(ui.RoleNone).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().PrimaryText) }),
				)
			})
	})
}

// renderSourcesConnectedGrid renders configured sources as substantial 2-column soft tonal cards.
func (w *WelcomeWindow) renderSourcesConnectedGrid(srcs []SourceItem, colors func() studio.Colors) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		w.sectionHeader(
			sourcesT("welcome.sources.connectedTitle", "Connected Sources", "已连接片源"),
			len(srcs),
			sourcesT("welcome.sources.addBtn", "Add Source", "添加片源"),
			func() { w.openAddSourceModal() },
			colors,
		)

		ui.Box().
			Role(ui.RoleNone).
			Label("Sources Connected Grid").
			Style(
				s.Width(s.Fill),
				s.GapX(14),
				s.GapY(14),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260)))
					}
					return s.Columns(s.RepeatAutoFill(s.Fr(1).Min(320)))
				}),
			).Children(func() {
			for _, src := range srcs {
				w.renderSourcesHubCard(src, colors)
			}
		})
	})
}

func (w *WelcomeWindow) renderSourcesHubCard(item SourceItem, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)

	ui.Row().
		Label("Source Row "+item.ID).
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Radius(14),
			s.BorderWidth(0),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(12),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				pad := s.Padding(16, 18)
				if isCompactLayout() {
					pad = s.Of(s.Padding(12, 14), s.Wrap(true))
				}
				return s.Of(
					pad,
					s.Background(aboutSoftCardBg(sc)),
					s.Hover(s.Background(sc.HoverBg)),
				)
			}),
		).Children(func() {
		// Main clickable area -> opens source directory browser
		ui.ButtonBase().
			Label(item.Name).
			Tooltip(sourceRowTooltip(item)).
			OnClick(func() { w.OpenSource(item.ID) }).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(14),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(42),
					s.Height(42),
					s.Radius(11),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr { return s.Background(sourcesIconWellBg(colors())) }),
				).Children(func() {
				sourceLayeredIcon(item.Kind, 24, hovered.Get)
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
					ui.Text(item.Name).
						Role(ui.RoleNone).
						Label("Source Row Title " + item.ID).
						Style(
							s.MinWidth(0),
							s.FontSize(14),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					w.renderSourceStatusBadge(item, colors)
				})

				switch item.Status {
				case SourceScanning:
					prog := effectiveScanProgress(item)
					ui.Text(formatScanProgressText(prog)).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Brand) }),
					)
				case SourceError:
					errText := strings.TrimSpace(item.LastError)
					if errText == "" {
						errText = i18n.T("welcome.sources.statusError")
					} else {
						errText = i18n.T("welcome.sources.statusError") + " · " + errText
					}
					ui.Text(errText).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
					)
				default:
					parts := []string{sourceKindBadgeLabel(item.Kind)}
					if ep := strings.TrimSpace(item.Endpoint); ep != "" {
						parts = append(parts, ep)
					}
					if item.ItemCount > 0 {
						parts = append(parts, i18n.Tf("welcome.sources.itemCount", map[string]any{"count": item.ItemCount}))
					}
					if rel := formatRelativeScanTime(item.LastScanAt); rel != "" {
						parts = append(parts, rel)
					}
					ui.Text(strings.Join(parts, " · ")).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			})
		})

		// Clean trailing actions: Refresh (when scannable) + Edit
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			if !item.ScanDisabled {
				ui.ButtonBase().
					Label(i18n.T("welcome.action.rescan") + " " + item.Name).
					Tooltip(i18n.T("welcome.action.rescan")).
					OnClick(func() { w.triggerRescanSource(item.ID) }).
					Style(aboutQuietPillStyle(colors, 28), s.Width(28), s.Padding(0)).
					Children(func() {
						welcomeLineIcon("refresh", 13, 1.8, studio.MutedIconColor)
					})
			}

			editLabel := sourcesT("welcome.sources.editBtn", "Edit", "编辑")
			ui.ButtonBase().
				Label(editLabel + " " + item.Name).
				Tooltip(editLabel).
				OnClick(func() { w.openEditSourceModal(item) }).
				Style(aboutQuietPillStyle(colors, 28), s.Padding(0, 11)).
				Children(func() {
					ui.Text(editLabel).Role(ui.RoleNone).Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				})
		})

		// Subtle bottom-edge progress bar while scanning
		if item.Status == SourceScanning {
			prog := effectiveScanProgress(item)
			ui.Box().
				Role(ui.RoleNone).
				Label("Source Card Progress "+item.ID).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(2.5),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
				).Children(func() {
				if prog.ScrapeTotal > 0 {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Height(2.5),
							s.Width(s.Percent(scrapeProgressPercent(prog))),
							s.Dynamic(func() s.Attr { return s.Background(colors().Brand) }),
						)
				} else {
					renderIndeterminateBar(2.5, colors)
				}
			})
		}
	})
}

func (w *WelcomeWindow) renderSourceStatusBadge(item SourceItem, colors func() studio.Colors) {
	if item.Status == SourceScanning {
		prog := effectiveScanProgress(item)
		badgeText := formatSidebarScanBadgeText(prog)
		ui.Row().
			Role(ui.RoleNone).
			Label("Source Scanning Badge " + item.ID).
			Style(
				s.Height(18),
				s.Padding(0, 6),
				s.Radius(9),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Brand.Alpha(0.14)),
						s.TextColor(sc.Brand),
					)
				}),
			).Children(func() {
			renderPulsingDot(4.5, func() s.Color { return colors().Brand })
			ui.Text(badgeText).Style(
				s.FontSize(10.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
			)
		})
		return
	}

	dotColor := func() s.Color {
		sc := colors()
		switch item.Status {
		case SourceOffline:
			return sc.TextMuted
		case SourceError:
			return sc.Danger
		default:
			return sc.Positive
		}
	}
	dot := ui.Box().
		Role(ui.RoleNone).
		Label("Source Status " + item.ID).
		Style(
			s.Width(6.5),
			s.Height(6.5),
			s.Radius(3.25),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.Background(dotColor()) }),
		)
	if item.Status == SourceError {
		errTip := strings.TrimSpace(item.LastError)
		if errTip == "" {
			errTip = i18n.T("welcome.sources.statusError")
		}
		dot.Tooltip(errTip)
	}
}

// renderSourcesQuickConnectGrid renders all built-in protocols in one unified,
// compact card grid (icon + label, zero duplicate pills or truncated descriptions).
func (w *WelcomeWindow) renderSourcesQuickConnectGrid(isEmpty bool, colors func() studio.Colors) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		if !isEmpty {
			w.sectionHeader(
				sourcesT("welcome.sources.quickConnectTitle", "Add More Sources", "添加更多片源"),
				0,
				"",
				nil,
				colors,
			)
		}

		ui.Box().
			Role(ui.RoleNone).
			Label("Sources Quick Connect Grid").
			Style(
				s.Width(s.Fill),
				s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(140))),
							s.GapX(8),
							s.GapY(8),
						)
					}
					return s.Of(
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(160))),
						s.GapX(10),
						s.GapY(10),
					)
				}),
			).Children(func() {
			for _, k := range AllConfigurableSourceKinds {
				kind := k
				hovered := ui.NewSignal(false)
				title := sourceKindBadgeLabel(kind)
				if kind == SourceLocal {
					title = sourcesT("welcome.sources.preset.localTitle", "Local Folder", "本地文件夹")
				}
				ui.ButtonBase().
					Label("Quick Connect " + string(kind)).
					OnHover(hovered.Set).
					OnClick(func() { w.openAddSourceModalForKind(kind) }).
					Style(
						s.Width(s.Fill),
						s.Padding(12, 14),
						s.Radius(12),
						s.BorderWidth(0),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Gap(10),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.Background(aboutSoftCardBg(sc)),
								s.Hover(s.Background(sc.HoverBg)),
							)
						}),
					).Children(func() {
					sourceLayeredIcon(kind, 20, hovered.Get)
					ui.Text(title).Role(ui.RoleNone).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				})
			}
		})
	})
}

// renderSourcesPluginSection renders a calm, well-proportioned card for installed source plugins
// and welcoming community plugin development (matching About's borderless tonal card language).
func (w *WelcomeWindow) renderSourcesPluginSection(schemas []PluginSourceSchema, colors func() studio.Colors) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		w.sectionHeader(
			sourcesT("welcome.sources.pluginsSectionTitle", "Source Plugins", "片源插件"),
			len(schemas),
			sourcesT("welcome.sources.managePluginsBtn", "Manage Plugins", "管理插件"),
			func() { w.openPluginsSettings() },
			colors,
		)

		// Installed source plugin providers rendered as a standalone card grid
		// matching the exact compact card style of "Add More Sources" above.
		if len(schemas) > 0 {
			ui.Box().
				Role(ui.RoleNone).
				Label("Installed Source Plugins Grid").
				Style(
					s.Width(s.Fill),
					s.Align(s.Stretch),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.Of(
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(140))),
								s.GapX(8),
								s.GapY(8),
							)
						}
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(160))),
							s.GapX(10),
							s.GapY(10),
						)
					}),
				).Children(func() {
				for _, sch := range schemas {
					schema := sch
					hovered := ui.NewSignal(false)
					name := firstNonEmptyStr(schema.Label, schema.PluginID, sourceKindBadgeLabel(SourcePlugin))
					ui.ButtonBase().
						Label("Plugin Source Provider " + schema.PluginID).
						OnHover(hovered.Set).
						OnClick(func() { w.openAddPluginSourceModal(schema) }).
						Style(
							s.Width(s.Fill),
							s.Padding(12, 14),
							s.Radius(12),
							s.BorderWidth(0),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Gap(10),
							s.Cursor(s.CursorPointer),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								sc := colors()
								return s.Of(
									s.Background(aboutSoftCardBg(sc)),
									s.Hover(s.Background(sc.HoverBg)),
								)
							}),
						).Children(func() {
						sourceLayeredIcon(SourcePlugin, 20, hovered.Get)
						ui.Text(name).Role(ui.RoleNone).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					})
				}
			})
		}

		aboutSoftCard("Sources Plugin Ecosystem", colors, s.Attr{}, func() {
			// Top row: icon well + inviting title/description + action pills
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(16),
				s.Wrap(true),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Padding(16, 16)
					}
					return s.Padding(20, 22, 18, 22)
				}),
			).Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(44),
						s.Height(44),
						s.Radius(12),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.Background(sourcesIconWellBg(colors())) }),
					).Children(func() {
					sourceLayeredIcon(SourcePlugin, 26, nil)
				})

				ui.Column().Style(
					s.Grow(1),
					s.Align(s.Start),
					s.Gap(4),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.MinWidth(180)
						}
						return s.MinWidth(240)
					}),
				).Children(func() {
					ui.Text(sourcesT(
						"welcome.sources.pluginBannerTitle",
						"Build Custom Source Plugins for BeePlayer",
						"欢迎开发片源插件，连接更多媒体世界",
					)).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.LetterSpacing(-0.15),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(sourcesT(
						"welcome.sources.pluginBannerDesc",
						"Connect cloud drives, private sites, podcasts, or custom protocols with lightweight JavaScript plugins — integrated with BeePlayer's poster wall and playback.",
						"无论是网盘、私有站点、播客还是自定义协议，都可以通过轻量 JavaScript 插件快速接入，开箱即用统一海报墙、刮削与原生播放。",
					)).Style(
						s.FontSize(12.5),
						s.LineHeight(1.48),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					manageLabel := sourcesT("welcome.sources.managePluginsBtn", "Manage Plugins", "管理插件")
					ui.ButtonBase().
						Label(manageLabel).
						OnClick(func() { w.openPluginsSettings() }).
						Style(aboutPrimaryPillStyle(colors)).
						Children(func() {
							ui.Text(manageLabel).Role(ui.RoleNone).Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().PrimaryText) }),
							)
						})

					docsLabel := sourcesT("welcome.sources.pluginBannerDocsBtn", "Dev Guide", "开发文档")
					ui.ButtonBase().
						Label(docsLabel).
						OnClick(func() { w.openAboutExternalURL(welcomeSourcePluginDocsURL) }).
						Style(aboutQuietPillStyle(colors, 32), s.Padding(0, 12), s.Gap(5)).
						Children(func() {
							welcomeLineIcon("external", 12, 1.8, studio.MutedIconColor)
							ui.Text(docsLabel).Role(ui.RoleNone).Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
						})
				})
			})

			ui.Divider().Role(ui.RoleNone).Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
			)

			// Calm 3-column developer highlights strip
			highlights := []struct {
				title string
				desc  string
			}{
				{
					title: sourcesT("welcome.sources.pluginCap1Title", "beeplayer.source API", "beeplayer.source 接口"),
					desc:  sourcesT("welcome.sources.pluginCap1Desc", "Pure JS runtime, zero native build required.", "纯 JavaScript 编写，无需编译原生代码"),
				},
				{
					title: sourcesT("welcome.sources.pluginCap2Title", "Native Config Forms", "自动配置表单"),
					desc:  sourcesT("welcome.sources.pluginCap2Desc", "Declare schema fields to render native UI.", "声明字段即可自动生成原生设置界面"),
				},
				{
					title: sourcesT("welcome.sources.pluginCap3Title", "AI Agent Friendly", "AI Agent 友好"),
					desc:  sourcesT("welcome.sources.pluginCap3Desc", "Full TypeScript SDK and local hot-reload.", "提供完整 TypeScript SDK 与本地热重载"),
				},
			}
			ui.Box().
				Role(ui.RoleNone).
				Label("Sources Plugin Capabilities").
				Style(
					s.Width(s.Fill),
					s.GapX(18),
					s.GapY(10),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.Of(
								s.Padding(12, 16, 14, 16),
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(220))),
							)
						}
						return s.Of(
							s.Padding(14, 22, 16, 22),
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(200))),
						)
					}),
				).Children(func() {
				for _, hl := range highlights {
					h := hl
					ui.Column().Style(s.Align(s.Start), s.Gap(2)).Children(func() {
						ui.Text(h.title).Style(
							s.FontSize(12.5),
							s.FontWeight(s.Semibold),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
						ui.Text(h.desc).Style(
							s.FontSize(11.5),
							s.LineHeight(1.4),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
				}
			})
		})
	})
}
