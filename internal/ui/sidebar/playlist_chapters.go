package sidebar

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// SetTVPlaylistRow lets the host navigate the existing virtualized queue.
func (c *Controller) SetTVPlaylistRow(enabled func() bool, bind func(ui.Element, func(), bool)) {
	c.tvPlaylistEnabled, c.tvPlaylistRow = enabled, bind
}

type playlistPluginCtx struct {
	tvRow       func(ui.Element, func(), bool)
	plugins     *plugin.Manager
	reg         *pluginui.SlotRegistry
	regRev      func() uint64
	onAction    func(pluginui.ActionEvent)
	menuTimeout time.Duration
}

func (c *Controller) renderPlaylistBody(panelWidth ui.Reader[float32]) {
	ui.Dynamic(func() {
		_ = c.pluginUISig.Get()
		reg, _, onAction := c.pluginUIDeps()
		var tvRow func(ui.Element, func(), bool)
		if c.tvPlaylistEnabled != nil && c.tvPlaylistEnabled() && c.IsShowingTracked(beeui.SidebarPlaylist) {
			tvRow = c.tvPlaylistRow
		}
		renderPlaylistPanel(c.core, c.cfg, c.actions, c.snap, false, c.posterLoader, &playlistPluginCtx{
			tvRow:       tvRow,
			plugins:     c.plugins,
			reg:         reg,
			regRev:      c.pluginRegRev.Get,
			onAction:    onAction,
			menuTimeout: playlistPluginMenuTimeout,
		}, panelWidth)
	})
}

// PlaylistEntry wraps a model.PlaylistItem with its original playlist index
// and a stable row key that survives insertions, removals, and metadata updates.
type PlaylistEntry struct {
	Index  int
	Item   model.PlaylistItem
	RowKey string
}

// FilterPlaylistItems returns entries matching query across title and filename,
// assigning each entry a stable filename+occurrence RowKey to prevent row remounts.
func FilterPlaylistItems(items []model.PlaylistItem, query string) []PlaylistEntry {
	q := strings.TrimSpace(strings.ToLower(query))
	out := make([]PlaylistEntry, 0, len(items))
	seen := make(map[string]int, len(items))
	for i, it := range items {
		occ := seen[it.Filename]
		seen[it.Filename] = occ + 1
		name := playlistDisplayTitle(it)
		if q == "" ||
			strings.Contains(strings.ToLower(name), q) ||
			strings.Contains(strings.ToLower(it.Title), q) ||
			strings.Contains(strings.ToLower(it.Filename), q) {
			out = append(out, PlaylistEntry{
				Index:  i,
				Item:   it,
				RowKey: fmt.Sprintf("%s#%d", it.Filename, occ),
			})
		}
	}
	return out
}

func playlistDisplayTitle(it model.PlaylistItem) string {
	if strings.TrimSpace(it.Title) != "" {
		return player.FormatEpisodeDisplayTitle(it.Title)
	}
	return playlistFilename(it)
}

func playlistFilename(it model.PlaylistItem) string {
	// The player uses stable keys for entries resolved on demand. These have
	// no user-facing filename, even when playlist metadata is hidden.
	if internalPlaylistKey(it.Filename) {
		if title := strings.TrimSpace(it.Title); title != "" {
			return player.FormatEpisodeDisplayTitle(title)
		}
		return i18n.T("common.untitled")
	}
	if it.Filename == "" {
		return i18n.T("common.untitled")
	}
	return filepath.Base(it.Filename)
}

func playlistMetadata(it model.PlaylistItem) string {
	details := make([]string, 0, 2)
	if it.Artist != "" {
		details = append(details, it.Artist)
	}
	if it.Duration > 0 {
		details = append(details, model.FormatVideoTime(it.Duration, false))
	}
	return strings.Join(details, " · ")
}

type livePlaybackMetric struct {
	state       model.PlayerState
	positionSec int     // whole seconds for stable text readouts
	ratioStep   int     // 0..400 quantized ratio for smooth bar updates
	durationSec int     // whole seconds
	position    float64 // quantized seconds
	duration    float64
}

type itemProgressState struct {
	position    float64
	duration    float64
	ratio       float64
	percent     int
	isActive    bool
	isPlaying   bool
	isWatched   bool
	hasProgress bool
}

type queueProgressSummary struct {
	total       int
	watched     int
	percent     int
	overall     float64
	hasProgress bool
	segments    []queueSegmentMetric
}

type queueSegmentMetric struct {
	ratio    float64
	active   bool
	watched  bool
	hasStart bool
}

func computeItemProgress(item model.PlaylistItem, live livePlaybackMetric) itemProgressState {
	isActive := item.IsCurrent || item.IsPlaying
	dur := item.Duration
	pos := item.Progress
	if isActive {
		if live.duration > 0 {
			dur = live.duration
		}
		if live.position > 0 {
			pos = live.position
		}
	}

	watched := false
	if isActive {
		// While actively playing, keep showing live smooth progress until explicitly
		// marked watched or at the very end (>=99%).
		watched = item.Watched || (dur > 0 && pos > 0 && pos/dur >= 0.99)
	} else {
		watched = model.IsPlaylistProgressWatched(pos, dur, item.Watched)
	}

	ratio := model.PlaylistProgressRatio(pos, dur, watched)
	hasProgress := !watched && ((isActive && dur > 0 && pos > 0) || (!isActive && pos >= 1 && ratio >= 0.01))
	pct := int(math.Round(ratio * 100))
	if hasProgress && pct == 0 {
		pct = 1
	}
	if !watched && pct >= 100 {
		pct = 99
	}

	return itemProgressState{
		position:    pos,
		duration:    dur,
		ratio:       ratio,
		percent:     pct,
		isActive:    isActive,
		isPlaying:   isActive && live.state == model.StatePlaying,
		isWatched:   watched,
		hasProgress: hasProgress,
	}
}

type queueProgressBase struct {
	total           int
	activeIndices   []int
	inactiveSum     float64
	inactiveWatched int
	inactiveHasAny  bool
	baseSegments    []queueSegmentMetric // only populated when total <= 24
}

func buildQueueProgressBase(items []model.PlaylistItem) queueProgressBase {
	total := len(items)
	if total == 0 {
		return queueProgressBase{}
	}
	base := queueProgressBase{total: total}
	if total <= 24 {
		base.baseSegments = make([]queueSegmentMetric, total)
	}
	for i, it := range items {
		if it.IsCurrent || it.IsPlaying {
			base.activeIndices = append(base.activeIndices, i)
			continue
		}
		st := computeItemProgress(it, livePlaybackMetric{})
		if st.isWatched {
			base.inactiveWatched++
			base.inactiveSum += 1
			base.inactiveHasAny = true
		} else if st.hasProgress {
			base.inactiveSum += st.ratio
			base.inactiveHasAny = true
		}
		if base.baseSegments != nil {
			base.baseSegments[i] = queueSegmentMetric{
				ratio:    st.ratio,
				active:   false,
				watched:  st.isWatched,
				hasStart: st.hasProgress,
			}
		}
	}
	return base
}

func computeQueueProgressFromBase(items []model.PlaylistItem, base queueProgressBase, live livePlaybackMetric) queueProgressSummary {
	total := base.total
	if total == 0 {
		return queueProgressSummary{}
	}
	sum := base.inactiveSum
	watchedCount := base.inactiveWatched
	hasAny := base.inactiveHasAny

	var segs []queueSegmentMetric
	if base.baseSegments != nil {
		segs = slices.Clone(base.baseSegments)
	}
	for _, idx := range base.activeIndices {
		if idx < 0 || idx >= len(items) {
			continue
		}
		st := computeItemProgress(items[idx], live)
		if st.isWatched {
			watchedCount++
			sum += 1
			hasAny = true
		} else if st.hasProgress {
			sum += st.ratio
			hasAny = true
		}
		if segs != nil {
			segs[idx] = queueSegmentMetric{
				ratio:    st.ratio,
				active:   st.isActive,
				watched:  st.isWatched,
				hasStart: st.hasProgress,
			}
		}
	}
	overall := sum / float64(total)
	if overall < 0 {
		overall = 0
	}
	if overall > 1 {
		overall = 1
	}
	pct := int(math.Round(overall * 100))
	if hasAny && pct == 0 {
		pct = 1
	}
	return queueProgressSummary{
		total:       total,
		watched:     watchedCount,
		percent:     pct,
		overall:     overall,
		hasProgress: hasAny,
		segments:    segs,
	}
}

func queueProgressSummaryEqual(a, b queueProgressSummary) bool {
	return a.total == b.total &&
		a.watched == b.watched &&
		a.percent == b.percent &&
		a.hasProgress == b.hasProgress &&
		math.Round(a.overall*1000) == math.Round(b.overall*1000) &&
		slices.Equal(a.segments, b.segments)
}

func computeQueueProgress(items []model.PlaylistItem, live livePlaybackMetric) queueProgressSummary {
	return computeQueueProgressFromBase(items, buildQueueProgressBase(items), live)
}

func activeLocalPlaylistPath(items []model.PlaylistItem, currentURL string) (string, bool) {
	for _, it := range items {
		if it.IsCurrent || it.IsPlaying {
			if p, ok := localPlaylistPath(it.Filename); ok {
				return p, true
			}
		}
	}
	if p, ok := localPlaylistPath(currentURL); ok {
		return p, true
	}
	for _, it := range items {
		if p, ok := localPlaylistPath(it.Filename); ok {
			return p, true
		}
	}
	return "", false
}

func revealPlaylistPath(actions beeui.AppActions, raw string) {
	path, ok := localPlaylistPath(raw)
	if !ok {
		return
	}
	if actions.ShowExternalFile != nil {
		actions.ShowExternalFile(path)
		return
	}
	_ = platform.NewPlatformExtras().OpenInFileManager(path)
}

var (
	playlistWatchedGreen      = s.Hex("#34D399")
	playlistProgressGradStart = s.Hex("#3B82F6")
	playlistProgressGradEnd   = s.Hex("#78B4FF")
)

// RenderPlaylistPanel renders BeePlayer's borderless dark-cinema playlist panel with
// zero-CLS reactive updates and playback progress visualizations (shared with MiniPlayerWindow).
func RenderPlaylistPanel(
	core *player.Core,
	cfg *config.Store,
	actions beeui.AppActions,
	snap *ui.Signal[player.Snapshot],
	compact bool,
) {
	renderPlaylistPanel(core, cfg, actions, snap, compact, nil, nil, nil)
}

// RenderPlaylistPanelWithPosters renders the playlist panel backed by an explicit poster loader
// so MiniPlayerWindow shares FFmpeg/thumbnail/artwork caches with the main sidebar.
func RenderPlaylistPanelWithPosters(
	core *player.Core,
	cfg *config.Store,
	actions beeui.AppActions,
	snap *ui.Signal[player.Snapshot],
	compact bool,
	posters *PlaylistPosterLoader,
) {
	renderPlaylistPanel(core, cfg, actions, snap, compact, posters, nil, nil)
}

func renderPlaylistPanel(
	core *player.Core,
	cfg *config.Store,
	actions beeui.AppActions,
	snap *ui.Signal[player.Snapshot],
	compact bool,
	posters *playlistPosterLoader,
	pctx *playlistPluginCtx,
	panelWidth ui.Reader[float32],
) {
	viewCtx := ui.Current()
	if snap == nil {
		snap = ui.NewSignalFunc(player.Snapshot{}, nil)
		if core != nil && core.Info != nil {
			snap.Set(core.Info.Snapshot())
		}
	}

	metadataKey := config.KeyPlaylistShowMetadata
	if compact {
		metadataKey = config.KeyPlaylistShowMetadataInMusicMode
	}
	metadata := ui.NewSignal(true)
	if cfg != nil {
		signal, off := config.Signal[bool](cfg, metadataKey, viewCtx.Post)
		ui.OnCleanup(off)
		metadata = signal
	}
	display := func(it model.PlaylistItem) string {
		if metadata.Get() {
			return playlistDisplayTitle(it)
		}
		return playlistFilename(it)
	}

	padX := float32(16)
	rowOuterPadX := float32(8)
	rowInnerPadX := float32(8)
	toolbarPadY := float32(12)
	toolbarCtrlH := float32(36)
	coverW, coverH := float32(84), float32(48)
	coverRadius := float32(7)
	rowRadius := float32(10)
	summaryRowH := float32(26)
	queueBarH := float32(3.5)
	if compact {
		padX = 12
		rowOuterPadX = 6
		rowInnerPadX = 6
		toolbarPadY = 8
		toolbarCtrlH = 30
		coverW, coverH = 56, 32
		coverRadius = 6
		rowRadius = 8
		summaryRowH = 22
		queueBarH = 2.5
	}

	surfaceSoftHover := s.RGBA(255, 255, 255, 0.10)
	surfaceSoftPress := s.RGBA(255, 255, 255, 0.14)
	rowHoverBg := s.RGBA(255, 255, 255, 0.05)
	rowSelectedBg := s.RGBA(255, 255, 255, 0.085)
	rowSelectedHoverBg := s.RGBA(255, 255, 255, 0.11)
	rowActiveBg := s.RGBA(255, 255, 255, 0.075)
	rowActiveHoverBg := s.RGBA(255, 255, 255, 0.11)
	coverSurfaceBg := s.RGBA(255, 255, 255, 0.065)
	footerDockBg := s.Transparent
	if !compact {
		rowActiveBg = chrome.Cinema.Accent.Alpha(0.12)
		rowActiveHoverBg = chrome.Cinema.Accent.Alpha(0.17)
		footerDockBg = s.RGBA(255, 255, 255, 0.025)
	}

	query := ui.NewSignal("")
	selectedKey := ui.NewSignal("")
	selectedKeySel := ui.NewSelector(selectedKey)
	tk := chrome.Cinema

	// Isolate structural playlist changes from 10Hz playback position ticks so
	// ui.List and inactive rows never re-evaluate or flicker during playback.
	// Snapshot().Playlist is already an immutable copy, so avoid cloning it at 10Hz.
	playlistItemsMemo := ui.NewMemoFunc(func() []model.PlaylistItem {
		return snap.Get().Playlist
	}, slices.Equal[[]model.PlaylistItem])

	currentURLMemo := ui.NewMemo(func() string {
		return snap.Get().CurrentURL
	})
	currentArtworkMemo := ui.NewMemoFunc(func() []byte {
		return snap.Get().Artwork
	}, bytes.Equal)
	currentArtworkBmp := ui.NewMemo(func() *ui.Bitmap {
		return decodeCoverBitmap(currentArtworkMemo.Get())
	})
	isAudioSessionMemo := ui.NewMemo(func() bool {
		return snap.Get().IsAudioOnly == model.MediaIsAudio
	})
	loopMemo := ui.NewMemo(func() bool {
		return snap.Get().PlaylistLoop
	})
	shuffleMemo := ui.NewMemo(func() bool {
		return snap.Get().Shuffle
	})

	// Quantized live playback state read ONLY by the active row and queue progress bar.
	liveMetricMemo := ui.NewMemo(func() livePlaybackMetric {
		sn := snap.Get()
		pos := sn.Position
		dur := sn.Duration
		if math.IsNaN(pos) || math.IsInf(pos, 0) || pos < 0 {
			pos = 0
		}
		if math.IsNaN(dur) || math.IsInf(dur, 0) || dur < 0 {
			dur = 0
		}
		ratioStep := 0
		if dur > 0 && pos > 0 {
			r := pos / dur
			if r > 1 {
				r = 1
			}
			ratioStep = int(math.Round(r * 400))
		}
		posSec := int(math.Floor(pos))
		durSec := int(math.Round(dur))
		return livePlaybackMetric{
			state:       sn.State,
			positionSec: posSec,
			ratioStep:   ratioStep,
			durationSec: durSec,
			position:    float64(posSec),
			duration:    dur,
		}
	})

	var rowCovers components.BitmapRefs
	filtered := ui.NewMemoFunc(func() []PlaylistEntry {
		items := playlistItemsMemo.Get()
		if !metadata.Get() {
			items = append([]model.PlaylistItem(nil), items...)
			for i := range items {
				if !internalPlaylistKey(items[i].Filename) {
					items[i].Title = ""
				}
			}
		}
		return FilterPlaylistItems(items, query.Get())
	}, nil)

	// Live lookup map so mounted rows reactively reflect metadata/index/progress updates
	// in-place without ever remounting covers.
	entriesByKeyMemo := ui.NewMemoFunc(func() map[string]PlaylistEntry {
		list := filtered.Get()
		m := make(map[string]PlaylistEntry, len(list))
		for _, entry := range list {
			m[entry.RowKey] = entry
		}
		return m
	}, nil)

	activeFolderTarget := ui.NewMemo(func() string {
		p, _ := activeLocalPlaylistPath(playlistItemsMemo.Get(), currentURLMemo.Get())
		return p
	})

	activeIndexMemo := ui.NewMemo(func() int {
		for i, it := range playlistItemsMemo.Get() {
			if it.IsCurrent || it.IsPlaying {
				return i
			}
		}
		return -1
	})

	queueBaseMemo := ui.NewMemoFunc(func() queueProgressBase {
		return buildQueueProgressBase(playlistItemsMemo.Get())
	}, nil)

	queueSummaryMemo := ui.NewMemoFunc(func() queueProgressSummary {
		return computeQueueProgressFromBase(playlistItemsMemo.Get(), queueBaseMemo.Get(), liveMetricMemo.Get())
	}, queueProgressSummaryEqual)

	playlistSlotMuts := ui.NewMemoFunc(func() []pluginui.SlotMutation {
		if pctx == nil || pctx.reg == nil {
			return nil
		}
		if pctx.regRev != nil {
			_ = pctx.regRev()
		}
		resolved := pctx.reg.ResolveSlot(pluginui.SlotMainSidebarPlaylistItem, nil, nil)
		out := make([]pluginui.SlotMutation, 0, len(resolved.Items)+len(resolved.SlotAugments))
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				out = append(out, *it.Mutation)
			}
		}
		out = append(out, resolved.SlotAugments...)
		return out
	}, nil)

	isNarrow := ui.NewMemo(func() bool {
		if compact || panelWidth == nil {
			return false
		}
		w := panelWidth.Get()
		return w > 0 && w < chrome.CompactBreakpoint
	})
	getPadX := func() float32 {
		if compact {
			return 12
		}
		if isNarrow.Get() {
			return 12
		}
		return padX
	}

	ui.Column().
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			ui.Show(func() bool { return len(playlistItemsMemo.Get()) == 0 }, func() {
				var emptyActions []emptystate.Action
				if actions.OpenFileDialog != nil {
					emptyActions = append(emptyActions, emptystate.Action{
						Label:   i18n.T("sidebar.addFile"),
						Primary: true,
						OnClick: func() {
							actions.OpenFileDialog(false)
						},
					})
				}
				if actions.OpenURLWindow != nil {
					emptyActions = append(emptyActions, emptystate.Action{
						Label:   i18n.T("sidebar.addURL"),
						Primary: len(emptyActions) == 0,
						OnClick: func() {
							actions.OpenURLWindow(false)
						},
					})
				}
				emptystate.Render(emptystate.Config{
					Label:        "Playlist Empty State",
					Illustration: emptystate.MediaIllustration(),
					Title:        i18n.T("sidebar.playlistEmpty"),
					Description:  i18n.T("sidebar.playlistEmptyHint"),
					Actions:      emptyActions,
					Compact:      compact,
					FillHeight:   true,
				})
			}, func() {
				// Top toolbar: matches the Transcript tab's search input + right icon button styling.
				toolbarPadBottom := float32(10)
				if compact {
					toolbarPadBottom = 8
				}
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Gap(6),
						s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							px := getPadX()
							return s.Padding(toolbarPadY, px, toolbarPadBottom, px)
						}),
					).
					Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							renderPlaylistSearchInput(
								query,
								i18n.T("sidebar.filterPlaylistPlaceholder"),
								i18n.T("sidebar.filterPlaylistLabel"),
								compact,
								nil,
							)
						})

						folder := func() {
							ui.ButtonBase().
								Label(i18n.T("sidebar.openContainingFolder")).
								Tooltip(func() string {
									target := activeFolderTarget.Get()
									if target == "" {
										return i18n.T("sidebar.openContainingFolder")
									}
									dir := filepath.Base(filepath.Dir(target))
									if dir == "" || dir == "." || dir == string(filepath.Separator) {
										return i18n.T("sidebar.openContainingFolder")
									}
									return i18n.T("sidebar.openContainingFolder") + " · " + dir
								}).
								Disabled(func() bool { return activeFolderTarget.Get() == "" }).
								Style(
									s.Width(toolbarCtrlH),
									s.Height(toolbarCtrlH),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(chrome.ControlPress),
									s.When(compact, s.Radius(15), s.BorderWidth(0), s.Pressed(s.Scale(0.94))),
									s.When(!compact, s.Radius(sidebarControlRadius), s.BorderWidth(1), s.Pressed(s.Scale(0.96), s.Background(tk.InputPressedBg))),
									s.Dynamic(func() s.Attr {
										if compact {
											if activeFolderTarget.Get() == "" {
												return s.Of(
													s.Background(s.RGBA(255, 255, 255, 0.04)),
													s.TextColor(tk.TextMuted),
												)
											}
											return s.Of(
												s.Background(s.RGBA(255, 255, 255, 0.065)),
												s.TextColor(tk.TextSecondary),
												s.Hover(s.Background(s.RGBA(255, 255, 255, 0.12)), s.TextColor(tk.TextPrimary)),
											)
										}
										if activeFolderTarget.Get() == "" {
											return s.Of(
												s.Background(tk.InputBg),
												s.BorderColor(tk.Hairline),
												s.TextColor(tk.TextMuted),
											)
										}
										return s.Of(
											s.Background(tk.InputBg),
											s.BorderColor(tk.InputBorder),
											s.TextColor(tk.TextSecondary),
											s.Hover(s.Background(tk.InputHoverBg), s.BorderColor(tk.InputHoverBorder), s.TextColor(tk.TextPrimary)),
										)
									}),
								).
								OnClick(func() {
									if target := activeFolderTarget.Peek(); target != "" {
										revealPlaylistPath(actions, target)
									}
								}).
								Children(func() {
									folderIconSize := float32(16)
									if compact {
										folderIconSize = 14
									}
									ui.Icon(chrome.Icon("folder")).Style(s.Width(folderIconSize), s.Height(folderIconSize))
								})
						}
						if core == nil {
							folder()
							return
						}
						renderPlaylistSourceSlot(core, snap, toolbarCtrlH, folder)
					})

				// Fixed-height summary & playback-mode strip (zero vertical CLS).
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Height(summaryRowH+6),
						s.NoShrink(true),
						s.Gap(6),
						s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							px := getPadX()
							return s.Padding(0, px, 6, px)
						}),
					).
					Children(func() {
						ui.Text(func() string {
							total := len(playlistItemsMemo.Get())
							q := strings.TrimSpace(query.Get())
							if q != "" {
								return i18n.Tf("sidebar.playlistPositionCount", map[string]any{
									"current": len(filtered.Get()),
									"total":   total,
								})
							}
							if idx := activeIndexMemo.Get(); idx >= 0 && total > 0 {
								return i18n.Tf("sidebar.playlistPositionCount", map[string]any{
									"current": idx + 1,
									"total":   total,
								})
							}
							return i18n.Tf("sidebar.playlistCount", map[string]any{"count": total})
						}).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(tk.TextSecondary),
							s.NoWrap(true),
							s.NoShrink(true),
						)

						if !compact {
							ui.Show(func() bool {
								if activeFolderTarget.Get() != "" {
									return true
								}
								if idx := activeIndexMemo.Get(); idx >= 0 {
									items := playlistItemsMemo.Get()
									if idx < len(items) && strings.TrimSpace(items[idx].Subtitle) != "" {
										return true
									}
								}
								return false
							}, func() {
								ui.Text(func() string {
									if idx := activeIndexMemo.Get(); idx >= 0 {
										items := playlistItemsMemo.Get()
										if idx < len(items) {
											if sub := strings.TrimSpace(items[idx].Subtitle); sub != "" {
												return "· " + sub
											}
										}
									}
									dir := filepath.Base(filepath.Dir(activeFolderTarget.Get()))
									if dir == "" || dir == "." || dir == string(filepath.Separator) {
										return ""
									}
									return "· " + dir
								}).Style(
									s.Grow(1),
									s.MinWidth(0),
									s.FontSize(11.5),
									s.SingleLine(true),
									s.TextColor(tk.TextMuted),
								)
							}, func() {
								ui.Box().Style(s.Grow(1))
							})
						} else {
							ui.Box().Style(s.Grow(1))
						}

						// Compact overall queue completion readout when playback progress exists
						// (skip redundant single-item % readout in MiniPlayer compact mode where the seek bar sits right above).
						ui.Show(func() bool {
							q := queueSummaryMemo.Get()
							if compact && q.total <= 1 {
								return false
							}
							return q.total > 0 && q.hasProgress
						}, func() {
							ui.Text(func() string {
								q := queueSummaryMemo.Get()
								return fmt.Sprintf("%d%%", q.percent)
							}).
								Tooltip(func() string {
									q := queueSummaryMemo.Get()
									return i18n.Tf("sidebar.playlistQueueProgress", map[string]any{
										"watched": q.watched,
										"total":   q.total,
										"percent": q.percent,
									})
								}).
								Style(
									s.FontSize(11),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.NoWrap(true),
									s.NoShrink(true),
									s.Padding(0, 4, 0, 0),
									s.Dynamic(func() s.Attr {
										q := queueSummaryMemo.Get()
										if q.total > 0 && q.watched >= q.total {
											return s.TextColor(playlistWatchedGreen.Alpha(0.90))
										}
										return s.TextColor(theme.BrandBlueLight.Alpha(0.88))
									}),
								)
						})

						toggleBtnW, toggleBtnH := float32(28), float32(26)
						if compact {
							toggleBtnW, toggleBtnH = 26, 24
						}
						toggleModeBtn := func(label, tooltip, iconName string, active func() bool, onClick func()) {
							ui.ButtonBase().
								Label(label).
								Tooltip(tooltip).
								Style(
									s.Width(toggleBtnW),
									s.Height(toggleBtnH),
									s.Radius(6),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(chrome.ControlPress),
									s.Pressed(s.Scale(0.93)),
									s.Dynamic(func() s.Attr {
										if active() {
											return s.Of(
												s.Background(tk.Accent.Alpha(0.16)),
												s.TextColor(tk.Accent),
												s.Hover(s.Background(tk.Accent.Alpha(0.24))),
											)
										}
										return s.Of(
											s.Background(s.Transparent),
											s.TextColor(tk.TextMuted),
											s.Hover(s.Background(surfaceSoftHover), s.TextColor(tk.TextPrimary)),
										)
									}),
								).
								OnClick(onClick).
								Children(func() {
									ui.Icon(chrome.Icon(iconName)).Style(s.Width(13.5), s.Height(13.5))
								})
						}

						ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							toggleModeBtn(
								i18n.T("sidebar.loopPlaylist"),
								i18n.T("sidebar.toggleLoopPlaylist"),
								"repeat",
								loopMemo.Get,
								func() {
									if core != nil {
										_ = core.TogglePlaylistLoop()
									}
								},
							)
							toggleModeBtn(
								i18n.T("sidebar.shufflePlaylist"),
								i18n.T("sidebar.toggleShuffle"),
								"shuffle",
								shuffleMemo.Get,
								func() {
									if core != nil {
										_ = core.ToggleShuffle()
									}
								},
							)
						})
					})

				// Sleek segmented playlist queue progress rail (fixed height -> zero CLS;
				// omitted in compact MiniPlayer mode for single-item queues to avoid duplicating the seek bar).
				ui.Show(func() bool {
					n := len(playlistItemsMemo.Get())
					if compact {
						return n > 1
					}
					return n > 0
				}, func() {
					ui.Box().
						Style(
							s.Width(s.Fill),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								px := getPadX()
								return s.Padding(0, px, 7, px)
							}),
						).
						Children(func() {
							var queueBar ui.Element
							queueBar = ui.Box().
								Label("Playlist Progress").
								Tooltip(func() string {
									q := queueSummaryMemo.Get()
									return i18n.Tf("sidebar.playlistQueueProgress", map[string]any{
										"watched": q.watched,
										"total":   q.total,
										"percent": q.percent,
									})
								}).
								Style(
									s.Width(s.Fill),
									s.Height(queueBarH),
									s.Radius(queueBarH/2),
									s.Overflow(s.Clip),
								).
								Draw(func(p *ui.Painter, r ui.Rect) {
									q := ui.Untrack(queueSummaryMemo.Get)
									drawPlaylistQueueProgressBar(p, r, q)
								})
							ui.Effect(func() {
								_ = queueSummaryMemo.Get()
								queueBar.Repaint()
							})
						})
				})

				// Full-bleed cover-first playlist list directly on the sidebar background.
				ui.Column().
					Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
					Children(func() {
						ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
							emptystate.Render(emptystate.Config{
								Label:        "Playlist No Matches Empty State",
								Illustration: emptystate.SearchIllustration(),
								Title:        i18n.T("sidebar.playlistNoMatches"),
								Description:  i18n.T("sidebar.playlistNoMatchesHint"),
								Actions: []emptystate.Action{
									{
										Label:     i18n.T("sidebar.transcript.clearSearch"),
										AriaLabel: "Reset Playlist Search",
										Primary:   false,
										OnClick: func() {
											query.Set("")
										},
									},
								},
								Compact:    compact,
								FillHeight: true,
							})
						}, func() {
							var list *ui.ListElement[PlaylistEntry, string]
							list = ui.List(filtered, func(e PlaylistEntry) string {
								return e.RowKey
							}, func(e PlaylistEntry, row ui.ListRow) {
								rowKey := e.RowKey
								initialEntry := e
								rowHovered := ui.NewSignal(false)
								_, isLocal := localPlaylistPath(initialEntry.Item.Filename)
								locationLabel := playlistLocationLabel(initialEntry.Item)

								// Reactive entry lookup keyed by stable RowKey: index, duration,
								// artist, and recorded progress update smoothly in-place with zero remounts.
								liveEntry := ui.NewMemo(func() PlaylistEntry {
									if cur, ok := entriesByKeyMemo.Get()[rowKey]; ok {
										return cur
									}
									return initialEntry
								})

								isActive := ui.NewMemo(func() bool {
									it := liveEntry.Get().Item
									return it.IsCurrent || it.IsPlaying
								})

								// Reactive progress state: inactive rows do NOT subscribe to liveMetricMemo,
								// avoiding 10Hz re-evaluations across non-playing rows.
								progressState := ui.NewMemo(func() itemProgressState {
									it := liveEntry.Get().Item
									if it.IsCurrent || it.IsPlaying {
										return computeItemProgress(it, liveMetricMemo.Get())
									}
									return computeItemProgress(it, livePlaybackMetric{})
								})

								// A metadata update can recreate the row while its new
								// cover is decoding. Reuse the same row's previous pixels.
								initBmp := rowCovers.Get(rowKey)
								requestedKey := ""
								if posters != nil {
									if current, _ := posters.peekItem(initialEntry.Item); current != nil {
										initBmp = current
										requestedKey = playlistPosterCacheKey(initialEntry.Item)
										rowCovers.Remember(rowKey, current)
									}
								}
								coverSig := ui.NewSignal[*ui.Bitmap](initBmp)
								effectiveCover := ui.NewMemo(func() *ui.Bitmap {
									if bmp := coverSig.Get(); bmp != nil {
										return bmp
									}
									if isActive.Get() {
										return currentArtworkBmp.Get()
									}
									return nil
								})
								rowCtx, cancelRow := context.WithCancel(context.Background())
								ui.OnCleanup(cancelRow)
								var cancelCover context.CancelFunc
								ui.Effect(func() {
									it := liveEntry.Get().Item
									if posters == nil {
										return
									}
									key := playlistPosterCacheKey(it)
									if key == "" || key == requestedKey {
										return
									}
									if cancelCover != nil {
										cancelCover()
										cancelCover = nil
									}
									requestedKey = ""
									artRaw := currentArtworkMemo.Peek()
									if !posters.canLoad(it, artRaw) {
										return
									}
									reqCtx, cancel := context.WithCancel(rowCtx)
									cancelCover = cancel
									requestedKey = key
									posters.request(reqCtx, it, artRaw, func(bmp *ui.Bitmap) {
										if reqCtx.Err() != nil || bmp == nil {
											return
										}
										viewCtx.Post(func() {
											if reqCtx.Err() == nil && playlistPosterCacheKey(liveEntry.Peek().Item) == key {
												rowCovers.Remember(rowKey, bmp)
												coverSig.Set(bmp)
											}
										})
									})
								})

								rowPaddingV := float32(8)
								rowOuterPadV := float32(2)
								rowGap := float32(11)
								if compact {
									rowPaddingV = 6
									rowOuterPadV = 1.5
									rowGap = 8
								}

								ui.Box().
									Style(s.Width(s.Fill), s.Padding(rowOuterPadV, rowOuterPadX)).
									Children(func() {
										itemRow := ui.Row().
											Style(
												s.Position(s.Relative),
												s.Width(s.Fill),
												s.Padding(rowPaddingV, rowInnerPadX),
												s.Gap(rowGap),
												s.Radius(rowRadius),
												s.Align(s.Center),
												s.Cursor(s.CursorPointer),
												ui.Animate(chrome.RowHover),
												s.Dynamic(func() s.Attr {
													if isActive.Get() {
														return s.Of(
															s.Background(rowActiveBg),
															s.Hover(s.Background(rowActiveHoverBg)),
														)
													}
													if selectedKeySel.Is(rowKey) {
														return s.Of(
															s.Background(rowSelectedBg),
															s.Hover(s.Background(rowSelectedHoverBg)),
														)
													}
													return s.Of(
														s.Background(s.Transparent),
														s.Hover(s.Background(rowHoverBg)),
													)
												}),
											).
											OnHover(func(in bool) {
												rowHovered.Set(in)
											}).
											OnPointer(func(ev ui.PointerEvent) {
												if ev.Kind == ui.PointerPress && ev.Button == 0 {
													selectedKey.Set(rowKey)
													if ev.Clicks >= 2 && core != nil {
														_ = core.PlayPlaylistIndex(liveEntry.Peek().Index)
													}
												}
											}).
											ContextMenu(func(m *ui.Menu) {
												cur := liveEntry.Peek()
												st := progressState.Peek()
												m.Item(i18n.T("sidebar.playlistPlayItem")).OnClick(func() {
													if core != nil {
														_ = core.PlayPlaylistIndex(cur.Index)
													}
												})
												if isLocal {
													m.Item(i18n.T("sidebar.openContainingFolder")).OnClick(func() {
														revealPlaylistPath(actions, cur.Item.Filename)
													})
												}
												if core != nil {
													m.Separator()
													if !st.isWatched {
														m.Item(i18n.T("sidebar.markWatched")).OnClick(func() {
															core.MarkPlaylistItemWatched(cur.Index)
														})
													}
													if st.hasProgress || st.isWatched {
														m.Item(i18n.T("sidebar.resetProgress")).OnClick(func() {
															core.ResetPlaylistItemProgress(cur.Index)
														})
													}
												}
												m.Separator()
												total := len(playlistItemsMemo.Peek())
												m.Item(i18n.T("sidebar.moveUp")).
													Disabled(cur.Index <= 0).
													OnClick(func() {
														if core != nil && cur.Index > 0 {
															_ = core.MovePlaylistItem(cur.Index, cur.Index-1)
														}
													})
												m.Item(i18n.T("sidebar.moveDown")).
													Disabled(cur.Index+1 >= total).
													OnClick(func() {
														if core != nil && cur.Index+1 < len(playlistItemsMemo.Peek()) {
															_ = core.MovePlaylistItem(cur.Index, cur.Index+2)
														}
													})
												m.Separator()
												m.Item(i18n.T("common.remove")).
													Danger().
													OnClick(func() {
														if core != nil {
															_ = core.RemovePlaylistItem(cur.Index)
														}
													})

												// Collect menu entries contributed by active plugins.
												// guarded by a 150ms per-plugin timeout so a slow plugin never stalls the menu.
												if pctx != nil && pctx.plugins != nil && core != nil {
													timeout := pctx.menuTimeout
													if timeout <= 0 {
														timeout = playlistPluginMenuTimeout
													}
													if pluginItems := collectPlaylistMenuItems(pctx.plugins, core.Label(), cur.Index, timeout); len(pluginItems) > 0 {
														m.Separator()
														appendParsedPlaylistMenuItems(m, pluginItems, cur.Index, pctx.onAction)
													}
												}

												// BeePlayer v2 Slot: main.sidebar.playlist.item context menu actions.
												if slotMuts := playlistSlotMuts.Peek(); len(slotMuts) > 0 {
													addedHeader := false
													for _, mut := range slotMuts {
														if mut.Kind != pluginui.MutationInsert && mut.Surface.Action == "" {
															continue
														}
														title := strings.TrimSpace(mut.Surface.Title)
														if title == "" {
															title = mut.ID
														}
														if !addedHeader {
															m.Separator()
															addedHeader = true
														}
														cm := mut
														itemIdx := cur.Index
														itemFile := cur.Item.Filename
														itemTitle := cur.Item.Title
														m.Item(title).
															ID("plugin.playlist." + cm.PluginID + "." + cm.ID).
															OnClick(func() {
																if pctx != nil && pctx.onAction != nil {
																	act := cm.Surface.Action
																	if act == "" {
																		act = cm.ID
																	}
																	pctx.onAction(pluginui.ActionEvent{
																		PluginID:  cm.PluginID,
																		SurfaceID: cm.Surface.SurfaceID,
																		Action:    act,
																		Payload: map[string]any{
																			"slot":       pluginui.SlotMainSidebarPlaylistItem,
																			"mutationId": cm.ID,
																			"index":      itemIdx,
																			"filename":   itemFile,
																			"title":      itemTitle,
																		},
																	})
																}
															})
													}
												}
											})

										if pctx != nil && pctx.tvRow != nil {
											itemRow.Focusable().Role(ui.RoleButton).Label(func() string { return display(liveEntry.Get().Item) }).Checked(isActive.Get)
											// Keep the adjacent virtual rows mounted for controller navigation.
											itemRow.OnFocus(func(on bool) {
												if on && list != nil {
													list.ScrollTo(ui.Untrack(row.Index), s.Center)
												}
											})
											pctx.tvRow(itemRow, func() {
												if core != nil {
													_ = core.PlayPlaylistIndex(liveEntry.Peek().Index)
												}
											}, initialEntry.Index == max(0, activeIndexMemo.Peek()))
										}
										itemRow.Children(func() {
											// Borderless Cover thumbnail surface: square 1:1 album cover for audio
											// tracks in compact MiniPlayer mode, 16:9 frame for videos.
											ui.Box().
												Label("Playlist Item Cover").
												Style(
													s.Position(s.Relative),
													s.Radius(coverRadius),
													s.NoShrink(true),
													s.Overflow(s.Clip),
													s.Align(s.Center),
													s.Justify(s.Center),
													s.Dynamic(func() s.Attr {
														cw, ch := coverW, coverH
														if compact {
															it := liveEntry.Get().Item
															if isAudioPlaylistFile(it.Filename) || it.Artist != "" || isAudioSessionMemo.Get() {
																cw, ch = 38, 38
															}
														} else if isNarrow.Get() {
															cw, ch = 72, 41
														}
														if isActive.Get() && effectiveCover.Get() == nil {
															if compact {
																return s.Of(s.Width(cw), s.Height(ch), s.Background(s.RGBA(255, 255, 255, 0.09)))
															}
															return s.Of(s.Width(cw), s.Height(ch), s.Background(tk.Accent.Alpha(0.14)))
														}
														return s.Of(s.Width(cw), s.Height(ch), s.Background(coverSurfaceBg))
													}),
												).
												Children(func() {
													ui.Show(func() bool { return effectiveCover.Get() != nil }, func() {
														ui.Image(func() ui.ImageSource { return effectiveCover.Get() }).
															Fit(ui.Cover).
															Style(s.Width(s.Fill), s.Height(s.Fill))
													}, func() {
														// When active with no cover art in compact mode, render a single clean
														// centered equalizer/play glyph instead of colliding badge + music note.
														if compact {
															ui.Show(func() bool { return progressState.Get().isActive }, func() {
																ui.Show(func() bool { return progressState.Get().isPlaying }, func() {
																	ui.Box().
																		PassThrough(true).
																		Style(s.Width(13), s.Height(13)).
																		Draw(func(p *ui.Painter, r ui.Rect) {
																			drawEqualizerGlyph(p, r, tk.Accent)
																		})
																}, func() {
																	ui.Icon(theme.Icon("play")).Style(
																		s.Width(13),
																		s.Height(13),
																		s.MarginLeft(1),
																		s.TextColor(tk.Accent),
																	)
																})
															}, func() {
																ui.Icon(chrome.Icon(playlistPlaceholderIcon(initialEntry.Item))).Style(
																	s.Width(14),
																	s.Height(14),
																	s.TextColor(tk.TextSecondary.Alpha(0.70)),
																)
															})
															return
														}
														iconSize := float32(15)
														iconMarginBottom := float32(0)
														if !isAudioPlaylistFile(initialEntry.Item.Filename) && initialEntry.Item.Artist == "" {
															// Fixed upward clearance for the bottom-right duration pill
															// (constant regardless of Duration arrival -> zero CLS).
															iconMarginBottom = 6
														}
														ui.Icon(chrome.Icon(playlistPlaceholderIcon(initialEntry.Item))).Style(
															s.Width(iconSize),
															s.Height(iconSize),
															s.Margin(0, 0, iconMarginBottom, 0),
															s.TextColor(tk.TextSecondary.Alpha(0.75)),
														)
													})

													// Subtle dimming veil on completed covers so active/unwatched items pop.
													ui.Show(func() bool {
														st := progressState.Get()
														return st.isWatched && !st.isActive
													}, func() {
														ui.Box().
															PassThrough(true).
															Style(
																s.Position(s.Absolute),
																s.Insets(0),
																s.Background(s.RGBA(0, 0, 0, 0.24)),
															)
													})

													// Top-left circular status badge: active equalizer/play or watched check.
													// In compact mode with no cover art, active status is already centered cleanly above.
													ui.Show(func() bool {
														st := progressState.Get()
														if compact && st.isActive && effectiveCover.Get() == nil {
															return false
														}
														return st.isActive || st.isWatched
													}, func() {
														badgeSize := float32(18)
														inset := float32(5)
														if compact {
															badgeSize = 15
															inset = 3.5
														}
														ui.Box().
															PassThrough(true).
															Style(
																s.Position(s.Absolute),
																s.Left(inset),
																s.Top(inset),
																s.Width(badgeSize),
																s.Height(badgeSize),
																s.Radius(badgeSize/2),
																s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: s.RGBA(0, 0, 0, 0.42)}),
																s.Align(s.Center),
																s.Justify(s.Center),
																s.Dynamic(func() s.Attr {
																	if progressState.Get().isActive {
																		return s.Background(tk.Accent)
																	}
																	return s.Background(s.RGBA(12, 12, 16, 0.78))
																}),
															).
															Children(func() {
																ui.Show(func() bool { return progressState.Get().isActive }, func() {
																	ui.Show(func() bool { return progressState.Get().isPlaying }, func() {
																		eqSize := float32(10)
																		if compact {
																			eqSize = 8.5
																		}
																		ui.Box().
																			PassThrough(true).
																			Style(s.Width(eqSize), s.Height(eqSize)).
																			Draw(func(p *ui.Painter, r ui.Rect) {
																				drawEqualizerGlyph(p, r, s.RGB(255, 255, 255))
																			})
																	}, func() {
																		playIconSize := float32(9)
																		if compact {
																			playIconSize = 7.5
																		}
																		ui.Icon(theme.Icon("play")).Style(
																			s.Width(playIconSize),
																			s.Height(playIconSize),
																			s.MarginLeft(1),
																			s.TextColor(s.RGB(255, 255, 255)),
																		)
																	})
																}, func() {
																	checkSize := float32(10)
																	if compact {
																		checkSize = 8.5
																	}
																	ui.Icon(chrome.Icon("check")).Style(
																		s.Width(checkSize),
																		s.Height(checkSize),
																		s.TextColor(playlistWatchedGreen),
																	)
																})
															})
													})

													// Bottom-right duration overlay pill on full-size video covers
													// (fixed Bottom(6) inset clears the bottom progress bar with zero CLS).
													if !compact {
														ui.Show(func() bool {
															if !metadata.Get() {
																return false
															}
															it := liveEntry.Get().Item
															if it.Artist != "" {
																return false
															}
															return progressState.Get().duration > 0
														}, func() {
															ui.Box().
																PassThrough(true).
																Style(
																	s.Position(s.Absolute),
																	s.Right(4),
																	s.Bottom(6),
																	s.Padding(1.5, 5),
																	s.Radius(4),
																	s.Background(s.RGBA(0, 0, 0, 0.72)),
																).
																Children(func() {
																	ui.Text(func() string {
																		return model.FormatVideoTime(progressState.Get().duration, false)
																	}).Style(
																		s.FontSize(9.5),
																		s.FontWeight(s.Medium),
																		s.FontFeatures("tnum"),
																		s.SingleLine(true),
																		s.TextColor(s.RGBA(255, 255, 255, 0.94)),
																	)
																})
														})
													}

													// Bottom-edge playback progress bar inside cover clip (zero CLS).
													coverBarH := float32(3.5)
													if compact {
														coverBarH = 2.5
													}
													var coverProgBar ui.Element
													coverProgBar = ui.Box().
														PassThrough(true).
														Style(
															s.Position(s.Absolute),
															s.Left(0),
															s.Right(0),
															s.Bottom(0),
															s.Height(coverBarH),
														).
														Draw(func(p *ui.Painter, r ui.Rect) {
															st := ui.Untrack(progressState.Get)
															drawCoverProgressBar(p, r, st)
														})
													ui.Effect(func() {
														_ = progressState.Get()
														coverProgBar.Repaint()
													})
												})

											// Title + Metadata / Progress subtitle (fixed FontWeight & X rail -> zero CLS).
											ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
												titleAttrs := []s.Attr{
													s.FontSize(13),
													s.FontWeight(s.Medium),
													s.LineHeight(1.34),
												}
												if compact {
													titleAttrs = append(titleAttrs, s.FontSize(12.5), s.SingleLine(true))
												} else {
													titleAttrs = append(titleAttrs, s.MaxLines(2))
												}
												ui.Text(func() string { return display(liveEntry.Get().Item) }).Style(
													s.Of(titleAttrs...),
													s.Dynamic(func() s.Attr {
														st := progressState.Get()
														if st.isActive {
															return s.TextColor(s.RGB(255, 255, 255))
														}
														if st.isWatched {
															return s.TextColor(tk.TextPrimary.Alpha(0.56))
														}
														return s.TextColor(tk.TextPrimary.Alpha(0.90))
													}),
												)

												ui.Show(func() bool {
													if !metadata.Get() {
														return false
													}
													cur := liveEntry.Get()
													st := progressState.Get()
													if cur.Item.Artist != "" {
														return playlistMetadata(cur.Item) != "" || st.duration > 0
													}
													if compact {
														return st.duration > 0 || st.hasProgress || st.isWatched
													}
													return true
												}, func() {
													subFontSize := float32(11.5)
													if compact {
														subFontSize = 11
													}
													ui.Text(func() string {
														cur := liveEntry.Get()
														st := progressState.Get()
														return formatPlaylistSubtitle(cur, locationLabel, st, compact)
													}).Style(
														s.FontSize(subFontSize),
														s.FontFeatures("tnum"),
														s.SingleLine(true),
														s.Dynamic(func() s.Attr {
															st := progressState.Get()
															if st.isActive {
																if compact {
																	return s.TextColor(s.RGBA(255, 255, 255, 0.62))
																}
																return s.TextColor(theme.BrandBlueLight.Alpha(0.92))
															}
															if st.isWatched {
																return s.TextColor(playlistWatchedGreen.Alpha(0.82))
															}
															if st.hasProgress {
																if compact {
																	return s.TextColor(s.RGBA(255, 255, 255, 0.56))
																}
																return s.TextColor(theme.BrandBlueLight.Alpha(0.82))
															}
															if liveEntry.Get().Item.Artist != "" {
																return s.TextColor(tk.TextSecondary)
															}
															return s.TextColor(tk.TextMuted)
														}),
													)
												})

												// Plugin row augmentation badges from main.sidebar.playlist.item.
												ui.Dynamic(func() {
													muts := playlistSlotMuts.Get()
													var badges []string
													for _, mut := range muts {
														if b := strings.TrimSpace(mut.Surface.Badge); b != "" {
															badges = append(badges, b)
														}
													}
													if len(badges) == 0 {
														return
													}
													ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
														for _, b := range badges {
															ui.Box().Style(
																s.Padding(1, 5),
																s.Radius(999),
																s.Background(tk.Accent.Alpha(0.18)),
															).Children(func() {
																ui.Text(b).Style(
																	s.FontSize(9.5),
																	s.FontWeight(s.Semibold),
																	s.TextColor(tk.TextPrimary),
																	s.NoWrap(true),
																)
															})
														}
													})
												})
											})

											// Borderless floating hover quick-action pill anchored at bottom-right so titles
											// stay 100% unobstructed while hovering.
											ui.Show(rowHovered.Get, func() {
												pillOffsetRight := float32(8)
												pillOffsetBottom := float32(6)
												pillBtnSize := float32(24)
												pillRadius := float32(8)
												pillBtnRadius := float32(6)
												pillPad := float32(2.5)
												if compact {
													pillOffsetRight = 6
													pillOffsetBottom = 4
													pillBtnSize = 22
													pillRadius = 7
													pillBtnRadius = 5
													pillPad = 2
												}
												ui.Box().
													PassThrough(true).
													Style(
														s.Position(s.Absolute),
														s.Right(pillOffsetRight),
														s.Bottom(pillOffsetBottom),
														s.Align(s.End),
														s.Justify(s.End),
													).
													Children(func() {
														ui.Row().
															Style(
																s.Padding(pillPad),
																s.Gap(2),
																s.Radius(pillRadius),
																s.Background(s.RGBA(28, 28, 33, 0.94)),
																s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.48)}),
																s.Align(s.Center),
															).
															Children(func() {
																pillBtnStyle := s.Of(
																	s.Width(pillBtnSize),
																	s.Height(pillBtnSize),
																	s.Radius(pillBtnRadius),
																	s.Align(s.Center),
																	s.Justify(s.Center),
																	s.Background(s.Transparent),
																	s.TextColor(tk.TextSecondary),
																	s.Cursor(s.CursorPointer),
																	ui.Animate(chrome.ControlPress),
																	s.Hover(s.Background(surfaceSoftHover), s.TextColor(tk.TextPrimary)),
																	s.Pressed(s.Scale(0.92)),
																)

																ui.ButtonBase().
																	Label(i18n.Tf("sidebar.playItem", map[string]any{"name": playlistFilename(initialEntry.Item)})).
																	Tooltip(i18n.T("sidebar.playlistPlayItem")).
																	Style(
																		pillBtnStyle,
																		s.Hover(s.Background(tk.Accent.Alpha(0.18)), s.TextColor(tk.Accent)),
																	).
																	OnClick(func() {
																		if core == nil {
																			return
																		}
																		cur := liveEntry.Peek()
																		if cur.Item.IsCurrent || cur.Item.IsPlaying {
																			_ = core.Play()
																			return
																		}
																		if err := core.PlayPlaylistIndex(cur.Index); err == nil {
																			if core.Info != nil && core.Info.Snapshot().State == model.StatePaused {
																				_ = core.Play()
																			}
																		}
																	}).
																	Children(func() {
																		ui.Icon(chrome.Icon("play")).Style(s.Width(12), s.Height(12), s.MarginLeft(1))
																	})

																if isLocal {
																	ui.ButtonBase().
																		Label(i18n.Tf("sidebar.openItemFolder", map[string]any{"name": playlistFilename(initialEntry.Item)})).
																		Tooltip(i18n.T("sidebar.openContainingFolder")).
																		Style(pillBtnStyle).
																		OnClick(func() {
																			revealPlaylistPath(actions, liveEntry.Peek().Item.Filename)
																		}).
																		Children(func() {
																			ui.Icon(chrome.Icon("folder")).Style(s.Width(13), s.Height(13))
																		})
																}

																ui.ButtonBase().
																	Label(func() string {
																		return i18n.Tf("sidebar.removeItem", map[string]any{"index": liveEntry.Get().Index + 1})
																	}).
																	Tooltip(i18n.T("common.remove")).
																	Style(
																		pillBtnStyle,
																		s.Hover(s.Background(tk.Danger.Alpha(0.18)), s.TextColor(tk.Danger)),
																	).
																	OnClick(func() {
																		if core != nil {
																			_ = core.RemovePlaylistItem(liveEntry.Peek().Index)
																		}
																	}).
																	Children(func() {
																		ui.Icon(chrome.Icon("x")).Style(s.Width(12), s.Height(12))
																	})
															})
													})
											})
										})
									})
							}).
								OnActivate(func(e PlaylistEntry) {
									if core != nil {
										cur := e
										if live, ok := entriesByKeyMemo.Peek()[e.RowKey]; ok {
											cur = live
										}
										_ = core.PlayPlaylistIndex(cur.Index)
									}
								}).
								RowLabel(func(e PlaylistEntry) string { return display(e.Item) }).
								Label("Playlist Items")
							list.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(2, 0, 10, 0))
							// Follow on mount, when the playing row changes, and when a
							// search clears. Progress and metadata updates should never
							// pull the user away from a different part of the queue.
							ui.Watch(func() int {
								if strings.TrimSpace(query.Get()) != "" {
									return -1
								}
								return activeIndexMemo.Get()
							}, func(index, _ int) {
								if index >= 0 {
									list.ScrollTo(index, s.Center)
								}
							})
						})
					})

				// Borderless tonal bottom action dock.
				footerPadTop, footerPadBottom := float32(10), float32(12)
				footerBtnH := float32(30)
				footerBtnPadX := float32(11)
				footerBtnRadius := float32(7)
				footerBorderTop := float32(0)
				if compact {
					footerPadTop, footerPadBottom = 7, 9
					footerBtnH = 26
					footerBtnPadX = 9
					footerBtnRadius = 6
					footerBorderTop = 1
				}
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Wrap(true),
						s.Align(s.Center),
						s.Background(footerDockBg),
						s.BorderWidth(footerBorderTop, 0, 0, 0),
						s.BorderColor(s.RGBA(255, 255, 255, 0.07)),
						s.Dynamic(func() s.Attr {
							px := getPadX()
							gap := float32(6)
							if isNarrow.Get() {
								gap = 4
							}
							return s.Of(s.Padding(footerPadTop, px, footerPadBottom, px), s.Gap(gap))
						}),
					).
					Children(func() {
						tonalBtn := func(label, aria string, onClick func()) {
							btnBg := s.RGBA(255, 255, 255, 0.075)
							btnHover := s.RGBA(255, 255, 255, 0.13)
							btnFont := float32(12)
							if compact {
								btnBg = s.RGBA(255, 255, 255, 0.06)
								btnHover = s.RGBA(255, 255, 255, 0.11)
								btnFont = 11.5
							}
							ui.ButtonBase().
								Label(aria).
								Style(
									s.Height(footerBtnH),
									s.Radius(footerBtnRadius),
									s.NoShrink(true),
									s.Background(btnBg),
									s.TextColor(tk.TextPrimary),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(chrome.ControlPress),
									s.Hover(s.Background(btnHover)),
									s.Pressed(s.Scale(0.97), s.Background(surfaceSoftPress)),
									s.Dynamic(func() s.Attr {
										px := footerBtnPadX
										if isNarrow.Get() {
											px = 8
										}
										return s.Padding(0, px)
									}),
								).
								OnClick(onClick).
								Children(func() {
									ui.Text(label).Style(s.FontSize(btnFont), s.FontWeight(s.Medium), s.NoWrap(true))
								})
						}

						tonalBtn(i18n.T("sidebar.addFileBtn"), i18n.T("sidebar.addFile"), func() {
							if actions.OpenFileDialog != nil {
								actions.OpenFileDialog(false)
							}
						})
						tonalBtn(i18n.T("sidebar.addURLBtn"), i18n.T("sidebar.addURL"), func() {
							if actions.OpenURLWindow != nil {
								actions.OpenURLWindow(false)
							}
						})

						ui.Box().Style(s.Grow(1))

						ghostTextBtn := func(aria, text string, danger bool, onClick func()) {
							hoverAttr := s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.TextPrimary))
							if danger {
								hoverAttr = s.Hover(s.Background(tk.Danger.Alpha(0.14)), s.TextColor(tk.Danger))
							}
							ui.ButtonBase().
								Label(aria).
								Style(
									s.Height(footerBtnH),
									s.Padding(0, 9),
									s.Radius(footerBtnRadius),
									s.NoShrink(true),
									s.Background(s.Transparent),
									s.TextColor(tk.TextSecondary),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(chrome.ControlPress),
									hoverAttr,
									s.Pressed(s.Scale(0.96)),
								).
								OnClick(onClick).
								Children(func() { ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true)) })
						}

						ghostTextBtn(i18n.T("sidebar.savePlaylist"), i18n.T("common.save"), false, func() {
							if actions.SavePlaylistDialog != nil {
								actions.SavePlaylistDialog(core)
							}
						})
						ghostTextBtn(i18n.T("sidebar.clearPlaylist"), i18n.T("common.clear"), true, func() {
							if core != nil {
								_ = core.ClearPlaylist()
							}
						})
					})
			})
		})
}

func formatPlaylistSubtitle(entry PlaylistEntry, locationLabel string, st itemProgressState, compact bool) string {
	item := entry.Item
	if sub := strings.TrimSpace(item.Subtitle); sub != "" {
		locationLabel = sub
	}
	if item.Artist != "" {
		if st.isActive && st.position > 0 && st.duration > 0 {
			return fmt.Sprintf("%s · %s / %s", item.Artist, model.FormatVideoTime(st.position, false), model.FormatVideoTime(st.duration, false))
		}
		base := playlistMetadata(item)
		if base == "" && st.duration > 0 {
			base = model.FormatVideoTime(st.duration, false)
		}
		if st.isWatched {
			if base != "" {
				return base + " · " + i18n.T("sidebar.playlistWatched")
			}
			return i18n.T("sidebar.playlistWatched")
		}
		if st.hasProgress {
			if base != "" {
				return fmt.Sprintf("%s · %d%%", base, st.percent)
			}
			return fmt.Sprintf("%d%%", st.percent)
		}
		return base
	}

	if compact {
		if st.isActive && st.position > 0 && st.duration > 0 {
			return fmt.Sprintf("%s / %s", model.FormatVideoTime(st.position, false), model.FormatVideoTime(st.duration, false))
		}
		if st.isWatched {
			if st.duration > 0 {
				return model.FormatVideoTime(st.duration, false) + " · " + i18n.T("sidebar.playlistWatched")
			}
			return i18n.T("sidebar.playlistWatched")
		}
		if st.hasProgress {
			if st.duration > 0 {
				return fmt.Sprintf("%s · %d%%", model.FormatVideoTime(st.duration, false), st.percent)
			}
			return fmt.Sprintf("%d%%", st.percent)
		}
		if st.duration > 0 {
			return model.FormatVideoTime(st.duration, false)
		}
		return ""
	}

	base := fmt.Sprintf("#%d", entry.Index+1)
	if locationLabel != "" {
		base = fmt.Sprintf("#%d · %s", entry.Index+1, locationLabel)
	}
	if st.isActive && st.position > 0 && st.duration > 0 {
		return fmt.Sprintf("#%d · %s / %s · %d%%", entry.Index+1, model.FormatVideoTime(st.position, false), model.FormatVideoTime(st.duration, false), st.percent)
	}
	if st.isWatched {
		return base + " · " + i18n.T("sidebar.playlistWatched")
	}
	if st.hasProgress {
		return fmt.Sprintf("%s · %d%%", base, st.percent)
	}
	return base
}

// drawPlaylistQueueProgressBar paints either a segmented per-item progress rail (<=24 items)
// or a smooth continuous gradient rail (>24 items) across the top of the playlist.
func drawPlaylistQueueProgressBar(p *ui.Painter, r ui.Rect, q queueProgressSummary) {
	if r.W <= 0 || r.H <= 0 || q.total == 0 {
		return
	}
	rad := r.H / 2
	trackColor := s.RGBA(255, 255, 255, 0.075)

	if q.total <= 24 {
		gap := float32(2.5)
		if q.total > 12 {
			gap = 1.5
		}
		totalGap := gap * float32(q.total-1)
		segW := (r.W - totalGap) / float32(q.total)
		if segW >= 4 {
			x := r.X
			for _, seg := range q.segments {
				segRect := ui.Rect{X: x, Y: r.Y, W: segW, H: r.H}
				switch {
				case seg.watched && !seg.active:
					p.Fill(segRect, playlistWatchedGreen.Alpha(0.72), rad)
				case seg.active:
					p.Fill(segRect, theme.BrandBlue.Alpha(0.22), rad)
					fillRatio := float32(seg.ratio)
					if fillRatio < 0.08 {
						fillRatio = 0.08
					}
					fillW := max(r.H, segW*fillRatio)
					if fillW > segW {
						fillW = segW
					}
					p.FillGradient(ui.Rect{X: x, Y: r.Y, W: fillW, H: r.H}, ui.LinearGradient{
						From:  playlistProgressGradStart,
						To:    playlistProgressGradEnd,
						Angle: 90,
					}, rad)
				case seg.hasStart && seg.ratio > 0:
					p.Fill(segRect, trackColor, rad)
					fillW := max(r.H, segW*float32(seg.ratio))
					if fillW > segW {
						fillW = segW
					}
					p.Fill(ui.Rect{X: x, Y: r.Y, W: fillW, H: r.H}, theme.BrandBlue.Alpha(0.78), rad)
				default:
					p.Fill(segRect, trackColor, rad)
				}
				x += segW + gap
			}
			return
		}
	}

	p.Fill(r, trackColor, rad)
	if q.overall > 0 {
		fillW := max(r.H, r.W*float32(q.overall))
		if fillW > r.W {
			fillW = r.W
		}
		if q.watched >= q.total {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, playlistWatchedGreen.Alpha(0.78), rad)
		} else {
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, ui.LinearGradient{
				From:  playlistProgressGradStart,
				To:    playlistProgressGradEnd,
				Angle: 90,
			}, rad)
		}
	}
}

// drawCoverProgressBar paints a sleek bottom-edge progress bar inside a cover thumbnail.
func drawCoverProgressBar(p *ui.Painter, r ui.Rect, st itemProgressState) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if !st.isWatched && !st.hasProgress {
		return
	}
	p.Fill(r, s.RGBA(0, 0, 0, 0.54), 0)

	if st.isWatched && !st.isActive {
		p.Fill(r, playlistWatchedGreen.Alpha(0.78), 0)
		return
	}

	fillW := r.W * float32(st.ratio)
	if fillW < 5 {
		fillW = 5
	}
	if fillW > r.W {
		fillW = r.W
	}
	fillRect := ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}
	if st.isActive {
		p.FillGradient(fillRect, ui.LinearGradient{
			From:  playlistProgressGradStart,
			To:    playlistProgressGradEnd,
			Angle: 90,
		}, 0)
		tipW := min(float32(2), fillW)
		p.Fill(ui.Rect{X: r.X + fillW - tipW, Y: r.Y, W: tipW, H: r.H}, s.RGBA(255, 255, 255, 0.75), 0)
		return
	}
	p.Fill(fillRect, theme.BrandBlue.Alpha(0.88), 0)
}

// drawEqualizerGlyph draws a crisp 3-bar rounded equalizer icon inside the active badge.
func drawEqualizerGlyph(p *ui.Painter, r ui.Rect, color s.Color) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	heights := [3]float32{0.52, 0.92, 0.68}
	barW := max(float32(1.5), r.W*0.21)
	gap := max(float32(1.2), (r.W-3*barW)/2)
	startX := r.X + (r.W-(3*barW+2*gap))/2
	rad := barW / 2
	for i, frac := range heights {
		h := max(barW, r.H*frac)
		x := startX + float32(i)*(barW+gap)
		y := r.Y + r.H - h
		p.Fill(ui.Rect{X: x, Y: y, W: barW, H: h}, color, rad)
	}
}
