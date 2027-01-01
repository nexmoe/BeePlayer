package review

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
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

// CullWorkspaceChrome configures optional host window integration (such as WelcomeWindow's
// macOS traffic-light safe insets, drag region, Cinema back button, and UI-thread poster)
// so the Studio Culling Workbench always renders ONE unified 46px Top Command Bar.
type CullWorkspaceChrome struct {
	TitleBar             ui.Reader[ui.TitleBar]
	OnBackToCinema       func()
	BackLabel            string
	DragWindow           bool
	PostUI               func(func())
	ShowWindowControls   bool
	WindowControlActions studio.WindowControlActions
}

// CullWorkspaceState holds all reactive navigation, filter, selection, inspector, and popover state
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
	OnlyWithMarkers *ui.Signal[bool]
	CodecFilter     *ui.Signal[string]
	MinFPSFilter    *ui.Signal[float64]
	SearchQuery     *ui.Signal[string]
	Density         *ui.Signal[CullViewDensity]

	InspectorOpen   *ui.Signal[bool]
	InspectorNotes  *ui.Signal[string]
	InspectorLUTPop *ui.Signal[bool]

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
		OnlyWithMarkers: ui.NewSignal(false),
		CodecFilter:     ui.NewSignal(""),
		MinFPSFilter:    ui.NewSignal(0.0),
		SearchQuery:     ui.NewSignal(""),
		Density:         ui.NewSignal(CullViewGrid),
		InspectorOpen:   ui.NewSignal(true),
		InspectorNotes:  ui.NewSignal(""),
		InspectorLUTPop: ui.NewSignal(false),
		BatchLUTOpen:    ui.NewSignal(false),
		BatchExportOpen: ui.NewSignal(false),
	}
}

// CullFilterParams bundles pure filtering criteria for unit-testable clip filtering.
type CullFilterParams struct {
	MinRating       int
	ColorLabel      string
	RejectedMode    CullRejectedMode
	OnlyWithMarkers bool
	Codec           string
	MinFPS          float64
	Query           string
}

// FilterCullEntries filters directory entries & clips according to culling toolbar criteria.
// Directories are preserved when no clip-only filter is narrowing the view.
func FilterCullEntries(entries []CullEntry, f CullFilterParams) []CullEntry {
	q := strings.ToLower(strings.TrimSpace(f.Query))
	codecQ := strings.ToLower(strings.TrimSpace(f.Codec))
	hasClipFilter := f.MinRating > 0 || f.ColorLabel != "" || f.RejectedMode == CullOnlyRejected || f.OnlyWithMarkers || codecQ != "" || f.MinFPS > 0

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
		if f.OnlyWithMarkers && it.MarkerCount <= 0 {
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

	if c.TechMeta.BitDepth > 0 && c.TechMeta.ChromaSubsampling != "" {
		chips = append(chips, fmt.Sprintf("%d-bit %s", c.TechMeta.BitDepth, c.TechMeta.ChromaSubsampling))
	} else if c.TechMeta.BitDepth > 0 {
		chips = append(chips, fmt.Sprintf("%d-bit", c.TechMeta.BitDepth))
	}

	if c.TechMeta.ColorTransfer != "" {
		chips = append(chips, c.TechMeta.ColorTransfer)
	}

	if c.TechMeta.AudioChannels > 0 {
		chips = append(chips, fmt.Sprintf("%dch", c.TechMeta.AudioChannels))
	}
	return chips
}

func formatClipSpecStrip(c store.Clip) string {
	var parts []string
	if c.TechMeta.Codec != "" {
		parts = append(parts, c.TechMeta.Codec)
	}
	parts = append(parts, FormatClipSpecChips(c)...)
	return strings.Join(parts, " · ")
}

func formatFileSize(n int64) string {
	if n <= 0 {
		return "—"
	}
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
	)
	f := float64(n)
	switch {
	case f >= gb:
		return fmt.Sprintf("%.2f GB", f/gb)
	case f >= mb:
		return fmt.Sprintf("%.1f MB", f/mb)
	case f >= kb:
		return fmt.Sprintf("%.0f KB", f/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func mathAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func normalizeCullDir(dir string) string {
	d := strings.TrimSpace(dir)
	if d == "" || d == "/" {
		return "/"
	}
	return strings.TrimRight(d, "/")
}

func (st *CullWorkspaceState) ensureSignals() {
	if st.OnlyWithMarkers == nil {
		st.OnlyWithMarkers = ui.NewSignal(false)
	}
	if st.InspectorOpen == nil {
		st.InspectorOpen = ui.NewSignal(true)
	}
	if st.InspectorNotes == nil {
		st.InspectorNotes = ui.NewSignal("")
	}
	if st.InspectorLUTPop == nil {
		st.InspectorLUTPop = ui.NewSignal(false)
	}
}

func (st *CullWorkspaceState) selectClip(id string) {
	st.FocusedClipID.Set(id)
	if id == "" {
		st.SelectedClipIDs.Set(nil)
		if st.InspectorNotes != nil {
			st.InspectorNotes.Set("")
		}
		return
	}
	st.SelectedClipIDs.Set([]string{id})
	if st.InspectorNotes != nil {
		for _, e := range st.Entries.Peek() {
			if e.Clip.ID == id {
				st.InspectorNotes.Set(e.Clip.Notes)
				break
			}
		}
	}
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
		if ch.Notes != nil {
			entries[i].Clip.Notes = *ch.Notes
		}
	}
	st.Entries.Set(entries)
}

func (st *CullWorkspaceState) filterParamsPeek() CullFilterParams {
	onlyM := false
	if st.OnlyWithMarkers != nil {
		onlyM = st.OnlyWithMarkers.Peek()
	}
	return CullFilterParams{
		MinRating:       st.MinRating.Peek(),
		ColorLabel:      st.ColorFilter.Peek(),
		RejectedMode:    st.RejectedMode.Peek(),
		OnlyWithMarkers: onlyM,
		Codec:           st.CodecFilter.Peek(),
		MinFPS:          st.MinFPSFilter.Peek(),
		Query:           st.SearchQuery.Peek(),
	}
}

func (st *CullWorkspaceState) filterParamsTracked() CullFilterParams {
	onlyM := false
	if st.OnlyWithMarkers != nil {
		onlyM = st.OnlyWithMarkers.Get()
	}
	return CullFilterParams{
		MinRating:       st.MinRating.Get(),
		ColorLabel:      st.ColorFilter.Get(),
		RejectedMode:    st.RejectedMode.Get(),
		OnlyWithMarkers: onlyM,
		Codec:           st.CodecFilter.Get(),
		MinFPS:          st.MinFPSFilter.Get(),
		Query:           st.SearchQuery.Get(),
	}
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

	visible := FilterCullEntries(st.Entries.Peek(), st.filterParamsPeek())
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
		st.selectClip(clips[idx].Clip.ID)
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

// RenderCullWorkspace renders BeePlayer's Studio Culling Workbench in calibrated
// Color-Neutral Dark Room chrome (strictly free of TMDB posters/movies).
func RenderCullWorkspace(st *CullWorkspaceState, host CullHost, _ func() studio.Colors) {
	RenderCullWorkspaceWithChrome(st, host, CullWorkspaceChrome{})
}

// RenderCullWorkspaceWithChrome renders the complete 3-Pane DaVinci Resolve / Silverstack
// Dark-Room Culling Workbench with a single unified 46px Top Command Bar, Left Sources &
// Smart Bins Rail (212px), Center Responsive Media Pool, Right Technical Inspector Drawer (264px),
// and live CullChangeNotifier async refresh for background FFmpeg thumbnails & probe updates.
func RenderCullWorkspaceWithChrome(st *CullWorkspaceState, host CullHost, chrome CullWorkspaceChrome) {
	if st == nil {
		st = NewCullWorkspaceState()
	}
	st.ensureSignals()

	// Subscribe to live background thumbnail / probe updates if host implements CullChangeNotifier.
	if notifier, ok := host.(CullChangeNotifier); ok {
		var closed atomic.Bool
		unsub := notifier.SubscribeChanges(func(sourceID, dir string) {
			if closed.Load() {
				return
			}
			dispatch := chrome.PostUI
			if dispatch == nil {
				dispatch = func(fn func()) { fn() }
			}
			dispatch(func() {
				if closed.Load() {
					return
				}
				if st.ActiveSourceID.Peek() != sourceID || normalizeCullDir(st.CurrentDir.Peek()) != normalizeCullDir(dir) {
					return
				}
				if entries, err := host.ListDirectory(context.Background(), sourceID, dir); err == nil {
					st.Entries.Set(entries)
				}
			})
		})
		ui.OnCleanup(func() {
			closed.Store(true)
			if unsub != nil {
				unsub()
			}
		})
	}

	loadDir := func(sourceID, dirPath string) {
		st.ActiveSourceID.Set(sourceID)
		st.CurrentDir.Set(dirPath)
		st.selectClip("")
		if host == nil {
			return
		}
		entries, err := host.ListDirectory(context.Background(), sourceID, dirPath)
		if err == nil {
			st.Entries.Set(entries)
		}
	}

	commitClipChanges := func(ids []string, ch store.ClipChanges) {
		if len(ids) == 0 {
			return
		}
		st.applyLocalChanges(ids, ch)
		if host != nil {
			_ = host.UpdateClips(context.Background(), ids, ch)
		}
	}

	buildExportBundle := func() export.ExportBundle {
		visible := FilterCullEntries(st.Entries.Peek(), st.filterParamsPeek())
		sel := st.SelectedClipIDs.Peek()
		bundle := export.ExportBundle{
			Title:  i18n.T("review.cull.selects"),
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

	// Always wrap in calibrated Color-Neutral Dark Room theme so native inputs & scrollbars
	// stay strictly neutral dark regardless of macOS Light/Dark appearance.
	ui.Themed(ReviewDarkTheme).
		Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
		Children(func() {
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
					s.Background(DarkHUD.CanvasBase),
					s.TextColor(DarkHUD.TextPrimary),
				)

			root.Children(func() {
				// 1. Single Unified 46px Top Command Bar
				renderCullCommandBar(st, host, chrome, loadDir, commitClipChanges, buildExportBundle)

				// 2. True 3-Pane Master Layout below the 46px Command Bar
				ui.Row().
					Label("Cull Master Layout").
					Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
					Children(func() {
						// Left Pane (212px): Sources & Smart Bins Sidebar
						renderCullSourcesSidebar(st, loadDir)

						// Center Pane (flexible): Responsive Media Pool Canvas
						renderCullMediaPool(st, host, loadDir, commitClipChanges)

						// Right Pane (264px): Technical Clip Inspector Drawer
						renderCullInspectorDrawer(st, host, commitClipChanges)
					})
			})
		})
}

func renderCullCommandBar(
	st *CullWorkspaceState,
	host CullHost,
	chrome CullWorkspaceChrome,
	loadDir func(sourceID, dirPath string),
	commitClipChanges func(ids []string, ch store.ClipChanges),
	buildExportBundle func() export.ExportBundle,
) {
	header := ui.Row().
		Label("Studio Workbench Header").
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.NoShrink(true),
			s.Background(DarkHUD.ToolbarBg),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(DarkHUD.BorderHairline),
			s.Dynamic(func() s.Attr {
				padL := float32(12)
				padR := float32(12)
				h := float32(46)
				if chrome.TitleBar != nil {
					tb := chrome.TitleBar.Get()
					if tb.Height > h {
						h = tb.Height
					}
					if tb.Left > 0 {
						padL = tb.Left + 10
					}
					if tb.Right > 0 {
						padR = tb.Right + 10
					}
				}
				return s.Of(s.Height(h), s.Padding(0, padR, 0, padL))
			}),
		)
	if chrome.DragWindow {
		header.DragWindow()
	}

	header.Children(func() {
		// Left: Back ghost button + STUDIO emblem + Interactive Directory Breadcrumbs
		ui.Row().Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0), s.Shrink(1)).Children(func() {
			if chrome.OnBackToCinema != nil {
				backLbl := chrome.BackLabel
				if backLbl == "" {
					backLbl = revT("review.mode.returnCinema", "Back")
				}
				ui.ButtonBase().
					Label("Switch to Cinema Mode").
					Tooltip(backLbl).
					OnClick(chrome.OnBackToCinema).
					Style(
						HUDNeutralPillStyle(false),
						s.Height(26),
						s.Padding(0, 7),
						s.Gap(4),
						s.NoShrink(true),
					).Children(func() {
					revIconInherit("chevron-left", 13)
					ui.Text(backLbl).Role(ui.RoleNone).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
				})
				toolbarDivider()
			}

			// Compact STUDIO emblem
			ui.Row().
				Label("Studio Workbench Title").
				Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).
				Children(func() {
					ui.Box().Style(s.Width(5.5), s.Height(5.5), s.Radius(3), s.Background(DarkHUD.AccentAmber))
					ui.Text("STUDIO").Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary), s.FontWeight(s.Bold), s.LetterSpacing(0.8))
				})

			// Interactive Directory Breadcrumbs
			ui.Row().
				Label("Cull Breadcrumbs").
				Style(s.Align(s.Center), s.Gap(2), s.MinWidth(0), s.Shrink(1), s.Overflow(s.Clip)).
				Children(func() {
					ui.Dynamic(func() {
						curDir := st.CurrentDir.Get()
						srcID := st.ActiveSourceID.Get()
						parts := strings.Split(strings.Trim(curDir, "/"), "/")
						ui.ButtonBase().
							Label("Breadcrumb Root").
							OnClick(func() { loadDir(srcID, "/") }).
							Style(s.Height(22), s.Padding(0, 5), s.Radius(4), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(DarkHUD.ControlHover))).
							Children(func() {
								ui.Text("/").Style(MonoMetricStyle(11, DarkHUD.TextMuted))
							})
						acc := ""
						for _, part := range parts {
							if part == "" {
								continue
							}
							acc += "/" + part
							target := acc
							revIcon("chevron-right", 10, DarkHUD.TextMuted)
							ui.ButtonBase().
								Label("Breadcrumb "+part).
								OnClick(func() { loadDir(srcID, target) }).
								Style(s.Height(22), s.Padding(0, 5), s.Radius(4), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(DarkHUD.ControlHover))).
								Children(func() {
									ui.Text(part).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(DarkHUD.TextSecondary), s.SingleLine(true), s.MaxWidth(110), s.Ellipsis("…"))
								})
						}
					})
				})
		})

		// Center: Recessed Search + Inline Rating Pills + Color Dots + Rejected Filter
		ui.Row().
			Label("Cull Filter Toolbar").
			Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).
			Children(func() {
				// Compact Home-style borderless capsule Search input
				ui.TextInput(st.SearchQuery).
					Search().
					Placeholder(revT("review.cull.filter", "Filter clips…")).
					Label("Cull Search Input").
					Style(
						s.Width(156),
						s.Height(26),
						s.Padding(3, 10),
						s.Radius(13),
						s.BorderWidth(0),
						s.Background(DarkHUD.WellBg),
						s.Hover(s.Background(DarkHUD.ControlHover)),
						s.Focused(s.Background(DarkHUD.WellFocusBg)),
						s.FontSize(11.5),
						s.TextColor(DarkHUD.TextPrimary),
					)

				// Inline Rating filter strip (All / ★1+..★5+)
				ui.Row().
					Style(
						s.Height(26),
						s.Padding(2),
						s.Radius(6),
						s.Background(DarkHUD.WellBg),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.BorderHairline),
						s.Align(s.Center),
						s.Gap(1),
					).Children(func() {
					for r := 0; r <= 5; r++ {
						rating := r
						ariaLbl := "All"
						if rating > 0 {
							ariaLbl = fmt.Sprintf("★%d+", rating)
						}
						ui.ButtonBase().
							Label("Cull Rating Filter " + ariaLbl).
							OnClick(func() { st.MinRating.Set(rating) }).
							Style(s.Dynamic(func() s.Attr {
								return s.Of(HUDNeutralPillStyle(st.MinRating.Get() == rating), s.Height(20), s.Padding(0, 5), s.Radius(4), s.Gap(2))
							})).Children(func() {
							if rating == 0 {
								ui.Text(i18n.T("common.all")).Style(MonoMetricStyle(10, DarkHUD.TextSecondary))
							} else {
								revIcon("star-filled", 9.5, DarkHUD.AccentAmber)
								ui.Text(fmt.Sprintf("%d+", rating)).Style(MonoMetricStyle(10, DarkHUD.TextPrimary))
							}
						})
					}
				})

				// 5 crisp 12px color filter dots
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					for _, cName := range ProColorLabels {
						col := cName
						ui.ButtonBase().
							Label("Cull Color Filter "+col).
							Tooltip(revT("review.cull."+col, col)).
							OnClick(func() {
								if st.ColorFilter.Peek() == col {
									st.ColorFilter.Set("")
								} else {
									st.ColorFilter.Set(col)
								}
							}).
							Style(
								s.Width(12), s.Height(12), s.Radius(6),
								s.Background(ColorLabelColor(col)),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									if st.ColorFilter.Get() == col {
										return s.Of(s.BorderWidth(2), s.BorderColor(s.Hex("#FFFFFF")), s.Opacity(1))
									}
									return s.Of(s.Opacity(0.58), s.Hover(s.Opacity(1)))
								}),
							)
					}
				})

				// Compact Rejected segmented filter toggle (Hide / All / Only)
				ui.Row().
					Style(
						s.Height(26),
						s.Padding(2),
						s.Radius(6),
						s.Background(DarkHUD.WellBg),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.BorderHairline),
						s.Align(s.Center),
						s.Gap(1),
					).Children(func() {
					rejModes := []struct {
						mode    CullRejectedMode
						tip     string
						ariaLbl string
						short   string
					}{
						{CullHideRejected, i18n.T("review.cull.hideRejected"), "Hide Rej", i18n.T("review.cull.hide")},
						{CullShowAll, i18n.T("common.all"), "Show All", i18n.T("common.all")},
						{CullOnlyRejected, i18n.T("review.cull.onlyRejected"), "Only Rej", i18n.T("review.cull.rejectShort")},
					}
					for _, rm := range rejModes {
						m := rm
						ui.ButtonBase().
							Label("Cull Rejected " + m.ariaLbl).
							Tooltip(m.tip).
							OnClick(func() { st.RejectedMode.Set(m.mode) }).
							Style(s.Dynamic(func() s.Attr {
								active := st.RejectedMode.Get() == m.mode
								if active && m.mode == CullOnlyRejected {
									return s.Of(HUDPillStyle(true, DarkHUD.AccentRed), s.Height(20), s.Padding(0, 6), s.Radius(4))
								}
								return s.Of(HUDNeutralPillStyle(active), s.Height(20), s.Padding(0, 6), s.Radius(4))
							})).Children(func() {
							ui.Text(m.short).Style(s.FontSize(10.5), s.FontWeight(s.Medium))
						})
					}
				})
			})

		// Right: Segmented Grid/Filmstrip toggle + Assign LUT + Export NLE + Inspector Toggle
		ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
			// Segmented Grid / Filmstrip icon toggle
			ui.Row().
				Style(
					s.Height(26),
					s.Padding(2),
					s.Radius(6),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Align(s.Center),
					s.Gap(1),
				).Children(func() {
				ui.ButtonBase().
					Label("Cull View Grid").
					Tooltip(revT("review.cull.grid", "Grid")).
					OnClick(func() { st.Density.Set(CullViewGrid) }).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(HUDNeutralPillStyle(st.Density.Get() == CullViewGrid), s.Height(20), s.Width(24), s.Padding(0), s.Radius(4))
					})).Children(func() { revIconInherit("grid", 13) })

				ui.ButtonBase().
					Label("Cull View Filmstrip").
					Tooltip(revT("review.cull.filmstrip", "Filmstrip")).
					OnClick(func() { st.Density.Set(CullViewFilmstrip) }).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(HUDNeutralPillStyle(st.Density.Get() == CullViewFilmstrip), s.Height(20), s.Width(24), s.Padding(0), s.Radius(4))
					})).Children(func() { revIconInherit("filmstrip", 13) })
			})

			// Batch Assign LUT secondary button + popover
			lutBtn := ui.ButtonBase().
				Label("Batch Assign LUT").
				Tooltip(revT("review.lut.title", "LUT library")).
				OnClick(func() { st.BatchLUTOpen.Set(!st.BatchLUTOpen.Peek()) }).
				Style(HUDPillStyle(false, s.Color{}), s.Height(26), s.Padding(0, 8), s.Gap(5)).
				Children(func() {
					revIconInherit("lut-cube", 13)
					ui.Text("LUT").Style(s.FontSize(11), s.FontWeight(s.Medium))
				})

			ui.PopoverBase(lutBtn, st.BatchLUTOpen, func(panel ui.Element) {
				styleHUDPopoverPanel(panel.Label("Batch Assign LUT Popover"), 254)
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text(i18n.T("review.cull.assign")).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted))
					if host != nil {
						for _, entry := range host.ListLUTs() {
							e := entry
							ui.ButtonBase().
								Label("Batch LUT "+e.Name).
								OnClick(func() {
									ids := st.targetClipIDs()
									if len(ids) > 0 {
										p := e.Path
										commitClipChanges(ids, store.ClipChanges{AssignedLUT: &p})
									}
									st.BatchLUTOpen.Set(false)
								}).
								Style(s.Width(s.Fill), s.Padding(5, 8), s.Radius(5), s.Align(s.Start), s.Hover(s.Background(DarkHUD.ControlHover)), s.Cursor(s.CursorPointer)).
								Children(func() {
									ui.Text(e.Name).Style(s.FontSize(11.5), s.TextColor(DarkHUD.TextPrimary), s.SingleLine(true), s.Ellipsis("…"))
								})
						}
					}
				})
			}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6, EdgeMargin: 8})

			// Batch Export NLE crisp Precision Blue primary button + popover
			exportBtn := ui.ButtonBase().
				Label("Batch Export NLE").
				Tooltip(revT("review.export.title", "Export review")).
				OnClick(func() { st.BatchExportOpen.Set(!st.BatchExportOpen.Peek()) }).
				Style(
					s.Height(26),
					s.Padding(0, 9),
					s.Radius(6),
					s.Background(DarkHUD.AccentBrand),
					s.Hover(s.Background(s.Hex("#2563EB"))),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(5),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
				).Children(func() {
				revIcon("export", 13, s.Hex("#FFFFFF"))
				ui.Text(i18n.T("review.cull.export")).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
			})

			renderExportMenuPopover(exportBtn, st.BatchExportOpen, func(format ExportFormat) {
				if host != nil {
					_ = host.ExportBundle(context.Background(), format, buildExportBundle())
				}
			})

			// Inspector Drawer toggle icon button
			ui.ButtonBase().
				Label("Toggle Cull Inspector").
				Tooltip(revT("review.hud.inspector", "Clip details")).
				OnClick(func() { st.InspectorOpen.Set(!st.InspectorOpen.Peek()) }).
				Style(s.Dynamic(func() s.Attr {
					return s.Of(HUDNeutralPillStyle(st.InspectorOpen.Get()), s.Height(26), s.Width(26), s.Padding(0))
				})).Children(func() { revIconInherit("inspector", 14) })

			if chrome.ShowWindowControls {
				toolbarDivider()
				studio.WindowControls(studio.WindowControlsOptions{
					Actions:    chrome.WindowControlActions,
					Variant:    studio.WindowControlsCinema,
					ButtonSize: 26,
					Radius:     6,
					IconSize:   11.5,
					Gap:        3,
					ForceShow:  true,
				})
			}
		})
	})
}

func renderCullSourcesSidebar(st *CullWorkspaceState, loadDir func(sourceID, dirPath string)) {
	ui.ScrollView().
		Label("Cull Sources Sidebar").
		Style(
			s.Width(212),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.NoShrink(true),
			s.Background(DarkHUD.RailBg),
			s.BorderWidth(0, 1, 0, 0),
			s.BorderColor(DarkHUD.BorderHairline),
			s.Padding(12, 10),
		).Children(func() {
		ui.Column().
			Label("Cull Source Navigation").
			Style(s.Width(s.Fill), s.Gap(16)).
			Children(func() {
				// Dynamic Local & Network/VFS sources sections
				ui.Dynamic(func() {
					sources := st.Sources.Get()
					activeID := st.ActiveSourceID.Get()

					var localSrcs, remoteSrcs []CullSourceItem
					for _, src := range sources {
						if src.Kind == vfs.SourceLocal {
							localSrcs = append(localSrcs, src)
						} else {
							remoteSrcs = append(remoteSrcs, src)
						}
					}

					if len(localSrcs) > 0 {
						cullSidebarSection(strings.ToUpper(revT("review.cull.local", "Local & Volumes")), func() {
							for _, src := range localSrcs {
								sr := src
								cullSourceRow(sr, activeID == sr.ID, func() {
									rootPath := sr.RootPath
									if rootPath == "" {
										rootPath = "/"
									}
									loadDir(sr.ID, rootPath)
								})
							}
						})
					}

					if len(remoteSrcs) > 0 {
						cullSidebarSection("NETWORK / VFS", func() {
							for _, src := range remoteSrcs {
								sr := src
								cullSourceRow(sr, activeID == sr.ID, func() {
									rootPath := sr.RootPath
									if rootPath == "" {
										rootPath = "/"
									}
									loadDir(sr.ID, rootPath)
								})
							}
						})
					}
				})

				// Smart Bins section with live counts
				cullSidebarSection("SMART BINS", func() {
					ui.Dynamic(func() {
						entries := st.Entries.Get()
						var totalClips, selectsCount, markersCount, rejectedCount int
						for _, it := range entries {
							if it.Entry.IsDir {
								continue
							}
							totalClips++
							if it.Clip.Rejected {
								rejectedCount++
							} else if it.Clip.Rating >= 3 {
								selectsCount++
							}
							if it.MarkerCount > 0 {
								markersCount++
							}
						}

						minR := st.MinRating.Get()
						rejMode := st.RejectedMode.Get()
						onlyM := st.OnlyWithMarkers.Get()

						allActive := minR == 0 && !onlyM && rejMode != CullOnlyRejected
						selectsActive := minR >= 3 && !onlyM && rejMode == CullHideRejected
						markersActive := onlyM
						rejActive := rejMode == CullOnlyRejected && !onlyM

						smartBinRow("Smart Bin All", "layers", "All Clips", totalClips, allActive, DarkHUD.TextSecondary, func() {
							st.MinRating.Set(0)
							st.ColorFilter.Set("")
							st.OnlyWithMarkers.Set(false)
							st.RejectedMode.Set(CullHideRejected)
						})
						smartBinRow("Smart Bin Selects", "star-filled", "Selects (3+)", selectsCount, selectsActive, DarkHUD.AccentAmber, func() {
							st.MinRating.Set(3)
							st.OnlyWithMarkers.Set(false)
							st.RejectedMode.Set(CullHideRejected)
						})
						smartBinRow("Smart Bin Markers", "marker", "Has Markers", markersCount, markersActive, DarkHUD.AccentBrand, func() {
							st.MinRating.Set(0)
							st.OnlyWithMarkers.Set(true)
							st.RejectedMode.Set(CullShowAll)
						})
						smartBinRow("Smart Bin Rejected", "reject", revT("review.cull.reject", "Rejected"), rejectedCount, rejActive, DarkHUD.AccentRed, func() {
							st.MinRating.Set(0)
							st.OnlyWithMarkers.Set(false)
							st.RejectedMode.Set(CullOnlyRejected)
						})
					})
				})
			})
	})
}

func cullSidebarSection(title string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Text(title).Style(
			s.Padding(0, 6),
			s.FontSize(9.5),
			s.FontWeight(s.Bold),
			s.LetterSpacing(0.8),
			s.TextColor(DarkHUD.TextMuted),
		)
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(body)
	})
}

func cullSourceIconName(sr CullSourceItem) string {
	b := strings.ToUpper(strings.TrimSpace(sr.Badge))
	n := strings.ToLower(sr.Name)
	if sr.Kind == vfs.SourceLocal {
		if b == "SD" || b == "CF" || strings.Contains(n, "card") || strings.Contains(n, "sd") {
			return "sd-card"
		}
		if strings.Contains(n, "downloads") || strings.Contains(n, "desktop") || strings.Contains(n, "home") || strings.Contains(n, "movies") {
			return "folder"
		}
		return "drive"
	}
	return "server"
}

func cullSourceRow(sr CullSourceItem, active bool, onClick func()) {
	ui.ButtonBase().
		Label("Cull Source "+sr.Name).
		OnClick(onClick).
		Style(
			s.Width(s.Fill),
			s.Height(28),
			s.Padding(0, 8),
			s.Radius(6),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(7),
			s.BorderWidth(1),
			s.Cursor(s.CursorPointer),
			ui.Animate(ControlTransition),
			s.Dynamic(func() s.Attr {
				if active {
					return s.Of(
						s.Background(DarkHUD.ControlActive),
						s.BorderColor(DarkHUD.BorderStrong),
						s.TextColor(s.Hex("#FFFFFF")),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.BorderColor(s.Transparent),
					s.TextColor(DarkHUD.TextSecondary),
					s.Hover(s.Background(DarkHUD.ControlHover), s.TextColor(DarkHUD.TextPrimary)),
				)
			}),
		).Children(func() {
		if !studio.RenderPluginIcon(sr.Icon, "Cull "+sr.ID, 16, 4) {
			revIconInherit(cullSourceIconName(sr), 14)
		}
		ui.Text(sr.Name).Style(
			s.Grow(1), s.MinWidth(0),
			s.FontSize(12), s.FontWeight(s.Medium),
			s.SingleLine(true), s.Ellipsis("…"),
		)
		if sr.Badge != "" {
			ui.Box().Style(
				s.Height(16), s.Padding(0, 4), s.Radius(3),
				s.Background(DarkHUD.WellBg),
				s.BorderWidth(1), s.BorderColor(DarkHUD.BorderHairline),
				s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Text(sr.Badge).Style(MonoMetricStyle(8.5, DarkHUD.TextMuted), s.FontWeight(s.Bold))
			})
		}
	})
}

func smartBinRow(ariaLabel, iconName, title string, count int, active bool, iconColor s.Color, onClick func()) {
	ui.ButtonBase().
		Label(ariaLabel).
		OnClick(onClick).
		Style(
			s.Width(s.Fill),
			s.Height(27),
			s.Padding(0, 8),
			s.Radius(6),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(7),
			s.BorderWidth(1),
			s.Cursor(s.CursorPointer),
			ui.Animate(ControlTransition),
			s.Dynamic(func() s.Attr {
				if active {
					return s.Of(
						s.Background(DarkHUD.ControlActive),
						s.BorderColor(DarkHUD.BorderStrong),
						s.TextColor(s.Hex("#FFFFFF")),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.BorderColor(s.Transparent),
					s.TextColor(DarkHUD.TextSecondary),
					s.Hover(s.Background(DarkHUD.ControlHover), s.TextColor(DarkHUD.TextPrimary)),
				)
			}),
		).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0), s.Grow(1)).Children(func() {
			revIcon(iconName, 13, iconColor)
			ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.Text(fmt.Sprintf("%d", count)).Style(MonoMetricStyle(10.5, DarkHUD.TextMuted))
	})
}

func renderCullMediaPool(
	st *CullWorkspaceState,
	host CullHost,
	loadDir func(sourceID, dirPath string),
	commitClipChanges func(ids []string, ch store.ClipChanges),
) {
	ui.ScrollView().
		Label("Cull Clips Scroll").
		Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Height(s.Fill),
			s.Background(DarkHUD.CanvasBase),
			s.Padding(14, 16, 24, 16),
		).Children(func() {
		ui.Dynamic(func() {
			filtered := FilterCullEntries(st.Entries.Get(), st.filterParamsTracked())
			density := st.Density.Get()
			selectedIDs := st.SelectedClipIDs.Get()
			focusedID := st.FocusedClipID.Get()

			if len(filtered) == 0 {
				emptystate.Render(emptystate.Config{
					Label:        "Cull Empty Card",
					Style:        s.MinHeight(s.Percent(100)),
					Illustration: emptystate.MediaIllustration(),
					Title:        revT("review.cull.noResults", "No camera clips match your filter"),
					Description:  i18n.T("review.cull.hint"),

					FillHeight: true,
				})
				return
			}

			var folders, clips []CullEntry
			for _, it := range filtered {
				if it.Entry.IsDir {
					folders = append(folders, it)
				} else {
					clips = append(clips, it)
				}
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
				// Folders Strip cleanly separated above clips
				if len(folders) > 0 {
					ui.Column().Label("Cull Folders Strip").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Text(i18n.T("review.cull.folders")).Style(
							s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
						)
						ui.Box().
							Style(
								s.Width(s.Fill),
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(184))),
								s.GapX(10),
								s.GapY(8),
								s.Align(s.Start),
							).Children(func() {
							for _, f := range folders {
								it := f
								renderCullFolderCard(it, func() {
									loadDir(st.ActiveSourceID.Peek(), it.Entry.Path)
								})
							}
						})
					})
				}

				// Responsive Clip Grid / Filmstrip
				if len(clips) > 0 {
					var container ui.Element
					if density == CullViewFilmstrip {
						container = ui.Column().
							Label("Cull Clips Container").
							Style(s.Width(s.Fill), s.Gap(8))
					} else {
						container = ui.Box().
							Label("Cull Clips Container").
							Style(
								s.Width(s.Fill),
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(248))),
								s.GapX(12),
								s.GapY(12),
								s.Align(s.Start),
							)
					}

					container.Children(func() {
						for _, item := range clips {
							it := item
							isSel := slices.Contains(selectedIDs, it.Clip.ID) || focusedID == it.Clip.ID
							renderCullClipCard(it, density, isSel, func() {
								st.selectClip(it.Clip.ID)
							}, func() {
								if host != nil {
									host.OpenInStudio(it.Clip)
								}
							}, func(rating int) {
								r := rating
								commitClipChanges([]string{it.Clip.ID}, store.ClipChanges{Rating: &r})
							})
						}
					})
				}
			})
		})
	})
}

func renderCullFolderCard(it CullEntry, onOpen func()) {
	ui.ButtonBase().
		Label("Cull Folder "+it.Entry.Name).
		OnClick(onOpen).
		Style(
			s.Width(s.Fill),
			s.Height(44),
			s.Padding(0, 12),
			s.Radius(8),
			s.BorderWidth(1),
			s.Background(DarkHUD.SurfaceElevated),
			s.BorderColor(DarkHUD.BorderHairline),
			s.Hover(s.Background(DarkHUD.SurfaceCardHov), s.BorderColor(DarkHUD.BorderSubtle)),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(9),
			s.Cursor(s.CursorPointer),
			ui.Animate(ControlTransition),
		).Children(func() {
		revIcon("folder", 16, DarkHUD.TextSecondary)
		ui.Text(it.Entry.Name).Style(
			s.Grow(1), s.MinWidth(0),
			s.FontSize(12.5), s.FontWeight(s.Medium),
			s.SingleLine(true), s.Ellipsis("…"),
			s.TextColor(DarkHUD.TextPrimary),
		)
	})
}

func renderCullClipCard(
	it CullEntry,
	density CullViewDensity,
	selected bool,
	onSelect func(),
	onOpen func(),
	onRate func(int),
) {
	c := it.Clip
	name := it.Entry.Name
	if name == "" {
		name = path.Base(c.Path)
	}
	specLine := formatClipSpecStrip(c)

	cardDir := s.Vertical
	if density == CullViewFilmstrip {
		cardDir = s.Horizontal
	}

	borderCol := DarkHUD.BorderHairline
	borderW := float32(1)
	if selected {
		borderCol = DarkHUD.AccentBrand
		borderW = 1.5
	}

	card := ui.Box().
		Label("Cull Clip Card "+c.ID).
		Style(
			s.Width(s.Fill),
			s.Direction(cardDir),
			s.Radius(8),
			s.BorderWidth(borderW),
			s.BorderColor(borderCol),
			s.Background(DarkHUD.SurfaceElevated),
			s.Hover(s.Background(DarkHUD.SurfaceCardHov)),
			s.Overflow(s.Clip),
			s.Cursor(s.CursorPointer),
			ui.Animate(ControlTransition),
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
		// Crisp thin 3px color label accent bar (only when labeled)
		if c.ColorLabel != "" {
			stripe := s.Of(s.Width(s.Fill), s.Height(3))
			if density == CullViewFilmstrip {
				stripe = s.Of(s.Width(3), s.Height(s.Fill))
			}
			ui.Box().Style(stripe, s.Background(ColorLabelColor(c.ColorLabel)), s.NoShrink(true))
		}

		// Full-bleed 16:9 thumbnail preview slot
		thumbStyle := s.Of(s.Width(s.Fill), s.Height(144))
		if density == CullViewFilmstrip {
			thumbStyle = s.Of(s.Width(160), s.Height(90), s.NoShrink(true))
		}
		ui.Box().
			Label("Cull Clip Thumb "+c.ID).
			Style(
				thumbStyle,
				s.Background(DarkHUD.WellBg),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Position(s.Relative),
				s.Overflow(s.Clip),
			).Children(func() {
			if it.Thumbnail != nil {
				ui.Image(it.Thumbnail).Style(s.Width(s.Fill), s.Height(s.Fill))
			} else {
				ui.Column().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					revIcon("film", 22, DarkHUD.TextMuted)
					codec := c.TechMeta.Codec
					if codec == "" {
						codec = "MEDIA"
					}
					ui.Text(strings.ToUpper(codec)).Style(MonoMetricStyle(9.5, DarkHUD.TextMuted), s.FontWeight(s.Bold))
				})
			}

			// Bottom micro-scrim with mono REEL · StartTC stamp
			if c.ReelName != "" || c.StartTC != "" {
				ui.Row().
					Style(
						s.Position(s.Absolute),
						s.Left(0), s.Right(0), s.Bottom(0),
						s.Padding(12, 8, 5, 8),
						s.Background(s.RGBA(0, 0, 0, 0.52)),
						s.Align(s.Center),
						s.Gap(5),
					).Children(func() {
					if c.ReelName != "" {
						ui.Text(c.ReelName).Style(MonoMetricStyle(9.5, DarkHUD.AccentAmber), s.FontWeight(s.Bold))
					}
					if c.ReelName != "" && c.StartTC != "" {
						ui.Text("·").Style(MonoMetricStyle(9.5, DarkHUD.TextMuted))
					}
					if c.StartTC != "" {
						ui.Text(c.StartTC).Style(MonoMetricStyle(9.5, DarkHUD.TextPrimary))
					}
				})
			}

			// Top-right micro badges for I/O subclips & Markers
			if it.SubclipCount > 0 || it.MarkerCount > 0 {
				ui.Row().
					Style(s.Position(s.Absolute), s.Right(6), s.Top(6), s.Gap(4)).
					Children(func() {
						if it.SubclipCount > 0 {
							ui.Box().Style(
								s.Padding(2, 5), s.Radius(4),
								s.Background(DarkHUD.SurfaceObsidian),
								s.BorderWidth(1), s.BorderColor(DarkHUD.BorderHairline),
							).Children(func() {
								ui.Text(fmt.Sprintf("I/O %d", it.SubclipCount)).Style(MonoMetricStyle(9, DarkHUD.AccentGreen))
							})
						}
						if it.MarkerCount > 0 {
							ui.Box().Style(
								s.Padding(2, 5), s.Radius(4),
								s.Background(DarkHUD.SurfaceObsidian),
								s.BorderWidth(1), s.BorderColor(DarkHUD.BorderHairline),
							).Children(func() {
								ui.Text(fmt.Sprintf("M %d", it.MarkerCount)).Style(MonoMetricStyle(9, DarkHUD.AccentAmber))
							})
						}
					})
			}

			// Rejected dim overlay + Signal Red stamp
			if c.Rejected {
				ui.Box().
					Label("Cull Rejected Overlay "+c.ID).
					Style(
						s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
						s.Background(s.RGBA(0, 0, 0, 0.62)),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
					ui.Box().Style(
						s.Padding(3, 8), s.Radius(4),
						s.BorderWidth(1), s.BorderColor(DarkHUD.AccentRed),
						s.Background(DarkHUD.AccentRed.Alpha(0.20)),
					).Children(func() {
						ui.Text(i18n.T("review.cull.rejected")).Style(MonoMetricStyle(9.5, DarkHUD.AccentRed), s.FontWeight(s.Bold), s.LetterSpacing(0.8))
					})
				})
			}
		})

		// High-density metadata footer
		ui.Column().
			Style(s.Grow(1), s.MinWidth(0), s.Padding(8, 10), s.Gap(5)).
			Children(func() {
				// Row 1: 1-line clip filename + subtle Play button
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Text(name).Style(
						s.Grow(1), s.MinWidth(0),
						s.FontSize(12), s.FontWeight(s.Semibold),
						s.SingleLine(true), s.Ellipsis("…"),
						s.TextColor(DarkHUD.TextPrimary),
					)
					ui.ButtonBase().
						Label("Open Clip In Studio "+c.ID).
						Tooltip(revT("review.mode.openStudio", "Open in Studio")).
						OnClick(func() {
							onSelect()
							if onOpen != nil {
								onOpen()
							}
						}).
						Style(
							HUDNeutralPillStyle(false),
							s.Width(22), s.Height(22), s.Padding(0), s.Radius(5),
						).Children(func() { revIconInherit("play", 11.5) })
				})

				// Row 2: Compact mono technical spec strip
				if specLine != "" {
					ui.Text(specLine).Style(
						MonoMetricStyle(10, DarkHUD.TextSecondary),
						s.Width(s.Fill),
						s.Ellipsis("…"),
					)
				}

				// Row 3: 5 crisp vector Star SVG icons + subtle LUT tag
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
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
								Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
								Children(func() {
									if filled {
										revIcon("star-filled", 11.5, DarkHUD.AccentAmber)
									} else {
										revIcon("star-outline", 11.5, DarkHUD.TextMuted)
									}
								})
						}
					})

					if c.AssignedLUT != "" {
						ui.Row().Style(s.Align(s.Center), s.Gap(3), s.MinWidth(0), s.MaxWidth(118)).Children(func() {
							revIcon("lut-cube", 10.5, DarkHUD.TextMuted)
							ui.Text(path.Base(c.AssignedLUT)).Style(
								MonoMetricStyle(9.5, DarkHUD.TextSecondary),
								s.Ellipsis("…"),
							)
						})
					}
				})
			})
	})
}

func renderCullInspectorDrawer(
	st *CullWorkspaceState,
	host CullHost,
	commitClipChanges func(ids []string, ch store.ClipChanges),
) {
	ui.Show(func() bool {
		if !st.InspectorOpen.Get() {
			return false
		}
		fid := st.FocusedClipID.Get()
		if fid == "" {
			return false
		}
		for _, e := range st.Entries.Get() {
			if !e.Entry.IsDir && e.Clip.ID == fid {
				return true
			}
		}
		return false
	}, func() {
		ui.ScrollView().
			Label("Cull Technical Inspector").
			Style(
				s.Width(264),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.NoShrink(true),
				s.Background(DarkHUD.RailBg),
				s.BorderWidth(0, 0, 0, 1),
				s.BorderColor(DarkHUD.BorderHairline),
				s.Padding(12, 12, 20, 12),
			).Children(func() {
			ui.Dynamic(func() {
				fid := st.FocusedClipID.Get()
				var entry *CullEntry
				for _, e := range st.Entries.Get() {
					if !e.Entry.IsDir && e.Clip.ID == fid {
						cp := e
						entry = &cp
						break
					}
				}
				if entry == nil {
					return
				}

				c := entry.Clip
				name := entry.Entry.Name
				if name == "" {
					name = path.Base(c.Path)
				}

				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					// Header
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(strings.ToUpper(revT("review.hud.inspector", "Clip details"))).Style(
							s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
						)
						ui.ButtonBase().
							Label("Close Cull Inspector").
							OnClick(func() { st.InspectorOpen.Set(false) }).
							Style(HUDNeutralPillStyle(false), s.Width(20), s.Height(20), s.Padding(0)).
							Children(func() { revIconInherit("x", 12) })
					})

					// 16:9 Preview Frame (240x135)
					ui.Box().
						Label("Inspector Preview Frame").
						Style(
							s.Width(s.Fill),
							s.Height(135),
							s.Radius(7),
							s.Background(DarkHUD.WellBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Position(s.Relative),
							s.Overflow(s.Clip),
						).Children(func() {
						if entry.Thumbnail != nil {
							ui.Image(entry.Thumbnail).Style(s.Width(s.Fill), s.Height(s.Fill))
						} else {
							revIcon("film", 24, DarkHUD.TextMuted)
						}
						if c.StartTC != "" {
							ui.Box().Style(
								s.Position(s.Absolute), s.Left(6), s.Bottom(6),
								s.Padding(2, 6), s.Radius(4),
								s.Background(DarkHUD.SurfaceObsidian),
							).Children(func() {
								ui.Text(c.StartTC).Style(MonoMetricStyle(9.5, DarkHUD.TextPrimary))
							})
						}
						if c.AssignedLUT != "" {
							ui.Row().Style(
								s.Position(s.Absolute), s.Right(6), s.Top(6),
								s.Padding(2, 6), s.Radius(4),
								s.Background(DarkHUD.SurfaceObsidian),
								s.Align(s.Center), s.Gap(3),
							).Children(func() {
								revIcon("lut-cube", 10, DarkHUD.AccentAmber)
								ui.Text(path.Base(c.AssignedLUT)).Style(MonoMetricStyle(9, DarkHUD.TextPrimary), s.MaxWidth(100), s.Ellipsis("…"))
							})
						}
					})

					// Clip filename + Primary Open in Studio Player CTA
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Text(name).Style(
							s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(DarkHUD.TextPrimary),
							s.SingleLine(true), s.Ellipsis("…"),
						)
						ui.ButtonBase().
							Label("Inspector Open Clip In Studio "+c.ID).
							OnClick(func() {
								if host != nil {
									host.OpenInStudio(c)
								}
							}).
							Style(
								s.Width(s.Fill),
								s.Height(30),
								s.Radius(6),
								s.Background(DarkHUD.AccentBrand),
								s.Hover(s.Background(s.Hex("#2563EB"))),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Gap(6),
								s.Cursor(s.CursorPointer),
								ui.Animate(ControlTransition),
							).Children(func() {
							revIcon("play", 13, s.Hex("#FFFFFF"))
							ui.Text(revT("review.mode.openStudio", "Open in Studio Player")).Style(
								s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")),
							)
						})
					})

					// Quick Culling Controls card: Stars + Color Swatches + Reject + Quick LUT
					ui.Column().
						Label("Inspector Culling Controls").
						Style(
							s.Width(s.Fill),
							s.Padding(9),
							s.Radius(7),
							s.Background(DarkHUD.SurfaceElevated),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Gap(8),
						).Children(func() {
						// Stars + Reject toggle
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
								for star := 1; star <= 5; star++ {
									stVal := star
									filled := c.Rating >= stVal
									ui.ButtonBase().
										Label(fmt.Sprintf("Inspector Rate %d", stVal)).
										OnClick(func() {
											next := stVal
											if c.Rating == stVal {
												next = 0
											}
											commitClipChanges([]string{c.ID}, store.ClipChanges{Rating: &next})
										}).
										Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
										Children(func() {
											if filled {
												revIcon("star-filled", 13, DarkHUD.AccentAmber)
											} else {
												revIcon("star-outline", 13, DarkHUD.TextMuted)
											}
										})
								}
							})

							ui.ButtonBase().
								Label("Inspector Toggle Reject").
								OnClick(func() {
									next := !c.Rejected
									commitClipChanges([]string{c.ID}, store.ClipChanges{Rejected: &next})
								}).
								Style(HUDPillStyle(c.Rejected, DarkHUD.AccentRed), s.Height(22), s.Padding(0, 7)).
								Children(func() {
									revIcon("reject", 11.5, func() s.Color {
										if c.Rejected {
											return DarkHUD.AccentRed
										}
										return DarkHUD.TextSecondary
									}())
									lbl := revT("review.cull.reject", "Reject")
									if c.Rejected {
										lbl = revT("review.cull.unreject", "Rejected")
									}
									ui.Text(lbl).Style(s.FontSize(10.5), s.FontWeight(s.Medium))
								})
						})

						// Color label swatches
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								for _, colName := range ProColorLabels {
									col := colName
									active := strings.EqualFold(c.ColorLabel, col)
									ui.ButtonBase().
										Label("Inspector Color "+col).
										OnClick(func() {
											next := col
											if active {
												next = ""
											}
											commitClipChanges([]string{c.ID}, store.ClipChanges{ColorLabel: &next})
										}).
										Style(
											s.Width(15), s.Height(15), s.Radius(8),
											s.Background(ColorLabelColor(col)),
											s.Cursor(s.CursorPointer),
											s.Dynamic(func() s.Attr {
												if active {
													return s.Of(s.BorderWidth(2), s.BorderColor(s.Hex("#FFFFFF")))
												}
												return s.Of(s.Opacity(0.65), s.Hover(s.Opacity(1)))
											}),
										)
								}
							})

							// Quick LUT selector popover trigger
							inspLutBtn := ui.ButtonBase().
								Label("Inspector Assign LUT").
								OnClick(func() { st.InspectorLUTPop.Set(!st.InspectorLUTPop.Peek()) }).
								Style(HUDPillStyle(c.AssignedLUT != "", s.Color{}), s.Height(22), s.Padding(0, 7), s.MaxWidth(104)).
								Children(func() {
									revIconInherit("lut-cube", 11)
									lbl := revT("review.lut.none", "LUT")
									if c.AssignedLUT != "" {
										lbl = path.Base(c.AssignedLUT)
									}
									ui.Text(lbl).Style(s.FontSize(10), s.SingleLine(true), s.Ellipsis("…"))
								})

							ui.PopoverBase(inspLutBtn, st.InspectorLUTPop, func(panel ui.Element) {
								styleHUDPopoverPanel(panel.Label("Inspector LUT Popover"), 220)
								ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
									ui.ButtonBase().
										Label("Inspector LUT Clear").
										OnClick(func() {
											empty := ""
											commitClipChanges([]string{c.ID}, store.ClipChanges{AssignedLUT: &empty})
											st.InspectorLUTPop.Set(false)
										}).
										Style(s.Width(s.Fill), s.Padding(5, 7), s.Radius(5), s.Align(s.Start), s.Hover(s.Background(DarkHUD.ControlHover)), s.Cursor(s.CursorPointer)).
										Children(func() {
											ui.Text(revT("review.lut.none", "No LUT")).Style(s.FontSize(11), s.TextColor(DarkHUD.TextSecondary))
										})
									if host != nil {
										for _, l := range host.ListLUTs() {
											le := l
											ui.ButtonBase().
												Label("Inspector LUT "+le.Name).
												OnClick(func() {
													p := le.Path
													commitClipChanges([]string{c.ID}, store.ClipChanges{AssignedLUT: &p})
													st.InspectorLUTPop.Set(false)
												}).
												Style(s.Width(s.Fill), s.Padding(5, 7), s.Radius(5), s.Align(s.Start), s.Hover(s.Background(DarkHUD.ControlHover)), s.Cursor(s.CursorPointer)).
												Children(func() {
													ui.Text(le.Name).Style(s.FontSize(11), s.TextColor(DarkHUD.TextPrimary), s.SingleLine(true), s.Ellipsis("…"))
												})
										}
									}
								})
							}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6, EdgeMargin: 8})
						})
					})

					// Structured 2-Column Technical Metadata Table
					ui.Column().
						Label("Inspector Tech Metadata").
						Style(
							s.Width(s.Fill),
							s.Radius(7),
							s.Background(DarkHUD.WellBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Overflow(s.Clip),
						).Children(func() {
						tm := c.TechMeta
						codecVal := tm.Codec
						resVal := "—"
						if tm.Width > 0 && tm.Height > 0 {
							resVal = fmt.Sprintf("%d×%d", tm.Width, tm.Height)
						}
						if fps := clipFPS(c); fps > 0 {
							if mathAbs(fps-float64(int(fps+0.5))) < 0.05 {
								resVal += fmt.Sprintf(" @ %.0ffps", fps)
							} else {
								resVal += fmt.Sprintf(" @ %.3ffps", fps)
							}
						}
						depthVal := "—"
						if tm.BitDepth > 0 && tm.ChromaSubsampling != "" {
							depthVal = fmt.Sprintf("%d-bit %s", tm.BitDepth, tm.ChromaSubsampling)
						} else if tm.BitDepth > 0 {
							depthVal = fmt.Sprintf("%d-bit", tm.BitDepth)
						}
						var colorParts []string
						if tm.ColorPrimaries != "" {
							colorParts = append(colorParts, tm.ColorPrimaries)
						}
						if tm.ColorTransfer != "" {
							colorParts = append(colorParts, tm.ColorTransfer)
						}
						if tm.ColorRange != "" {
							colorParts = append(colorParts, tm.ColorRange)
						}
						colorVal := strings.Join(colorParts, " / ")

						tcReel := strings.TrimSpace(c.StartTC)
						if c.ReelName != "" {
							if tcReel != "" {
								tcReel = c.ReelName + " · " + tcReel
							} else {
								tcReel = c.ReelName
							}
						}
						camVal := strings.TrimSpace(tm.CameraVendor + " " + tm.CameraModel)
						audioVal := "—"
						if tm.AudioChannels > 0 {
							audioVal = fmt.Sprintf("%dch", tm.AudioChannels)
							if tm.AudioLayout != "" {
								audioVal += " (" + tm.AudioLayout + ")"
							}
						}
						sizeVal := formatFileSize(entry.Entry.Size)
						if entry.Entry.Size == 0 && c.FileSize > 0 {
							sizeVal = formatFileSize(c.FileSize)
						}

						rows := []struct{ k, v string }{
							{i18n.T("review.cull.codec"), codecVal},
							{i18n.T("review.cull.format"), resVal},
							{i18n.T("review.cull.depth"), depthVal},
							{i18n.T("review.cull.color"), colorVal},
							{i18n.T("review.cull.reel"), tcReel},
							{revT("review.cull.camera", "Camera"), camVal},
							{i18n.T("common.audio"), audioVal},
							{i18n.T("review.cull.size"), sizeVal},
						}
						for i, row := range rows {
							val := strings.TrimSpace(row.v)
							if val == "" {
								val = "—"
							}
							bw := float32(1)
							if i == 0 {
								bw = 0
							}
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Padding(5, 8),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Gap(8),
									s.BorderWidth(bw, 0, 0, 0),
									s.BorderColor(DarkHUD.BorderHairline),
								).Children(func() {
								ui.Text(row.k).Style(s.FontSize(10.5), s.TextColor(DarkHUD.TextMuted), s.NoShrink(true))
								ui.Text(val).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary), s.TextAlign(s.End), s.Ellipsis("…"), s.MinWidth(0))
							})
						}
					})

					// Inline Clip Notes editor
					saveNotes := func() {
						notes := strings.TrimSpace(st.InspectorNotes.Peek())
						commitClipChanges([]string{c.ID}, store.ClipChanges{Notes: &notes})
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(strings.ToUpper(revT("review.markers.note", "Clip notes"))).Style(
								s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
							)
							ui.ButtonBase().
								Label("Inspector Save Notes").
								OnClick(saveNotes).
								Style(HUDNeutralPillStyle(false), s.Height(20), s.Padding(0, 6)).
								Children(func() { ui.Text(i18n.T("common.save")).Style(s.FontSize(10), s.FontWeight(s.Medium)) })
						})
						ui.TextInput(st.InspectorNotes).
							Placeholder(i18n.T("review.cull.notes")).
							OnSubmit(saveNotes).
							Label("Inspector Notes Input").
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
					})
				})
			})
		})
	})
}
