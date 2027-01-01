package mainwin

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// cinemaScrimGradient renders the smooth dark bottom-to-top cinema vignette scrim.
// MyGo linear gradients follow CSS angles where 0deg points upward (At: 0 = bottom, At: 1 = top).
var cinemaScrimGradient = ui.LinearGradient{
	Angle: 0,
	Stops: []ui.GradientStop{
		{Color: s.RGBA(0, 0, 0, 0.72), At: 0},
		{Color: s.RGBA(0, 0, 0, 0.36), At: 0.55},
		{Color: s.Transparent, At: 1},
	},
}

var cinemaBtnTransition = &ui.Transition{
	Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
	Colors:    true,
	Pose:      true,
}

// CinemaSpeedPresets lists the playback speeds exposed in the cinema speed popover.
var CinemaSpeedPresets = components.SpeedPresets

// CinemaOSCMode describes the responsive density tier of the cinema bottom control bar.
type CinemaOSCMode int

const (
	CinemaOSCModeWide        CinemaOSCMode = iota // stageWidth >= 560
	CinemaOSCModeMedium                           // 440 <= stageWidth < 560
	CinemaOSCModeNarrow                           // 360 <= stageWidth < 440
	CinemaOSCModeUltraNarrow                      // stageWidth < 360
)

const (
	cinemaOSCWideBreakpoint   = float32(560)
	cinemaOSCMediumBreakpoint = float32(440)
	cinemaOSCNarrowBreakpoint = float32(360)

	cinemaSpeedPopoverDefaultW         = float32(332)
	cinemaQuickSettingsPopoverDefaultW = float32(272)
	cinemaChaptersPopoverDefaultW      = float32(300)
	cinemaVolumePopoverDefaultW        = float32(190)
	cinemaPopoverEdgeMargin            = float32(8)
)

// CinemaOSCLayout holds the responsive layout parameters derived from the live Video Stage width.
type CinemaOSCLayout struct {
	Mode                  CinemaOSCMode
	IsBigScreen           bool
	PadX                  float32
	OverscanPadX          float32
	OverscanPadY          float32
	RowGap                float32
	LeftGap               float32
	RightGap              float32
	ClusterGap            float32
	PlayBtnSize           float32
	PlayIconSize          float32
	IconBtnSize           float32
	IconSize              float32
	HitSlop               float32
	TimeFontSize          float32
	TimePadX              float32
	SpeedFontSize         float32
	ChapterFontSize       float32
	ProgressIdleHeight    float32
	ProgressFocusedHeight float32
	ShowTotalTime         bool
	ShowChapter           bool
	ShowSpeed             bool
	ShowPlaylist          bool
	ShowPrev              bool
	ShowNext              bool
}

// ComputeCinemaOSCLayout returns the responsive density tier, spacing, sizing, and progressive
// disclosure flags for the bottom cinema OSC bar at the given live Video Stage width.
// All Row 2 icon buttons share an identical square hit box and icon size per tier so
// every playback control aligns on the exact same optical baseline.
func ComputeCinemaOSCLayout(stageWidth float32) CinemaOSCLayout {
	return ComputeCinemaOSCLayoutForBigScreen(stageWidth, platform.IsTVOrBigScreen())
}

// ComputeCinemaOSCLayoutForBigScreen computes OSC metrics for desktop or 10-foot TV / Big Screen mode.
func ComputeCinemaOSCLayoutForBigScreen(stageWidth float32, bigScreen bool) CinemaOSCLayout {
	return ComputeCinemaOSCLayoutForPlatform(stageWidth, bigScreen, false)
}

// ComputeCinemaOSCLayoutForPlatform computes OSC metrics for desktop, 10-foot TV, or mobile touch screens.
// On mobile touch screens (390–466 DIP phones, 669–951 DIP unfolded inner displays, landscape phones),
// every button guarantees an effective touch hit target of at least 44×44 DIP (btnSize + 2*hitSlop >= 44)
// while scaling spacing cleanly without crowding or clipping.
func ComputeCinemaOSCLayoutForPlatform(stageWidth float32, bigScreen, mobileTouch bool) CinemaOSCLayout {
	var lay CinemaOSCLayout
	switch {
	case stageWidth <= 0 || stageWidth >= cinemaOSCWideBreakpoint:
		lay = CinemaOSCLayout{
			Mode:                  CinemaOSCModeWide,
			PadX:                  20,
			RowGap:                10,
			LeftGap:               8,
			RightGap:              6,
			ClusterGap:            10,
			PlayBtnSize:           32,
			PlayIconSize:          18,
			IconBtnSize:           32,
			IconSize:              18,
			HitSlop:               4,
			TimeFontSize:          12.5,
			TimePadX:              5,
			SpeedFontSize:         13,
			ChapterFontSize:       12.5,
			ProgressIdleHeight:    3.5,
			ProgressFocusedHeight: 5,
			ShowTotalTime:         true,
			ShowChapter:           true,
			ShowSpeed:             true,
			ShowPlaylist:          true,
			ShowPrev:              true,
			ShowNext:              true,
		}
	case stageWidth >= cinemaOSCMediumBreakpoint:
		lay = CinemaOSCLayout{
			Mode:                  CinemaOSCModeMedium,
			PadX:                  14,
			RowGap:                11,
			LeftGap:               6,
			RightGap:              5,
			ClusterGap:            8,
			PlayBtnSize:           30,
			PlayIconSize:          17,
			IconBtnSize:           30,
			IconSize:              17,
			HitSlop:               3,
			TimeFontSize:          12,
			TimePadX:              4,
			SpeedFontSize:         12,
			ChapterFontSize:       12,
			ProgressIdleHeight:    3.5,
			ProgressFocusedHeight: 5,
			ShowTotalTime:         true,
			ShowChapter:           false,
			ShowSpeed:             true,
			ShowPlaylist:          true,
			ShowPrev:              false,
			ShowNext:              true,
		}
	case stageWidth >= cinemaOSCNarrowBreakpoint:
		lay = CinemaOSCLayout{
			Mode:                  CinemaOSCModeNarrow,
			PadX:                  12,
			RowGap:                11,
			LeftGap:               5,
			RightGap:              5,
			ClusterGap:            8,
			PlayBtnSize:           28,
			PlayIconSize:          16,
			IconBtnSize:           28,
			IconSize:              16,
			HitSlop:               2,
			TimeFontSize:          12,
			TimePadX:              4,
			SpeedFontSize:         12,
			ChapterFontSize:       12,
			ProgressIdleHeight:    3.5,
			ProgressFocusedHeight: 5,
			ShowTotalTime:         false,
			ShowChapter:           false,
			ShowSpeed:             false,
			ShowPlaylist:          true,
			ShowPrev:              false,
			ShowNext:              true,
		}
	default:
		lay = CinemaOSCLayout{
			Mode:                  CinemaOSCModeUltraNarrow,
			PadX:                  10,
			RowGap:                10,
			LeftGap:               4,
			RightGap:              4,
			ClusterGap:            10,
			PlayBtnSize:           26,
			PlayIconSize:          16,
			IconBtnSize:           26,
			IconSize:              16,
			HitSlop:               1,
			TimeFontSize:          11.5,
			TimePadX:              3,
			SpeedFontSize:         11.5,
			ChapterFontSize:       11.5,
			ProgressIdleHeight:    3.5,
			ProgressFocusedHeight: 5,
			ShowTotalTime:         false,
			ShowChapter:           false,
			ShowSpeed:             false,
			ShowPlaylist:          false,
			ShowPrev:              false,
			ShowNext:              true,
		}
	}

	if mobileTouch && !bigScreen {
		if stageWidth >= cinemaOSCNarrowBreakpoint {
			lay.ShowSpeed = true
		}
		switch lay.Mode {
		case CinemaOSCModeWide:
			lay.PlayBtnSize = 40
			lay.PlayIconSize = 20
			lay.IconBtnSize = 38
			lay.IconSize = 19
			lay.HitSlop = 4 // 38 + 8 = 46 DIP hit target
			lay.LeftGap = 8
			lay.RightGap = 8
			lay.RowGap = 12
		case CinemaOSCModeMedium:
			// iPhone Duo folded cover (466×678) & larger portrait phones
			lay.PlayBtnSize = 36
			lay.PlayIconSize = 19
			lay.IconBtnSize = 36
			lay.IconSize = 18
			lay.HitSlop = 4 // 36 + 8 = 44 DIP hit target
			lay.PadX = 14
			lay.LeftGap = 6
			lay.RightGap = 6
			lay.ClusterGap = 8
			lay.RowGap = 12
		case CinemaOSCModeNarrow:
			// Standard narrow portrait phones (390–430 DIP)
			lay.PlayBtnSize = 36
			lay.PlayIconSize = 18
			lay.IconBtnSize = 36
			lay.IconSize = 18
			lay.HitSlop = 4 // 36 + 8 = 44 DIP hit target
			lay.PadX = 12
			lay.LeftGap = 4
			lay.RightGap = 4
			lay.ClusterGap = 6
			lay.RowGap = 12
		default:
			lay.PlayBtnSize = 34
			lay.PlayIconSize = 17
			lay.IconBtnSize = 34
			lay.IconSize = 17
			lay.HitSlop = 5 // 34 + 10 = 44 DIP hit target
			lay.PadX = 10
			lay.LeftGap = 4
			lay.RightGap = 4
			lay.ClusterGap = 6
		}
		return lay
	}

	if !bigScreen {
		return lay
	}

	tk := studio.ResolveLayoutTokens(true, stageWidth)
	scale14 := func(v float32) float32 {
		return float32(math.Round(float64(v * tvOSCScaleFactor)))
	}
	ovX, ovY := ComputeTVOverscanPadding(stageWidth, 0)
	lay.IsBigScreen = true
	lay.OverscanPadX = max(tk.OSC.PadX, ovX)
	lay.OverscanPadY = max(tk.OSC.PadBottom, ovY)
	lay.PadX = max(lay.PadX, lay.OverscanPadX)
	lay.RowGap = scale14(lay.RowGap)
	lay.LeftGap = scale14(lay.LeftGap)
	lay.RightGap = scale14(lay.RightGap)
	lay.ClusterGap = scale14(lay.ClusterGap)
	lay.PlayBtnSize = tk.OSC.PlayBtnSize
	lay.PlayIconSize = 36
	lay.IconBtnSize = tk.OSC.BtnSize
	lay.IconSize = 28
	lay.HitSlop = scale14(lay.HitSlop)
	lay.TimeFontSize = tk.OSC.TimeFontSize
	lay.TimePadX = 10
	lay.SpeedFontSize = tk.OSC.TimeFontSize
	lay.ChapterFontSize = tk.OSC.ChapterFontSize
	lay.ProgressIdleHeight = tk.OSC.ScrubberIdleH
	lay.ProgressFocusedHeight = tk.OSC.ScrubberFocusH
	return lay
}

func clampCinemaPopoverWidth(preferred, stageWidth float32) float32 {
	if stageWidth <= 0 {
		return preferred
	}
	avail := stageWidth - 2*cinemaPopoverEdgeMargin
	if avail <= 0 {
		return preferred
	}
	return min(preferred, avail)
}

// FormatCinemaTime uses M:SS below one hour and H:MM:SS for longer positions.
func FormatCinemaTime(sec float64) string {
	return components.FormatPlaybackTime(sec, false, false)
}

// FormatCinemaRightTime formats duration or remaining time compactly:
// M:SS / -M:SS when duration < 1 hour (e.g. "7:26" or "-7:22"),
// and H:MM:SS / -H:MM:SS when duration >= 1 hour (e.g. "2:10:00" or "-1:05:00").
func FormatCinemaRightTime(pos, dur, speed float64, showRemaining, scaleRemaining bool) string {
	return formatCinemaRightTime(pos, dur, speed, showRemaining, scaleRemaining, false)
}

func formatCinemaRightTime(pos, dur, speed float64, showRemaining, scaleRemaining, milliseconds bool) string {
	if dur <= 0 || math.IsNaN(dur) || math.IsInf(dur, 0) {
		return components.FormatPlaybackTime(0, false, milliseconds)
	}
	includeHours := math.Floor(dur) >= 3600
	if !showRemaining {
		return components.FormatPlaybackTime(dur, includeHours, milliseconds)
	}
	rem := max(0, dur-pos)
	if scaleRemaining && speed > 0 {
		rem /= speed
	}
	return "-" + components.FormatPlaybackTime(rem, includeHours, milliseconds)
}

// FormatCinemaTimeDisplay returns the primary (elapsed or -remaining) and total
// formatted timestamps for the Row 2 playback time readout (`primary / total`).
func FormatCinemaTimeDisplay(pos, dur, speed float64, showRemaining, scaleRemaining bool) (primary, total string) {
	return formatCinemaTimeDisplay(pos, dur, speed, showRemaining, scaleRemaining, false)
}

func formatCinemaTimeDisplay(pos, dur, speed float64, showRemaining, scaleRemaining, milliseconds bool) (primary, total string) {
	hasDur := dur > 0 && !math.IsNaN(dur) && !math.IsInf(dur, 0)
	includeHours := hasDur && math.Floor(dur) >= 3600
	if hasDur {
		total = components.FormatPlaybackTime(dur, includeHours, milliseconds)
	} else {
		total = components.FormatPlaybackTime(0, false, milliseconds)
	}
	if showRemaining {
		return formatCinemaRightTime(pos, dur, speed, true, scaleRemaining, milliseconds), total
	}
	return components.FormatPlaybackTime(pos, includeHours, milliseconds), total
}

// FormatCinemaSpeed formats playback speed for display (e.g. "1.0x", "1.25x", "2.0x").
func FormatCinemaSpeed(speed float64) string {
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1.0
	}
	rounded := math.Round(speed*100) / 100
	if math.Abs(rounded*10-math.Round(rounded*10)) < 0.001 {
		return fmt.Sprintf("%.1fx", rounded)
	}
	return fmt.Sprintf("%.2fx", rounded)
}

func cinemaVolumeIconName(volume float64, muted bool) string {
	if muted || volume <= 0 {
		return "cinema-volume-mute"
	}
	if volume < 50 {
		return "cinema-volume-low"
	}
	return "cinema-volume"
}

func currentChapterTitle(snap player.Snapshot) (string, bool) {
	if len(snap.Chapters) == 0 {
		return "", false
	}
	var ch model.Chapter
	var found bool
	if cur, ok := components.ChapterAtTime(snap.Chapters, snap.Position); ok {
		ch = cur
		found = true
	} else if snap.CurrentChapterIndex >= 0 && snap.CurrentChapterIndex < len(snap.Chapters) {
		ch = snap.Chapters[snap.CurrentChapterIndex]
		found = true
	} else {
		ch = snap.Chapters[0]
		found = true
	}
	if !found {
		return "", false
	}
	title := strings.TrimSpace(ch.Title)
	if title == "" {
		title = i18n.Tf("player.chapterNumber", map[string]any{"index": ch.Index + 1})
	}
	return title, true
}

func currentPlaylistIndex(snap player.Snapshot) int {
	if snap.CurrentPlaylistIndex >= 0 && snap.CurrentPlaylistIndex < len(snap.Playlist) {
		return snap.CurrentPlaylistIndex
	}
	for i, it := range snap.Playlist {
		if it.IsCurrent || it.IsPlaying {
			return i
		}
	}
	return -1
}

func adjacentPlaylistItem(snap player.Snapshot, delta int) (model.PlaylistItem, bool) {
	n := len(snap.Playlist)
	if n <= 1 {
		return model.PlaylistItem{}, false
	}
	idx := currentPlaylistIndex(snap)
	if idx < 0 {
		return model.PlaylistItem{}, false
	}
	target := idx + delta
	if target >= 0 && target < n {
		return snap.Playlist[target], true
	}
	if snap.PlaylistLoop {
		target = (target%n + n) % n
		return snap.Playlist[target], true
	}
	return model.PlaylistItem{}, false
}

func playlistItemDisplayTitle(it model.PlaylistItem) string {
	if t := strings.TrimSpace(it.Title); t != "" {
		return player.FormatEpisodeDisplayTitle(t)
	}
	if it.Filename != "" {
		return filepath.Base(it.Filename)
	}
	return ""
}

func activeTrackSummary(tracks []model.Track, selectedID int, offLabel string) string {
	if selectedID <= 0 {
		return offLabel
	}
	for _, tr := range tracks {
		if tr.ID == selectedID {
			if t := strings.TrimSpace(tr.Title); t != "" {
				return t
			}
			if l := strings.TrimSpace(tr.Lang); l != "" {
				return strings.ToUpper(l)
			}
			return i18n.Tf("player.trackNumber", map[string]any{"id": tr.ID})
		}
	}
	return i18n.Tf("player.trackNumber", map[string]any{"id": selectedID})
}

// renderCinemaBottomOSC renders BeePlayer's signature bottom-scrim cinema control bar:
//   - Smooth bottom-to-top dark gradient scrim anchored flush at bottom
//   - Row 1: Clean edge-to-edge full-width PlaySlider (circular white knob)
//   - Row 2 Left:  [Prev] -> Play/Pause -> [Next] -> Speaker/Volume -> Playback Time (smart compact format) -> [Optional Current Chapter >]
//   - Row 2 Right: [Network Rate] -> [Source] -> [Agent] -> [Speed] -> [Playlist] -> Settings -> Fullscreen -> Sidebar
//   - Progressive disclosure & responsive spacing driven by live Video Stage width so controls never collide.
func (w *MainWindow) renderCinemaBottomOSC(stageSize ui.Reader[ui.Size]) {
	w.renderOSCBarWithReplace(stageSize, func() {
		w.renderBuiltinCinemaBottomOSC(stageSize)
	})
}

func (w *MainWindow) renderBuiltinCinemaBottomOSC(stageSize ui.Reader[ui.Size]) {
	ctx := ui.Current()
	winSize := ctx.Size()
	safeArea := ctx.SafeArea()

	bar := ui.Column().
		Label("Bottom Playback Controls").
		IgnoreInput(func() bool {
			return !w.shouldShowFadeableControls() || w.isBigScreen() && w.bigScreen.minimalAdjustSig.Get().Kind != TVAdjustNone
		}).
		OnHover(func(in bool) {
			if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
				return
			}
			w.setControlsHovered(in)
		}).
		OnPointerMove(func(_, _ float32) {
			if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
				return
			}
			if !w.cropActiveSig.Peek() {
				w.fadeInControlsFromPointerMove()
			}
		}).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Left(0), s.Right(0), s.Bottom(0),
			s.Width(s.Fill),
			s.MinHeight(102),
			s.Justify(s.End),
			ui.GradientFill(cinemaScrimGradient),
			s.Dynamic(func() s.Attr { return ui.Animate(w.palette().Appearance.Transition(fadeTransition)) }),
		))

	w.bigScreen.controlSize = bar.Size()
	stageWidth := ui.NewMemo(func() float32 {
		if stageSize != nil {
			if sw := stageSize.Get().Width; sw > 0 {
				return sw
			}
		}
		return winSize.Get().Width
	})
	stageHeight := ui.NewMemo(func() float32 {
		if stageSize != nil {
			if sh := stageSize.Get().Height; sh > 0 {
				return sh
			}
		}
		return winSize.Get().Height
	})
	layout := ui.NewMemo(func() CinemaOSCLayout {
		return ComputeCinemaOSCLayoutForPlatform(stageWidth.Get(), w.isBigScreen(), w.isMobileChrome())
	})
	timeline := ui.NewMemo(func() bool { return w.structSnapSig.Get().CanSeek() })

	bar.Style(s.Dynamic(func() s.Attr {
		lay := layout.Get()
		// MainWindow renders full-bleed edge-to-edge under SafeArea; apply clean single
		// SafeArea insets here so OSC stays above the Home Indicator and landscape notch.
		safe := safeArea.Get()
		padTop := float32(26)
		padLeft := lay.PadX + max(float32(0), safe.Left)
		padRight := lay.PadX + max(float32(0), safe.Right)
		padBottom := float32(14) + max(float32(0), safe.Bottom)
		if w.isMobileChrome() && !lay.IsBigScreen {
			_, right, bottom, left := ComputeMobilePlayerOuterInsets(stageWidth.Get(), stageHeight.Get(), safe)
			padTop = 20
			padLeft = left
			padRight = right
			padBottom = bottom
		} else if lay.IsBigScreen {
			ovX, ovY := ComputeTVOverscanPadding(stageWidth.Get(), stageHeight.Get())
			padLeft = max(padLeft, ovX)
			padRight = max(padRight, ovX)
			padBottom = max(padBottom, max(lay.OverscanPadY, ovY))
		}
		attrs := []s.Attr{
			s.Padding(padTop, padRight, padBottom, padLeft),
			s.Gap(w.palette().Appearance.Spacing(lay.RowGap)),
		}
		minimalActive := w.bigScreen.minimalAdjustSig != nil && w.bigScreen.minimalAdjustSig.Get().Kind != TVAdjustNone
		if w.shouldShowFadeableControls() && !minimalActive {
			attrs = append(attrs, s.Opacity(w.hdrSurfaceDimFactor()), s.Y(0))
		} else {
			attrs = append(attrs, s.Opacity(0), s.Y(8))
		}
		return s.Of(attrs...)
	}))

	iconMetrics := func() (float32, float32, float32) {
		lay := layout.Get()
		return lay.IconBtnSize, lay.IconSize, lay.HitSlop
	}

	hasPlaylist := ui.NewMemo(func() bool {
		return len(w.structSnapSig.Get().Playlist) > 0
	})
	hasMultiPlaylist := ui.NewMemo(func() bool {
		return len(w.structSnapSig.Get().Playlist) > 1
	})

	renderBuiltinPrev := func() {
		ui.Show(func() bool {
			return hasMultiPlaylist.Get() && layout.Get().ShowPrev
		}, func() {
			w.cinemaIconButton(cinemaIconButtonOpts{
				Label: i18n.T("osc.previousItem"),
				TooltipFunc: func() string {
					if item, ok := adjacentPlaylistItem(w.structSnapSig.Get(), -1); ok {
						if title := playlistItemDisplayTitle(item); title != "" {
							return i18n.Tf("osc.previousItemWithTitle", map[string]any{"title": title})
						}
					}
					return i18n.T("osc.previousItem")
				},
				IconFunc: func() *ui.SVG { return theme.StyledIcon("prev", w.palette().Appearance) },
				SizeFunc: iconMetrics,
				DisabledFunc: func() bool {
					_, ok := adjacentPlaylistItem(w.structSnapSig.Get(), -1)
					return !ok
				},
				Color: s.RGBA(255, 255, 255, 0.94),
				OnClick: func() {
					if w.core != nil {
						_ = w.core.PlaylistPrev()
					}
				},
			})
		})
	}
	renderBuiltinPlay := func() {
		isPlaying := func() bool { return w.structSnapSig.Get().State == model.StatePlaying }
		w.cinemaIconButton(cinemaIconButtonOpts{
			Label:   i18n.T("osc.playOrPause"),
			Primary: true,
			TooltipFunc: func() string {
				if isPlaying() {
					return i18n.T("common.pause")
				}
				return i18n.T("common.play")
			},
			IconFunc: func() *ui.SVG {
				if isPlaying() {
					return theme.StyledIcon("cinema-pause", w.palette().Appearance)
				}
				return theme.StyledIcon("cinema-play", w.palette().Appearance)
			},
			SizeFunc: func() (float32, float32, float32) {
				l := layout.Get()
				if l.IsBigScreen {
					return l.PlayBtnSize, l.PlayIconSize, l.HitSlop
				}
				return iconMetrics()
			},
			Color: s.RGBA(255, 255, 255, 0.94),
			OnClick: func() {
				if w.core != nil {
					_ = w.core.TogglePause()
				}
			},
		})
	}
	renderBuiltinNext := func() {
		ui.Show(func() bool {
			return hasMultiPlaylist.Get() && layout.Get().ShowNext
		}, func() {
			w.cinemaIconButton(cinemaIconButtonOpts{
				Label: i18n.T("osc.nextItem"),
				TooltipFunc: func() string {
					if item, ok := adjacentPlaylistItem(w.structSnapSig.Get(), +1); ok {
						if title := playlistItemDisplayTitle(item); title != "" {
							return i18n.Tf("osc.nextItemWithTitle", map[string]any{"title": title})
						}
					}
					return i18n.T("osc.nextItem")
				},
				IconFunc: func() *ui.SVG { return theme.StyledIcon("next", w.palette().Appearance) },
				SizeFunc: iconMetrics,
				DisabledFunc: func() bool {
					_, ok := adjacentPlaylistItem(w.structSnapSig.Get(), +1)
					return !ok
				},
				Color: s.RGBA(255, 255, 255, 0.94),
				OnClick: func() {
					if w.core != nil {
						_ = w.core.PlaylistNext()
					}
				},
			})
		})
	}
	renderBuiltinPlaylist := func() {
		ui.Show(func() bool {
			return hasPlaylist.Get() && layout.Get().ShowPlaylist
		}, func() {
			w.cinemaIconButton(cinemaIconButtonOpts{
				Label: i18n.T("osc.playlist"),
				TooltipFunc: func() string {
					snap := w.structSnapSig.Get()
					if total := len(snap.Playlist); total > 1 {
						if idx := currentPlaylistIndex(snap); idx >= 0 {
							return fmt.Sprintf("%s (%d/%d)", i18n.T("osc.playlist"), idx+1, total)
						}
					}
					return i18n.T("osc.playlist")
				},
				IconFunc: func() *ui.SVG { return theme.StyledIcon("playlist", w.palette().Appearance) },
				SizeFunc: iconMetrics,
				ActiveFunc: func() bool {
					return w.isSidebarShowingTracked(appuib.SidebarPlaylist)
				},
				Color: s.RGBA(255, 255, 255, 0.94),
				OnClick: func() {
					w.toggleSidebarTab(appuib.SidebarPlaylist)
				},
			})
		})
	}
	renderBuiltinFullscreen := func() {
		if w.isMobileChrome() {
			w.cinemaIconButton(cinemaIconButtonOpts{
				Label: i18n.T("osc.fullScreen"),
				TooltipFunc: func() string {
					if w.isMobileFullscreenActive() {
						return i18n.T("osc.exitFullScreen")
					}
					return i18n.T("osc.fullScreen")
				},
				IconFunc: func() *ui.SVG {
					if w.isMobileFullscreenActive() {
						return theme.StyledIcon("cinema-exit-fs", w.palette().Appearance)
					}
					return theme.StyledIcon("cinema-fullscreen", w.palette().Appearance)
				},
				SizeFunc:   iconMetrics,
				ActiveFunc: w.isMobileFullscreenActive,
				Color:      s.RGBA(255, 255, 255, 0.94),
				OnClick:    w.toggleMobileSmartFullscreen,
			})
			return
		}
		w.cinemaIconButton(cinemaIconButtonOpts{
			Label: i18n.T("osc.fullScreen"),
			TooltipFunc: func() string {
				if w.isFullScreenSig.Get() {
					return i18n.T("osc.exitFullScreen")
				}
				return i18n.T("osc.fullScreen")
			},
			IconFunc: func() *ui.SVG {
				if w.isFullScreenSig.Get() {
					return theme.StyledIcon("cinema-exit-fs", w.palette().Appearance)
				}
				return theme.StyledIcon("cinema-fullscreen", w.palette().Appearance)
			},
			SizeFunc:   iconMetrics,
			ActiveFunc: w.isFullScreenSig.Get,
			Color:      s.RGBA(255, 255, 255, 0.94),
			OnClick: func() {
				if w.actions.ToggleFullScreen != nil {
					w.actions.ToggleFullScreen(w.core)
				} else {
					w.ToggleFullScreen()
				}
			},
		})
	}
	renderSpeed := func() {
		ui.Show(func() bool {
			return timeline.Get() && layout.Get().ShowSpeed
		}, func() {
			w.renderCinemaSpeedControl(iconMetrics, stageWidth)
		})
	}

	bar.Children(func() {
		w.renderCinemaTimelineRow(layout, timeline)

		// Row 2: True single-row flex layout — Left cluster (Flex 1, MinWidth 0, ClipX) | Right cluster (NoShrink)
		// Supports main.osc.left / main.osc.right mutations + 4-tier responsive overflow collapsing.
		ui.Row().
			Label("Bottom Controls Row").
			Style(s.Dynamic(func() s.Attr {
				lay := layout.Get()
				return s.Of(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(lay.ClusterGap),
				)
			})).
			Children(func() {
				// Memoize resolved & partitioned left/right OSC clusters so they recompute only when
				// plugin mutations or responsive tier breakpoints change (never on 10Hz Position ticks).
				type oscPluginPartition struct {
					hasRegistry bool
					leftItems   []pluginui.ResolvedItem
					rightItems  []pluginui.ResolvedItem
					overflow    []pluginui.ResolvedItem
				}
				partition := ui.NewMemoFunc(func() oscPluginPartition {
					_ = w.pluginUISig.Get()
					_ = w.pluginRegRev.Get()
					reg, _, _, _ := w.pluginDeps()
					if reg == nil {
						return oscPluginPartition{}
					}
					maxL, maxR := ComputeCinemaOSCPluginBudget(stageWidth.Get())
					evalCtx := w.pluginEvalContext()
					leftBuiltins := []pluginui.BuiltinItem{
						{ID: "prev", AnchorID: pluginui.AnchorMainOSCBackward},
						{ID: anchorMainOSCPlay, AnchorID: pluginui.AnchorMainOSCPlayPause},
						{ID: "next", AnchorID: pluginui.AnchorMainOSCForward},
						{ID: "volume", AnchorID: pluginui.AnchorMainOSCVolume},
						{ID: "time", AnchorID: pluginui.AnchorMainOSCTime},
						{ID: "chapter", AnchorID: anchorMainOSCChapter},
					}
					rightBuiltins := []pluginui.BuiltinItem{
						{ID: "speed", AnchorID: anchorMainOSCSpeed},
						{ID: "playlist", AnchorID: anchorMainOSCPlaylist},
						// Preserve the placement anchor for existing plugins.
						{ID: "subtitles", AnchorID: pluginui.AnchorMainOSCSubtitles},
						{ID: "settings", AnchorID: pluginui.AnchorMainOSCSettings},
						{ID: "fullscreen", AnchorID: pluginui.AnchorMainOSCFullscreen},
						{ID: "sidebar", AnchorID: pluginui.AnchorMainOSCSidebar},
					}
					resL := reg.ResolveSlot(pluginui.SlotMainOSCLeft, leftBuiltins, evalCtx)
					resR := reg.ResolveSlot(pluginui.SlotMainOSCRight, rightBuiltins, evalCtx)
					visL, ovL := pluginui.PartitionOverflow(resL.Items, maxL)
					visR, ovR := pluginui.PartitionOverflow(resR.Items, maxR)
					var ov []pluginui.ResolvedItem
					if len(ovL) > 0 {
						ov = append(ov, ovL...)
					}
					if len(ovR) > 0 {
						ov = append(ov, ovR...)
					}
					return oscPluginPartition{
						hasRegistry: true,
						leftItems:   visL,
						rightItems:  visR,
						overflow:    ov,
					}
				}, nil)

				// Left Cluster: [Prev] -> Play/Pause -> [Next] -> Speaker/Volume -> Playback Time -> Optional Current Chapter >
				ui.Row().
					Style(s.Dynamic(func() s.Attr {
						lay := layout.Get()
						// Leave room for the first button's TV focus scale inside ClipX.
						var focusInset s.Attr
						if lay.IsBigScreen {
							focusInset = s.Padding(0, 0, 0, 4)
						}
						return s.Of(
							focusInset,
							s.Grow(1),
							s.Basis(0),
							s.Shrink(1),
							s.MinWidth(0),
							s.Overflow(s.ClipX),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Gap(lay.LeftGap),
						)
					})).
					Children(func() {
						ui.Dynamic(func() {
							p := partition.Get()
							if !p.hasRegistry {
								renderBuiltinPrev()
								renderBuiltinPlay()
								renderBuiltinNext()
								w.renderCinemaVolumeControl(layout, stageWidth)
								if timeline.Get() {
									timeBtn := w.renderCinemaTimeDisplay(layout)
									w.renderCinemaChapterButton(layout, stageWidth, timeBtn)
								}
								return
							}
							var timeBtn ui.Element
							for _, it := range p.leftItems {
								if it.IsBuiltin() {
									switch it.AnchorID {
									case pluginui.AnchorMainOSCBackward:
										renderBuiltinPrev()
									case pluginui.AnchorMainOSCPlayPause:
										renderBuiltinPlay()
									case pluginui.AnchorMainOSCForward:
										renderBuiltinNext()
									case pluginui.AnchorMainOSCVolume:
										w.renderCinemaVolumeControl(layout, stageWidth)
									case pluginui.AnchorMainOSCTime:
										if timeline.Get() {
											timeBtn = w.renderCinemaTimeDisplay(layout)
										}
									case anchorMainOSCChapter:
										if timeBtn.Valid() {
											w.renderCinemaChapterButton(layout, stageWidth, timeBtn)
										}
									}
									for _, aug := range it.Augments {
										if badge := strings.TrimSpace(aug.Surface.Badge); badge != "" {
											renderPluginBadgePill(badge, w.palette().Accent)
										}
									}
								} else if it.Mutation != nil {
									w.renderOSCPluginButton(pluginui.SlotMainOSCLeft, it, iconMetrics, stageWidth)
								}
							}
						})
					})

				// Right Cluster
				ui.Row().
					Style(s.Dynamic(func() s.Attr {
						lay := layout.Get()
						return s.Of(
							s.NoShrink(true),
							s.Align(s.Center),
							s.Justify(s.End),
							s.Gap(lay.RightGap),
						)
					})).
					Children(func() {
						w.renderCinemaNetworkControl(layout, stageWidth)
						w.renderCinemaSourceControl(layout, stageWidth)
						if host := w.floatingAgentHost(); host != nil {
							ui.Show(func() bool { return !w.isBigScreen() }, func() {
								w.renderCinemaAgentControl(layout, host)
							})
						}
						ui.Dynamic(func() {
							p := partition.Get()
							if !p.hasRegistry {
								renderSpeed()
								renderBuiltinPlaylist()
								w.renderCinemaQuickSettingsControl(layout, stageWidth)
								renderBuiltinFullscreen()
								w.renderCinemaSidebarToggleButton(layout)
								return
							}
							overflowRendered := false
							for _, it := range p.rightItems {
								if it.IsBuiltin() {
									if it.AnchorID == pluginui.AnchorMainOSCSettings && len(p.overflow) > 0 && !overflowRendered {
										w.renderOSCOverflowButton(p.overflow, iconMetrics, stageWidth)
										overflowRendered = true
									}
									switch it.AnchorID {
									case anchorMainOSCSpeed:
										renderSpeed()
									case anchorMainOSCPlaylist:
										renderBuiltinPlaylist()
									case pluginui.AnchorMainOSCSettings:
										w.renderCinemaQuickSettingsControl(layout, stageWidth)
									case pluginui.AnchorMainOSCFullscreen:
										renderBuiltinFullscreen()
									case pluginui.AnchorMainOSCSidebar:
										w.renderCinemaSidebarToggleButton(layout)
									}
									for _, aug := range it.Augments {
										if badge := strings.TrimSpace(aug.Surface.Badge); badge != "" {
											renderPluginBadgePill(badge, w.palette().Accent)
										}
									}
								} else if it.Mutation != nil {
									w.renderOSCPluginButton(pluginui.SlotMainOSCRight, it, iconMetrics, stageWidth)
								}
							}
							if len(p.overflow) > 0 && !overflowRendered {
								w.renderOSCOverflowButton(p.overflow, iconMetrics, stageWidth)
							}
						})
					})
			})

		// Row 3 (10-foot TV / Big Screen only): Adaptive input button glyph legend
		w.renderBigScreenGlyphLegend(stageWidth)
	})
}

func (w *MainWindow) renderCinemaTimeDisplay(layout ui.Reader[CinemaOSCLayout]) ui.Element {
	toggle := func() {
		if w.isMobileChromePeek() {
			mygo.Haptics.Selection()
		}
		w.FadeInControls()
		next := !w.showRemainingSig.Peek()
		w.showRemainingSig.Set(next)
		_ = w.cfg.Set(config.KeyShowRemainingTime, next)
	}
	btn := ui.ButtonBase().
		FocusRing(false).
		Label(i18n.T("osc.toggleRemainingTime")).
		Tooltip(w.desktopControlTooltip(i18n.T("osc.toggleRemainingTimeTooltip"), nil)).
		Style(s.Of(
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Radius(6),
			s.Align(s.Center),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
			s.Pressed(s.Scale(0.96), s.Background(s.RGBA(255, 255, 255, 0.17))),
			s.Dynamic(func() s.Attr { return ui.Animate(w.palette().Appearance.Transition(cinemaBtnTransition)) }),
		)).
		Style(s.Dynamic(func() s.Attr {
			lay := layout.Get()
			if lay.IsBigScreen {
				return s.Of(s.Padding(5, max(lay.TimePadX, float32(10))), s.Radius(999), w.tvFocusRingStyle())
			}
			return s.Of(s.Padding(3, lay.TimePadX), w.tvFocusRingStyle())
		})).
		OnClick(toggle).
		Children(func() {
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(0))).Children(func() {
				// Quantize displayed position to whole seconds when milliseconds are off
				// so the timestamp text only re-formats & relayouts at 1Hz instead of 10Hz.
				displayPos := ui.NewMemo(func() float64 {
					if !w.shouldShowFadeableControls() {
						return w.snapSig.Peek().Position
					}
					pos := w.posSig.Get()
					if w.timeMillisecondsSig.Get() {
						return pos
					}
					return math.Floor(pos)
				})
				ui.Text(func() string {
					pos := displayPos.Get()
					if !w.shouldShowFadeableControls() {
						snap := w.snapSig.Peek()
						primary, _ := formatCinemaTimeDisplay(
							pos, snap.Duration, snap.Speed,
							w.showRemainingSig.Peek(), w.scaleRemainingSig.Peek(), w.timeMillisecondsSig.Peek(),
						)
						return primary
					}
					snap := w.structSnapSig.Get()
					primary, _ := formatCinemaTimeDisplay(
						pos, snap.Duration, snap.Speed,
						w.showRemainingSig.Get(), w.scaleRemainingSig.Get(), w.timeMillisecondsSig.Get(),
					)
					return primary
				}).Style(s.Dynamic(func() s.Attr {
					return s.Of(
						s.Font("monospace"),
						s.FontSize(layout.Get().TimeFontSize),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						s.NoWrap(true),
					)
				}))

				ui.Show(func() bool {
					return layout.Get().ShowTotalTime
				}, func() {
					ui.Text(" / ").Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Font("monospace"),
							s.FontSize(layout.Get().TimeFontSize),
							s.TextColor(s.RGBA(255, 255, 255, 0.48)),
							s.NoWrap(true),
						)
					}))

					ui.Text(func() string {
						snap := w.structSnapSig.Get()
						_, total := formatCinemaTimeDisplay(
							0, snap.Duration, snap.Speed,
							w.showRemainingSig.Get(), w.scaleRemainingSig.Get(), w.timeMillisecondsSig.Get(),
						)
						return total
					}).Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Font("monospace"),
							s.FontSize(layout.Get().TimeFontSize),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.62)),
							s.NoWrap(true),
						)
					}))
				})
			})
		})
	w.bigScreen.transport.add(tvPlayerButton{Element: btn, action: toggle, label: i18n.T("osc.toggleRemainingTime")})
	return btn
}

func (w *MainWindow) toggleChaptersPopover() {
	w.setExclusivePopover(w.chaptersPopoverOpen, !w.chaptersPopoverOpen.Peek())
}

func (w *MainWindow) renderCinemaChapterButton(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32], fallbackAnchor ui.Element) {
	hasChapters := ui.NewMemo(func() bool {
		return len(w.structSnapSig.Get().Chapters) > 0
	})
	showChapterPill := ui.NewMemo(func() bool {
		return layout.Get().ShowChapter && hasChapters.Get()
	})
	chapterTitle := ui.NewMemo(func() string {
		if !showChapterPill.Get() {
			return ""
		}
		if !w.shouldShowFadeableControls() {
			title, _ := currentChapterTitle(w.snapSig.Peek())
			return title
		}
		snap := w.structSnapSig.Get()
		snap.Position = w.posSig.Get()
		title, _ := currentChapterTitle(snap)
		return title
	})

	ui.Show(showChapterPill.Get, func() {
		toggle := func() {
			if w.isMobileChromePeek() {
				mygo.Haptics.Selection()
			}
			w.FadeInControls()
			w.toggleChaptersPopover()
		}
		chBtn := ui.ButtonBase().
			FocusRing(false).
			Label(i18n.T("osc.currentChapter")).
			Tooltip(i18n.T("osc.viewChapters")).
			Style(s.Of(
				s.Shrink(1),
				s.MinWidth(0),
				s.MaxWidth(240),
				s.Overflow(s.Clip),
				s.Cursor(s.CursorPointer),
				s.Background(s.Transparent),
				s.Padding(3, 6),
				s.Radius(6),
				s.Gap(3),
				s.Align(s.Center),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.97), s.Background(s.RGBA(255, 255, 255, 0.17))),
				s.Dynamic(func() s.Attr { return ui.Animate(w.palette().Appearance.Transition(cinemaBtnTransition)) }),
			)).
			Style(s.Dynamic(func() s.Attr {
				attrs := []s.Attr{w.tvFocusRingStyle()}
				if layout.Get().IsBigScreen {
					attrs = append(attrs, s.Padding(5, 12), s.Radius(999))
				}
				if w.chaptersPopoverOpen.Get() {
					attrs = append(attrs, s.Background(s.RGBA(255, 255, 255, 0.15)))
				}
				return s.Of(attrs...)
			})).
			OnClick(toggle).
			Children(func() {
				ui.Text(chapterTitle.Get).Style(s.Of(
					s.Shrink(1),
					s.MinWidth(0),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						col := s.RGBA(255, 255, 255, 0.88)
						if w.chaptersPopoverOpen.Get() {
							col = s.RGBA(255, 255, 255, 0.98)
						}
						return s.Of(s.FontSize(layout.Get().ChapterFontSize), s.TextColor(col))
					}),
				))
				ui.Icon(theme.Icon("chevron-right")).Style(s.Of(
					s.Width(12),
					s.Height(12),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if w.chaptersPopoverOpen.Get() {
							return s.TextColor(s.RGBA(255, 255, 255, 0.90))
						}
						return s.TextColor(s.RGBA(255, 255, 255, 0.62))
					}),
				))
			})
		w.bigScreen.transport.add(tvPlayerButton{Element: chBtn, action: toggle, label: i18n.T("osc.currentChapter")})
		w.renderCinemaChaptersPopover(chBtn, stageWidth)
	}, func() {
		w.renderCinemaChaptersPopover(fallbackAnchor, stageWidth)
	})
}

func (w *MainWindow) buildChaptersPopoverProps(embedded, touch bool, maxW, maxH func() float32) components.ChaptersPopoverProps {
	var onHover func(bool)
	if !touch {
		onHover = w.setControlsHovered
	}
	return components.ChaptersPopoverProps{
		Chapters:            func() []model.Chapter { return w.snapSig.Get().Chapters },
		CurrentChapterIndex: func() int { return w.snapSig.Get().CurrentChapterIndex },
		Position:            func() float64 { return w.snapSig.Get().Position },
		UseLiquidGlass:      w.useVideoGlass,
		Palette:             w.palette,
		OnHover:             onHover,
		MaxWidth:            maxW,
		MaxHeight:           maxH,
		Embedded:            embedded,
		Touch:               touch,
		OnSelectChapter: func(idx int) {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core != nil {
				_ = w.core.PlayChapter(idx)
			}
			w.chaptersPopoverOpen.Set(false)
		},
	}
}

func (w *MainWindow) renderCinemaChaptersPopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		ui.PopoverBase(anchor, w.chaptersPopoverOpen, func(panel ui.Element) {
			props := w.buildChaptersPopoverProps(false, false, func() float32 {
				width := cinemaChaptersPopoverDefaultW
				if w.isBigScreen() {
					width = 460
				}
				return clampCinemaPopoverWidth(width, stageWidth.Get())
			}, nil)
			if w.isBigScreenPeek() {
				props.TVButton = w.tvMenuButton
			}
			components.ChaptersPopoverContent(panel, props)
		}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
	})
}

func (w *MainWindow) renderCinemaSidebarToggleButton(layout ui.Reader[CinemaOSCLayout]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		ui.Box().
			Style(s.Dynamic(func() s.Attr {
				lay := layout.Get()
				return s.Of(
					s.Position(s.Relative),
					s.Width(lay.IconBtnSize),
					s.Height(lay.IconBtnSize),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				)
			})).
			Children(func() {
				w.cinemaIconButton(cinemaIconButtonOpts{
					Label:    i18n.T("osc.toggleSidebar"),
					Tooltip:  i18n.T("osc.toggleSidebar"),
					IconFunc: func() *ui.SVG { return theme.StyledIcon("cinema-sidebar-right", w.palette().Appearance) },
					SizeFunc: func() (float32, float32, float32) {
						lay := layout.Get()
						return lay.IconBtnSize, lay.IconSize, lay.HitSlop
					},
					ActiveFunc: w.isAnySidebarOpenTracked,
					Color:      s.RGBA(255, 255, 255, 0.94),
					OnClick: func() {
						if w.sidebars != nil && w.sidebars.IsAnyShowing() {
							w.sidebars.HideAll()
							return
						}
						if lastHost, ok := w.sidebars.(interface{ ShowLast() }); ok {
							lastHost.ShowLast()
							return
						}
						w.toggleSidebarTab(appuib.SidebarTranscript)
					},
				})

				// Subtle Brand Blue active underline indicator anchored absolutely at the bottom
				// edge of the square button box so the Sidebar icon stays dead-center vertically.
				ui.Row().
					PassThrough(true).
					Style(s.Of(
						s.Position(s.Absolute),
						s.Left(0),
						s.Right(0),
						s.Bottom(1),
						s.Align(s.Center),
						s.Justify(s.Center),
					)).
					Children(func() {
						ui.Box().
							PassThrough(true).
							Style(
								s.Width(14),
								s.Height(2.5),
								s.Radius(1.25),
								s.Dynamic(func() s.Attr { return ui.Animate(w.palette().Appearance.Transition(cinemaBtnTransition)) }),
								s.Dynamic(func() s.Attr {
									if w.isAnySidebarOpenTracked() {
										return s.Of(s.Background(s.RGBA(255, 255, 255, 0.92)), s.Opacity(1))
									}
									return s.Of(s.Background(s.Transparent), s.Opacity(0))
								}),
							)
					})
			})
	})
}

func (w *MainWindow) closeSettingsPopover() {
	if w.isBigScreenPeek() {
		// The close watcher resets the submenu after returning focus to its opener.
		w.settingsPopoverOpen.Set(false)
		return
	}
	w.settingsPopoverPage.Set(components.QuickSettingsPageRoot)
	w.settingsPopoverOpen.Set(false)
}

func (w *MainWindow) togglePrimarySubtitlePopover() {
	if w.settingsPopoverOpen.Peek() && w.settingsPopoverPage.Peek() == components.QuickSettingsPagePrimarySub {
		w.closeSettingsPopover()
		return
	}
	w.settingsPopoverPage.Set(components.QuickSettingsPagePrimarySub)
	w.setExclusivePopover(w.settingsPopoverOpen, true)
}

func (w *MainWindow) toggleAudioTrackPopover() {
	if w.settingsPopoverOpen.Peek() && w.settingsPopoverPage.Peek() == components.QuickSettingsPageAudio {
		w.closeSettingsPopover()
		return
	}
	w.settingsPopoverPage.Set(components.QuickSettingsPageAudio)
	w.setExclusivePopover(w.settingsPopoverOpen, true)
}

func (w *MainWindow) toggleQuickSettingsPopover() {
	if w.settingsPopoverOpen.Peek() {
		w.closeSettingsPopover()
		return
	}
	w.settingsPopoverPage.Set(components.QuickSettingsPageRoot)
	w.setExclusivePopover(w.settingsPopoverOpen, true)
}

func (w *MainWindow) renderCinemaQuickSettingsControl(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32]) ui.Element {
	gearBtn := w.cinemaIconButton(cinemaIconButtonOpts{
		Label:    i18n.T("osc.quickSettings"),
		Tooltip:  i18n.T("osc.quickSettings"),
		IconFunc: func() *ui.SVG { return theme.StyledIcon("cinema-settings", w.palette().Appearance) },
		SizeFunc: func() (float32, float32, float32) {
			lay := layout.Get()
			return lay.IconBtnSize, lay.IconSize, lay.HitSlop
		},
		ActiveFunc: w.settingsPopoverOpen.Get,
		Color:      s.RGBA(255, 255, 255, 0.94),
		OnClick:    w.toggleQuickSettingsPopover,
	})

	w.renderCinemaQuickSettingsPopover(gearBtn, stageWidth)

	return gearBtn
}

func (w *MainWindow) renderCinemaQuickSettingsPopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		w.renderAnchoredQuickSettingsPopover(anchor, stageWidth)
	})
}

func (w *MainWindow) buildQuickSettingsPopoverProps(embedded, touch bool, maxW, maxH func() float32) components.QuickSettingsPopoverProps {
	shortcutLabel := "⌘,"
	if w.goos != "darwin" {
		shortcutLabel = "Ctrl+,"
	}
	var onHover func(bool)
	if !touch {
		onHover = w.setControlsHovered
	}
	var videoFillFn func() bool
	var onToggleVideoFill func()
	if touch {
		videoFillFn = func() bool {
			return w.videoFillSig != nil && w.videoFillSig.Get()
		}
		onToggleVideoFill = func() {
			w.toggleVideoFill()
		}
	}
	return components.QuickSettingsPopoverProps{
		Page:           w.settingsPopoverPage,
		UseLiquidGlass: w.useVideoGlass,
		Palette:        w.palette,
		OnHover:        onHover,
		MaxWidth:       maxW,
		MaxHeight:      maxH,
		Embedded:       embedded,
		Touch:          touch,
		AudioSummary: func() string {
			snap := w.structSnapSig.Get()
			return activeTrackSummary(snap.AudioTracks, snap.AID, i18n.T("common.off"))
		},
		PrimarySubSummary: func() string {
			snap := w.structSnapSig.Get()
			if !snap.SubVisible {
				return i18n.T("common.off")
			}
			return activeTrackSummary(snap.SubTracks, snap.SID, i18n.T("common.off"))
		},
		SecondarySubSummary: func() string {
			snap := w.structSnapSig.Get()
			if !snap.SecondSubVisible {
				return i18n.T("common.off")
			}
			tracks := snap.SecondSubTracks
			if len(tracks) == 0 {
				tracks = snap.SubTracks
			}
			return activeTrackSummary(tracks, snap.SecondSID, i18n.T("common.off"))
		},
		SubTracks:        func() []model.Track { return w.structSnapSig.Get().SubTracks },
		SecondSubTracks:  func() []model.Track { return w.structSnapSig.Get().SecondSubTracks },
		SID:              func() int { return w.structSnapSig.Get().SID },
		SecondSID:        func() int { return w.structSnapSig.Get().SecondSID },
		SubVisible:       func() bool { return w.structSnapSig.Get().SubVisible },
		SecondSubVisible: func() bool { return w.structSnapSig.Get().SecondSubVisible },
		AudioTracks:      func() []model.Track { return w.structSnapSig.Get().AudioTracks },
		ActiveAudioID:    func() int { return w.structSnapSig.Get().AID },
		LoopFile: func() bool {
			return w.structSnapSig.Get().FileLoop
		},
		HWDecEnabled: func() bool {
			return w.structSnapSig.Get().HWDec != "no"
		},
		VideoFill:         videoFillFn,
		OnToggleVideoFill: onToggleVideoFill,
		ShortcutLabel:     shortcutLabel,
		OnOpenVideo:       w.openVideoSettings,
		OnSelectAudio: func(id int) {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core == nil {
				return
			}
			_ = w.core.SetTrack(model.TrackAudio, id)
		},
		OnLoadExternalAudio: func() {
			w.closeSettingsPopover()
			if w.actions.LoadExternalAudDialog != nil {
				w.actions.LoadExternalAudDialog(w.core)
			}
		},
		OnToggleLoop: func() {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core != nil {
				_ = w.core.ToggleFileLoop()
			}
		},
		OnToggleHWDec: func() {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core != nil {
				_ = w.core.ToggleHardwareDecoding()
			}
		},
		OnOpenPreference: func() {
			w.closeSettingsPopover()
			if w.actions.OpenSettingsWindow != nil {
				w.actions.OpenSettingsWindow("")
			}
		},
		OnSelectPrimarySub: func(id int) {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core != nil {
				_ = w.core.SetTrack(model.TrackSub, id)
			}
		},
		OnSelectSecondarySub: func(id int) {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core != nil {
				_ = w.core.SetTrack(model.TrackSecondSub, id)
			}
		},
		OnLoadExternalSub: func() {
			w.closeSettingsPopover()
			if w.actions.LoadExternalSubDialog != nil {
				w.actions.LoadExternalSubDialog(w.core)
			}
		},
		OnSearchOnlineSub: func() {
			w.closeSettingsPopover()
			if w.actions.ShowOnlineSubChooser != nil {
				w.actions.ShowOnlineSubChooser(w.core)
			} else if host, ok := w.sidebars.(interface{ ShowOnlineSubtitles() }); ok {
				host.ShowOnlineSubtitles()
			}
		},
		HasOnlineSubResults: func() bool {
			host, ok := w.sidebars.(interface{ HasOnlineSubtitleResults() bool })
			return ok && host.HasOnlineSubtitleResults()
		},
		PluginRegistry: w.pluginReg,
		SDUIStore:      w.pluginSDUI,
		OnPluginAction: w.onPluginAction,
		PluginSubpage:  w.pluginQuickSubpage,
		PluginRevision: w.pluginRegRev.Get,
		EvalContext:    w.pluginEvalContext,
	}
}

func (w *MainWindow) renderAnchoredQuickSettingsPopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.PopoverBase(anchor, w.settingsPopoverOpen, func(panel ui.Element) {
		props := w.buildQuickSettingsPopoverProps(false, false, func() float32 {
			width := cinemaQuickSettingsPopoverDefaultW
			if w.isBigScreen() {
				width = 460
			}
			return clampCinemaPopoverWidth(width, stageWidth.Get())
		}, nil)
		if w.isBigScreenPeek() {
			props.TVButton = w.tvMenuButton
		}
		components.QuickSettingsPopoverContent(panel, props)
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
}

type cinemaIconButtonOpts struct {
	Primary      bool
	Label        string
	Tooltip      string
	TooltipFunc  func() string
	IconFunc     func() *ui.SVG
	ButtonSize   float32
	IconSize     float32
	HitSlop      float32
	SizeFunc     func() (btnSize, iconSize, hitSlop float32)
	ActiveFunc   func() bool
	DisabledFunc func() bool
	Color        s.Color
	NoHoverBg    bool
	OnClick      func()
}

func (w *MainWindow) cinemaStreamButtonStyle(layout ui.Reader[CinemaOSCLayout], open func() bool) s.Attr {
	return s.Of(
		s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Padding(0, 3), s.FontWeight(s.Medium),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
		s.Pressed(s.Scale(0.95), s.Background(s.RGBA(255, 255, 255, 0.18))),
		s.Dynamic(func() s.Attr { return ui.Animate(w.palette().Appearance.Transition(cinemaBtnTransition)) }),
		s.Dynamic(func() s.Attr {
			lay := layout.Get()
			width, height, radius := float32(68), float32(24), float32(6)
			fontSize := lay.SpeedFontSize - 0.5
			if lay.IsBigScreen {
				width, height, radius = 108, 44, 22
			} else {
				if lay.Mode == CinemaOSCModeNarrow || lay.Mode == CinemaOSCModeUltraNarrow {
					width, fontSize = 60, 11
				}
				if w.isMobileChrome() {
					height = lay.IconBtnSize
				}
			}
			fg, bg := s.RGBA(255, 255, 255, 0.92), s.Transparent
			if open() {
				fg, bg = s.RGB(255, 255, 255), s.RGBA(255, 255, 255, 0.14)
			}
			return s.Of(
				s.Width(width), s.Height(height), s.Radius(radius), s.HitSlop(lay.HitSlop),
				s.Background(bg), s.TextColor(fg), s.FontSize(fontSize), w.tvFocusRingStyle(),
				w.palette().Appearance.Control("button", height, 3, radius, fontSize),
			)
		}),
	)
}

// TV shows the button name in the controller legend. Desktop tooltips
// would obscure the seek bar whenever the user moves focus along the row.
func (w *MainWindow) desktopControlTooltip(label string, dynamic func() string) func() string {
	return func() string {
		if w.isBigScreen() {
			return ""
		}
		if dynamic != nil {
			return dynamic()
		}
		return label
	}
}

func (w *MainWindow) cinemaIconButton(opts cinemaIconButtonOpts) ui.Element {
	hoverAttr := s.Hover(s.Scale(1.07), s.TextColor(s.RGB(255, 255, 255)), s.Background(s.RGBA(255, 255, 255, 0.11)))
	pressAttr := s.Pressed(s.Scale(0.92), s.Background(s.RGBA(255, 255, 255, 0.18)))
	if opts.NoHoverBg {
		hoverAttr = s.Hover(s.Scale(1.08), s.TextColor(s.RGB(255, 255, 255)))
		pressAttr = s.Pressed(s.Scale(0.92))
	}

	resolveSizes := func() (float32, float32, float32) {
		if opts.SizeFunc != nil {
			return opts.SizeFunc()
		}
		return opts.ButtonSize, opts.IconSize, opts.HitSlop
	}

	btn := ui.ButtonBase().
		FocusRing(false).
		Label(opts.Label).
		Style(s.Of(
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(s.Transparent),
			s.Dynamic(func() s.Attr { return ui.Animate(w.palette().Appearance.Transition(cinemaBtnTransition)) }),
		)).
		Style(s.Dynamic(func() s.Attr {
			btnSize, _, hitSlop := resolveSizes()
			disabled := opts.DisabledFunc != nil && opts.DisabledFunc()
			style := w.palette().Appearance
			fg := style.Foreground("button", opts.Color)
			if disabled {
				fg = s.RGBA(255, 255, 255, 0.34)
			} else if opts.ActiveFunc != nil && opts.ActiveFunc() {
				fg = s.RGB(255, 255, 255)
			}
			attrs := []s.Attr{
				s.Width(btnSize),
				s.Height(btnSize),
				s.Radius(min(btnSize/2, style.Radius("button", btnSize/2))), s.Background(style.Background("button", s.Transparent)),
				s.TextColor(fg),
			}
			if disabled {
				attrs = append(attrs,
					s.Cursor(s.CursorDefault),
					s.Hover(s.Scale(1), s.TextColor(fg), s.Background(s.Transparent)),
					s.Pressed(s.Scale(1), s.Background(s.Transparent)),
				)
			} else {
				attrs = append(attrs, s.Cursor(s.CursorPointer), hoverAttr, pressAttr, w.tvFocusRingStyle())
			}
			if hitSlop > 0 {
				attrs = append(attrs, s.HitSlop(hitSlop))
			}
			return s.Of(attrs...)
		}))

	if opts.TooltipFunc != nil || opts.Tooltip != "" {
		btn.Tooltip(w.desktopControlTooltip(opts.Tooltip, opts.TooltipFunc))
	}
	if opts.OnClick != nil {
		w.registerTVControl(btn, opts)
		onClick := opts.OnClick
		btn.OnClick(func() {
			if opts.DisabledFunc != nil && ui.Untrack(opts.DisabledFunc) {
				return
			}
			if w.isMobileChromePeek() {
				mygo.Haptics.Selection()
			}
			w.FadeInControls()
			onClick()
		})
	}

	btn.Children(func() {
		iconEl := ui.Icon(opts.IconFunc).Style(s.Dynamic(func() s.Attr {
			buttonSize, iconSize, _ := resolveSizes()
			iconSize = min(buttonSize, w.palette().Appearance.IconSize(iconSize))
			return s.Of(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
		}))
		if opts.Label != "" {
			if w.oscIconEls == nil {
				w.oscIconEls = make(map[string]ui.Element, 8)
			}
			w.oscIconEls[opts.Label] = iconEl
		}
	})
	return btn
}

func (w *MainWindow) renderCinemaTimelineRow(layout ui.Reader[CinemaOSCLayout], timeline ui.Reader[bool]) {
	ui.Watch(timeline.Get, func(enabled, _ bool) {
		if !enabled {
			w.clearThumbnailPeek()
			w.chaptersPopoverOpen.Set(false)
			w.speedPopoverOpen.Set(false)
		}
	})
	ui.Row().
		Style(s.Of(s.Width(s.Fill), s.Align(s.Center))).
		Children(func() {
			ui.Show(func() bool { return w.structSnapSig.Get().Live }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true), s.Padding(3, 8), s.Margin(0, 8, 0, 0),
					s.Radius(5), s.Background(s.RGBA(204, 32, 47, 0.88))).Children(func() {
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(s.RGBA(255, 255, 255, 1)))
					ui.Text(i18n.T("welcome.card.live")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.RGBA(255, 255, 255, 1)))
				})
			})
			ui.Dynamic(func() {
				if !timeline.Get() {
					ui.Text(func() string {
						snap := w.structSnapSig.Get()
						if snap.Buffering || snap.PausedForCache || snap.State == model.StatePaused || snap.State == model.StateLoading {
							return networkStatusLabel(snap)
						}
						if snap.VideoWidth > 0 && snap.VideoHeight > 0 {
							return fmt.Sprintf("%d × %d", snap.VideoWidth, snap.VideoHeight)
						}
						return i18n.T("osc.network.title")
					}).Label("Stream status").Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"),
						s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(s.RGBA(255, 255, 255, 0.8)))
					return
				}
				if layout.Get().IsBigScreen {
					w.renderBigScreenTimelineSlider(layout)
					return
				}
				stage := w.pluginStageSig.Get()
				var sliderEl ui.Element
				// Full-width edge-to-edge PlaySlider with circular white knob + Mode C timeline segments/markers.
				sliderEl = components.PlaySlider(components.PlaySliderProps{
					Position: func() float64 {
						if !w.shouldShowFadeableControls() {
							return w.snapSig.Peek().Position
						}
						return w.posSig.Get()
					},
					Duration: func() float64 { return w.structSnapSig.Get().Duration },
					Buffered: func() float64 {
						if !w.shouldShowFadeableControls() {
							snap := w.snapSig.Peek()
							if snap.CacheDuration > 0 {
								return snap.Position + snap.CacheDuration
							}
							return 0
						}
						tel := w.cacheSig.Get()
						if tel.CacheDuration > 0 {
							return w.posSig.Get() + tel.CacheDuration
						}
						return 0
					},
					Chapters:   func() []model.Chapter { return w.structSnapSig.Get().Chapters },
					LoopStatus: func() model.LoopStatus { return w.structSnapSig.Get().LoopStatus },
					ABLoopA:    func() float64 { return w.structSnapSig.Get().ABLoopA },
					ABLoopB:    func() float64 { return w.structSnapSig.Get().ABLoopB },
					ExactSeek: func() bool {
						return w.cfg.Bool(config.KeyFollowGlobalSeekTypeWhenAdjustSlider) && w.exactSeekSig.Get() == config.SeekOptionExact
					},
					DisableScrolling: w.disablePlayScrSig.Get,
					DeferArrowKeys: func() bool {
						return w.cfg.Bool(config.KeyArrowHoldSpeedEnabled)
					},
					TouchMode:    w.isMobileChrome,
					Palette:      func() theme.Palette { return theme.Dark },
					StageState:   stage,
					OnScrubStart: w.beginTimelineScrub,
					OnScrubEnd:   w.endTimelineScrub,
					OnSeek: func(sec float64, exact bool) {
						if w.core != nil {
							_ = w.core.SeekAbsolute(sec, exact)
						}
					},
					OnLoopAChange: func(sec float64) {
						if w.core != nil {
							_ = w.core.SetABLoopA(sec)
						}
					},
					OnLoopBChange: func(sec float64) {
						if w.core != nil {
							_ = w.core.SetABLoopB(sec)
						}
					},
					OnHover: func(sec float64, relX float32) {
						bounds := sliderEl.Bounds()
						snap := w.snapSig.Peek()
						chTitle := ""
						if ch, ok := components.ChapterAtTime(snap.Chapters, sec); ok {
							chTitle = ch.Title
						}
						segLabel, segColor, mkTooltip := "", "", ""
						if curStage := w.pluginStageSig.Peek(); curStage != nil {
							if segs := curStage.SegmentsAt(sec); len(segs) > 0 {
								segLabel = segs[0].Label
								if segLabel == "" {
									segLabel = segs[0].Category
								}
								segColor = segs[0].Color
							}
							tol := max(1.0, snap.Duration*0.01)
							if mk, ok := curStage.MarkerNear(sec, tol); ok {
								mkTooltip = mk.Tooltip
								if segColor == "" {
									segColor = mk.Color
								}
							}
						}
						state := components.ThumbnailPeekState{
							Visible:       true,
							TimeSec:       sec,
							AnchorX:       bounds.X + relX,
							AnchorY:       bounds.Y,
							ChapterTitle:  chTitle,
							SegmentLabel:  segLabel,
							SegmentColor:  segColor,
							MarkerTooltip: mkTooltip,
						}
						w.updateTimelinePreview(&state, snap)
						w.peekStateSig.Set(state)
					},
					OnHoverExit: w.clearThumbnailPeek,
				})
				w.renderTimelineAugments()
			})
		})
}

func (w *MainWindow) beginTimelineScrub() {
	w.scrubbingTimeline = true
	w.controlsVisible.Set(true)
	w.cancelControlsAutoHide()
	w.clearThumbnailPeek()
	if w.core == nil || !w.cfg.Bool(config.KeyPauseWhileSeeking) {
		return
	}
	if snap := w.core.PlaybackView(); !snap.ExternalPlayback && snap.State == model.StatePlaying {
		w.scrubGeneration = snap.PlaybackGeneration
		w.pausedForScrub = w.core.SetScrubbingPaused(true) == nil
	}
}

func (w *MainWindow) endTimelineScrub() {
	w.scrubbingTimeline = false
	w.scheduleControlsAutoHide()
	if w.pausedForScrub {
		w.pausedForScrub = false
		if snap := w.core.PlaybackView(); !snap.ExternalPlayback && snap.PlaybackGeneration == w.scrubGeneration &&
			(snap.State == model.StatePlaying || snap.State == model.StatePaused) {
			_ = w.core.SetScrubbingPaused(false)
		}
	}
}

func (w *MainWindow) setExclusivePopover(target *ui.Signal[bool], open bool) {
	if !open {
		target.Set(false)
		return
	}
	for _, sig := range []*ui.Signal[bool]{w.volumePopoverOpen, w.sourcePopoverOpen, w.speedPopoverOpen, w.networkPopoverOpen, w.settingsPopoverOpen, w.chaptersPopoverOpen, w.pluginOverflowOpen} {
		if sig != nil && sig != target && sig.Peek() {
			sig.Set(false)
		}
	}
	if w.pluginActivePopoverKey != nil && w.pluginActivePopoverKey.Peek() != "" {
		w.pluginActivePopoverKey.Set("")
	}
	target.Set(true)
}

func (w *MainWindow) styleCinemaPopover(panel ui.Element) {
	components.StyleCinemaPopoverSurface(panel, components.CinemaPopoverRadius, w.useVideoGlass)
	panel.OnHover(w.setControlsHovered)
}

func (w *MainWindow) renderCinemaVolumeControl(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		w.renderDesktopCinemaVolumeControl(layout, stageWidth)
	})
}

func (w *MainWindow) renderDesktopCinemaVolumeControl(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32]) {
	c := ui.Current()
	anchorHovered := false
	panelHovered := false
	var closeTimer func()

	cancelClose := func() {
		if closeTimer != nil {
			closeTimer()
			closeTimer = nil
		}
	}
	scheduleClose := func() {
		cancelClose()
		closeTimer = c.After(200*time.Millisecond, func() {
			closeTimer = nil
			if !anchorHovered && !panelHovered {
				w.volumePopoverOpen.Set(false)
			}
		})
	}
	ui.OnCleanup(cancelClose)

	volMemo := ui.NewMemo(func() float64 { return w.structSnapSig.Get().Volume })
	mutedMemo := ui.NewMemo(func() bool { return w.structSnapSig.Get().Muted })
	getVol := volMemo.Get
	getMax := func() float64 { return w.maxVolumeSig.Get() }
	getMuted := mutedMemo.Get

	speakerBtn := w.cinemaIconButton(cinemaIconButtonOpts{
		Label: i18n.T("osc.toggleMute"),
		TooltipFunc: func() string {
			if getMuted() {
				return i18n.T("osc.unmute")
			}
			return i18n.Tf("osc.muteWithVol", map[string]any{"volume": fmt.Sprintf("%.0f", getVol())})
		},
		IconFunc: func() *ui.SVG {
			return theme.StyledIcon(cinemaVolumeIconName(getVol(), getMuted()), w.palette().Appearance)
		},
		SizeFunc: func() (float32, float32, float32) {
			lay := layout.Get()
			return lay.IconBtnSize, lay.IconSize, lay.HitSlop
		},
		Color: s.RGBA(255, 255, 255, 0.94),
		OnClick: func() {
			if w.core != nil {
				_ = w.core.ToggleMute()
			}
		},
	})

	speakerBtn.
		OnHover(func(in bool) {
			anchorHovered = in
			if in {
				cancelClose()
				if !w.sourcePopoverOpen.Peek() && !w.speedPopoverOpen.Peek() && !w.networkPopoverOpen.Peek() && !w.settingsPopoverOpen.Peek() && !w.chaptersPopoverOpen.Peek() {
					w.setExclusivePopover(w.volumePopoverOpen, true)
				}
			} else if !panelHovered {
				scheduleClose()
			}
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if w.disableVolScrSig.Peek() {
				return true
			}
			_, dy := ev.Distance()
			if dy == 0 {
				return false
			}
			next := components.ClampVolume(w.snapSig.Peek().Volume-float64(dy)*0.15, w.maxVolumeSig.Peek())
			if w.core != nil {
				_ = w.core.SetVolume(next)
			}
			return true
		})

	ui.PopoverBase(speakerBtn, w.volumePopoverOpen, func(panel ui.Element) {
		w.styleCinemaPopover(panel)
		panel.
			Label("Volume Popover").
			OnHover(func(in bool) {
				panelHovered = in
				w.setControlsHovered(in)
				if in {
					cancelClose()
				} else if !anchorHovered {
					scheduleClose()
				}
			}).
			Style(s.Dynamic(func() s.Attr {
				maxW := clampCinemaPopoverWidth(cinemaVolumePopoverDefaultW, stageWidth.Get())
				return s.Of(
					s.MaxWidth(maxW),
					s.Padding(12, 16),
					s.Align(s.Center),
				)
			})).
			Children(func() {
				sliderVal := ui.NewSignal(ui.Untrack(func() float64 {
					return components.ClampVolume(getVol(), getMax())
				}))
				dragging := ui.NewSignal(false)

				ui.Watch(func() float64 {
					return components.ClampVolume(getVol(), getMax())
				}, func(v, _ float64) {
					if !dragging.Peek() && math.Abs(sliderVal.Peek()-v) > 0.01 {
						sliderVal.Set(v)
					}
				})

				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
					var track ui.Element
					track = ui.SliderBase(sliderVal, 0.0, getMax).
						Label(i18n.T("osc.volume")).
						Style(s.Dynamic(func() s.Attr {
							maxW := clampCinemaPopoverWidth(cinemaVolumePopoverDefaultW, stageWidth.Get())
							trackW := min(float32(110), max(float32(56), maxW-76))
							return s.Of(
								s.Width(trackW),
								s.Height(20),
								s.Cursor(s.CursorPointer),
							)
						})).
						OnPointer(func(ev ui.PointerEvent) {
							switch ev.Kind {
							case ui.PointerPress:
								if ev.Button == 0 {
									dragging.Set(true)
								}
							case ui.PointerRelease, ui.PointerCancel:
								dragging.Set(false)
							}
						}).
						OnScroll(func(ev ui.ScrollEvent) bool {
							if w.disableVolScrSig.Peek() {
								return true
							}
							_, dy := ev.Distance()
							next := components.ClampVolume(getVol()-float64(dy)*0.15, getMax())
							sliderVal.Set(next)
							if w.core != nil {
								_ = w.core.SetVolume(next)
							}
							return true
						})

					ui.Watch(sliderVal.Get, func(next, _ float64) {
						if w.core != nil {
							cur := ui.Untrack(func() float64 { return components.ClampVolume(getVol(), getMax()) })
							if dragging.Peek() || math.Abs(next-cur) > 0.5 {
								_ = w.core.SetVolume(components.ClampVolume(next, ui.Untrack(getMax)))
							}
						}
					})

					track.Draw(func(p *ui.Painter, r ui.Rect) {
						if r.W <= 0 || r.H <= 0 {
							return
						}
						maxV := ui.Untrack(getMax)
						muted := ui.Untrack(getMuted)
						vol := sliderVal.Peek()
						if muted {
							vol = 0
						}
						ratio := float32(max(0, min(1, vol/max(1, maxV))))
						const (
							barH     = float32(3.0)
							knobSize = float32(12.0)
						)
						barY := r.Y + (r.H-barH)/2
						barRadius := barH / 2
						usable := max(0, r.W-knobSize)
						knobX := r.X + ratio*usable
						fillW := max(0, min(r.W, (knobX+knobSize/2)-r.X))

						p.Fill(ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}, s.RGBA(255, 255, 255, 0.28), barRadius)
						filledCol := s.RGB(255, 255, 255)
						if vol > 100 && !muted {
							filledCol = ui.Untrack(w.palette).Accent
						}
						if fillW > 0 {
							p.Fill(ui.Rect{X: r.X, Y: barY, W: fillW, H: barH}, filledCol, barRadius)
						}
						knobRect := ui.Rect{X: knobX, Y: r.Y + (r.H-knobSize)/2, W: knobSize, H: knobSize}
						p.Shadow(knobRect, knobSize/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.35))
						p.Fill(knobRect, s.RGB(255, 255, 255), knobSize/2)
					})

					ui.Effect(func() {
						_ = sliderVal.Get()
						_ = getMax()
						_ = getMuted()
						track.Repaint()
					})

					ui.Text(func() string {
						if getMuted() {
							return "0%"
						}
						return fmt.Sprintf("%.0f%%", getVol())
					}).Style(s.Of(
						s.MinWidth(34),
						s.Font("monospace"),
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.90)),
						s.TextAlign(s.End),
						s.NoWrap(true),
					))
				})
			})
	}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
}

func (w *MainWindow) renderCinemaSpeedControl(iconMetrics func() (float32, float32, float32), stageWidth ui.Reader[float32]) {
	var speedWheel components.SpeedWheelAccumulator
	lastSpeed := components.ClampSpeed(ui.Untrack(func() float64 { return w.structSnapSig.Get().Speed }))
	ui.Watch(func() float64 { return w.structSnapSig.Get().Speed }, func(v, _ float64) {
		lastSpeed = components.ClampSpeed(v)
	})

	label := i18n.T("osc.playbackSpeed")
	speedBtn := w.cinemaIconButton(cinemaIconButtonOpts{
		Label: label,
		TooltipFunc: func() string {
			return label + " · " + FormatCinemaSpeed(w.structSnapSig.Get().Speed)
		},
		IconFunc:   func() *ui.SVG { return theme.StyledIcon("speed", w.palette().Appearance) },
		SizeFunc:   iconMetrics,
		ActiveFunc: w.speedPopoverOpen.Get,
		Color:      s.RGBA(255, 255, 255, 0.94),
		OnClick: func() {
			w.setExclusivePopover(w.speedPopoverOpen, !w.speedPopoverOpen.Peek())
		},
	}).
		Style(s.Dynamic(func() s.Attr {
			if w.speedPopoverOpen.Get() {
				return s.Background(s.RGBA(255, 255, 255, 0.14))
			}
			return s.Background(s.Transparent)
		})).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if next, ok := speedWheel.Apply(ev, lastSpeed, time.Now()); ok {
				if w.core != nil && w.core.SetSpeed(next) == nil {
					lastSpeed = next
				}
			}
			return true
		})

	w.renderCinemaSpeedPopover(speedBtn, stageWidth)
}

func (w *MainWindow) renderCinemaSpeedPopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		w.renderAnchoredSpeedPopover(anchor, stageWidth)
	})
}

func (w *MainWindow) buildSpeedPopoverProps(embedded, touch bool, maxW func() float32) components.SpeedPopoverProps {
	var onHover func(bool)
	if !touch {
		onHover = w.setControlsHovered
	}
	return components.SpeedPopoverProps{
		Speed:          func() float64 { return w.structSnapSig.Get().Speed },
		Step:           func() float64 { return config.SpeedStep(w.cfg) },
		MaxWidth:       maxW,
		UseLiquidGlass: w.useVideoGlass,
		Palette:        w.palette,
		OnHover:        onHover,
		Embedded:       embedded,
		Touch:          touch,
		OnSpeedChange: func(sp float64) {
			if touch {
				mygo.Haptics.Selection()
			}
			if w.core != nil {
				_ = w.core.SetSpeed(sp)
			}
		},
	}
}

func (w *MainWindow) renderAnchoredSpeedPopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.PopoverBase(anchor, w.speedPopoverOpen, func(panel ui.Element) {
		components.SpeedPopoverContent(panel, w.buildSpeedPopoverProps(false, false, func() float32 {
			return clampCinemaPopoverWidth(cinemaSpeedPopoverDefaultW, stageWidth.Get())
		}))
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
}
