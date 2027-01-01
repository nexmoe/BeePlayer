package welcome

import (
	"context"
	"slices"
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
	available *ui.Signal[bool]
	mode      *ui.Signal[review.WorkspaceMode]
	cullState *uireview.CullWorkspaceState
	rev       *ui.Signal[uint64]
}

func (w *WelcomeWindow) initStudioMode() {
	w.studio.mode = ui.NewSignal(review.ModeCinema)
	w.studio.available = ui.NewSignal(false)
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
	} else {
		w.SetWorkspaceMode(review.ModeCinema)
	}
	if w.studio.rev != nil {
		w.poster.post(func() {
			w.studio.available.Set(host != nil)
			w.studio.rev.Set(w.studio.rev.Peek() + 1)
		})
	}
}

// SetWorkspaceMode switches WelcomeWindow between Cinema Library (ModeCinema)
// and the full-bleed Studio Culling Workbench (ModeStudio).
func (w *WelcomeWindow) SetWorkspaceMode(mode review.WorkspaceMode) {
	host := w.currentReviewCullHost()
	if mode != review.ModeStudio || host == nil {
		mode = review.ModeCinema
	}
	if w.studio.mode == nil {
		w.initStudioMode()
	}
	w.studio.mode.Set(mode)
	if mode == review.ModeStudio {
		w.refreshCullWorkspace(host, len(w.studio.cullState.Sources.Peek()) == 0)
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
	// The host also lists system shortcuts and removable volumes. Only
	// configured folders and plugin sources have plugin artwork.
	if w.deps.SourcePluginIcon != nil {
		sources = slices.Clone(sources)
		for i, src := range sources {
			saved, ok := w.findSource(src.ID)
			if !ok && src.Kind == SourceLocal {
				continue
			}
			sources[i].Icon = w.sourcePluginIcon(src.Kind, saved.Config.PluginID)
		}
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

func studioEntryLabel() string {
	return i18n.T("review.cull.title")
}

func studioEntryTooltip() string {
	return i18n.T("welcome.studio.tooltip")
}

func backToLibraryLabel() string {
	return i18n.T("common.back")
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
		ui.Text(studio.FormatShortcut(true, true, "P")).Style(
			s.FontSize(11),
			s.FontWeight(s.Regular),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.TextColor(colors().TextMuted)
			}),
		)
	})
}

// renderStudioWorkbenchView renders the full-bleed calibrated Dark-Room Studio Culling
// Workbench inside WelcomeWindow when WorkspaceMode == review.ModeStudio, merging the
// window chrome into ONE unified 46px Top Command Bar with macOS traffic-light safe inset
// and completely hiding all Cinema/TMDB/Movies/Series/Bangumi poster-wall views.
func (w *WelcomeWindow) renderStudioWorkbenchView(titleBar ui.Reader[ui.TitleBar], _ func() studio.Colors) {
	ui.Box().
		Label("Welcome Studio Mode Container").
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Background(uireview.DarkHUD.CanvasBase),
			s.TextColor(uireview.DarkHUD.TextPrimary),
		).Children(func() {
		ui.Dynamic(func() {
			if w.studio.rev != nil {
				_ = w.studio.rev.Get()
			}
			uireview.RenderCullWorkspaceWithChrome(w.studio.cullState, w.currentReviewCullHost(), uireview.CullWorkspaceChrome{
				TitleBar:             titleBar,
				OnBackToCinema:       func() { w.SetWorkspaceMode(review.ModeCinema) },
				BackLabel:            backToLibraryLabel(),
				DragWindow:           true,
				PostUI:               w.poster.post,
				ShowWindowControls:   w.useCustomWindowControls(),
				WindowControlActions: studio.WindowControlActionsFromWindow(w.Window),
			})
		})
	})
}
