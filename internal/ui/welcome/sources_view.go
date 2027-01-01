package welcome

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	welcomeSourcePluginDocsURL = "https://github.com/nexmoe/BeePlayer/blob/main/skills/beeplayer-plugin-dev/SKILL.md"

	sourcesSectionGap float32 = 32
)

func sourcesT(key, fallbackEN, fallbackZH string) string {
	v := i18n.T(key)
	if v == "" || v == key {
		return welcomeText(fallbackEN, fallbackZH)
	}
	return v
}

func (w *WelcomeWindow) openPluginsSettings() {
	w.OpenSettings("plugin")
}

func sourcesIconWellBg(sc studio.Colors) s.Color {
	if sc.Dark {
		return s.RGBA(255, 255, 255, 0.06)
	}
	return s.RGBA(0, 0, 0, 0.05)
}

func sourceKindWellBg(kind SourceKind, sc studio.Colors) s.Color {
	spec, ok := sourceIconSpecs[kind]
	if !ok {
		return sourcesIconWellBg(sc)
	}
	if sc.Dark {
		return spec.color.Alpha(0.14)
	}
	return spec.color.Alpha(0.11)
}

func sourceMatchesFilter(item SourceItem, filter SourcesFilter) bool {
	switch filter {
	case SourcesFilterLocal:
		return item.Kind == SourceLocal
	case SourcesFilterCloud:
		return item.Kind == SourceS3 || item.Kind == SourceWebDAV
	case SourcesFilterNAS:
		return item.Kind == SourceSMB || item.Kind == SourceNFS || item.Kind == SourceSFTP || item.Kind == SourceFTP
	case SourcesFilterMedia:
		return item.Kind == SourceJellyfin || item.Kind == SourceEmby || item.Kind == SourcePlex || item.Kind == SourceFnOS
	case SourcesFilterPlugin:
		return item.Kind == SourcePlugin
	case SourcesFilterIssue:
		return item.Status == SourceError || item.Status == SourceOffline
	default:
		return true
	}
}

func sourceMatchesQuery(item SourceItem, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	fields := []string{
		item.Name,
		item.Endpoint,
		string(item.Kind),
		sourceKindBadgeLabel(item.Kind),
		item.Config.LocalPath,
		item.Config.Endpoint,
		item.Config.Bucket,
		item.Config.Host,
		item.Config.Share,
		item.Config.ExportPath,
		item.Config.URL,
		item.Config.PluginID,
		item.LastError,
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func filterSourcesList(srcs []SourceItem, query string, filter SourcesFilter) []SourceItem {
	if strings.TrimSpace(query) == "" && (filter == "" || filter == SourcesFilterAll) {
		return srcs
	}
	out := make([]SourceItem, 0, len(srcs))
	for _, src := range srcs {
		if !sourceMatchesFilter(src, filter) {
			continue
		}
		if !sourceMatchesQuery(src, query) {
			continue
		}
		out = append(out, src)
	}
	return out
}

func countSourcesForFilter(srcs []SourceItem, filter SourcesFilter) int {
	if filter == "" || filter == SourcesFilterAll {
		return len(srcs)
	}
	n := 0
	for _, src := range srcs {
		if sourceMatchesFilter(src, filter) {
			n++
		}
	}
	return n
}

func sourceFilterOptionLabel(filter SourcesFilter) string {
	switch filter {
	case SourcesFilterLocal:
		return sourcesT("welcome.sources.filterLocal", "Local", "本地")
	case SourcesFilterCloud:
		return sourcesT("welcome.sources.filterCloud", "Cloud", "云存储")
	case SourcesFilterNAS:
		return sourcesT("welcome.sources.filterNAS", "Network", "网络共享")
	case SourcesFilterMedia:
		return sourcesT("welcome.sources.filterMedia", "Media Servers", "媒体服务器")
	case SourcesFilterPlugin:
		return sourcesT("welcome.sources.filterPlugin", "Plugins", "插件")
	case SourcesFilterIssue:
		return sourcesT("welcome.sources.filterIssue", "Attention", "异常")
	default:
		return sourcesT("welcome.sources.filterAll", "All", "全部")
	}
}

func (w *WelcomeWindow) openDeleteSourceDialog(src SourceItem) {
	if w.deleteSourceBusy.Peek() {
		return
	}
	w.deleteSourceErr.Set("")
	w.deleteSourceTarget.Set(src)
	w.deleteSourceOpen.Set(true)
}

func (w *WelcomeWindow) closeDeleteSourceDialog() {
	if w.deleteSourceBusy.Peek() {
		return
	}
	w.deleteSourceSeq.Add(1)
	w.deleteSourceOpen.Set(false)
	w.deleteSourceErr.Set("")
}

func (w *WelcomeWindow) confirmDeleteSource() {
	if w.deleteSourceBusy.Peek() {
		return
	}
	target := w.deleteSourceTarget.Peek()
	if target.ID == "" {
		w.closeDeleteSourceDialog()
		return
	}
	if w.deps.Sources == nil {
		w.finishDeleteSource(target.ID)
		return
	}
	seq := w.deleteSourceSeq.Add(1)
	w.deleteSourceErr.Set("")
	w.deleteSourceBusy.Set(true)
	sources := w.deps.Sources
	targetID := target.ID
	go func() {
		err := sources.RemoveSource(targetID)
		w.poster.post(func() {
			if w.deleteSourceSeq.Load() != seq {
				return
			}
			w.deleteSourceBusy.Set(false)
			if err != nil {
				w.deleteSourceErr.Set(err.Error())
				return
			}
			w.finishDeleteSource(targetID)
		})
	}()
}

func (w *WelcomeWindow) finishDeleteSource(targetID string) {
	w.deleteSourceOpen.Set(false)
	w.deleteSourceErr.Set("")
	if w.selectedNav.Peek() == SourceNavID(targetID) {
		w.SelectNav(NavSources)
	}
	remaining := w.sources()
	if len(remaining) == 0 {
		w.sourcesSearchQuery.Set("")
		w.sourcesFilter.Set(SourcesFilterAll)
	} else if curFilter := w.sourcesFilter.Peek(); curFilter != SourcesFilterAll && countSourcesForFilter(remaining, curFilter) == 0 {
		w.sourcesFilter.Set(SourcesFilterAll)
	}
	w.Refresh()
}

func (w *WelcomeWindow) availableSourcesFilters(srcs []SourceItem) []SourcesFilter {
	candidates := []SourcesFilter{
		SourcesFilterLocal,
		SourcesFilterCloud,
		SourcesFilterNAS,
		SourcesFilterMedia,
		SourcesFilterPlugin,
		SourcesFilterIssue,
	}
	out := make([]SourcesFilter, 0, len(candidates)+1)
	out = append(out, SourcesFilterAll)
	for _, cat := range candidates {
		if countSourcesForFilter(srcs, cat) > 0 {
			out = append(out, cat)
		}
	}
	return out
}

func (w *WelcomeWindow) sourcesHeaderFilterKey(srcs []SourceItem) string {
	if len(srcs) == 0 {
		return ""
	}
	filters := w.availableSourcesFilters(srcs)
	var b strings.Builder
	for i, f := range filters {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(string(f))
	}
	return b.String()
}

func (w *WelcomeWindow) renderSourcesHeaderLeft(colors func() studio.Colors) {
	ui.DynamicOn(func() string {
		_ = w.progressRev.Get()
		return w.sourcesHeaderFilterKey(w.sources())
	}, func(key string) {
		if key == "" {
			return
		}

		filters := w.availableSourcesFilters(w.sources())
		options := make([]tvTabOption, 0, len(filters))
		hasActive := false
		cur := w.sourcesFilter.Peek()
		for _, f := range filters {
			if f == cur {
				hasActive = true
			}
			options = append(options, tvTabOption{
				id:    string(f),
				label: sourceFilterOptionLabel(f),
			})
		}
		if !hasActive && cur != SourcesFilterAll {
			w.sourcesFilter.Set(SourcesFilterAll)
		}

		renderUnderlineSlidingTabBar(
			"Sources Category Tabs",
			options,
			func() string { return string(w.sourcesFilter.Get()) },
			func(id string) { w.sourcesFilter.Set(SourcesFilter(id)) },
			colors,
		)
	})
}

func (w *WelcomeWindow) renderSourcesHeaderRight(colors func() studio.Colors) {
	hasSources := func() bool {
		_ = w.progressRev.Get()
		return len(w.sources()) > 0
	}

	ui.Show(hasSources, func() {
		ui.Row().Style(
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Of(s.Width(s.Fill), s.MinWidth(0), s.Gap(8))
				}
				if vw := viewportWidth(); vw > 0 && vw < 1200 {
					return s.Of(s.NoShrink(true), s.Gap(6))
				}
				return s.Of(s.NoShrink(true), s.Gap(10))
			}),
		).Children(func() {
			w.renderSourcesSearchField(colors)
			w.renderMinimalAddSourceIconBtn(colors)
		})
	}, func() {
		ui.Show(isCompactLayout, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				w.renderMinimalAddSourceIconBtn(colors)
			})
		})
	})
}

func (w *WelcomeWindow) renderSourcesSearchField(colors func() studio.Colors) {
	studio.PillSearchField(w.sourcesSearchQuery, colors, studio.PillSearchFieldOptions{
		Label:       "Search Sources",
		Placeholder: sourcesT("welcome.sources.searchPlaceholder", "Search sources by name, address, or protocol…", "搜索片源名称、地址或协议…"),
		ClearLabel:  "Clear Source Search",
		ExtraStyle: s.Dynamic(func() s.Attr {
			vw := viewportWidth()
			tk := w.layoutTokens()
			if tk.BigScreen {
				return s.Of(
					s.Width(tk.Chrome.SearchWidth),
					s.Height(tk.Chrome.SearchHeight),
					s.MinHeight(tk.Chrome.SearchHeight),
					s.Radius(tk.Chrome.SearchHeight/2),
					s.FontSize(tk.Type.Body),
					s.Padding(4, 38, 4, 44),
					s.NoShrink(true),
					s.Focused(s.BorderWidth(tk.Focus.RingWidth), s.BorderColor(bigScreenFocusRingColor(colors()))),
				)
			}
			mobilePill := mobileHeaderSearchPillStyle(tk)
			switch layoutModeForWidth(vw) {
			case layoutCompact:
				return s.Of(s.Grow(1), s.MinWidth(0), mobilePill)
			case layoutMedium:
				return s.Of(s.Width(148), s.NoShrink(true), mobilePill)
			default:
				wPx := float32(256)
				if vw > 0 && vw < 1200 {
					wPx = 200
				}
				return s.Of(s.Width(wPx), s.NoShrink(true), mobilePill)
			}
		}),
	})
}

func (w *WelcomeWindow) renderSourcesView(_ context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavSources)
	wrapPadded := func(label string, fn func()) {
		col := ui.Column().
			Role(ui.RoleNone).
			Style(
				s.Width(s.Fill),
				s.Gap(14),
				s.Dynamic(func() s.Attr { return s.Padding(0, effectivePagePadRight(), 0, effectivePagePadLeft()) }),
			)
		if label != "" {
			col.Label(label)
		}
		col.Children(fn)
	}

	hub := ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Sources Hub").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Gap(sourcesSectionGap),
			s.Dynamic(func() s.Attr {
				return s.Padding(PagePadTop, 0, PagePadBottom+nativeDockScrollBottomInset(), 0)
			}),
		)
	studio.AttachTabSwipe(hub, studio.TabSwipeOptions{
		Enabled: func() bool { return platform.IsMobile() || isCompactLayoutPeek() },
		CanStep: func(delta int) bool {
			filters := w.availableSourcesFilters(w.sources())
			if len(filters) <= 1 {
				return false
			}
			cur := w.sourcesFilter.Peek()
			idx := slices.Index(filters, cur)
			if idx < 0 {
				idx = 0
			}
			next := idx + delta
			return next >= 0 && next < len(filters)
		},
		OnStep: func(delta int) {
			filters := w.availableSourcesFilters(w.sources())
			if len(filters) <= 1 {
				return
			}
			cur := w.sourcesFilter.Peek()
			idx := slices.Index(filters, cur)
			if idx < 0 {
				idx = 0
			}
			next := max(0, min(len(filters)-1, idx+delta))
			if next != idx {
				w.sourcesFilter.Set(filters[next])
			}
		},
	})
	hub.Children(func() {
		wrapPadded("Sources Connected Section", func() {
			w.renderSourcesConnectedGrid(colors)
		})

		choices := ui.Column().Style(s.Width(s.Fill), s.Gap(sourcesSectionGap))
		w.sourceChoicesTarget = choices
		ui.OnCleanup(func() {
			if w.sourceChoicesTarget == choices {
				w.sourceChoicesTarget = ui.Element{}
			}
		})
		choices.Children(func() {
			ui.Dynamic(func() {
				_ = w.pluginRev.Get()
				for _, group := range buildSourceChoiceGroups(w.builtinSourceKinds(), w.storeSourceKinds(), w.pluginSourceSchemas()) {
					wrapPadded("Source Choices "+group.id, func() {
						w.renderSourceChoiceGroup(group, colors)
					})
				}
				wrapPadded("Sources Plugin Guide Section", func() {
					w.renderSourcesPluginEcosystemCard(colors)
				})
			})
		})
	})
}

func (w *WelcomeWindow) renderNoEnabledSources(colors func() studio.Colors) {
	emptystate.Render(emptystate.Config{
		Label:        "Sources Page Intro",
		Illustration: emptystate.FolderIllustration(),
		Title:        sourcesT("welcome.sources.noEnabledTitle", "No enabled sources yet", "暂无已启用的片源"),
		Compact:      true,
		Description: sourcesT(
			"welcome.sources.heroDesc",
			"Connect local folders, cloud storage, NAS shares, media servers, or source plugins to build your poster wall.",
			"连接本地文件夹、云存储、NAS、媒体服务器或片源插件，自动构建统一海报墙。",
		),
		Colors: studio.EmptyStatePalette(colors),
		Actions: []emptystate.Action{
			{
				Label:   sourcesT("welcome.sources.addBtn", "Add Source", "添加片源"),
				Primary: true,
				OnClick: w.showSourceChoices,
			},
		},
	})
}

func sourcesConnectedStructKey(query string, filter SourcesFilter, total int, filtered []SourceItem) string {
	var b strings.Builder
	b.WriteString(query)
	b.WriteByte('\x1f')
	b.WriteString(string(filter))
	b.WriteByte('\x1f')
	b.WriteString(strconv.Itoa(total))
	for _, src := range filtered {
		b.WriteByte('\x1e')
		b.WriteString(src.ID)
		b.WriteByte('\x1f')
		b.WriteString(src.Name)
		b.WriteByte('\x1f')
		b.WriteString(string(src.Kind))
		b.WriteByte('\x1f')
		b.WriteString(src.Endpoint)
		b.WriteByte('\x1f')
		b.WriteString(firstNonEmptyStr(src.Config.LocalPath, src.Config.URL, src.Config.Endpoint, src.Config.Host, src.Config.PluginID))
		b.WriteByte('\x1f')
		b.WriteString(string(src.Status))
		b.WriteByte('\x1f')
		if src.ScanDisabled {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('\x1f')
		b.WriteString(src.LastError)
		b.WriteByte('\x1f')
		b.WriteString(strconv.FormatInt(src.LastScanAt.UnixNano(), 10))
		b.WriteByte('\x1f')
		if src.ItemCount > 0 || src.Status != SourceScanning {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	return b.String()
}

func formatSourceItemCountText(src SourceItem) string {
	if src.ItemCount > 0 {
		return i18n.Tf("welcome.sources.itemCount", map[string]any{"count": src.ItemCount})
	}
	if src.Status != SourceScanning {
		return i18n.Tf("welcome.sources.itemCount", map[string]any{"count": 0})
	}
	return ""
}

// renderSourcesConnectedGrid renders configured sources as rows inside one
// unified soft tonal card, filtered by the header category tabs and search input.
// Keyed on structural source fields so periodic scan progress ticks update only
// leaf progress/count bindings instead of tearing down cards and animations.
func (w *WelcomeWindow) renderSourcesConnectedGrid(colors func() studio.Colors) {
	ui.DynamicOn(func() string {
		_ = w.progressRev.Get()
		query := strings.TrimSpace(w.sourcesSearchQuery.Get())
		filter := w.sourcesFilter.Get()
		sources := w.sources()
		return sourcesConnectedStructKey(query, filter, len(sources), filterSourcesList(sources, query, filter))
	}, func(_ string) {
		query := strings.TrimSpace(w.sourcesSearchQuery.Peek())
		filter := w.sourcesFilter.Peek()
		sources := w.sources()
		filtered := filterSourcesList(sources, query, filter)
		isFiltered := len(sources) > 0 && (query != "" || (filter != "" && filter != SourcesFilterAll))

		title := sourcesT("welcome.sources.enabledTitle", "Enabled Sources", "已启用片源")
		var clearAction string
		var onClear func()
		if isFiltered {
			clearAction = sourcesT("welcome.sources.clearFilterBtn", "Clear Filters", "清除筛选")
			onClear = func() {
				w.sourcesSearchQuery.Set("")
				w.sourcesFilter.Set(SourcesFilterAll)
			}
		}
		w.renderSectionHeader(title, len(filtered), true, clearAction, onClear, colors)

		aboutSoftCard("Sources Connected Grid", colors, s.Attr{}, func() {
			if len(sources) == 0 {
				w.renderNoEnabledSources(colors)
				return
			}
			if len(filtered) == 0 {
				emptystate.Render(emptystate.Config{
					Label:        "Sources Filtered Empty",
					Illustration: emptystate.SearchIllustration(),
					Title:        sourcesT("welcome.sources.emptyFilterTitle", "No matching sources", "没有找到匹配的片源"),
					Description:  sourcesT("welcome.sources.emptyFilterDesc", "Try a different keyword or switch back to all source categories.", "尝试更换关键词，或切换回全部片源分类。"),
					Colors:       studio.EmptyStatePalette(colors),
					Compact:      true,
					Actions: []emptystate.Action{{
						Label:     clearAction,
						AriaLabel: "Clear Source Filters",
						OnClick:   onClear,
					}},
				})
				return
			}

			for i, src := range filtered {
				if i > 0 {
					w.cardDivider(colors)
				}
				w.renderSourcesHubCard(src, colors)
			}
		})
	})
}

func (w *WelcomeWindow) renderSourcesHubCard(item SourceItem, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	src := item
	peekSource := func() SourceItem {
		for _, cand := range w.sources() {
			if cand.ID == src.ID {
				return cand
			}
		}
		return src
	}
	latestSource := func() SourceItem {
		_ = w.progressRev.Get()
		return peekSource()
	}

	hasItemCount := src.ItemCount > 0 || src.Status != SourceScanning

	statusMetaText := ""
	statusMetaIsDanger := false
	switch src.Status {
	case SourceNeedsPlugin:
		statusMetaText = i18n.T("welcome.sources.pluginOnUse")
	case SourceMissingPlugin:
		statusMetaText = i18n.T("welcome.sources.pluginMissingShort")
	case SourceScanning:
	default:
		if rel := formatRelativeScanTime(src.LastScanAt); rel != "" {
			statusMetaText = rel
		} else if src.Status == SourceError {
			statusMetaText = i18n.T("welcome.sources.statusError")
			statusMetaIsDanger = true
		} else if src.Status == SourceOffline {
			statusMetaText = sourcesT("welcome.sources.statusOffline", "Offline", "离线")
		} else {
			statusMetaText = sourcesT("welcome.sources.statusOnline", "Online", "在线")
		}
	}

	ui.Row().
		Label("Source Row "+src.ID).
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Start),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				tk := w.layoutTokens()
				layoutAttr := s.Of(s.Padding(14, studio.CardPadX), s.Gap(16))
				if isCompactLayout() {
					layoutAttr = s.Of(s.Padding(12, 14), s.Gap(10), s.Wrap(true))
				} else if tk.BigScreen {
					layoutAttr = s.Of(s.Padding(18, 22), s.Gap(18), s.MinHeight(tk.Chrome.RowMinHeight))
				}
				baseBg := s.Transparent
				hoverBg := sc.HoverBg
				if src.Status == SourceError {
					baseBg = sc.Danger.Alpha(0.04)
					hoverBg = sc.Danger.Alpha(0.08)
				}
				return s.Of(
					layoutAttr,
					s.Background(baseBg),
					s.Hover(s.Background(hoverBg)),
				)
			}),
		).Children(func() {
		// Main clickable area -> opens source directory browser
		ui.ButtonBase().
			FocusRing(false).
			Label(src.Name).
			Tooltip(sourceRowTooltip(src)).
			OnClick(func() { w.OpenSource(src.ID) }).
			ContextMenu(func(m *ui.Menu) {
				m.Item(welcomeText("Open", "打开")).OnClick(func() {
					w.OpenSource(src.ID)
				})
				if !src.ScanDisabled && src.Status != SourceScanning {
					rescanLabel := i18n.T("welcome.action.rescan")
					if src.Status == SourceError {
						rescanLabel = i18n.T("welcome.action.retryScan")
					}
					m.Item(rescanLabel).OnClick(func() {
						w.triggerRescanSource(src.ID)
					})
				}
				m.Item(sourcesT("welcome.sources.editBtn", "Edit", "编辑")).OnClick(func() {
					w.openEditSourceModal(peekSource())
				})
				m.Separator()
				m.Item(sourcesT("welcome.sources.removeBtn", "Remove", "移除")).OnClick(func() {
					w.openDeleteSourceDialog(peekSource())
				})
			}).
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
					s.Width(40),
					s.Height(40),
					s.Radius(10),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr { return s.Background(sourceKindWellBg(src.Kind, colors())) }),
				).Children(func() {
				if !studio.RenderPluginIcon(w.sourcePluginIcon(src.Kind, src.Config.PluginID), src.ID, 40, 10) {
					sourceLayeredIcon(src.Kind, 22, hovered.Get)
				}
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(3)).Children(func() {
				// Row 1: Name + Protocol micro-tag (+ compact status indicator)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(7)).Children(func() {
					ui.Text(src.Name).
						Role(ui.RoleNone).
						Label("Source Row Title "+src.ID).
						Style(
							s.MinWidth(0),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr {
								fs := float32(14)
								if tk := w.layoutTokens(); tk.BigScreen {
									fs = tk.Type.CardTitle
								}
								return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
							}),
						)

					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								dim := s.Of(s.Height(18), s.Padding(0, 7), s.Radius(6))
								if w.isBigScreen() {
									dim = s.Of(s.Height(26), s.Padding(0, 10), s.Radius(8))
								}
								return s.Of(dim, s.Background(aboutSoftPillBg(colors())))
							}),
						).Children(func() {
						ui.Text(sourceKindBadgeLabel(src.Kind)).Role(ui.RoleNone).Style(
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								fs := float32(10.5)
								if tk := w.layoutTokens(); tk.BigScreen {
									fs = tk.Type.Badge
								}
								return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
							}),
						)
					})

					ui.Show(func() bool { return isCompactLayout() }, func() {
						w.renderSourceStatusBadge(src, latestSource, colors)
					})
				})

				// Row 2: Endpoint / Live scan progress / Error detail
				switch src.Status {
				case SourceScanning:
					ui.Text(func() string {
						return formatScanProgressText(effectiveScanProgress(latestSource()))
					}).Style(
						s.Width(s.Fill),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(12)
							if tk := w.layoutTokens(); tk.BigScreen {
								fs = tk.Type.Meta
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().Brand))
						}),
					)
				case SourceError:
					errText := strings.TrimSpace(src.LastError)
					if errText == "" {
						errText = i18n.T("welcome.sources.statusError")
					} else {
						errText = i18n.T("welcome.sources.statusError") + " · " + errText
					}
					ui.Text(errText).Style(
						s.Width(s.Fill),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(12)
							if tk := w.layoutTokens(); tk.BigScreen {
								fs = tk.Type.Meta
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().Danger))
						}),
					)
				default:
					endpoint := strings.TrimSpace(src.Endpoint)
					if endpoint == "" {
						endpoint = firstNonEmptyStr(src.Config.LocalPath, src.Config.URL, src.Config.Endpoint, src.Config.Host)
					}
					if endpoint != "" {
						ui.Text(endpoint).Style(
							s.Width(s.Fill),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr {
								fs := float32(12)
								if tk := w.layoutTokens(); tk.BigScreen {
									fs = tk.Type.Meta
								}
								return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
							}),
						)
					}
				}

				// Compact-only quiet metadata footer (desktop displays this in the right-aligned rail)
				ui.Show(func() bool { return isCompactLayout() }, func() {
					if hasItemCount || statusMetaText != "" {
						ui.Text(func() string {
							var metaParts []string
							if cnt := formatSourceItemCountText(latestSource()); cnt != "" {
								metaParts = append(metaParts, cnt)
							}
							if statusMetaText != "" {
								metaParts = append(metaParts, statusMetaText)
							}
							return strings.Join(metaParts, " · ")
						}).Style(
							s.Width(s.Fill),
							s.FontSize(11.5),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
						)
					}
				})
			})

			// Desktop right-aligned metadata rail: status | right-aligned item count
			ui.Show(func() bool { return !isCompactLayout() }, func() {
				ui.Row().
					Role(ui.RoleNone).
					Style(
						s.NoShrink(true),
						s.Align(s.Center),
						s.Justify(s.End),
						s.Gap(12),
						s.Padding(0, 4, 0, 8),
					).Children(func() {
					ui.Row().
						Role(ui.RoleNone).
						Style(s.Align(s.Center), s.Justify(s.End), s.Gap(6), s.NoShrink(true)).
						Children(func() {
							w.renderSourceStatusBadge(src, latestSource, colors)
							if statusMetaText != "" {
								ui.Text(statusMetaText).Role(ui.RoleNone).Style(
									s.FontFeatures("tnum"),
									s.SingleLine(true),
									s.TextAlign(s.End),
									s.Dynamic(func() s.Attr {
										fs := float32(12)
										if tk := w.layoutTokens(); tk.BigScreen {
											fs = tk.Type.Meta
										}
										if statusMetaIsDanger {
											return s.Of(s.FontSize(fs), s.TextColor(colors().Danger))
										}
										return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
									}),
								)
							}
						})

					if hasItemCount {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(1),
								s.Height(12),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
							)

						ui.Text(func() string {
							return formatSourceItemCountText(latestSource())
						}).Role(ui.RoleNone).Style(
							s.MinWidth(68),
							s.NoShrink(true),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.TextAlign(s.End),
							s.Dynamic(func() s.Attr {
								fs := float32(12)
								if tk := w.layoutTokens(); tk.BigScreen {
									fs = tk.Type.Meta
								}
								if latestSource().ItemCount == 0 {
									return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
								}
								return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
							}),
						)
					}
				})
			})
		})

		// Inline actions: Edit + Remove
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			editLabel := sourcesT("welcome.sources.editBtn", "Edit", "编辑")
			ui.ButtonBase().
				FocusRing(false).
				Label(editLabel+" "+src.Name).
				Tooltip(editLabel).
				OnClick(func() { w.openEditSourceModal(peekSource()) }).
				Style(
					aboutQuietPillStyle(colors, 30),
					s.Dynamic(func() s.Attr {
						if tk := w.layoutTokens(); tk.BigScreen {
							return s.Of(s.Height(42), s.MinHeight(42), s.Padding(0, 16), s.Radius(12), bigScreenFocusPillAttr(colors(), tk))
						}
						return s.Padding(0, 11)
					}),
				).
				Children(func() {
					ui.Text(editLabel).Role(ui.RoleNone).Style(
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							fs := float32(12)
							if tk := w.layoutTokens(); tk.BigScreen {
								fs = tk.Type.Control
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextPrimary))
						}),
					)
				})

			removeLabel := sourcesT("welcome.sources.removeBtn", "Remove", "移除")
			ui.ButtonBase().
				FocusRing(false).
				Label(removeLabel+" "+src.Name).
				Tooltip(removeLabel).
				OnClick(func() { w.openDeleteSourceDialog(peekSource()) }).
				Style(
					s.Height(30),
					s.MinHeight(30),
					s.Width(30),
					s.Padding(0),
					s.Radius(15),
					s.BorderWidth(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.Background(aboutSoftPillBg(sc)),
							s.Hover(s.Background(sc.Danger.Alpha(0.14))),
						)
					}),
				).Children(func() {
				welcomeLineIcon("trash", 13.5, 1.8, func(dark bool) s.Color {
					return colors().Danger.Alpha(0.85)
				})
			})
		})

		// Subtle bottom-edge progress bar while scanning
		if src.Status == SourceScanning {
			ui.Box().
				Role(ui.RoleNone).
				Label("Source Card Progress "+src.ID).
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
				ui.Show(func() bool {
					return effectiveScanProgress(latestSource()).ScrapeTotal > 0
				}, func() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Height(2.5),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								prog := effectiveScanProgress(latestSource())
								return s.Of(
									s.Width(s.Percent(scrapeProgressPercent(prog))),
									s.Background(colors().Brand),
								)
							}),
						)
				}, func() {
					renderIndeterminateBar(2.5, colors)
				})
			})
		}
	})
}

func (w *WelcomeWindow) renderSourceStatusBadge(item SourceItem, latestSource func() SourceItem, colors func() studio.Colors) {
	if item.Status == SourceScanning {
		ui.Row().
			Role(ui.RoleNone).
			Label("Source Scanning Badge "+item.ID).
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
			ui.Text(func() string {
				return formatSidebarScanBadgeText(effectiveScanProgress(latestSource()))
			}).Style(
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					if tk := w.layoutTokens(); tk.BigScreen {
						return s.Of(s.FontSize(tk.Type.Badge), s.FontWeight(s.Bold))
					}
					return s.FontSize(10.5)
				}),
			)
		})
		return
	}

	dotColor := func() s.Color {
		sc := colors()
		switch item.Status {
		case SourceOffline, SourceNeedsPlugin, SourceMissingPlugin:
			return sc.TextMuted
		case SourceError:
			return sc.Danger
		default:
			return sc.Positive
		}
	}
	dot := ui.Box().
		Role(ui.RoleNone).
		Label("Source Status "+item.ID).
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

type nativeSourceChoice struct {
	kind    SourceKind
	enabled bool
	store   bool
}

type sourceChoiceGroup struct {
	id      string
	native  []nativeSourceChoice
	plugins []PluginSourceSchema
}

func buildSourceChoiceGroups(kinds, storeKinds []SourceKind, plugins []PluginSourceSchema) []sourceChoiceGroup {
	groups := []sourceChoiceGroup{{id: "protocol"}, {id: "media-server"}, {id: "cloud"}, {id: "plugin"}}
	appendNative := func(choice nativeSourceChoice) {
		group := 0
		switch choice.kind {
		case SourceJellyfin, SourceEmby, SourcePlex, SourceFnOS:
			group = 1
		case SourceS3:
			group = 2
		}
		groups[group].native = append(groups[group].native, choice)
	}
	for _, kind := range kinds {
		if !slices.Contains(storeKinds, kind) {
			appendNative(nativeSourceChoice{kind: kind, enabled: true})
		}
	}
	for _, kind := range storeKinds {
		appendNative(nativeSourceChoice{kind: kind, store: true, enabled: slices.Contains(kinds, kind)})
	}
	for _, schema := range plugins {
		group := 3
		switch schema.Category {
		case "protocol":
			group = 0
		case "media-server":
			group = 1
		case "cloud":
			group = 2
		}
		groups[group].plugins = append(groups[group].plugins, schema)
	}
	return slices.DeleteFunc(groups, func(group sourceChoiceGroup) bool {
		return len(group.native)+len(group.plugins) == 0
	})
}

func (w *WelcomeWindow) renderSourceChoiceGroup(group sourceChoiceGroup, colors func() studio.Colors) {
	w.sectionHeader(i18n.T("welcome.sources.choice."+group.id), 0, "", nil, colors)
	ui.Box().Role(ui.RoleNone).Label("Source Choices Grid "+group.id).Style(
		s.Width(s.Fill), s.Align(s.Stretch),
		s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				// Keep >= 166 DIP per chip so CJK protocol names like "本地文件夹"
				// fit completely without truncating in 3-column rows on ~600-679 DIP screens.
				return s.Of(s.Columns(s.RepeatAutoFill(s.Fr(1).Min(166))), s.GapX(10), s.GapY(10))
			}
			return s.Of(s.Columns(s.RepeatAutoFill(s.Fr(1).Min(176))), s.GapX(12), s.GapY(12))
		}),
	).Children(func() {
		for _, choice := range group.native {
			kind := choice.kind
			name := sourceKindBadgeLabel(kind)
			if kind == SourceLocal {
				name = i18n.T("welcome.sources.preset.localTitle")
			}
			badge := ""
			if choice.store {
				badge = i18n.T("welcome.sources.storeBadge")
			}
			open := func() {
				if host, ok := w.settingsHost().(sourcePluginDialogHost); ok {
					host.OpenPluginDialogWithCompletion("io.beeplayer.source."+string(kind), func() {
						if w.selectedNav.Peek() == NavSources {
							w.openAddSourceModalForKind(kind)
						}
					})
				}
			}
			label, icon := "Store Source "+string(kind), "chevron-right"
			if choice.enabled {
				label, icon = "Quick Connect "+string(kind), "plus"
				open = func() { w.openAddSourceModalForKind(kind) }
			}
			renderSourceChoiceCard(kind, label, name, badge, icon, w.sourcePluginIcon(kind, ""), open, colors)
		}
		for _, schema := range group.plugins {
			name := firstNonEmptyStr(schema.Label, schema.PluginID, sourceKindBadgeLabel(SourcePlugin))
			renderSourceChoiceCard(SourcePlugin, "Plugin Source Provider "+schema.PluginID, name, "", "plus", w.sourcePluginIcon(SourcePlugin, schema.PluginID), func() {
				w.openAddPluginSourceModal(schema)
			}, colors)
		}
	})
}

func (w *WelcomeWindow) sourcePluginIcon(kind SourceKind, pluginID string) image.Image {
	if w.deps.SourcePluginIcon == nil {
		return nil
	}
	return w.deps.SourcePluginIcon(kind, pluginID)
}

func renderSourceChoiceCard(kind SourceKind, label, name, badge, actionIcon string, art image.Image, open func(), colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	ui.ButtonBase().FocusRing(false).Label(label).Tooltip(name).OnHover(hovered.Set).OnClick(open).Style(
		s.Width(s.Fill), s.Padding(11, 13), s.Radius(12), s.BorderWidth(0), s.Align(s.Center),
		s.Justify(s.Start), s.Gap(10), s.Cursor(s.CursorPointer), ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(s.Background(aboutSoftCardBg(sc)), s.Hover(s.Background(sc.HoverBg)))
		}),
	).Children(func() {
		ui.Box().Role(ui.RoleNone).Style(
			s.Width(32), s.Height(32), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.Background(sourceKindWellBg(kind, colors())) }),
		).Children(func() {
			if !studio.RenderPluginIcon(art, label, 32, 9) {
				sourceLayeredIcon(kind, 18, hovered.Get)
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(name).Role(ui.RoleNone).Style(
				s.Width(s.Fill), s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			if badge != "" {
				ui.Text(badge).Label("Store Badge "+string(kind)).Style(
					s.FontSize(10.5), s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
		})
		welcomeLineIcon(actionIcon, 13, 1.8, studio.SubtleIconColor)
	})
}

// renderSourcesPluginEcosystemCard renders the standalone developer guide card welcoming community source plugins.
func (w *WelcomeWindow) renderSourcesPluginEcosystemCard(colors func() studio.Colors) {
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
					s.Dynamic(func() s.Attr { return s.Background(sourceKindWellBg(SourcePlugin, colors())) }),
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
					FocusRing(false).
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
					FocusRing(false).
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
}

func (w *WelcomeWindow) renderDeleteSourceDialog(colors func() studio.Colors) {
	confirmLabel := sourcesT("welcome.sources.deleteConfirmBtn", "Remove Source", "确认移除")
	deletingLabel := sourcesT("welcome.sources.deletingBtn", "Removing…", "移除中…")
	studio.ConfirmDialog(w.deleteSourceOpen, colors, studio.ConfirmDialogOptions{
		Label:           "Delete Source Dialog",
		Title:           sourcesT("welcome.sources.deleteTitle", "Remove Media Source", "移除片源"),
		ShowClose:       true,
		CloseLabel:      i18n.T("welcome.sourceForm.close"),
		Width:           440,
		CancelText:      i18n.T("common.cancel"),
		ConfirmText:     confirmLabel,
		ConfirmBusyText: deletingLabel,
		ConfirmLabel:    "Confirm Remove Source",
		Danger:          true,
		Busy:            w.deleteSourceBusy.Get,
		OnCancel:        func() { w.closeDeleteSourceDialog() },
		OnConfirm:       func() { w.confirmDeleteSource() },
		Body: func() {
			ui.Dynamic(func() {
				target := w.deleteSourceTarget.Get()
				if target.ID == "" {
					return
				}

				// Soft borderless source summary card
				studio.SoftCard("", colors, s.Padding(12, 14), func() {
					ui.Row().Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Gap(12),
					).Children(func() {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(40),
								s.Height(40),
								s.Radius(11),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.Background(sourceKindWellBg(target.Kind, colors())) }),
							).Children(func() {
							sourceLayeredIcon(target.Kind, 20, nil)
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
							ui.Text(target.Name).Style(
								s.Width(s.Fill),
								s.FontSize(14),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
							subParts := []string{sourceKindBadgeLabel(target.Kind)}
							if ep := strings.TrimSpace(target.Endpoint); ep != "" {
								subParts = append(subParts, ep)
							}
							if target.ItemCount > 0 {
								subParts = append(subParts, i18n.Tf("welcome.sources.itemCount", map[string]any{"count": target.ItemCount}))
							}
							ui.Text(strings.Join(subParts, " · ")).Style(
								s.Width(s.Fill),
								s.FontSize(12),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						})
					})
				})

				ui.Text(sourcesT(
					"welcome.sources.deleteDesc",
					"This disconnects the source and clears its indexed items and offline cache from BeePlayer. Original files on your disk or server will not be deleted.",
					"移除后将断开连接并清理该片源在媒体库中的索引与离线缓存，不会删除本地磁盘或远端服务器上的原始文件。",
				)).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.LineHeight(1.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)

				if target.Status == SourceScanning {
					ui.Text(sourcesT(
						"welcome.sources.deleteScanningWarn",
						"This source is currently scanning. Wait for the scan to finish before removing it.",
						"该片源正在扫描中，请等待扫描完成后再移除。",
					)).Style(
						s.Width(s.Fill),
						s.FontSize(12.5),
						s.LineHeight(1.45),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().Warning) }),
					)
				}
			})

			studio.DialogErrorBanner(w.deleteSourceErr.Get, colors, "")
		},
	})
}
