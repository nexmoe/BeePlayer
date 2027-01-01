package welcome

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	welcomeSourcePluginDocsURL = "https://github.com/nexmoe/BeePlayer/blob/main/skills/beeplayer-plugin-dev/SKILL.md"

	sourcesSectionGap float32 = 32
)

func (w *WelcomeWindow) openPluginsSettings() {
	w.OpenSettings("plugin")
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

func filterSourcesList(srcs []SourceItem, query string) []SourceItem {
	if strings.TrimSpace(query) == "" {
		return srcs
	}
	out := make([]SourceItem, 0, len(srcs))
	for _, src := range srcs {
		if !sourceMatchesQuery(src, query) {
			continue
		}
		out = append(out, src)
	}
	return out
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
	if len(w.sources()) == 0 {
		w.sourcesSearchQuery.Set("")
	}
	w.Refresh()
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
					return s.Of(s.Grow(1), s.MinWidth(0), s.Gap(8))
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
	inp := studio.PillSearchField(w.sourcesSearchQuery, colors, studio.PillSearchFieldOptions{
		Label:       "Search Sources",
		Placeholder: i18n.T("welcome.sources.searchPlaceholder"),
		ClearLabel:  "Clear Source Search",
		OnSubmit: func() {
			if w.isBigScreenPeek() && strings.TrimSpace(w.sourcesSearchQuery.Peek()) != "" {
				w.dispatchTVInput(gamepad.Event{Action: gamepad.ActionConfirm, Device: w.InputDevice(), Pressed: true}, true)
			}
		},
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
	w.registerTVInput(sourcesTVScope, "header:search", inp, w.sourcesSearchQuery, false, nil)
	w.bindTVSearchKeys(inp)
}

// MyGo intercepts arrows on text fields and sliders before OnKey. Suspend
// spatial navigation only while the control handles its own TV arrows.
func (w *WelcomeWindow) bindTVControlArrows(el ui.Element) {
	focused := ui.NewSignal(false)
	el.OnFocus(focused.Set)
	ui.Effect(func() {
		if !focused.Get() || !w.isBigScreen() {
			return
		}
		w.scrollFocusedIntoView(el)
		w.tvArrowControl.Set(el)
		ui.OnCleanup(func() {
			if w.tvArrowControl.Peek() == el {
				w.tvArrowControl.Set(ui.Element{})
			}
		})
	})
}

func (w *WelcomeWindow) bindTVSearchKeys(inp *ui.TextInputElement) {
	w.bindTVControlArrows(inp.Element)
	inp.OnTextKey(func(k ui.TextKey) bool {
		if k.Mods != 0 {
			return false
		}
		// Preserve PillSearchField's Escape behavior on every platform.
		if k.Key == ui.KeyEscape && k.Text() != "" {
			k.SetText("")
			return true
		}
		if !w.isBigScreenPeek() {
			return false
		}
		if (k.Key == ui.KeyLeft || k.Key == ui.KeyRight) && k.Text() != "" {
			return false
		}
		var a gamepad.Action
		switch k.Key {
		case ui.KeyLeft:
			a = gamepad.ActionLeft
		case ui.KeyRight:
			a = gamepad.ActionRight
		case ui.KeyDown:
			a = gamepad.ActionDown
		case ui.KeyUp:
			a = gamepad.ActionUp
		default:
			return false
		}
		return w.dispatchTVInput(gamepad.Event{Action: a, Device: w.InputDevice(), Pressed: true}, true)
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
				return s.Padding(PagePadTop, 0, w.pageBottomPadding(), 0)
			}),
		)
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
					ui.Show(w.isBigScreen, func() { w.renderTVSourcePluginLinks(colors) }, func() { w.renderSourcesPluginEcosystemCard(colors) })
				})
			})
		})
	})
}

func (w *WelcomeWindow) renderNoEnabledSources(colors func() studio.Colors) {
	w.renderEmptyState(emptystate.Config{
		Label:        "Sources Page Intro",
		Illustration: emptystate.FolderIllustration(),
		Title:        i18n.T("welcome.sources.noEnabledTitle"),
		Compact:      true,
		Description:  i18n.T("welcome.sources.heroDesc"),
		Colors:       studio.EmptyStatePalette(colors),
		Actions: []emptystate.Action{
			{
				Label:   i18n.T("welcome.sources.addBtn"),
				Primary: true,
				OnClick: w.showSourceChoices,
			},
		},
	})
}

func sourcesConnectedStructKey(query string, total int, filtered []SourceItem) string {
	var b strings.Builder
	b.WriteString(query)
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
		b.WriteString(src.Config.Market)
		b.WriteByte('\x1f')
		b.WriteString(src.Config.ExportPath)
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
	if src.Kind.IsStreaming() {
		return ""
	}
	if src.ItemCount > 0 {
		return i18n.Tf("welcome.sources.itemCount", map[string]any{"count": src.ItemCount})
	}
	if src.Status != SourceScanning {
		return i18n.Tf("welcome.sources.itemCount", map[string]any{"count": 0})
	}
	return ""
}

// Keep playable sources and platform indexes in separate, independently counted groups.
// Keyed on structural source fields so periodic scan progress ticks update only
// leaf progress/count bindings instead of tearing down cards and animations.
func (w *WelcomeWindow) renderSourcesConnectedGrid(colors func() studio.Colors) {
	ui.DynamicOn(func() string {
		_ = w.progressRev.Get()
		query := strings.TrimSpace(w.sourcesSearchQuery.Get())
		sources := w.sources()
		matches := filterSourcesList(sources, query)
		key := sourcesConnectedStructKey(query, len(sources), matches)
		if len(matches) == 0 && w.isBigScreen() {
			return "tv-empty:" + key
		}
		return key
	}, func(_ string) {
		query := strings.TrimSpace(w.sourcesSearchQuery.Peek())
		sources := w.sources()
		filtered := filterSourcesList(sources, query)
		isFiltered := len(sources) > 0 && query != ""

		title := i18n.T("welcome.sources.enabledTitle")
		var clearAction string
		var onClear func()
		if isFiltered {
			clearAction = i18n.T("welcome.sources.clearFilterBtn")
			onClear = func() {
				w.sourcesSearchQuery.Set("")
				if w.isBigScreenPeek() {
					w.scrollFor(NavSources).ScrollTo(0, 0)
					w.rememberFocus(sourcesTVScope, "source:"+sources[0].ID)
					w.tvPending = sourcesTVScope
				}
			}
		}
		var regular, indexes []SourceItem
		for _, src := range filtered {
			if src.Kind.IsStreaming() {
				indexes = append(indexes, src)
			} else {
				regular = append(regular, src)
			}
		}
		renderGroup := func(title, label string, items []SourceItem) {
			// An empty result already offers a large Clear button.
			action, clear := clearAction, onClear
			if w.isBigScreenPeek() && len(filtered) == 0 {
				action, clear = "", nil
			}
			btn := w.renderSectionHeader(title, len(items), true, action, clear, colors)
			if clear != nil && btn.Valid() {
				w.registerFocusElement(sourcesTVScope, "sources-clear", btn, false, clear)
			}
			aboutSoftCard(label, colors, s.Attr{}, func() {
				if len(sources) == 0 {
					w.renderNoEnabledSources(colors)
					return
				}
				if len(filtered) == 0 {
					w.renderEmptyState(emptystate.Config{
						Label:        "Sources Filtered Empty",
						Illustration: emptystate.SearchIllustration(),
						Title:        i18n.T("welcome.sources.emptyFilterTitle"),
						Description:  i18n.T("welcome.sources.emptyFilterDesc"),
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

				for i, src := range items {
					if i > 0 {
						w.cardDivider(colors)
					}
					w.renderSourcesHubCard(src, colors)
				}
			})
		}
		if len(regular) > 0 || len(filtered) == 0 {
			renderGroup(title, "Sources Connected Grid", regular)
			clearAction, onClear = "", nil
		}
		if len(indexes) > 0 {
			renderGroup(i18n.T("welcome.streaming.enabled"), "Streaming Indexes Grid", indexes)
		}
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

	hasItemCount := !src.Kind.IsStreaming() && (src.ItemCount > 0 || src.Status != SourceScanning)

	badge := sourceKindBadgeLabel(src.Kind)
	if src.Kind.IsStreaming() {
		badge = i18n.T("welcome.streaming.external")
	}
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
			statusMetaText = i18n.T("welcome.sources.statusOffline")
		} else if !src.Kind.IsStreaming() {
			statusMetaText = i18n.T("welcome.sources.statusOnline")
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
					layoutAttr = s.Of(s.Padding(8, 16), s.Gap(16), s.MinHeight(tk.Chrome.RowMinHeight))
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
		w.tvButton("source:"+src.ID, func() { w.OpenSource(src.ID) }).
			FocusRing(false).
			Label(src.Name).
			Tooltip(sourceRowTooltip(src)).
			ContextMenu(func(m *ui.Menu) {
				m.Item(i18n.T("common.open")).OnClick(func() {
					w.OpenSource(src.ID)
				})
				if !src.Kind.IsStreaming() && !src.ScanDisabled && src.Status != SourceScanning {
					rescanLabel := i18n.T("welcome.action.rescan")
					if src.Status == SourceError {
						rescanLabel = i18n.T("welcome.action.retryScan")
					}
					m.Item(rescanLabel).OnClick(func() {
						w.triggerRescanSource(src.ID)
					})
				}
				m.Item(i18n.T("welcome.sources.editBtn")).OnClick(func() {
					w.openEditSourceModal(peekSource())
				})
				m.Separator()
				m.Item(i18n.T("welcome.sources.removeBtn")).OnClick(func() {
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
				s.Dynamic(func() s.Attr {
					if !w.isBigScreen() {
						return s.Attr{}
					}
					// A full-width row needs a stationary outline: scaling its
					// edges would overlap the separate actions button.
					return s.Of(s.MinHeight(80), s.Padding(10, 16), s.Radius(16), s.BorderWidth(3), s.BorderColor(s.Transparent), s.Focused(s.Scale(1), s.Y(0)))
				}),
			).Children(func() {
			renderSourceTile(w.sourcePluginIcon(src.Kind, src.Config.PluginID), src.ID, 40, hovered.Get, colors)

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
						ui.Text(badge).Role(ui.RoleNone).Style(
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
					if src.Kind.IsStreaming() {
						endpoint = i18n.Tf("welcome.streaming.title", map[string]any{"platform": src.Kind.StreamingName()})
						if src.Config.Market != "" {
							endpoint += " · " + strings.ToUpper(src.Config.Market)
						}
					} else if src.Kind.IsNASShare() && src.Config.Share != "" {
						endpoint += "/" + nasFolderPath(src.Config)
					} else if src.Kind.IsWebDAVDrive() && src.Config.ExportPath != "" {
						endpoint = src.Config.ExportPath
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

		ui.Show(w.isBigScreen, func() {
			w.renderSourceTVActions(src, peekSource, colors)
		}, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				editLabel := i18n.T("welcome.sources.editBtn")
				ui.ButtonBase().
					FocusRing(false).
					Label(editLabel+" "+src.Name).
					Tooltip(editLabel).
					OnClick(func() { w.openEditSourceModal(peekSource()) }).
					Style(aboutQuietPillStyle(colors, 30), s.Padding(0, 11)).
					Children(func() {
						ui.Text(editLabel).Role(ui.RoleNone).Style(
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								return s.Of(s.FontSize(12), s.TextColor(colors().TextPrimary))
							}),
						)
					})

				removeLabel := i18n.T("welcome.sources.removeBtn")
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
	if item.Kind.IsStreaming() && item.Status == SourceOnline {
		return
	}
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
	const (
		protocol = iota
		media
		nasShare
		cloudStorage
		streaming
		pluginGroup
	)
	groups := []sourceChoiceGroup{{id: "protocol"}, {id: "media-server"}, {id: "nas"}, {id: "cloud"}, {id: "streaming"}, {id: "plugin"}}
	appendNative := func(choice nativeSourceChoice) {
		group := protocol
		switch k := choice.kind; {
		case k.IsMediaServer():
			group = media
		case k.IsNASShare():
			group = nasShare
		case k == SourceS3 || k.IsWebDAVDrive():
			group = cloudStorage
		case k.IsStreaming():
			group = streaming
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
		group := pluginGroup
		switch schema.Category {
		case "protocol":
			group = protocol
		case "media-server":
			group = media
		case "cloud":
			group = cloudStorage
		}
		groups[group].plugins = append(groups[group].plugins, schema)
	}
	return slices.DeleteFunc(groups, func(group sourceChoiceGroup) bool {
		return len(group.native)+len(group.plugins) == 0
	})
}

func (w *WelcomeWindow) renderSourceChoiceGroup(group sourceChoiceGroup, colors func() studio.Colors) {
	if group.id == "streaming" {
		ui.Column().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(4)).Children(func() {
			w.sectionHeader(i18n.T("welcome.sources.choice."+group.id), 0, "", nil, colors)
			w.streamingIndexHint(colors)
		})
	} else {
		w.sectionHeader(i18n.T("welcome.sources.choice."+group.id), 0, "", nil, colors)
	}
	ui.Box().Role(ui.RoleNone).Label("Source Choices Grid "+group.id).Style(
		s.Width(s.Fill), s.Align(s.Stretch),
		s.Dynamic(func() s.Attr {
			if tk := w.layoutTokens(); tk.BigScreen {
				return s.Of(s.Columns(s.RepeatAutoFill(s.Fr(1).Min(278))), s.Gap(tk.Space.GridGap))
			}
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
			var badge sourceChoiceBadge
			if choice.store && !choice.enabled {
				badge = sourceChoiceBadge{label: "Store Badge ", text: i18n.T("welcome.sources.storeBadge")}
			} else if kind.IsNASShare() {
				badge = sourceChoiceBadge{label: "NAS Badge ", text: "SMB"}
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
				if kind.IsStreaming() {
					ui.DynamicOn(func() bool {
						_ = w.progressRev.Get()
						return slices.ContainsFunc(w.sources(), func(src SourceItem) bool { return src.Kind == kind })
					}, func(enabled bool) {
						action := "plus"
						itemBadge := sourceChoiceBadge{label: "Platform Badge ", text: i18n.T("welcome.streaming.external")}
						if enabled {
							action = "chevron-right"
							itemBadge = sourceChoiceBadge{label: "Platform Badge ", text: i18n.T("common.enabled"), positive: true}
						}
						w.renderSourceChoiceCard("choice:"+string(kind), kind, label, name, itemBadge, action, w.sourcePluginIcon(kind, ""), open, colors)
					})
					continue
				}
			}
			w.renderSourceChoiceCard("choice:"+string(kind), kind, label, name, badge, icon, w.sourcePluginIcon(kind, ""), open, colors)
		}
		for _, schema := range group.plugins {
			name := firstNonEmptyStr(schema.Label, schema.PluginID, sourceKindBadgeLabel(SourcePlugin))
			w.renderSourceChoiceCard("choice:plugin:"+schema.PluginID+":"+schema.ProviderKey, SourcePlugin, "Plugin Source Provider "+schema.PluginID, name, sourceChoiceBadge{}, "plus", w.sourcePluginIcon(SourcePlugin, schema.PluginID), func() {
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

// The plugin supplies the artwork, including any tint. Every source uses
// the same well and corner mask, with a single placeholder for missing art.
func renderSourceTile(art image.Image, label string, size float32, hovered func() bool, colors func() studio.Colors) {
	radius, glyph := size/4, size
	switch size {
	case 32:
		radius, glyph = 9, 18
	case 40:
		glyph = 22
	case 44:
		radius, glyph = 12, 26
	}
	ui.Box().Role(ui.RoleNone).Style(
		s.Position(s.Relative), s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if art != nil {
				return s.Background(studio.PluginIconWellBg(sc.Dark))
			}
			if sc.Dark {
				return s.Background(studio.AccentPink.Alpha(0.14))
			}
			return s.Background(studio.AccentPink.Alpha(0.11))
		}),
	).Children(func() {
		if studio.RenderPluginIcon(art, label, size, radius) {
			// Crisp inset 1px hairline ring keeps dark-ground icons (e.g. Netflix)
			// distinct on dark cards without shrinking the artwork itself.
			ui.Box().Role(ui.RoleNone).PassThrough(true).Style(
				s.Position(s.Absolute), s.Insets(0), s.Radius(radius), s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					if colors().Dark {
						return s.BorderColor(s.RGBA(255, 255, 255, 0.12))
					}
					return s.BorderColor(s.RGBA(0, 0, 0, 0.08))
				}),
			)
			return
		}
		pluginPlaceholderIcon(glyph, hovered)
	})
}

type sourceChoiceBadge struct {
	label, text string
	positive    bool
}

func (w *WelcomeWindow) renderSourceChoiceCard(key string, kind SourceKind, label, name string, badge sourceChoiceBadge, actionIcon string, art image.Image, open func(), colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	btn := ui.ButtonBase().FocusRing(false).Label(label).OnHover(hovered.Set).OnClick(open)
	if !w.isBigScreenPeek() {
		btn.Tooltip(name)
	}
	w.registerFocusElement(sourcesTVScope, key, btn, false, open)
	btn.Style(
		s.Width(s.Fill), s.Padding(11, 13), s.Radius(12), s.BorderWidth(0), s.Align(s.Center),
		s.Justify(s.Start), s.Gap(10), s.Cursor(s.CursorPointer), ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if tk := w.layoutTokens(); tk.BigScreen {
				return s.Of(s.MinHeight(tk.Chrome.RowMinHeight), s.Background(aboutSoftCardBg(sc)), studio.BigScreenFocusPillAttr(sc, tk))
			}
			return s.Of(s.Background(aboutSoftCardBg(sc)), s.Hover(s.Background(sc.HoverBg)))
		}),
	).Children(func() {
		renderSourceTile(art, label, 32, hovered.Get, colors)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
			ui.Text(name).Role(ui.RoleNone).Style(
				s.Width(s.Fill), w.sourceTextSize(13, false), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
			)
			if badge.text != "" {
				if badge.positive {
					ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(5)).Children(func() {
						ui.Box().Role(ui.RoleNone).Style(
							s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
							s.Dynamic(func() s.Attr { return s.Background(colors().Positive) }),
						)
						ui.Text(badge.text).Label(badge.label+string(kind)).Style(
							w.sourceTextSize(10.5, true), s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
				} else {
					ui.Text(badge.text).Label(badge.label+string(kind)).Style(
						w.sourceTextSize(10.5, true), s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			}
		})
		welcomeLineIcon(actionIcon, 13, 1.8, studio.SubtleIconColor)
	})
}

func (w *WelcomeWindow) askAgentToDevelopSourcePlugin() {
	if workspace := w.homeAgent.workspace; workspace != nil {
		workspace.NewChatWithPrompt(i18n.Tf("welcome.sources.pluginDevPrompt", map[string]any{"guide": welcomeSourcePluginDocsURL}))
	}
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
			renderSourceTile(nil, "Plugin Ecosystem", 44, nil, colors)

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
				ui.Text(i18n.T("welcome.sources.pluginBannerTitle")).Style(
					s.FontSize(15),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(-0.15),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.Text(i18n.T("welcome.sources.pluginBannerDesc")).Style(
					s.FontSize(12.5),
					s.LineHeight(1.48),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				manageLabel := i18n.T("welcome.sources.managePluginsBtn")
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

				docsLabel := i18n.T("welcome.sources.pluginBannerDocsBtn")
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

				if w.deps.EnsureAgent != nil {
					askLabel := i18n.T("welcome.sources.pluginBannerAskAgentBtn")
					ui.ButtonBase().
						Label(askLabel).
						OnClick(w.askAgentToDevelopSourcePlugin).
						Style(aboutQuietPillStyle(colors, 32), s.Padding(0, 12), s.Gap(5)).
						Children(func() {
							welcomeLineIcon("sparkles", 12, 1.8, studio.MutedIconColor)
							ui.Text(askLabel).Role(ui.RoleNone).Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
						})
				}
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
				title: i18n.T("welcome.sources.pluginCap1Title"),
				desc:  i18n.T("welcome.sources.pluginCap1Desc"),
			},
			{
				title: i18n.T("welcome.sources.pluginCap2Title"),
				desc:  i18n.T("welcome.sources.pluginCap2Desc"),
			},
			{
				title: i18n.T("welcome.sources.pluginCap3Title"),
				desc:  i18n.T("welcome.sources.pluginCap3Desc"),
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
	confirmLabel := i18n.T("welcome.sources.deleteConfirmBtn")
	deletingLabel := i18n.T("welcome.sources.deletingBtn")
	studio.ConfirmDialog(w.deleteSourceOpen, colors, studio.ConfirmDialogOptions{
		Label: "Delete Source Dialog",
		TitleFn: func() string {
			if w.deleteSourceTarget.Get().Kind.IsStreaming() {
				return i18n.T("welcome.streaming.remove")
			}
			return i18n.T("welcome.sources.deleteTitle")
		},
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
		BindActions: func(cancel, confirm ui.Element) {
			w.bindSourceAction("delete:cancel", cancel, w.closeDeleteSourceDialog, true, colors)
			w.bindSourceAction("delete:confirm", confirm, w.confirmDeleteSource, false, colors)
		},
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
						renderSourceTile(w.sourcePluginIcon(target.Kind, target.Config.PluginID), "Remove "+target.ID, 40, nil, colors)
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

				desc := i18n.T("welcome.sources.deleteDesc")
				if target.Kind.IsStreaming() {
					desc = i18n.T("welcome.streaming.removeHint")
				}
				ui.Text(desc).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.LineHeight(1.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)

				if target.Status == SourceScanning {
					ui.Text(i18n.T("welcome.sources.deleteScanningWarn")).Style(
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
