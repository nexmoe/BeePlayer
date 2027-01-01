package agentpane

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const composerMaxFiles = 10

type composerFileAttachment struct {
	Name string
	Path string
	Size int64
}

func (a *Workspace) availableSkillOptions() []composerMentionOption {
	var sks []skills.Skill
	byName := make(map[string]harness.SkillPref)
	if svc := a.service(); svc != nil {
		sks = svc.ListSkills()
		if prefs, err := svc.ListSkillPrefs(context.Background()); err == nil {
			for _, p := range prefs {
				byName[p.SkillName] = p
			}
		}
	}
	if len(sks) == 0 {
		a.mu.RLock()
		sks = slices.Clone(a.allSkills)
		a.mu.RUnlock()
	}

	out := make([]composerMentionOption, 0, max(len(sks), 6))
	if len(sks) == 0 {
		for _, name := range agent.DefaultSidebarSkillNames() {
			out = append(out, composerMentionOption{
				Kind:        "skill",
				ID:          name,
				Label:       skillDisplayLabel(name),
				Description: name,
				InsertToken: "$" + name,
				Icon:        "sparkles",
			})
		}
		return out
	}

	order := func(name string) int {
		if pref, ok := byName[name]; ok {
			return pref.SortOrder
		}
		return 10000
	}
	slices.SortFunc(sks, func(x, y skills.Skill) int {
		if a.host.ChatScope != "" {
			// On Home, list general / user-installed skills ahead of video-transcript skills.
			xt := agent.SkillRequiresTranscript(x.Name)
			yt := agent.SkillRequiresTranscript(y.Name)
			if xt != yt {
				if !xt {
					return -1
				}
				return 1
			}
		}
		return cmp.Or(cmp.Compare(order(x.Name), order(y.Name)), cmp.Compare(x.Name, y.Name))
	})

	for _, sk := range sks {
		if pref, ok := byName[sk.Name]; sk.Error != "" || ok && !pref.Enabled {
			continue
		}
		out = append(out, composerMentionOption{
			Kind:        "skill",
			ID:          sk.Name,
			Label:       skillDisplayLabel(sk.Name),
			Description: sk.Description,
			InsertToken: "$" + sk.Name,
			Icon:        "sparkles",
		})
	}
	return out
}

func isImageFileExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".heif", ".avif", ".bmp", ".tif", ".tiff":
		return true
	default:
		return false
	}
}

// populatePlusMenuPopover renders the Liquid Glass "+" action menu above the
// composer: Skills (opens inline skill submenu), Images, and Files.
func (a *Workspace) populatePlusMenuPopover(
	panel ui.Element,
	capsMemo ui.Reader[harness.ModelCapabilities],
	panelWidth ui.Reader[float32],
	menuView *ui.Signal[string],
	onPickSkill func(composerMentionOption),
	onPickImages func(),
	onPickFiles func(),
) {
	a.menuPanel(panel, ui.SideTop).Label("Agent Composer Plus Menu").
		Style(s.Origin(0, 1), s.Width(func() float32 {
			w := float32(204)
			if menuView.Get() == "skills" {
				w = 248
			}
			if panelWidth != nil {
				if pw := panelWidth.Get(); pw > 0 {
					w = min(w, max(float32(168), pw-24))
				}
			}
			return w
		}))
	a.composerMenu(panel, a.plusMenuOpen, menuView, func(page string) {
		if page == "skills" {
			a.renderPlusSkillsSubmenu(menuView, onPickSkill)
			return
		}
		a.renderPlusRootMenu(capsMemo, menuView, onPickImages, onPickFiles)
	})
}

func (a *Workspace) plusMenuRowStyle(tk chrome.Palette) s.Attr {
	hoverBg := s.RGBA(255, 255, 255, 0.12)
	pressBg := s.RGBA(255, 255, 255, 0.18)
	if !tk.Dark {
		hoverBg = s.RGBA(0, 0, 0, 0.06)
		pressBg = s.RGBA(0, 0, 0, 0.10)
	}
	return s.Of(
		s.Width(s.Fill),
		s.Height(36),
		s.Padding(0, 11),
		s.Radius(11),
		s.Gap(10),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Background(s.Transparent),
		s.TextColor(tk.TextPrimary),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Background(pressBg), s.Scale(0.98)),
		s.Disabled(s.Opacity(0.42)),
	)
}

func (a *Workspace) renderPlusRootMenu(
	capsMemo ui.Reader[harness.ModelCapabilities],
	menuView *ui.Signal[string],
	onPickImages func(),
	onPickFiles func(),
) {
	tk := a.palette()
	rowStyle := a.plusMenuRowStyle(tk)

	ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
		// 1. Skills (opens inline submenu)
		skillsLabel := i18n.T("sidebar.agent.plusMenu.skills")
		ui.ButtonBase().
			Label(skillsLabel).
			Style(rowStyle).
			OnClick(func() {
				menuView.Set("skills")
			}).
			Children(func() {
				ui.Icon(chrome.Icon("sparkles")).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextPrimary.Alpha(0.86)), s.NoShrink(true))
				ui.Text(skillsLabel).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.TextColor(tk.TextPrimary),
				)
				ui.Icon(chrome.Icon("chevron-right")).Style(s.Width(14), s.Height(14), s.TextColor(tk.TextSecondary), s.NoShrink(true))
			})

		// 2. Images
		imagesLabel := i18n.T("sidebar.agent.plusMenu.images")
		ui.ButtonBase().
			Label(imagesLabel).
			Tooltip(func() string {
				if !capsMemo.Get().Vision {
					return i18n.T("sidebar.agent.visionUnsupported")
				}
				return i18n.T("sidebar.agent.attachImages")
			}).
			Disabled(func() bool {
				return !capsMemo.Get().Vision || len(a.attachments.Get()) >= composerMaxImages
			}).
			Style(rowStyle).
			OnClick(func() {
				a.plusMenuOpen.Set(false)
				onPickImages()
			}).
			Children(func() {
				ui.Icon(chrome.Icon("image")).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextPrimary.Alpha(0.86)), s.NoShrink(true))
				ui.Text(imagesLabel).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.TextColor(tk.TextPrimary),
				)
			})

		// 3. Files
		filesLabel := i18n.T("sidebar.agent.plusMenu.files")
		ui.ButtonBase().
			Label(filesLabel).
			Tooltip(i18n.T("sidebar.agent.attachFiles")).
			Disabled(func() bool {
				return len(a.attachedFiles.Get()) >= composerMaxFiles
			}).
			Style(rowStyle).
			OnClick(func() {
				a.plusMenuOpen.Set(false)
				onPickFiles()
			}).
			Children(func() {
				ui.Icon(chrome.Icon("file")).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextPrimary.Alpha(0.86)), s.NoShrink(true))
				ui.Text(filesLabel).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.TextColor(tk.TextPrimary),
				)
			})
	})
}

func (a *Workspace) renderPlusSkillsSubmenu(
	menuView *ui.Signal[string],
	onPickSkill func(composerMentionOption),
) {
	tk := a.palette()
	rowStyle := a.plusMenuRowStyle(tk)
	divider := s.RGBA(255, 255, 255, 0.12)
	backHover := s.RGBA(255, 255, 255, 0.12)
	if !tk.Dark {
		divider = s.RGBA(0, 0, 0, 0.08)
		backHover = s.RGBA(0, 0, 0, 0.06)
	}

	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		// Header row: Back chevron + "Skills"
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(38),
				s.Padding(0, 10),
				s.Gap(6),
				s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(divider),
			).
			Children(func() {
				ui.ButtonBase().
					Label("Back").
					Style(
						s.Width(26),
						s.Height(26),
						s.Radius(8),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.Transparent),
						s.TextColor(tk.TextPrimary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(backHover)),
					).
					OnClick(func() {
						menuView.Set("root")
					}).
					Children(func() {
						ui.Icon(chrome.Icon("chevron-left")).Style(s.Width(14), s.Height(14))
					})
				ui.Text(i18n.T("sidebar.agent.plusMenu.skills")).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Semibold),
					s.TextColor(tk.TextPrimary),
				)
			})

		// Scrollable skills list
		ui.ScrollView().
			Style(s.Width(s.Fill), s.MaxHeight(240)).
			Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
					skills := a.availableSkillOptions()
					if len(skills) == 0 {
						ui.Text(i18n.T("sidebar.agent.plusMenu.noSkills")).Style(
							s.Padding(12, 10),
							s.FontSize(13),
							s.TextColor(tk.TextSecondary),
						)
						return
					}
					for _, sk := range skills {
						item := sk
						ui.ButtonBase().
							Label("Skill " + item.Label).
							Tooltip(item.Description).
							Style(rowStyle).
							OnClick(func() {
								a.plusMenuOpen.Set(false)
								menuView.Set("root")
								onPickSkill(item)
							}).
							Children(func() {
								ui.Icon(chrome.Icon("puzzle")).Style(s.Width(15), s.Height(15), s.TextColor(tk.TextSecondary), s.NoShrink(true))
								ui.Text(item.Label).Style(
									s.Grow(1),
									s.MinWidth(0),
									s.FontSize(13.5),
									s.FontWeight(s.Medium),
									s.TextAlign(s.Start),
									s.TextColor(tk.TextPrimary),
									s.SingleLine(true),
									s.MaxLines(1),
									s.Ellipsis("…"),
								)
							})
					}
				})
			})
	})
}
