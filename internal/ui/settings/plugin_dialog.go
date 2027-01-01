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
	explicit     *plugin.StoreEntry
	plan         *plugin.InstallPlan
	cancel       context.CancelFunc
	retry        bool
	errorCode    string
	showDevices  bool
	devices      []plugin.CompatibilityIssue
}

func (w *SettingsWindow) OpenPluginDialog(id string) {
	w.OpenPluginDialogWithCompletion(id, nil)
}

// OpenPluginDialogWithCompletion calls onReady after a successful installation.
func (w *SettingsWindow) OpenPluginDialogWithCompletion(id string, onReady func()) {
	ps := w.pluginState
	ps.openTarget(&pluginDialogTarget{id: id, onReady: onReady})
}

// OpenLocalPluginPackage validates a local .beeplugin archive and opens the
// plugin details dialog so the user can review and install it.
func (w *SettingsWindow) OpenLocalPluginPackage(archivePath string) error {
	preview, err := plugin.InspectPackage(archivePath)
	if err != nil {
		if w.pluginState != nil {
			w.pluginState.ShowError(pluginMessage("invalid"))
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
	ps.openTarget(&pluginDialogTarget{id: preview.Manifest.Identifier, localPackage: preview})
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
	w.pluginState.discardTarget()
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
		s.Padding(0, 18),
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
	rc := &renderCtx{colors: colors, bigScreen: w.isBigScreen, bigScreenPeek: w.isBigScreenPeek}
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
		if sel != nil && sel.explicit != nil {
			return installed, sel.explicit, localPkg
		}
		entries := ps.storeEntriesGet()
		if index := slices.IndexFunc(entries, func(e plugin.StoreEntry) bool { return e.ID == id }); index >= 0 {
			if localPkg != nil {
				return installed, nil, localPkg
			}
			chosen, _ := ps.recommend(entries[index])
			return installed, &chosen, localPkg
		}
		return installed, nil, localPkg
	}
	reportFor := func(sel *pluginDialogTarget, installed *plugin.ManagedPlugin, entry *plugin.StoreEntry) plugin.CompatibilityReport {
		switch {
		case sel.plan != nil:
			return sel.plan.Compatibility
		case sel.localPackage != nil && w.deps.Plugins != nil:
			return w.deps.Plugins.CheckInstallCompatibility(sel.localPackage.Manifest)
		case entry != nil && (installed == nil || sel.explicit != nil || plugin.IsNewerVersion(entry.Version, installed.Manifest.Version)):
			_, report := ps.recommend(*entry)
			return report
		case installed != nil:
			return installed.Compatibility
		}
		return plugin.CompatibilityReport{}
	}
	title := func() string {
		if sel := ps.detailsTarget.Get(); sel.plan != nil && sel.explicit != nil && sel.explicit.Name == "" {
			return sel.plan.Manifest.Name
		}
		installed, entry, localPkg := target()
		switch {
		case localPkg != nil:
			return localPkg.Text(i18n.Locale(), localPkg.Manifest.Name)
		case installed != nil:
			return installed.Text(i18n.Locale(), installed.Manifest.Name)
		case entry != nil && entry.Name != "":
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
			if installed != nil && plugin.IsNewerVersion(localPkg.Manifest.Version, installed.Manifest.Version) {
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
			sel := ps.detailsTarget.Get()
			var upcoming string
			switch {
			case sel.plan != nil:
				upcoming = sel.plan.Manifest.Version
			case entry != nil && (installed == nil || sel.explicit != nil || plugin.IsNewerVersion(entry.Version, installed.Manifest.Version)):
				upcoming = entry.Version
			}
			version = formatVersionTag(version)
			if upcoming != "" {
				if installed != nil && plugin.IsNewerVersion(upcoming, installed.Manifest.Version) {
					version = formatVersionTag(installed.Manifest.Version) + " → " + formatVersionTag(upcoming)
				} else {
					version = formatVersionTag(upcoming)
				}
			}
		}
		if version != "" {
			parts = append(parts, version)
		}
		if author != "" {
			parts = append(parts, author)
		}
		if catLabel := pluginCategoryLabel(cat); catLabel != "" && c.Size().Get().Width >= 480 {
			parts = append(parts, catLabel)
		}
		return strings.Join(parts, " · ")
	}
	studio.ModalDialog(ps.detailsOpen, func() studio.Colors { return toStudioColors(colors()) }, studio.DialogOptions{
		Label: "Plugin Dialog", OnClose: func() { w.ClosePluginDialog() }, TitleFn: title, SubtitleFn: subtitle,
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
				if installed != nil {
					if !installed.Builtin {
						renderPluginOriginBadge(rc, installed, entry != nil)
					}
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
				sel := ps.detailsTarget.Get()
				if sel.errorCode != "" {
					pluginDisclosure(rc, pluginMessage("advanced"), func() { pluginNote(rc, sel.errorCode) })
				}
				report := reportFor(sel, installed, entry)
				switch {
				case sel.cancel != nil && ps.isInstalling(sel.requestID()):
					pluginCallout(rc, "brand", "clock", func() {
						pluginCalloutText(rc, pluginMessage("checking"))
					})
					return
				case sel.showDevices:
					pluginCallout(rc, "warning", "info", func() {
						for _, issue := range sel.devices {
							if issue.Code != "ERR_CAPABILITY_REQUIRED" {
								continue
							}
							if issue.Capability == "utils.exec@1" {
								pluginCalloutText(rc, pluginMessage("desktop"))
								continue
							}
							if permission := plugin.CapabilityPermissions()[issue.Capability]; permission != "" {
								pluginCalloutText(rc, pluginValue("needsService", pluginMessage("permission."+permission)))
							} else {
								pluginCalloutText(rc, pluginMessage("deviceSupport"))
							}
						}
					})
					return
				case sel.plan != nil:
					ps.renderInstallReview(rc, sel, installed, entry)
					view := sel.presentation(installed, entry)
					renderPluginIntro(rc, view)
					renderPluginMedia(rc, view)
					return
				}

				// 1. Noteworthy status or compatibility banners (installation status is shown as a header badge).
				if installed != nil && localPkg == nil {
					pendingVer := ""
					restoredVer := ""
					if w.deps.Plugins != nil {
						pendingVer = w.deps.Plugins.PendingUpdate(installed.Manifest.Identifier)
						restoredVer = w.deps.Plugins.RestoredVersion(installed.Manifest.Identifier)
					}
					switch {
					case pendingVer != "":
						pluginCallout(rc, "brand", "clock", func() {
							pluginCalloutText(rc, pluginVersionText("queued", pendingVer))
						})
					case restoredVer != "":
						pluginCallout(rc, "warning", "rotate-ccw", func() {
							pluginCalloutText(rc, pluginVersionText("restored", restoredVer))
						})
					case !installed.Available():
						pluginCallout(rc, "danger", "info", func() {
							pluginCalloutText(rc, ps.installedState(installed))
						})
					case installed.Compatibility.Status == "degraded":
						pluginCallout(rc, "warning", "info", func() {
							pluginCalloutText(rc, pluginMessage("limited"))
						})
					}
					if installed.Compatibility.Status != "" && installed.Compatibility.Status != "compatible" {
						ps.renderReport(rc, installed.Compatibility, &installed.Manifest)
					}
				}
				if localPkg != nil {
					ps.renderReport(rc, report, &localPkg.Manifest)
					if installed != nil && !reportUnavailable(report) {
						if installed.Manifest.Features == nil || localPkg.Manifest.Features == nil {
							pluginCallout(rc, "warning", "info", func() {
								pluginCalloutText(rc, pluginMessage("unknownChanges"))
							})
						}
					}
				} else if entry != nil {
					if sel.explicit == nil && !reportUnavailable(report) {
						if msg := ps.storeSummary(*entry, *entry, report); msg != "" && report.Status != "degraded" {
							pluginCallout(rc, "brand", "info", func() {
								pluginCalloutText(rc, msg)
							})
						}
					}
					if installed == nil || sel.explicit != nil || plugin.IsNewerVersion(entry.Version, installed.Manifest.Version) {
						ps.renderReport(rc, report, entry.Manifest)
					}
					if sel.explicit != nil && sel.explicit.Name == "" {
						return
					}
				}

				// 2. Gather metadata for the App Store metric strip & bottom Information table.
				locale := i18n.Locale()
				var repo, author, version, license, identifier, sourceName string
				var cat plugin.PluginCategory
				var candidateTitles []string
				if entry != nil {
					repo = entry.URL
					author = strings.TrimSpace(entry.Author)
					version = formatVersionTag(entry.Version)
					license = strings.TrimSpace(entry.License)
					identifier = entry.ID
					cat = entry.EffectiveCategory()
					sourceName = pluginSourceName(entry)
					if len(entry.Releases) > 0 {
						// Keep archive download links (which may contain tokens) out of the repository chip.
						repo = ""
						for _, catalog := range ps.storeEntriesGet() {
							if catalog.ID == entry.ID {
								repo = catalog.URL
								break
							}
						}
					}
					candidateTitles = append(candidateTitles, storeText(entry.Name), entry.Name)
				}
				if installed != nil {
					repo = installedPluginRepo(installed, repo)
					if a := strings.TrimSpace(installed.Manifest.Author.Name); a != "" {
						author = a
					}
					if v := formatVersionTag(installed.Manifest.Version); v != "" {
						version = v
					}
					identifier = installed.Manifest.Identifier
					cat = installed.EffectiveCategory()
					switch pluginDisplayOrigin(installed, entry != nil) {
					case plugin.OriginDev:
						sourceName = i18n.T("settings.plugin.originDev")
					case plugin.OriginLocal:
						sourceName = i18n.T("settings.plugin.originLocal")
					case plugin.OriginBuiltin:
						sourceName = i18n.T("settings.plugin.builtinBadge")
					default:
						if sourceName == "" {
							sourceName = pluginMessage("storeHeading")
						}
					}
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
					if a := strings.TrimSpace(localPkg.Manifest.Author.Name); a != "" {
						author = a
					}
					if v := formatVersionTag(localPkg.Manifest.Version); v != "" {
						version = v
					}
					identifier = localPkg.Manifest.Identifier
					cat = localPkg.EffectiveCategory()
					sourceName = i18n.T("settings.plugin.originLocal")
					candidateTitles = append(candidateTitles, localPkg.Text(locale, localPkg.Manifest.Name), localPkg.Manifest.Name)
				}
				if identifier == "" {
					identifier = sel.id
				}
				catLabel := pluginCategoryLabel(cat)

				// 3. App Store horizontal metric strip (only populated metrics, zero fabricated fields).
				w.renderPluginMetricStrip(rc, ps, repo, identifier, entry, version, catLabel, author)

				showStorePermissionsCard := localPkg == nil && installed == nil && entry != nil && entry.Manifest != nil && entry.SHA256 != ""
				showInstalledCard := localPkg == nil && installed != nil && installed.CanUninstall()
				showInstalledActions := localPkg == nil && installed != nil && (installed.CanUninstall() || hasPluginSettingsPage(installed))
				hasPermissionsCard := localPkg != nil || showInstalledCard || showStorePermissionsCard

				var extraCaps []string
				if entry != nil && len(entry.Capabilities) > 0 {
					extraCaps = entry.Capabilities
				}

				// 4. Quick management actions for installed plugins (always reachable without scrolling past README).
				if showInstalledActions {
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						w.renderInstalledPluginActions(rc, installed, title(), ui.NewSignal(false))
						if showInstalledCard {
							ps.renderPluginControls(rc, installed)
						}
					})
				}

				// 5. What's New (changelog) & Screenshots (App Store preview flow).
				view := sel.presentation(installed, entry)
				hasChangelog := view.Changelog != ""
				hasScreenshots := view.ScreenshotCount > 0
				if hasChangelog {
					if showInstalledActions {
						appStoreDivider(rc)
					}
					renderPluginChangelog(rc, view)
				}
				if hasScreenshots {
					if hasChangelog || showInstalledActions {
						appStoreDivider(rc)
					}
					renderScreenshotGallery(rc, view)
				}

				// 6. Description & Guide (editorial content before Permissions & Information).
				if view.Description != "" {
					if hasChangelog || hasScreenshots || showInstalledActions {
						appStoreDivider(rc)
					}
					renderPluginIntro(rc, view)
				}
				w.renderPluginReadme(rc, localPkg, installed, entry, repo, locale, candidateTitles)

				// 7. Permissions (flat editorial section matching Description & Information).
				switch {
				case localPkg != nil:
					renderPermissionSection(rc, i18n.T("settings.plugin.permissions"), localPkg.Manifest.Permissions, localPkg.Manifest.AllowedDomains, nil)
				case showInstalledCard:
					renderPermissionSection(rc, pluginMessage("permissions"), installed.Manifest.Permissions, installed.Manifest.AllowedDomains, extraCaps)
				case showStorePermissionsCard:
					renderPermissionSection(rc, pluginMessage("permissions"), entry.Manifest.Permissions, entry.Manifest.AllowedDomains, extraCaps)
				}

				// 8. Information table (App Store key-value rows at the very bottom).
				w.renderPluginInfoSection(rc, c, ps, repo, entry, localPkg, author, catLabel, version, sourceName, license, identifier, !hasPermissionsCard, extraCaps)
			})
		},
		FooterLeading: func() {
			ui.Dynamic(func() {
				sel := ps.detailsTarget.Get()
				id := sel.id
				if id == "" || sel.localPackage != nil || sel.plan != nil || sel.showDevices {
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
				installed, entry, _ := target()
				sel := ps.detailsTarget.Get()
				ps.renderInstallFooter(rc, sel, title(), installed, entry, reportFor(sel, installed, entry))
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
			ps.RefreshInstalled()
			if w.deps.OnPluginsChanged != nil {
				w.deps.OnPluginsChanged()
			}
			if !ps.activeTarget(selection) {
				return
			}
			if err != nil {
				ps.showPlanError(selection, err)
				return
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
			appStoreDivider(rc)
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				appStoreSectionHeading(rc, i18n.T("settings.plugin.readmeHeading"), nil)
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

func (w *SettingsWindow) renderPluginMetricStrip(rc *renderCtx, ps *PluginPageState, repo, fallbackID string, entry *plugin.StoreEntry, version, category, author string) {
	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		loading := ps.starsLoading.Get()
		resolved := resolvePluginStats(stats, stars, repo, entry)
		slug, isGH := plugin.GitHubRepoSlug(repo)
		accTarget := fallbackID
		if isGH {
			accTarget = slug
		}

		type metricCell struct {
			caption string
			value   string
			accName string
			tooltip string
			icon    string
		}
		var cells []metricCell
		if version != "" {
			cells = append(cells, metricCell{
				caption: pluginMessage("infoVersion"),
				value:   version,
			})
		}
		if category != "" {
			cells = append(cells, metricCell{
				caption: pluginMessage("infoCategory"),
				value:   category,
			})
		}
		if resolved.HasStars || (isGH && loading) {
			val := "…"
			tip := i18n.T("settings.plugin.loadingStars")
			if resolved.HasStars {
				val = formatStarCount(resolved.Stars)
				tip = i18n.Tf("settings.plugin.starsTooltip", map[string]any{"count": resolved.Stars})
			}
			cells = append(cells, metricCell{
				caption: pluginMessage("infoStars"),
				value:   val,
				accName: "Stars " + accTarget,
				tooltip: tip,
				icon:    "star",
			})
		}
		if resolved.HasDownloads {
			cells = append(cells, metricCell{
				caption: pluginMessage("infoDownloads"),
				value:   formatStarCount(resolved.Downloads),
				accName: "Downloads " + accTarget,
				tooltip: i18n.Tf("settings.plugin.downloadsTooltip", map[string]any{"count": resolved.Downloads}),
			})
		}
		if len(cells) < 3 && author != "" {
			cells = append(cells, metricCell{
				caption: pluginMessage("infoDeveloper"),
				value:   author,
			})
		}
		if len(cells) == 0 {
			return
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
			appStoreDivider(rc)
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(10, 0),
				s.Align(s.Center),
			).Children(func() {
				for i, cell := range cells {
					if i > 0 {
						ui.Box().Role(ui.RoleNone).Style(
							s.Width(1),
							s.Height(26),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr { return s.Background(pluginHairlineBg(rc)) }),
						)
					}
					c := cell
					col := ui.Column().Style(
						s.Grow(1),
						s.MinWidth(0),
						s.Padding(0, 6),
						s.Align(s.Center),
						s.Gap(3),
					)
					if c.accName != "" {
						col.Label(c.accName)
					}
					if c.tooltip != "" {
						col.Tooltip(c.tooltip)
					}
					col.Children(func() {
						ui.Text(c.caption).Style(
							s.FontSize(10.5),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
						)
						ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(3), s.MaxWidth(s.Fill)).Children(func() {
							if c.icon == "star" {
								starFilledIconView(11.5, s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().warning) }))
							}
							ui.Text(c.value).Style(
								s.MinWidth(0),
								s.FontSize(13.5),
								s.FontWeight(s.Semibold),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
							)
						})
					})
				}
			})
			appStoreDivider(rc)
		})
	})
}

func (w *SettingsWindow) renderPluginInfoSection(rc *renderCtx, c *ui.Context, ps *PluginPageState, repo string, entry *plugin.StoreEntry, localPkg *plugin.PackagePreview, author, category, version, sourceName, license, identifier string, showStandaloneCaps bool, extraCaps []string) {
	ui.Dynamic(func() {
		stats := ps.repoStats.Get()
		stars := ps.repoStars.Get()
		resolved := resolvePluginStats(stats, stars, repo, entry)
		lic := strings.TrimSpace(license)
		if lic == "" {
			lic = strings.TrimSpace(resolved.License)
		}

		type infoItem struct {
			label  string
			value  string
			custom func()
		}
		var rows []infoItem
		if author != "" {
			rows = append(rows, infoItem{label: pluginMessage("infoDeveloper"), value: author})
		}
		if category != "" {
			rows = append(rows, infoItem{label: pluginMessage("infoCategory"), value: category})
		}
		if version != "" {
			rows = append(rows, infoItem{label: pluginMessage("infoVersion"), value: version})
		}
		if sourceName != "" {
			rows = append(rows, infoItem{label: pluginMessage("infoSource"), value: sourceName})
		}
		if localPkg != nil {
			if base := filepath.Base(localPkg.ArchivePath); base != "" && base != "." {
				rows = append(rows, infoItem{label: pluginMessage("infoPackage"), value: base})
			}
		}
		if lic != "" {
			rows = append(rows, infoItem{label: pluginMessage("infoLicense"), value: lic})
		}
		if repo != "" {
			repoURL := repo
			rows = append(rows, infoItem{
				label: pluginMessage("infoRepository"),
				custom: func() {
					renderRepoLinkChip(rc, c, repoURL)
				},
			})
		}
		if identifier != "" {
			rows = append(rows, infoItem{label: pluginMessage("infoIdentifier"), value: identifier})
		}

		if len(rows) == 0 && !(showStandaloneCaps && len(extraCaps) > 0) {
			return
		}

		appStoreDivider(rc)
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			appStoreSectionHeading(rc, pluginMessage("infoHeading"), nil)
			ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
				for i, row := range rows {
					if i > 0 {
						appStoreDivider(rc)
					}
					appStoreInfoRow(rc, row.label, row.value, row.custom)
				}
			})
			if showStandaloneCaps && len(extraCaps) > 0 {
				ui.Box().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0)).Children(func() {
					pluginDisclosure(rc, pluginMessage("advanced"), func() {
						renderCapabilityBadges(rc, extraCaps)
					})
				})
			}
		})
	})
}
