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

func cinemaWorkspaceLabel() string {
	lbl := i18n.T("review.mode.cinema")
	switch lbl {
	case "", "review.mode.cinema", "Cinema":
		return "Cinema Library"
	default:
		return lbl
	}
}

func studioWorkspaceLabel() string {
	lbl := i18n.T("review.mode.studio")
	if lbl == "" || lbl == "review.mode.studio" {
		return "Studio Review"
	}
	return lbl
}

func studioWorkbenchTitle() string {
	lbl := i18n.T("review.cull.title")
	if lbl == "" || lbl == "review.cull.title" {
		return "Studio Workbench"
	}
	return lbl
}

// renderWorkspaceModeSwitcher renders the Kubai Studio segmented pill switcher
// ("Cinema" | "Studio") placed in WelcomeWindow's top header bar.
func (w *WelcomeWindow) renderWorkspaceModeSwitcher(colors func() studio.Colors) {
	ui.Row().
		Label("Workspace Mode Switcher").
		Style(
			s.Height(28),
			s.Padding(2),
			s.Radius(8),
			s.BorderWidth(1),
			s.Gap(2),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.RaisedBg),
					s.BorderColor(sc.RaisedBorder),
				)
			}),
		).Children(func() {
		segBtn := func(ariaLabel, text string, target review.WorkspaceMode) {
			ui.ButtonBase().
				Label(ariaLabel).
				Tooltip(text).
				OnClick(func() {
					w.SetWorkspaceMode(target)
				}).
				Style(
					s.Height(22),
					s.Padding(0, 10),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						active := w.studio.mode != nil && w.studio.mode.Get() == target
						if active {
							if target == review.ModeStudio {
								return s.Of(
									s.Background(sc.Brand.Alpha(0.18)),
									s.TextColor(sc.Brand),
								)
							}
							return s.Of(
								s.Background(sc.MutedBg),
								s.TextColor(sc.TextPrimary),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
						)
					}),
				).Children(func() {
				ui.Text(text).Role(ui.RoleNone).Style(
					s.FontSize(11.5),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
				)
			})
		}

		segBtn("Switch to Cinema Mode", cinemaWorkspaceLabel(), review.ModeCinema)
		segBtn("Switch to Studio Mode", studioWorkspaceLabel(), review.ModeStudio)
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
		// and the Cinema | Studio segmented pill switcher on the right.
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

			w.renderWorkspaceModeSwitcher(colors)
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
