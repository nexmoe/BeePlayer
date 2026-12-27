package welcome

import (
	"context"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type studioModeState struct {
	mu        sync.RWMutex
	cullHost  uireview.CullHost
	mode      *ui.Signal[review.WorkspaceMode]
	cullState *uireview.CullWorkspaceState
	rev       *ui.Signal[uint64]
}

func (w *WelcomeWindow) initStudioMode() {
	w.studio.mode = ui.NewSignal(review.ModeCinema)
	w.studio.cullState = uireview.NewCullWorkspaceState()
	w.studio.rev = ui.NewSignal[uint64](0)
}

func (w *WelcomeWindow) currentReviewCullHost() uireview.CullHost {
	w.studio.mu.RLock()
	defer w.studio.mu.RUnlock()
	return w.studio.cullHost
}

func (w *WelcomeWindow) isStudioModeTracked() bool {
	if w.studio.mode == nil {
		return false
	}
	return w.studio.mode.Get() == review.ModeStudio
}

func (w *WelcomeWindow) isStudioModePeek() bool {
	if w.studio.mode == nil {
		return false
	}
	return w.studio.mode.Peek() == review.ModeStudio
}

// SetReviewCullHost attaches the Studio Culling Workbench data/export host
// (Local / SD Card / SMB / R2 / S3 sources, review store, LUT library, NLE export).
func (w *WelcomeWindow) SetReviewCullHost(host uireview.CullHost) {
	w.studio.mu.Lock()
	if w.studio.cullState == nil {
		w.studio.cullState = uireview.NewCullWorkspaceState()
	}
	w.studio.cullHost = host
	w.studio.mu.Unlock()

	if host != nil {
		w.refreshCullWorkspace(host, true)
	}
	if w.studio.rev != nil {
		w.poster.post(func() {
			w.studio.rev.Set(w.studio.rev.Peek() + 1)
		})
	}
}

// SetWorkspaceMode switches WelcomeWindow between Cinema Library (ModeCinema)
// and the full-bleed Studio Culling Workbench (ModeStudio).
func (w *WelcomeWindow) SetWorkspaceMode(mode review.WorkspaceMode) {
	if mode != review.ModeStudio {
		mode = review.ModeCinema
	}
	if w.studio.mode == nil {
		w.initStudioMode()
	}
	w.studio.mode.Set(mode)
	if mode == review.ModeStudio {
		if host := w.currentReviewCullHost(); host != nil {
			w.refreshCullWorkspace(host, len(w.studio.cullState.Sources.Peek()) == 0)
		}
	}
}

// WorkspaceMode returns the active WelcomeWindow workspace mode (ModeCinema or ModeStudio).
func (w *WelcomeWindow) WorkspaceMode() review.WorkspaceMode {
	if w.studio.mode == nil {
		return review.ModeCinema
	}
	return w.studio.mode.Peek()
}

func (w *WelcomeWindow) refreshCullWorkspace(host uireview.CullHost, loadInitialDir bool) {
	if host == nil || w.studio.cullState == nil {
		return
	}
	ctx := context.Background()
	sources, err := host.ListSources(ctx)
	if err != nil {
		return
	}
	st := w.studio.cullState
	st.Sources.Set(sources)
	if len(sources) == 0 {
		return
	}
	activeID := st.ActiveSourceID.Peek()
	var activeSrc *uireview.CullSourceItem
	for i := range sources {
		if sources[i].ID == activeID {
			activeSrc = &sources[i]
			break
		}
	}
	if activeSrc == nil {
		activeSrc = &sources[0]
		st.ActiveSourceID.Set(activeSrc.ID)
		dir := activeSrc.RootPath
		if dir == "" {
			dir = "/"
		}
		st.CurrentDir.Set(dir)
		loadInitialDir = true
	}
	if loadInitialDir {
		dir := st.CurrentDir.Peek()
		if dir == "" {
			dir = activeSrc.RootPath
			if dir == "" {
				dir = "/"
			}
			st.CurrentDir.Set(dir)
		}
		if entries, err := host.ListDirectory(ctx, activeSrc.ID, dir); err == nil {
			st.Entries.Set(entries)
		}
	}
}

func studioWorkbenchTitle() string {
	lbl := i18n.T("review.cull.title")
	if lbl == "" || lbl == "review.cull.title" {
		return "Studio Workbench"
	}
	return lbl
}

func studioEntryLabel() string {
	if lbl := i18n.T("review.cull.title"); lbl != "" && lbl != "review.cull.title" {
		return lbl
	}
	return welcomeText("Studio Workbench", "Studio 审片工作台")
}

func studioEntryTooltip() string {
	return welcomeText(
		"Open Studio Culling & Review Workbench (ProRes / Log / LUT / NLE Export)",
		"进入 Studio 审片挑片工作台（ProRes / Log / LUT / NLE 导出）",
	)
}

func backToLibraryLabel() string {
	return welcomeText("Back to Library", "返回观影库")
}

// renderWorkspaceModeSwitcher is intentionally a no-op so WelcomeWindow's Cinema
// header and detail views stay free of dual-mode pill clutter while keeping the
// call site in window.go source-compatible.
func (w *WelcomeWindow) renderWorkspaceModeSwitcher(func() studio.Colors) {}

// renderSidebarStudioFooterEntry renders the understated Studio Workbench footer
// button styled identically to welcome.footer.* for placement at the very bottom
// of WelcomeWindow's left sidebar rail.
func (w *WelcomeWindow) renderSidebarStudioFooterEntry(colors func() studio.Colors) {
	title := studioEntryLabel()
	ui.ButtonBase().
		Label("Switch to Studio Mode").
		Tooltip(studioEntryTooltip()).
		OnClick(func() {
			w.SetWorkspaceMode(review.ModeStudio)
		}).
		Style(
			s.Width(s.Fill),
			s.Height(31),
			s.Padding(0, studio.SidebarInnerPadX),
			s.Radius(10),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(studio.SidebarIconGap),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.NavTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.TextSecondary),
					s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
					s.Pressed(s.Background(sc.PressedBg)),
				)
			}),
		).Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("Footer Icon studio-workbench").
			Style(
				s.Width(studio.SidebarIconBoxSize),
				s.Height(studio.SidebarIconBoxSize),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).Children(func() {
			welcomeLineIcon("sliders", 15, 1.65, studio.MutedIconColor)
		})
		ui.Text(title).
			Role(ui.RoleNone).
			Label("Footer Label studio-workbench").
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
			)
		ui.Text("⇧⌘P").Style(
			s.FontSize(11),
			s.FontWeight(s.Regular),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.TextColor(colors().TextMuted)
			}),
		)
	})
}

func (w *WelcomeWindow) renderStudioBackToLibraryButton(colors func() studio.Colors) {
	lbl := backToLibraryLabel()
	ui.ButtonBase().
		Label("Switch to Cinema Mode").
		Tooltip(lbl).
		OnClick(func() {
			w.SetWorkspaceMode(review.ModeCinema)
		}).
		Style(
			s.Height(28),
			s.Padding(0, 10),
			s.Radius(8),
			s.BorderWidth(1),
			s.Gap(6),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.RaisedBg),
					s.BorderColor(sc.RaisedBorder),
					s.TextColor(sc.TextSecondary),
					s.Hover(s.Background(sc.RaisedHover), s.TextColor(sc.TextPrimary)),
					s.Pressed(s.Background(sc.PressedBg)),
				)
			}),
		).Children(func() {
		welcomeLineIcon("chevron-left", 13, 1.8, studio.MutedIconColor)
		ui.Text(lbl).Role(ui.RoleNone).Style(
			s.FontSize(12),
			s.FontWeight(s.Medium),
			s.SingleLine(true),
		)
	})
}

// renderStudioWorkbenchView renders the full-bleed Studio Culling Workbench inside
// WelcomeWindow when WorkspaceMode == review.ModeStudio, completely hiding all
// Cinema/TMDB/Movies/Series/Bangumi poster-wall sections and navigation.
func (w *WelcomeWindow) renderStudioWorkbenchView(titleBar ui.Reader[ui.TitleBar], colors func() studio.Colors) {
	ui.Column().
		Label("Welcome Studio Mode Container").
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(s.Background(sc.Canvas), s.TextColor(sc.TextPrimary))
			}),
		).Children(func() {
		// Top bar with macOS traffic-light safe-area inset on left, Studio badge + title,
		// and a single crisp "← Back to Library" exit button on the right.
		ui.Row().
			Label("Studio Workbench Header").
			DragWindow().
			Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(12),
				s.NoShrink(true),
				s.BorderWidth(0, 0, 1, 0),
				s.Dynamic(func() s.Attr {
					sc := colors()
					padL := studio.ContentPadX
					padR := studio.ContentPadX
					h := float32(52)
					if titleBar != nil {
						tb := titleBar.Get()
						if tb.Height > h {
							h = tb.Height
						}
						if tb.Left > 0 {
							padL = tb.Left + 14
						}
						if tb.Right > 0 {
							padR = tb.Right + 14
						}
					}
					return s.Of(
						s.Height(h),
						s.Padding(0, padR, 0, padL),
						s.Background(sc.SidebarBg),
						s.BorderColor(sc.Hairline),
					)
				}),
			).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0)).Children(func() {
				studio.BrandWordmark(colors, 22)
				ui.Box().Style(
					s.Width(1),
					s.Height(14),
					s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
				)
				ui.Text(studioWorkbenchTitle()).
					Label("Studio Workbench Title").
					Style(
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
			})

			w.renderStudioBackToLibraryButton(colors)
		})

		// Full-bleed Studio Culling Workbench body
		ui.Box().
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
			Children(func() {
				ui.Dynamic(func() {
					if w.studio.rev != nil {
						_ = w.studio.rev.Get()
					}
					uireview.RenderCullWorkspace(w.studio.cullState, w.currentReviewCullHost(), colors)
				})
			})
	})
}
