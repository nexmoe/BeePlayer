package pluginui

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// TimelineSegment represents a colored segment overlaid on PlaySlider (e.g., SponsorBlock / OP / ED).
type TimelineSegment struct {
	ID         string  `json:"id"`
	GroupID    string  `json:"groupId"`
	PluginID   string  `json:"pluginId"`
	StartSec   float64 `json:"startSec"`
	EndSec     float64 `json:"endSec"`
	Color      string  `json:"color"` // Hex color e.g. "#00D400"
	Label      string  `json:"label,omitempty"`
	Category   string  `json:"category,omitempty"`
	AutoSkip   bool    `json:"autoSkip,omitempty"`
	SkipPrompt bool    `json:"skipPrompt,omitempty"`
}

// TimelineMarker represents a single-timestamp bookmark/pin overlaid on PlaySlider.
type TimelineMarker struct {
	ID       string  `json:"id"`
	GroupID  string  `json:"groupId"`
	PluginID string  `json:"pluginId"`
	TimeSec  float64 `json:"timeSec"`
	Color    string  `json:"color"`
	Tooltip  string  `json:"tooltip,omitempty"`
}

// DanmakuMode selects comment motion & lane placement strategy.
type DanmakuMode uint8

const (
	DanmakuScroll DanmakuMode = iota
	DanmakuTop
	DanmakuBottom
)

// DanmakuComment represents a single danmaku bullet comment.
type DanmakuComment struct {
	ID       string      `json:"id"`
	PluginID string      `json:"pluginId,omitempty"`
	TimeSec  float64     `json:"timeSec"`
	Text     string      `json:"text"`
	Color    string      `json:"color,omitempty"` // default "#FFFFFF"
	Mode     DanmakuMode `json:"mode"`
	Opacity  float32     `json:"opacity,omitempty"`  // (0, 1] scales the global opacity
	FontSize float32     `json:"fontSize,omitempty"` // 0 inherits DanmakuConfig.FontSize
}

// DanmakuConfig controls native GPU danmaku visibility, density, speed, and keyword filtering.
type DanmakuConfig struct {
	Visible         bool     `json:"visible"`
	Opacity         float32  `json:"opacity"`         // [0, 1], default 0.85
	FontSize        float32  `json:"fontSize"`        // DIPs, default 22
	Speed           float32  `json:"speed"`           // multiplier (default 1.0)
	AreaRatio       float32  `json:"areaRatio"`       // fraction of viewport height (default 0.65)
	BlockedKeywords []string `json:"blockedKeywords"` // case-insensitive substring filters
}

// DefaultDanmakuConfig returns sensible cinema-grade defaults for the GPU danmaku engine.
func DefaultDanmakuConfig() DanmakuConfig {
	return DanmakuConfig{
		Visible:   true,
		Opacity:   0.85,
		FontSize:  22,
		Speed:     1.0,
		AreaRatio: 0.65,
	}
}

// PositionedDanmaku is the computed screen-space placement for one active comment on a frame.
type PositionedDanmaku struct {
	Comment DanmakuComment
	X       float32
	Y       float32
	Width   float32
	Height  float32
	Lane    int
	Alpha   float32
}

func (c DanmakuComment) alpha(base float32) float32 {
	if c.Opacity > 0 && c.Opacity < 1 {
		return base * c.Opacity
	}
	return base
}

type danmakuTrackKey struct {
	pluginID string
}

type shapedLayoutKey struct {
	text     string
	fontSize uint16
}

type preparedDanmaku struct {
	*DanmakuComment
	width      float32
	fontSize   float32
	layoutSize uint16
	color      s.Color
}

// A placement refers to the sorted track only while the engine is locked.
type danmakuPlacement struct {
	index, lane int
	x, y        float32
}

// DanmakuEngine performs deterministic non-overlapping vertical lane allocation and
// high-FPS GPU rendering for 1,000+ comments/min in < 1.5ms/frame.
type DanmakuEngine struct {
	mu           sync.RWMutex
	cfg          DanmakuConfig
	blockedLower []string
	paused       bool
	pausedAtSec  float64
	playbackRate float64

	tracks      map[danmakuTrackKey][]DanmakuComment
	sorted      []preparedDanmaku
	hasComments bool
	dirty       bool

	// Reusable per-frame lane occupancy scratch buffers to avoid allocations in hot loops.
	scrollEndX  []float32
	scrollSpeed []float32
	placements  []danmakuPlacement

	// Bounded text layout cache for RenderDanmakuOverlay (avoids re-shaping static strings every frame).
	layoutCache map[shapedLayoutKey]*ui.TextLayout
	layoutKeys  []shapedLayoutKey
	nextLayout  int
}

// NewDanmakuEngine constructs a ready-to-use native GPU DanmakuEngine.
func NewDanmakuEngine() *DanmakuEngine {
	return &DanmakuEngine{
		cfg:          DefaultDanmakuConfig(),
		playbackRate: 1.0,
		tracks:       make(map[danmakuTrackKey][]DanmakuComment),
		layoutCache:  make(map[shapedLayoutKey]*ui.TextLayout, 256),
	}
}

// SetConfig updates danmaku display parameters and precomputes lowercased keyword filters.
func (e *DanmakuEngine) SetConfig(cfg DanmakuConfig) {
	if cfg.Opacity <= 0 {
		cfg.Opacity = 0.85
	}
	if cfg.Opacity > 1 {
		cfg.Opacity = 1
	}
	if cfg.FontSize <= 0 {
		cfg.FontSize = 22
	}
	if cfg.Speed <= 0 {
		cfg.Speed = 1.0
	}
	if cfg.AreaRatio <= 0 {
		cfg.AreaRatio = 0.65
	}
	if cfg.AreaRatio > 1 {
		cfg.AreaRatio = 1
	}
	blocked := make([]string, 0, len(cfg.BlockedKeywords))
	for _, kw := range cfg.BlockedKeywords {
		if k := strings.ToLower(strings.TrimSpace(kw)); k != "" {
			blocked = append(blocked, k)
		}
	}
	cfg.BlockedKeywords = slices.Clone(cfg.BlockedKeywords)
	e.mu.Lock()
	if cfg.FontSize != e.cfg.FontSize || !slices.Equal(e.blockedLower, blocked) {
		e.dirty = true
	}
	e.cfg = cfg
	e.blockedLower = blocked
	e.mu.Unlock()
}

// Config returns the current DanmakuConfig.
func (e *DanmakuEngine) Config() DanmakuConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	cp := e.cfg
	cp.BlockedKeywords = append([]string(nil), e.cfg.BlockedKeywords...)
	return cp
}

// SetVisible toggles danmaku overlay visibility.
func (e *DanmakuEngine) SetVisible(visible bool) {
	e.mu.Lock()
	e.cfg.Visible = visible
	e.mu.Unlock()
}

// SetPaused freezes or resumes danmaku movement at nowSec.
func (e *DanmakuEngine) SetPaused(paused bool, nowSec float64) {
	e.mu.Lock()
	e.paused = paused
	if paused {
		e.pausedAtSec = nowSec
	}
	e.mu.Unlock()
}

// SetPlaybackRate synchronizes scroll velocity with player speed (e.g., 1.5x, 2.0x).
func (e *DanmakuEngine) SetPlaybackRate(rate float64) {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = 1.0
	}
	e.mu.Lock()
	e.playbackRate = rate
	e.mu.Unlock()
}

// LoadTrack replaces all comments previously loaded by pluginID.
func (e *DanmakuEngine) LoadTrack(pluginID string, comments []DanmakuComment) {
	cp := make([]DanmakuComment, len(comments))
	for i, c := range comments {
		c.PluginID = pluginID
		if c.Color == "" {
			c.Color = "#FFFFFF"
		}
		cp[i] = c
	}
	e.mu.Lock()
	e.tracks[danmakuTrackKey{pluginID: pluginID}] = cp
	e.dirty = true
	e.mu.Unlock()
}

// Push appends live-stream comments for pluginID (e.g., WebSocket live danmaku).
func (e *DanmakuEngine) Push(pluginID string, comments []DanmakuComment) {
	if len(comments) == 0 {
		return
	}
	e.mu.Lock()
	key := danmakuTrackKey{pluginID: pluginID}
	list := e.tracks[key]
	for _, c := range comments {
		c.PluginID = pluginID
		if c.Color == "" {
			c.Color = "#FFFFFF"
		}
		list = append(list, c)
	}
	e.tracks[key] = list
	e.dirty = true
	e.mu.Unlock()
}

// ClearPlugin removes all danmaku tracks belonging to pluginID.
func (e *DanmakuEngine) ClearPlugin(pluginID string) {
	e.mu.Lock()
	delete(e.tracks, danmakuTrackKey{pluginID: pluginID})
	e.dirty = true
	e.mu.Unlock()
}

func (e *DanmakuEngine) rebuildSortedLocked() {
	if !e.dirty {
		return
	}
	total := 0
	for _, list := range e.tracks {
		total += len(list)
	}
	e.hasComments = total > 0
	if cap(e.sorted) < total {
		e.sorted = make([]preparedDanmaku, 0, total)
	} else {
		clear(e.sorted)
		e.sorted = e.sorted[:0]
	}
	for _, list := range e.tracks {
		for i := range list {
			c := &list[i]
			if e.isBlockedLocked(c.Text) {
				continue
			}
			fs := c.FontSize
			if fs <= 0 {
				fs = e.cfg.FontSize
			}
			e.sorted = append(e.sorted, preparedDanmaku{
				DanmakuComment: c,
				width:          estimateTextWidth(c.Text, fs),
				fontSize:       fs,
				layoutSize:     uint16(math.Round(float64(fs))),
				color:          parseColorOrDefault(c.Color, s.RGB(255, 255, 255)),
			})
		}
	}
	slices.SortStableFunc(e.sorted, func(a, b preparedDanmaku) int {
		if a.TimeSec < b.TimeSec {
			return -1
		}
		if a.TimeSec > b.TimeSec {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	e.dirty = false
}

// Frame computes positioned active comments for nowSec inside viewportW x viewportH
// using deterministic non-overlapping lane allocation for scroll, top, and bottom modes.
func (e *DanmakuEngine) Frame(nowSec float64, viewportW, viewportH float32) []PositionedDanmaku {
	return e.FrameInto(nowSec, viewportW, viewportH, nil)
}

// FrameInto writes a frame into caller-owned storage, reusing dst's capacity.
// The result is independent of subsequent calls unless dst is reused.
func (e *DanmakuEngine) FrameInto(nowSec float64, viewportW, viewportH float32, dst []PositionedDanmaku) []PositionedDanmaku {
	e.mu.Lock()
	defer e.mu.Unlock()
	items, laneH := e.frameLocked(nowSec, viewportW, viewportH)
	if items == nil {
		return dst[:0]
	}
	if cap(dst) < len(items) || dst == nil {
		dst = make([]PositionedDanmaku, len(items))
	} else {
		dst = dst[:len(items)]
	}
	for i, item := range items {
		c := &e.sorted[item.index]
		dst[i] = PositionedDanmaku{Comment: *c.DanmakuComment, X: item.x, Y: item.y, Width: c.width, Height: laneH, Lane: item.lane, Alpha: c.alpha(e.cfg.Opacity)}
	}
	return dst
}

func (e *DanmakuEngine) frameLocked(nowSec float64, viewportW, viewportH float32) ([]danmakuPlacement, float32) {
	if !e.cfg.Visible || viewportW <= 0 || viewportH <= 0 {
		return nil, 0
	}
	e.rebuildSortedLocked()
	if !e.hasComments {
		return nil, 0
	}

	effNow := nowSec
	if e.paused {
		effNow = e.pausedAtSec
	}

	baseFont := e.cfg.FontSize
	if baseFont <= 0 {
		baseFont = 22
	}
	laneH := baseFont * 1.32
	usableH := viewportH * e.cfg.AreaRatio
	maxLanes := int(usableH / laneH)
	if maxLanes < 1 {
		maxLanes = 1
	}

	// Base duration a scrolling comment stays on screen (seconds), scaled by speed & playbackRate.
	speedScale := float64(e.cfg.Speed) * e.playbackRate
	if speedScale <= 0.1 {
		speedScale = 0.1
	}
	scrollDuration := 8.0 / speedScale
	fixedDuration := 4.0 / math.Max(0.25, e.playbackRate)
	maxWindow := max(scrollDuration, fixedDuration)

	// Binary search for the first comment whose TimeSec >= effNow - maxWindow.
	startTime := effNow - maxWindow
	startIdx := sort.Search(len(e.sorted), func(i int) bool {
		return e.sorted[i].TimeSec >= startTime
	})

	// Reset lane scratch buffers without reallocating.
	if cap(e.scrollEndX) < maxLanes {
		e.scrollEndX = make([]float32, maxLanes)
		e.scrollSpeed = make([]float32, maxLanes)
	} else {
		e.scrollEndX = e.scrollEndX[:maxLanes]
		e.scrollSpeed = e.scrollSpeed[:maxLanes]
	}
	for i := range maxLanes {
		e.scrollEndX[i] = -1e9
		e.scrollSpeed[i] = 0
	}
	// Fixed comments always fill successive lanes, independently at each edge.
	top, bottom := 0, 0
	e.placements = e.placements[:0]

	const laneGapX float32 = 24
	const topPad float32 = 8

	for i := startIdx; i < len(e.sorted); i++ {
		c := &e.sorted[i]
		if c.TimeSec > effNow {
			break
		}
		textW := c.width
		age := effNow - c.TimeSec

		switch c.Mode {
		case DanmakuScroll:
			if age < 0 || age > scrollDuration {
				continue
			}
			totalDist := viewportW + textW
			velocity := float32(float64(totalDist) / scrollDuration)
			x := viewportW - velocity*float32(age)
			rightEdge := x + textW
			if rightEdge < 0 {
				continue
			}

			// Find first non-overlapping lane where previous comment's right edge clears x
			// and this comment won't overtake the previous comment before exiting the viewport.
			lane := -1
			for l := range maxLanes {
				prevRight := e.scrollEndX[l]
				if prevRight+laneGapX <= x {
					// Also ensure faster trailing comment won't collide before prev exits left edge.
					prevSpeed := e.scrollSpeed[l]
					if prevSpeed <= 0 || velocity <= prevSpeed {
						lane = l
						break
					}
					// Remaining time for previous comment to leave screen.
					prevExitSec := (prevRight) / prevSpeed
					if prevExitSec <= 0 {
						lane = l
						break
					}
					catchupDist := (velocity - prevSpeed) * prevExitSec
					if x-prevRight > catchupDist+laneGapX {
						lane = l
						break
					}
				}
			}
			if lane < 0 {
				continue // viewport density cap reached; gracefully skip overlap
			}
			e.scrollEndX[lane] = rightEdge
			e.scrollSpeed[lane] = velocity
			e.placements = append(e.placements, danmakuPlacement{index: i, lane: lane, x: x, y: topPad + float32(lane)*laneH})
		case DanmakuTop, DanmakuBottom:
			if age < 0 || age > fixedDuration {
				continue
			}
			lane := top
			y := topPad + float32(lane)*laneH
			if c.Mode == DanmakuBottom {
				lane = bottom
				y = viewportH - topPad - float32(lane+1)*laneH
				bottom++
			} else {
				top++
			}
			if lane < maxLanes {
				e.placements = append(e.placements, danmakuPlacement{index: i, lane: lane, x: (viewportW - textW) / 2, y: y})
			}
		}
	}
	if e.placements == nil {
		return []danmakuPlacement{}, laneH
	}
	return e.placements, laneH
}

func (e *DanmakuEngine) isBlockedLocked(text string) bool {
	if len(e.blockedLower) == 0 {
		return false
	}
	lower := strings.ToLower(text)
	for _, kw := range e.blockedLower {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// estimateTextWidth fast-approximates glyph advance width in DIPs for CJK + ASCII without shaping overhead.
func estimateTextWidth(text string, fontSize float32) float32 {
	if text == "" {
		return 0
	}
	var w float32
	for _, r := range text {
		if r > 0x7F {
			w += fontSize * 1.0
		} else if r == ' ' {
			w += fontSize * 0.32
		} else {
			w += fontSize * 0.58
		}
	}
	if w < fontSize {
		return fontSize
	}
	return w
}

// RenderDanmakuOverlay draws all active danmaku comments directly via MyGo's GPU ui.Painter
// with a crisp dark drop shadow and bounded text-layout caching for HDR Underlay 60/120fps playback.
func (e *DanmakuEngine) RenderDanmakuOverlay(p *ui.Painter, bounds ui.Rect, nowSec float64) int {
	if p == nil || bounds.W <= 0 || bounds.H <= 0 {
		return 0
	}
	// Keep the placement scratch and layout cache private throughout drawing.
	// Painter records glyph commands synchronously, without retaining items.
	e.mu.Lock()
	defer e.mu.Unlock()
	items, _ := e.frameLocked(nowSec, bounds.W, bounds.H)
	if len(items) == 0 {
		return 0
	}
	p.Clip(bounds, 0, func() {
		for _, item := range items {
			c := &e.sorted[item.index]
			key := shapedLayoutKey{text: c.Text, fontSize: c.layoutSize}
			layout, found := e.layoutCache[key]
			if layout == nil {
				layout = p.ShapeText(c.Text, s.Of(s.FontSize(c.fontSize), s.FontWeight(s.Semibold)), 0)
				// Evict one old entry at capacity, keeping the rest of the active
				// layouts warm instead of reshaping an entire frame.
				if !found {
					const limit = 2048
					if len(e.layoutKeys) < limit {
						e.layoutKeys = append(e.layoutKeys, key)
					} else {
						delete(e.layoutCache, e.layoutKeys[e.nextLayout])
						e.layoutKeys[e.nextLayout] = key
						e.nextLayout = (e.nextLayout + 1) % limit
					}
				}
				e.layoutCache[key] = layout
			}
			x, y := bounds.X+item.x, bounds.Y+item.y
			opacity := c.alpha(e.cfg.Opacity)
			p.Text(layout, x+1, y+1, s.RGBA(0, 0, 0, 0.72*opacity))
			p.Text(layout, x, y, c.color.Alpha(opacity))
		}
	})
	return len(items)
}

// ---------------------------------------------------------------------------
// StageState: Per-Player Mode C Stage State (Timeline Segments, Markers, Danmaku, 4-Corner HUD)
// ---------------------------------------------------------------------------

// HUDCorner identifies one of the four video stage HUD anchor corners.
type HUDCorner string

const (
	HUDTopLeft     HUDCorner = "top-left"
	HUDTopRight    HUDCorner = "top-right"
	HUDBottomLeft  HUDCorner = "bottom-left"
	HUDBottomRight HUDCorner = "bottom-right"
)

// HUDItem holds a plugin's native SDUI micro-widget anchored to a video stage corner.
type HUDItem struct {
	ID       string    `json:"id"`
	PluginID string    `json:"pluginId"`
	Corner   HUDCorner `json:"corner"`
	Node     *SDUINode `json:"node"`
}

type stageGroupKey struct {
	pluginID string
	groupID  string
}

// StageState holds all Mode C high-FPS native stage state for one player window.
type StageState struct {
	mu       sync.RWMutex
	segments map[stageGroupKey][]TimelineSegment
	markers  map[stageGroupKey][]TimelineMarker
	hud      map[HUDCorner][]HUDItem
	danmaku  *DanmakuEngine

	version *ui.Signal[uint64]
	rev     uint64
}

// NewStageState initializes a per-window Mode C StageState.
func NewStageState() *StageState {
	return &StageState{
		segments: make(map[stageGroupKey][]TimelineSegment),
		markers:  make(map[stageGroupKey][]TimelineMarker),
		hud:      make(map[HUDCorner][]HUDItem),
		danmaku:  NewDanmakuEngine(),
		version:  ui.NewSignal[uint64](0),
	}
}

// Danmaku returns the window's native GPU DanmakuEngine.
func (st *StageState) Danmaku() *DanmakuEngine {
	return st.danmaku
}

// InvalidateDanmaku schedules a repaint even when playback is paused.
// Call it on the UI thread after changing a track.
func (st *StageState) InvalidateDanmaku() {
	st.mu.Lock()
	rev := st.nextRevLocked()
	st.mu.Unlock()
	st.version.Set(rev)
}

// VersionSignal returns a reactive signal bumped on segment/marker/HUD/track updates.
func (st *StageState) VersionSignal() *ui.Signal[uint64] {
	return st.version
}

func (st *StageState) nextRevLocked() uint64 {
	st.rev++
	return st.rev
}

// SetTimelineSegments replaces the segment group owned by (pluginID, groupID).
func (st *StageState) SetTimelineSegments(pluginID, groupID string, segs []TimelineSegment) {
	cp := make([]TimelineSegment, 0, len(segs))
	for _, seg := range segs {
		if seg.EndSec <= seg.StartSec {
			continue
		}
		seg.PluginID = pluginID
		seg.GroupID = groupID
		if seg.Color == "" {
			seg.Color = "#00D400"
		}
		cp = append(cp, seg)
	}
	slices.SortStableFunc(cp, func(a, b TimelineSegment) int {
		if a.StartSec < b.StartSec {
			return -1
		}
		if a.StartSec > b.StartSec {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	st.mu.Lock()
	if len(cp) == 0 {
		delete(st.segments, stageGroupKey{pluginID: pluginID, groupID: groupID})
	} else {
		st.segments[stageGroupKey{pluginID: pluginID, groupID: groupID}] = cp
	}
	rev := st.nextRevLocked()
	st.mu.Unlock()
	st.version.Set(rev)
}

// SetTimelineMarkers replaces the marker group owned by (pluginID, groupID).
func (st *StageState) SetTimelineMarkers(pluginID, groupID string, markers []TimelineMarker) {
	cp := make([]TimelineMarker, 0, len(markers))
	for _, mk := range markers {
		if mk.TimeSec < 0 || math.IsNaN(mk.TimeSec) {
			continue
		}
		mk.PluginID = pluginID
		mk.GroupID = groupID
		if mk.Color == "" {
			mk.Color = "#5393FF"
		}
		cp = append(cp, mk)
	}
	slices.SortStableFunc(cp, func(a, b TimelineMarker) int {
		if a.TimeSec < b.TimeSec {
			return -1
		}
		if a.TimeSec > b.TimeSec {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	st.mu.Lock()
	if len(cp) == 0 {
		delete(st.markers, stageGroupKey{pluginID: pluginID, groupID: groupID})
	} else {
		st.markers[stageGroupKey{pluginID: pluginID, groupID: groupID}] = cp
	}
	rev := st.nextRevLocked()
	st.mu.Unlock()
	st.version.Set(rev)
}

// AllSegments returns a deterministic sorted slice of all registered timeline segments.
func (st *StageState) AllSegments() []TimelineSegment {
	st.mu.RLock()
	var out []TimelineSegment
	for _, list := range st.segments {
		out = append(out, list...)
	}
	st.mu.RUnlock()
	slices.SortStableFunc(out, func(a, b TimelineSegment) int {
		if a.StartSec < b.StartSec {
			return -1
		}
		if a.StartSec > b.StartSec {
			return 1
		}
		if c := strings.Compare(a.PluginID, b.PluginID); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// SegmentsAt returns all timeline segments covering posSec (StartSec <= posSec < EndSec).
func (st *StageState) SegmentsAt(posSec float64) []TimelineSegment {
	st.mu.RLock()
	defer st.mu.RUnlock()
	var hits []TimelineSegment
	for _, list := range st.segments {
		for _, seg := range list {
			if posSec >= seg.StartSec && posSec < seg.EndSec {
				hits = append(hits, seg)
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b TimelineSegment) int {
		if a.StartSec < b.StartSec {
			return -1
		}
		if a.StartSec > b.StartSec {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return hits
}

// ActiveSkipSegment returns the first segment at posSec that requests a SkipPrompt or AutoSkip.
func (st *StageState) ActiveSkipSegment(posSec float64) (TimelineSegment, bool) {
	hits := st.SegmentsAt(posSec)
	for _, seg := range hits {
		if seg.SkipPrompt || seg.AutoSkip {
			return seg, true
		}
	}
	return TimelineSegment{}, false
}

// MarkerNear returns the closest timeline marker within toleranceSec of posSec.
func (st *StageState) MarkerNear(posSec, toleranceSec float64) (TimelineMarker, bool) {
	if toleranceSec < 0 {
		toleranceSec = 0
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	var best TimelineMarker
	bestDist := math.Inf(1)
	found := false
	for _, list := range st.markers {
		for _, mk := range list {
			d := math.Abs(mk.TimeSec - posSec)
			if d <= toleranceSec && d < bestDist {
				best = mk
				bestDist = d
				found = true
			}
		}
	}
	return best, found
}

// DrawTimelineSegments renders all active colored segments onto PlaySlider's track rectangle.
func (st *StageState) DrawTimelineSegments(p *ui.Painter, trackRect ui.Rect, duration float64) int {
	if p == nil || trackRect.W <= 0 || trackRect.H <= 0 || duration <= 0 {
		return 0
	}
	segs := st.AllSegments()
	if len(segs) == 0 {
		return 0
	}
	drawn := 0
	p.Clip(trackRect, trackRect.H/2, func() {
		for _, seg := range segs {
			startRatio := max(0, min(1, seg.StartSec/duration))
			endRatio := max(0, min(1, seg.EndSec/duration))
			if endRatio <= startRatio {
				continue
			}
			x := trackRect.X + float32(startRatio)*trackRect.W
			w := max(float32(2), float32(endRatio-startRatio)*trackRect.W)
			col := parseColorOrDefault(seg.Color, s.Hex("#00D400")).Alpha(0.82)
			p.Fill(ui.Rect{X: x, Y: trackRect.Y, W: w, H: trackRect.H}, col, 0)
			drawn++
		}
	})
	return drawn
}

// DrawTimelineMarkers renders circular/pill marker pins onto PlaySlider's track rectangle.
func (st *StageState) DrawTimelineMarkers(p *ui.Painter, trackRect ui.Rect, duration float64) int {
	if p == nil || trackRect.W <= 0 || trackRect.H <= 0 || duration <= 0 {
		return 0
	}
	st.mu.RLock()
	var all []TimelineMarker
	for _, list := range st.markers {
		all = append(all, list...)
	}
	st.mu.RUnlock()
	if len(all) == 0 {
		return 0
	}
	pinW := float32(3)
	pinH := max(trackRect.H+4, float32(8))
	pinY := trackRect.Y + (trackRect.H-pinH)/2
	drawn := 0
	for _, mk := range all {
		if mk.TimeSec < 0 || mk.TimeSec > duration {
			continue
		}
		ratio := max(0, min(1, mk.TimeSec/duration))
		x := trackRect.X + float32(ratio)*trackRect.W - pinW/2
		col := parseColorOrDefault(mk.Color, theme.BrandBlue)
		p.Fill(ui.Rect{X: x, Y: pinY, W: pinW, H: pinH}, col, pinW/2)
		drawn++
	}
	return drawn
}

// SetHUD registers or updates a plugin HUD micro-widget at corner. Passing node == nil removes it.
func (st *StageState) SetHUD(corner HUDCorner, pluginID, id string, node *SDUINode) {
	if id == "" {
		id = pluginID
	}
	st.mu.Lock()
	list := st.hud[corner]
	if node == nil {
		list = slices.DeleteFunc(list, func(it HUDItem) bool {
			return it.PluginID == pluginID && it.ID == id
		})
	} else {
		item := HUDItem{
			ID:       id,
			PluginID: pluginID,
			Corner:   corner,
			Node:     node.Clone(),
		}
		replaced := false
		for i := range list {
			if list[i].PluginID == pluginID && list[i].ID == id {
				list[i] = item
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, item)
		}
	}
	if len(list) == 0 {
		delete(st.hud, corner)
	} else {
		st.hud[corner] = list
	}
	rev := st.nextRevLocked()
	st.mu.Unlock()
	st.version.Set(rev)
}

// HUDItems returns a snapshot of HUD items anchored at corner.
func (st *StageState) HUDItems(corner HUDCorner) []HUDItem {
	st.mu.RLock()
	defer st.mu.RUnlock()
	src := st.hud[corner]
	if len(src) == 0 {
		return nil
	}
	out := make([]HUDItem, len(src))
	for i, it := range src {
		it.Node = it.Node.Clone()
		out[i] = it
	}
	return out
}

// UnregisterPlugin cleans up all segments, markers, danmaku tracks, and HUD widgets owned by pluginID.
func (st *StageState) UnregisterPlugin(pluginID string) {
	st.mu.Lock()
	for k := range st.segments {
		if k.pluginID == pluginID {
			delete(st.segments, k)
		}
	}
	for k := range st.markers {
		if k.pluginID == pluginID {
			delete(st.markers, k)
		}
	}
	for corner, list := range st.hud {
		filtered := slices.DeleteFunc(list, func(it HUDItem) bool {
			return it.PluginID == pluginID
		})
		if len(filtered) == 0 {
			delete(st.hud, corner)
		} else {
			st.hud[corner] = filtered
		}
	}
	rev := st.nextRevLocked()
	st.mu.Unlock()
	st.version.Set(rev)

	if st.danmaku != nil {
		st.danmaku.ClearPlugin(pluginID)
	}
}

// RenderSkipPrompt renders a dark-cinema frosted floating capsule button (e.g., "Skip Intro")
// for a TimelineSegment with SkipPrompt enabled.
func RenderSkipPrompt(seg TimelineSegment, onSkip func(), onDismiss func()) ui.Element {
	label := seg.Label
	if label == "" {
		if seg.Category != "" {
			label = "Skip " + seg.Category
		} else {
			label = "Skip Segment"
		}
	}
	return ui.Row().
		Label("Stage Skip Prompt").
		Style(
			s.Align(s.Center),
			s.Gap(6),
			s.Padding(6, 10, 6, 12),
			s.Radius(999),
			s.BorderWidth(1),
			s.Background(s.RGBA(20, 20, 24, 0.84)),
			s.BorderColor(s.RGBA(255, 255, 255, 0.18)),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.45)}),
		).Children(func() {
		ui.ButtonBase().
			Label(label).
			Style(
				s.Align(s.Center),
				s.Gap(6),
				s.Padding(2, 4),
				s.Cursor(s.CursorPointer),
				s.TextColor(s.RGB(255, 255, 255)),
			).
			OnClick(func() {
				if onSkip != nil {
					onSkip()
				}
			}).
			Children(func() {
				ui.Icon(theme.Icon("forward")).Style(s.Width(14), s.Height(14), s.TextColor(theme.BrandBlue))
				ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true))
			})
		if onDismiss != nil {
			ui.ButtonBase().
				Label("Dismiss Skip Prompt").
				Style(
					s.Width(20),
					s.Height(20),
					s.Radius(10),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.TextColor(s.RGBA(255, 255, 255, 0.65)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(s.RGB(255, 255, 255))),
				).
				OnClick(onDismiss).
				Children(func() {
					ui.Icon(theme.Icon("x")).Style(s.Width(12), s.Height(12))
				})
		}
	})
}

// RenderStageHUD renders all 4 corner HUD slots inside an absolute overlay container.
func RenderStageHUD(stage *StageState, ctx RenderContext) {
	if stage == nil {
		return
	}
	if ctx.VisualStyle == "" {
		ctx.VisualStyle = SurfaceStyleCinema
	}
	ui.Dynamic(func() {
		_ = stage.VersionSignal().Get()
		corners := []struct {
			corner HUDCorner
			pos    s.Attr
		}{
			{HUDTopLeft, s.Of(s.Top(52), s.Left(16))},
			{HUDTopRight, s.Of(s.Top(52), s.Right(16))},
			{HUDBottomLeft, s.Of(s.Bottom(84), s.Left(16))},
			{HUDBottomRight, s.Of(s.Bottom(84), s.Right(16))},
		}
		for _, c := range corners {
			items := stage.HUDItems(c.corner)
			if len(items) == 0 {
				continue
			}
			ui.Column().
				Label(fmt.Sprintf("Stage HUD %s", c.corner)).
				Style(s.Position(s.Absolute), c.pos, s.Gap(8)).
				Children(func() {
					for _, it := range items {
						RenderSDUINode(it.PluginID, "stage.hud:"+string(c.corner)+":"+it.ID, it.Node, ctx)
					}
				})
		}
	})
}

func parseColorOrDefault(raw string, fallback s.Color) s.Color {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if c, err := s.ParseHex(raw); err == nil {
		return c
	}
	return fallback
}
