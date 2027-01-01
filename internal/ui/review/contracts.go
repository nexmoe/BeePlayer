package review

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	corereview "github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// TimecodeDisplayMode selects what the Studio bottom timecode pill displays.
type TimecodeDisplayMode uint8

const (
	TCDisplaySource  TimecodeDisplayMode = iota // Embedded SMPTE source timecode (01:14:25:12)
	TCDisplayElapsed                            // Elapsed clip duration (00:02:18.42)
	TCDisplayFrames                             // Absolute 0-based frame number (Frame 3322)
)

// Next cycles through Source TC -> Elapsed -> Frames -> Source TC.
func (m TimecodeDisplayMode) Next() TimecodeDisplayMode {
	return (m + 1) % 3
}

// Label returns a concise badge tag for the active display mode.
func (m TimecodeDisplayMode) Label() string {
	switch m {
	case TCDisplayElapsed:
		return "ELAPSED"
	case TCDisplayFrames:
		return "FRAMES"
	default:
		return "TC"
	}
}

// GuideAspect names an aspect-ratio framing guide preset.
type GuideAspect string

const (
	GuideAspectNone GuideAspect = "none"
	GuideAspect239  GuideAspect = "2.39:1"
	GuideAspect200  GuideAspect = "2.00:1"
	GuideAspect185  GuideAspect = "1.85:1"
	GuideAspect169  GuideAspect = "16:9"
	GuideAspect43   GuideAspect = "4:3"
	GuideAspect11   GuideAspect = "1:1"
	GuideAspect916  GuideAspect = "9:16"
)

// AllGuideAspects lists all supported aspect presets in display order.
var AllGuideAspects = []GuideAspect{
	GuideAspectNone,
	GuideAspect239,
	GuideAspect200,
	GuideAspect185,
	GuideAspect169,
	GuideAspect43,
	GuideAspect11,
	GuideAspect916,
}

// Ratio returns the numeric width/height ratio, or 0 for GuideAspectNone.
func (a GuideAspect) Ratio() float64 {
	switch a {
	case GuideAspect239:
		return 2.39
	case GuideAspect200:
		return 2.0
	case GuideAspect185:
		return 1.85
	case GuideAspect169:
		return 16.0 / 9.0
	case GuideAspect43:
		return 4.0 / 3.0
	case GuideAspect11:
		return 1.0
	case GuideAspect916:
		return 9.0 / 16.0
	default:
		return 0
	}
}

// GuideDimOpacities lists the preset dimming levels for letterbox/pillarbox mask bars.
var GuideDimOpacities = []float32{0.25, 0.50, 0.75, 1.0}

// GuideConfig controls the non-destructive framing, safe-area, and composition overlay.
type GuideConfig struct {
	Aspect     GuideAspect
	DimOpacity float32 // 0.25, 0.50, 0.75, or 1.0
	ActionSafe bool    // 90% Action Safe box
	TitleSafe  bool    // 80% Title Safe box
	Thirds     bool    // Rule-of-thirds grid
	Crosshair  bool    // Center crosshair reticle
}

// Active reports whether any framing guide element should be painted.
func (g GuideConfig) Active() bool {
	return (g.Aspect != "" && g.Aspect != GuideAspectNone) || g.ActionSafe || g.TitleSafe || g.Thirds || g.Crosshair
}

// DefaultGuideConfig returns a sensible default config when toggling guides on.
func DefaultGuideConfig() GuideConfig {
	return GuideConfig{
		Aspect:     GuideAspectNone,
		DimOpacity: 0.50,
	}
}

// LoupeSample holds the live pixel color sample under the cursor for the Pixel Loupe HUD.
type LoupeSample struct {
	Visible       bool
	NormX         float64
	NormY         float64
	R8, G8, B8    uint8
	R10, G10, B10 uint16
	RF, GF, BF    float32
	Nits          float64
	IsHDR         bool
	ChannelMode   compare.Channel
}

// DrawTool identifies the active vector annotation tool on the video canvas.
type DrawTool string

const (
	DrawToolPen     DrawTool = DrawTool(store.ShapePen)
	DrawToolArrow   DrawTool = DrawTool(store.ShapeArrow)
	DrawToolRect    DrawTool = DrawTool(store.ShapeRect)
	DrawToolEllipse DrawTool = DrawTool(store.ShapeEllipse)
)

// AllDrawTools lists available drawing tools in toolbar order.
var AllDrawTools = []DrawTool{
	DrawToolPen,
	DrawToolArrow,
	DrawToolRect,
	DrawToolEllipse,
}

// Shape converts a DrawTool to its persistence store.Shape equivalent.
func (t DrawTool) Shape() store.Shape {
	switch t {
	case DrawToolArrow:
		return store.ShapeArrow
	case DrawToolRect:
		return store.ShapeRect
	case DrawToolEllipse:
		return store.ShapeEllipse
	default:
		return store.ShapePen
	}
}

// DrawState holds the active frame's non-destructive vector drawing session,
// synchronized bidirectionally with store.VectorDrawing JSON.
type DrawState struct {
	Active      bool
	Tool        DrawTool
	Color       string  // hex string, e.g. "#FF3B30"
	StrokeWidth float64 // normalized [0..1] relative to video width, e.g. 0.004
	Drawings    []store.VectorDrawing
	UndoStack   [][]store.VectorDrawing
	RedoStack   [][]store.VectorDrawing
}

// NewDrawState initializes a ready-to-use DrawState with pro review defaults.
func NewDrawState() DrawState {
	return DrawState{
		Tool:        DrawToolArrow,
		Color:       DrawColorSwatches[0],
		StrokeWidth: 0.004,
	}
}

func cloneDrawings(src []store.VectorDrawing) []store.VectorDrawing {
	if len(src) == 0 {
		return nil
	}
	out := make([]store.VectorDrawing, len(src))
	for i, d := range src {
		d.Points = append([]store.Point(nil), d.Points...)
		out[i] = d
	}
	return out
}

// Commit appends a completed drawing and pushes the previous state onto UndoStack.
func (d *DrawState) Commit(item store.VectorDrawing) {
	d.UndoStack = append(d.UndoStack, cloneDrawings(d.Drawings))
	d.RedoStack = nil
	d.Drawings = append(cloneDrawings(d.Drawings), item)
}

// Undo reverts the last committed drawing action.
func (d *DrawState) Undo() bool {
	if len(d.UndoStack) == 0 {
		return false
	}
	d.RedoStack = append(d.RedoStack, cloneDrawings(d.Drawings))
	last := len(d.UndoStack) - 1
	d.Drawings = d.UndoStack[last]
	d.UndoStack = d.UndoStack[:last]
	return true
}

// Redo reapplies the last undone drawing action.
func (d *DrawState) Redo() bool {
	if len(d.RedoStack) == 0 {
		return false
	}
	d.UndoStack = append(d.UndoStack, cloneDrawings(d.Drawings))
	last := len(d.RedoStack) - 1
	d.Drawings = d.RedoStack[last]
	d.RedoStack = d.RedoStack[:last]
	return true
}

// Clear removes all drawings on the active frame while preserving undo history.
func (d *DrawState) Clear() {
	if len(d.Drawings) == 0 {
		return
	}
	d.UndoStack = append(d.UndoStack, cloneDrawings(d.Drawings))
	d.RedoStack = nil
	d.Drawings = nil
}

// ToJSON serializes the current drawings to store.Marker.DrawingJSON format.
func (d DrawState) ToJSON() (string, error) {
	if len(d.Drawings) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(d.Drawings)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// LoadJSON replaces the current drawings from a store.Marker.DrawingJSON payload.
func (d *DrawState) LoadJSON(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		d.Drawings = nil
		d.UndoStack = nil
		d.RedoStack = nil
		return nil
	}
	// Validate via store.Marker.Drawings() so schema invariants match identically.
	parsed, err := (store.Marker{DrawingJSON: raw}).Drawings()
	if err != nil {
		return err
	}
	d.Drawings = parsed
	d.UndoStack = nil
	d.RedoStack = nil
	return nil
}

// ExportFormat enumerates the supported NLE and review report export formats.
type ExportFormat string

const (
	ExportFCPXML         ExportFormat = "fcpxml"
	ExportPremiereXML    ExportFormat = "premiere_xml"
	ExportEDL            ExportFormat = "edl"
	ExportResolveCSV     ExportFormat = "resolve_csv"
	ExportOTIO           ExportFormat = "otio"
	ExportHTMLReport     ExportFormat = "html_report"
	ExportMarkdownReport ExportFormat = "md_report"
)

// ExportFormatMeta describes a display entry in NLE Export menus.
type ExportFormatMeta struct {
	Format      ExportFormat
	Label       string
	SubtitleKey string
	TitleKey    string
	Ext         string
}

// AllExportFormats lists all supported NLE interchange and offline report formats.
var AllExportFormats = []ExportFormatMeta{
	{Format: ExportFCPXML, Label: "FCPXML 1.10", TitleKey: "review.export.fcpxml", SubtitleKey: "review.export.fcpxmlHint", Ext: ".fcpxml"},
	{Format: ExportPremiereXML, Label: "Premiere XMEML", TitleKey: "review.export.premiereXML", SubtitleKey: "review.export.premiereHint", Ext: ".xml"},
	{Format: ExportEDL, Label: "CMX 3600 EDL", TitleKey: "review.export.edl", SubtitleKey: "review.export.edlHint", Ext: ".edl"},
	{Format: ExportResolveCSV, Label: "DaVinci Markers CSV", TitleKey: "review.export.resolveCSV", SubtitleKey: "review.export.resolveHint", Ext: ".csv"},
	{Format: ExportOTIO, Label: "OpenTimelineIO", TitleKey: "review.export.otio", SubtitleKey: "review.export.otioHint", Ext: ".otio"},
	{Format: ExportHTMLReport, Label: "Offline HTML Report", TitleKey: "review.export.htmlReport", SubtitleKey: "review.export.htmlHint", Ext: ".html"},
	{Format: ExportMarkdownReport, Label: "Markdown Report", TitleKey: "review.export.markdownReport", SubtitleKey: "review.export.markdownHint", Ext: ".md"},
}

// TimelineMarkerTick is a media-relative marker pin without its drawing payload.
type TimelineMarkerTick struct {
	ID         string
	FrameNum   int64
	TimeSec    float64
	ColorLabel string
	Category   string
	Body       string
}

// HUDState aggregates all live Pro Review Studio HUD state read by the top bar,
// bottom transport bar, popovers, and overlays.
type HUDState struct {
	WorkspaceMode corereview.WorkspaceMode

	// Playback & Timecode
	ClipName     string
	ClipTitle    string
	ClipCodec    string
	ClipWidth    int
	ClipHeight   int
	Timecode     string              // Formatted SMPTE TC e.g. "01:14:25:12"
	ElapsedSec   float64             // Media-relative playback position in seconds
	DurationSec  float64             // Total media duration in seconds
	FrameNum     int64               // 0-based media frame number
	Rate         timecode.Rate       // Media frame rate (Num/Den/DropFrame)
	SourceTC     timecode.Source     // Extracted source start TC & reel
	DisplayMode  TimecodeDisplayMode // Source TC / Elapsed / Frames
	ShuttleSpeed float64             // Negative for reverse (-4x..-1x), 0 paused, positive (+1x..+8x)
	Playing      bool
	VideoWidth   int
	VideoHeight  int
	CodecLabel   string // e.g. "ProRes 422 HQ"
	FPSLabel     string // e.g. "23.976"

	// In/Out Marks
	HasIn    bool
	HasOut   bool
	InFrame  int64
	OutFrame int64
	InSec    float64
	OutSec   float64 // Exclusive frame boundary, like OutFrame.

	// Color & LUT Pipeline
	ColorPreset     color.Preset
	RangeOverride   color.RangeOverride
	SourceColor     color.ColorInfo
	TechLUTPath     string
	TechLUTName     string
	CreativeLUTPath string
	CreativeLUTName string
	LUTBypass       bool
	ExposureEV      float64 // [-4.0 .. +4.0]
	Temperature     float64 // [-1.0 .. +1.0]
	Tint            float64 // [-1.0 .. +1.0]
	LUTStrength     float64 // [0.0 .. 1.0]
	ChannelSolo     compare.Channel
	LUTLibrary      []lut.Entry

	// Viewport Zoom & Pan
	ZoomLevel float64 // 0 = Fit, 1.0 = 100%, 2.0 = 200%, 4.0 = 400%
	PanX      float64 // normalized [-1..1]
	PanY      float64 // normalized [-1..1]

	// Overlays & Tools
	Guides            GuideConfig
	CompareActive     bool
	CompareSession    compare.Session
	CompareNameA      string
	CompareNameB      string
	ScopesActive      bool
	ScopesOptions     extman.HDRScopesOptions
	ScopesModes       []extman.HDRScopeMode
	AudioMeterEnabled bool
	AudioMeterFrame   mpv.AudioMeterFrame
	AudioSoloMask     uint32
	AudioMuteMask     uint32
	DrawActive        bool
	LoupeActive       bool
	Loupe             LoupeSample
	MarkersPaneOpen   bool
	MarkerCount       int
	TimelineMarkers   []TimelineMarkerTick
}

// EffectiveRate returns s.Rate if valid, falling back to 24 fps NDF.
func (h HUDState) EffectiveRate() timecode.Rate {
	if err := h.Rate.Validate(); err == nil {
		return h.Rate
	}
	return timecode.Rate{Num: 24, Den: 1, DropFrame: false}
}

// VideoAspect returns VideoWidth/VideoHeight or 16:9 when unknown.
func (h HUDState) VideoAspect() float64 {
	if h.VideoWidth > 0 && h.VideoHeight > 0 {
		return float64(h.VideoWidth) / float64(h.VideoHeight)
	}
	return 16.0 / 9.0
}

// FormattedTimecodeReadout formats the primary timecode pill text according to DisplayMode.
func (h HUDState) FormattedTimecodeReadout() string {
	switch h.DisplayMode {
	case TCDisplayFrames:
		return fmt.Sprintf("F %06d", max(int64(0), h.FrameNum))
	case TCDisplayElapsed:
		sec := max(0.0, h.ElapsedSec)
		hrs := int(sec) / 3600
		mins := (int(sec) % 3600) / 60
		rem := sec - float64(hrs*3600+mins*60)
		return fmt.Sprintf("%02d:%02d:%05.2f", hrs, mins, rem)
	default:
		if strings.TrimSpace(h.Timecode) != "" {
			return h.Timecode
		}
		tc, err := timecode.FromFrames(h.FrameNum, h.EffectiveRate())
		if err != nil {
			return "00:00:00:00"
		}
		return tc.String()
	}
}

// TechSpecSummary returns the concise Studio top-bar technical spec pill text.
func (h HUDState) TechSpecSummary() string {
	var parts []string
	if badge := h.SourceColor.SummaryBadge(); badge != "" {
		parts = append(parts, badge)
	}
	if h.CodecLabel != "" {
		parts = append(parts, h.CodecLabel)
	}
	if h.FPSLabel != "" {
		parts = append(parts, h.FPSLabel+" fps")
	} else if err := h.Rate.Validate(); err == nil {
		fps := float64(h.Rate.Num) / float64(h.Rate.Den)
		if h.Rate.Den == 1 {
			parts = append(parts, fmt.Sprintf("%d fps", h.Rate.Num))
		} else {
			parts = append(parts, fmt.Sprintf("%.3f fps", fps))
		}
	}
	return strings.Join(parts, " · ")
}

// ActiveLUTLabel returns the display name shown inside the LUT quick pill.
func (h HUDState) ActiveLUTLabel() string {
	switch {
	case h.TechLUTName != "" && h.CreativeLUTName != "":
		return h.TechLUTName + " + " + h.CreativeLUTName
	case h.TechLUTName != "":
		return h.TechLUTName
	case h.CreativeLUTName != "":
		return h.CreativeLUTName
	default:
		return "No LUT"
	}
}

// HUDActions defines all UI callbacks invoked by Studio HUD bars, popovers, and overlays.
// Every callback is optional (nil-safe) so standalone components and tests stay ergonomic.
type HUDActions struct {
	OnSwitchMode           func(mode corereview.WorkspaceMode)
	OnCycleTimecodeDisplay func()
	OnJumpTimecode         func(jump timecode.Jump)
	OnSeekSeconds          func(sec float64)
	OnUpdateClipNotes      func(notes string)

	OnShuttleReverse func()
	OnShuttleStop    func()
	OnShuttleForward func()
	OnStepFrame      func(delta int)

	OnMarkIn      func()
	OnMarkOut     func()
	OnClearInOut  func()
	OnSaveSubclip func()
	OnQuickMarker func()

	OnSelectColorPreset   func(preset color.Preset)
	OnSelectRangeOverride func(levels color.RangeOverride)

	OnSelectTechLUT     func(path string)
	OnSelectCreativeLUT func(path string)
	OnToggleLUTBypass   func()
	OnToggleLUTFavorite func(path string, fav bool)
	OnSetExposureEV     func(ev float64)
	OnSetTemperature    func(temp float64)
	OnSetTint           func(tint float64)
	OnSetLUTStrength    func(strength float64)
	OnSetChannelSolo    func(ch compare.Channel)

	OnSetZoom   func(zoom float64)
	OnSetPan    func(panX, panY float64)
	OnResetZoom func()

	OnUpdateGuides func(cfg GuideConfig)

	OnToggleCompare func()
	OnUpdateCompare func(session compare.Session)
	OnCloseCompare  func()

	OnToggleScopes func()
	OnUpdateScopes func(opts extman.HDRScopesOptions, modes []extman.HDRScopeMode)
	OnPopOutScopes func()

	OnToggleAudioMeter  func()
	OnToggleChannelSolo func(channelIdx int)
	OnToggleChannelMute func(channelIdx int)

	OnToggleDraw        func()
	OnToggleLoupe       func()
	OnToggleMarkersPane func()
}

// MarkersPaneActions defines callbacks for the right sidebar「批注与标记」pane.
type MarkersPaneActions struct {
	OnSeekToFrame    func(frame int64, timeSec float64)
	OnCreateMarker   func(m store.Marker)
	OnToggleResolved func(markerID string, resolved bool)
	OnDeleteMarker   func(markerID string)
	OnDeleteSubclip  func(subclipID string)
	OnExport         func(format ExportFormat)
}

// CullSourceItem describes a local volume, SD card, or VFS remote source shown in
// the Studio Culling Workbench navigation rail.
type CullSourceItem struct {
	ID       string
	Name     string
	Icon     image.Image
	Kind     vfs.SourceKind
	RootPath string
	Badge    string // e.g. "SD", "LOCAL", "SMB", "R2", "S3", "WebDAV"
}

// CullEntry combines a VFS directory entry with its persisted review store.Clip metadata
// and pre-aggregated subclip/marker counts for fast technical card rendering.
type CullEntry struct {
	Entry        vfs.Entry
	Clip         store.Clip
	SubclipCount int
	MarkerCount  int
	Thumbnail    *ui.Bitmap
}

// CullChangeNotifier is an optional CullHost capability. Re-list the matching
// directory to pick up new metadata and thumbnails. Existing entries stay immutable.
type CullChangeNotifier interface {
	SubscribeChanges(fn func(sourceID, dir string)) (unsubscribe func())
}

// CullHost bridges the Studio Culling Workbench to Wave 1's vfs, store, lut, and export layers.
type CullHost interface {
	ListSources(ctx context.Context) ([]CullSourceItem, error)
	ListDirectory(ctx context.Context, sourceID, dirPath string) ([]CullEntry, error)
	UpdateClips(ctx context.Context, clipIDs []string, changes store.ClipChanges) error
	OpenInStudio(clip store.Clip)
	ListLUTs() []lut.Entry
	ExportBundle(ctx context.Context, format ExportFormat, bundle export.ExportBundle) error
}
