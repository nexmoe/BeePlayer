package review

import (
	"fmt"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

var (
	reviewMarkersSVGOnce    sync.Once
	reviewMarkersSVG        *ui.SVG
	reviewMarkersFilterOnce sync.Once
	reviewMarkersFilterSVG  *ui.SVG
	reviewSubclipsSVGOnce   sync.Once
	reviewSubclipsSVG       *ui.SVG
)

func reviewMarkersEmptyIllustration() *ui.SVG {
	reviewMarkersSVGOnce.Do(func() {
		const raw = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-23" y1="12" x2="23" y2="12" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.5" stroke-linecap="round"/>
    <line x1="-19" y1="9.5" x2="-19" y2="14.5" stroke="#888E96" stroke-opacity="0.50" stroke-width="1.3" stroke-linecap="round"/>
    <line x1="-9.5" y1="10.5" x2="-9.5" y2="13.5" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.3" stroke-linecap="round"/>
    <line x1="0" y1="8.5" x2="0" y2="15.5" stroke="#5393FF" stroke-opacity="0.75" stroke-width="1.6" stroke-linecap="round"/>
    <line x1="9.5" y1="10.5" x2="9.5" y2="13.5" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.3" stroke-linecap="round"/>
    <line x1="19" y1="9.5" x2="19" y2="14.5" stroke="#888E96" stroke-opacity="0.50" stroke-width="1.3" stroke-linecap="round"/>
    <rect x="-21" y="-15" width="42" height="18" rx="5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="63.1" y1="37.8" x2="63.1" y2="53.3" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="97.1" y1="57.4" x2="97.1" y2="72.9" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-21" y="-15" width="42" height="18" rx="5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-21" y="-15" width="42" height="18" rx="5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="-11.5" cy="-6" r="3" fill="#5393FF"/>
    <line x1="-3.5" y1="-8.4" x2="14" y2="-8.4" stroke="#5393FF" stroke-width="2.1" stroke-linecap="round"/>
    <line x1="-3.5" y1="-3.6" x2="8" y2="-3.6" stroke="#5393FF" stroke-opacity="0.65" stroke-width="1.7" stroke-linecap="round"/>
  </g>
</svg>`
		reviewMarkersSVG = ui.MustParseSVG([]byte(raw))
	})
	return reviewMarkersSVG
}

func reviewMarkersFilterEmptyIllustration() *ui.SVG {
	reviewMarkersFilterOnce.Do(func() {
		const raw = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-21" y1="-14.5" x2="17" y2="-14.5" stroke="#888E96" stroke-opacity="0.42" stroke-width="1.7" stroke-linecap="round"/>
    <line x1="-21" y1="-5" x2="10" y2="-5" stroke="#888E96" stroke-opacity="0.36" stroke-width="1.7" stroke-linecap="round"/>
    <line x1="-21" y1="4.5" x2="19" y2="4.5" stroke="#888E96" stroke-opacity="0.36" stroke-width="1.7" stroke-linecap="round"/>
    <circle cx="-4" cy="-3" r="13.5" fill="#5393FF" fill-opacity="0.16"/>
    <line x1="9.5" y1="-3" x2="22" y2="-3" stroke="#5393FF" stroke-opacity="0.18" stroke-width="4.6" stroke-linecap="round"/>
  </g>
  <line x1="64.6" y1="43" x2="64.6" y2="58.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="81.1" y1="52.5" x2="81.1" y2="68" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="103.7" y1="56" x2="103.7" y2="71.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <line x1="9.5" y1="-3" x2="22" y2="-3" stroke="#5393FF" stroke-opacity="0.65" stroke-width="4.3" stroke-linecap="round"/>
    <circle cx="-4" cy="-3" r="13.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <line x1="9.5" y1="-3" x2="22" y2="-3" stroke="#5393FF" stroke-width="3.7" stroke-linecap="round"/>
    <circle cx="-4" cy="-3" r="13.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.75"/>
    <line x1="-8.8" y1="-3" x2="0.8" y2="-3" stroke="#5393FF" stroke-width="2.1" stroke-linecap="round"/>
  </g>
</svg>`
		reviewMarkersFilterSVG = ui.MustParseSVG([]byte(raw))
	})
	return reviewMarkersFilterSVG
}

func reviewSubclipsEmptyIllustration() *ui.SVG {
	reviewSubclipsSVGOnce.Do(func() {
		const raw = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-24" y="-6.5" width="48" height="13" rx="3.5" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.2"/>
    <line x1="-19" y1="-3" x2="-19" y2="3" stroke="#888E96" stroke-opacity="0.40" stroke-width="1.3" stroke-linecap="round"/>
    <line x1="19" y1="-3" x2="19" y2="3" stroke="#888E96" stroke-opacity="0.40" stroke-width="1.3" stroke-linecap="round"/>
    <rect x="-17" y="-9" width="34" height="18" rx="4.5" fill="#5393FF" fill-opacity="0.18"/>
  </g>
  <line x1="61.2" y1="42.7" x2="61.2" y2="58.2" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="88.6" y1="58.5" x2="88.6" y2="74" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="102.8" y1="50.7" x2="102.8" y2="66.2" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-17" y="-9" width="34" height="18" rx="4.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-17" y="-9" width="34" height="18" rx="4.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <line x1="-10" y1="-4.5" x2="-10" y2="4.5" stroke="#5393FF" stroke-width="2.4" stroke-linecap="round"/>
    <line x1="10" y1="-4.5" x2="10" y2="4.5" stroke="#5393FF" stroke-width="2.4" stroke-linecap="round"/>
    <line x1="-5" y1="0" x2="5" y2="0" stroke="#5393FF" stroke-opacity="0.72" stroke-width="2" stroke-linecap="round"/>
  </g>
</svg>`
		reviewSubclipsSVG = ui.MustParseSVG([]byte(raw))
	})
	return reviewSubclipsSVG
}

func renderReviewEmptyState(label string, illus *ui.SVG, title, desc string, compact bool, actionLabel string, onAction func()) {
	illusW, illusH := float32(168), float32(110)
	illusMB := float32(14)
	padTop, padH, padBot := float32(20), float32(20), float32(36)
	titleSize := float32(15)
	descSize := float32(12.5)
	btnH := float32(34)
	if compact {
		illusW, illusH = 144, 94
		illusMB = 12
		padTop, padH, padBot = 16, 16, 24
		titleSize = 14.5
		descSize = 12.5
		btnH = 32
	}
	ui.Column().
		Label(label).
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Grow(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(padTop, padH, padBot, padH),
			s.Gap(0),
		).
		Children(func() {
			if illus != nil {
				ui.Box().
					Style(
						s.Width(illusW),
						s.Height(illusH),
						s.Margin(0, 0, illusMB, 0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).
					Draw(func(p *ui.Painter, r ui.Rect) {
						p.Image(illus, r, ui.Contain)
					})
			}
			ui.Text(title).Style(
				s.FontSize(titleSize),
				s.FontWeight(s.Semibold),
				s.LineHeight(1.35),
				s.TextColor(DarkHUD.TextPrimary),
				s.TextAlign(s.Center),
			)
			if desc != "" {
				ui.Text(desc).Style(
					s.Margin(6, 0, 0, 0),
					s.FontSize(descSize),
					s.LineHeight(1.55),
					s.TextColor(DarkHUD.TextSecondary),
					s.TextAlign(s.Center),
					s.MaxWidth(268),
				)
			}
			if actionLabel != "" && onAction != nil {
				ui.Box().Style(s.Margin(16, 0, 0, 0)).Children(func() {
					ui.ButtonBase().
						Label(actionLabel).
						OnClick(onAction).
						Style(
							s.Height(btnH),
							s.MinWidth(116),
							s.Padding(0, 16),
							s.Radius(8),
							s.Background(DarkHUD.ControlBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderSubtle),
							s.TextColor(DarkHUD.TextPrimary),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							ui.Animate(ControlTransition),
							s.Hover(s.Background(DarkHUD.ControlHover)),
							s.Pressed(s.Scale(0.97)),
						).
						Children(func() {
							ui.Text(actionLabel).Style(
								s.FontSize(13),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
							)
						})
				})
			}
		})
}

// MarkersPaneTab selects between Markers and Subclips inside the right sidebar pane.
type MarkersPaneTab string

const (
	MarkersTabMarkers  MarkersPaneTab = "markers"
	MarkersTabSubclips MarkersPaneTab = "subclips"
)

// MarkerCategories lists the supported pro review annotation categories.
var MarkerCategories = []string{"note", "vfx", "color", "audio", "fix"}

// MarkersPaneState holds the reactive state for the right sidebar「批注与标记」pane.
type MarkersPaneState struct {
	ActiveTab      *ui.Signal[MarkersPaneTab]
	CategoryFilter *ui.Signal[string] // "" means all
	ColorFilter    *ui.Signal[string] // "" means all
	HideResolved   *ui.Signal[bool]
	NewBody        *ui.Signal[string]
	NewCategory    *ui.Signal[string]
	NewColor       *ui.Signal[string]
	AttachDrawing  *ui.Signal[bool]
	ExportMenuOpen *ui.Signal[bool]
}

// NewMarkersPaneState initializes a ready-to-use MarkersPaneState.
func NewMarkersPaneState() *MarkersPaneState {
	return &MarkersPaneState{
		ActiveTab:      ui.NewSignal(MarkersTabMarkers),
		CategoryFilter: ui.NewSignal(""),
		ColorFilter:    ui.NewSignal(""),
		HideResolved:   ui.NewSignal(false),
		NewBody:        ui.NewSignal(""),
		NewCategory:    ui.NewSignal("note"),
		NewColor:       ui.NewSignal("blue"),
		AttachDrawing:  ui.NewSignal(false),
		ExportMenuOpen: ui.NewSignal(false),
	}
}

// FilterMarkers filters markers by category, color label, and resolved visibility.
func FilterMarkers(markers []store.Marker, category, colorLabel string, hideResolved bool) []store.Marker {
	out := make([]store.Marker, 0, len(markers))
	for _, m := range markers {
		if hideResolved && m.Resolved {
			continue
		}
		if category != "" && !strings.EqualFold(m.Category, category) {
			continue
		}
		if colorLabel != "" && !strings.EqualFold(m.ColorLabel, colorLabel) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func formatFrameTC(frame int64, rate timecode.Rate) string {
	if err := rate.Validate(); err != nil {
		rate = timecode.Rate{Num: 24, Den: 1}
	}
	tc, err := timecode.FromFrames(max(int64(0), frame), rate)
	if err != nil {
		return "00:00:00:00"
	}
	return tc.String()
}

func localizedCategoryLabel(cat string) string {
	switch strings.ToLower(cat) {
	case "note":
		return revT("review.markers.note", "Note")
	case "vfx":
		return revT("review.markers.vfx", "VFX")
	case "color":
		return revT("review.markers.color", "Color")
	case "audio":
		return revT("review.markers.audio", "Audio")
	case "fix":
		return revT("review.markers.fix", "Fix")
	default:
		if cat == "" {
			return "All"
		}
		return strings.ToUpper(cat[:1]) + cat[1:]
	}
}

// RenderMarkersPane renders the calibrated Dark-Room right sidebar「批注与标记」pane:
//   - Segmented switcher (Markers / Subclips) + Export to NLE dropdown menu
//   - Category & color filter chips + hide-resolved toggle
//   - Quick-add marker form at current TC (with "Attach current drawing" pill)
//   - Click-to-seek marker rows & Subclip cards.
func RenderMarkersPane(
	paneState *MarkersPaneState,
	hud ui.Reader[HUDState],
	markers ui.Reader[[]store.Marker],
	subclips ui.Reader[[]store.Subclip],
	currentDrawingJSON func() string,
	actions MarkersPaneActions,
) {
	if paneState == nil {
		paneState = NewMarkersPaneState()
	}

	submitMarker := func() {
		body := strings.TrimSpace(paneState.NewBody.Peek())
		var drawingJSON string
		if paneState.AttachDrawing.Peek() && currentDrawingJSON != nil {
			drawingJSON = currentDrawingJSON()
		}
		if body == "" && drawingJSON == "" {
			return
		}
		var frame int64
		var sec float64
		if hud != nil {
			st := ui.Untrack(hud.Get)
			frame = st.FrameNum
			sec = st.ElapsedSec
		}
		m := store.Marker{
			TimeSec:        sec,
			FrameNum:       frame,
			DurationFrames: 1,
			ColorLabel:     paneState.NewColor.Peek(),
			Category:       paneState.NewCategory.Peek(),
			Body:           body,
			DrawingJSON:    drawingJSON,
		}
		if actions.OnCreateMarker != nil {
			actions.OnCreateMarker(m)
		}
		paneState.NewBody.Set("")
		paneState.AttachDrawing.Set(false)
	}

	ui.Column().
		Label("Review Markers Sidebar Pane").
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Background(SidebarDark.PanelBg),
			s.Padding(10, 11),
			s.Gap(10),
		).Children(func() {
		// Top row: Segmented switcher (Markers / Subclips) + Export to NLE button
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
			ui.Row().
				Label("Markers Pane Tabs").
				Style(
					s.Padding(2),
					s.Radius(7),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Gap(2),
				).Children(func() {
				segTab := func(tab MarkersPaneTab, ariaTitle, displayTitle string, countFn func() int) {
					ui.ButtonBase().
						Label("Markers Tab " + ariaTitle).
						OnClick(func() { paneState.ActiveTab.Set(tab) }).
						Style(
							s.Height(24),
							s.Padding(0, 8),
							s.Radius(5),
							s.Align(s.Center),
							s.Gap(5),
							s.Cursor(s.CursorPointer),
							ui.Animate(ControlTransition),
							s.Dynamic(func() s.Attr {
								if paneState.ActiveTab.Get() == tab {
									return s.Of(s.Background(DarkHUD.ControlActive), s.TextColor(s.Hex("#FFFFFF")))
								}
								return s.Of(s.Background(s.Transparent), s.TextColor(DarkHUD.TextSecondary), s.Hover(s.Background(DarkHUD.ControlHover)))
							}),
						).Children(func() {
						ui.Text(displayTitle).Style(s.FontSize(11), s.FontWeight(s.Medium))
						ui.Text(func() string {
							return fmt.Sprintf("%d", countFn())
						}).Style(MonoMetricStyle(10, DarkHUD.TextMuted))
					})
				}

				segTab(MarkersTabMarkers, "Markers", revT("review.markers.title", "Markers"), func() int {
					if markers == nil {
						return 0
					}
					return len(markers.Get())
				})
				segTab(MarkersTabSubclips, "Subclips", revT("review.subclips.title", "Subclips"), func() int {
					if subclips == nil {
						return 0
					}
					return len(subclips.Get())
				})
			})

			// Export to NLE dropdown trigger + popover
			exportBtn := ui.ButtonBase().
				Label("Markers Export NLE Button").
				Tooltip(revT("review.export.title", "Export review")).
				OnClick(func() { paneState.ExportMenuOpen.Set(!paneState.ExportMenuOpen.Peek()) }).
				Style(
					s.Height(26),
					s.Padding(0, 8),
					s.Radius(6),
					s.Background(DarkHUD.AccentBrand),
					s.Hover(s.Background(s.Hex("#2563EB"))),
					s.Align(s.Center),
					s.Gap(4),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				revIcon("export", 12, s.Hex("#FFFFFF"))
				ui.Text("NLE").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
			})

			renderExportMenuPopover(exportBtn, paneState.ExportMenuOpen, actions.OnExport)
		})

		// Body switched by Markers vs Subclips
		ui.Show(func() bool {
			return paneState.ActiveTab.Get() == MarkersTabMarkers
		}, func() {
			// Filter bar: categories + color dots + Hide Resolved toggle
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(3)).Children(func() {
					catChip := func(id, ariaLbl, displayLbl string) {
						ui.ButtonBase().
							Label("Filter Category " + ariaLbl).
							OnClick(func() { paneState.CategoryFilter.Set(id) }).
							Style(s.Dynamic(func() s.Attr {
								active := paneState.CategoryFilter.Get() == id
								return s.Of(HUDPillStyle(active, s.Color{}), s.Height(22), s.Padding(0, 7))
							})).Children(func() {
							ui.Text(displayLbl).Style(s.FontSize(10.5), s.FontWeight(s.Medium))
						})
					}
					catChip("", "All", "All")
					for _, cat := range MarkerCategories {
						aria := strings.ToUpper(cat[:1]) + cat[1:]
						catChip(cat, aria, localizedCategoryLabel(cat))
					}
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					// Color filter dots
					ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
						for _, colName := range ProColorLabels {
							c := colName
							ui.ButtonBase().
								Label("Filter Color " + c).
								OnClick(func() {
									if paneState.ColorFilter.Peek() == c {
										paneState.ColorFilter.Set("")
									} else {
										paneState.ColorFilter.Set(c)
									}
								}).
								Style(
									s.Width(13),
									s.Height(13),
									s.Radius(7),
									s.Background(ColorLabelColor(c)),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if paneState.ColorFilter.Get() == c {
											return s.Of(s.BorderWidth(2), s.BorderColor(s.Hex("#FFFFFF")))
										}
										return s.Of(s.Opacity(0.60), s.Hover(s.Opacity(1)))
									}),
								)
						}
					})

					// Hide Resolved toggle
					ui.ButtonBase().
						Label("Toggle Hide Resolved").
						OnClick(func() { paneState.HideResolved.Set(!paneState.HideResolved.Peek()) }).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(HUDPillStyle(paneState.HideResolved.Get(), s.Color{}), s.Height(22), s.Padding(0, 7))
						})).Children(func() {
						ui.Text("Hide Resolved").Style(s.FontSize(10.5), s.FontWeight(s.Medium))
					})
				})
			})

			// Quick-add marker form at current TC
			ui.Column().
				Label("Quick Add Marker Form").
				Style(
					s.Width(s.Fill),
					s.Padding(9),
					s.Radius(8),
					s.Background(DarkHUD.SurfaceElevated),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Gap(7),
				).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(func() string {
						if hud == nil {
							return "@ 00:00:00:00"
						}
						return "@ " + hud.Get().FormattedTimecodeReadout()
					}).Style(MonoMetricStyle(10.5, DarkHUD.TextSecondary))

					ui.ButtonBase().
						Label("Attach Current Drawing").
						OnClick(func() { paneState.AttachDrawing.Set(!paneState.AttachDrawing.Peek()) }).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(HUDPillStyle(paneState.AttachDrawing.Get(), DarkHUD.AccentAmber), s.Height(20), s.Padding(0, 6), s.Gap(4))
						})).Children(func() {
						revIconInherit("draw", 11)
						ui.Text("Drawing").Style(s.FontSize(10), s.FontWeight(s.Medium))
					})
				})

				ui.TextInput(paneState.NewBody).
					Placeholder(revT("review.markers.add", "Add a note at this frame…")).
					OnSubmit(submitMarker).
					Label("Quick Marker Input").
					Style(
						s.Width(s.Fill),
						s.Height(28),
						s.Padding(4, 8),
						s.Radius(6),
						s.BorderWidth(1),
						s.Background(DarkHUD.WellBg),
						s.BorderColor(DarkHUD.BorderSubtle),
						s.FontSize(11.5),
						s.TextColor(DarkHUD.TextPrimary),
					)

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					// Category selector chips
					ui.Row().Style(s.Gap(2)).Children(func() {
						for _, cat := range MarkerCategories {
							c := cat
							ui.ButtonBase().
								Label("New Marker Category " + c).
								OnClick(func() { paneState.NewCategory.Set(c) }).
								Style(s.Dynamic(func() s.Attr {
									return s.Of(HUDPillStyle(paneState.NewCategory.Get() == c, s.Color{}), s.Height(20), s.Padding(0, 5))
								})).Children(func() {
								ui.Text(c).Style(s.FontSize(10))
							})
						}
					})

					ui.ButtonBase().
						Label("Add Marker Submit").
						OnClick(submitMarker).
						Style(
							s.Height(24),
							s.Padding(0, 10),
							s.Radius(5),
							s.Background(DarkHUD.AccentBrand),
							s.Hover(s.Background(s.Hex("#2563EB"))),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
						).Children(func() {
						ui.Text("Add").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
					})
				})
			})

			// Scrollable Markers list or centered isometric empty state
			ui.Column().
				Label("Markers List Scroll").
				Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
				Children(func() {
					ui.Dynamic(func() {
						var all []store.Marker
						if markers != nil {
							all = markers.Get()
						}
						filtered := FilterMarkers(all, paneState.CategoryFilter.Get(), paneState.ColorFilter.Get(), paneState.HideResolved.Get())
						rate := timecode.Rate{Num: 24, Den: 1}
						if hud != nil {
							rate = hud.Get().EffectiveRate()
						}

						if len(filtered) == 0 {
							if len(all) == 0 {
								renderReviewEmptyState(
									"Markers Empty State",
									reviewMarkersEmptyIllustration(),
									revT("review.markers.emptyTitle", "No markers yet"),
									revT("review.markers.emptyDesc", "Add a frame note above at the current timecode to start reviewing this clip."),
									true,
									"",
									nil,
								)
							} else {
								renderReviewEmptyState(
									"Markers No Matches Empty State",
									reviewMarkersFilterEmptyIllustration(),
									revT("review.markers.noMatchesTitle", "No matching markers"),
									revT("review.markers.noMatchesDesc", "Clear the category, color, or resolved filters to view all markers."),
									true,
									revT("review.markers.clearFilters", "Clear Filters"),
									func() {
										paneState.CategoryFilter.Set("")
										paneState.ColorFilter.Set("")
										paneState.HideResolved.Set(false)
									},
								)
							}
							return
						}

						ui.ScrollView().
							Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									for _, item := range filtered {
										m := item
										tcStr := formatFrameTC(m.FrameNum, rate)
										ui.Column().
											Label("Marker Row " + m.ID).
											Style(
												s.Width(s.Fill),
												s.Padding(8, 10),
												s.Radius(7),
												s.BorderWidth(1),
												s.Background(DarkHUD.SurfaceElevated),
												s.BorderColor(DarkHUD.BorderHairline),
												s.Hover(s.Background(DarkHUD.SurfaceCardHov), s.BorderColor(DarkHUD.BorderSubtle)),
												s.Gap(5),
											).Children(func() {
											// Row header: TC badge (click to seek) + color dot + category + drawing badge + resolve/delete
											ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
												ui.ButtonBase().
													Label("Seek Marker " + m.ID).
													OnClick(func() {
														if actions.OnSeekToFrame != nil {
															actions.OnSeekToFrame(m.FrameNum, m.TimeSec)
														}
													}).
													Style(s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
													Children(func() {
														ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(ColorLabelColor(m.ColorLabel)))
														ui.Text(tcStr).Style(MonoMetricStyle(11, DarkHUD.TextPrimary), s.FontWeight(s.Semibold))
														ui.Box().
															Style(
																s.Height(17), s.Padding(0, 5), s.Radius(4),
																s.Background(DarkHUD.WellBg),
																s.BorderWidth(1), s.BorderColor(DarkHUD.BorderHairline),
																s.Align(s.Center),
															).Children(func() {
															ui.Text(strings.ToUpper(m.Category)).Style(s.FontSize(9), s.FontWeight(s.Bold), s.TextColor(DarkHUD.TextSecondary))
														})
														if m.DrawingJSON != "" {
															ui.Row().
																Label("Marker Has Drawing " + m.ID).
																Style(
																	s.Height(17), s.Padding(0, 5), s.Radius(4),
																	s.Background(DarkHUD.AccentAmber.Alpha(0.16)),
																	s.Align(s.Center), s.Gap(3),
																).Children(func() {
																revIcon("draw", 9.5, DarkHUD.AccentAmber)
																ui.Text("DRAW").Style(MonoMetricStyle(8.5, DarkHUD.AccentAmber), s.FontWeight(s.Bold))
															})
														}
													})

												ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
													ui.ButtonBase().
														Label("Resolve Marker " + m.ID).
														Tooltip(func() string {
															if m.Resolved {
																return revT("review.markers.reopen", "Reopen")
															}
															return revT("review.markers.resolve", "Mark as resolved")
														}()).
														OnClick(func() {
															if actions.OnToggleResolved != nil {
																actions.OnToggleResolved(m.ID, !m.Resolved)
															}
														}).
														Style(HUDPillStyle(m.Resolved, DarkHUD.AccentGreen), s.Height(20), s.Padding(0, 6)).
														Children(func() {
															if m.Resolved {
																revIcon("check", 10.5, DarkHUD.AccentGreen)
															} else {
																ui.Text("Open").Style(s.FontSize(10))
															}
														})

													if actions.OnDeleteMarker != nil {
														ui.ButtonBase().
															Label("Delete Marker " + m.ID).
															Tooltip(revT("review.markers.delete", "Delete marker")).
															OnClick(func() { actions.OnDeleteMarker(m.ID) }).
															Style(HUDNeutralPillStyle(false), s.Height(20), s.Width(20), s.Padding(0)).
															Children(func() { revIconInherit("x", 11) })
													}
												})
											})

											if m.Body != "" {
												ui.Text(m.Body).Style(
													s.FontSize(12),
													s.TextColor(DarkHUD.TextPrimary),
													s.Dynamic(func() s.Attr {
														if m.Resolved {
															return s.Opacity(0.50)
														}
														return s.Of()
													}),
												)
											}
										})
									}
								})
							})
					})
				})
		}, func() {
			// Subclips list view or centered isometric empty state
			ui.Column().
				Label("Subclips List Scroll").
				Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
				Children(func() {
					ui.Dynamic(func() {
						var items []store.Subclip
						if subclips != nil {
							items = subclips.Get()
						}
						rate := timecode.Rate{Num: 24, Den: 1}
						if hud != nil {
							rate = hud.Get().EffectiveRate()
						}
						if len(items) == 0 {
							renderReviewEmptyState(
								"Subclips Empty State",
								reviewSubclipsEmptyIllustration(),
								revT("review.subclips.emptyTitle", "No subclips yet"),
								revT("review.subclips.emptyDesc", "Mark In (I) and Out (O) on the timeline, or select lines in Transcript to save subclips."),
								false,
								"",
								nil,
							)
							return
						}

						ui.ScrollView().
							Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									for _, item := range items {
										sub := item
										inTC := formatFrameTC(sub.InFrame, rate)
										outTC := formatFrameTC(sub.OutFrame, rate)
										durFrames := max(int64(0), sub.OutFrame-sub.InFrame)
										ui.Column().
											Label("Subclip Row " + sub.ID).
											Style(
												s.Width(s.Fill),
												s.Padding(9, 10),
												s.Radius(7),
												s.BorderWidth(1),
												s.Background(DarkHUD.SurfaceElevated),
												s.BorderColor(DarkHUD.BorderHairline),
												s.Hover(s.Background(DarkHUD.SurfaceCardHov)),
												s.Gap(5),
											).Children(func() {
											ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
												ui.ButtonBase().
													Label("Seek Subclip " + sub.ID).
													OnClick(func() {
														if actions.OnSeekToFrame != nil {
															actions.OnSeekToFrame(sub.InFrame, sub.InSec)
														}
													}).
													Style(s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).
													Children(func() {
														if sub.ColorLabel != "" {
															ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(ColorLabelColor(sub.ColorLabel)))
														}
														name := sub.Name
														if name == "" {
															name = "Subclip"
														}
														ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(DarkHUD.TextPrimary))
													})

												if actions.OnDeleteSubclip != nil {
													ui.ButtonBase().
														Label("Delete Subclip " + sub.ID).
														Tooltip(revT("review.subclips.delete", "Delete subclip")).
														OnClick(func() { actions.OnDeleteSubclip(sub.ID) }).
														Style(HUDNeutralPillStyle(false), s.Height(20), s.Width(20), s.Padding(0)).
														Children(func() { revIconInherit("x", 11) })
												}
											})

											ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
												ui.Text(inTC + " → " + outTC).Style(MonoMetricStyle(10.5, DarkHUD.AccentBrand))
												ui.Text(fmt.Sprintf("%df", durFrames)).Style(MonoMetricStyle(10, DarkHUD.TextMuted))
											})
										})
									}
								})
							})
					})
				})
		})
	})
}

func renderExportMenuPopover(anchor ui.Element, open *ui.Signal[bool], onExport func(ExportFormat)) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Label("NLE Export Format Menu").Style(HUDPopoverPanelStyle(256))

		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(strings.ToUpper(revT("review.export.title", "Export to NLE / Report"))).Style(
				s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
				s.Padding(0, 4, 4, 4),
			)
			for _, meta := range AllExportFormats {
				m := meta
				ui.ButtonBase().
					Label("Export Format " + m.Label).
					OnClick(func() {
						open.Set(false)
						if onExport != nil {
							onExport(m.Format)
						}
					}).
					Style(
						s.Width(s.Fill),
						s.Padding(6, 8),
						s.Radius(6),
						s.Direction(s.Vertical),
						s.Align(s.Start),
						s.Gap(1),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(DarkHUD.ControlHover)),
					).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
						ui.Text(m.Label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(DarkHUD.TextPrimary))
						ui.Text(m.Ext).Style(MonoMetricStyle(10, DarkHUD.TextSecondary))
					})
					ui.Text(m.Subtitle).Style(s.FontSize(10.5), s.TextColor(DarkHUD.TextMuted))
				})
			}
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6, EdgeMargin: 8, SwallowOutside: true})
}
