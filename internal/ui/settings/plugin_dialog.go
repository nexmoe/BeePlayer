package settings

import (
	"context"
	"image"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func pluginDetailsLabel(name string) string {
	return i18n.Tf("settings.plugin.detailsItem", map[string]any{"name": name})
}

type pluginDialogTarget struct {
	id           string
	localPackage *plugin.PackagePreview
	onReady      func()
}

func (w *SettingsWindow) OpenPluginDialog(id string) {
	w.OpenPluginDialogWithCompletion(id, nil)
}

// OpenPluginDialogWithCompletion calls onReady when this dialog installs or
// enables the plugin successfully.
func (w *SettingsWindow) OpenPluginDialogWithCompletion(id string, onReady func()) {
	ps := w.pluginState
	ps.detailsError.Set("")
	ps.detailsTarget.Set(&pluginDialogTarget{id: id, onReady: onReady})
	ps.detailsOpen.Set(true)
}

// OpenLocalPluginPackage validates a local .beeplugin archive and opens the
// plugin details dialog so the user can review and install it.
func (w *SettingsWindow) OpenLocalPluginPackage(archivePath string) error {
	preview, err := plugin.InspectPackage(archivePath)
	if err != nil {
		if w.pluginState != nil {
			w.pluginState.ShowError(err.Error())
		}
		return err
	}
	w.OpenLocalPluginDialog(preview)
	return nil
}

// OpenLocalPluginDialog opens the plugin details dialog for an inspected local
// .beeplugin package without installing it until the user confirms.
func (w *SettingsWindow) OpenLocalPluginDialog(preview *plugin.PackagePreview) {
	if preview == nil {
		return
	}
	ps := w.pluginState
	ps.detailsError.Set("")
	ps.detailsTarget.Set(&pluginDialogTarget{
		id:           preview.Manifest.Identifier,
		localPackage: preview,
	})
	ps.detailsOpen.Set(true)
}

// IsPluginDialogOpen reports whether the plugin details dialog is currently open.
func (w *SettingsWindow) IsPluginDialogOpen() bool {
	return w != nil && w.pluginState != nil && w.pluginState.detailsOpen.Peek()
}

// PluginDialogTargetID returns the identifier of the plugin currently shown in the dialog.
func (w *SettingsWindow) PluginDialogTargetID() string {
	if w == nil || w.pluginState == nil {
		return ""
	}
	if sel := w.pluginState.detailsTarget.Peek(); sel != nil {
		return sel.id
	}
	return ""
}

// PendingLocalPluginArchive returns the local .beeplugin archive path awaiting
// confirmation in the plugin details dialog, or "" when none is pending.
func (w *SettingsWindow) PendingLocalPluginArchive() string {
	if !w.IsPluginDialogOpen() {
		return ""
	}
	if sel := w.pluginState.detailsTarget.Peek(); sel != nil && sel.localPackage != nil {
		return sel.localPackage.ArchivePath
	}
	return ""
}

func (w *SettingsWindow) ClosePluginDialog() bool {
	if !w.pluginState.detailsOpen.Peek() {
		return false
	}
	w.pluginState.detailsOpen.Set(false)
	return true
}

// RenderPluginDialogs mounts the shared plugin overlays outside Settings,
// allowing the Sources page to keep its place when opening a plugin.
func (w *SettingsWindow) RenderPluginDialogs(colors func() studio.Colors) {
	w.bindUIContext(ui.Current())
	w.renderPluginModals(func() kubaiColors { return fromStudioColors(colors()) })
}

func pluginDialogSurfaceBg(sc kubaiColors) s.Color {
	if sc.dark {
		return s.RGBA(255, 255, 255, 0.045)
	}
	return s.RGBA(15, 23, 42, 0.032)
}

func pluginDialogPrimaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiPrimaryBtnStyle(colors),
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 20),
		s.Radius(9999),
		s.FontSize(13),
		s.FontWeight(s.Semibold),
	)
}

func pluginReadmeMarkdownTheme(sc kubaiColors) *markdown.Theme {
	codeBg := s.RGBA(15, 23, 42, 0.06)
	codeBlockBg := s.RGBA(15, 23, 42, 0.045)
	tableHeaderBg := s.RGBA(15, 23, 42, 0.035)
	ruleColor := s.RGBA(15, 23, 42, 0.08)
	if sc.dark {
		codeBg = s.RGBA(255, 255, 255, 0.09)
		codeBlockBg = s.RGBA(255, 255, 255, 0.055)
		tableHeaderBg = s.RGBA(255, 255, 255, 0.05)
		ruleColor = s.RGBA(255, 255, 255, 0.09)
	}
	th := &markdown.Theme{
		FontSize:            13,
		CodeFont:            "monospace",
		LineHeight:          1.62,
		CodeLineHeight:      1.55,
		Text:                sc.textPrimary.Alpha(0.86),
		Muted:               sc.textSecondary,
		Link:                sc.brand,
		Strong:              sc.textPrimary,
		StrongWeight:        600,
		LinkWeight:          500,
		Code:                sc.textPrimary.Alpha(0.9),
		CodeBackground:      codeBg,
		CodeSize:            12.0 / 13.0,
		InlineCodeSize:      0.88,
		InlineCodeMargin:    0.14,
		InlineCodePadding:   0.28,
		BlockSpacing:        0.72,
		ItemSpacing:         0.28,
		ListIndent:          1.55,
		QuoteBar:            sc.brand.Alpha(0.45),
		QuoteText:           sc.textSecondary,
		QuoteBarWidth:       2.5,
		Rule:                ruleColor,
		CodeBlockBackground: codeBlockBg,
		CodeBlockBorder:     s.Transparent,
		CodeBlockRadius:     10,
		CodeBlockPadding:    0.85,
		TableBorder:         ruleColor,
		TableHeader:         tableHeaderBg,
		TableStripe:         s.Transparent,
		TableCellPadding:    [2]float32{0.65, 0.42},
		TableMaxColumn:      26,
		Mark:                sc.warning.Alpha(0.24),
		Checkbox:            sc.brand,
	}
	headSizes := [6]float32{1.16, 1.06, 1.0, 0.96, 0.94, 0.92}
	headTops := [6]float32{0.35, 0.9, 0.75, 0.6, 0.55, 0.5}
	for i := range th.Headings {
		col := sc.textPrimary
		if i >= 3 {
			col = sc.textSecondary
		}
		th.Headings[i] = markdown.HeadingStyle{
			Size:   headSizes[i],
			Weight: 600,
			Color:  col,
			Top:    headTops[i],
			Bottom: 0.32,
		}
	}
	return th
}

// trimLeadingDuplicateHeading strips an initial ATX H1 line (e.g. "# Emby")
// when it repeats one of the plugin's titles already shown in the dialog header.
func trimLeadingDuplicateHeading(md string, titles ...string) string {
	trimmed := strings.TrimLeft(md, "\r\n\t ")
	if !strings.HasPrefix(trimmed, "# ") {
		return md
	}
	lineEnd := strings.IndexByte(trimmed, '\n')
	var firstLine, rest string
	if lineEnd < 0 {
		firstLine = trimmed
	} else {
		firstLine = trimmed[:lineEnd]
		rest = trimmed[lineEnd+1:]
	}
	heading := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(firstLine, "# ")), "#"))
	if heading == "" {
		return md
	}
	for _, t := range titles {
		if t = strings.TrimSpace(t); t != "" && strings.EqualFold(heading, t) {
			next := strings.TrimLeft(rest, "\r\n")
			if next != "" {
				return next
			}
			return md
		}
	}
	return md
}

func (w *SettingsWindow) renderPluginDialog(colors func() kubaiColors) {
	ps := w.pluginState
	rc := &renderCtx{colors: colors}
	c := ui.Current()
	target := func() (*plugin.ManagedPlugin, *plugin.StoreEntry, *plugin.PackagePreview) {
		sel := ps.detailsTarget.Get()
		var id string
		var localPkg *plugin.PackagePreview
		if sel != nil {
			id = sel.id
			localPkg = sel.localPackage
		}
		var installed *plugin.ManagedPlugin
		if list := ps.installed.Get(); id != "" {
			if index := slices.IndexFunc(list, func(p *plugin.ManagedPlugin) bool { return p.Manifest.Identifier == id }); index >= 0 {
				installed = list[index]
			}
		}
		entries := ps.storeEntries.Get()
		if index := slices.IndexFunc(entries, func(e plugin.StoreEntry) bool { return e.ID == id }); index >= 0 {
			return installed, &entries[index], localPkg
		}
		return installed, nil, localPkg
	}
	title := func() string {
		installed, entry, localPkg := target()
		switch {
		case localPkg != nil:
			return localPkg.Text(i18n.Locale(), localPkg.Manifest.Name)
		case installed != nil:
			return installed.Text(i18n.Locale(), installed.Manifest.Name)
		case entry != nil:
			return storeText(entry.Name)
		default:
			return i18n.T("settings.plugin.detailsTitle")
		}
	}
	subtitle := func() string {
		installed, entry, localPkg := target()
		if installed == nil && entry == nil && localPkg == nil {
			return ""
		}
		var parts []string
		var author, version string
		var cat plugin.PluginCategory
		if entry != nil {
			author, version, cat = strings.TrimSpace(entry.Author), entry.Version, entry.EffectiveCategory()
		}
		if installed != nil {
			if a := strings.TrimSpace(installed.Manifest.Author.Name); a != "" {
				author = a
			}
			if v := strings.TrimSpace(installed.Manifest.Version); v != "" {
				version = v
			}
			cat = installed.EffectiveCategory()
		}
		if localPkg != nil {
			if a := strings.TrimSpace(localPkg.Manifest.Author.Name); a != "" {
				author = a
			}
			pkgVer := formatVersionTag(localPkg.Manifest.Version)
			if installed != nil && !samePluginVersion(installed.Manifest.Version, localPkg.Manifest.Version) {
				if curVer := formatVersionTag(installed.Manifest.Version); curVer != "" && pkgVer != "" {
					version = curVer + " → " + pkgVer
				} else if pkgVer != "" {
					version = pkgVer
				}
			} else if pkgVer != "" {
				version = pkgVer
			}
			cat = localPkg.EffectiveCategory()
		} else {
			version = formatVersionTag(version)
		}
		if version != "" {
			parts = append(parts, version)
		}
		if author != "" {
			parts = append(parts, author)
		}
		if catLabel := pluginCategoryLabel(cat); catLabel != "" {
			parts = append(parts, catLabel)
		}
		return strings.Join(parts, " · ")
	}
	studio.ModalDialog(ps.detailsOpen, func() studio.Colors { return toStudioColors(colors()) }, studio.DialogOptions{
		Label: "Plugin Dialog", TitleFn: title, SubtitleFn: subtitle,
		Width: 560, MaxHeight: 680, ScrollBody: true, BodyGap: 14, ShowClose: true, CloseLabel: i18n.T("common.close"),
		Leading: func() {
			ui.Dynamic(func() {
				installed, entry, localPkg := target()
				var icon image.Image
				iconName := "plugins"
				official := entry != nil && entry.IsOfficial()
				if localPkg != nil {
					icon = localPkg.IconImage()
					iconName = storeEntryIconName(plugin.StoreEntry{
						ID:       localPkg.Manifest.Identifier,
						Category: string(localPkg.EffectiveCategory()),
					})
					if icon == nil && installed != nil {
						icon = installedPluginIcon(installed, entry)
					} else if icon == nil && entry != nil {
						icon = entry.IconImage()
					}
				} else if installed != nil {
					icon, iconName = installedPluginIcon(installed, entry), pluginIconName(installed)
				} else if entry != nil {
					icon, iconName = entry.IconImage(), storeEntryIconName(*entry)
				}
				if studio.RenderPluginIcon(icon, ps.detailsTarget.Get().id, 46, 12) {
					return
				}
				ui.Box().Role(ui.RoleNone).Style(
					s.Width(46),
					s.Height(46),
					s.Radius(12),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if official {
							return s.Background(sc.brand.Alpha(0.11))
						}
						return s.Background(pluginIconWellBg(sc))
					}),
				).Children(func() {
					kubaiLineIconView(iconName, 21, 1.8, func(bool) s.Color {
						sc := colors()
						if official {
							return sc.brand
						}
						return sc.textSecondary
					})
				})
			})
		},
		HeaderTrailing: func() {
			ui.Dynamic(func() {
				installed, entry, localPkg := target()
				if entry != nil && entry.IsOfficial() {
					ui.Badge(i18n.T("settings.plugin.filterOfficial")).Style(kubaiCompactBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
				}
				if localPkg != nil {
					ui.Badge(i18n.T("settings.plugin.originLocal")).
						Label("Plugin Origin Local "+localPkg.Manifest.Identifier).
						Style(kubaiCompactBadgeStyle(rc.sc, "warning"), s.NoShrink(true))
					return
				}
				if installed != nil && !installed.Enabled {
					ui.Badge(i18n.T("settings.plugin.builtinDisabled")).Style(kubaiCompactBadgeStyle(rc.sc, ""), s.NoShrink(true))
				}
				if installed != nil && !installed.Builtin {
					renderPluginOriginBadge(rc, installed, entry != nil)
				}
			})
		},
		HeaderExtra: func() {
			studio.DialogErrorBanner(ps.detailsError.Get, func() studio.Colors { return toStudioColors(colors()) }, "")
		},
		Body: func() {
			ui.Dynamic(func() {
				installed, entry, localPkg := target()
				if installed == nil && entry == nil && localPkg == nil {
					ui.Text(i18n.T("settings.plugin.unavailable")).Style(
						s.Width(s.Fill),
						s.FontSize(13),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
					)
					return
				}
				locale := i18n.Locale()
				var repo, description string
				var candidateTitles []string
				if entry != nil {
					repo, description = entry.URL, storeText(entry.Description)
					candidateTitles = append(candidateTitles, storeText(entry.Name), entry.Name)
				}
				if installed != nil {
					repo = installedPluginRepo(installed, repo)
					description = installed.Text(locale, installed.Manifest.Description)
					candidateTitles = append(candidateTitles, installed.Text(locale, installed.Manifest.Name), installed.Manifest.Name)
				}
				if localPkg != nil {
					if r := strings.TrimSpace(localPkg.Manifest.GHRepo); r != "" {
						repo = r
					} else if repo == "" {
						if _, ok := plugin.GitHubRepoSlug(localPkg.Manifest.Author.URL); ok {
							repo = localPkg.Manifest.Author.URL
						}
					}
					if d := strings.TrimSpace(localPkg.Text(locale, localPkg.Manifest.Description)); d != "" {
						description = d
					}
					candidateTitles = append(candidateTitles, localPkg.Text(locale, localPkg.Manifest.Name), localPkg.Manifest.Name)
				}
				if description != "" {
					ui.Text(description).Style(
						s.Width(s.Fill),
						s.FontSize(13.5),
						s.LineHeight(1.55),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary.Alpha(0.84)) }),
					)
				}
				hasRepoOrStats := repo != "" || (entry != nil && (entry.Downloads != nil || entry.Stars != nil || entry.Forks != nil || entry.License != "" || entry.UpdatedAt != "" || len(entry.Capabilities) > 0))
				if hasRepoOrStats {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						if repo != "" {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
								renderRepoLinkChip(rc, c, repo)
							})
						}
						if repo != "" || entry != nil {
							renderPluginMetricPills(rc, ps, repo, ps.detailsTarget.Get().id, entry)
						}
						if entry != nil && len(entry.Capabilities) > 0 {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5), s.Wrap(true)).Children(func() {
								for _, capName := range entry.Capabilities {
									if strings.TrimSpace(capName) == "" {
										continue
									}
									ui.Badge(capName).Style(kubaiCompactBadgeStyle(rc.sc, ""), s.Height(20), s.FontSize(10.5))
								}
							})
						}
						renderPluginMetaRow(rc, ps, repo, entry, "", "", installed != nil)
					})
				}
				if localPkg != nil {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(12, 14),
						s.Radius(14),
						s.BorderWidth(0),
						s.Gap(10),
						s.Dynamic(func() s.Attr { return s.Background(pluginDialogSurfaceBg(colors())) }),
					).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
							ui.Text(i18n.T("settings.plugin.permissions")).Style(
								s.FontSize(11.5),
								s.FontWeight(s.Semibold),
								s.LetterSpacing(0.2),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
							)
							if base := filepath.Base(localPkg.ArchivePath); base != "" && base != "." {
								ui.Text(base).Tooltip(localPkg.ArchivePath).Style(
									s.MinWidth(0),
									s.FontSize(11),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							}
						})
						renderPluginPermissionBadges(rc, localPkg.Manifest.Permissions)
						if localPkg.Manifest.HasPermission(plugin.PermissionNetwork) && len(localPkg.Manifest.AllowedDomains) > 0 {
							ui.Text(strings.Join(localPkg.Manifest.AllowedDomains, ", ")).Style(
								s.Width(s.Fill),
								s.FontSize(11.5),
								s.LineHeight(1.45),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
							)
						}
					})
				} else if installed != nil && !installed.Builtin {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(12, 14),
						s.Radius(14),
						s.BorderWidth(0),
						s.Gap(10),
						s.Dynamic(func() s.Attr { return s.Background(pluginDialogSurfaceBg(colors())) }),
					).Children(func() {
						ui.Text(i18n.T("settings.plugin.permissionsAndActions")).Style(
							s.FontSize(11.5),
							s.FontWeight(s.Semibold),
							s.LetterSpacing(0.2),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
						)
						w.renderInstalledPluginActions(rc, installed, title(), ui.NewSignal(false))
					})
				}
				w.renderPluginReadme(rc, localPkg, installed, entry, repo, locale, candidateTitles)
			})
		},
		FooterLeading: func() {
			ui.Dynamic(func() {
				id := ps.detailsTarget.Get().id
				if id == "" {
					return
				}
				ui.Text(id).Style(
					s.MinWidth(0),
					s.FontSize(11),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
				)
			})
		},
		Footer: func() {
			ui.Dynamic(func() {
				installed, entry, localPkg := target()
				selection, name := ps.detailsTarget.Get(), title()
				id := selection.id
				actionText := func(action string) func() string {
					return func() string {
						if ps.isInstalling(id) {
							return i18n.T("common.installing")
						}
						if ps.detailsError.Get() != "" {
							return i18n.T("common.retry")
						}
						return i18n.T(action)
					}
				}
				switch {
				case localPkg != nil:
					action, label := "common.install", "settings.plugin.installItem"
					if installed != nil {
						if plugin.IsNewerVersion(localPkg.Manifest.Version, installed.Manifest.Version) {
							action, label = "common.update", "settings.plugin.updateItem"
						} else {
							action, label = "settings.plugin.reinstall", "settings.plugin.reinstallItem"
						}
					}
					studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, func() studio.Colors { return toStudioColors(colors()) }, func() {
						w.ClosePluginDialog()
					}).Disabled(func() bool { return ps.isInstalling(id) })
					ui.PrimaryButton(actionText(action)).Label(i18n.Tf(label, map[string]any{"name": name})).
						Disabled(func() bool { return ps.isInstalling(id) }).
						Style(pluginDialogPrimaryBtnStyle(rc.sc)).
						OnClick(func() {
							archivePath := localPkg.ArchivePath
							w.runPluginDialogAction(selection, func() error { return ps.installLocalArchive(archivePath) })
						})
				case entry != nil && (installed == nil || entry.Bundle != "" && plugin.IsNewerVersion(entry.Version, installed.Manifest.Version)):
					action, label := "common.install", "settings.plugin.installItem"
					if installed != nil {
						action, label = "common.update", "settings.plugin.updateItem"
					}
					ui.PrimaryButton(actionText(action)).Label(i18n.Tf(label, map[string]any{"name": name})).
						Disabled(func() bool { return ps.isInstalling(id) }).
						Style(pluginDialogPrimaryBtnStyle(rc.sc)).
						OnClick(func() {
							w.runPluginDialogAction(selection, func() error { return ps.installStoreEntry(context.Background(), *entry) })
						})
				case installed != nil && !installed.Enabled && w.deps.Plugins != nil:
					ui.PrimaryButton(i18n.T("settings.plugin.enable")).
						Label(i18n.Tf("settings.plugin.enableItem", map[string]any{"name": name})).
						Disabled(func() bool { return ps.isInstalling(id) }).
						Style(pluginDialogPrimaryBtnStyle(rc.sc)).
						OnClick(func() {
							w.runPluginDialogAction(selection, func() error {
								if err := w.deps.Plugins.Enable(id); err != nil {
									return err
								}
								ps.postMain(func() {
									if w.deps.OnPluginsChanged != nil {
										w.deps.OnPluginsChanged()
									}
									ps.RefreshInstalled()
								})
								return nil
							})
						})
				case installed != nil:
					ui.Row().Style(
						s.Height(32),
						s.Padding(0, 14),
						s.Radius(9999),
						s.Align(s.Center),
						s.Gap(5),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(s.Background(sc.positive.Alpha(0.13)), s.TextColor(sc.positive))
						}),
					).Children(func() {
						kubaiLineIconView("check", 13, 2.1, func(bool) s.Color { return colors().positive })
						ui.Text(i18n.T("common.installed")).Style(
							s.FontSize(12.5),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().positive) }),
						)
					})
				}
			})
		},
	})
}

func (w *SettingsWindow) runPluginDialogAction(selection *pluginDialogTarget, action func() error) {
	ps := w.pluginState
	id := selection.id
	if !ps.beginInstall(id) {
		return
	}
	ps.detailsError.Set("")
	go func() {
		err := action()
		ps.postMain(func() {
			ps.endInstall(id)
			if ps.detailsTarget.Peek() != selection || !ps.detailsOpen.Peek() {
				if err != nil {
					ps.notifyError(err.Error())
				}
				return
			}
			if err != nil {
				ps.detailsError.Set(err.Error())
				return
			}
			if selection.localPackage != nil {
				ps.detailsTarget.Set(&pluginDialogTarget{id: id, onReady: selection.onReady})
			}
			if selection.onReady != nil {
				w.ClosePluginDialog()
				selection.onReady()
			}
		})
	}()
}

func (w *SettingsWindow) renderPluginReadme(rc *renderCtx, localPkg *plugin.PackagePreview, installed *plugin.ManagedPlugin, entry *plugin.StoreEntry, repo, locale string, candidateTitles []string) {
	type readmeResult struct {
		text string
		err  error
		done bool
	}
	c := ui.Current()
	store := w.deps.PluginStore
	if store == nil {
		store = &plugin.StoreClient{}
	}

	// Fast-path local packages, installed bundles, and embedded store packages so opening
	// the dialog displays the localized guide immediately without a loading flash.
	localText := ""
	if localPkg != nil {
		localText = localPkg.ReadmeIn(locale)
	}
	if localText == "" {
		localText = installed.ReadmeIn(locale)
	}
	if localText == "" && entry != nil {
		localText = store.BundledReadmeIn(*entry, locale)
	}

	initial := readmeResult{text: localText, done: localText != "" || repo == ""}
	result := ui.NewSignal(initial)

	if !initial.done {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		ui.OnCleanup(cancel)
		go func() {
			text, err := store.FetchReadmeIn(ctx, repo, locale)
			c.Post(func() {
				// Teardown cancels the request. A timeout still displays the load error.
				if ctx.Err() != context.Canceled {
					result.Set(readmeResult{text: text, err: err, done: true})
				}
			})
		}()
	}

	ui.Dynamic(func() {
		current := result.Get()
		switch {
		case !current.done:
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(14, 16),
				s.Radius(14),
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr { return s.Background(pluginDialogSurfaceBg(rc.sc())) }),
			).Children(func() {
				kubaiLineIconView("book-open", 13.5, 1.8, kubaiMutedIconColor)
				ui.Text(i18n.T("settings.plugin.loadingReadme")).Style(
					s.FontSize(12.5),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
				)
			})
		case current.err != nil:
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(14, 16),
				s.Radius(14),
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr { return s.Background(pluginDialogSurfaceBg(rc.sc())) }),
			).Children(func() {
				kubaiLineIconView("info", 13.5, 1.8, kubaiMutedIconColor)
				ui.Text(i18n.T("settings.plugin.readmeLoadError")).Style(
					s.FontSize(12.5),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
				)
			})
		case current.text != "":
			body := trimLeadingDuplicateHeading(current.text, candidateTitles...)
			slug, fromGitHub := plugin.GitHubRepoSlug(repo)
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(16, 18),
				s.Radius(14),
				s.BorderWidth(0),
				s.Gap(10),
				s.Dynamic(func() s.Attr { return s.Background(pluginDialogSurfaceBg(rc.sc())) }),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					kubaiLineIconView("book-open", 13, 1.8, kubaiMutedIconColor)
					ui.Text(i18n.T("settings.plugin.readmeHeading")).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Semibold),
						s.LetterSpacing(0.2),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})
				markdown.View(body, &markdown.Options{
					Theme:      pluginReadmeMarkdownTheme(rc.sc()),
					Extensions: parser.Default,
					OnLink: func(raw string) bool {
						if strings.HasPrefix(raw, "#") {
							return false
						}
						u, err := url.Parse(raw)
						if err != nil {
							return true
						}
						if fromGitHub && !u.IsAbs() && u.Host == "" {
							base := &url.URL{Scheme: "https", Host: "github.com", Path: "/" + slug + "/blob/HEAD/"}
							u = base.ResolveReference(u)
						}
						if (u.Scheme == "https" || u.Scheme == "http") && ui.SafeToOpen(u.String()) {
							c.OpenURL(u.String())
						}
						return true
					},
				}).Style(s.Width(s.Fill))
			})
		}
	})
}
