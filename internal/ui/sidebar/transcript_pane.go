package sidebar

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type bilingualPreference struct {
	enabled      bool
	secondaryKey string
}

type speakerPaletteColors struct {
	avatarBg   s.Color
	avatarText s.Color
	ring       s.Color
}

// vidbeeSpeakerPalette mirrors VidBee's 8-color SPEAKER_COLOR_PALETTE (dark mode).
var vidbeeSpeakerPalette = []speakerPaletteColors{
	{avatarBg: s.RGBA(14, 165, 233, 0.16), avatarText: s.Hex("#7DD3FC"), ring: s.RGBA(14, 165, 233, 0.55)}, // sky
	{avatarBg: s.RGBA(16, 185, 129, 0.16), avatarText: s.Hex("#6EE7B7"), ring: s.RGBA(16, 185, 129, 0.55)}, // emerald
	{avatarBg: s.RGBA(139, 92, 246, 0.16), avatarText: s.Hex("#C4B5FD"), ring: s.RGBA(139, 92, 246, 0.55)}, // violet
	{avatarBg: s.RGBA(245, 158, 11, 0.16), avatarText: s.Hex("#FCD34D"), ring: s.RGBA(245, 158, 11, 0.55)}, // amber
	{avatarBg: s.RGBA(244, 63, 94, 0.16), avatarText: s.Hex("#FDA4AF"), ring: s.RGBA(244, 63, 94, 0.55)},   // rose
	{avatarBg: s.RGBA(6, 182, 212, 0.16), avatarText: s.Hex("#67E8F9"), ring: s.RGBA(6, 182, 212, 0.55)},   // cyan
	{avatarBg: s.RGBA(249, 115, 22, 0.16), avatarText: s.Hex("#FDBA74"), ring: s.RGBA(249, 115, 22, 0.55)}, // orange
	{avatarBg: s.RGBA(99, 102, 241, 0.16), avatarText: s.Hex("#A5B4FC"), ring: s.RGBA(99, 102, 241, 0.55)}, // indigo
}

const (
	// The critically damped spring preserves momentum when cues switch mid-glide.
	followScrollSpringPeriod    = 400 * time.Millisecond
	followScrollSettlePosPx     = 0.5
	followScrollSettleVelPxSec  = 6.0
	followScrollMaxStepDtSec    = 0.05
	transcriptListTopPadding    = 6
	transcriptListBottomPadding = 20
)

type cueBodyMode uint8

const (
	cueBodyInactive cueBodyMode = iota
	cueBodyActiveKaraoke
	cueBodySearch
)

func trackIdentityKey(tr model.Track) string {
	return fmt.Sprintf("%d:%t:%s:%s", tr.ID, tr.External, tr.ExternalFilename, tr.Codec)
}

func trackDisplayLabel(tr model.Track) string {
	langName := ""
	if tr.Lang != "" {
		if resolved := subtitle.LanguageName(tr.Lang); resolved != "" {
			langName = resolved
		} else {
			langName = strings.ToUpper(tr.Lang)
		}
	}
	title := strings.TrimSpace(tr.Title)
	switch {
	case title != "" && langName != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(langName)):
		return langName + " · " + title
	case title != "":
		return title
	case langName != "":
		return langName
	default:
		return fmt.Sprintf("#%d", tr.ID)
	}
}

func resolvePrimarySubtitleTrack(snap player.Snapshot) (model.Track, bool) {
	if len(snap.SubTracks) == 0 {
		return model.Track{}, false
	}
	if snap.SID > 0 {
		for _, tr := range snap.SubTracks {
			if tr.ID == snap.SID {
				return tr, true
			}
		}
	}
	for _, tr := range snap.SubTracks {
		if tr.Selected {
			return tr, true
		}
	}
	for _, tr := range snap.SubTracks {
		if subtitle.IsTextSubtitleCodec(tr.Codec) {
			return tr, true
		}
	}
	return snap.SubTracks[0], true
}

func secondarySubtitleTracks(snap player.Snapshot, primary model.Track, hasPrimary bool) []model.Track {
	if !hasPrimary || len(snap.SubTracks) <= 1 {
		return nil
	}
	out := make([]model.Track, 0, len(snap.SubTracks)-1)
	for _, tr := range snap.SubTracks {
		if tr.ID == primary.ID {
			continue
		}
		if !subtitle.IsTextSubtitleCodec(tr.Codec) {
			continue
		}
		out = append(out, tr)
	}
	return out
}

func resolveSecondarySubtitleTrack(
	snap player.Snapshot,
	candidates []model.Track,
	preferredKey string,
	uiLocale string,
) (model.Track, bool) {
	if len(candidates) == 0 {
		return model.Track{}, false
	}
	if preferredKey != "" {
		for _, tr := range candidates {
			if trackIdentityKey(tr) == preferredKey {
				return tr, true
			}
		}
	}
	if snap.SecondSID > 0 {
		for _, tr := range candidates {
			if tr.ID == snap.SecondSID {
				return tr, true
			}
		}
	}
	uiFamily := subtitle.CaptionLanguageFamily(uiLocale)
	if uiFamily != "" {
		for _, tr := range candidates {
			if subtitle.CaptionLanguageFamily(tr.Lang) == uiFamily {
				return tr, true
			}
		}
	}
	return candidates[0], true
}

func (c *Controller) getBilingualPref(mediaURL string) bilingualPreference {
	c.bilingualMu.RLock()
	defer c.bilingualMu.RUnlock()
	return c.bilingualPrefs[mediaURL]
}

func (c *Controller) setBilingualPref(mediaURL string, pref bilingualPreference) {
	if mediaURL == "" {
		return
	}
	c.bilingualMu.Lock()
	c.bilingualPrefs[mediaURL] = pref
	c.bilingualMu.Unlock()
}

func (c *Controller) preferredSubtitleLanguages() []string {
	if c.cfg == nil {
		return nil
	}
	return strings.FieldsFunc(c.cfg.String(config.KeySubLang), func(ch rune) bool {
		return ch == ',' || ch == ' '
	})
}

func (c *Controller) defaultSubtitleCodepage() string {
	if c.cfg == nil {
		return "auto"
	}
	if cp := strings.TrimSpace(c.cfg.String(config.KeyDefaultEncoding)); cp != "" {
		return cp
	}
	return "auto"
}

func (c *Controller) seekTranscriptSeconds(sec float64) {
	if c.core == nil || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return
	}
	if sec < 0 {
		sec = 0
	}
	_ = c.core.SeekTo(sec)
}

func copyTextToClipboard(ctx *ui.Context, text string) {
	if text == "" {
		return
	}
	if ctx != nil {
		ctx.WriteClipboard(text)
		return
	}
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(text)
	}
}

func formatFullTranscriptForCopy(cues []subtitle.Cue, secondary map[string]string, bilingual bool) string {
	var b strings.Builder
	for i, cue := range cues {
		if i > 0 {
			b.WriteByte('\n')
		}
		if cue.Speaker != "" {
			fmt.Fprintf(&b, "[%s] %s: %s", subtitle.FormatTranscriptClock(cue.StartMs), cue.Speaker, cue.Text)
		} else {
			fmt.Fprintf(&b, "[%s] %s", subtitle.FormatTranscriptClock(cue.StartMs), cue.Text)
		}
		if bilingual {
			if sec := strings.TrimSpace(secondary[cue.ID]); sec != "" {
				b.WriteByte('\n')
				b.WriteString(sec)
			}
		}
	}
	return b.String()
}

type transcriptLoadResult struct {
	key     string
	cues    []subtitle.Cue
	loading bool
	err     error
}

type secondaryLoadResult struct {
	key     string
	cues    []subtitle.Cue
	loading bool
	failed  bool
}

// renderTranscriptPane renders VidBee's Transcript ("文稿") sidebar pane inside BeePlayer's
// right sidebar, keeping 1:1 visual and interaction parity with TranscriptCaptionsPane
// without AI/ASR/cloud/share-card features.
func (c *Controller) renderTranscriptPane(panelWidth ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	isNarrow := ui.NewMemo(func() bool {
		if panelWidth == nil {
			return false
		}
		w := panelWidth.Get()
		return w > 0 && w < 390
	})

	query := ui.NewSignal("")
	activeMatch := ui.NewSignal(0)
	focusedCueID := ui.NewSignal("")
	selectedCueIDs := ui.NewSignalFunc([]string(nil), slices.Equal)
	selectionAnchorID := ui.NewSignal("")
	followPaused := ui.NewSignal(false)
	resumeDir := ui.NewSignal("up") // "up" or "down"
	bilingualMenuOpen := ui.NewSignal(false)
	bilingualRev := ui.NewSignal(0)
	retryRev := ui.NewSignal(0)
	secRetryRev := ui.NewSignal(0)

	initPrimary := func() transcriptLoadResult {
		snap := c.snap.Peek()
		tr, ok := resolvePrimarySubtitleTrack(snap)
		if !ok {
			return transcriptLoadResult{}
		}
		key := fmt.Sprintf("%s|%s|%d", snap.CurrentURL, trackIdentityKey(tr), 0)
		if !subtitle.IsTextSubtitleCodec(tr.Codec) {
			return transcriptLoadResult{key: key, err: subtitle.ErrBitmapSubtitle}
		}
		if cues, err, hit := c.transcriptLoader.peekCache(snap.CurrentURL, tr, c.defaultSubtitleCodepage()); hit {
			return transcriptLoadResult{key: key, cues: cues, err: err}
		}
		return transcriptLoadResult{}
	}()
	initSecondary := func() secondaryLoadResult {
		snap := c.snap.Peek()
		pref := c.getBilingualPref(snap.CurrentURL)
		if !pref.enabled {
			return secondaryLoadResult{}
		}
		primary, hasPrimary := resolvePrimarySubtitleTrack(snap)
		candidates := secondarySubtitleTracks(snap, primary, hasPrimary)
		tr, ok := resolveSecondarySubtitleTrack(snap, candidates, pref.secondaryKey, i18n.Locale())
		if !ok {
			return secondaryLoadResult{}
		}
		key := fmt.Sprintf("%s|%s|%d", snap.CurrentURL, trackIdentityKey(tr), 0)
		if cues, err, hit := c.transcriptLoader.peekCache(snap.CurrentURL, tr, c.defaultSubtitleCodepage()); hit {
			return secondaryLoadResult{key: key, cues: cues, failed: err != nil || len(cues) == 0}
		}
		return secondaryLoadResult{}
	}()

	primaryState := ui.NewSignalFunc(initPrimary, nil)
	secondaryState := ui.NewSignalFunc(initSecondary, nil)

	// Isolate subtitle track & media URL changes from 10Hz playback Position ticks so
	// track resolution, bilingual preferences, and request keys never recompute during playback.
	type transcriptTrackSnap struct {
		currentURL string
		sid        int
		secondSID  int
		subTracks  []model.Track
	}
	trackSnapMemo := ui.NewMemoFunc(func() transcriptTrackSnap {
		sn := c.snap.Get()
		return transcriptTrackSnap{
			currentURL: sn.CurrentURL,
			sid:        sn.SID,
			secondSID:  sn.SecondSID,
			subTracks:  sn.SubTracks,
		}
	}, func(a, b transcriptTrackSnap) bool {
		return a.currentURL == b.currentURL &&
			a.sid == b.sid &&
			a.secondSID == b.secondSID &&
			slices.Equal(a.subTracks, b.subTracks)
	})

	primaryReqKey := ui.NewMemo(func() string {
		ts := trackSnapMemo.Get()
		rev := retryRev.Get()
		tr, ok := resolvePrimarySubtitleTrack(player.Snapshot{
			CurrentURL: ts.currentURL,
			SID:        ts.sid,
			SecondSID:  ts.secondSID,
			SubTracks:  ts.subTracks,
		})
		if !ok {
			return ""
		}
		return fmt.Sprintf("%s|%s|%d", ts.currentURL, trackIdentityKey(tr), rev)
	})

	// Secondary track candidates derived from current track snapshot.
	secondaryTracksMemo := ui.NewMemoFunc(func() []model.Track {
		ts := trackSnapMemo.Get()
		snap := player.Snapshot{
			CurrentURL: ts.currentURL,
			SID:        ts.sid,
			SecondSID:  ts.secondSID,
			SubTracks:  ts.subTracks,
		}
		primary, hasPrimary := resolvePrimarySubtitleTrack(snap)
		return secondarySubtitleTracks(snap, primary, hasPrimary)
	}, func(a, b []model.Track) bool {
		return slices.EqualFunc(a, b, func(x, y model.Track) bool {
			return trackIdentityKey(x) == trackIdentityKey(y) &&
				x.Title == y.Title &&
				x.Lang == y.Lang &&
				x.Selected == y.Selected
		})
	})

	bilingualPrefMemo := ui.NewMemo(func() bilingualPreference {
		_ = bilingualRev.Get()
		return c.getBilingualPref(trackSnapMemo.Get().currentURL)
	})

	type selectedTrack struct {
		track model.Track
		ok    bool
	}

	activeSecondaryTrack := ui.NewMemoFunc(func() selectedTrack {
		ts := trackSnapMemo.Get()
		candidates := secondaryTracksMemo.Get()
		pref := bilingualPrefMemo.Get()
		tr, ok := resolveSecondarySubtitleTrack(player.Snapshot{
			CurrentURL: ts.currentURL,
			SID:        ts.sid,
			SecondSID:  ts.secondSID,
			SubTracks:  ts.subTracks,
		}, candidates, pref.secondaryKey, i18n.Locale())
		return selectedTrack{track: tr, ok: ok}
	}, func(a, b selectedTrack) bool {
		if a.ok != b.ok {
			return false
		}
		if !a.ok {
			return true
		}
		return trackIdentityKey(a.track) == trackIdentityKey(b.track)
	})

	showBilingual := ui.NewMemo(func() bool {
		pref := bilingualPrefMemo.Get()
		if !pref.enabled {
			return false
		}
		return activeSecondaryTrack.Get().ok
	})

	secondaryReqKey := ui.NewMemo(func() string {
		rev := secRetryRev.Get()
		if !showBilingual.Get() {
			return ""
		}
		ts := trackSnapMemo.Get()
		sel := activeSecondaryTrack.Get()
		if !sel.ok {
			return ""
		}
		return fmt.Sprintf("%s|%s|%d", ts.currentURL, trackIdentityKey(sel.track), rev)
	})

	// Async primary transcript loading watcher with cancellation.
	var primaryCancel context.CancelFunc
	ui.OnCleanup(func() {
		if primaryCancel != nil {
			primaryCancel()
		}
	})
	ui.Watch(primaryReqKey.Get, func(reqKey, _ string) {
		if primaryCancel != nil {
			primaryCancel()
			primaryCancel = nil
		}
		if reqKey == "" {
			primaryState.Set(transcriptLoadResult{})
			return
		}
		snap := c.snap.Peek()
		tr, ok := resolvePrimarySubtitleTrack(snap)
		if !ok {
			primaryState.Set(transcriptLoadResult{})
			return
		}
		if !subtitle.IsTextSubtitleCodec(tr.Codec) {
			primaryState.Set(transcriptLoadResult{key: reqKey, err: subtitle.ErrBitmapSubtitle})
			return
		}
		bypass := retryRev.Peek() > 0
		codepage := c.defaultSubtitleCodepage()
		if !bypass {
			if cur := primaryState.Peek(); cur.key == reqKey && !cur.loading {
				return
			}
			if cues, err, hit := c.transcriptLoader.peekCache(snap.CurrentURL, tr, codepage); hit {
				primaryState.Set(transcriptLoadResult{
					key:     reqKey,
					cues:    cues,
					loading: false,
					err:     err,
				})
				return
			}
		}
		primaryState.Set(transcriptLoadResult{key: reqKey, loading: true})
		loadCtx, cancel := context.WithCancel(context.Background())
		primaryCancel = cancel
		mediaURL := snap.CurrentURL
		subTracks := snap.SubTracks
		prefLangs := c.preferredSubtitleLanguages()

		go func() {
			cues, err := c.transcriptLoader.load(loadCtx, mediaURL, tr, subTracks, codepage, prefLangs, bypass)
			if loadCtx.Err() != nil {
				return
			}
			c.dispatch(func() {
				if primaryReqKey.Peek() != reqKey {
					return
				}
				primaryState.Set(transcriptLoadResult{
					key:     reqKey,
					cues:    cues,
					loading: false,
					err:     err,
				})
			})
		}()
	})

	// Async secondary bilingual subtitle loading watcher with cancellation.
	var secCancel context.CancelFunc
	ui.OnCleanup(func() {
		if secCancel != nil {
			secCancel()
		}
	})
	ui.Watch(secondaryReqKey.Get, func(reqKey, _ string) {
		if secCancel != nil {
			secCancel()
			secCancel = nil
		}
		if reqKey == "" {
			secondaryState.Set(secondaryLoadResult{})
			return
		}
		snap := c.snap.Peek()
		sel := activeSecondaryTrack.Peek()
		if !sel.ok {
			secondaryState.Set(secondaryLoadResult{})
			return
		}
		tr := sel.track
		bypass := secRetryRev.Peek() > 0
		codepage := c.defaultSubtitleCodepage()
		if !bypass {
			if cur := secondaryState.Peek(); cur.key == reqKey && !cur.loading {
				return
			}
			if cues, err, hit := c.transcriptLoader.peekCache(snap.CurrentURL, tr, codepage); hit {
				secondaryState.Set(secondaryLoadResult{
					key:     reqKey,
					cues:    cues,
					loading: false,
					failed:  err != nil || len(cues) == 0,
				})
				return
			}
		}
		secondaryState.Set(secondaryLoadResult{key: reqKey, loading: true})
		loadCtx, cancel := context.WithCancel(context.Background())
		secCancel = cancel
		mediaURL := snap.CurrentURL
		subTracks := snap.SubTracks
		prefLangs := c.preferredSubtitleLanguages()

		go func() {
			cues, err := c.transcriptLoader.load(loadCtx, mediaURL, tr, subTracks, codepage, prefLangs, bypass)
			if loadCtx.Err() != nil {
				return
			}
			c.dispatch(func() {
				if secondaryReqKey.Peek() != reqKey {
					return
				}
				secondaryState.Set(secondaryLoadResult{
					key:     reqKey,
					cues:    cues,
					loading: false,
					failed:  err != nil || len(cues) == 0,
				})
			})
		}()
	})

	cuesMemo := ui.NewMemoFunc(func() []subtitle.Cue {
		return primaryState.Get().cues
	}, nil)

	speakerOrderMemo := ui.NewMemoFunc(func() map[string]int {
		cues := cuesMemo.Get()
		m := make(map[string]int)
		idx := 0
		for _, cue := range cues {
			if cue.Speaker == "" {
				continue
			}
			if _, exists := m[cue.Speaker]; !exists {
				m[cue.Speaker] = idx
				idx++
			}
		}
		return m
	}, nil)

	alignedSecondaryMemo := ui.NewMemoFunc(func() map[string]string {
		if !showBilingual.Get() {
			return nil
		}
		sec := secondaryState.Get()
		if sec.loading || len(sec.cues) == 0 {
			return nil
		}
		return subtitle.AlignBilingualCues(cuesMemo.Get(), sec.cues)
	}, nil)

	hasQueryMemo := ui.NewMemo(func() bool {
		return strings.TrimSpace(query.Get()) != ""
	})

	visibleCuesMemo := ui.NewMemoFunc(func() []subtitle.Cue {
		cues := cuesMemo.Get()
		q := strings.TrimSpace(query.Get())
		if q == "" {
			return cues
		}
		secMap := alignedSecondaryMemo.Get()
		out := make([]subtitle.Cue, 0, len(cues))
		for _, cue := range cues {
			if subtitle.MatchesTranscriptQuery(q, cue.Text, secMap[cue.ID], cue.Speaker) {
				out = append(out, cue)
			}
		}
		return out
	}, nil)

	currentTimeMsMemo := ui.NewMemo(func() int64 {
		pos := c.snap.Get().Position
		if math.IsNaN(pos) || math.IsInf(pos, 0) || pos < 0 {
			return 0
		}
		return int64(math.Round(pos * 1000))
	})

	activeCueIndexMemo := ui.NewMemo(func() int {
		return subtitle.CueIndexAtTime(cuesMemo.Get(), currentTimeMsMemo.Get())
	})

	activeCueIDMemo := ui.NewMemo(func() string {
		cues := cuesMemo.Get()
		idx := activeCueIndexMemo.Get()
		if idx < 0 || idx >= len(cues) {
			return ""
		}
		return cues[idx].ID
	})

	activeMatchIDMemo := ui.NewMemo(func() string {
		if !hasQueryMemo.Get() {
			return ""
		}
		vis := visibleCuesMemo.Get()
		if len(vis) == 0 {
			return ""
		}
		idx := activeMatch.Get()
		if idx < 0 || idx >= len(vis) {
			idx = 0
		}
		return vis[idx].ID
	})

	activeCueSel := ui.NewSelector(activeCueIDMemo)
	activeMatchSel := ui.NewSelector(activeMatchIDMemo)
	focusedCueSel := ui.NewSelector(focusedCueID)
	selectedCueSetMemo := ui.NewMemoFunc(func() map[string]struct{} {
		ids := selectedCueIDs.Get()
		if len(ids) == 0 {
			return nil
		}
		m := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			m[id] = struct{}{}
		}
		return m
	}, nil)
	reduceMotionMemo := ui.NewMemo(func() bool {
		return c.disableAnimations.Get() || (ctx != nil && ctx.Preferences().ReduceMotion)
	})

	// List handle + closed-loop critically damped spring scroller for playback follow & search jump.
	// Driving relative ScrollBy deltas from live LayoutBounds avoids virtual-list height-estimate
	// drift (which causes backward jerks/final snaps on variable-height lists) and preserves scroll
	// velocity across rapid consecutive cue switches.
	var listPtr *ui.ListElement[subtitle.Cue, string]
	mountedRows := make(map[string]ui.Element)
	var lastFollowedIdx = -1
	var lastPosMs int64 = -1
	var wheelAccum float32

	const followScrollOmega = 2 * math.Pi / (float64(followScrollSpringPeriod) / float64(time.Second))
	type followScrollState struct {
		targetCueID   string
		velocity      float64
		active        bool
		lastErrorY    float64
		hasLastErrorY bool
		stalledFrames int
		loop          *ui.FrameLoop
	}
	followScroll := &followScrollState{}
	stopFollowScroll := func() {
		followScroll.active = false
		followScroll.targetCueID = ""
		followScroll.velocity = 0
		followScroll.hasLastErrorY = false
		followScroll.stalledFrames = 0
		if followScroll.loop != nil {
			followScroll.loop.Stop()
		}
	}
	followScroll.loop = ui.OnFrame(func(f ui.Frame) bool {
		if !followScroll.active || listPtr == nil || !listPtr.Valid() || reduceMotionMemo.Peek() {
			stopFollowScroll()
			return false
		}
		rowEl, ok := mountedRows[followScroll.targetCueID]
		if !ok || !rowEl.Valid() {
			vis := visibleCuesMemo.Peek()
			for i, cue := range vis {
				if cue.ID == followScroll.targetCueID {
					listPtr.ScrollTo(i, s.Center)
					break
				}
			}
			stopFollowScroll()
			return false
		}
		listRect := listPtr.LayoutBounds()
		rowRect := rowEl.LayoutBounds()
		if listRect.H <= 0 || rowRect.H <= 0 {
			return true
		}
		// Match the padded content area used by List.ScrollTo with center alignment.
		viewportCenterY := listRect.Y + (listRect.H+transcriptListTopPadding-transcriptListBottomPadding)/2
		errorY := float64(rowRect.Y + rowRect.H/2 - viewportCenterY)
		if math.Abs(errorY) <= followScrollSettlePosPx && math.Abs(followScroll.velocity) <= followScrollSettleVelPxSec {
			if math.Abs(errorY) > 0.05 {
				listPtr.ScrollBy(float32(errorY))
			}
			stopFollowScroll()
			return false
		}
		dt := f.Delta.Seconds()
		if dt <= 0 {
			return true
		}
		if dt > followScrollMaxStepDtSec {
			dt = followScrollMaxStepDtSec
		}
		x := -errorY
		b := followScroll.velocity + followScrollOmega*x
		decay := math.Exp(-followScrollOmega * dt)
		xNext := (x + b*dt) * decay
		vNext := (followScroll.velocity - followScrollOmega*b*dt) * decay
		step := xNext - x

		if followScroll.hasLastErrorY && math.Abs(step) >= 0.25 && math.Abs(errorY-followScroll.lastErrorY) < 0.02 {
			followScroll.stalledFrames++
			if followScroll.stalledFrames >= 2 {
				stopFollowScroll()
				return false
			}
		} else {
			followScroll.stalledFrames = 0
		}
		followScroll.lastErrorY = errorY
		followScroll.hasLastErrorY = true
		followScroll.velocity = vNext

		if math.Abs(step) < 1e-4 {
			return true
		}
		if !listPtr.ScrollBy(float32(step)) {
			stopFollowScroll()
			return false
		}
		return true
	})
	followScroll.loop.Stop()

	animateFollowToCue := func(cueID string) {
		followScroll.targetCueID = cueID
		followScroll.active = true
		followScroll.hasLastErrorY = false
		followScroll.stalledFrames = 0
		if followScroll.loop != nil {
			followScroll.loop.Start()
		}
	}

	scrollToRow := func(idx int, smooth bool) {
		if listPtr == nil || !listPtr.Valid() || idx < 0 {
			return
		}
		if !smooth || reduceMotionMemo.Peek() {
			stopFollowScroll()
			listPtr.ScrollTo(idx, s.Center)
			return
		}
		vis := visibleCuesMemo.Peek()
		if idx >= len(vis) {
			return
		}
		cueID := vis[idx].ID
		if el, ok := mountedRows[cueID]; ok && el.Valid() {
			listRect := listPtr.LayoutBounds()
			rowRect := el.LayoutBounds()
			if listRect.H > 0 && rowRect.H > 0 {
				animateFollowToCue(cueID)
				return
			}
		}
		stopFollowScroll()
		listPtr.ScrollTo(idx, s.Center)
	}

	syncResumeDirection := func(fallback string) {
		activeIdx := activeCueIndexMemo.Peek()
		if listPtr != nil && activeIdx >= 0 {
			first, last := listPtr.Visible()
			if first >= 0 && last >= first {
				if activeIdx < first {
					resumeDir.Set("up")
					return
				}
				if activeIdx > last {
					resumeDir.Set("down")
					return
				}
			}
		}
		if fallback != "" {
			resumeDir.Set(fallback)
		}
	}

	// Auto-follow current playing cue (matching VidBee's seek-jump & follow logic).
	ui.Watch(func() int64 {
		return currentTimeMsMemo.Get()
	}, func(nowMs, _ int64) {
		prevMs := lastPosMs
		lastPosMs = nowMs
		if hasQueryMemo.Peek() || listPtr == nil || !listPtr.Valid() {
			return
		}
		idx := activeCueIndexMemo.Peek()
		if idx < 0 {
			return
		}
		jumped := prevMs >= 0 && math.Abs(float64(nowMs-prevMs)) >= 800
		if jumped {
			if followPaused.Peek() {
				followPaused.Set(false)
			}
			lastFollowedIdx = idx
			scrollToRow(idx, false)
			return
		}
		if followPaused.Peek() {
			syncResumeDirection("")
			return
		}
		if idx != lastFollowedIdx {
			smooth := lastFollowedIdx >= 0 && math.Abs(float64(idx-lastFollowedIdx)) <= 6
			lastFollowedIdx = idx
			scrollToRow(idx, smooth)
		}
	})

	// Scroll to active search match when user clicks prev/next match.
	ui.Watch(func() string {
		return activeMatchIDMemo.Get()
	}, func(matchID, _ string) {
		if matchID == "" || !hasQueryMemo.Peek() {
			return
		}
		vis := visibleCuesMemo.Peek()
		idx := activeMatch.Peek()
		if idx >= 0 && idx < len(vis) {
			scrollToRow(idx, true)
		}
	})

	jumpMatch := func(delta int) {
		vis := visibleCuesMemo.Peek()
		if len(vis) == 0 {
			return
		}
		next := (activeMatch.Peek() + delta + len(vis)) % len(vis)
		activeMatch.Set(next)
	}

	jumpToSearchMatch := func(cueID string) {
		focusedCueID.Set(cueID)
		followPaused.Set(true)
		activeMatch.Set(0)
		query.Set("")
		cues := cuesMemo.Peek()
		for i, cue := range cues {
			if cue.ID == cueID {
				scrollToRow(i, false)
				break
			}
		}
		syncResumeDirection("up")
	}

	resumeFollow := func() {
		focusedCueID.Set("")
		followPaused.Set(false)
		idx := activeCueIndexMemo.Peek()
		lastFollowedIdx = idx
		if idx >= 0 {
			scrollToRow(idx, true)
		}
	}

	rememberBilingual := func(pref bilingualPreference) {
		c.setBilingualPref(c.snap.Peek().CurrentURL, pref)
		bilingualRev.Update(func(v int) int { return v + 1 })
	}

	showToolbar := ui.NewMemo(func() bool {
		st := primaryState.Get()
		if st.loading || st.err != nil {
			return false
		}
		return len(st.cues) > 0
	})

	transcriptToolbarMuts := ui.NewMemoFunc(func() []pluginui.SlotMutation {
		_ = c.pluginUISig.Get()
		_ = c.pluginRegRev.Get()
		reg, _, _ := c.pluginUIDeps()
		if reg == nil {
			return nil
		}
		resolved := reg.ResolveSlot(pluginui.SlotMainSidebarTranscriptToolbar, nil, nil)
		out := make([]pluginui.SlotMutation, 0, len(resolved.Items)+len(resolved.SlotAugments))
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				out = append(out, *it.Mutation)
			}
		}
		out = append(out, resolved.SlotAugments...)
		return out
	}, nil)

	transcriptCueMuts := ui.NewMemoFunc(func() []pluginui.SlotMutation {
		_ = c.pluginUISig.Get()
		_ = c.pluginRegRev.Get()
		reg, _, _ := c.pluginUIDeps()
		if reg == nil {
			return nil
		}
		resolved := reg.ResolveSlot(pluginui.SlotMainSidebarTranscriptCue, nil, nil)
		out := make([]pluginui.SlotMutation, 0, len(resolved.Items)+len(resolved.SlotAugments))
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				out = append(out, *it.Mutation)
			}
		}
		out = append(out, resolved.SlotAugments...)
		return out
	}, nil)

	ui.Column().
		Label("Transcript Pane").
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			// VidBee Transcript toolbar: Search input + search nav + Bilingual split button.
			ui.Show(showToolbar.Get, func() {
				ui.Row().
					Label("Transcript Toolbar").
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							if isNarrow.Get() {
								return s.Of(s.Padding(10, 12, 10, 12), s.Gap(4))
							}
							return s.Of(s.Padding(12, 16, 12, 16), s.Gap(6))
						}),
					).
					Children(func() {
						// Search input (flex-1)
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							renderSidebarSearchInput(
								query,
								i18n.T("sidebar.transcript.searchPlaceholder"),
								i18n.T("sidebar.transcript.searchLabel"),
								func() {
									stopFollowScroll()
									activeMatch.Set(0)
									focusedCueID.Set("")
								},
							)
						})

						// Match counter + Prev / Next match chevrons (shown while searching)
						ui.Show(hasQueryMemo.Get, func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
								ui.Text(func() string {
									vis := visibleCuesMemo.Get()
									if len(vis) == 0 {
										return i18n.T("sidebar.transcript.searchNoMatches")
									}
									cur := activeMatch.Get()
									if cur < 0 || cur >= len(vis) {
										cur = 0
									}
									return i18n.Tf("sidebar.transcript.searchMatches", map[string]any{
										"current": cur + 1,
										"total":   len(vis),
									})
								}).Style(
									s.FontSize(12),
									s.FontFeatures("tnum"),
									s.TextColor(tk.textSecondary),
									s.Padding(0, 4),
									s.NoWrap(true),
								)

								navBtn := func(label, iconName string, delta int) {
									ui.ButtonBase().
										Label(label).
										Tooltip(label).
										Disabled(func() bool { return len(visibleCuesMemo.Get()) == 0 }).
										Style(
											s.Width(32),
											s.Height(32),
											s.Radius(6),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Background(s.Transparent),
											s.TextColor(tk.textSecondary),
											s.Cursor(s.CursorPointer),
											ui.Animate(controlPressTransition),
											s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
											s.Pressed(s.Scale(0.93)),
										).
										OnClick(func() { jumpMatch(delta) }).
										Children(func() {
											ui.Icon(sbIcon(iconName)).Style(s.Width(16), s.Height(16))
										})
								}
								navBtn(i18n.T("sidebar.transcript.searchPrevious"), "chevron-up", -1)
								navBtn(i18n.T("sidebar.transcript.searchNext"), "chevron-down", 1)
							})
						})

						// VidBee Bilingual split button (h-9 w-9 Languages toggle + h-9 w-7 chevron dropdown)
						ui.Row().
							Style(s.NoShrink(true), s.Align(s.Center)).
							Children(func() {
								ui.ButtonBase().
									Label(i18n.T("sidebar.transcript.bilingual")).
									Tooltip(i18n.T("sidebar.transcript.bilingual")).
									Style(
										s.Width(36),
										s.Height(36),
										s.Radius(6, 0, 0, 6),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										ui.Animate(controlPressTransition),
										s.Pressed(s.Scale(0.96)),
										s.Dynamic(func() s.Attr {
											if showBilingual.Get() {
												return s.Of(
													s.BorderColor(tk.accent.Alpha(0.40)),
													s.Background(tk.accent.Alpha(0.10)),
													s.TextColor(tk.textPrimary),
													s.Hover(s.Background(tk.accent.Alpha(0.15))),
												)
											}
											return s.Of(
												s.BorderColor(tk.inputBorder),
												s.Background(tk.inputBg),
												s.TextColor(tk.textSecondary),
												s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
											)
										}),
									).
									OnClick(func() {
										sel := activeSecondaryTrack.Peek()
										if sel.ok {
											pref := bilingualPrefMemo.Peek()
											rememberBilingual(bilingualPreference{
												enabled:      !pref.enabled,
												secondaryKey: trackIdentityKey(sel.track),
											})
											return
										}
										bilingualMenuOpen.Set(!bilingualMenuOpen.Peek())
									}).
									Children(func() {
										ui.Icon(sbIcon("languages")).Style(s.Width(16), s.Height(16))
									})

								dropBtn := ui.ButtonBase().
									Label(i18n.T("sidebar.transcript.secondarySubtitle")).
									Tooltip(i18n.T("sidebar.transcript.secondarySubtitle")).
									Style(
										s.Width(28),
										s.Height(36),
										s.Radius(0, 6, 6, 0),
										s.BorderWidth(1, 1, 1, 0),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										ui.Animate(controlPressTransition),
										s.Pressed(s.Scale(0.96)),
										s.Dynamic(func() s.Attr {
											if showBilingual.Get() {
												return s.Of(
													s.BorderColor(tk.accent.Alpha(0.40)),
													s.Background(tk.accent.Alpha(0.10)),
													s.TextColor(tk.textPrimary),
													s.Hover(s.Background(tk.accent.Alpha(0.15))),
												)
											}
											return s.Of(
												s.BorderColor(tk.inputBorder),
												s.Background(tk.inputBg),
												s.TextColor(tk.textSecondary),
												s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
											)
										}),
									).
									Children(func() {
										ui.Icon(sbIcon("chevron-down")).Style(s.Width(14), s.Height(14))
									})

								darkStudioColors := func() studio.Colors { return studio.DarkColors }
								bilingualMenu := dropBtn.MenuBase(bilingualMenuOpen)
								bilingualMenu.Popup(func(panel ui.Element) {
									panel.Style(
										studio.PopoverPanelStyle(darkStudioColors, 210),
										s.Gap(2),
										s.Overflow(s.Scroll),
										s.Dynamic(func() s.Attr {
											maxW := float32(280)
											minW := float32(210)
											if panelWidth != nil {
												if pw := panelWidth.Get(); pw > 0 {
													avail := max(float32(160), pw-16)
													maxW = min(maxW, avail)
													minW = min(minW, maxW)
												}
											}
											return s.Of(s.MinWidth(minW), s.MaxWidth(maxW))
										}),
									)
									ui.Dynamic(func() {
										candidates := secondaryTracksMemo.Get()
										headerText := i18n.T("sidebar.transcript.secondarySubtitle")
										if len(candidates) == 0 {
											headerText = i18n.T("sidebar.transcript.noSecondarySubtitles")
										}
										ui.Box().Role(ui.RoleNone).Style(s.Padding(6, 12, 6, 12)).Children(func() {
											ui.Text(headerText).Style(
												s.FontSize(11.5),
												s.FontWeight(s.Semibold),
												s.TextColor(tk.textSecondary),
											)
										})

										sel := activeSecondaryTrack.Get()
										selKey := ""
										if sel.ok {
											selKey = trackIdentityKey(sel.track)
										}
										bilingualOn := showBilingual.Get()

										for _, cand := range candidates {
											tr := cand
											trKey := trackIdentityKey(tr)
											checked := bilingualOn && trKey == selKey
											bilingualMenu.Item().
												Label(trackDisplayLabel(tr)).
												Style(
													s.Direction(s.Horizontal),
													s.Width(s.Fill),
													s.Height(36),
													s.MinHeight(36),
													s.Padding(0, 12),
													s.Radius(10),
													s.Gap(8),
													s.Align(s.Center),
													s.Justify(s.Start),
													s.Background(s.Transparent),
													s.TextColor(tk.textPrimary),
													s.Cursor(s.CursorPointer),
													s.Hover(s.Background(tk.hoverBg)),
													s.Focused(s.Background(tk.hoverBg), s.Scale(1.02)),
												).
												OnClick(func() {
													rememberBilingual(bilingualPreference{
														enabled:      true,
														secondaryKey: trKey,
													})
												}).
												Children(func() {
													ui.Box().Role(ui.RoleNone).Style(s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
														if checked {
															ui.Icon(sbIcon("check")).Style(s.Width(13), s.Height(13), s.TextColor(tk.accent))
														}
													})
													ui.Text(trackDisplayLabel(tr)).Role(ui.RoleNone).Style(
														s.Grow(1),
														s.FontSize(13),
														s.SingleLine(true),
														s.TextColor(tk.textPrimary),
													)
												})
										}

										if c.actions.LoadExternalSubDialog != nil {
											bilingualMenu.Separator().Style(s.Width(s.Fill), s.Height(1), s.Margin(4, 8), s.Background(tk.hairline))
											bilingualMenu.Item().
												Label(i18n.T("sidebar.transcript.loadExternalSubtitle")).
												Style(
													s.Direction(s.Horizontal),
													s.Width(s.Fill),
													s.Height(36),
													s.MinHeight(36),
													s.Padding(0, 12),
													s.Radius(10),
													s.Gap(8),
													s.Align(s.Center),
													s.Justify(s.Start),
													s.Background(s.Transparent),
													s.TextColor(tk.textPrimary),
													s.Cursor(s.CursorPointer),
													s.Hover(s.Background(tk.hoverBg)),
													s.Focused(s.Background(tk.hoverBg), s.Scale(1.02)),
												).
												OnClick(func() {
													c.actions.LoadExternalSubDialog(c.core)
												}).
												Children(func() {
													ui.Icon(sbIcon("folder")).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
													ui.Text(i18n.T("sidebar.transcript.loadExternalSubtitle")).Role(ui.RoleNone).Style(
														s.Grow(1),
														s.FontSize(13),
														s.SingleLine(true),
													)
												})
										}
									})
								}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4, EdgeMargin: 8, SwallowOutside: true})
							})

						// AI Translate button (shown only when Agent is configured; lazily initializes Agent on click).
						ui.Show(func() bool {
							return c.agentShell != nil && c.agentShell.isConfiguredTracked()
						}, func() {
							translateLabel := agentT("sidebar.agent.translate", "Translate")
							showText := func() bool {
								return !isNarrow.Get() && !hasQueryMemo.Get()
							}
							ui.ButtonBase().
								Label(translateLabel).
								Tooltip(translateLabel).
								Style(
									s.Height(36),
									s.Radius(6),
									s.BorderWidth(1),
									s.BorderColor(tk.inputBorder),
									s.Background(tk.inputBg),
									s.TextColor(tk.textSecondary),
									s.Gap(5),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(controlPressTransition),
									s.Hover(s.Background(tk.hoverBg), s.BorderColor(tk.inputHoverBorder), s.TextColor(tk.textPrimary)),
									s.Pressed(s.Scale(0.96)),
									s.Dynamic(func() s.Attr {
										if showText() {
											return s.Padding(0, 10)
										}
										return s.Width(36)
									}),
								).
								OnClick(func() {
									c.OpenAgentTranslate()
								}).
								Children(func() {
									ui.Icon(sbIcon("sparkles")).Style(s.Width(14), s.Height(14), s.NoShrink(true))
									ui.Show(showText, func() {
										ui.Text(translateLabel).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.NoWrap(true))
									})
								})
						})

						// Plugin toolbar actions from main.sidebar.transcript.toolbar
						ui.Dynamic(func() {
							muts := transcriptToolbarMuts.Get()
							if len(muts) == 0 {
								return
							}
							_, sduiStore, _ := c.pluginUIDeps()
							ui.Row().Label("Transcript Plugin Toolbar").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
								for _, m := range muts {
									mut := m
									if mut.Surface.Mode == pluginui.SurfaceModeSDUI && sduiStore != nil {
										sid := mut.Surface.SurfaceID
										if sid == "" {
											sid = mut.ID
										}
										if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
											pluginui.RenderSDUI(surf, c.pluginRenderContext())
											continue
										}
									}
									lbl := strings.TrimSpace(mut.Surface.Title)
									if lbl == "" {
										lbl = mut.ID
									}
									tip := strings.TrimSpace(mut.Surface.Tooltip)
									if tip == "" {
										tip = lbl
									}
									ui.ButtonBase().
										Label(lbl).
										Tooltip(tip).
										Style(
											s.Height(36),
											s.MinWidth(36),
											s.Padding(0, 8),
											s.Radius(6),
											s.BorderWidth(1),
											s.BorderColor(tk.inputBorder),
											s.Background(tk.inputBg),
											s.TextColor(tk.textSecondary),
											s.Gap(5),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											ui.Animate(controlPressTransition),
											s.Hover(s.Background(tk.hoverBg), s.BorderColor(tk.inputHoverBorder), s.TextColor(tk.textPrimary)),
											s.Pressed(s.Scale(0.96)),
										).
										OnClick(func() {
											c.dispatchPluginAction(mut, pluginui.SlotMainSidebarTranscriptToolbar, nil)
										}).
										Children(func() {
											ui.Icon(resolveSidebarPluginIcon(mut.Surface.Icon)).Style(s.Width(15), s.Height(15), s.NoShrink(true))
											if mut.Surface.Badge != "" {
												ui.Text(mut.Surface.Badge).Style(s.FontSize(11), s.FontWeight(s.Medium), s.NoWrap(true))
											}
										})
								}
							})
						})
					})
			})

			// Secondary subtitle load error strip (matches VidBee's inline retry notice).
			ui.Show(func() bool {
				return showBilingual.Get() && secondaryState.Get().failed
			}, func() {
				ui.Row().
					Style(s.Padding(4, 16, 6, 16), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).
					Children(func() {
						ui.Text(i18n.T("sidebar.transcript.loadError")).Style(
							s.FontSize(12),
							s.TextColor(tk.textSecondary),
						)
						ui.ButtonBase().
							Label(i18n.T("sidebar.transcript.retry")).
							Style(
								s.Padding(3, 8),
								s.Radius(5),
								s.Background(s.Transparent),
								s.TextColor(tk.textPrimary),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(tk.hoverBg)),
							).
							OnClick(func() {
								secRetryRev.Update(func(v int) int { return v + 1 })
							}).
							Children(func() {
								ui.Text(i18n.T("sidebar.transcript.retry")).Style(s.FontSize(12), s.FontWeight(s.Medium))
							})
					})
			})

			// Main scrollable transcript body + floating follow-resume overlay.
			ui.Box().
				Style(s.Position(s.Relative), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
				Children(func() {
					ui.Dynamic(func() {
						st := primaryState.Get()
						if st.loading {
							ui.Column().
								Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(10)).
								Children(func() {
									ui.Text(i18n.T("sidebar.transcript.loading")).Style(
										s.FontSize(13),
										s.TextColor(tk.textSecondary),
									)
								})
							return
						}

						if errors.Is(st.err, subtitle.ErrBitmapSubtitle) {
							c.renderTranscriptEmptyState(
								"captions-off",
								i18n.T("sidebar.transcript.bitmapTitle"),
								i18n.T("sidebar.transcript.bitmapDescription"),
								true,
							)
							return
						}

						if st.err != nil {
							ui.Column().
								Style(s.Width(s.Fill), s.Align(s.Start), s.Padding(16), s.Gap(12)).
								Children(func() {
									ui.Text(i18n.T("sidebar.transcript.loadError")).Style(
										s.FontSize(14),
										s.FontWeight(s.Medium),
										s.TextColor(tk.danger),
									)
									if detail := strings.TrimSpace(st.err.Error()); detail != "" {
										ui.Box().
											Style(
												s.Width(s.Fill),
												s.Radius(6),
												s.Background(tk.mutedBg.Alpha(0.45)),
												s.Padding(8),
											).
											Children(func() {
												ui.Text(detail).Style(
													s.Width(s.Fill),
													s.FontSize(12),
													s.LineHeight(1.5),
													s.TextColor(tk.textSecondary),
												)
											})
									}
									ui.ButtonBase().
										Label(i18n.T("sidebar.transcript.retry")).
										Style(
											s.Height(32),
											s.Padding(0, 12),
											s.Gap(6),
											s.Radius(6),
											s.Background(tk.accent),
											s.TextColor(tk.accentText),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											ui.Animate(controlPressTransition),
											s.Hover(s.Background(tk.accent.Alpha(0.90))),
											s.Pressed(s.Scale(0.97)),
										).
										OnClick(func() {
											retryRev.Update(func(v int) int { return v + 1 })
										}).
										Children(func() {
											ui.Icon(sbIcon("rotate-cw")).Style(s.Width(14), s.Height(14))
											ui.Text(i18n.T("sidebar.transcript.retry")).Style(s.FontSize(13), s.FontWeight(s.Medium))
										})
								})
							return
						}

						if len(st.cues) == 0 {
							c.renderTranscriptEmptyState(
								"transcript",
								i18n.T("sidebar.transcript.emptyTitle"),
								i18n.T("sidebar.transcript.emptyDescription"),
								true,
							)
							return
						}

						// Virtualized borderless cue list directly on the sidebar background.
						stopFollowScroll()
						clear(mountedRows)
						lastFollowedIdx = -1

						list := ui.List(visibleCuesMemo, func(cue subtitle.Cue) string {
							return cue.ID
						}, func(cue subtitle.Cue, row ui.ListRow) {
							rowHost := row.Element()
							mountedRows[cue.ID] = rowHost
							ui.OnCleanup(func() {
								if cur, ok := mountedRows[cue.ID]; ok && cur == rowHost {
									delete(mountedRows, cue.ID)
								}
							})
							c.renderTranscriptCueRow(
								ctx,
								cue,
								cuesMemo,
								speakerOrderMemo,
								alignedSecondaryMemo,
								showBilingual,
								query,
								hasQueryMemo,
								activeCueSel,
								activeMatchSel,
								focusedCueSel,
								focusedCueID,
								selectedCueIDs,
								selectedCueSetMemo,
								selectionAnchorID,
								currentTimeMsMemo,
								transcriptCueMuts,
								jumpToSearchMatch,
							)
						}).
							EstimatedRowHeight(68).
							Overscan(8).
							RowLabel(func(cue subtitle.Cue) string {
								if cue.Speaker != "" {
									return cue.Speaker + " " + subtitle.FormatTranscriptClock(cue.StartMs) + " " + cue.Text
								}
								return subtitle.FormatTranscriptClock(cue.StartMs) + " " + cue.Text
							}).
							Label("Transcript Captions")

						list.Style(
							s.Width(s.Fill),
							s.Height(s.Fill),
							s.Padding(transcriptListTopPadding, 0, transcriptListBottomPadding, 0),
						)
						list.OnScroll(func(ev ui.ScrollEvent) bool {
							_, dy := ev.Distance()
							if dy != 0 {
								stopFollowScroll()
							}
							if hasQueryMemo.Peek() {
								return false
							}
							fallback := ""
							if dy > 0 {
								fallback = "up"
							} else if dy < 0 {
								fallback = "down"
							}
							if followPaused.Peek() {
								syncResumeDirection(fallback)
								return false
							}
							wheelAccum += float32(math.Abs(float64(dy)))
							if wheelAccum >= 10 {
								wheelAccum = 0
								followPaused.Set(true)
								syncResumeDirection(fallback)
							}
							return false
						})
						listPtr = list
						ui.OnCleanup(func() {
							stopFollowScroll()
							if listPtr == list {
								listPtr = nil
							}
							clear(mountedRows)
						})
						if !hasQueryMemo.Peek() && !followPaused.Peek() {
							if idx := activeCueIndexMemo.Peek(); idx >= 0 {
								lastFollowedIdx = idx
								list.ScrollTo(idx, s.Center)
							}
						}
					})

					// VidBee floating circular follow-resume button (right-3 bottom-6, h-10 w-10 rounded-full).
					ui.Show(func() bool {
						return followPaused.Get() && !hasQueryMemo.Get() && activeCueIDMemo.Get() != "" && len(cuesMemo.Get()) > 0
					}, func() {
						ui.Box().
							Style(
								s.Position(s.Absolute),
								s.Right(12),
								s.Bottom(24),
							).
							Children(func() {
								ui.ButtonBase().
									Label(i18n.T("sidebar.transcript.followResume")).
									Tooltip(i18n.T("sidebar.transcript.followResume")).
									Style(
										s.Width(40),
										s.Height(40),
										s.Radius(20),
										s.Background(tk.panelBg),
										s.BorderWidth(1),
										s.BorderColor(tk.border),
										s.TextColor(tk.textPrimary),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.50)}),
										ui.Animate(controlPressTransition),
										s.Hover(s.Background(tk.hoverBg), s.BorderColor(tk.inputHoverBorder)),
										s.Pressed(s.Scale(0.94)),
									).
									OnClick(resumeFollow).
									Children(func() {
										ui.Icon(func() *ui.SVG {
											if resumeDir.Get() == "down" {
												return sbIcon("chevron-down")
											}
											return sbIcon("chevron-up")
										}).Style(s.Width(16), s.Height(16))
									})
							})
					})
				})

			// Compact Studio subclip creation bar when 1+ transcript cues are selected.
			c.renderTranscriptSubclipBar(cuesMemo, selectedCueIDs, selectionAnchorID)
		})
}

func (c *Controller) renderTranscriptEmptyState(iconName, title, desc string, showLoadButton bool) {
	illus := vidbeeNoSubtitlesIllustration()
	if iconName == "captions-off" {
		illus = emptyIllusBitmapSubtitles()
	}

	var actions []emptystate.Action
	if showLoadButton && c.actions.LoadExternalSubDialog != nil {
		label := i18n.T("sidebar.transcript.loadExternalSubtitle")
		actions = append(actions, emptystate.Action{
			Label:   label,
			Primary: true,
			OnClick: func() {
				c.actions.LoadExternalSubDialog(c.core)
			},
		})
	}

	emptystate.Render(emptystate.Config{
		Label:        "Transcript Empty State",
		Illustration: illus,
		Title:        title,
		Description:  desc,
		Actions:      actions,
		FillHeight:   true,
	})
}

func (c *Controller) renderTranscriptCueRow(
	ctx *ui.Context,
	cue subtitle.Cue,
	allCues ui.Reader[[]subtitle.Cue],
	speakerOrder ui.Reader[map[string]int],
	alignedSecondary ui.Reader[map[string]string],
	showBilingual ui.Reader[bool],
	query *ui.Signal[string],
	hasQuery ui.Reader[bool],
	activeCueSel *ui.Selector[string],
	activeMatchSel *ui.Selector[string],
	focusedCueSel *ui.Selector[string],
	focusedCueID *ui.Signal[string],
	selectedCueIDs *ui.Signal[[]string],
	selectedCueSet ui.Reader[map[string]struct{}],
	selectionAnchorID *ui.Signal[string],
	currentTimeMs ui.Reader[int64],
	cueMuts ui.Reader[[]pluginui.SlotMutation],
	onSelectMatch func(cueID string),
) {
	tk := cinemaSidebarTokens
	clockStr := subtitle.FormatTranscriptClock(cue.StartMs)
	hasSpeaker := cue.Speaker != ""

	isActive := func() bool {
		return activeCueSel.Is(cue.ID)
	}
	isSelected := func() bool {
		if selectedCueSet == nil || !c.hasTranscriptSubclipCallbackTracked() {
			return false
		}
		_, ok := selectedCueSet.Get()[cue.ID]
		return ok
	}
	toggleSelectCue := func(rangeSelect bool) {
		if selectedCueIDs == nil {
			return
		}
		next, anchor := ToggleTranscriptCueSelection(
			allCues.Peek(),
			selectedCueIDs.Peek(),
			selectionAnchorID.Peek(),
			cue.ID,
			rangeSelect,
		)
		selectedCueIDs.Set(next)
		selectionAnchorID.Set(anchor)
	}
	renderSubclipSelectControl := func() {
		ui.Show(c.hasTranscriptSubclipCallbackTracked, func() {
			ui.Box().
				Label("Select cue "+cue.ID).
				Tooltip(transcriptCreateSubclipLabel()).
				Style(
					s.Width(18),
					s.Height(18),
					s.Radius(5),
					s.BorderWidth(1),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(controlPressTransition),
					s.Dynamic(func() s.Attr {
						if isSelected() {
							return s.Of(
								s.Background(tk.accent),
								s.BorderColor(tk.accent),
								s.TextColor(tk.accentText),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.BorderColor(tk.border),
							s.TextColor(tk.textMuted),
							s.Hover(s.Background(tk.hoverBg), s.BorderColor(tk.inputHoverBorder), s.TextColor(tk.textPrimary)),
						)
					}),
				).
				OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerRelease && ev.Button == 0 {
						toggleSelectCue(ev.Mods&ui.Shift != 0)
					}
				}).
				Children(func() {
					ui.Show(isSelected, func() {
						ui.Icon(sbIcon("check")).Style(s.Width(11), s.Height(11), s.NoShrink(true))
					})
				})
		})
	}
	isHit := func() bool {
		if hasQuery.Get() {
			return activeMatchSel.Is(cue.ID)
		}
		return focusedCueSel.Is(cue.ID)
	}
	openCaption := func() {
		if hasQuery.Peek() {
			onSelectMatch(cue.ID)
			return
		}
		if focusedCueID.Peek() != "" {
			focusedCueID.Set("")
		}
		c.seekTranscriptSeconds(float64(cue.StartMs) / 1000.0)
	}

	renderCuePluginAugments := func() {
		ui.Dynamic(func() {
			if cueMuts == nil {
				return
			}
			muts := cueMuts.Get()
			if len(muts) == 0 {
				return
			}
			cuePayload := map[string]any{
				"cueId":   cue.ID,
				"startMs": cue.StartMs,
				"endMs":   cue.EndMs,
				"text":    cue.Text,
				"speaker": cue.Speaker,
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
				for _, m := range muts {
					mut := m
					if badge := strings.TrimSpace(mut.Surface.Badge); badge != "" && mut.Surface.Action == "" && mut.Surface.Mode == pluginui.SurfaceModeAugment {
						ui.Box().Style(
							s.Padding(1, 5),
							s.Radius(999),
							s.Background(tk.accent.Alpha(0.18)),
						).Children(func() {
							ui.Text(badge).Style(
								s.FontSize(10),
								s.FontWeight(s.Semibold),
								s.TextColor(tk.textPrimary),
								s.NoWrap(true),
							)
						})
						continue
					}
					lbl := strings.TrimSpace(mut.Surface.Title)
					if lbl == "" {
						lbl = mut.ID
					}
					ui.ButtonBase().
						Label(lbl).
						Tooltip(lbl).
						Style(
							s.Height(20),
							s.Padding(0, 5),
							s.Radius(4),
							s.Gap(3),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.Transparent),
							s.TextColor(tk.textMuted),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
						).
						OnClick(func() {
							c.dispatchPluginAction(mut, pluginui.SlotMainSidebarTranscriptCue, cuePayload)
						}).
						Children(func() {
							if mut.Surface.Icon != "" {
								ui.Icon(resolveSidebarPluginIcon(mut.Surface.Icon)).Style(s.Width(12), s.Height(12), s.NoShrink(true))
							}
							if badge := strings.TrimSpace(mut.Surface.Badge); badge != "" {
								ui.Text(badge).Style(s.FontSize(10), s.FontWeight(s.Medium), s.NoWrap(true))
							} else if mut.Surface.Icon == "" {
								ui.Text(lbl).Style(s.FontSize(10), s.FontWeight(s.Medium), s.NoWrap(true))
							}
						})
				}
			})
		})
	}

	// Outer px-2 + inner px-2 keeps content aligned flush at 16px (VidBee px-4)
	// while giving search hit/hover backgrounds a clean 8px horizontal pill inset.
	rowEl := ui.Box().
		Style(s.Width(s.Fill), s.Padding(0, 8)).
		Children(func() {
			ui.Column().
				Style(
					s.Width(s.Fill),
					s.Padding(8, 8),
					s.Gap(4),
					s.Radius(6),
					ui.Animate(rowHoverTransition),
					s.Dynamic(func() s.Attr {
						if isSelected() {
							return s.Of(
								s.Background(tk.accent.Alpha(0.14)),
								s.BorderWidth(1),
								s.BorderColor(tk.accent.Alpha(0.35)),
							)
						}
						if isHit() {
							return s.Background(tk.accent.Alpha(0.10))
						}
						if hasQuery.Get() {
							return s.Hover(s.Background(tk.mutedBg.Alpha(0.50)))
						}
						return s.Attr{}
					}),
				).
				Children(func() {
					if hasSpeaker {
						// VidBee 2-column speaker layout: h-5 row with 20x20 SpeakerAvatar + speaker name & clock.
						orderMap := speakerOrder.Peek()
						colorIdx := orderMap[cue.Speaker]
						spCol := vidbeeSpeakerPalette[colorIdx%len(vidbeeSpeakerPalette)]
						initials := subtitle.SpeakerInitials(cue.Speaker)

						ui.Row().Style(s.Width(s.Fill), s.Height(20), s.Gap(8), s.Align(s.Center)).Children(func() {
							// 20x20 circular SpeakerAvatar with active ring-2.
							ui.ButtonBase().
								Label(cue.Speaker).
								Style(
									s.Width(20),
									s.Height(20),
									s.Radius(10),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(spCol.avatarBg),
									s.Cursor(s.CursorPointer),
									ui.Animate(tabLabelTransition),
									s.Dynamic(func() s.Attr {
										if isActive() {
											return s.Of(s.BorderWidth(2), s.BorderColor(spCol.ring))
										}
										return s.Of(s.BorderWidth(0), s.BorderColor(s.Transparent))
									}),
								).
								OnClick(openCaption).
								Children(func() {
									ui.Text(initials).Style(
										s.FontSize(9),
										s.FontWeight(s.Medium),
										s.TextColor(spCol.avatarText),
										s.NoWrap(true),
									)
								})

							// Speaker name (text-sm font-medium) + timestamp (text-xs tabular-nums).
							ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(20), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.ButtonBase().
									Label(cue.Speaker).
									Style(
										s.Shrink(1),
										s.MinWidth(0),
										s.Background(s.Transparent),
										s.Cursor(s.CursorPointer),
									).
									OnClick(openCaption).
									Children(func() {
										ui.Spans(func() []ui.Span {
											return buildHighlightSpans(cue.Speaker, query.Get(), tk)
										}).Style(
											s.FontSize(14),
											s.FontWeight(s.Medium),
											s.TextColor(tk.textPrimary),
											s.SingleLine(true),
										)
									})

								ui.ButtonBase().
									Label(clockStr).
									Tooltip(i18n.Tf("sidebar.transcript.seekAt", map[string]any{"time": clockStr})).
									Style(
										s.NoShrink(true),
										s.Background(s.Transparent),
										s.Cursor(s.CursorPointer),
									).
									OnClick(openCaption).
									Children(func() {
										ui.Text(clockStr).Style(
											s.FontSize(12),
											s.FontWeight(s.Regular),
											s.FontFeatures("tnum"),
											s.TextColor(tk.textSecondary),
											s.NoWrap(true),
										)
									})

								ui.Box().Style(s.Grow(1))
								renderCuePluginAugments()
								renderSubclipSelectControl()
							})
						})

						// Caption text indented under speaker name (20px avatar + 8px gap = 28px).
						ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 0, 28), s.Gap(4)).Children(func() {
							c.renderCueTextBody(cue, query, hasQuery, isActive, currentTimeMs, openCaption)
							c.renderCueSecondaryText(cue, alignedSecondary, showBilingual, query, openCaption)
						})
					} else {
						// Clean timestamp header for standard subtitles without speaker tags.
						ui.Row().Style(s.Width(s.Fill), s.Height(20), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Show(isActive, func() {
								ui.Box().Style(
									s.Width(6),
									s.Height(6),
									s.Radius(3),
									s.NoShrink(true),
									s.Background(tk.accent),
								)
							})
							ui.ButtonBase().
								Label(clockStr).
								Tooltip(i18n.Tf("sidebar.transcript.seekAt", map[string]any{"time": clockStr})).
								Style(
									s.Background(s.Transparent),
									s.Cursor(s.CursorPointer),
								).
								OnClick(openCaption).
								Children(func() {
									ui.Text(clockStr).Style(
										s.FontSize(12),
										s.FontFeatures("tnum"),
										s.NoWrap(true),
										ui.Animate(tabLabelTransition),
										s.Dynamic(func() s.Attr {
											if isActive() {
												return s.Of(s.FontWeight(s.Medium), s.TextColor(tk.accent))
											}
											return s.Of(s.FontWeight(s.Regular), s.TextColor(tk.textSecondary))
										}),
									)
								})

							ui.Box().Style(s.Grow(1))
							renderCuePluginAugments()
							renderSubclipSelectControl()
						})

						ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							c.renderCueTextBody(cue, query, hasQuery, isActive, currentTimeMs, openCaption)
							c.renderCueSecondaryText(cue, alignedSecondary, showBilingual, query, openCaption)
						})
					}
				})
		})

	rowEl.ContextMenu(func(m *ui.Menu) {
		m.Item(i18n.Tf("sidebar.transcript.jumpToLine", map[string]any{"time": clockStr})).
			OnClick(func() {
				c.seekTranscriptSeconds(float64(cue.StartMs) / 1000.0)
			})
		if c.hasTranscriptSubclipCallbackTracked() {
			m.Item(transcriptCreateSubclipLabel()).
				OnClick(func() {
					ids := selectedCueIDs.Peek()
					if !slices.Contains(ids, cue.ID) {
						ids = []string{cue.ID}
					}
					startSec, endSec, text, _, ok := BuildTranscriptSubclipRange(allCues.Peek(), ids)
					if ok {
						c.invokeTranscriptCreateSubclip(startSec, endSec, text)
						selectedCueIDs.Set(nil)
						selectionAnchorID.Set("")
					}
				})
		}
		m.Separator()
		m.Item(i18n.T("sidebar.transcript.copyLine")).
			OnClick(func() {
				line := cue.Text
				if showBilingual.Peek() {
					if secMap := alignedSecondary.Peek(); secMap != nil {
						if sec := strings.TrimSpace(secMap[cue.ID]); sec != "" {
							line = line + "\n" + sec
						}
					}
				}
				copyTextToClipboard(ctx, line)
			})
		m.Item(i18n.T("sidebar.transcript.copyAll")).
			OnClick(func() {
				copyTextToClipboard(ctx, formatFullTranscriptForCopy(allCues.Peek(), alignedSecondary.Peek(), showBilingual.Peek()))
			})
	})
}

func (c *Controller) renderCueTextBody(
	cue subtitle.Cue,
	query *ui.Signal[string],
	hasQuery ui.Reader[bool],
	isActive func() bool,
	currentTimeMs ui.Reader[int64],
	openCaption func(),
) {
	tk := cinemaSidebarTokens
	hasWords := strings.TrimSpace(cue.Text) != ""
	renderPlain := func() {
		ui.ButtonBase().
			Label(cue.Text).
			Style(
				s.Width(s.Fill),
				s.Background(s.Transparent),
				s.Align(s.Start),
				s.Justify(s.Start),
				s.Cursor(s.CursorPointer),
			).
			OnClick(openCaption).
			Children(func() {
				ui.Text(cue.Text).Style(
					s.Width(s.Fill),
					s.FontSize(14),
					s.FontWeight(s.Regular),
					s.LineHeight(1.625),
					s.TextColor(tk.textPrimary.Alpha(0.90)),
				)
			})
	}

	ui.DynamicOn(func() cueBodyMode {
		if hasQuery.Get() {
			return cueBodySearch
		}
		if hasWords && isActive() {
			return cueBodyActiveKaraoke
		}
		return cueBodyInactive
	}, func(mode cueBodyMode) {
		switch mode {
		case cueBodySearch:
			ui.ButtonBase().
				Label(cue.Text).
				Tooltip(i18n.T("sidebar.transcript.searchJumpTo")).
				Style(
					s.Width(s.Fill),
					s.Background(s.Transparent),
					s.Align(s.Start),
					s.Justify(s.Start),
					s.Cursor(s.CursorPointer),
				).
				OnClick(openCaption).
				Children(func() {
					ui.Spans(func() []ui.Span {
						return buildHighlightSpans(cue.Text, query.Get(), tk)
					}).Style(
						s.Width(s.Fill),
						s.FontSize(14),
						s.FontWeight(s.Regular),
						s.LineHeight(1.625),
						s.TextColor(tk.textPrimary.Alpha(0.90)),
					)
				})
		case cueBodyActiveKaraoke:
			// Active playing row: word-level karaoke highlighting + word click-to-seek
			// with identical line wrapping and zero horizontal padding shift so activating
			// or advancing words never mutates row height during follow scrolling.
			words := subtitle.WordsForCue(cue)
			if len(words) == 0 {
				renderPlain()
				return
			}
			activeWordMemo := ui.NewMemo(func() int {
				return subtitle.ActiveWordIndex(words, currentTimeMs.Get())
			})
			activeWordSel := ui.NewSelector(activeWordMemo)
			ui.RichText(func() {
				for idx, word := range words {
					tokenLabel := strings.TrimLeftFunc(word.Text, unicode.IsSpace)
					if tokenLabel == "" {
						ui.Text(word.Text)
						continue
					}
					if gap := len(word.Text) - len(tokenLabel); gap > 0 {
						ui.Text(word.Text[:gap])
					}
					ui.Text(tokenLabel).
						Tooltip(i18n.Tf("sidebar.transcript.seekAt", map[string]any{
							"time": subtitle.FormatTranscriptClock(word.StartMs),
						})).
						Style(
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if activeWordSel.Is(idx) {
									return s.Of(
										s.Background(tk.accent),
										s.TextColor(tk.accentText),
										s.Radius(4),
									)
								}
								return s.Of(
									s.TextColor(tk.textPrimary.Alpha(0.90)),
									s.Hover(s.Background(tk.mutedBg), s.Radius(4)),
								)
							}),
						).
						OnClick(func() {
							c.seekTranscriptSeconds(subtitle.SeekSecondsForWord(word))
						})
				}
			}).Style(
				s.Width(s.Fill),
				s.FontSize(14),
				s.FontWeight(s.Regular),
				s.LineHeight(1.625),
				s.TextColor(tk.textPrimary.Alpha(0.90)),
			)
		default:
			renderPlain()
		}
	})
}

func (c *Controller) renderCueSecondaryText(
	cue subtitle.Cue,
	alignedSecondary ui.Reader[map[string]string],
	showBilingual ui.Reader[bool],
	query *ui.Signal[string],
	openCaption func(),
) {
	tk := cinemaSidebarTokens
	secText := ui.NewMemo(func() string {
		if !showBilingual.Get() {
			return ""
		}
		m := alignedSecondary.Get()
		if m == nil {
			return ""
		}
		return m[cue.ID]
	})

	ui.Show(func() bool { return secText.Get() != "" }, func() {
		ui.ButtonBase().
			Label(func() string { return secText.Get() }).
			Style(
				s.Width(s.Fill),
				s.Background(s.Transparent),
				s.Align(s.Start),
				s.Justify(s.Start),
				s.Cursor(s.CursorPointer),
			).
			OnClick(openCaption).
			Children(func() {
				ui.Spans(func() []ui.Span {
					return buildHighlightSpans(secText.Get(), query.Get(), tk)
				}).Style(
					s.Width(s.Fill),
					s.FontSize(14),
					s.FontWeight(s.Regular),
					s.LineHeight(1.625),
					s.TextColor(tk.textSecondary),
				)
			})
	})
}

func buildHighlightSpans(text, query string, tk sidebarVisualTokens) []ui.Span {
	parts := subtitle.SplitHighlightedParts(text, query)
	spans := make([]ui.Span, 0, len(parts))
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		sp := ui.Span{Text: p.Text}
		if p.Match {
			sp.Style = s.Of(
				s.Background(tk.accent.Alpha(0.25)),
				s.Radius(4),
				s.Padding(0, 2),
			)
		}
		spans = append(spans, sp)
	}
	return spans
}
