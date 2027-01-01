package welcome

import (
	"context"
	"image"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// A handoff belongs to the current screen, independently of the player and its
// transition, progress, queue and controls. All state changes run on the UI thread.
type externalLaunch struct {
	owner  *ui.Context
	target ExternalCatalogRef
	cancel context.CancelFunc
}

type externalOpenState struct {
	pending   *ui.Signal[*externalLaunch]
	last      ExternalCatalogRef
	completed time.Time
}

func (w *WelcomeWindow) bindExternalOpen() {
	state := &w.externalOpen
	if state.pending == nil {
		state.pending = ui.NewSignal[*externalLaunch](nil)
	}
	owner := ui.Current()
	stop := func() {
		if req := state.pending.Peek(); req != nil && (req.owner == owner || req.owner == nil) {
			req.cancel()
			state.pending.Set(nil)
		}
	}
	ui.Watch(w.detailID.Get, func(_, _ string) { stop() })
	ui.Watch(w.selectedNav.Get, func(_, _ string) { stop() })
	ui.OnCleanup(stop)
}

func externalLabel(ref ExternalCatalogRef) string {
	return i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": ref.Name})
}

func playableVersion(v MediaVersion) bool { return v.PlayURL != "" }

func (d *MediaCard) platformSource(id string) bool {
	return slices.ContainsFunc(d.ExternalTargets, func(r ExternalCatalogRef) bool { return r.SourceID == id })
}

// A merged wall card may know another platform before loading any detail.
// Retain those targets along with later discoveries from the host.
type posterActions struct {
	targets  []ExternalCatalogRef
	internal string
}

func (a *posterActions) includeDetail(det *MediaDetail) {
	if len(det.ExternalTargets) > 0 {
		a.targets = slices.Clone(a.targets)
		for _, ref := range det.ExternalTargets {
			match := slices.IndexFunc(a.targets, func(item ExternalCatalogRef) bool { return item.SourceID == ref.SourceID })
			if match < 0 {
				a.targets = append(a.targets, ref)
			} else {
				a.targets[match] = ref
			}
		}
	}
	a.internal = strings.TrimSpace(det.PlayURL)
	for _, v := range det.Versions {
		if a.internal != "" {
			break
		}
		a.internal = strings.TrimSpace(v.PlayURL)
	}
}

// Only explicit button/menu activation comes here. The host checks the source
// binding and resolves a fresh, allowlisted provider URL before the OS handoff.
func (w *WelcomeWindow) openExternalCatalog(ref ExternalCatalogRef) {
	state := &w.externalOpen
	if state.pending == nil || state.pending.Peek() != nil || state.last == ref && time.Since(state.completed) < 500*time.Millisecond {
		return
	}
	owner := currentUIContextSafe()
	failed := func() {
		studio.ShowErrorToast(owner, i18n.Tf("welcome.detail.openExternalFailed", map[string]any{"platform": ref.Name}))
	}
	open := w.deps.Actions.OpenCatalogExternal
	if open == nil || ref.SourceID == "" || ref.ItemID == "" {
		failed()
		return
	}
	ctx, cancel := w.catalogQueryContext()
	req := &externalLaunch{owner: owner, target: ref, cancel: cancel}
	state.pending.Set(req)
	go func() {
		defer cancel()
		err := open(ctx, ref)
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if state.pending.Peek() != req {
				return
			}
			state.pending.Set(nil)
			if err != nil {
				failed()
				return
			}
			state.last, state.completed = ref, time.Now()
		})
	}()
}

// Keep the display name of the actual internal source when a different service
// owns the detail header, and when a user selects a different site or edition.
func (w *WelcomeWindow) internalPlayLabel(det *MediaDetail, ep *Episode) string {
	label := detailPlayCTALabelForEpisode(det, ep)
	if len(det.ExternalTargets) == 0 {
		return label
	}
	var source string
	if ep != nil {
		source = ep.SourceName
		if route := w.episodeRoute.Get(); route != "" {
			if v, ok := episodeRouteVersion(ep, route); ok && v.SourceName != "" {
				source = v.SourceName
			}
		}
	} else if selected := w.detailVersion.Get(); selected != "" {
		for _, v := range det.Versions {
			if selected == v.ID {
				source = v.SourceName
				break
			}
		}
	} else if v := automaticMovieVersion(det); !det.platformSource(v.SourceID) {
		source = v.SourceName
	}
	return i18n.Tf("welcome.detail.playInternal", map[string]any{"source": firstNonEmptyStr(source, "BeePlayer"), "action": label})
}

func orderedExternalTargets(targets []ExternalCatalogRef, entrySourceID string) []ExternalCatalogRef {
	if len(targets) <= 1 || entrySourceID == "" {
		return targets
	}
	idx := slices.IndexFunc(targets, func(ref ExternalCatalogRef) bool { return ref.SourceID == entrySourceID })
	if idx <= 0 {
		return targets
	}
	out := make([]ExternalCatalogRef, 0, len(targets))
	out = append(out, targets[idx])
	out = append(out, targets[:idx]...)
	out = append(out, targets[idx+1:]...)
	return out
}

func externalSecondaryRowHeight() float32 {
	if isBigScreenActive() {
		return 46
	}
	if isCompactLayout() {
		return 32
	}
	return 34
}

func externalChipPillStyle(heroMode bool, colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.MaxWidth(s.Fill),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(detailCardTransition),
		s.Dynamic(func() s.Attr {
			sc := studio.DarkColors
			if colors != nil {
				sc = colors()
			}
			tk := currentLayoutTokens()
			height := externalSecondaryRowHeight()
			pad := s.Padding(0, 12, 0, 8)
			if isCompactLayout() {
				pad = s.Padding(0, 10, 0, 7)
			} else if tk.BigScreen {
				pad = s.Padding(0, 20, 0, 14)
			}
			sizeAttr := s.Of(s.Height(height), s.MinHeight(height), pad)
			focusAttr := bigScreenFocusPillAttr(sc, tk)
			if heroMode {
				if sc.Dark {
					return s.Of(
						sizeAttr,
						s.BorderWidth(1),
						s.Background(s.RGBA(255, 255, 255, 0.10)),
						s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						s.TextColor(s.RGBA(255, 255, 255, 0.90)),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.20)), s.BorderColor(s.RGBA(255, 255, 255, 0.30)), s.TextColor(s.Hex("#FFFFFF"))),
						s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.24)), s.Scale(0.98)),
						s.Disabled(s.Opacity(0.42)),
						focusAttr,
					)
				}
				return s.Of(
					sizeAttr,
					s.BorderWidth(1),
					s.Background(s.RGBA(255, 255, 255, 0.72)),
					s.BorderColor(s.RGBA(15, 23, 42, 0.12)),
					s.TextColor(s.Hex("#1F2937")),
					s.Hover(s.Background(s.Hex("#FFFFFF")), s.BorderColor(s.RGBA(15, 23, 42, 0.24)), s.TextColor(s.Hex("#0B0D12"))),
					s.Pressed(s.Scale(0.98)),
					s.Disabled(s.Opacity(0.42)),
					focusAttr,
				)
			}
			bg, hover, active := studio.PillSurfaceColors(sc)
			return s.Of(
				sizeAttr,
				s.BorderWidth(0),
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Pressed(s.Background(active), s.Scale(0.98)),
				s.Disabled(s.Opacity(0.42)),
				focusAttr,
			)
		}),
	)
}

func renderExternalPlatformTile(art image.Image, label string, size float32, primary bool, colors func() studio.Colors) {
	if art == nil {
		return
	}
	radius := size / 4
	switch size {
	case 18:
		radius = 5
	case 22:
		radius = 6
	case 24, 26, 28:
		radius = 7
	}
	ui.Box().Role(ui.RoleNone).Style(
		s.Position(s.Relative), s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			dark := colors().Dark
			onLightSurface := (primary && dark) || (!primary && !dark)
			return s.Background(studio.PluginIconWellBg(!onLightSurface))
		}),
	).Children(func() {
		studio.RenderPluginIcon(art, label, size, radius)
		ui.Box().Role(ui.RoleNone).PassThrough(true).Style(
			s.Position(s.Absolute), s.Insets(0), s.Radius(radius), s.BorderWidth(1),
			s.Dynamic(func() s.Attr {
				dark := colors().Dark
				// Primary hero CTA inverts surface polarity relative to the page theme.
				onLightSurface := (primary && dark) || (!primary && !dark)
				if onLightSurface {
					return s.BorderColor(s.RGBA(0, 0, 0, 0.10))
				}
				return s.BorderColor(s.RGBA(255, 255, 255, 0.16))
			}),
		)
	})
}

func (w *WelcomeWindow) renderExternalPlayButton(mediaID string, ref ExternalCatalogRef, primary, heroMode, compactRow bool, colors func() studio.Colors) {
	scope, key := "detail:"+mediaID, "platform:"+ref.SourceID
	activate := func() { w.openExternalCatalog(ref) }
	fullLabel := externalLabel(ref)
	displayText := fullLabel
	showTrailingArrow := false
	if !primary {
		displayText = ref.Name
		showTrailingArrow = true
	}
	var btnStyle s.Attr
	tone := heroActionSecondary
	gap := float32(8)
	if primary {
		tone = heroActionPrimary
		btnStyle = detailHeroPrimaryBtnStyle(colors, 176, 140, 240,
			s.Padding(0, 24, 0, 18), s.Padding(0, 18, 0, 14), s.Padding(0, 32, 0, 24))
	} else if compactRow {
		gap = 7
		btnStyle = externalChipPillStyle(heroMode, colors)
	} else {
		btnStyle = detailHeroSecondaryPillStyle(heroMode, colors, nil,
			s.Padding(0, 16, 0, 13), s.Padding(0, 14, 0, 11), s.Padding(0, 26, 0, 20))
	}
	btn := ui.ButtonBase().Label(fullLabel).Tooltip(fullLabel).FocusRing(false).
		OnFocus(func(in bool) {
			if in {
				w.rememberFocus(scope, key)
			}
		}).
		// Disabling the focused action would move the remote to a different
		// button on key repeat. The pending request already guards re-entry.
		Disabled(func() bool {
			p := w.externalOpen.pending.Get()
			return p != nil && p.target != ref
		}).
		OnClick(activate).Style(s.Gap(gap), btnStyle).Children(func() {
		size := float32(22)
		if compactRow {
			size = 18
		}
		if w.isBigScreen() {
			size = 28
			if compactRow {
				size = 24
			}
		}
		ui.Show(func() bool {
			p := w.externalOpen.pending.Get()
			return p != nil && p.target == ref
		}, func() {
			ui.Spinner().Label(i18n.T("player.loading")).Style(s.Width(size), s.Height(size), s.NoShrink(true))
		}, func() {
			if src, ok := w.findSource(ref.SourceID); ok && src.Kind.IsStreaming() {
				renderExternalPlatformTile(w.sourcePluginIcon(src.Kind, src.Config.PluginID), "Platform "+src.ID, size, primary, colors)
			}
		})
		weight := s.Semibold
		if compactRow {
			weight = s.Medium
		}
		ui.Text(displayText).Role(ui.RoleNone).Style(s.MinWidth(0), s.FontWeight(weight), s.SingleLine(true), s.Ellipsis("…"),
			s.Dynamic(func() s.Attr {
				if tk := w.layoutTokens(); tk.BigScreen {
					if compactRow {
						return s.FontSize(tk.Type.Body)
					}
					return s.FontSize(tk.Type.Control)
				}
				if compactRow {
					return s.FontSize(13)
				}
				return s.FontSize(15)
			}))
		if showTrailingArrow {
			arrowSize := float32(12)
			if !compactRow {
				arrowSize = 13.5
			}
			if w.isBigScreen() {
				arrowSize = 16
			}
			welcomeLineIcon("external", arrowSize, 1.8, func(dark bool) s.Color {
				if heroMode {
					if dark {
						return s.RGBA(255, 255, 255, 0.56)
					}
					return s.RGBA(15, 23, 42, 0.48)
				}
				return studio.MutedIconColor(dark)
			})
		}
	})
	w.applyHeroActionGlass(btn, colors, tone)
	w.registerFocusElement(scope, key, btn, primary, activate)
}
