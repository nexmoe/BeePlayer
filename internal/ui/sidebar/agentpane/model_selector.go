package agentpane

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

// Switch between the composer settings and their submenus in one popover.
func (a *Workspace) populateModelSelectPopover(
	panel ui.Element,
	capsMemo ui.Reader[harness.ModelCapabilities],
	panelWidth ui.Reader[float32],
	popoverView *ui.Signal[string],
) {
	a.menuPanel(panel, ui.SideTop).Label("Agent Model Select Popover").
		Style(s.Width(func() float32 {
			if pw := panelWidth.Get(); pw > 0 {
				return min(float32(288), max(float32(180), pw-16))
			}
			return 288
		}))
	a.composerMenu(panel, a.modelMenuOpen, popoverView, func(page string) {
		switch page {
		case "models":
			a.renderModelCommandMenu(popoverView)
		case "permissions":
			a.renderPermissionSubmenu(popoverView)
		case "thinking":
			a.renderThinkingSubmenu(capsMemo, popoverView)
		default:
			a.renderModelRootMenu(capsMemo, popoverView)
		}
	})
}

func (a *Workspace) renderModelRootMenu(
	capsMemo ui.Reader[harness.ModelCapabilities],
	popoverView *ui.Signal[string],
) {
	tk := a.palette()
	row := func(label string, click func(), value func()) {
		ui.ButtonBase().Label(label).
			Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(10), s.Gap(12),
				s.Align(s.Center), s.Justify(s.Start), s.Background(s.Transparent),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(tk.Tint(0.08)))).
			OnClick(click).
			Children(func() {
				ui.Text(label).Style(s.NoShrink(true), s.FontSize(14), s.FontWeight(s.Medium),
					s.TextAlign(s.Start), s.TextColor(tk.TextPrimary))
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Justify(s.End), s.Align(s.Center), s.Gap(6)).
					Children(func() {
						value()
						ui.Icon(chrome.Icon("chevron-right")).Style(s.Width(14), s.Height(14), s.TextColor(tk.TextSecondary), s.NoShrink(true))
					})
			})
	}
	valueStyle := s.Of(s.MinWidth(0), s.FontSize(14), s.TextColor(tk.TextPrimary.Alpha(0.76)), s.SingleLine(true), s.MaxLines(1), s.Ellipsis("…"))
	ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
		row(i18n.T("sidebar.agent.model.label"), func() {
			a.modelSearch.Set("")
			a.probePlaceholderCLIModels()
			popoverView.Set("models")
		}, func() {
			iconName := "cpu"
			if p, ok := a.activeProviderConfig(); ok && p.Kind == harness.ProviderACPCLI {
				iconName = "terminal"
			}
			ui.Icon(chrome.Icon(iconName)).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextSecondary), s.NoShrink(true))
			ui.Text(func() string {
				_ = a.providersRev.Get()
				_ = a.selectedModelRef.Get()
				return a.activeModelButtonLabel()
			}).Style(valueStyle)
		})
		if len(normalizeThinkingLevels(capsMemo.Get())) > 1 {
			row(i18n.T("sidebar.agent.model.reasoningEffort"), func() { popoverView.Set("thinking") }, func() {
				ui.Text(func() string { return thinkingLevelLabel(a.selectedThinking.Get()) }).Style(valueStyle)
			})
		}
		row(i18n.T("sidebar.agent.permission.title"), func() { popoverView.Set("permissions") }, func() {
			ui.Dynamic(func() {
				mode := a.permissionMode.Get()
				a.renderPermissionIcon(mode, 15)
				ui.Text(permissionLabel(mode)).Style(valueStyle)
			})
		})
	})
}

func (a *Workspace) renderModelCommandMenu(popoverView *ui.Signal[string]) {
	tk := a.palette()

	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		// Top row: Back chevron + search input (Height 36) with bottom hairline border.
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(36),
				s.Padding(0, 8),
				s.Gap(6),
				s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(tk.Hairline),
			).
			Children(func() {
				ui.ButtonBase().
					Label("Back").
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.Transparent),
						s.TextColor(tk.TextSecondary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
					).
					OnClick(func() {
						popoverView.Set("root")
					}).
					Children(func() {
						ui.Icon(chrome.Icon("chevron-left")).Style(s.Width(14), s.Height(14))
					})

				inp := ui.TextInput(a.modelSearch).
					Placeholder(i18n.T("sidebar.agent.model.searchPlaceholder"))
				inp.Label(i18n.T("sidebar.agent.model.searchLabel"))
				inp.Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(28),
					s.Padding(0, 4),
					s.Background(s.Transparent),
					s.BorderWidth(0),
					s.FontSize(13),
					s.TextColor(tk.TextPrimary),
					s.CaretColor(tk.TextPrimary),
					s.CaretWidth(1.5),
					s.PlaceholderColor(tk.TextMuted),
					s.SelectionColor(tk.Accent.Alpha(0.32)),
				)
			})

		// Scrollable max-h-[280px] list of clean 36px-tall model rows (all Local Coding CLI models + BYOK).
		ui.ScrollView().
			Style(s.Width(s.Fill), s.MaxHeight(280), s.Padding(4)).
			Children(func() {
				ui.Dynamic(func() {
					_ = a.providersRev.Get()
					q := strings.ToLower(strings.TrimSpace(a.modelSearch.Get()))
					activeRef := a.selectedModelRef.Get()

					options := a.buildChatModelOptions(q)
					a.mu.RLock()
					clis := slices.Clone(a.discoveredCLIs)
					providers := slices.Clone(a.providers)
					a.mu.RUnlock()

					var extraCLIs []acpcli.CLI
					for _, cli := range clis {
						if cli.Path == "" && cli.AdapterPath == "" {
							continue
						}
						if q != "" && !strings.Contains(strings.ToLower(cli.Name), q) && !strings.Contains(strings.ToLower(cli.ID), q) {
							continue
						}
						alreadyListed := slices.ContainsFunc(providers, func(p harness.ProviderConfig) bool {
							return p.Enabled && (p.PresetID == cli.ID || p.ID == cli.ID)
						})
						if !alreadyListed {
							extraCLIs = append(extraCLIs, cli)
						}
					}

					if len(options) == 0 && len(extraCLIs) == 0 {
						if a.scanningCLIs.Get() {
							ui.Row().
								Style(s.Width(s.Fill), s.Padding(16, 12), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).
								Children(func() {
									renderAlmaLoadingOrb(almaOrbThinking, 14, true, a.host.DisableAnimations.Peek())
									ui.Text(i18n.T("sidebar.agent.detectingCLIs")).Style(
										s.FontSize(12.5),
										s.TextColor(tk.TextSecondary),
									)
								})
							return
						}
						ui.Text(i18n.T("sidebar.agent.model.noModels")).Style(
							s.Width(s.Fill),
							s.Padding(16, 12),
							s.FontSize(13),
							s.TextColor(tk.TextSecondary),
							s.TextAlign(s.Center),
						)
						return
					}

					ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
						for _, opt := range options {
							a.renderChatModelOptionRow(opt, activeRef)
						}
						for _, cli := range extraCLIs {
							a.renderDiscoveredCLIRow(cli)
						}
					})
				})
			})

		// Bottom hairline + subtle Manage AI Settings… row.
		ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.Hairline))
		ui.Box().Style(s.Width(s.Fill), s.Padding(4)).Children(func() {
			ui.ButtonBase().
				Label(i18n.T("sidebar.agent.openAISettings")).
				Style(
					s.Width(s.Fill),
					s.Height(32),
					s.Padding(0, 8),
					s.Radius(6),
					s.Gap(8),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Background(s.Transparent),
					s.TextColor(tk.TextSecondary),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				).
				OnClick(func() {
					a.modelMenuOpen.Set(false)
					if a.host.OpenSettings != nil {
						a.host.OpenSettings()
					}
				}).
				Children(func() {
					ui.Icon(chrome.Icon("settings")).Style(s.Width(14), s.Height(14), s.NoShrink(true))
					ui.Text(i18n.T("sidebar.agent.openAISettings")).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(12.5),
						s.FontWeight(s.Medium),
						s.TextAlign(s.Start),
						s.SingleLine(true),
					)
				})
		})
	})
}

func (a *Workspace) renderModelSubmenuHeader(title string, popoverView *ui.Signal[string]) {
	tk := a.palette()
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(34),
			s.Padding(0, 8),
			s.Gap(6),
			s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(tk.Hairline),
		).
		Children(func() {
			ui.ButtonBase().
				Label("Back").
				Style(
					s.Width(24),
					s.Height(24),
					s.Radius(5),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.Transparent),
					s.TextColor(tk.TextSecondary),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				).
				OnClick(func() {
					popoverView.Set("root")
				}).
				Children(func() {
					ui.Icon(chrome.Icon("chevron-left")).Style(s.Width(14), s.Height(14))
				})
			ui.Text(title).Style(
				s.FontSize(13),
				s.FontWeight(s.Medium),
				s.TextColor(tk.TextPrimary),
			)
		})
}

func (a *Workspace) renderThinkingSubmenu(
	capsMemo ui.Reader[harness.ModelCapabilities],
	popoverView *ui.Signal[string],
) {
	tk := a.palette()
	levels := normalizeThinkingLevels(capsMemo.Get())

	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		a.renderModelSubmenuHeader(i18n.T("sidebar.agent.model.reasoningEffort"), popoverView)
		ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(2)).Children(func() {
			menuLevels := append([]harness.ThinkingLevel{""}, levels...)
			for _, lvl := range menuLevels {
				l := lvl
				lbl := thinkingLevelLabel(l)
				ui.ButtonBase().
					Label("Reasoning "+lbl).
					Style(
						s.Width(s.Fill),
						s.Height(32),
						s.Padding(6, 8),
						s.Radius(12),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							if a.selectedThinking.Get() == l {
								return s.Of(
									s.Background(tk.Tint(0.10)),
									s.TextColor(tk.TextPrimary),
								)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.TextColor(tk.TextPrimary),
								s.Hover(s.Background(tk.Tint(0.06))),
							)
						}),
					).
					OnClick(func() {
						a.chooseModel(a.selectedModelRef.Peek(), l)
						a.modelMenuOpen.Set(false)
					}).
					Children(func() {
						ui.Text(lbl).Style(s.FontSize(13.5), s.TextAlign(s.Start))
						ui.Show(func() bool { return a.selectedThinking.Get() == l }, func() {
							ui.Icon(chrome.Icon("check")).Style(s.Width(15), s.Height(15), s.TextColor(tk.TextPrimary), s.NoShrink(true))
						})
					})
			}
		})
	})
}

type chatModelOption struct {
	ProviderID   string
	ProviderName string
	ProviderKind harness.ProviderKind
	ModelID      string
	Label        string
	Tag          string
	Ref          string
	ModelInfo    acpcli.ModelInfo
}

func (a *Workspace) buildChatModelOptions(query string) []chatModelOption {
	svc := a.service()
	a.mu.RLock()
	providers := slices.Clone(a.providers)
	cachedByProvider := make(map[string][]acpcli.ModelInfo, len(a.providerModels))
	for k, v := range a.providerModels {
		cachedByProvider[k] = slices.Clone(v)
	}
	a.mu.RUnlock()

	matchesQuery := func(fields ...string) bool {
		if query == "" {
			return true
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), query) {
				return true
			}
		}
		return false
	}

	var out []chatModelOption
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		if p.Kind == harness.ProviderACPCLI {
			models := cachedByProvider[p.ID]
			if len(models) == 0 && svc != nil {
				models = svc.InstantCLIModels(p.ID)
			}
			if len(models) == 0 {
				id := p.ModelID
				if id == "" {
					id = "default"
				}
				models = []acpcli.ModelInfo{{ID: id, Name: id}}
			}
			for _, m := range models {
				label := strings.TrimSpace(m.Name)
				if label == "" {
					label = m.ID
				}
				tag := p.Name
				if m.ID == "default" {
					label = p.Name
					tag = "CLI"
				} else if label == tag {
					tag = "CLI"
				}
				if !matchesQuery(p.Name, p.ID, p.PresetID, m.ID, label) {
					continue
				}
				out = append(out, chatModelOption{
					ProviderID:   p.ID,
					ProviderName: p.Name,
					ProviderKind: p.Kind,
					ModelID:      m.ID,
					Label:        label,
					Tag:          tag,
					Ref:          formatModelRef(p.ID, m.ID),
					ModelInfo:    m,
				})
			}
			continue
		}

		// BYOK provider: merge CachedModels (plus configured ModelID).
		models := cachedByProvider[p.ID]
		if len(models) == 0 && svc != nil {
			models = svc.CachedModels(p.ID)
		}
		if len(models) > 0 {
			seen := make(map[string]bool, len(models)+1)
			if p.ModelID != "" {
				seen[p.ModelID] = true
				lbl := shortModelLabel(p.ModelID, p.Name)
				if matchesQuery(p.Name, p.ID, p.PresetID, p.ModelID, lbl) {
					tag := p.Name
					if tag == lbl {
						tag = ""
					}
					out = append(out, chatModelOption{
						ProviderID:   p.ID,
						ProviderName: p.Name,
						ProviderKind: p.Kind,
						ModelID:      p.ModelID,
						Label:        lbl,
						Tag:          tag,
						Ref:          formatModelRef(p.ID, p.ModelID),
						ModelInfo:    acpcli.ModelInfo{ID: p.ModelID, Name: lbl},
					})
				}
			}
			for _, m := range models {
				if m.ID == "" || seen[m.ID] {
					continue
				}
				seen[m.ID] = true
				lbl := strings.TrimSpace(m.Name)
				if lbl == "" {
					lbl = shortModelLabel(m.ID, p.Name)
				}
				if !matchesQuery(p.Name, p.ID, p.PresetID, m.ID, lbl) {
					continue
				}
				tag := p.Name
				if tag == lbl {
					tag = ""
				}
				out = append(out, chatModelOption{
					ProviderID:   p.ID,
					ProviderName: p.Name,
					ProviderKind: p.Kind,
					ModelID:      m.ID,
					Label:        lbl,
					Tag:          tag,
					Ref:          formatModelRef(p.ID, m.ID),
					ModelInfo:    m,
				})
			}
			continue
		}

		lbl := shortModelLabel(p.ModelID, p.Name)
		if !matchesQuery(p.Name, p.ID, p.PresetID, p.ModelID, lbl) {
			continue
		}
		tag := p.Name
		if tag == lbl {
			tag = ""
		}
		out = append(out, chatModelOption{
			ProviderID:   p.ID,
			ProviderName: p.Name,
			ProviderKind: p.Kind,
			ModelID:      p.ModelID,
			Label:        lbl,
			Tag:          tag,
			Ref:          formatModelRef(p.ID, p.ModelID),
			ModelInfo:    acpcli.ModelInfo{ID: p.ModelID, Name: lbl},
		})
	}
	return out
}

func shortModelLabel(modelID, fallback string) string {
	if modelID == "" {
		return fallback
	}
	if idx := strings.LastIndex(modelID, "/"); idx >= 0 && idx+1 < len(modelID) {
		return modelID[idx+1:]
	}
	return modelID
}

func (a *Workspace) renderChatModelOptionRow(opt chatModelOption, activeRef string) {
	tk := a.palette()
	selected := activeRef == opt.Ref

	iconName := "cpu"
	if opt.ProviderKind == harness.ProviderACPCLI {
		iconName = "terminal"
	}

	ui.ButtonBase().
		Label(opt.Label).
		Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(6, 8, 6, 12),
			s.Radius(6),
			s.Gap(10),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(tk.Tint(0.08))),
		).
		OnClick(func() {
			level := a.modelPreferences().Efforts[opt.Ref]
			if opt.Ref == a.selectedModelRef.Peek() {
				level = a.selectedThinking.Peek()
			}
			a.chooseModel(opt.Ref, level)
			a.modelMenuOpen.Set(false)
		}).
		Children(func() {
			ui.Icon(chrome.Icon(iconName)).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextSecondary), s.NoShrink(true))
			ui.Text(opt.Label).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13.5),
				s.TextAlign(s.Start),
				s.TextColor(tk.TextPrimary),
				s.SingleLine(true),
				s.MaxLines(1),
				s.Ellipsis("…"),
			)
			if opt.Tag != "" {
				ui.Text(opt.Tag).Style(
					s.MaxWidth(92),
					s.NoShrink(true),
					s.FontSize(12),
					s.FontFeatures("tnum"),
					s.TextColor(tk.TextSecondary),
					s.SingleLine(true),
					s.MaxLines(1),
					s.Ellipsis("…"),
				)
			}
			if selected {
				ui.Icon(chrome.Icon("check")).Style(s.Width(14), s.Height(14), s.TextColor(tk.Accent), s.NoShrink(true))
			}
		})
}

func (a *Workspace) renderDiscoveredCLIRow(cli acpcli.CLI) {
	tk := a.palette()
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(6, 8, 6, 12),
			s.Radius(6),
			s.Gap(10),
			s.Align(s.Center),
		).
		Children(func() {
			ui.Icon(chrome.Icon("terminal")).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextMuted), s.NoShrink(true))
			ui.Text(cli.Name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.TextColor(tk.TextSecondary), s.SingleLine(true))
			ui.Text(cli.Login).Style(s.FontSize(12), s.TextColor(tk.TextMuted), s.NoShrink(true))
		})
}

func (a *Workspace) activeModelButtonLabel() string {
	p, info, ok := a.activeProviderAndModelInfo()
	if !ok {
		return i18n.T("sidebar.agent.model.selectModel")
	}
	if p.Kind == harness.ProviderACPCLI && (p.ModelID == "" || p.ModelID == "default") {
		return p.Name
	}
	if info.Name != "" && info.Name != "Default" && info.ID == p.ModelID {
		return info.Name
	}
	if p.ModelID != "" {
		return shortModelLabel(p.ModelID, p.Name)
	}
	return p.Name
}

func parseThinkingEffort(raw string) harness.ThinkingLevel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "none":
		return harness.ThinkingOff
	case "minimal", "min":
		return harness.ThinkingMinimal
	case "low":
		return harness.ThinkingLow
	case "medium", "med":
		return harness.ThinkingMedium
	case "high":
		return harness.ThinkingHigh
	case "xhigh":
		return harness.ThinkingXHigh
	case "max":
		return harness.ThinkingMax
	default:
		return ""
	}
}

func normalizeThinkingLevels(caps harness.ModelCapabilities) []harness.ThinkingLevel {
	if len(caps.ThinkingLevels) > 0 {
		out := make([]harness.ThinkingLevel, 0, len(caps.ThinkingLevels))
		for _, l := range caps.ThinkingLevels {
			switch l {
			case harness.ThinkingOff, harness.ThinkingMinimal, harness.ThinkingLow, harness.ThinkingMedium, harness.ThinkingHigh, harness.ThinkingXHigh, harness.ThinkingMax:
				if !slices.Contains(out, l) {
					out = append(out, l)
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if !caps.Reasoning {
		return nil
	}
	return []harness.ThinkingLevel{
		harness.ThinkingOff,
		harness.ThinkingLow,
		harness.ThinkingMedium,
		harness.ThinkingHigh,
		harness.ThinkingMax,
	}
}

func thinkingLevelLabel(l harness.ThinkingLevel) string {
	switch l {
	case "":
		return i18n.T("sidebar.agent.thinking.default")
	case harness.ThinkingOff:
		return i18n.T("sidebar.agent.thinking.off")
	case harness.ThinkingMinimal:
		return i18n.T("sidebar.agent.thinking.minimal")
	case harness.ThinkingLow:
		return i18n.T("sidebar.agent.thinking.low")
	case harness.ThinkingMedium:
		return i18n.T("sidebar.agent.thinking.medium")
	case harness.ThinkingHigh:
		return i18n.T("sidebar.agent.thinking.high")
	case harness.ThinkingXHigh:
		return i18n.T("sidebar.agent.thinking.xhigh")
	case harness.ThinkingMax:
		return i18n.T("sidebar.agent.thinking.max")
	default:
		return string(l)
	}
}
