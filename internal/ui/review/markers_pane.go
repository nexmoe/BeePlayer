package review

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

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

			// Scrollable Markers list
			ui.ScrollView().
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
							ui.Box().Style(s.Width(s.Fill), s.Padding(28, 12), s.Align(s.Center)).Children(func() {
								ui.Text(revT("review.markers.empty", "No markers match current filter")).Style(s.FontSize(12), s.TextColor(DarkHUD.TextMuted))
							})
							return
						}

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
		}, func() {
			// Subclips list view
			ui.ScrollView().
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
							ui.Box().Style(s.Width(s.Fill), s.Padding(28, 12), s.Align(s.Center)).Children(func() {
								ui.Text(revT("review.subclips.invalidRange", "Mark In (I) & Out (O) to save subclips")).Style(s.FontSize(12), s.TextColor(DarkHUD.TextMuted))
							})
							return
						}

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
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6, EdgeMargin: 8})
}
