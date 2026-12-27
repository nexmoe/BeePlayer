package sidebar

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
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

var (
	noSubtitlesSVGOnce sync.Once
	noSubtitlesSVG     *ui.SVG
)

// vidbeeNoSubtitlesIllustration returns a crisp vector illustration modeled after
// VidBee's NoSubtitlesIllustration (isometric video frame + waveform + lifted subtitle pill).
func vidbeeNoSubtitlesIllustration() *ui.SVG {
	noSubtitlesSVGOnce.Do(func() {
		const raw = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 132" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 100 81)">
    <rect x="-39" y="-35" width="78" height="70" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 100 76)">
    <rect x="-39" y="-35" width="78" height="70" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-27" y="-23" width="54" height="46" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <polygon points="-18,-13 -18,-4 -10.5,-8.5" fill="none" stroke="#888E96" stroke-opacity="0.72" stroke-width="1.35" stroke-linejoin="round"/>
    <line x1="-6" y1="-10" x2="-6" y2="-7" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="-2.5" y1="-12" x2="-2.5" y2="-5" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="1" y1="-10.7" x2="1" y2="-6.3" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="4.5" y1="-14" x2="4.5" y2="-3" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="8" y1="-12.3" x2="8" y2="-4.7" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="11.5" y1="-14.7" x2="11.5" y2="-2.3" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="15" y1="-12.9" x2="15" y2="-4.1" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="18.5" y1="-10.9" x2="18.5" y2="-6.1" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="22" y1="-11.9" x2="22" y2="-5.1" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <rect x="-22" y="4" width="44" height="11" rx="5.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="71" y1="56" x2="71" y2="74" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="109.5" y1="74" x2="109.5" y2="92.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 100 58.5)">
    <rect x="-22" y="4" width="44" height="11" rx="5.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 100 56)">
    <rect x="-22" y="4" width="44" height="11" rx="5.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <line x1="-14.5" y1="9.5" x2="14.5" y2="9.5" stroke="#5393FF" stroke-width="2.8" stroke-linecap="round"/>
  </g>
</svg>`
		noSubtitlesSVG = ui.MustParseSVG([]byte(raw))
	})
	return noSubtitlesSVG
}

func endsCaptionSentence(token string) bool {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return false
	}
	trimmed = strings.TrimRight(trimmed, `"'”’」』)）]】`)
	if trimmed == "" {
		return false
	}
	runes := []rune(trimmed)
	last := runes[len(runes)-1]
	switch last {
	case '。', '！', '？', '!', '?', '…':
		return true
	default:
		return false
	}
}

var followSmoothScrollAnim = ui.Animation{
	Duration: 220 * time.Millisecond,
	Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
}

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
func (c *Controller) renderTranscriptPane() {
	tk := cinemaSidebarTokens
	ctx := ui.Current()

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

	primaryReqKey := ui.NewMemo(func() string {
		snap := c.snap.Get()
		_ = retryRev.Get()
		tr, ok := resolvePrimarySubtitleTrack(snap)
		if !ok {
			return ""
		}
		return fmt.Sprintf("%s|%s|%d", snap.CurrentURL, trackIdentityKey(tr), retryRev.Peek())
	})

	// Secondary track candidates derived from current snapshot.
	secondaryTracksMemo := ui.NewMemoFunc(func() []model.Track {
		snap := c.snap.Get()
		primary, hasPrimary := resolvePrimarySubtitleTrack(snap)
		return secondarySubtitleTracks(snap, primary, hasPrimary)
	}, nil)

	bilingualPrefMemo := ui.NewMemo(func() bilingualPreference {
		_ = bilingualRev.Get()
		return c.getBilingualPref(c.snap.Get().CurrentURL)
	})

	type selectedTrack struct {
		track model.Track
		ok    bool
	}

	activeSecondaryTrack := ui.NewMemoFunc(func() selectedTrack {
		snap := c.snap.Get()
		candidates := secondaryTracksMemo.Get()
		pref := bilingualPrefMemo.Get()
		tr, ok := resolveSecondarySubtitleTrack(snap, candidates, pref.secondaryKey, i18n.Locale())
		return selectedTrack{track: tr, ok: ok}
	}, nil)

	showBilingual := ui.NewMemo(func() bool {
		pref := bilingualPrefMemo.Get()
		if !pref.enabled {
			return false
		}
		return activeSecondaryTrack.Get().ok
	})

	secondaryReqKey := ui.NewMemo(func() string {
		_ = secRetryRev.Get()
		if !showBilingual.Get() {
			return ""
		}
		snap := c.snap.Get()
		sel := activeSecondaryTrack.Get()
		if !sel.ok {
			return ""
		}
		return fmt.Sprintf("%s|%s|%d", snap.CurrentURL, trackIdentityKey(sel.track), secRetryRev.Peek())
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

	// List handle + scroll state for playback follow & search jump.
	var listPtr *ui.ListElement[subtitle.Cue, string]
	scrollState := ui.NewScrollState()
	var lastFollowedIdx = -1
	var lastPosMs int64 = -1
	var wheelAccum float32

	scrollToRow := func(idx int, smooth bool) {
		if listPtr == nil || idx < 0 {
			return
		}
		if smooth && !c.disableAnimations.Peek() {
			listPtr.ScrollTo(idx, s.Center, followSmoothScrollAnim)
		} else {
			listPtr.ScrollTo(idx, s.Center)
		}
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
		if hasQueryMemo.Peek() {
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
						s.Padding(12, 16, 12, 16),
						s.Gap(6),
						s.Align(s.Center),
					).
					Children(func() {
						// Search input (flex-1)
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							renderSidebarSearchInput(
								query,
								i18n.T("sidebar.transcript.searchPlaceholder"),
								i18n.T("sidebar.transcript.searchLabel"),
								func() {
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
									OnClick(func() {
										bilingualMenuOpen.Set(!bilingualMenuOpen.Peek())
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-down")).Style(s.Width(14), s.Height(14))
									})

								ui.PopoverBase(dropBtn, bilingualMenuOpen, func(panel ui.Element) {
									panel.Style(
										s.MinWidth(210),
										s.MaxWidth(280),
										s.Padding(6),
										s.Radius(8),
										s.Background(tk.popupBg),
										s.BorderWidth(1),
										s.BorderColor(tk.popupBorder),
										s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.55)}),
									)
									panel.Children(func() {
										ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
											ui.Dynamic(func() {
												candidates := secondaryTracksMemo.Get()
												headerText := i18n.T("sidebar.transcript.secondarySubtitle")
												if len(candidates) == 0 {
													headerText = i18n.T("sidebar.transcript.noSecondarySubtitles")
												}
												ui.Box().Style(s.Padding(5, 8, 6, 8)).Children(func() {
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
													ui.ButtonBase().
														Label(trackDisplayLabel(tr)).
														Style(
															s.Width(s.Fill),
															s.Padding(6, 8),
															s.Radius(5),
															s.Gap(8),
															s.Align(s.Center),
															s.Background(s.Transparent),
															s.TextColor(tk.textPrimary),
															s.Cursor(s.CursorPointer),
															s.Hover(s.Background(tk.hoverBg)),
														).
														OnClick(func() {
															rememberBilingual(bilingualPreference{
																enabled:      true,
																secondaryKey: trKey,
															})
															bilingualMenuOpen.Set(false)
														}).
														Children(func() {
															ui.Box().Style(s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
																if checked {
																	ui.Icon(sbIcon("check")).Style(s.Width(13), s.Height(13), s.TextColor(tk.accent))
																}
															})
															ui.Text(trackDisplayLabel(tr)).Style(
																s.Grow(1),
																s.FontSize(12.5),
																s.SingleLine(true),
																s.TextColor(tk.textPrimary),
															)
														})
												}

												if c.actions.LoadExternalSubDialog != nil {
													ui.Box().Style(s.Height(1), s.Margin(4, 2), s.Background(tk.hairline))
													ui.ButtonBase().
														Label(i18n.T("sidebar.transcript.loadExternalSubtitle")).
														Style(
															s.Width(s.Fill),
															s.Padding(6, 8),
															s.Radius(5),
															s.Gap(8),
															s.Align(s.Center),
															s.Background(s.Transparent),
															s.TextColor(tk.textPrimary),
															s.Cursor(s.CursorPointer),
															s.Hover(s.Background(tk.hoverBg)),
														).
														OnClick(func() {
															bilingualMenuOpen.Set(false)
															c.actions.LoadExternalSubDialog(c.core)
														}).
														Children(func() {
															ui.Icon(sbIcon("folder")).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
															ui.Text(i18n.T("sidebar.transcript.loadExternalSubtitle")).Style(
																s.Grow(1),
																s.FontSize(12.5),
																s.SingleLine(true),
															)
														})
												}
											})
										})
									})
								}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4, EdgeMargin: 8})
							})

						// AI Translate button (shown only when Agent is configured; lazily initializes Agent on click).
						ui.Show(func() bool {
							return c.agentShell != nil && c.agentShell.isConfiguredTracked()
						}, func() {
							translateLabel := agentT("sidebar.agent.translate", "Translate")
							ui.ButtonBase().
								Label(translateLabel).
								Tooltip(translateLabel).
								Style(
									s.Height(36),
									s.Padding(0, 10),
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
								).
								OnClick(func() {
									c.OpenAgentTranslate()
								}).
								Children(func() {
									ui.Icon(sbIcon("sparkles")).Style(s.Width(14), s.Height(14), s.NoShrink(true))
									ui.Text(translateLabel).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.NoWrap(true))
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
						list := ui.List(visibleCuesMemo, func(cue subtitle.Cue) string {
							return cue.ID
						}, func(cue subtitle.Cue, row ui.ListRow) {
							c.renderTranscriptCueRow(
								ctx,
								cue,
								cuesMemo,
								speakerOrderMemo,
								alignedSecondaryMemo,
								showBilingual,
								query,
								hasQueryMemo,
								activeCueIDMemo,
								activeMatchIDMemo,
								focusedCueID,
								selectedCueIDs,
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

						list.TrackScroll(scrollState)
						list.Style(
							s.Width(s.Fill),
							s.Height(s.Fill),
							s.Padding(6, 0, 20, 0),
						)
						list.OnScroll(func(ev ui.ScrollEvent) bool {
							if hasQueryMemo.Peek() {
								return false
							}
							_, dy := ev.Distance()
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
	tk := cinemaSidebarTokens
	ui.Column().
		Label("Transcript Empty State").
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(32, 24),
			s.Gap(0),
		).
		Children(func() {
			if iconName == "transcript" {
				// VidBee NoSubtitlesEmptyState isometric video card + waveform + lifted subtitle pill.
				ui.Box().
					Style(
						s.Width(192),
						s.Height(128),
						s.Margin(0, 0, 16, 0),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					Draw(func(p *ui.Painter, r ui.Rect) {
						p.Image(vidbeeNoSubtitlesIllustration(), r, ui.Contain)
					})
			} else {
				ui.Box().
					Style(
						s.Width(56),
						s.Height(56),
						s.Radius(28),
						s.Background(tk.hoverBg),
						s.BorderWidth(1),
						s.BorderColor(tk.hairline),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Margin(0, 0, 16, 0),
					).
					Children(func() {
						ui.Icon(sbIcon(iconName)).Style(s.Width(24), s.Height(24), s.TextColor(tk.textSecondary))
					})
			}

			ui.Text(title).Style(
				s.FontSize(16),
				s.FontWeight(s.Semibold),
				s.TextColor(tk.textPrimary),
				s.TextAlign(s.Center),
			)
			ui.Text(desc).Style(
				s.Margin(8, 0, 0, 0),
				s.FontSize(14),
				s.LineHeight(1.625),
				s.TextColor(tk.textSecondary),
				s.TextAlign(s.Center),
				s.MaxWidth(300),
			)

			if showLoadButton && c.actions.LoadExternalSubDialog != nil {
				ui.Box().Style(s.Margin(24, 0, 0, 0)).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("sidebar.transcript.loadExternalSubtitle")).
						Style(
							s.Height(40),
							s.MinWidth(160),
							s.Padding(0, 20),
							s.Radius(12),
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
							c.actions.LoadExternalSubDialog(c.core)
						}).
						Children(func() {
							ui.Text(i18n.T("sidebar.transcript.loadExternalSubtitle")).Style(
								s.FontSize(14),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
							)
						})
				})
			}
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
	activeCueID ui.Reader[string],
	activeMatchID ui.Reader[string],
	focusedCueID *ui.Signal[string],
	selectedCueIDs *ui.Signal[[]string],
	selectionAnchorID *ui.Signal[string],
	currentTimeMs ui.Reader[int64],
	cueMuts ui.Reader[[]pluginui.SlotMutation],
	onSelectMatch func(cueID string),
) {
	tk := cinemaSidebarTokens
	clockStr := subtitle.FormatTranscriptClock(cue.StartMs)
	hasSpeaker := cue.Speaker != ""
	words := subtitle.WordsForCue(cue)

	isActive := func() bool {
		return activeCueID.Get() == cue.ID
	}
	isSelected := func() bool {
		if selectedCueIDs == nil || !c.hasTranscriptSubclipCallbackTracked() {
			return false
		}
		return slices.Contains(selectedCueIDs.Get(), cue.ID)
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
				Label("Select cue " + cue.ID).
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
			return activeMatchID.Get() == cue.ID
		}
		return focusedCueID.Get() == cue.ID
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
									s.Dynamic(func() s.Attr {
										if isActive() {
											return s.Of(s.BorderWidth(2), s.BorderColor(spCol.ring))
										}
										return s.BorderWidth(0)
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
							c.renderCueTextBody(cue, words, query, hasQuery, isActive, currentTimeMs, openCaption)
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
							c.renderCueTextBody(cue, words, query, hasQuery, isActive, currentTimeMs, openCaption)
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
	words []subtitle.TimedWord,
	query *ui.Signal[string],
	hasQuery ui.Reader[bool],
	isActive func() bool,
	currentTimeMs ui.Reader[int64],
	openCaption func(),
) {
	tk := cinemaSidebarTokens
	ui.Dynamic(func() {
		if hasQuery.Get() {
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
			return
		}

		// Active playing row: word-level karaoke highlighting + word click-to-seek (VidBee FollowText).
		if isActive() && len(words) > 0 {
			ui.RichText(func() {
				for idx, word := range words {
					w := word
					wordIdx := idx
					if w.Text == "\n" {
						ui.Text("\n")
						continue
					}
					leadSpace := ""
					tokenLabel := w.Text
					if strings.HasPrefix(tokenLabel, " ") {
						leadSpace = " "
						tokenLabel = strings.TrimPrefix(tokenLabel, " ")
					}
					prevEnded := idx > 0 && endsCaptionSentence(words[idx-1].Text)
					if leadSpace != "" && !prevEnded {
						ui.Text(leadSpace)
					}
					ui.Text(tokenLabel).
						Tooltip(i18n.Tf("sidebar.transcript.seekAt", map[string]any{
							"time": subtitle.FormatTranscriptClock(w.StartMs),
						})).
						Style(
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								curIdx := subtitle.ActiveWordIndex(words, currentTimeMs.Get())
								if curIdx == wordIdx {
									return s.Of(
										s.Background(tk.accent),
										s.TextColor(tk.accentText),
										s.Radius(4),
										s.Padding(0, 2),
									)
								}
								return s.Of(
									s.TextColor(tk.textPrimary.Alpha(0.90)),
									s.Hover(s.Background(tk.mutedBg), s.Radius(4)),
								)
							}),
						).
						OnClick(func() {
							c.seekTranscriptSeconds(subtitle.SeekSecondsForWord(w))
						})
					if idx < len(words)-1 && words[idx+1].Text != "\n" && endsCaptionSentence(tokenLabel) {
						ui.Text("\n")
					}
				}
			}).Style(
				s.Width(s.Fill),
				s.FontSize(14),
				s.FontWeight(s.Regular),
				s.LineHeight(1.625),
				s.TextColor(tk.textPrimary.Alpha(0.90)),
			)
			return
		}

		// Inactive cue row: fast single text element, clickable to seek.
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
