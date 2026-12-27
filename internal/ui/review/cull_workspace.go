package review

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// CullViewDensity toggles between technical grid cards and compact filmstrip rows.
type CullViewDensity string

const (
	CullViewGrid      CullViewDensity = "grid"
	CullViewFilmstrip CullViewDensity = "filmstrip"
)

// CullRejectedMode controls how rejected clips appear in the Culling Workbench.
type CullRejectedMode string

const (
	CullHideRejected CullRejectedMode = "hide"
	CullShowAll      CullRejectedMode = "all"
	CullOnlyRejected CullRejectedMode = "only"
)

// CullWorkspaceState holds all reactive navigation, filter, selection, and popover state
// for the Studio Culling Workbench (strictly isolated from TMDB movie/poster views).
type CullWorkspaceState struct {
	Sources         *ui.Signal[[]CullSourceItem]
	ActiveSourceID  *ui.Signal[string]
	CurrentDir      *ui.Signal[string]
	Entries         *ui.Signal[[]CullEntry]
	SelectedClipIDs *ui.Signal[[]string]
	FocusedClipID   *ui.Signal[string]

	MinRating       *ui.Signal[int] // 0 = All, 1..5 = ★1+..★5
	ColorFilter     *ui.Signal[string]
	RejectedMode    *ui.Signal[CullRejectedMode]
	CodecFilter     *ui.Signal[string]
	MinFPSFilter    *ui.Signal[float64]
	SearchQuery     *ui.Signal[string]
	Density         *ui.Signal[CullViewDensity]

	BatchLUTOpen    *ui.Signal[bool]
	BatchExportOpen *ui.Signal[bool]
}

// NewCullWorkspaceState initializes a Studio Culling Workbench state.
func NewCullWorkspaceState() *CullWorkspaceState {
	return &CullWorkspaceState{
		Sources:         ui.NewSignalFunc[[]CullSourceItem](nil, nil),
		ActiveSourceID:  ui.NewSignal(""),
		CurrentDir:      ui.NewSignal("/"),
		Entries:         ui.NewSignalFunc[[]CullEntry](nil, nil),
		SelectedClipIDs: ui.NewSignalFunc[[]string](nil, nil),
		FocusedClipID:   ui.NewSignal(""),
		MinRating:       ui.NewSignal(0),
		ColorFilter:     ui.NewSignal(""),
		RejectedMode:    ui.NewSignal(CullHideRejected),
		CodecFilter:     ui.NewSignal(""),
		MinFPSFilter:    ui.NewSignal(0.0),
		SearchQuery:     ui.NewSignal(""),
		Density:         ui.NewSignal(CullViewGrid),
		BatchLUTOpen:    ui.NewSignal(false),
		BatchExportOpen: ui.NewSignal(false),
	}
}

// CullFilterParams bundles pure filtering criteria for unit-testable clip filtering.
type CullFilterParams struct {
	MinRating    int
	ColorLabel   string
	RejectedMode CullRejectedMode
	Codec        string
	MinFPS       float64
	Query        string
}

// FilterCullEntries filters directory entries & clips according to culling toolbar criteria.
// Directories are preserved when no clip-only filter is narrowing the view.
func FilterCullEntries(entries []CullEntry, f CullFilterParams) []CullEntry {
	q := strings.ToLower(strings.TrimSpace(f.Query))
	codecQ := strings.ToLower(strings.TrimSpace(f.Codec))
	hasClipFilter := f.MinRating > 0 || f.ColorLabel != "" || f.RejectedMode == CullOnlyRejected || codecQ != "" || f.MinFPS > 0

	out := make([]CullEntry, 0, len(entries))
	for _, it := range entries {
		if it.Entry.IsDir {
			if hasClipFilter {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(it.Entry.Name), q) {
				continue
			}
			out = append(out, it)
			continue
		}

		c := it.Clip
		switch f.RejectedMode {
		case CullHideRejected:
			if c.Rejected {
				continue
			}
		case CullOnlyRejected:
			if !c.Rejected {
				continue
			}
		}
		if f.MinRating > 0 && c.Rating < f.MinRating {
			continue
		}
		if f.ColorLabel != "" && !strings.EqualFold(c.ColorLabel, f.ColorLabel) {
			continue
		}
		if codecQ != "" && !strings.Contains(strings.ToLower(c.TechMeta.Codec), codecQ) {
			continue
		}
		if f.MinFPS > 0 {
			fps := clipFPS(c)
			if fps < f.MinFPS-0.05 {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(it.Entry.Name + " " + c.Path + " " + c.ReelName + " " + c.TechMeta.Codec + " " + c.TechMeta.ColorTransfer + " " + c.Notes)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func clipFPS(c store.Clip) float64 {
	if c.FPSNum <= 0 {
		return 0
	}
	den := c.FPSDen
	if den <= 0 {
		den = 1
	}
	return float64(c.FPSNum) / float64(den)
}

// FormatClipSpecChips derives concise technical badges (e.g. "4K 50p", "10-bit 4:2:2", "S-Log3", "4ch").
func FormatClipSpecChips(c store.Clip) []string {
	var chips []string
	// Resolution + FPS chip
	var res string
	switch {
	case c.TechMeta.Width >= 7680:
		res = "8K"
	case c.TechMeta.Width >= 3840:
		res = "4K"
	case c.TechMeta.Width >= 1920:
		res = "1080p"
	case c.TechMeta.Height > 0:
		res = fmt.Sprintf("%dp", c.TechMeta.Height)
	}
	fps := clipFPS(c)
	var fpsStr string
	if fps > 0 {
		if mathAbs(fps-float64(int(fps+0.5))) < 0.05 {
			fpsStr = fmt.Sprintf("%.0fp", fps)
		} else {
			fpsStr = fmt.Sprintf("%.2fp", fps)
		}
	}
	if res != "" && fpsStr != "" {
		chips = append(chips, res+" "+fpsStr)
	} else if res != "" {
		chips = append(chips, res)
	} else if fpsStr != "" {
		chips = append(chips, fpsStr)
	}

	// Bit depth & chroma
	if c.TechMeta.BitDepth > 0 && c.TechMeta.ChromaSubsampling != "" {
		chips = append(chips, fmt.Sprintf("%d-bit %s", c.TechMeta.BitDepth, c.TechMeta.ChromaSubsampling))
	} else if c.TechMeta.BitDepth > 0 {
		chips = append(chips, fmt.Sprintf("%d-bit", c.TechMeta.BitDepth))
	}

	// Log / Transfer
	if c.TechMeta.ColorTransfer != "" {
		chips = append(chips, c.TechMeta.ColorTransfer)
	}

	// Audio channels
	if c.TechMeta.AudioChannels > 0 {
		chips = append(chips, fmt.Sprintf("%dch", c.TechMeta.AudioChannels))
	}
	return chips
}

func mathAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// targetClipIDs returns the current selection, or the focused clip if none explicitly multi-selected.
func (st *CullWorkspaceState) targetClipIDs() []string {
	sel := st.SelectedClipIDs.Peek()
	if len(sel) > 0 {
		return slices.Clone(sel)
	}
	if id := st.FocusedClipID.Peek(); id != "" {
		return []string{id}
	}
	return nil
}

func (st *CullWorkspaceState) applyLocalChanges(ids []string, ch store.ClipChanges) {
	if len(ids) == 0 {
		return
	}
	entries := slices.Clone(st.Entries.Peek())
	for i := range entries {
		if !slices.Contains(ids, entries[i].Clip.ID) {
			continue
		}
		if ch.Rating != nil {
			entries[i].Clip.Rating = *ch.Rating
		}
		if ch.ColorLabel != nil {
			entries[i].Clip.ColorLabel = *ch.ColorLabel
		}
		if ch.Rejected != nil {
			entries[i].Clip.Rejected = *ch.Rejected
		}
		if ch.AssignedLUT != nil {
			entries[i].Clip.AssignedLUT = *ch.AssignedLUT
		}
	}
	st.Entries.Set(entries)
}

// HandleCullKey implements single-hand keyboard culling shortcuts:
//   - 1–5: rate selected clip(s) 1..5 stars
//   - 0: clear star rating
//   - X: toggle rejected flag
//   - Shift+1..5: assign pro color label (red/yellow/green/blue/purple)
//   - Enter: open focused/selected clip in Studio Player
//   - Left/Right/Up/Down: move focus across visible clips.
func HandleCullKey(ev ui.KeyEvent, st *CullWorkspaceState, host CullHost) bool {
	if st == nil {
		return false
	}

	visible := FilterCullEntries(st.Entries.Peek(), CullFilterParams{
		MinRating:    st.MinRating.Peek(),
		ColorLabel:   st.ColorFilter.Peek(),
		RejectedMode: st.RejectedMode.Peek(),
		Codec:        st.CodecFilter.Peek(),
		MinFPS:       st.MinFPSFilter.Peek(),
		Query:        st.SearchQuery.Peek(),
	})
	var clips []CullEntry
	for _, e := range visible {
		if !e.Entry.IsDir && e.Clip.ID != "" {
			clips = append(clips, e)
		}
	}

	// Arrow navigation
	if ev.Mods == 0 && (ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight || ev.Key == ui.KeyUp || ev.Key == ui.KeyDown) {
		if len(clips) == 0 {
			return false
		}
		curID := st.FocusedClipID.Peek()
		idx := -1
		for i, c := range clips {
			if c.Clip.ID == curID {
				idx = i
				break
			}
		}
		step := 1
		if ev.Key == ui.KeyLeft || ev.Key == ui.KeyUp {
			step = -1
		}
		if idx < 0 {
			idx = 0
		} else {
			idx = max(0, min(len(clips)-1, idx+step))
		}
		nextID := clips[idx].Clip.ID
		st.FocusedClipID.Set(nextID)
		st.SelectedClipIDs.Set([]string{nextID})
		return true
	}

	ids := st.targetClipIDs()
	if len(ids) == 0 {
		return false
	}

	commit := func(ch store.ClipChanges) {
		st.applyLocalChanges(ids, ch)
		if host != nil {
			_ = host.UpdateClips(context.Background(), ids, ch)
		}
	}

	// Shift + 1..5 -> Color Label
	if ev.Mods == ui.Shift {
		colorIdx := -1
		switch ev.Key {
		case ui.Key1:
			colorIdx = 0
		case ui.Key2:
			colorIdx = 1
		case ui.Key3:
			colorIdx = 2
		case ui.Key4:
			colorIdx = 3
		case ui.Key5:
			colorIdx = 4
		}
		if colorIdx >= 0 && colorIdx < len(ProColorLabels) {
			lbl := ProColorLabels[colorIdx]
			commit(store.ClipChanges{ColorLabel: &lbl})
			return true
		}
	}

	if ev.Mods != 0 {
		return false
	}

	switch ev.Key {
	case ui.Key0:
		r := 0
		commit(store.ClipChanges{Rating: &r})
		return true
	case ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5:
		r := int(ev.Key-ui.Key1) + 1
		commit(store.ClipChanges{Rating: &r})
		return true
	case ui.KeyX:
		// Toggle rejected based on the first targeted clip's current state
		nextRejected := true
		for _, e := range st.Entries.Peek() {
			if e.Clip.ID == ids[0] {
				nextRejected = !e.Clip.Rejected
				break
			}
		}
		commit(store.ClipChanges{Rejected: &nextRejected})
		return true
	case ui.KeyEnter:
		if host == nil {
			return false
		}
		for _, e := range st.Entries.Peek() {
			if e.Clip.ID == ids[0] {
				host.OpenInStudio(e.Clip)
				return true
			}
		}
	}
	return false
}

// RenderCullWorkspace renders BeePlayer's Studio Culling Workbench for WelcomeWindow's
// "Studio" mode. Strictly free of TMDB posters/movies; adapts to light & dark Kubai Studio themes.
func RenderCullWorkspace(st *CullWorkspaceState, host CullHost, colors func() studio.Colors) {
	if st == nil {
		st = NewCullWorkspaceState()
	}
	if colors == nil {
		colors = func() studio.Colors { return studio.DarkColors }
	}

	loadDir := func(sourceID, dirPath string) {
		st.ActiveSourceID.Set(sourceID)
		st.CurrentDir.Set(dirPath)
		st.SelectedClipIDs.Set(nil)
		st.FocusedClipID.Set("")
		if host == nil {
			return
		}
		entries, err := host.ListDirectory(context.Background(), sourceID, dirPath)
		if err == nil {
			st.Entries.Set(entries)
		}
	}

	buildExportBundle := func() export.ExportBundle {
		visible := FilterCullEntries(st.Entries.Peek(), CullFilterParams{
			MinRating:    st.MinRating.Peek(),
			ColorLabel:   st.ColorFilter.Peek(),
			RejectedMode: st.RejectedMode.Peek(),
			Codec:        st.CodecFilter.Peek(),
			MinFPS:       st.MinFPSFilter.Peek(),
			Query:        st.SearchQuery.Peek(),
		})
		sel := st.SelectedClipIDs.Peek()
		bundle := export.ExportBundle{
			Title:  "Studio Selects",
			FPSNum: 24,
			FPSDen: 1,
		}
		for _, item := range visible {
			if item.Entry.IsDir {
				continue
			}
			if len(sel) > 0 && !slices.Contains(sel, item.Clip.ID) {
				continue
			}
			bundle.Clips = append(bundle.Clips, export.ClipBundle{Clip: item.Clip})
		}
		return bundle
	}

	root := ui.Column().
		Label("Studio Culling Workbench").
		Focusable().
		OnKey(func(ev ui.KeyEvent) bool {
			return HandleCullKey(ev, st, host)
		}).
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(s.Background(sc.Canvas), s.TextColor(sc.TextPrimary))
			}),
		)

	root.Children(func() {
		// Top source strip & directory breadcrumbs
		ui.Column().
			Label("Cull Source Navigation").
			Style(
				s.Width(s.Fill),
				s.Padding(12, studio.ContentPadX, 10, studio.ContentPadX),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.SidebarBg),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(sc.Hairline),
					)
				}),
			).Children(func() {
			// Source pills (Local / SD Card / SMB / R2 / S3 / WebDAV)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
				ui.Text("SOURCES").Style(
					s.FontSize(10),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.7),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
				)
				ui.Dynamic(func() {
					sources := st.Sources.Get()
					activeID := st.ActiveSourceID.Get()
					for _, src := range sources {
						sr := src
						ui.ButtonBase().
							Label("Cull Source " + sr.Name).
							OnClick(func() {
								rootPath := sr.RootPath
								if rootPath == "" {
									rootPath = "/"
								}
								loadDir(sr.ID, rootPath)
							}).
							Style(studio.PillBtnStyle(colors, func() bool { return activeID == sr.ID }), s.Gap(6)).
							Children(func() {
								if sr.Badge != "" {
									ui.Text(sr.Badge).Style(MonoMetricStyle(9.5, DarkHUD.AccentCyan), s.FontWeight(s.Bold))
								}
								ui.Text(sr.Name).Style(s.FontSize(12), s.FontWeight(s.Medium))
							})
					}
				})
			})

			// Directory Breadcrumbs row
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Dynamic(func() {
					curDir := st.CurrentDir.Get()
					srcID := st.ActiveSourceID.Get()
					parts := strings.Split(strings.Trim(curDir, "/"), "/")
					ui.ButtonBase().
						Label("Breadcrumb Root").
						OnClick(func() { loadDir(srcID, "/") }).
						Style(s.Padding(2, 6), s.Radius(5), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
							return s.Of(s.TextColor(colors().TextSecondary), s.Hover(s.Background(colors().HoverBg)))
						})).Children(func() {
						ui.Text("/").Style(s.Dynamic(func() s.Attr {
							return MonoMetricStyle(11.5, colors().TextSecondary)
						}))
					})
					acc := ""
					for _, part := range parts {
						if part == "" {
							continue
						}
						acc += "/" + part
						target := acc
						ui.Text("›").Style(s.FontSize(11), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
						ui.ButtonBase().
							Label("Breadcrumb " + part).
							OnClick(func() { loadDir(srcID, target) }).
							Style(s.Padding(2, 6), s.Radius(5), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
								return s.Of(s.TextColor(colors().TextPrimary), s.Hover(s.Background(colors().HoverBg)))
							})).Children(func() {
							ui.Text(part).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
						})
					}
				})
			})
		})

		// Filter & Action Toolbar Strip
		ui.Row().
			Label("Cull Filter Toolbar").
			Style(
				s.Width(s.Fill),
				s.Padding(10, studio.ContentPadX),
				s.Align(s.Center),
				s.Wrap(true),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					return s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(colors().Hairline))
				}),
			).Children(func() {
			// Min Star Rating pills (All / ★1+..★5)
			ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
				for r := 0; r <= 5; r++ {
					rating := r
					lbl := "All"
					if rating > 0 {
						lbl = fmt.Sprintf("★%d+", rating)
					}
					ui.ButtonBase().
						Label("Cull Rating Filter " + lbl).
						OnClick(func() { st.MinRating.Set(rating) }).
						Style(studio.PillBtnStyle(colors, func() bool { return st.MinRating.Get() == rating }), s.Height(26), s.Padding(0, 8)).
						Children(func() {
							ui.Text(lbl).Style(
								s.Font("monospace"),
								s.FontSize(11),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
							)
						})
				}
			})

			// Color Label filter pills
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				for _, cName := range ProColorLabels {
					col := cName
					ui.ButtonBase().
						Label("Cull Color Filter " + col).
						OnClick(func() {
							if st.ColorFilter.Peek() == col {
								st.ColorFilter.Set("")
							} else {
								st.ColorFilter.Set(col)
							}
						}).
						Style(
							s.Width(16), s.Height(16), s.Radius(8),
							s.Background(ColorLabelColor(col)),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if st.ColorFilter.Get() == col {
									return s.Of(s.BorderWidth(2), s.BorderColor(colors().TextPrimary))
								}
								return s.Of(s.Opacity(0.65), s.Hover(s.Opacity(1)))
							}),
						)
				}
			})

			// Rejected mode switcher (Hide / All / Only)
			ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
				rejModes := []struct {
					mode  CullRejectedMode
					label string
				}{
					{CullHideRejected, "Hide Rej"},
					{CullShowAll, "Show All"},
					{CullOnlyRejected, "Only Rej"},
				}
				for _, rm := range rejModes {
					m := rm
					ui.ButtonBase().
						Label("Cull Rejected " + m.label).
						OnClick(func() { st.RejectedMode.Set(m.mode) }).
						Style(studio.PillBtnStyle(colors, func() bool { return st.RejectedMode.Get() == m.mode }), s.Height(26), s.Padding(0, 8)).
						Children(func() { ui.Text(m.label).Style(s.FontSize(11), s.FontWeight(s.Medium)) })
				}
			})

			// Search / Codec / FPS input
			ui.TextInput(st.SearchQuery).
				Search().
				Placeholder("Search reel, codec, Log…").
				Label("Cull Search Input").
				Style(studio.InputStyle(colors), s.Width(180))

			ui.Box().Style(s.Grow(1))

			// Grid vs Filmstrip density toggle
			ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
				ui.ButtonBase().
					Label("Cull View Grid").
					OnClick(func() { st.Density.Set(CullViewGrid) }).
					Style(studio.PillBtnStyle(colors, func() bool { return st.Density.Get() == CullViewGrid }), s.Height(26), s.Padding(0, 8)).
					Children(func() { ui.Text("Grid").Style(s.FontSize(11)) })

				ui.ButtonBase().
					Label("Cull View Filmstrip").
					OnClick(func() { st.Density.Set(CullViewFilmstrip) }).
					Style(studio.PillBtnStyle(colors, func() bool { return st.Density.Get() == CullViewFilmstrip }), s.Height(26), s.Padding(0, 8)).
					Children(func() { ui.Text("Filmstrip").Style(s.FontSize(11)) })
			})

			// Batch Assign LUT button + popover
			lutBtn := ui.ButtonBase().
				Label("Batch Assign LUT").
				OnClick(func() { st.BatchLUTOpen.Set(!st.BatchLUTOpen.Peek()) }).
				Style(studio.SecondaryBtnStyle(colors), s.Height(28)).
				Children(func() { ui.Text("Assign LUT").Style(s.FontSize(11.5), s.FontWeight(s.Medium)) })

			ui.PopoverBase(lutBtn, st.BatchLUTOpen, func(panel ui.Element) {
				panel.Label("Batch Assign LUT Popover").Style(HUDPopoverPanelStyle(250))
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text("ASSIGN LUT TO SELECTED").Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.TextColor(DarkHUD.TextMuted))
					if host != nil {
						for _, entry := range host.ListLUTs() {
							e := entry
							ui.ButtonBase().
								Label("Batch LUT " + e.Name).
								OnClick(func() {
									ids := st.targetClipIDs()
									if len(ids) > 0 {
										p := e.Path
										ch := store.ClipChanges{AssignedLUT: &p}
										st.applyLocalChanges(ids, ch)
										_ = host.UpdateClips(context.Background(), ids, ch)
									}
									st.BatchLUTOpen.Set(false)
								}).
								Style(s.Width(s.Fill), s.Padding(5, 8), s.Radius(6), s.Align(s.Start), s.Hover(s.Background(DarkHUD.ControlHover)), s.Cursor(s.CursorPointer)).
								Children(func() {
									ui.Text(e.Name).Style(s.FontSize(11.5), s.TextColor(DarkHUD.TextPrimary), s.SingleLine(true), s.Ellipsis("…"))
								})
						}
					}
				})
			}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6, EdgeMargin: 8})

			// Batch Export to NLE button + popover
			exportBtn := ui.ButtonBase().
				Label("Batch Export NLE").
				OnClick(func() { st.BatchExportOpen.Set(!st.BatchExportOpen.Peek()) }).
				Style(studio.PrimaryBtnStyle(colors), s.Height(28)).
				Children(func() { ui.Text("Export NLE ▾").Style(s.FontSize(11.5), s.FontWeight(s.Semibold)) })

			renderExportMenuPopover(exportBtn, st.BatchExportOpen, func(format ExportFormat) {
				if host != nil {
					_ = host.ExportBundle(context.Background(), format, buildExportBundle())
				}
			})
		})

		// Clip Cards Grid / Filmstrip
		ui.ScrollView().
			Label("Cull Clips Scroll").
			Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
				s.Padding(16, studio.ContentPadX, 28, studio.ContentPadX),
			).Children(func() {
			ui.Dynamic(func() {
				filtered := FilterCullEntries(st.Entries.Get(), CullFilterParams{
					MinRating:    st.MinRating.Get(),
					ColorLabel:   st.ColorFilter.Get(),
					RejectedMode: st.RejectedMode.Get(),
					Codec:        st.CodecFilter.Get(),
					MinFPS:       st.MinFPSFilter.Get(),
					Query:        st.SearchQuery.Get(),
				})
				density := st.Density.Get()
				selectedIDs := st.SelectedClipIDs.Get()
				focusedID := st.FocusedClipID.Get()

				if len(filtered) == 0 {
					studio.StudioCard("Cull Empty Card", colors, s.Of(s.Padding(44, 24), s.Align(s.Center), s.Gap(8)), func() {
						ui.Text("No camera clips match your filter").Style(
							s.FontSize(14), s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
						ui.Text("Select a local volume, SD card, SMB NAS, or R2/S3 bucket above — or press 0-5 / X to cull.").Style(
							s.FontSize(12),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
					return
				}

				container := ui.Row().
					Label("Cull Clips Container").
					Style(
						s.Width(s.Fill),
						s.Gap(12),
						s.Dynamic(func() s.Attr {
							if density == CullViewFilmstrip {
								return s.Direction(s.Vertical)
							}
							return s.Of(s.Direction(s.Horizontal), s.Wrap(true))
						}),
					)

				container.Children(func() {
					for _, item := range filtered {
						it := item
						if it.Entry.IsDir {
							renderCullFolderCard(it, colors, func() {
								loadDir(st.ActiveSourceID.Peek(), it.Entry.Path)
							})
							continue
						}
						isSel := slices.Contains(selectedIDs, it.Clip.ID) || focusedID == it.Clip.ID
						renderCullClipCard(it, density, isSel, colors, func() {
							st.FocusedClipID.Set(it.Clip.ID)
							st.SelectedClipIDs.Set([]string{it.Clip.ID})
						}, func() {
							if host != nil {
								host.OpenInStudio(it.Clip)
							}
						}, func(rating int) {
							r := rating
							ch := store.ClipChanges{Rating: &r}
							st.applyLocalChanges([]string{it.Clip.ID}, ch)
							if host != nil {
								_ = host.UpdateClips(context.Background(), []string{it.Clip.ID}, ch)
							}
						})
					}
				})
			})
		})
	})
}

func renderCullFolderCard(it CullEntry, colors func() studio.Colors, onOpen func()) {
	ui.ButtonBase().
		Label("Cull Folder " + it.Entry.Name).
		OnClick(onOpen).
		Style(
			s.Width(220),
			s.Height(64),
			s.Padding(10, 14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Gap(10),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.CardBg),
					s.BorderColor(sc.CardBorder),
					s.Hover(s.Background(sc.HoverBg)),
				)
			}),
		).Children(func() {
		ui.Text("DIR").Style(MonoMetricStyle(10.5, DarkHUD.AccentAmber), s.FontWeight(s.Bold))
		ui.Text(it.Entry.Name).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(13), s.FontWeight(s.Medium),
			s.SingleLine(true), s.Ellipsis("…"),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
		)
	})
}

func renderCullClipCard(
	it CullEntry,
	density CullViewDensity,
	selected bool,
	colors func() studio.Colors,
	onSelect func(),
	onOpen func(),
	onRate func(int),
) {
	c := it.Clip
	name := it.Entry.Name
	if name == "" {
		name = path.Base(c.Path)
	}
	specs := FormatClipSpecChips(c)

	cardW := float32(276)
	cardDir := s.Vertical
	if density == CullViewFilmstrip {
		cardW = 0
		cardDir = s.Horizontal
	}

	card := ui.Box().
		Label("Cull Clip Card " + c.ID).
		Style(
			s.Direction(cardDir),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				wAttr := s.Width(s.Fill)
				if cardW > 0 {
					wAttr = s.Width(cardW)
				}
				borderCol := sc.CardBorder
				if selected {
					borderCol = DarkHUD.AccentCyan
				}
				return s.Of(
					wAttr,
					s.Background(sc.CardBg),
					s.BorderColor(borderCol),
				)
			}),
		).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				onSelect()
				if ev.Clicks >= 2 && onOpen != nil {
					onOpen()
				}
			}
		})

	card.Children(func() {
		// Color label top/left accent stripe
		if c.ColorLabel != "" {
			stripe := s.Of(s.Width(s.Fill), s.Height(3))
			if density == CullViewFilmstrip {
				stripe = s.Of(s.Width(4), s.Height(s.Fill))
			}
			ui.Box().Style(stripe, s.Background(ColorLabelColor(c.ColorLabel)), s.NoShrink(true))
		}

		// 16:9 Technical Thumbnail preview slot
		thumbW := float32(276)
		thumbH := float32(155)
		if density == CullViewFilmstrip {
			thumbW = 160
			thumbH = 90
		}
		ui.Box().
			Label("Cull Clip Thumb " + c.ID).
			Style(
				s.Width(thumbW),
				s.Height(thumbH),
				s.NoShrink(true),
				s.Background(s.Hex("#111318")),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Position(s.Relative),
			).Children(func() {
			if it.Thumbnail != nil {
				ui.Image(it.Thumbnail).Style(s.Width(s.Fill), s.Height(s.Fill))
			} else {
				ui.Column().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
					codec := c.TechMeta.Codec
					if codec == "" {
						codec = "RAW / CLIP"
					}
					ui.Text(strings.ToUpper(codec)).Style(MonoMetricStyle(12, DarkHUD.TextSecondary), s.FontWeight(s.Bold))
					if c.TechMeta.CameraModel != "" {
						ui.Text(c.TechMeta.CameraModel).Style(s.FontSize(10.5), s.TextColor(DarkHUD.TextMuted))
					}
				})
			}

			// Reel & Start TC badge (bottom-left of thumbnail)
			if c.ReelName != "" || c.StartTC != "" {
				ui.Row().
					Style(
						s.Position(s.Absolute), s.Left(7), s.Bottom(7),
						s.Padding(2, 6), s.Radius(5),
						s.Background(DarkHUD.SurfaceObsidian),
						s.Gap(5),
					).Children(func() {
					if c.ReelName != "" {
						ui.Text(c.ReelName).Style(MonoMetricStyle(9.5, DarkHUD.AccentAmber), s.FontWeight(s.Bold))
					}
					if c.StartTC != "" {
						ui.Text(c.StartTC).Style(MonoMetricStyle(9.5, DarkHUD.TextPrimary))
					}
				})
			}

			// Subclip / Marker count badges (top-right of thumbnail)
			if it.SubclipCount > 0 || it.MarkerCount > 0 {
				ui.Row().
					Style(
						s.Position(s.Absolute), s.Right(7), s.Top(7), s.Gap(4),
					).Children(func() {
					if it.SubclipCount > 0 {
						ui.Box().Style(s.Padding(2, 5), s.Radius(4), s.Background(DarkHUD.SurfaceObsidian)).Children(func() {
							ui.Text(fmt.Sprintf("I/O %d", it.SubclipCount)).Style(MonoMetricStyle(9.5, DarkHUD.AccentGreen))
						})
					}
					if it.MarkerCount > 0 {
						ui.Box().Style(s.Padding(2, 5), s.Radius(4), s.Background(DarkHUD.SurfaceObsidian)).Children(func() {
							ui.Text(fmt.Sprintf("M %d", it.MarkerCount)).Style(MonoMetricStyle(9.5, DarkHUD.AccentCyan))
						})
					}
				})
			}

			// Rejected dim overlay
			if c.Rejected {
				ui.Box().
					Label("Cull Rejected Overlay " + c.ID).
					Style(
						s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
						s.Background(s.RGBA(0, 0, 0, 0.58)),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
					ui.Box().Style(
						s.Padding(3, 8), s.Radius(5),
						s.BorderWidth(1), s.BorderColor(DarkHUD.AccentRed),
						s.Background(DarkHUD.AccentRed.Alpha(0.22)),
					).Children(func() {
						ui.Text("REJECTED").Style(MonoMetricStyle(10, DarkHUD.AccentRed), s.FontWeight(s.Bold))
					})
				})
			}
		})

		// Metadata body
		ui.Column().
			Style(s.Grow(1), s.MinWidth(0), s.Padding(10, 12), s.Gap(7)).
			Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Text(name).Style(
						s.Grow(1), s.MinWidth(0),
						s.FontSize(12.5), s.FontWeight(s.Semibold),
						s.SingleLine(true), s.Ellipsis("…"),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.ButtonBase().
						Label("Open Clip In Studio " + c.ID).
						OnClick(func() {
							onSelect()
							if onOpen != nil {
								onOpen()
							}
						}).
						Style(studio.PillBtnStyle(colors, nil), s.Height(22), s.Padding(0, 7)).
						Children(func() { ui.Text("Open").Style(s.FontSize(10.5), s.FontWeight(s.Medium)) })
				})

				// Technical spec chips
				if len(specs) > 0 {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
						for _, chip := range specs {
							ui.Box().
								Style(
									s.Height(19), s.Padding(0, 6), s.Radius(4),
									s.Align(s.Center),
									s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
								).Children(func() {
								ui.Text(chip).Style(s.Dynamic(func() s.Attr {
									return MonoMetricStyle(10, colors().TextSecondary)
								}))
							})
						}
					})
				}

				// Interactive star rating row + assigned LUT hint
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
						for star := 1; star <= 5; star++ {
							stVal := star
							filled := c.Rating >= stVal
							ui.ButtonBase().
								Label(fmt.Sprintf("Rate %s %d", c.ID, stVal)).
								OnClick(func() {
									if c.Rating == stVal {
										onRate(0)
									} else {
										onRate(stVal)
									}
								}).
								Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
								Children(func() {
									glyph := "☆"
									if filled {
										glyph = "★"
									}
									ui.Text(glyph).Style(
										s.FontSize(12),
										s.Dynamic(func() s.Attr {
											if filled {
												return s.TextColor(DarkHUD.AccentAmber)
											}
											return s.TextColor(colors().TextMuted)
										}),
									)
								})
						}
					})

					if c.AssignedLUT != "" {
						ui.Text("LUT: " + path.Base(c.AssignedLUT)).Style(
							MonoMetricStyle(9.5, DarkHUD.AccentCyan),
							s.MaxWidth(120), s.Ellipsis("…"),
						)
					}
				})
			})
	})
}
