package sidebar

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const reviewMarkersTabKey = "review_markers"

type reviewMarkersState struct {
	mu                        sync.RWMutex
	configured                bool
	clip                      ui.Reader[*store.Clip]
	markers                   ui.Reader[[]store.Marker]
	subclips                  ui.Reader[[]store.Subclip]
	actions                   uireview.MarkersPaneActions
	paneState                 *uireview.MarkersPaneState
	onTranscriptCreateSubclip func(startSec, endSec float64, text string)
	rev                       *ui.Signal[uint64]
}

func (c *Controller) initReviewMarkers() {
	c.review.paneState = uireview.NewMarkersPaneState()
	c.review.rev = ui.NewSignal[uint64](0)
}

func (c *Controller) bumpReviewMarkersRev() {
	if c.review.rev == nil {
		return
	}
	c.dispatch(func() {
		c.review.rev.Set(c.review.rev.Peek() + 1)
	})
}

// SetReviewMarkers configures the Studio Markers & Subclips sidebar tab provider
// and makes the "review_markers" tab visible in the unified right sidebar.
// Passing nil readers and empty actions clears Studio review markers and resets
// any active/remembered GroupReviewMarkers state so Cinema mode stays completely clean.
func (c *Controller) SetReviewMarkers(
	clip ui.Reader[*store.Clip],
	markers ui.Reader[[]store.Marker],
	subclips ui.Reader[[]store.Subclip],
	actions uireview.MarkersPaneActions,
) {
	configured := clip != nil || markers != nil || subclips != nil ||
		actions.OnSeekToFrame != nil || actions.OnCreateMarker != nil ||
		actions.OnToggleResolved != nil || actions.OnDeleteMarker != nil ||
		actions.OnDeleteSubclip != nil || actions.OnExport != nil

	c.review.mu.Lock()
	if c.review.paneState == nil {
		c.review.paneState = uireview.NewMarkersPaneState()
	}
	c.review.clip = clip
	c.review.markers = markers
	c.review.subclips = subclips
	c.review.actions = actions
	c.review.configured = configured
	c.review.mu.Unlock()

	c.dispatch(func() {
		if !configured {
			if c.lastGroup != nil && c.lastGroup.Peek() == GroupReviewMarkers {
				c.lastGroup.Set(GroupTranscript)
			}
			if c.trailingGroup != nil && c.trailingGroup.Peek() == GroupReviewMarkers {
				c.setTrailingGroup(GroupTranscript)
			}
		}
		if c.review.rev != nil {
			c.review.rev.Set(c.review.rev.Peek() + 1)
		}
	})
}

// SetOnTranscriptCreateSubclip registers the callback invoked when the user selects
// one or more transcript cues and clicks the "Create Subclip" action pill.
func (c *Controller) SetOnTranscriptCreateSubclip(fn func(startSec, endSec float64, text string)) {
	c.review.mu.Lock()
	c.review.onTranscriptCreateSubclip = fn
	c.review.mu.Unlock()
	c.bumpReviewMarkersRev()
}

// ShowReviewMarkersTab opens the unified right sidebar on the Studio Markers & Subclips tab.
func (c *Controller) ShowReviewMarkersTab() {
	if !c.hasReviewMarkersConfigured() {
		return
	}
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(GroupReviewMarkers)
	c.setTrailingGroup(GroupReviewMarkers)
}

func (c *Controller) hasReviewMarkersTabTracked() bool {
	if c.review.rev != nil {
		_ = c.review.rev.Get()
	}
	c.review.mu.RLock()
	configured := c.review.configured
	c.review.mu.RUnlock()
	return configured
}

func (c *Controller) hasReviewMarkersConfigured() bool {
	c.review.mu.RLock()
	configured := c.review.configured
	c.review.mu.RUnlock()
	return configured
}

func (c *Controller) hasTranscriptSubclipCallbackTracked() bool {
	if c.review.rev != nil {
		_ = c.review.rev.Get()
	}
	c.review.mu.RLock()
	has := c.review.onTranscriptCreateSubclip != nil
	c.review.mu.RUnlock()
	return has
}

func (c *Controller) invokeTranscriptCreateSubclip(startSec, endSec float64, text string) {
	c.review.mu.RLock()
	fn := c.review.onTranscriptCreateSubclip
	c.review.mu.RUnlock()
	if fn != nil {
		fn(startSec, endSec, text)
	}
}

func reviewMarkersTabLabel() string {
	lbl := i18n.T("review.markers.title")
	if lbl == "" || lbl == "review.markers.title" {
		return "Markers"
	}
	return lbl
}

func transcriptCreateSubclipLabel() string {
	lbl := i18n.T("review.subclips.fromTranscript")
	if lbl == "" || lbl == "review.subclips.fromTranscript" {
		return "Create Subclip"
	}
	return lbl
}

func (c *Controller) renderReviewMarkersPane() {
	ui.Dynamic(func() {
		if c.review.rev != nil {
			_ = c.review.rev.Get()
		}
		c.review.mu.RLock()
		clipReader := c.review.clip
		markersReader := c.review.markers
		subclipsReader := c.review.subclips
		actions := c.review.actions
		paneState := c.review.paneState
		c.review.mu.RUnlock()

		if paneState == nil {
			paneState = uireview.NewMarkersPaneState()
		}

		hudMemo := ui.NewMemoFunc(func() uireview.HUDState {
			snap := c.snap.Get()
			rate := timecode.Rate{Num: 24, Den: 1}
			var clipName string
			var sourceTC timecode.Source
			var durSec = snap.Duration

			if clipReader != nil {
				if clip := clipReader.Get(); clip != nil {
					if clip.Path != "" {
						clipName = filepath.Base(clip.Path)
					}
					if clip.FPSNum > 0 && clip.FPSDen > 0 {
						cand := timecode.Rate{Num: int(clip.FPSNum), Den: int(clip.FPSDen), DropFrame: clip.DropFrame}
						if err := cand.Validate(); err == nil {
							rate = cand
						}
					}
					if clip.TechMeta.DurationSec > 0 && durSec <= 0 {
						durSec = clip.TechMeta.DurationSec
					}
					if strings.TrimSpace(clip.StartTC) != "" {
						if tc, err := timecode.Parse(clip.StartTC, rate); err == nil {
							sourceTC = timecode.Source{HasTimecode: true, Timecode: tc, ReelName: clip.ReelName}
						}
					}
				}
			}
			if clipName == "" && snap.Title != "" {
				clipName = snap.Title
			}
			if snap.FPS > 0 && rate.Num == 24 && rate.Den == 1 && clipReader == nil {
				fpsNum := int(math.Round(snap.FPS))
				if fpsNum > 0 {
					cand := timecode.Rate{Num: fpsNum, Den: 1}
					if err := cand.Validate(); err == nil {
						rate = cand
					}
				}
			}

			elapsed := max(0.0, snap.Position)
			fps := float64(rate.Num) / float64(rate.Den)
			frameNum := int64(math.Round(elapsed * fps))
			tcStr := ""
			if tc, err := timecode.FromFrames(frameNum, rate); err == nil {
				tcStr = tc.String()
			}

			return uireview.HUDState{
				WorkspaceMode: review.ModeStudio,
				ClipName:      clipName,
				Timecode:      tcStr,
				ElapsedSec:    elapsed,
				DurationSec:   durSec,
				FrameNum:      frameNum,
				Rate:          rate,
				SourceTC:      sourceTC,
			}
		}, nil)

		effectiveActions := actions
		if effectiveActions.OnSeekToFrame == nil && c.core != nil {
			effectiveActions.OnSeekToFrame = func(_ int64, timeSec float64) {
				c.seekTranscriptSeconds(timeSec)
			}
		}

		uireview.RenderMarkersPane(paneState, hudMemo, markersReader, subclipsReader, nil, effectiveActions)
	})
}

// ToggleTranscriptCueSelection toggles clickedID in the current selection, or selects
// the contiguous cue range from anchorID to clickedID when rangeSelect is true.
func ToggleTranscriptCueSelection(cues []subtitle.Cue, current []string, anchorID, clickedID string, rangeSelect bool) (next []string, nextAnchor string) {
	if clickedID == "" {
		return slices.Clone(current), anchorID
	}
	if rangeSelect && anchorID != "" {
		anchorIdx, clickIdx := -1, -1
		for i, cue := range cues {
			if cue.ID == anchorID {
				anchorIdx = i
			}
			if cue.ID == clickedID {
				clickIdx = i
			}
		}
		if anchorIdx >= 0 && clickIdx >= 0 {
			lo, hi := anchorIdx, clickIdx
			if lo > hi {
				lo, hi = hi, lo
			}
			out := make([]string, 0, hi-lo+1)
			for i := lo; i <= hi; i++ {
				out = append(out, cues[i].ID)
			}
			return out, anchorID
		}
	}

	if idx := slices.Index(current, clickedID); idx >= 0 {
		out := make([]string, 0, len(current)-1)
		out = append(out, current[:idx]...)
		out = append(out, current[idx+1:]...)
		nextA := anchorID
		if nextA == clickedID {
			if len(out) > 0 {
				nextA = out[len(out)-1]
			} else {
				nextA = ""
			}
		}
		return out, nextA
	}
	out := append(slices.Clone(current), clickedID)
	return out, clickedID
}

// BuildTranscriptSubclipRange computes the exact [startSec, endSec] span and newline-joined
// transcript text across the selected cues in canonical timeline order.
func BuildTranscriptSubclipRange(cues []subtitle.Cue, selectedIDs []string) (startSec, endSec float64, combinedText string, count int, ok bool) {
	if len(cues) == 0 || len(selectedIDs) == 0 {
		return 0, 0, "", 0, false
	}
	selSet := make(map[string]struct{}, len(selectedIDs))
	for _, id := range selectedIDs {
		selSet[id] = struct{}{}
	}

	var (
		minStartMs int64
		maxEndMs   int64
		lines      []string
		found      bool
	)
	for i, cue := range cues {
		if _, match := selSet[cue.ID]; !match {
			continue
		}
		cStart := max(int64(0), cue.StartMs)
		cEnd := cue.EndMs
		if cEnd <= cStart {
			if i+1 < len(cues) && cues[i+1].StartMs > cStart {
				cEnd = cues[i+1].StartMs
			} else {
				cEnd = cStart + 1000
			}
		}
		if !found {
			minStartMs = cStart
			maxEndMs = cEnd
			found = true
		} else {
			if cStart < minStartMs {
				minStartMs = cStart
			}
			if cEnd > maxEndMs {
				maxEndMs = cEnd
			}
		}
		if txt := strings.TrimSpace(cue.Text); txt != "" {
			lines = append(lines, txt)
		}
		count++
	}
	if !found {
		return 0, 0, "", 0, false
	}
	return float64(minStartMs) / 1000.0, float64(maxEndMs) / 1000.0, strings.Join(lines, "\n"), count, true
}

func (c *Controller) renderTranscriptSubclipBar(
	cuesMemo ui.Reader[[]subtitle.Cue],
	selectedCueIDs *ui.Signal[[]string],
	selectionAnchorID *ui.Signal[string],
) {
	tk := chrome.Cinema
	ui.Show(func() bool {
		return c.hasTranscriptSubclipCallbackTracked() && len(selectedCueIDs.Get()) > 0
	}, func() {
		ui.Row().
			Label("Transcript Subclip Selection Bar").
			Style(
				s.Width(s.Fill),
				s.Padding(8, 12),
				s.Gap(8),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.NoShrink(true),
				s.Background(tk.PopupBg),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(tk.Hairline),
			).Children(func() {
			ui.Text(func() string {
				startSec, endSec, _, count, ok := BuildTranscriptSubclipRange(cuesMemo.Get(), selectedCueIDs.Get())
				if !ok {
					return ""
				}
				return fmt.Sprintf("%d · %s – %s",
					count,
					subtitle.FormatTranscriptClock(int64(math.Round(startSec*1000))),
					subtitle.FormatTranscriptClock(int64(math.Round(endSec*1000))),
				)
			}).Label("Transcript Subclip Range Summary").Style(
				s.FontSize(11.5),
				s.FontFeatures("tnum"),
				s.TextColor(tk.TextSecondary),
				s.SingleLine(true),
			)

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.ButtonBase().
					Label("Clear transcript selection").
					Tooltip(i18n.T("review.markers.clearSelection")).
					OnClick(func() {
						selectedCueIDs.Set(nil)
						selectionAnchorID.Set("")
					}).
					Style(
						s.Height(26),
						s.Padding(0, 8),
						s.Radius(13),
						s.Background(s.Transparent),
						s.BorderWidth(1),
						s.BorderColor(tk.Border),
						s.TextColor(tk.TextSecondary),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
					).Children(func() {
					ui.Icon(chrome.Icon("x")).Style(s.Width(12), s.Height(12))
				})

				pillLabel := transcriptCreateSubclipLabel()
				ui.ButtonBase().
					Label(pillLabel).
					Tooltip(pillLabel).
					OnClick(func() {
						startSec, endSec, text, _, ok := BuildTranscriptSubclipRange(cuesMemo.Peek(), selectedCueIDs.Peek())
						if !ok {
							return
						}
						c.invokeTranscriptCreateSubclip(startSec, endSec, text)
						selectedCueIDs.Set(nil)
						selectionAnchorID.Set("")
					}).
					Style(
						s.Height(26),
						s.Padding(0, 11),
						s.Radius(13),
						s.Background(tk.Accent),
						s.TextColor(tk.AccentText),
						s.Gap(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						ui.Animate(chrome.ControlPress),
						s.Hover(s.Background(tk.Accent.Alpha(0.88))),
						s.Pressed(s.Scale(0.97)),
					).Children(func() {
					ui.Icon(chrome.Icon("bookmark")).Style(s.Width(12), s.Height(12), s.NoShrink(true))
					ui.Text(pillLabel).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
					)
				})
			})
		})
	})
}
