package settings

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func pluginMessage(key string) string { return i18n.T("settings.plugin." + key) }
func pluginValue(key, value string) string {
	return i18n.Tf("settings.plugin."+key, map[string]any{"value": value})
}
func pluginVersionText(key, version string) string {
	return i18n.Tf("settings.plugin."+key, map[string]any{"version": version})
}

func pluginNote(rc *renderCtx, text string) {
	if text == "" {
		return
	}
	ui.Text(text).Style(
		s.Width(s.Fill),
		s.FontSize(12.5),
		s.LineHeight(1.48),
		s.TextAlign(s.Start),
		s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
	)
}

func pluginDialogCardStyle(rc *renderCtx) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Padding(16, 18),
		s.Radius(16),
		s.BorderWidth(0),
		s.Gap(12),
		s.Dynamic(func() s.Attr {
			return s.Background(pluginDialogSurfaceBg(rc.sc()))
		}),
	)
}

func appStoreDivider(rc *renderCtx) {
	ui.Divider().Role(ui.RoleNone).Style(
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr { return s.Background(pluginHairlineBg(rc)) }),
	)
}

func appStoreSectionHeading(rc *renderCtx, title string, trailing func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Wrap(true),
	).Children(func() {
		ui.Text(title).Style(
			s.FontSize(15.5),
			s.FontWeight(s.Bold),
			s.LetterSpacing(-0.2),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)
		if trailing != nil {
			trailing()
		}
	})
}

func appStoreInfoRow(rc *renderCtx, label, value string, customValue func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(34),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	).Children(func() {
		ui.Text(label).Style(
			s.FontSize(12.5),
			s.SingleLine(true),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
		)
		if customValue != nil {
			ui.Row().Style(s.MinWidth(0), s.Align(s.Center), s.Justify(s.End)).Children(customValue)
			return
		}
		ui.Text(value).Tooltip(value).Style(
			s.MinWidth(0),
			s.FontSize(12.5),
			s.FontWeight(s.Medium),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.Ellipsis("…"),
			s.TextAlign(s.End),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.9)) }),
		)
	})
}

func pluginSectionHeader(rc *renderCtx, iconName, title string, trailing func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
		s.Wrap(true),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
			if iconName != "" {
				kubaiLineIconView(iconName, 13, 1.8, kubaiMutedIconColor)
			}
			ui.Text(title).Style(
				s.FontSize(12),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(0.15),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		})
		if trailing != nil {
			trailing()
		}
	})
}

func pluginCallout(rc *renderCtx, tone, iconName string, body func()) {
	if iconName == "" {
		iconName = "info"
	}
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(12),
		s.BorderWidth(0),
		s.Align(s.Start),
		s.Gap(8),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			switch tone {
			case "danger":
				return s.Background(sc.danger.Alpha(0.11))
			case "warning":
				return s.Background(sc.warning.Alpha(0.11))
			case "brand":
				return s.Background(sc.brand.Alpha(0.11))
			default:
				return s.Background(pluginDialogSurfaceBg(sc))
			}
		}),
	).Children(func() {
		ui.Box().Role(ui.RoleNone).Style(
			s.Padding(2, 0, 0, 0),
			s.NoShrink(true),
		).Children(func() {
			kubaiLineIconView(iconName, 14, 1.85, func(bool) s.Color {
				sc := rc.sc()
				switch tone {
				case "danger":
					return sc.danger
				case "warning":
					return sc.warning
				case "brand":
					return sc.brand
				default:
					return sc.textSecondary
				}
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(5)).Children(body)
	})
}

func pluginCalloutText(rc *renderCtx, text string) {
	if text == "" {
		return
	}
	ui.Text(text).Style(
		s.Width(s.Fill),
		s.FontSize(12.5),
		s.LineHeight(1.48),
		s.TextAlign(s.Start),
		s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.88)) }),
	)
}

func renderPluginDisclosureTrigger(rc *renderCtx, label string, open *ui.Signal[bool]) {
	ui.ButtonBase().
		Role(ui.RoleButton).
		Label(label).
		Style(
			s.Height(24),
			s.Padding(0, 4, 0, 0),
			s.Radius(6),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(4),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.textMuted),
					s.Hover(s.TextColor(sc.textPrimary)),
				)
			}),
		).
		OnClick(func() { open.Set(!open.Peek()) }).
		Children(func() {
			ui.Dynamic(func() {
				icon := "chevron-right"
				if open.Get() {
					icon = "chevron-down"
				}
				kubaiLineIconView(icon, 12, 1.85, kubaiSubtleIconColor)
			})
			ui.Text(label).Role(ui.RoleNone).Style(
				s.FontSize(12),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
			)
		})
}

func pluginDisclosure(rc *renderCtx, label string, body func()) {
	open := ui.NewSignal(false)
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6)).Children(func() {
		renderPluginDisclosureTrigger(rc, label, open)
		ui.Show(open.Get, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Gap(6),
			).Children(body)
		})
	})
}

func permissionIconName(perm string) string {
	switch perm {
	case "network-request", "oauth-callback":
		return "globe"
	case "beeplayer-source", "beeplayer-library", "library-read", "library-write":
		return "layers"
	case "beeplayer-scraper", "agent-extend":
		return "sparkles"
	case "beeplayer-danmaku", "show-osd", "show-alert":
		return "message-square"
	case "playback-read", "playback-control", "video-overlay", "mpv-shaders":
		return "play"
	case "console", "exec", "extman-call":
		return "terminal"
	case "file-system", "storage-db":
		return "folder"
	case "downloads":
		return "download"
	case "preferences", "ui-slots", "ui-windows", "ui-modify", "sidebar", "commands", "theme-read", "theme-override":
		return "sliders"
	case "secrets":
		return "eye"
	case "transcript-read", "transcript-write":
		return "book-open"
	default:
		return "info"
	}
}

func renderCapabilityBadges(rc *renderCtx, caps []string) {
	var clean []string
	for _, capName := range caps {
		if text := strings.TrimSpace(capName); text != "" {
			clean = append(clean, text)
		}
	}
	if len(clean) == 0 {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5), s.Wrap(true)).Children(func() {
		for i, text := range clean {
			if i > 0 {
				ui.Text("·").Role(ui.RoleNone).Style(
					s.FontSize(11.5),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted.Alpha(0.6)) }),
				)
			}
			ui.Text(text).Style(
				s.FontSize(11.5),
				s.LineHeight(1.4),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		}
	})
}

func renderInlineDomains(rc *renderCtx, domains []string) {
	var clean []string
	for _, domain := range domains {
		if d := strings.TrimSpace(domain); d != "" {
			clean = append(clean, d)
		}
	}
	if len(clean) == 0 {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Wrap(true)).Children(func() {
		for i, d := range clean {
			if i > 0 {
				ui.Text("·").Role(ui.RoleNone).Style(
					s.FontSize(11.5),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted.Alpha(0.6)) }),
				)
			}
			ui.Text(d).Style(
				s.FontSize(11.5),
				s.LineHeight(1.4),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		}
	})
}

func renderPermissionSection(rc *renderCtx, title string, permissions, domains, extraCapabilities []string) {
	showAdvanced := ui.NewSignal(false)
	hasAdvanced := len(permissions) > 0 || len(extraCapabilities) > 0
	var trailing func()
	if hasAdvanced {
		trailing = func() {
			renderPluginDisclosureTrigger(rc, pluginMessage("advanced"), showAdvanced)
		}
	}
	appStoreDivider(rc)
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		appStoreSectionHeading(rc, title, trailing)
		renderPermissionScopeBody(rc, permissions, domains, extraCapabilities, showAdvanced)
	})
}

func renderPermissionScope(rc *renderCtx, permissions, domains []string) {
	showAdvanced := ui.NewSignal(false)
	renderPermissionScopeBody(rc, permissions, domains, nil, showAdvanced)
	if len(permissions) > 0 {
		renderPluginDisclosureTrigger(rc, pluginMessage("advanced"), showAdvanced)
	}
}

func renderPermissionScopeBody(rc *renderCtx, permissions, domains, extraCapabilities []string, showAdvanced *ui.Signal[bool]) {
	if len(permissions) == 0 && len(domains) == 0 {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
			kubaiLineIconView("check", 13.5, 1.9, func(bool) s.Color { return rc.sc().positive })
			ui.Text(pluginMessage("sandboxed")).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13),
				s.LineHeight(1.45),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		})
		if showAdvanced != nil && len(extraCapabilities) > 0 {
			ui.Show(showAdvanced.Get, func() {
				renderCapabilityBadges(rc, extraCapabilities)
			})
		}
		return
	}

	hasNetworkPerm := slices.Contains(permissions, "network-request")
	ui.Box().Role(ui.RoleNone).Style(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(200))),
		s.GapY(10), s.GapX(16),
		s.Align(s.Start),
	).Children(func() {
		for _, permission := range permissions {
			spec, ok := plugin.LookupPermission(permission)
			key := permission
			if !ok {
				key = "unknown"
			}
			icon := permissionIconName(key)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
				ui.Box().Role(ui.RoleNone).Style(
					s.Width(16),
					s.Height(19),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
					kubaiLineIconView(icon, 14, 1.75, kubaiMutedIconColor)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(pluginMessage("permission."+key)).Style(
						s.Width(s.Fill),
						s.FontSize(12.5),
						s.LineHeight(1.45),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.88)) }),
					)
					if permission == "network-request" && len(domains) > 0 {
						renderInlineDomains(rc, domains)
					}
					if showAdvanced != nil {
						ui.Show(showAdvanced.Get, func() {
							tip := fmt.Sprintf("L%d", spec.Level)
							if ok && spec.Description != "" {
								tip = fmt.Sprintf("L%d — %s", spec.Level, spec.Description)
							}
							ui.Text(fmt.Sprintf("%s · L%d", permission, spec.Level)).
								Label(fmt.Sprintf("Permission %s L%d", permission, spec.Level)).
								Tooltip(tip).
								Style(
									s.FontSize(11),
									s.LineHeight(1.35),
									s.FontFeatures("tnum"),
									s.TextAlign(s.Start),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
								)
						})
					}
				})
			})
		}
		if !hasNetworkPerm && len(domains) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
				ui.Box().Role(ui.RoleNone).Style(
					s.Width(16),
					s.Height(19),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
					kubaiLineIconView("globe", 14, 1.75, kubaiMutedIconColor)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(pluginMessage("allowedSites")).Style(
						s.Width(s.Fill),
						s.FontSize(12.5),
						s.LineHeight(1.45),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.88)) }),
					)
					renderInlineDomains(rc, domains)
				})
			})
		}
	})

	if showAdvanced != nil && len(extraCapabilities) > 0 {
		ui.Show(showAdvanced.Get, func() {
			renderCapabilityBadges(rc, extraCapabilities)
		})
	}
}

func (ps *PluginPageState) dependencyName(id string) string {
	for _, p := range ps.installed.Get() {
		if p.Manifest.Identifier == id {
			return p.Text(i18n.Locale(), p.Manifest.Name)
		}
	}
	for _, entry := range ps.storeEntriesGet() {
		if entry.ID == id {
			return storeText(entry.Name)
		}
	}
	return id
}

func (ps *PluginPageState) issueText(issue plugin.CompatibilityIssue, v *plugin.Manifest) string {
	switch issue.Code {
	case plugin.ERR_PLUGIN_DOWNGRADE:
		return pluginVersionText("olderPackage", issue.Required)
	case "MANIFEST_UNKNOWN":
		return ""
	case "ERR_RELEASE_UNAVAILABLE":
		return pluginMessage("invalid")
	case "ERR_HOST_TOO_OLD":
		return pluginVersionText("hostOld", issue.Required)
	case "ERR_API_UNSUPPORTED":
		return pluginMessage("api")
	case "ERR_CAPABILITY_REQUIRED", "WARN_CAPABILITY_UNAVAILABLE":
		if issue.Capability == "utils.exec@1" && issue.Code == "ERR_CAPABILITY_REQUIRED" {
			return pluginMessage("desktop")
		}
		if v != nil && v.Features[issue.Feature].Title != "" {
			return pluginValue("missingFeature", v.Features[issue.Feature].Title)
		}
		if issue.Code == "WARN_CAPABILITY_UNAVAILABLE" {
			return pluginMessage("limited")
		}
		return pluginMessage("unsupported")
	case "ERR_EXTENSION_REQUIRED", "WARN_EXTENSION_UNAVAILABLE":
		return pluginValue("extension", issue.Required)
	case "ERR_DEPENDENCY_MISSING":
		return pluginValue("dependency", ps.dependencyName(issue.Required))
	case "ERR_DEPENDENCY_VERSION":
		return pluginValue("dependencyVersion", ps.dependencyName(issue.Required))
	case "ERR_DEPENDENCY_CYCLE":
		return pluginMessage("dependencyCycle")
	case "ERR_DEPENDENT_IN_USE":
		return pluginMessage("dependencyInUse")
	case "ERR_PLUGIN_DUPLICATE":
		return pluginMessage("duplicate")
	case "ERR_RECOVERY_FAILED":
		return pluginMessage("restoreFailed")
	case "ERR_MANIFEST_INVALID":
		return pluginMessage("invalid")
	case "ERR_WITHDRAWN", "ERR_RELEASE_WITHDRAWN":
		return pluginMessage("withdrawn")
	}
	return pluginMessage("unknownCompatibility")
}

func reportUnavailable(report plugin.CompatibilityReport) bool {
	return report.Status == "blocked" || report.Status == "unknown"
}

func (ps *PluginPageState) reportSummary(report plugin.CompatibilityReport, v *plugin.Manifest) string {
	if len(report.Issues) > 0 {
		return ps.issueText(report.Issues[0], v)
	}
	if report.Status == "degraded" {
		return pluginMessage("limited")
	}
	if report.Status == "blocked" {
		return pluginMessage("unsupported")
	}
	return ""
}

func (ps *PluginPageState) renderReport(rc *renderCtx, report plugin.CompatibilityReport, v *plugin.Manifest) {
	// Catalog rows without a manifest use the Check compatibility action.
	if len(report.Issues) == 1 && report.Issues[0].Code == "MANIFEST_UNKNOWN" {
		return
	}
	tone := "warning"
	if report.Status == "blocked" {
		tone = "danger"
	}
	if len(report.Issues) == 0 {
		summary := ps.reportSummary(report, v)
		if summary == "" {
			return
		}
		pluginCallout(rc, tone, "info", func() {
			pluginCalloutText(rc, summary)
		})
		return
	}
	pluginCallout(rc, tone, "info", func() {
		for _, issue := range report.Issues {
			pluginCalloutText(rc, ps.issueText(issue, v))
		}
		pluginDisclosure(rc, pluginMessage("advanced"), func() {
			for _, issue := range report.Issues {
				pluginNote(rc, strings.TrimSpace(strings.Join([]string{issue.Code, issue.Path, issue.Capability, issue.Required, issue.Actual}, " ")))
			}
		})
	})
}

func (ps *PluginPageState) installedState(p *plugin.ManagedPlugin) string {
	if m := ps.w.deps.Plugins; m != nil {
		if version := m.PendingUpdate(p.Manifest.Identifier); version != "" {
			return pluginVersionText("queued", version)
		}
		if version := m.RestoredVersion(p.Manifest.Identifier); version != "" {
			return pluginVersionText("restored", version)
		}
	}
	if !p.Available() {
		reason := ps.reportSummary(p.Compatibility, &p.Manifest)
		if reason == "" {
			reason = pluginMessage("startup")
		}
		return pluginMessage("paused") + " · " + reason
	}
	if p.Compatibility.Status == "degraded" {
		return pluginMessage("limited")
	}
	return i18n.T("common.installed")
}

func (ps *PluginPageState) recommend(entry plugin.StoreEntry) (plugin.StoreEntry, plugin.CompatibilityReport) {
	if ps.w.deps.PluginStore == nil || ps.w.deps.Plugins == nil {
		return entry, plugin.CompatibilityReport{}
	}
	return ps.w.deps.PluginStore.Recommend(entry, ps.w.deps.Plugins)
}

func (ps *PluginPageState) storeSummary(entry, chosen plugin.StoreEntry, report plugin.CompatibilityReport) string {
	if len(entry.Releases) > 0 && chosen.Version != "" {
		for _, r := range entry.Releases {
			if !r.Withdrawn && plugin.IsNewerVersion(r.Version, chosen.Version) && !reportUnavailable(report) {
				return pluginVersionText("selected", chosen.Version)
			}
		}
	}
	return ps.reportSummary(report, chosen.Manifest)
}

func (ps *PluginPageState) renderDiscoveryIssues(rc *renderCtx, query string) bool {
	m := ps.w.deps.Plugins
	if m == nil {
		return false
	}
	found := false
	for _, issue := range m.DiscoveryIssues() {
		if query != "" && !strings.Contains(strings.ToLower(issue.Name), strings.ToLower(query)) {
			continue
		}
		found = true
		renderPluginCardContainer(rc, "Plugin recovery "+issue.Key, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				pluginNote(rc, issue.Name)
				pluginNote(rc, ps.issueText(plugin.CompatibilityIssue{Code: issue.Code}, nil))
				pluginDisclosure(rc, pluginMessage("advanced"), func() { pluginNote(rc, issue.Code) })
				if issue.Code == "ERR_RECOVERY_FAILED" {
					ui.Button(pluginMessage("viewRecovery")).Style(kubaiCompactSecondaryBtnStyle(rc.sc)).OnClick(func() {
						if m.Plugin(issue.Name) != nil {
							ps.w.OpenPluginDialog(issue.Name)
						} else {
							ps.w.chooseLocalPlugin()
						}
					})
					return
				}
				confirm := ui.NewSignal(false)
				ui.Dynamic(func() {
					if !confirm.Get() {
						ui.Button(i18n.T("common.remove")).Label(pluginValue("removeBroken", issue.Name)).Style(kubaiCompactDangerBtnStyle(rc.sc)).OnClick(func() { confirm.Set(true) })
						return
					}
					ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
						ui.Button(i18n.T("common.cancel")).Style(kubaiCompactSecondaryBtnStyle(rc.sc)).OnClick(func() { confirm.Set(false) })
						ui.Button(pluginValue("removeBroken", issue.Name)).Style(kubaiCompactDangerBtnStyle(rc.sc)).OnClick(func() {
							if err := m.RemoveDiscoveryIssue(issue.Key); err != nil {
								ps.notifyError(pluginMessage("failed"))
								return
							}
							ps.RefreshInstalled()
						})
					})
				})
			})
		})
	}
	return found
}

func (ps *PluginPageState) renderPluginControls(rc *renderCtx, p *plugin.ManagedPlugin) {
	m := ps.w.deps.Plugins
	if m == nil {
		return
	}
	id := p.Manifest.Identifier
	pending := m.PendingUpdate(id) != ""
	var visibleOptional []string
	for _, permission := range p.Manifest.OptionalPermissions {
		granted := slices.Contains(m.GrantedPermissions(id), permission)
		if !granted && !m.OptionalPermissionAvailable(id, permission) {
			continue
		}
		visibleOptional = append(visibleOptional, permission)
	}
	if !pending && len(visibleOptional) == 0 {
		return
	}

	update := func(fn func() error) {
		err := fn()
		if err != nil {
			ps.detailsError.Set(pluginMessage("failed"))
		} else {
			ps.detailsError.Set("")
		}
		ps.RefreshInstalled()
	}

	ui.Divider().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		return s.Background(pluginHairlineBg(rc))
	}))

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		if pending {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Button(pluginMessage("cancelQueue")).Style(kubaiCompactSecondaryBtnStyle(rc.sc)).OnClick(func() { update(func() error { return m.CancelUpdate(id) }) })
			})
		}
		for _, permission := range visibleOptional {
			perm := permission
			granted := slices.Contains(m.GrantedPermissions(id), perm)
			action := pluginMessage("allow")
			if granted {
				action = pluginMessage("revoke")
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(pluginMessage("optionalAccess")).Style(
					s.FontSize(11.5),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
				)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(pluginMessage("permission."+perm)).Style(
							s.Width(s.Fill),
							s.FontSize(12.5),
							s.LineHeight(1.45),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.88)) }),
						)
						if granted && perm == "downloads" {
							ui.Text(pluginMessage("revokeEffect")).Style(
								s.Width(s.Fill),
								s.FontSize(11.5),
								s.LineHeight(1.4),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
							)
						}
					})
					ui.Button(action).Style(kubaiCompactSecondaryBtnStyle(rc.sc), s.NoShrink(true)).OnClick(func() {
						update(func() error { return m.SetOptionalPermission(id, perm, !granted) })
						if ps.w.deps.OnPluginsChanged != nil {
							ps.w.deps.OnPluginsChanged()
						}
					})
				})
			})
		}
	})
}

func pluginSourceName(entry *plugin.StoreEntry) string {
	source := pluginMessage("storeHeading")
	if entry != nil {
		if u, err := url.Parse(entry.URL); err == nil && u.Hostname() != "" {
			source = u.Hostname()
		}
	}
	return source
}

func pluginSourceText(entry *plugin.StoreEntry) string {
	return pluginValue("source", pluginSourceName(entry))
}

func renderPluginSource(rc *renderCtx, entry *plugin.StoreEntry) {
	pluginNote(rc, pluginSourceText(entry))
}

func (ps *PluginPageState) renderInstallReview(rc *renderCtx, sel *pluginDialogTarget, p *plugin.ManagedPlugin, entry *plugin.StoreEntry) {
	plan := sel.plan
	if plan == nil {
		return
	}
	manifest := &plan.Manifest
	sourceLabel := pluginSourceText(entry)
	if sel.localPackage != nil {
		sourceLabel = pluginValue("source", pluginMessage("originLocal"))
	}

	ps.renderReport(rc, plan.Compatibility, manifest)

	var warnings []string
	if p != nil {
		if !plan.FeaturesKnown {
			warnings = append(warnings, pluginMessage("unknownChanges"))
		}
		for _, id := range plan.LostFeatures {
			label := id
			if f := p.Manifest.Features[id]; f.Title != "" {
				label = p.Text(i18n.Locale(), f.Title)
			}
			warnings = append(warnings, pluginValue("lost", label))
		}
	}
	if len(warnings) > 0 {
		pluginCallout(rc, "warning", "info", func() {
			for _, wText := range warnings {
				pluginCalloutText(rc, wText)
			}
		})
	}

	ui.Column().Style(pluginDialogCardStyle(rc)).Children(func() {
		heading := pluginMessage("permissions")
		perms, domains := manifest.Permissions, manifest.AllowedDomains
		if p != nil && len(plan.AddedPermissions)+len(plan.AddedDomains) > 0 {
			heading = pluginMessage("newAccess")
			perms, domains = plan.AddedPermissions, plan.AddedDomains
		}
		pluginSectionHeader(rc, "sliders", heading, func() {
			ui.Text(sourceLabel).Style(
				s.MinWidth(0),
				s.FontSize(11.5),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		})
		if manifest.Identifier != "" {
			ui.Text(manifest.Identifier).Style(
				s.Width(s.Fill),
				s.FontSize(11.5),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		}
		renderPermissionScope(rc, perms, domains)
	})

	for _, dep := range plan.Dependencies {
		depItem := dep
		src := pluginMessage("storeHeading")
		for _, e := range ps.storeEntriesGet() {
			if e.ID == depItem.Identifier {
				if u, err := url.Parse(e.URL); err == nil && u.Hostname() != "" {
					src = u.Hostname()
				}
				break
			}
		}
		ui.Column().Style(pluginDialogCardStyle(rc)).Children(func() {
			pluginSectionHeader(rc, "plug", pluginValue("dependency", depItem.Name+" "+depItem.Version), func() {
				ui.Text(pluginValue("source", src)).Style(
					s.MinWidth(0),
					s.FontSize(11.5),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
				)
			})
			renderPermissionScope(rc, depItem.Permissions, depItem.AllowedDomains)
		})
	}
}

// A target owns exactly one pending check/preview. Closing or replacing the
// target cancels pending downloads and revalidation, then discards consent.
func (ps *PluginPageState) discardTarget() {
	if old := ps.detailsTarget.Peek(); old != nil {
		if old.cancel != nil {
			old.cancel()
			old.cancel = nil
		}
		if old.plan != nil {
			old.plan.Close()
			old.plan = nil
		}
	}
}

func (ps *PluginPageState) openTarget(sel *pluginDialogTarget) {
	if ps.permDiffOpen.Peek() {
		ps.finishPermissionReview(false)
	}
	ps.discardTarget()
	ps.detailsError.Set("")
	ps.detailsTarget.Set(sel)
	ps.detailsOpen.Set(true)
}

func (sel *pluginDialogTarget) requestID() string {
	if sel.id == "" {
		return "@direct"
	}
	return sel.id
}

func (ps *PluginPageState) activeTarget(sel *pluginDialogTarget) bool {
	return ps.detailsOpen.Peek() && ps.detailsTarget.Peek() == sel
}

func (ps *PluginPageState) showPlanError(sel *pluginDialogTarget, err error) {
	copy := *sel
	copy.plan = nil
	copy.cancel = nil
	copy.retry = plugin.Retryable(err)
	copy.errorCode = "ERR_PLUGIN_CHANGE"
	// Only stable error codes can be displayed. Underlying I/O errors can
	// include user paths, signed URLs or plugin-controlled messages.
	if code, _, ok := strings.Cut(err.Error(), ":"); ok && strings.HasPrefix(code, "ERR_") && len(code) < 64 && strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_0123456789") == "" {
		copy.errorCode = code
	}
	msg := pluginMessage("failed")
	switch {
	case copy.retry:
		copy.errorCode = "ERR_NETWORK"
		msg = pluginMessage("network")
	case errors.Is(err, plugin.ErrPlanChanged):
		copy.errorCode = "ERR_PLAN_CHANGED"
		msg = pluginMessage("changed")
	case errors.Is(err, plugin.ErrPackageMismatch):
		copy.errorCode = "ERR_PACKAGE_MISMATCH"
		msg = pluginMessage("invalid")
	case errors.Is(err, zip.ErrFormat), strings.HasPrefix(err.Error(), "ERR_MANIFEST_INVALID"):
		copy.errorCode = "ERR_MANIFEST_INVALID"
		msg = pluginMessage("invalid")
	}
	if errors.Is(err, plugin.ErrDowngrade) {
		copy.errorCode = plugin.ERR_PLUGIN_DOWNGRADE
		if p := ps.w.deps.Plugins.Plugin(sel.id); p != nil {
			msg = pluginVersionText("olderPackage", p.Manifest.Version)
		}
	} else if m := ps.w.deps.Plugins; m != nil {
		if prev := m.RestoredVersion(sel.id); prev != "" {
			msg = pluginVersionText("restored", prev)
		} else if p := m.Plugin(sel.id); p != nil && p.Available() {
			msg += " " + pluginMessage("unchanged")
		}
	}
	ps.openTarget(&copy)
	ps.detailsError.Set(msg)
}

func (ps *PluginPageState) prepareTarget(sel *pluginDialogTarget, entry *plugin.StoreEntry) {
	manager := ps.w.deps.Plugins
	if manager == nil || !ps.activeTarget(sel) || !ps.beginInstall(sel.requestID()) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	checking := *sel
	checking.cancel = cancel
	checking.errorCode = ""
	sel = &checking
	ps.detailsTarget.Set(sel)
	ps.detailsError.Set("")
	local := sel.localPackage
	go func() {
		var plan *plugin.InstallPlan
		var err error
		if local != nil {
			plan, err = plugin.PrepareLocal(local.ArchivePath, manager)
			if err == nil && (local.SHA256 == "" || plan.SHA256 != local.SHA256) {
				err = plugin.ErrPackageMismatch
			}
		} else {
			plan, err = ps.w.deps.PluginStore.Prepare(ctx, *entry, manager)
		}
		ps.postMain(func() {
			ps.endInstall(sel.requestID())
			defer cancel()
			if ctx.Err() != nil || !ps.activeTarget(sel) {
				if plan != nil {
					plan.Close()
				}
				return
			}
			sel.cancel = nil
			if err != nil {
				if plan != nil {
					plan.Close()
				}
				ps.showPlanError(sel, err)
				return
			}
			next := *sel
			next.id = plan.Manifest.Identifier
			next.retry = false
			// Local package details already show the digest-bound manifest. A
			// changed scope or feature loss needs a separate decision.
			current := manager.Plugin(next.id)
			localReviewed := local != nil && (current == nil || (!plan.NeedsApproval && current.EffectiveOrigin() == plugin.OriginLocal))
			catalogReviewed := entry != nil && current == nil && entry.Manifest != nil && entry.SHA256 != "" && strings.EqualFold(entry.SHA256, plan.SHA256)
			if (localReviewed || catalogReviewed) && !reportUnavailable(plan.Compatibility) && len(plan.Dependencies) == 0 {
				ps.applyPlan(sel, plan)
				return
			}
			next.plan = plan
			ps.openTarget(&next)
		})
	}()
}

func (ps *PluginPageState) applyPlan(sel *pluginDialogTarget, plan *plugin.InstallPlan) {
	if !ps.activeTarget(sel) || !ps.beginInstall(sel.id) {
		if sel.plan != plan {
			plan.Close()
		}
		return
	}
	// Transfer ownership of the verified package before the user can close
	// this window or navigate to another plugin.
	ctx, cancel := context.WithCancel(context.Background())
	sel.plan = nil
	applying := *sel
	applying.cancel = cancel
	sel = &applying
	ps.detailsTarget.Set(sel)
	ps.detailsError.Set("")
	offerSource := ps.w.deps.OfferSourceSetup
	manager := ps.w.deps.Plugins
	go func() {
		defer cancel()
		p, upgraded, err := plan.Apply(ctx, true)
		plan.Close()
		// A lazy provider publishes its connection form only on activation.
		// Limit that work to the plugin the user just chose to install.
		setup := err == nil && !upgraded && sel.onReady == nil && offerSource != nil && p != nil && p.Available()
		if setup && ctx.Err() == nil && p.State == plugin.StateReadyLazy && p.Manifest.HasPermission(plugin.PermissionBeePlayerSource) {
			err = manager.ActivateOnDemand(p.Manifest.Identifier)
		}
		ps.postMain(func() {
			ps.endInstall(sel.id)
			ps.RefreshInstalled()
			if ps.w.deps.OnPluginsChanged != nil {
				ps.w.deps.OnPluginsChanged()
			}
			if !ps.activeTarget(sel) {
				return
			}
			if errors.Is(err, plugin.ErrUpdateQueued) {
				ps.openTarget(&pluginDialogTarget{id: sel.id})
				return
			}
			if err != nil {
				ps.showPlanError(sel, err)
				return
			}
			if p != nil && p.Available() && sel.onReady != nil {
				ps.w.ClosePluginDialog()
				sel.onReady()
				return
			}
			if setup && offerSource(p.Manifest.Identifier) {
				ps.w.ClosePluginDialog()
				return
			}
			ps.openTarget(&pluginDialogTarget{id: sel.id})
		})
	}()
}

func (ps *PluginPageState) renderBlockedAction(rc *renderCtx, sel *pluginDialogTarget, report plugin.CompatibilityReport, entry *plugin.StoreEntry) {
	primary := func(label string, fn func()) {
		ui.PrimaryButton(label).Style(pluginDialogPrimaryBtnStyle(rc.sc)).OnClick(fn)
	}
	for _, issue := range report.Issues {
		switch issue.Code {
		case "ERR_DEPENDENCY_MISSING", "ERR_DEPENDENCY_VERSION":
			if issue.Code == "ERR_DEPENDENCY_MISSING" && entry != nil && entry.TrustedRelease() && sel.plan == nil && sel.localPackage == nil {
				primary(pluginMessage("reviewTogether"), func() { ps.prepareTarget(sel, entry) })
				return
			}
			if issue.Required != "" && issue.Required != sel.id {
				primary(pluginMessage("viewDependency"), func() { ps.w.OpenPluginDialog(issue.Required) })
				return
			}
		case "ERR_CAPABILITY_REQUIRED":
			primary(pluginMessage("viewDevices"), func() {
				next := *sel
				next.showDevices = true
				next.devices = slices.Clone(report.Issues)
				next.plan = nil
				ps.openTarget(&next)
			})
			return
		}
	}
	for _, issue := range report.Issues {
		if issue.Action == "updateHost" {
			primary(pluginMessage("checkHost"), func() {
				ps.w.ClosePluginDialog()
				if ps.w.deps.OnCheckForUpdates != nil {
					ps.w.deps.OnCheckForUpdates()
				} else {
					ps.w.SelectPage(PageAbout)
				}
			})
			return
		}
	}
	primary(i18n.T("common.close"), func() { ps.w.ClosePluginDialog() })
}

func (ps *PluginPageState) renderInstallFooter(rc *renderCtx, sel *pluginDialogTarget, name string, p *plugin.ManagedPlugin, entry *plugin.StoreEntry, report plugin.CompatibilityReport) {
	w := ps.w
	m := w.deps.Plugins
	if m == nil {
		return
	}
	primary := func(text, label string, action func()) {
		if label == "" {
			label = text
		}
		ui.PrimaryButton(text).Label(label).Style(pluginDialogPrimaryBtnStyle(rc.sc)).OnClick(action)
	}
	cancel := func(text string) {
		studio.Button(text, studio.ButtonSecondary, func() studio.Colors { return toStudioColors(rc.sc()) }, func() { w.ClosePluginDialog() })
	}
	if ps.isInstalling(sel.requestID()) {
		if sel.cancel != nil {
			cancel(i18n.T("common.cancel"))
		} else {
			ui.Text(i18n.T("common.installing"))
		}
		return
	}
	if ps.detailsError.Get() != "" {
		switch {
		case sel.retry:
			primary(i18n.T("common.retry"), "", func() { ps.prepareTarget(sel, entry) })
		case sel.localPackage != nil:
			primary(pluginMessage("chooseFile"), "", func() { w.ClosePluginDialog(); w.chooseLocalPlugin() })
		default:
			primary(pluginMessage("backStore"), "", func() {
				w.ClosePluginDialog()
				w.SelectPage(PagePlugin)
				ps.storeFilter.Set(pluginFilterNone)
				ps.storeCategory.Set(storeAll)
			})
		}
		return
	}
	if sel.showDevices {
		cancel(i18n.T("common.close"))
		return
	}
	if p != nil && m.PendingUpdate(sel.id) != "" {
		cancel(i18n.T("common.close"))
		return
	}
	var version string
	switch {
	case sel.plan != nil:
		version = sel.plan.Manifest.Version
		report = sel.plan.Compatibility
	case sel.localPackage != nil:
		version = sel.localPackage.Manifest.Version
	case entry != nil:
		version = entry.Version
	}
	candidate := sel.plan != nil || sel.localPackage != nil || sel.explicit != nil || entry != nil && (p == nil || plugin.IsNewerVersion(version, p.Manifest.Version))
	if !candidate && p != nil && !p.Available() {
		report = p.Compatibility
	}
	if report.Status == "blocked" || report.Status == "unknown" && (sel.localPackage != nil || sel.plan != nil || !candidate) {
		ps.renderBlockedAction(rc, sel, report, entry)
		return
	}
	if candidate {
		if sel.localPackage != nil || sel.plan != nil {
			cancel(i18n.T("common.cancel"))
		}
		action, label := i18n.T("common.install"), "installItem"
		if p != nil {
			switch {
			case plugin.IsNewerVersion(version, p.Manifest.Version):
				action, label = pluginVersionText("updateVersion", version), "updateItem"
			default:
				action, label = pluginVersionText("reinstallVersion", version), "reinstallItem"
			}
		}
		if plan := sel.plan; plan != nil {
			if len(plan.Dependencies) > 0 {
				action, label = pluginMessage("together"), ""
			} else if p != nil && len(plan.AddedPermissions)+len(plan.AddedDomains) > 0 {
				action, label = pluginMessage("allowUpdate"), ""
			}
			primary(action, "", func() { ps.applyPlan(sel, plan) })
			return
		}
		if sel.localPackage == nil {
			if p != nil && sel.explicit != nil && version != "" {
				label = ""
			} else if p != nil {
				action, label = pluginMessage("reviewUpdate"), ""
			} else if entry == nil || entry.Manifest == nil || entry.SHA256 == "" {
				action, label = pluginMessage("check"), ""
			}
		}
		if label != "" {
			label = i18n.Tf("settings.plugin."+label, map[string]any{"name": name})
		}
		primary(action, label, func() { ps.prepareTarget(sel, entry) })
		return
	}
	if p == nil {
		return
	}
	ui.Row().Style(
		s.Height(32),
		s.Padding(0, 14),
		s.Radius(9999),
		s.Align(s.Center),
		s.Gap(5),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			return s.Of(s.Background(sc.positive.Alpha(0.13)), s.TextColor(sc.positive))
		}),
	).Children(func() {
		kubaiLineIconView("check", 13, 2.1, func(bool) s.Color { return rc.sc().positive })
		ui.Text(i18n.T("common.installed")).Style(
			s.FontSize(12.5),
			s.FontWeight(s.Semibold),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().positive) }),
		)
	})
}
