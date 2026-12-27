// Ported verbatim from github.com/yetone/alma/desktop-native/internal/app (MIT License).
// Sources: mp_shimmer.go, m1_shimmer.go, m1_streamcursor.go, y2_origin.go.

package sidebar

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

// ---- 2s Linear Shimmer Sweep (mp_shimmer.go, m1_shimmer.go) ----

const (
	almaShimmerPeriod = 2 * time.Second
	almaShimmerBaseA  = float32(0.45)
	almaShimmerGainA  = float32(0.495) // .45 + .9*f*(1 - .45) = .45 + .495*f
	almaShimmerStillA = float32(0.65)
)

// almaShimmerPhase is mpShimmerPhase: linear progress (0–1) on the shared clock
// so every shimmering label in the window sweeps in unison.
func almaShimmerPhase(now time.Time) float32 {
	n := almaClockSince(now)
	return float32(n%int64(almaShimmerPeriod)) / float32(almaShimmerPeriod)
}

// almaShimmerBand is mpShimmerBand: the light-band cover (0–1) at normalized
// horizontal coordinate x ∈ [0, 1] for phase t ∈ [0, 1].
func almaShimmerBand(x, t float32) float32 {
	left := -0.5 + 1.75*t
	u := (x - left) / 0.5
	switch {
	case u <= 0 || u >= 1:
		return 0
	case u < 0.4:
		return u / 0.4
	case u <= 0.6:
		return 1
	}
	return (1 - u) / 0.4
}

// almaShimmerCache caches the shaped TextLayout and normalized per-rune X
// centers so every 25fps paint frame performs zero shaping and zero heap allocs.
type almaShimmerCache struct {
	text    string
	width   float32
	lay     *ui.TextLayout
	centers []float32
}

func (c *almaShimmerCache) ensure(pt *ui.Painter, text string, attrs s.Attr, width float32) *ui.TextLayout {
	if c.lay != nil && c.text == text && c.width == width {
		return c.lay
	}
	c.text = text
	c.width = width
	shapeW := width
	if shapeW > 0 {
		shapeW += 1
	}
	c.lay = pt.ShapeText(text, attrs, shapeW)
	if c.lay == nil {
		c.centers = c.centers[:0]
		return nil
	}
	n := utf8.RuneCountInString(text)
	if cap(c.centers) < n {
		c.centers = make([]float32, n)
	} else {
		c.centers = c.centers[:n]
	}
	totalW := c.lay.Width
	if totalW < 1 {
		totalW = max(1, width)
	}
	for i := 0; i < n; i++ {
		x0, _, _ := c.lay.Caret(i)
		x1, _, _ := c.lay.Caret(i + 1)
		mid := (x0 + x1) * 0.5
		if x1 <= x0 {
			mid = x0
		}
		norm := mid / totalW
		if norm < 0 {
			norm = 0
		} else if norm > 1 {
			norm = 1
		}
		c.centers[i] = norm
	}
	return c.lay
}

func (c *almaShimmerCache) paint(pt *ui.Painter, r ui.Rect, text string, attrs s.Attr, fg s.Color, active, disableAnim bool) {
	if text == "" {
		return
	}
	lay := c.ensure(pt, text, attrs, r.W)
	if lay == nil {
		return
	}
	if !active || disableAnim || pt.ReduceMotion() {
		col := fg
		if active {
			col = fg.Alpha(almaShimmerStillA)
		}
		pt.Text(lay, r.X, r.Y, col)
		return
	}
	pt.AnimationFrameRate(almaAnimClockFPS)
	phase := almaShimmerPhase(pt.Now())
	base := fg.Alpha(almaShimmerBaseA)
	centers := c.centers
	pt.TextColored(lay, r.X, r.Y, base, func(runeIdx int) (s.Color, bool) {
		var x float32
		if runeIdx >= 0 && runeIdx < len(centers) {
			x = centers[runeIdx]
		}
		f := almaShimmerBand(x, phase)
		return fg.Alpha(almaShimmerBaseA + almaShimmerGainA*f), true
	})
}

// renderAlmaShimmerText paints Alma's 2s linear light-band shimmer over crisp
// shaped glyphs (CJK + Latin) with zero element-tree remakes. Under
// disableAnim or ReduceMotion it renders static fg.Alpha(0.65) text.
func renderAlmaShimmerText(label string, fontSize float32, weight int, fg s.Color, disableAnim bool) ui.Element {
	if fontSize <= 0 {
		fontSize = 13
	}
	textAttrs := s.Of(
		s.FontSize(fontSize),
		s.FontWeight(s.Weight(weight)),
		s.LineHeight(1.45),
		s.MaxLines(1),
		s.Ellipsis("…"),
	)
	if disableAnim {
		return ui.Text(label).Style(
			textAttrs,
			s.TextColor(fg.Alpha(almaShimmerStillA)),
			s.Shrink(1),
			s.MinWidth(0),
		).Unselectable()
	}

	var cache almaShimmerCache
	return ui.Text(label).Style(
		textAttrs,
		s.TextColor(s.Transparent),
		s.Shrink(1),
		s.MinWidth(0),
	).Unselectable().Draw(func(pt *ui.Painter, r ui.Rect) {
		cache.paint(pt, r, label, textAttrs, fg, true, false)
	})
}

// renderAlmaShimmerPhaseLabel renders a reactive Alma msgLabel (verb + optional
// rest) that sweeps with the 2s shimmer band while activeReader is true and
// rests as crisp normal verb + muted rest when inactive.
func renderAlmaShimmerPhaseLabel(
	partsReader ui.Reader[[2]string],
	activeReader ui.Reader[bool],
	fg s.Color,
	muted s.Color,
	disableAnim bool,
) {
	const fontSize = float32(13)
	verbAttrs := s.Of(
		s.FontSize(fontSize),
		s.FontWeight(500),
		s.LineHeight(1.45),
		s.NoWrap(true),
		s.MaxLines(1),
		s.Ellipsis("…"),
	)
	restAttrs := s.Of(
		s.FontSize(fontSize),
		s.FontWeight(400),
		s.LineHeight(1.45),
		s.MaxLines(1),
		s.Ellipsis("…"),
	)

	var verbText, restText string
	var isActive bool
	var verbCache, restCache almaShimmerCache

	// Verb element: transparent while shimmering so Draw paints the gradient glyphs.
	ui.Text(func() string {
		v := partsReader.Get()[0]
		verbText = v
		return v
	}).Style(s.Dynamic(func() s.Attr {
		act := activeReader != nil && activeReader.Get()
		isActive = act
		col := fg
		if act {
			if disableAnim {
				col = fg.Alpha(almaShimmerStillA)
			} else {
				col = s.Transparent
			}
		}
		return s.Of(
			verbAttrs,
			s.TextColor(col),
			s.NoWrap(true),
			s.NoShrink(true),
		)
	})).Unselectable().Draw(func(pt *ui.Painter, r ui.Rect) {
		if !isActive || disableAnim {
			return
		}
		verbCache.paint(pt, r, verbText, verbAttrs, fg, true, false)
	})

	// Optional muted rest element: shimmers together with verb while active.
	ui.Show(func() bool { return partsReader.Get()[1] != "" }, func() {
		ui.Text(func() string {
			v := partsReader.Get()[1]
			restText = v
			return v
		}).Style(s.Dynamic(func() s.Attr {
			act := activeReader != nil && activeReader.Get()
			isActive = act
			col := muted
			if act {
				if disableAnim {
					col = fg.Alpha(almaShimmerStillA)
				} else {
					col = s.Transparent
				}
			}
			return s.Of(
				restAttrs,
				s.TextColor(col),
				s.NoShrink(false),
				s.Shrink(1),
				s.MinWidth(0),
			)
		})).Unselectable().Draw(func(pt *ui.Painter, r ui.Rect) {
			if !isActive || disableAnim {
				return
			}
			restCache.paint(pt, r, restText, restAttrs, fg, true, false)
		})
	})
}

// ---- Streaming Cursor (m1_streamcursor.go) ----

const (
	almaStreamCursorPeriod = 1200 * time.Millisecond
	almaStreamCursorFPS    = 30
)

var almaCSSEaseInOut = ui.CubicBezier(0.42, 0, 0.58, 1)

// almaStreamCursorAt is Alma's m1StreamCursorAt: streamingCursorPulse at
// progress t ∈ [0, 1] of a 1200ms period (opacity .4 -> .9 -> .4, scaleY 1 -> 1.05 -> 1).
func almaStreamCursorAt(t float32) (op, sy float32) {
	k := t * 2
	if k > 1 {
		k = 2 - k
	}
	e := almaCSSEaseInOut(k)
	return 0.4 + 0.5*e, 1 + 0.05*e
}

// renderAlmaStreamCursor is Alma's m1StreamCursor: the pulsing primary '▎' bar
// rendered directly beneath a standalone tool card while the turn is streaming.
func renderAlmaStreamCursor(accent s.Color, disableAnim bool) ui.Element {
	const bodySize = float32(14)
	const lh = bodySize * 1.5
	return ui.Box().
		Label("Streaming cursor").
		Style(
			s.Width(10),
			s.Height(lh),
			s.NoShrink(true),
		).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			op, sy := float32(0.6), float32(1)
			if !disableAnim && !pt.ReduceMotion() {
				n := almaClockSince(pt.Now())
				t := float32(n%int64(almaStreamCursorPeriod)) / float32(almaStreamCursorPeriod)
				op, sy = almaStreamCursorAt(t)
				pt.AnimationFrameRate(almaStreamCursorFPS)
			}
			w := bodySize * 0.602 / 4
			h := bodySize * 1.17 * sy
			cy := r.Y + r.H/2
			baseA := float32(accent.A) / 255
			if baseA <= 0 {
				baseA = 1
			}
			pt.Fill(ui.Rect{X: r.X, Y: cy - h/2, W: w, H: h}, accent.Alpha(baseA*op), 0)
		})
}

// ---- y2TypingFooter & y2WaitNote (y2_origin.go) ----

// almaWaitQuiet is y2WaitQuiet: how long an empty streaming turn stays quiet
// before showing the elapsed time and context token count beside "Thinking...".
const almaWaitQuiet = 10 * time.Second

func formatAlmaTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "M"
	case n >= 1000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e3), ".0") + "k"
	default:
		return fmt.Sprint(n)
	}
}

func runContextTokens(run *harness.Run) int {
	if run == nil {
		return 0
	}
	if run.ContextStatus != nil && run.ContextStatus.EstimatedTokens > 0 {
		return run.ContextStatus.EstimatedTokens
	}
	if run.Usage.InputTokens > 0 {
		return run.Usage.InputTokens
	}
	return 0
}

// almaWaitText formats y2WaitText: empty before almaWaitQuiet (10s), then
// "15s" or "15s · ~24.9k tokens of context" (localized in zh/ja/ko).
func almaWaitText(waited time.Duration, run *harness.Run) string {
	if waited < almaWaitQuiet {
		return ""
	}
	elapsed := formatLiveElapsed(waited)
	tokens := runContextTokens(run)
	if tokens <= 0 {
		return elapsed
	}
	tokStr := formatAlmaTokens(tokens)
	return elapsed + " · " + agentTf(
		"sidebar.agent.waitContext",
		agentLoc(
			"~{tokens} tokens of context",
			"约 {tokens} tokens 上下文",
			"约 {tokens} トークン",
			"약 {tokens} 토큰",
		),
		map[string]any{"tokens": tokStr},
	)
}

// renderAlmaTypingIndicator is Alma's y2TypingFooter:
// 16px 3D LoadingOrb + shimmering "Thinking..." + muted 11px y2WaitNote that
// remains hidden for the first 10 seconds (y2WaitQuiet).
func renderAlmaTypingIndicator(
	state *AgentReplyUIState,
	msgID string,
	runReader ui.Reader[*harness.Run],
	kind almaOrbKind,
	label string,
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	now := time.Now()
	if ctx != nil {
		now = ctx.Now()
	}
	startedAt := state.liveStartTime(msgID, now)
	if label == "" {
		label = agentT("sidebar.agent.phase.thinking", "Thinking") + "..."
	}

	waitedInit := max(time.Duration(0), now.Sub(startedAt))
	waitSecSig := ui.NewSignal(int(waitedInit / time.Second))

	var tickCancel func()
	var scheduleWait func()
	scheduleWait = func() {
		if ctx == nil || tickCancel != nil {
			return
		}
		waited := max(time.Duration(0), ctx.Now().Sub(startedAt))
		var delay time.Duration
		if waited < almaWaitQuiet {
			delay = almaWaitQuiet - waited
		} else {
			delay = time.Second - waited%time.Second
		}
		if delay < 10*time.Millisecond {
			delay = 10 * time.Millisecond
		}
		tickCancel = ctx.After(delay, func() {
			tickCancel = nil
			cur := max(time.Duration(0), ctx.Now().Sub(startedAt))
			sec := int(cur / time.Second)
			if waitSecSig.Peek() != sec {
				waitSecSig.Set(sec)
			}
			scheduleWait()
		})
	}
	scheduleWait()
	ui.OnCleanup(func() {
		if tickCancel != nil {
			tickCancel()
			tickCancel = nil
		}
	})

	ui.Row().
		Label("Alma typing indicator").
		Style(
			s.Width(s.Fill),
			s.Padding(4, 0, 8, 0),
			s.Gap(8),
			s.Align(s.Center),
			s.Justify(s.Start),
		).
		Children(func() {
			renderAlmaLoadingOrb(kind, 16, true, opts.DisableAnim)
			renderAlmaShimmerText(label, 13, 500, tk.textPrimary, opts.DisableAnim)

			ui.Show(func() bool {
				return time.Duration(waitSecSig.Get())*time.Second >= almaWaitQuiet
			}, func() {
				ui.Text(func() string {
					var r *harness.Run
					if runReader != nil {
						r = runReader.Get()
					}
					return almaWaitText(time.Duration(waitSecSig.Get())*time.Second, r)
				}).Style(
					s.FontSize(11),
					s.LineHeight(1.45),
					s.FontFeatures("tnum"),
					s.TextColor(tk.textSecondary.Alpha(0.7)),
					s.MaxLines(1),
					s.Ellipsis("…"),
					s.Shrink(1),
					s.MinWidth(0),
				).Unselectable()
			})
		})
}
