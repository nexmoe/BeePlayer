package sidebar

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

type onlineSubtitleMedia struct {
	url        string
	generation uint64
	revision   uint64
}

func subtitleMedia(snapshot player.Snapshot) onlineSubtitleMedia {
	return onlineSubtitleMedia{url: snapshot.CurrentURL, generation: snapshot.PlaybackGeneration, revision: snapshot.SourceRevision}
}

func (m onlineSubtitleMedia) matches(result subtitle.SearchResult) bool {
	return result.PlaybackGeneration == m.generation && result.SourceRevision == m.revision
}

type onlineSubtitlePage struct {
	active           *ui.Signal[bool]
	editing          *ui.Signal[bool]
	target           *ui.Signal[model.TrackType]
	result           *ui.Signal[subtitle.SearchResult]
	searching        *ui.Signal[bool]
	failed           *ui.Signal[bool]
	loading          *ui.Signal[string]
	loadError        *ui.Signal[string]
	loadErrorDetail  *ui.Signal[string]
	appliedPrimary   *ui.Signal[subtitle.AppliedSubtitle]
	appliedSecondary *ui.Signal[subtitle.AppliedSubtitle]
	hint             *ui.Signal[subtitle.SearchResult]

	origin   PanelGroup
	lastTab  PanelGroup
	media    onlineSubtitleMedia
	hintFor  onlineSubtitleMedia
	request  subtitle.SearchRequest
	searched bool
	waiting  bool
	focused  string

	workMu       sync.Mutex
	cancelSearch context.CancelFunc
	cancelApply  context.CancelFunc
}

func (c *Controller) initOnlineSubtitles() {
	p := &c.onlineSubtitles
	p.active = ui.NewSignal(false)
	p.editing = ui.NewSignal(false)
	p.target = ui.NewSignal(model.TrackSub)
	p.result = ui.NewSignalFunc(subtitle.SearchResult{}, nil)
	p.searching = ui.NewSignal(false)
	p.failed = ui.NewSignal(false)
	p.loading = ui.NewSignal("")
	p.loadError = ui.NewSignal("")
	p.loadErrorDetail = ui.NewSignal("")
	p.appliedPrimary = ui.NewSignal(subtitle.AppliedSubtitle{})
	p.appliedSecondary = ui.NewSignal(subtitle.AppliedSubtitle{})
	p.hint = ui.NewSignalFunc(subtitle.SearchResult{}, nil)
}

func (c *Controller) currentSubtitleMedia() onlineSubtitleMedia {
	if c.core == nil {
		return onlineSubtitleMedia{}
	}
	return subtitleMedia(c.core.Info.Snapshot())
}

// SetOnlineSubtitleResults makes a background result available without opening the sidebar.
func (c *Controller) SetOnlineSubtitleResults(result subtitle.SearchResult) {
	media := c.currentSubtitleMedia()
	c.dispatch(func() {
		if c.currentSubtitleMedia() == media && media.matches(result) {
			p := &c.onlineSubtitles
			p.hintFor = media
			p.hint.Set(result)
		}
	})
}

// HasOnlineSubtitleResults reports whether the current video has background results.
func (c *Controller) HasOnlineSubtitleResults() bool {
	p := &c.onlineSubtitles
	return len(p.hint.Get().Candidates) > 0 && p.hintFor == c.currentSubtitleMedia()
}

// ShowOnlineSubtitles opens online search in the player's existing right sidebar.
func (c *Controller) ShowOnlineSubtitles() {
	c.showOnlineSubtitlePage(nil)
}

// ShowOnlineSubtitleResults opens an already completed search for the current video.
func (c *Controller) ShowOnlineSubtitleResults(result subtitle.SearchResult) {
	c.showOnlineSubtitlePage(&result)
}

func (c *Controller) showOnlineSubtitlePage(result *subtitle.SearchResult) {
	if c.core == nil {
		return
	}
	media := c.currentSubtitleMedia()
	c.dispatch(func() {
		if c.currentSubtitleMedia() != media || (result != nil && !media.matches(*result)) {
			return
		}
		p := &c.onlineSubtitles
		if !p.active.Peek() {
			p.origin = c.trailingGroup.Peek()
			p.lastTab = c.lastGroup.Peek()
			if p.origin == GroupNone {
				c.showGroup(GroupTranscript)
			}
		}
		if p.media != media {
			c.resetOnlineSubtitlePage(media)
		}
		p.active.Set(true)
		if result == nil && p.hintFor == media && !p.searched {
			if hint := p.hint.Peek(); len(hint.Candidates) != 0 {
				result = &hint
			}
		}
		if result != nil {
			c.stopOnlineSubtitleWork()
			p.request = result.Query
			p.searched = result.Complete
			p.editing.Set(false)
			p.result.Set(*result)
		} else if !p.searched && !p.searching.Peek() {
			c.searchOnlineSubtitlePage(p.request)
		}
	})
}

// CloseOnlineSubtitles closes the search page, revealing the previous sidebar tab.
func (c *Controller) CloseOnlineSubtitles() bool {
	p := &c.onlineSubtitles
	if !p.active.Peek() {
		return false
	}
	if p.editing.Peek() && p.searched {
		p.focused = ""
		p.editing.Set(false)
		return true
	}
	c.deactivateOnlineSubtitlePage()
	if p.origin == GroupNone {
		c.setTrailingGroup(GroupNone)
		c.lastGroup.Set(p.lastTab)
	}
	return true
}

func (c *Controller) OnlineSubtitlesShowing() bool {
	return c.onlineSubtitles.active.Peek()
}

func (c *Controller) SetTVOnlineSubtitleControl(bind func(ui.Element, func(), bool)) {
	c.tvSubtitleControl = bind
}

func (c *Controller) deactivateOnlineSubtitlePage() {
	if p := &c.onlineSubtitles; p.active != nil && p.active.Peek() {
		p.active.Set(false)
		c.stopOnlineSubtitleWork()
	}
}

func (c *Controller) stopOnlineSubtitleWork() {
	p := &c.onlineSubtitles
	p.workMu.Lock()
	if p.cancelSearch != nil {
		p.cancelSearch()
		p.cancelSearch = nil
	}
	if p.cancelApply != nil {
		p.cancelApply()
		p.cancelApply = nil
	}
	p.workMu.Unlock()
	p.waiting = false
	p.searching.Set(false)
	p.loading.Set("")
}

func (c *Controller) resetOnlineSubtitlePage(media onlineSubtitleMedia) {
	p := &c.onlineSubtitles
	c.stopOnlineSubtitleWork()
	p.media = media
	p.request = c.core.OnlineSubtitleQuery(subtitle.SearchRequest{})
	p.searched = false
	p.focused = ""
	p.target.Set(model.TrackSub)
	p.editing.Set(false)
	p.failed.Set(false)
	p.loadError.Set("")
	p.loadErrorDetail.Set("")
	p.appliedPrimary.Set(subtitle.AppliedSubtitle{})
	p.appliedSecondary.Set(subtitle.AppliedSubtitle{})
	p.result.Set(subtitle.SearchResult{Query: p.request})
}

func (c *Controller) syncOnlineSubtitleMedia(snapshot player.Snapshot) {
	p := &c.onlineSubtitles
	media := subtitleMedia(snapshot)
	if !p.active.Peek() {
		return
	}
	if p.media != media {
		c.resetOnlineSubtitlePage(media)
		c.searchOnlineSubtitlePage(p.request)
	} else if p.waiting && subtitlePlaybackReady(snapshot) {
		c.searchOnlineSubtitlePage(p.request)
	}
}

func subtitlePlaybackReady(snapshot player.Snapshot) bool {
	return snapshot.State == model.StatePlaying || snapshot.State == model.StatePaused
}

func (c *Controller) searchOnlineSubtitlePage(request subtitle.SearchRequest) {
	p := &c.onlineSubtitles
	p.request = request
	if request.Title == "" && request.Query == "" && !subtitleSearchCanUseFile(p.media.url) {
		p.editing.Set(true)
		return
	}
	if !subtitlePlaybackReady(c.core.Info.Snapshot()) {
		p.waiting = true
		p.searching.Set(true)
		return
	}
	c.startOnlineSubtitleSearch(request, nil)
}

func (c *Controller) startOnlineSubtitleSearch(request subtitle.SearchRequest, baseline *subtitle.SearchResult) {
	p := &c.onlineSubtitles
	if p.editing.Peek() {
		p.focused = ""
	}
	p.editing.Set(false)
	c.stopOnlineSubtitleWork()
	p.failed.Set(false)
	p.loadError.Set("")
	p.loadErrorDetail.Set("")
	p.searching.Set(true)
	media := p.media
	ctx, cancel := context.WithCancel(context.Background())
	p.workMu.Lock()
	p.cancelSearch = cancel
	p.workMu.Unlock()

	// Keep previous results visible for a retry of the same query. A revised
	// query clears them before showing the results that match the new input.
	previous := p.result.Peek().Query
	if baseline == nil && (previous.Title != request.Title || previous.Query != request.Query ||
		previous.Season != request.Season || previous.Episode != request.Episode ||
		previous.Year != request.Year || previous.AnyLanguage != request.AnyLanguage ||
		!slices.Equal(previous.Languages, request.Languages)) {
		p.result.Set(subtitle.SearchResult{Query: request})
	}
	post := func(result subtitle.SearchResult, err error, done bool) {
		c.dispatch(func() {
			if ctx.Err() != nil || c.currentSubtitleMedia() != media || !p.active.Peek() {
				return
			}
			if baseline != nil {
				result = mergeOnlineSubtitleResults(*baseline, result, done)
			}
			p.result.Set(result)
			if done {
				p.searched = err == nil
				p.searching.Set(false)
				p.failed.Set(err != nil && !errors.Is(err, context.Canceled))
			}
		})
	}
	go func() {
		result, err := c.core.FindOnlineSubtitles(ctx, request, func(result subtitle.SearchResult) {
			post(result, nil, false)
		})
		post(result, err, true)
	}()
}

func subtitleSearchCanUseFile(location string) bool {
	return location != "" && (!strings.Contains(location, "://") || strings.HasPrefix(location, "file://"))
}

func (c *Controller) useOnlineSubtitle(candidate subtitle.Candidate, track model.TrackType) {
	p := &c.onlineSubtitles
	if candidate.Handle == "" || p.loading.Peek() != "" {
		return
	}
	p.loading.Set(candidate.Handle)
	p.loadError.Set("")
	p.loadErrorDetail.Set("")
	media := p.media
	ctx, cancel := context.WithCancel(context.Background())
	p.workMu.Lock()
	p.cancelApply = cancel
	p.workMu.Unlock()
	go func() {
		applied, err := c.core.ApplyOnlineSubtitle(ctx, candidate.Handle, track)
		c.dispatch(func() {
			if ctx.Err() != nil || c.currentSubtitleMedia() != media {
				return
			}
			p.loading.Set("")
			if err != nil {
				p.loadError.Set(candidate.Handle)
				if errors.Is(err, player.ErrOnlineSubtitleOtherSlot) {
					p.loadErrorDetail.Set(i18n.T("sidebar.onlineSubtitles.alreadyOtherSlot"))
				} else {
					p.loadErrorDetail.Set(i18n.T("sidebar.onlineSubtitles.loadFailed"))
				}
				return
			}
			if c.snap != nil {
				c.snap.Set(c.core.Info.Snapshot())
			}
			if track == model.TrackSecondSub {
				p.appliedSecondary.Set(applied)
			} else {
				p.appliedPrimary.Set(applied)
			}
		})
	}()
}

func subtitleQuerySummary(request subtitle.SearchRequest) string {
	title := request.Title
	if request.Query != "" {
		title = request.Query
	}
	parts := make([]string, 0, 3)
	if title != "" {
		parts = append(parts, title)
	}
	if request.Year > 0 {
		parts = append(parts, strconv.Itoa(request.Year))
	}
	if request.HasEpisode && request.HasSeason {
		parts = append(parts, i18n.Tf("sidebar.onlineSubtitles.episodeSummary", map[string]any{
			"season": request.Season, "episode": request.Episode,
		}))
	} else if request.Episode > 0 {
		parts = append(parts, i18n.Tf("sidebar.onlineSubtitles.episodeOnly", map[string]any{"episode": request.Episode}))
	}
	return strings.Join(parts, " · ")
}

func onlineSubtitleLanguageDisplay(code string) string {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return ""
	}
	switch subtitle.OnlineLanguage(trimmed) {
	case "zh-Hans":
		return i18n.T("sidebar.onlineSubtitles.langSimplified")
	case "zh-Hant":
		return i18n.T("sidebar.onlineSubtitles.langTraditional")
	}
	if label := subtitle.LanguageName(trimmed); label != "" {
		return label
	}
	return trimmed
}

func subtitleLanguageFilterSummary(request subtitle.SearchRequest) string {
	if request.AnyLanguage || len(request.Languages) == 0 {
		return i18n.T("sidebar.onlineSubtitles.allLanguages")
	}
	names := make([]string, 0, len(request.Languages))
	for _, code := range request.Languages {
		if label := onlineSubtitleLanguageDisplay(code); label != "" {
			names = append(names, label)
		}
	}
	return strings.Join(names, ", ")
}

func onlineSubtitleSourceLabel(state string) string {
	switch state {
	case subtitle.SourceSearching:
		return i18n.T("sidebar.onlineSubtitles.searching")
	case subtitle.SourceAvailable:
		return i18n.T("sidebar.onlineSubtitles.sourceAvailable")
	case subtitle.SourceNotConfigured, subtitle.SourceUnauthorized:
		return i18n.T("sidebar.onlineSubtitles.sourceNeedsSettings")
	case subtitle.SourceTimedOut:
		return i18n.T("sidebar.onlineSubtitles.sourceTimedOut")
	case subtitle.SourceLimited:
		return i18n.T("sidebar.onlineSubtitles.sourceLimited")
	case subtitle.SourceDisabled:
		return i18n.T("sidebar.onlineSubtitles.sourceDisabled")
	case subtitle.SourceUnsupported:
		return i18n.T("sidebar.onlineSubtitles.sourceUnsupported")
	default:
		return i18n.T("sidebar.onlineSubtitles.sourceUnavailable")
	}
}

func onlineSubtitleSourceNeedsAttention(state string) bool {
	return state == subtitle.SourceNotConfigured ||
		state == subtitle.SourceUnauthorized ||
		state == subtitle.SourceTimedOut ||
		state == subtitle.SourceLimited
}

func onlineSubtitleSourceConfigurable(state string) bool {
	return state == subtitle.SourceNotConfigured ||
		state == subtitle.SourceUnauthorized ||
		state == subtitle.SourceDisabled
}

func (c *Controller) configureOnlineSubtitleSource(providerID string) {
	p := &c.onlineSubtitles
	media := p.media
	before := config.OnlineSubtitleProviderIDs(c.cfg)
	if configure := c.actions.ConfigureSubtitleSource; configure != nil {
		configure(c.core, providerID, func(changedIDs []string) {
			c.dispatch(func() {
				if c.currentSubtitleMedia() == media && p.active.Peek() {
					c.refreshOnlineSubtitleSources(before, changedIDs)
				}
			})
		})
		return
	}
	if c.actions.OpenSettingsWindow != nil {
		c.actions.OpenSettingsWindow("subtitles")
	}
}

func (c *Controller) refreshOnlineSubtitleSources(before, changed []string) {
	p := &c.onlineSubtitles
	enabled := config.OnlineSubtitleProviderIDs(c.cfg)
	previous := p.result.Peek()
	changedEnabled := make([]string, 0, len(enabled))
	for _, id := range enabled {
		if !slices.Contains(before, id) || slices.Contains(changed, id) {
			changedEnabled = append(changedEnabled, id)
		}
	}
	removed := slices.ContainsFunc(before, func(id string) bool {
		return !slices.Contains(enabled, id)
	})
	if len(changedEnabled) == 0 && !removed {
		return
	}
	baseline := previous.Clone()
	for _, source := range previous.Sources {
		if source.State == subtitle.SourceSearching && slices.Contains(enabled, source.ID) && !slices.Contains(changedEnabled, source.ID) {
			changedEnabled = append(changedEnabled, source.ID)
		}
	}
	baseline.Candidates = slices.DeleteFunc(baseline.Candidates, func(candidate subtitle.Candidate) bool {
		return !slices.Contains(enabled, candidate.ProviderID) || slices.Contains(changedEnabled, candidate.ProviderID)
	})
	baseline.Sources = slices.DeleteFunc(baseline.Sources, func(source subtitle.SourceStatus) bool {
		return !slices.Contains(enabled, source.ID) || slices.Contains(changedEnabled, source.ID)
	})
	baseline.Complete = len(changedEnabled) == 0
	p.result.Set(baseline)
	if len(changedEnabled) == 0 {
		c.stopOnlineSubtitleWork()
		return
	}
	if p.request.Title == "" && p.request.Query == "" && !subtitleSearchCanUseFile(p.media.url) {
		return
	}
	request := p.request
	request.SourceIDs = changedEnabled
	c.startOnlineSubtitleSearch(request, &baseline)
}

func mergeOnlineSubtitleResults(base, update subtitle.SearchResult, complete bool) subtitle.SearchResult {
	base.Candidates = subtitle.RankOnlineCandidates(base.Query, append(slices.Clone(base.Candidates), update.Candidates...), complete)
	base.Sources = append(slices.Clone(base.Sources), update.Sources...)
	base.Complete = complete
	return base
}

type onlineSubtitleBadgeTone uint8

const (
	subtitleBadgeNeutral onlineSubtitleBadgeTone = iota
	subtitleBadgePositive
	subtitleBadgeWarning
	subtitleBadgeDanger
	subtitleBadgeAccent
	subtitleBadgeSecondarySlot
)

type candidateAnnotation struct {
	hasSiblingHI bool
	variantIndex int
}

type candidateHIKey struct {
	providerID string
	language   string
	name       string
	release    string
}

type candidateSignature struct {
	providerID           string
	language             string
	bilingual            bool
	name                 string
	release              string
	format               string
	hearingImpairedKnown bool
	hearingImpaired      bool
	downloads            int
	uploadDate           string
	fps                  string
	description          string
	fileCount            int
}

func buildCandidateAnnotations(candidates []subtitle.Candidate) map[[2]string]candidateAnnotation {
	annotations := make(map[[2]string]candidateAnnotation, len(candidates))
	hiGroups := make(map[candidateHIKey]struct{ hasSDH, hasStandard bool }, len(candidates))
	for _, item := range candidates {
		if !item.HearingImpairedKnown {
			continue
		}
		k := candidateHIKey{
			providerID: item.ProviderID,
			language:   strings.ToLower(strings.TrimSpace(item.Language)),
			name:       strings.ToLower(strings.TrimSpace(item.Name)),
			release:    strings.ToLower(strings.TrimSpace(item.Release)),
		}
		state := hiGroups[k]
		if item.HearingImpaired {
			state.hasSDH = true
		} else {
			state.hasStandard = true
		}
		hiGroups[k] = state
	}

	sigCounts := make(map[candidateSignature]int, len(candidates))
	sigs := make([]candidateSignature, len(candidates))
	for i, item := range candidates {
		sig := candidateSignature{
			providerID:           item.ProviderID,
			language:             strings.ToLower(strings.TrimSpace(item.Language)),
			bilingual:            item.Bilingual,
			name:                 strings.TrimSpace(item.Name),
			release:              strings.TrimSpace(item.Release),
			format:               strings.ToLower(strings.TrimSpace(item.Format)),
			hearingImpairedKnown: item.HearingImpairedKnown,
			hearingImpaired:      item.HearingImpaired,
			downloads:            item.Downloads,
			uploadDate:           formatSubtitleDate(item.UploadDate),
			fps:                  formatSubtitleFPS(item.FPS),
			description:          strings.TrimSpace(item.Description),
			fileCount:            len(item.Files),
		}
		sigs[i] = sig
		sigCounts[sig]++
	}

	sigOrdinal := make(map[candidateSignature]int, len(candidates))
	for i, item := range candidates {
		key := [2]string{item.ProviderID, item.ID}
		var ann candidateAnnotation
		if item.HearingImpairedKnown {
			hi := hiGroups[candidateHIKey{
				providerID: item.ProviderID,
				language:   strings.ToLower(strings.TrimSpace(item.Language)),
				name:       strings.ToLower(strings.TrimSpace(item.Name)),
				release:    strings.ToLower(strings.TrimSpace(item.Release)),
			}]
			ann.hasSiblingHI = hi.hasSDH && hi.hasStandard
		}
		if sigCounts[sigs[i]] > 1 {
			sigOrdinal[sigs[i]]++
			ann.variantIndex = sigOrdinal[sigs[i]]
		}
		annotations[key] = ann
	}
	return annotations
}

func candidateLanguageTitle(item subtitle.Candidate) (string, bool) {
	seen := make([]string, 0, max(1, len(item.Languages)))
	addLang := func(code string) {
		label := onlineSubtitleLanguageDisplay(code)
		if label == "" {
			return
		}
		if !slices.Contains(seen, label) {
			seen = append(seen, label)
		}
	}
	for _, lang := range item.Languages {
		addLang(lang)
	}
	if len(seen) == 0 {
		addLang(item.Language)
	}
	if len(seen) == 0 {
		return i18n.T("sidebar.onlineSubtitles.unknownLanguage"), false
	}
	if len(seen) > 2 {
		return strings.Join(seen[:2], " + "), true
	}
	return strings.Join(seen, " + "), true
}

func candidateFitBadge(item subtitle.Candidate) (string, onlineSubtitleBadgeTone) {
	switch item.Confidence {
	case subtitle.ConfidenceHigh:
		if slices.Contains(item.Evidence, "fingerprint") {
			return i18n.T("sidebar.onlineSubtitles.sameFile"), subtitleBadgePositive
		}
		return i18n.T("sidebar.onlineSubtitles.high"), subtitleBadgePositive
	case subtitle.ConfidenceConflict:
		return i18n.T("sidebar.onlineSubtitles.conflict"), subtitleBadgeDanger
	default:
		if item.SeasonPack {
			return i18n.T("sidebar.onlineSubtitles.seasonPack"), subtitleBadgeWarning
		}
		if slices.Contains(item.Evidence, "episode") {
			return i18n.T("sidebar.onlineSubtitles.sameEpisode"), subtitleBadgeNeutral
		}
		if slices.Contains(item.Evidence, "title") {
			return i18n.T("sidebar.onlineSubtitles.checkEpisode"), subtitleBadgeWarning
		}
		return i18n.T("sidebar.onlineSubtitles.possible"), subtitleBadgeWarning
	}
}

func formatCompactDownloads(count int) string {
	if count >= 10000 {
		return fmt.Sprintf("%dk", count/1000)
	}
	if count >= 1000 {
		tenths := (count + 50) / 100
		if tenths%10 == 0 {
			return fmt.Sprintf("%dk", tenths/10)
		}
		return fmt.Sprintf("%.1fk", float64(tenths)/10.0)
	}
	return strconv.Itoa(count)
}

func formatSubtitleFPS(fps float64) string {
	if fps <= 0 {
		return ""
	}
	raw := strconv.FormatFloat(fps, 'f', 3, 64)
	raw = strings.TrimRight(raw, "0")
	return strings.TrimRight(raw, ".")
}

func formatSubtitleDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 10 && raw[4] == '-' && raw[7] == '-' {
		return raw[:10]
	}
	return raw
}

func candidateSecondaryDetails(item subtitle.Candidate, ann candidateAnnotation) string {
	parts := make([]string, 0, 7)
	if item.ProviderName != "" {
		parts = append(parts, item.ProviderName)
	}
	if rel := strings.TrimSpace(item.Release); rel != "" && !strings.EqualFold(rel, strings.TrimSpace(item.Name)) {
		parts = append(parts, rel)
	}
	if item.HearingImpairedKnown && item.HearingImpaired {
		parts = append(parts, i18n.T("sidebar.onlineSubtitles.sdhDetail"))
	}
	if item.Confidence == subtitle.ConfidenceHigh {
		if slices.Contains(item.Evidence, "release") {
			parts = append(parts, i18n.T("sidebar.onlineSubtitles.sameRelease"))
		} else if slices.Contains(item.Evidence, "source") {
			parts = append(parts, i18n.T("sidebar.onlineSubtitles.sameSource"))
		}
	} else if item.Confidence == subtitle.ConfidencePossible {
		if slices.Contains(item.Evidence, "release") {
			parts = append(parts, i18n.T("sidebar.onlineSubtitles.sameRelease"))
		} else if slices.Contains(item.Evidence, "episode") {
			parts = append(parts, i18n.T("sidebar.onlineSubtitles.unverifiedRelease"))
		}
	}
	if item.Downloads > 0 {
		parts = append(parts, i18n.Tf("sidebar.onlineSubtitles.downloads", map[string]any{
			"count": formatCompactDownloads(item.Downloads),
		}))
	}
	if fps := formatSubtitleFPS(item.FPS); fps != "" {
		parts = append(parts, i18n.Tf("sidebar.onlineSubtitles.fps", map[string]any{"fps": fps}))
	}
	if date := formatSubtitleDate(item.UploadDate); date != "" {
		parts = append(parts, date)
	}
	if desc := strings.TrimSpace(item.Description); desc != "" &&
		!strings.EqualFold(desc, item.Format) && !strings.EqualFold(desc, item.Name) {
		parts = append(parts, desc)
	}
	if len(item.Files) > 1 {
		parts = append(parts, i18n.Tf("sidebar.onlineSubtitles.filesCount", map[string]any{
			"count": len(item.Files),
		}))
	}
	if ann.variantIndex > 0 {
		parts = append(parts, fmt.Sprintf("#%d", ann.variantIndex))
	}
	return strings.Join(parts, " · ")
}

func onlineSubtitleBadgeColors(tk chrome.Palette, tone onlineSubtitleBadgeTone) (fg, bg, border s.Color) {
	switch tone {
	case subtitleBadgePositive:
		return s.Hex("#4ADE80"), s.RGBA(34, 197, 94, 0.14), s.RGBA(34, 197, 94, 0.30)
	case subtitleBadgeWarning:
		return s.Hex("#FBBF24"), s.RGBA(245, 158, 11, 0.14), s.RGBA(245, 158, 11, 0.28)
	case subtitleBadgeDanger:
		return tk.Danger, s.RGBA(255, 101, 104, 0.14), s.RGBA(255, 101, 104, 0.32)
	case subtitleBadgeAccent:
		return tk.Accent, tk.Accent.Alpha(0.16), tk.Accent.Alpha(0.42)
	case subtitleBadgeSecondarySlot:
		return s.Hex("#C4B5FD"), s.RGBA(139, 92, 246, 0.16), s.RGBA(139, 92, 246, 0.38)
	default:
		return tk.TextPrimary, tk.Tint(0.08), tk.Hairline
	}
}

func candidateAccessibleName(item subtitle.Candidate, ann candidateAnnotation) string {
	lang, _ := candidateLanguageTitle(item)
	parts := make([]string, 0, 6)
	parts = append(parts, lang)
	if name := strings.TrimSpace(item.Name); name != "" {
		parts = append(parts, name)
	}
	if item.HearingImpairedKnown {
		if item.HearingImpaired {
			parts = append(parts, i18n.T("sidebar.onlineSubtitles.sdh"))
		} else {
			parts = append(parts, i18n.T("sidebar.onlineSubtitles.standard"))
		}
	}
	if item.ProviderName != "" {
		parts = append(parts, item.ProviderName)
	}
	if item.Downloads > 0 {
		parts = append(parts, i18n.Tf("sidebar.onlineSubtitles.downloads", map[string]any{
			"count": formatCompactDownloads(item.Downloads),
		}))
	}
	if ann.variantIndex > 0 {
		parts = append(parts, fmt.Sprintf("#%d", ann.variantIndex))
	}
	return strings.Join(parts, " · ")
}

func renderOnlineSubtitlePill(label string, tone onlineSubtitleBadgeTone, iconName string) {
	tk := chrome.Cinema
	fg, bg, border := onlineSubtitleBadgeColors(tk, tone)
	ui.Row().
		Style(
			s.Padding(2, 6),
			s.Radius(5),
			s.Gap(4),
			s.Align(s.Center),
			s.Background(bg),
			s.BorderWidth(1),
			s.BorderColor(border),
			s.NoShrink(true),
		).
		Children(func() {
			if iconName != "" {
				ui.Icon(chrome.Icon(iconName)).Style(s.Width(10), s.Height(10), s.TextColor(fg), s.NoShrink(true))
			}
			ui.Text(label).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(fg), s.NoWrap(true))
		})
}

func (c *Controller) renderOnlineSubtitlePage() {
	p := &c.onlineSubtitles
	tk := chrome.Cinema
	resultsByID := ui.NewMemoFunc(func() map[[2]string]subtitle.Candidate {
		rows := p.result.Get().Candidates
		index := make(map[[2]string]subtitle.Candidate, len(rows))
		for _, row := range rows {
			index[[2]string{row.ProviderID, row.ID}] = row
		}
		return index
	}, nil)
	annotationsMemo := ui.NewMemoFunc(func() map[[2]string]candidateAnnotation {
		return buildCandidateAnnotations(p.result.Get().Candidates)
	}, nil)
	attentionCountMemo := ui.NewMemo(func() int {
		count := 0
		for _, src := range p.result.Get().Sources {
			if onlineSubtitleSourceNeedsAttention(src.State) {
				count++
			}
		}
		return count
	})
	canConfigSources := c.actions.ConfigureSubtitleSource != nil || c.actions.OpenSettingsWindow != nil

	root := ui.Column().Label(i18n.T("sidebar.onlineSubtitles.title")).
		Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Background(tk.PanelBg))
	if c.tvSubtitleControl == nil {
		root.OnKey(func(ev ui.KeyEvent) bool {
			if ev.Key == ui.KeyEscape && ev.Mods == 0 && p.editing.Peek() && p.searched {
				return c.CloseOnlineSubtitles()
			}
			return false
		})
	}
	root.Children(func() {
		// Compact header bar: back icon, page title, source settings icon.
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(8, 12),
				s.Gap(8),
				s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(tk.Hairline),
			).
			Children(func() {
				c.onlineSubtitleIconButton(
					i18n.T("sidebar.onlineSubtitles.back"),
					"chevron-left",
					func() { c.CloseOnlineSubtitles() },
					false,
					false,
					"back",
				)
				ui.Text(i18n.T("sidebar.onlineSubtitles.title")).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13.5),
					s.FontWeight(s.Semibold),
					s.TextColor(tk.TextPrimary),
					s.NoWrap(true),
					s.Ellipsis("end"),
				)
				if canConfigSources {
					c.onlineSubtitleIconButton(
						i18n.T("sidebar.onlineSubtitles.sources"),
						"sliders",
						func() { c.configureOnlineSubtitleSource("") },
						false,
						attentionCountMemo.Get() > 0,
						"sources",
					)
				}
			})

		// Query context bar or inline search editor.
		ui.Box().
			Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 12, 6, 12)).
			Children(func() {
				ui.Show(p.editing.Get, c.renderOnlineSubtitleEditor, func() {
					ui.Row().
						Style(
							s.Width(s.Fill),
							s.Padding(7, 10),
							s.Gap(8),
							s.Align(s.Center),
							s.Radius(9),
							s.Background(tk.InsetBg),
							s.BorderWidth(1),
							s.BorderColor(tk.Hairline),
						).
						Children(func() {
							ui.Icon(chrome.Icon("search")).Style(s.Width(13), s.Height(13), s.TextColor(tk.TextSecondary), s.NoShrink(true))
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(func() string {
									if summary := subtitleQuerySummary(p.result.Get().Query); summary != "" {
										return summary
									}
									return i18n.T("sidebar.onlineSubtitles.titleInput")
								}).Style(
									s.Width(s.Fill),
									s.MinWidth(0),
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.TextColor(tk.TextPrimary),
								)
								ui.Text(func() string {
									return subtitleLanguageFilterSummary(p.result.Get().Query)
								}).Style(
									s.Width(s.Fill),
									s.MinWidth(0),
									s.FontSize(11),
									s.TextColor(tk.TextMuted),
								)
							})
							c.onlineSubtitleCompactButton(
								i18n.T("sidebar.onlineSubtitles.edit"),
								"pencil",
								func() {
									p.focused = ""
									p.editing.Set(true)
								},
								len(p.result.Peek().Candidates) == 0,
								"edit",
							)
						})
				})
			})

		// Pinned Target Switcher + Live Search Progress + Critical Alerts (never hidden behind scroll).
		ui.Show(func() bool { return !p.editing.Get() }, func() {
			ui.Column().
				Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(2, 12, 8, 12), s.Gap(6)).
				Children(func() {
					ui.Show(func() bool {
						return p.searching.Get() || len(p.result.Get().Candidates) > 0
					}, func() {
						ui.Row().
							Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).
							Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
									ui.Text(i18n.T("sidebar.onlineSubtitles.applyAs")).Style(
										s.FontSize(11.5),
										s.TextColor(tk.TextSecondary),
										s.NoWrap(true),
									)
									ui.Row().
										Style(
											s.Padding(2),
											s.Gap(2),
											s.Radius(8),
											s.Background(tk.InsetBg),
											s.BorderWidth(1),
											s.BorderColor(tk.Hairline),
										).
										Children(func() {
											c.renderOnlineSubtitleTargetTab(model.TrackSub, i18n.T("sidebar.onlineSubtitles.targetPrimary"), "target/primary")
											c.renderOnlineSubtitleTargetTab(model.TrackSecondSub, i18n.T("sidebar.onlineSubtitles.targetSecondary"), "target/secondary")
										})
								})
								ui.Text(func() string {
									res := p.result.Get()
									if p.searching.Get() {
										total := len(res.Sources)
										if total > 0 {
											done := 0
											for _, src := range res.Sources {
												if src.State != subtitle.SourceSearching {
													done++
												}
											}
											return i18n.Tf("sidebar.onlineSubtitles.searchingProgress", map[string]any{
												"done": done, "total": total,
											})
										}
										return i18n.T("sidebar.onlineSubtitles.searching")
									}
									if len(res.Candidates) == 1 {
										return i18n.T("sidebar.onlineSubtitles.resultCount")
									}
									return i18n.Tf("sidebar.onlineSubtitles.resultsCount", map[string]any{
										"count": len(res.Candidates),
									})
								}).Style(
									s.FontSize(11.5),
									s.FontFeatures("tnum"),
									s.NoWrap(true),
									s.Dynamic(func() s.Attr {
										if p.searching.Get() {
											return s.TextColor(tk.Accent)
										}
										return s.TextColor(tk.TextMuted)
									}),
								)
							})
					})

					// Pinned search failure banner with immediate Retry.
					ui.Show(p.failed.Get, func() {
						ui.Row().
							Style(
								s.Width(s.Fill),
								s.Wrap(true),
								s.Padding(8, 10),
								s.Gap(8),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Radius(8),
								s.Background(s.RGBA(255, 101, 104, 0.10)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 101, 104, 0.28)),
							).
							Children(func() {
								ui.Text(i18n.T("sidebar.onlineSubtitles.searchFailed")).Style(
									s.Grow(1),
									s.MinWidth(0),
									s.FontSize(12),
									s.TextColor(tk.Danger),
								)
								c.onlineSubtitleCompactButton(
									i18n.T("sidebar.transcript.retry"),
									"rotate-cw",
									func() { c.searchOnlineSubtitlePage(p.request) },
									false,
									"retry",
								)
							})
					})

					// Pinned source-attention alert when results exist but >=1 source needs config/timed out.
					ui.Show(func() bool {
						return !p.searching.Get() && !p.failed.Get() && len(p.result.Get().Candidates) > 0 && attentionCountMemo.Get() > 0 && canConfigSources
					}, func() {
						ui.Row().
							Style(
								s.Width(s.Fill),
								s.Wrap(true),
								s.Padding(6, 10),
								s.Gap(8),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Radius(8),
								s.Background(s.RGBA(245, 158, 11, 0.09)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(245, 158, 11, 0.24)),
							).
							Children(func() {
								ui.Text(func() string {
									n := attentionCountMemo.Get()
									if n == 1 {
										return i18n.T("sidebar.onlineSubtitles.sourceAttention")
									}
									return i18n.Tf("sidebar.onlineSubtitles.sourcesAttention", map[string]any{
										"count": n,
									})
								}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.TextColor(s.Hex("#FBBF24")))
								c.onlineSubtitleCompactButton(
									i18n.T("sidebar.onlineSubtitles.sources"),
									"sliders",
									func() { c.configureOnlineSubtitleSource("") },
									false,
									"sources-attention",
								)
							})
					})
				})
		})

		// Scrollable results + sources + external fallback.
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).
			Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(2, 12, 14, 12), s.Gap(6)).Children(func() {
					c.renderOnlineSubtitleEmptyOrSearching()

					ui.For(func() []subtitle.Candidate { return p.result.Get().Candidates },
						func(candidate subtitle.Candidate) [2]string { return [2]string{candidate.ProviderID, candidate.ID} },
						func(candidate subtitle.Candidate) {
							key := [2]string{candidate.ProviderID, candidate.ID}
							c.renderOnlineSubtitleCandidate(
								candidate,
								func() subtitle.Candidate { return resultsByID.Get()[key] },
								func() candidateAnnotation { return annotationsMemo.Get()[key] },
							)
						},
					)

					// Sources section (always visible, cleanly separated from candidates).
					ui.Show(func() bool { return len(p.result.Get().Sources) > 0 }, func() {
						ui.Column().
							Style(
								s.Width(s.Fill),
								s.Margin(8, 0, 0, 0),
								s.Padding(10, 0, 0, 0),
								s.Gap(6),
								s.BorderWidth(1, 0, 0, 0),
								s.BorderColor(tk.Hairline),
							).
							Children(func() {
								ui.Text(i18n.T("sidebar.onlineSubtitles.sources")).Style(
									s.FontSize(11),
									s.FontWeight(s.Semibold),
									s.TextColor(tk.TextMuted),
								)
								ui.For(func() []subtitle.SourceStatus { return p.result.Get().Sources },
									func(source subtitle.SourceStatus) string { return source.ID },
									func(source subtitle.SourceStatus) {
										c.renderOnlineSubtitleSource(source.ID)
									},
								)
							})
					})

					if c.actions.LoadExternalSubDialog != nil {
						ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0)).Children(func() {
							c.onlineSubtitleActionRow(
								i18n.T("osc.quick.loadExternalSub"),
								"folder",
								func() { c.actions.LoadExternalSubDialog(c.core) },
								"load-external",
							)
						})
					}
				})
			})
	})
}

func (c *Controller) renderOnlineSubtitleTargetTab(slot model.TrackType, label, focusKey string) {
	p := &c.onlineSubtitles
	tk := chrome.Cinema
	isSelected := func() bool { return p.target.Get() == slot }
	action := func() { p.target.Set(slot) }
	btn := ui.ButtonBase().
		Label(label).
		OnClick(action).
		Style(
			s.Height(24),
			s.Padding(0, 10),
			s.Radius(6),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(chrome.ControlPress),
			s.Pressed(s.Scale(0.97)),
			s.Dynamic(func() s.Attr {
				if isSelected() {
					if slot == model.TrackSecondSub {
						return s.Of(
							s.Background(s.RGBA(139, 92, 246, 0.18)),
							s.BorderColor(s.RGBA(139, 92, 246, 0.45)),
							s.TextColor(tk.TextPrimary),
						)
					}
					return s.Of(
						s.Background(tk.Accent.Alpha(0.18)),
						s.BorderColor(tk.Accent.Alpha(0.45)),
						s.TextColor(tk.TextPrimary),
					)
				}
				return s.Of(
					s.Background(s.Transparent),
					s.BorderColor(s.Transparent),
					s.TextColor(tk.TextSecondary),
					s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				)
			}),
		).
		Children(func() {
			ui.Text(label).Style(
				s.FontSize(11.5),
				s.NoWrap(true),
				s.Dynamic(func() s.Attr {
					if isSelected() {
						return s.FontWeight(s.Semibold)
					}
					return s.FontWeight(s.Medium)
				}),
			)
		})
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(btn, action, focusKey, false)
	}
}

func (c *Controller) renderOnlineSubtitleEmptyOrSearching() {
	p := &c.onlineSubtitles
	tk := chrome.Cinema
	ui.Show(func() bool {
		res := p.result.Get()
		return len(res.Candidates) == 0 && !p.failed.Get() && (p.searching.Get() || res.Complete)
	}, func() {
		ui.Column().
			Style(
				s.Width(s.Fill),
				s.Padding(16, 12),
				s.Gap(10),
				s.Align(s.Center),
				s.Radius(10),
				s.Background(tk.InsetBg),
				s.BorderWidth(1),
				s.BorderColor(tk.Hairline),
			).
			Children(func() {
				ui.Text(func() string {
					if p.searching.Get() {
						return i18n.T("sidebar.onlineSubtitles.searching")
					}
					for _, source := range p.result.Get().Sources {
						if source.State == subtitle.SourceAvailable {
							return i18n.T("sidebar.onlineSubtitles.noResults")
						}
					}
					return i18n.T("sidebar.onlineSubtitles.noSources")
				}).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(tk.TextSecondary),
				)
				ui.Show(func() bool {
					result := p.result.Get()
					return !p.searching.Get() && result.Complete && len(result.Candidates) == 0 && !result.Query.AnyLanguage &&
						slices.ContainsFunc(result.Sources, func(source subtitle.SourceStatus) bool { return source.State == subtitle.SourceAvailable })
				}, func() {
					c.onlineSubtitleCompactButton(i18n.T("sidebar.onlineSubtitles.allLanguages"), "globe", func() {
						request := p.request
						request.AnyLanguage = true
						c.searchOnlineSubtitlePage(request)
					}, false, "all-languages")
				})
			})
	})
}

func parseOnlineSubtitleLanguages(raw string) []string {
	tokens := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' })
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		norm := subtitle.OnlineLanguage(token)
		if norm == "" {
			norm = strings.TrimSpace(token)
		}
		if norm != "" && !slices.ContainsFunc(out, func(existing string) bool { return strings.EqualFold(existing, norm) }) {
			out = append(out, norm)
		}
	}
	return out
}

func (c *Controller) renderOnlineSubtitleEditor() {
	p := &c.onlineSubtitles
	request := p.request
	titleText := request.Title
	if request.Query != "" {
		titleText = request.Query
	}
	title, year, season, episode := ui.NewSignal(titleText), ui.NewSignal(subtitleNumberText(request.Year, request.Year > 0)),
		ui.NewSignal(subtitleNumberText(request.Season, request.HasSeason)), ui.NewSignal(subtitleNumberText(request.Episode, request.HasEpisode))
	anyLang := ui.NewSignal(request.AnyLanguage || len(request.Languages) == 0)
	languages := ui.NewSignal(strings.Join(request.Languages, ", "))
	togglePreset := func(code string) {
		if code == "" {
			anyLang.Set(true)
			languages.Set("")
			return
		}
		codes := parseOnlineSubtitleLanguages(languages.Peek())
		if anyLang.Peek() {
			anyLang.Set(false)
			if !slices.ContainsFunc(codes, func(v string) bool { return strings.EqualFold(v, code) }) {
				codes = append(codes, code)
			}
		} else if idx := slices.IndexFunc(codes, func(v string) bool { return strings.EqualFold(v, code) }); idx >= 0 {
			codes = slices.Delete(codes, idx, idx+1)
			if len(codes) == 0 {
				anyLang.Set(true)
			}
		} else {
			codes = append(codes, code)
		}
		languages.Set(strings.Join(codes, ", "))
	}
	submit := func() {
		query := strings.TrimSpace(title.Peek())
		if query == "" {
			return
		}
		request.Query, request.Title = query, query
		request.Year = subtitleNumber(year.Peek())
		request.Season = subtitleNumber(season.Peek())
		request.HasSeason = request.Season >= 0
		request.Episode = subtitleNumber(episode.Peek())
		request.HasEpisode = request.Episode >= 0
		if anyLang.Peek() || strings.TrimSpace(languages.Peek()) == "" {
			request.Languages = nil
			request.AnyLanguage = true
		} else {
			request.Languages = parseOnlineSubtitleLanguages(languages.Peek())
			request.AnyLanguage = len(request.Languages) == 0
		}
		c.searchOnlineSubtitlePage(request)
	}
	langPresets := []struct {
		code  string
		label string
	}{
		{"", i18n.T("sidebar.onlineSubtitles.langAny")},
		{"zh-Hans", i18n.T("sidebar.onlineSubtitles.langSimplified")},
		{"zh-Hant", i18n.T("sidebar.onlineSubtitles.langTraditional")},
		{"en", i18n.T("sidebar.onlineSubtitles.langEnglish")},
	}
	hasCustomLanguages := func(raw string) bool {
		for _, code := range parseOnlineSubtitleLanguages(raw) {
			if !strings.EqualFold(code, "zh-Hans") && !strings.EqualFold(code, "zh-Hant") && !strings.EqualFold(code, "en") {
				return true
			}
		}
		return false
	}
	showCustomLanguages := ui.NewSignal(!anyLang.Peek() && hasCustomLanguages(languages.Peek()))
	renderPresets := func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
			for _, preset := range langPresets {
				code, label := preset.code, preset.label
				selected := func() bool {
					if code == "" {
						return anyLang.Get() || strings.TrimSpace(languages.Get()) == ""
					}
					if anyLang.Get() {
						return false
					}
					return slices.ContainsFunc(parseOnlineSubtitleLanguages(languages.Get()), func(v string) bool {
						return strings.EqualFold(v, code)
					})
				}
				c.onlineSubtitleLanguageChip(label, selected, func() { togglePreset(code) }, "lang/"+code)
			}
			c.onlineSubtitleLanguageChip(
				i18n.T("sidebar.onlineSubtitles.otherLanguages"),
				showCustomLanguages.Get,
				func() { showCustomLanguages.Set(!showCustomLanguages.Peek()) },
				"lang/other",
			)
		})
	}
	tk := chrome.Cinema
	ui.Column().
		Style(
			s.Width(s.Fill),
			s.Padding(10),
			s.Gap(8),
			s.Radius(10),
			s.Background(tk.InsetBg),
			s.BorderWidth(1),
			s.BorderColor(tk.Border),
		).
		Children(func() {
			titleLabel := i18n.T("sidebar.onlineSubtitles.titleInput")
			langSectionLabel := i18n.T("sidebar.onlineSubtitles.languagesLabel")
			langCodeLabel := i18n.T("sidebar.onlineSubtitles.languages")
			if keyboard := c.actions.OpenPlayerTextKeyboard; keyboard != nil && !platform.IsMobile() &&
				c.tvPlaylistEnabled != nil && c.tvPlaylistEnabled() {
				c.renderOnlineSubtitleTVField(titleLabel, title, keyboard, true, nil)
				c.renderOnlineSubtitleTVField(i18n.T("sidebar.onlineSubtitles.year"), year, keyboard, false, nil)
				c.renderOnlineSubtitleTVField(i18n.T("sidebar.onlineSubtitles.season"), season, keyboard, false, nil)
				c.renderOnlineSubtitleTVField(i18n.T("sidebar.onlineSubtitles.episode"), episode, keyboard, false, nil)
				ui.Text(langSectionLabel).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(tk.TextSecondary))
				renderPresets()
				ui.Show(showCustomLanguages.Get, func() {
					c.renderOnlineSubtitleTVField(langCodeLabel, languages, keyboard, false, func() {
						anyLang.Set(strings.TrimSpace(languages.Peek()) == "")
					})
				})
				c.onlineSubtitlePrimaryButton(i18n.T("sidebar.onlineSubtitles.search"), submit, false, "editor-search")
				return
			}

			inputStyle := s.Of(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(7),
				s.FontSize(12.5),
				s.TextColor(tk.TextPrimary),
				s.CaretColor(tk.TextPrimary),
				s.PlaceholderColor(tk.TextMuted),
				s.Background(tk.InputBg),
				s.BorderWidth(1),
				s.BorderColor(tk.InputBorder),
				s.Hover(s.BorderColor(tk.InputHoverBorder)),
				s.Focused(s.Background(tk.InputFocusBg), s.BorderColor(tk.Accent)),
			)

			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Text(titleLabel).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(tk.TextSecondary))
				titleInput := ui.TextInput(title).OnSubmit(submit)
				titleInput.Label(titleLabel).Style(inputStyle)
				titleInput.Placeholder(titleLabel).AutoFocus()
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, field := range []struct {
					name  string
					value *ui.Signal[string]
				}{
					{i18n.T("sidebar.onlineSubtitles.year"), year},
					{i18n.T("sidebar.onlineSubtitles.season"), season},
					{i18n.T("sidebar.onlineSubtitles.episode"), episode},
				} {
					ui.Column().Style(s.Grow(1), s.Width(0), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Text(field.name).Style(s.FontSize(10.5), s.TextColor(tk.TextMuted), s.NoWrap(true), s.Ellipsis("end"))
						input := ui.TextInput(field.value).Placeholder(field.name).OnSubmit(submit)
						input.Label(field.name).Style(inputStyle, s.Height(32))
					})
				}
			})

			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				ui.Text(langSectionLabel).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(tk.TextSecondary))
				renderPresets()
				ui.Show(showCustomLanguages.Get, func() {
					languageInput := ui.TextInput(languages).
						Placeholder(langCodeLabel).
						OnChange(func() { anyLang.Set(strings.TrimSpace(languages.Peek()) == "") }).
						OnSubmit(submit)
					languageInput.Label(langCodeLabel).Style(inputStyle, s.Height(32))
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Justify(s.End), s.Padding(2, 0, 0, 0)).Children(func() {
				if p.searched {
					c.onlineSubtitleCompactButton(i18n.T("sidebar.onlineSubtitles.cancel"), "", func() {
						p.focused = ""
						p.editing.Set(false)
					}, false, "editor-cancel")
				}
				c.onlineSubtitlePrimaryButton(i18n.T("sidebar.onlineSubtitles.search"), submit, false, "editor-search")
			})
		})
}

func (c *Controller) onlineSubtitleLanguageChip(label string, selected func() bool, action func(), focusKey string) {
	tk := chrome.Cinema
	minH := float32(25)
	if c.tvSubtitleControl != nil {
		minH = 32
	}
	btn := ui.ButtonBase().
		Label(label).
		OnClick(action).
		Style(
			s.MinHeight(minH),
			s.Padding(0, 9),
			s.Radius(6),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(chrome.ControlPress),
			s.Pressed(s.Scale(0.97)),
			s.Dynamic(func() s.Attr {
				if selected() {
					return s.Of(
						s.Background(tk.Accent.Alpha(0.18)),
						s.BorderColor(tk.Accent.Alpha(0.45)),
						s.TextColor(tk.TextPrimary),
					)
				}
				return s.Of(
					s.Background(tk.Tint(0.05)),
					s.BorderColor(tk.Hairline),
					s.TextColor(tk.TextSecondary),
					s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				)
			}),
			s.Focused(s.BorderColor(tk.Accent)),
		).
		Children(func() {
			ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.NoWrap(true))
		})
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(btn, action, focusKey, false)
	}
}

func (c *Controller) renderOnlineSubtitleTVField(
	label string,
	value *ui.Signal[string],
	keyboard func(ui.Element, *ui.Signal[string], func()),
	initial bool,
	onDone func(),
) {
	tk := chrome.Cinema
	var element ui.Element
	open := func() { keyboard(element, value, onDone) }
	button := ui.ButtonBase().
		Label(func() string {
			if text := value.Get(); text != "" {
				return i18n.Tf("sidebar.onlineSubtitles.editValue", map[string]any{"field": label, "value": text})
			}
			return label
		}).
		OnClick(open).
		Style(
			s.Width(s.Fill),
			s.MinHeight(40),
			s.Padding(6, 12),
			s.Radius(8),
			s.Align(s.Start),
			s.Justify(s.Center),
			s.Background(tk.InputBg),
			s.BorderWidth(1),
			s.BorderColor(tk.InputBorder),
			s.TextColor(tk.TextPrimary),
			s.Hover(s.Background(tk.HoverBg)),
		).
		Children(func() {
			ui.Text(func() string {
				if text := value.Get(); text != "" {
					return i18n.Tf("sidebar.onlineSubtitles.editValue", map[string]any{"field": label, "value": text})
				}
				return label
			}).Style(s.FontSize(13), s.FontWeight(s.Medium))
		})
	element = button
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(element, open, label, initial)
	}
}

func subtitleNumberText(n int, known bool) string {
	if !known || n < 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func subtitleNumber(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return -1
	}
	return n
}

func (c *Controller) renderOnlineSubtitleCandidate(
	item subtitle.Candidate,
	current func() subtitle.Candidate,
	annFn func() candidateAnnotation,
) {
	p := &c.onlineSubtitles
	tk := chrome.Cinema
	applySelected := func() {
		c.useOnlineSubtitle(current(), p.target.Peek())
	}
	name := func() string { return current().Name }
	accessibleName := func() string { return candidateAccessibleName(current(), annFn()) }
	tooltip := func() string {
		if p.target.Get() == model.TrackSecondSub {
			return i18n.T("sidebar.onlineSubtitles.useSecondary")
		}
		return i18n.T("sidebar.onlineSubtitles.usePrimary")
	}

	isPrimaryApplied := func() bool {
		cur := current()
		app := p.appliedPrimary.Get()
		if cur.Handle == "" || app.Handle != cur.Handle || app.TrackID <= 0 {
			return false
		}
		if c.snap != nil {
			return c.snap.Get().SID == app.TrackID
		}
		return true
	}
	isSecondaryApplied := func() bool {
		cur := current()
		app := p.appliedSecondary.Get()
		if cur.Handle == "" || app.Handle != cur.Handle || app.TrackID <= 0 {
			return false
		}
		if c.snap != nil {
			return c.snap.Get().SecondSID == app.TrackID
		}
		return true
	}
	isLoading := func() bool {
		cur := current()
		return cur.Handle != "" && p.loading.Get() == cur.Handle
	}
	isLoadError := func() bool {
		cur := current()
		return cur.Handle != "" && p.loadError.Get() == cur.Handle
	}

	button := ui.ButtonBase().
		Label(accessibleName).
		Tooltip(tooltip).
		OnClick(applySelected).
		Style(
			s.Width(s.Fill),
			s.Padding(9, 10),
			s.Gap(4),
			s.Radius(8),
			s.BorderWidth(1),
			s.Align(s.Stretch),
			s.Cursor(s.CursorPointer),
			ui.Animate(chrome.RowHover),
			s.Pressed(s.Scale(0.99)),
			s.Dynamic(func() s.Attr {
				if isPrimaryApplied() {
					return s.Of(
						s.Background(tk.Accent.Alpha(0.10)),
						s.BorderColor(tk.Accent.Alpha(0.42)),
						s.Hover(s.Background(tk.Accent.Alpha(0.15)), s.BorderColor(tk.Accent.Alpha(0.55))),
					)
				}
				if isSecondaryApplied() {
					return s.Of(
						s.Background(s.RGBA(139, 92, 246, 0.10)),
						s.BorderColor(s.RGBA(139, 92, 246, 0.40)),
						s.Hover(s.Background(s.RGBA(139, 92, 246, 0.15)), s.BorderColor(s.RGBA(139, 92, 246, 0.55))),
					)
				}
				if isLoadError() {
					return s.Of(
						s.Background(s.RGBA(255, 101, 104, 0.08)),
						s.BorderColor(s.RGBA(255, 101, 104, 0.34)),
						s.Hover(s.Background(s.RGBA(255, 101, 104, 0.12))),
					)
				}
				return s.Of(
					s.Background(tk.InsetBg),
					s.BorderColor(tk.Hairline),
					s.Hover(s.Background(tk.HoverBg), s.BorderColor(tk.InputHoverBorder)),
				)
			}),
			s.Focused(s.BorderColor(tk.Accent), s.Background(tk.HoverBg)),
		).
		Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4), s.Align(s.Stretch)).Children(func() {
				// Tier 1: Language + Version Fit + SDH/Standard + Applied/Apply/Format status.
				ui.Row().
					Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).
					Children(func() {
						ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(5), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(func() string {
								lang, _ := candidateLanguageTitle(current())
								return lang
							}).Style(
								s.FontSize(13),
								s.FontWeight(s.Semibold),
								s.Dynamic(func() s.Attr {
									_, known := candidateLanguageTitle(current())
									if !known {
										return s.TextColor(tk.TextSecondary)
									}
									return s.TextColor(tk.TextPrimary)
								}),
							)

							ui.Dynamic(func() {
								cur := current()
								ann := annFn()
								if cur.Bilingual {
									renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.bilingual"), subtitleBadgeNeutral, "")
								}
								fitLabel, fitTone := candidateFitBadge(cur)
								renderOnlineSubtitlePill(fitLabel, fitTone, "")
								if cur.HearingImpairedKnown {
									if cur.HearingImpaired {
										renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.sdh"), subtitleBadgeNeutral, "")
									} else if ann.hasSiblingHI {
										renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.standard"), subtitleBadgeNeutral, "")
									}
								}
							})
						})

						ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
							ui.Dynamic(func() {
								cur := current()
								if cur.Format != "" {
									ui.Box().
										Style(s.Padding(1, 5), s.Radius(4), s.Background(tk.Tint(0.06))).
										Children(func() {
											ui.Text(strings.ToUpper(cur.Format)).Style(
												s.FontSize(10),
												s.FontWeight(s.Medium),
												s.TextColor(tk.TextMuted),
												s.NoWrap(true),
											)
										})
								}
								switch {
								case isLoading():
									renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.loading"), subtitleBadgeAccent, "")
								case isLoadError():
									renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.retryAction"), subtitleBadgeDanger, "")
								case isPrimaryApplied() || isSecondaryApplied():
									if isPrimaryApplied() {
										renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.targetPrimary"), subtitleBadgeAccent, "check")
									}
									if isSecondaryApplied() {
										renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.targetSecondary"), subtitleBadgeSecondarySlot, "check")
									}
								default:
									renderOnlineSubtitlePill(i18n.T("sidebar.onlineSubtitles.apply"), subtitleBadgeNeutral, "")
								}
							})
						})
					})

				// Tier 2: Release / file name (secondary hierarchy, never a confusing giant heading).
				ui.Text(name).Style(
					s.Width(s.Fill),
					s.MinWidth(0),
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.TextColor(tk.TextSecondary),
				)

				// Tier 3: Source + real distinguishing metadata (downloads, fps, date, SDH cue note, variant #).
				ui.Show(func() bool {
					return candidateSecondaryDetails(current(), annFn()) != ""
				}, func() {
					ui.Text(func() string {
						return candidateSecondaryDetails(current(), annFn())
					}).Style(
						s.Width(s.Fill),
						s.MinWidth(0),
						s.FontSize(11),
						s.TextColor(tk.TextMuted),
					)
				})

				// Inline load failure guidance if applying this candidate failed.
				ui.Show(isLoadError, func() {
					ui.Text(func() string {
						if detail := p.loadErrorDetail.Get(); detail != "" {
							return detail
						}
						return i18n.T("sidebar.onlineSubtitles.loadFailed")
					}).Style(
						s.Width(s.Fill),
						s.MinWidth(0),
						s.FontSize(11),
						s.TextColor(tk.Danger),
					)
				})
			})
		})

	if c.tvSubtitleControl != nil {
		ordered := p.result.Peek().Candidates
		c.bindOnlineSubtitleFocus(
			button,
			applySelected,
			item.ProviderID+"/"+item.ID,
			len(ordered) != 0 && ordered[0].ID == item.ID && ordered[0].ProviderID == item.ProviderID,
		)
	}
}

func (c *Controller) renderOnlineSubtitleSource(id string) {
	p := &c.onlineSubtitles
	tk := chrome.Cinema
	source := ui.NewMemo(func() subtitle.SourceStatus {
		for _, source := range p.result.Get().Sources {
			if source.ID == id {
				return source
			}
		}
		return subtitle.SourceStatus{}
	})
	dotColor := func(state string) s.Color {
		switch state {
		case subtitle.SourceAvailable:
			return s.Hex("#4ADE80")
		case subtitle.SourceSearching:
			return tk.Accent
		case subtitle.SourceNotConfigured, subtitle.SourceUnauthorized, subtitle.SourceTimedOut, subtitle.SourceLimited:
			return s.Hex("#FBBF24")
		default:
			return tk.TextMuted
		}
	}
	ui.Row().
		Style(s.Width(s.Fill), s.Padding(3, 2), s.Gap(8), s.Align(s.Center)).
		Children(func() {
			ui.Box().Style(
				s.Width(6),
				s.Height(6),
				s.Radius(3),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.Background(dotColor(source.Get().State)) }),
			)
			ui.Text(func() string {
				item := source.Get()
				text := item.Name + " · " + onlineSubtitleSourceLabel(item.State)
				if item.State == subtitle.SourceAvailable && item.Count > 0 {
					text += fmt.Sprintf(" (%d)", item.Count)
				}
				return text
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.TextColor(tk.TextSecondary))
			ui.Show(func() bool {
				state := source.Get().State
				return (c.actions.ConfigureSubtitleSource != nil || c.actions.OpenSettingsWindow != nil) &&
					onlineSubtitleSourceConfigurable(state)
			}, func() {
				c.onlineSubtitleCompactButton(
					i18n.T("sidebar.onlineSubtitles.settings"),
					"sliders",
					func() { c.configureOnlineSubtitleSource(id) },
					false,
					"source/"+id,
				)
			})
		})
}

func (c *Controller) onlineSubtitleIconButton(label, iconName string, action func(), initial, badge bool, focusKey string) {
	tk := chrome.Cinema
	size := float32(30)
	if c.tvSubtitleControl != nil {
		size = 34
	}
	btn := ui.ButtonBase().
		Label(label).
		Tooltip(label).
		OnClick(action).
		Style(
			s.Position(s.Relative),
			s.Width(size),
			s.Height(size),
			s.Radius(7),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.TextColor(tk.TextSecondary),
			ui.Animate(chrome.ControlPress),
			s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
			s.Pressed(s.Scale(0.95)),
			s.Focused(s.Background(tk.MutedBg), s.TextColor(tk.TextPrimary)),
		).
		Children(func() {
			ui.Icon(chrome.Icon(iconName)).Style(s.Width(15), s.Height(15))
			if badge {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Top(5),
					s.Right(5),
					s.Width(6),
					s.Height(6),
					s.Radius(3),
					s.Background(s.Hex("#FBBF24")),
				)
			}
		})
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(btn, action, focusKey, initial)
	}
}

func (c *Controller) onlineSubtitleCompactButton(label, iconName string, action func(), initial bool, focusKey string) {
	tk := chrome.Cinema
	minH := float32(26)
	if c.tvSubtitleControl != nil {
		minH = 34
	}
	btn := ui.ButtonBase().
		Label(label).
		OnClick(action).
		Style(
			s.MinHeight(minH),
			s.Padding(0, 9),
			s.Gap(5),
			s.Radius(6),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Background(tk.Tint(0.08)),
			s.BorderWidth(1),
			s.BorderColor(tk.Hairline),
			s.TextColor(tk.TextPrimary),
			ui.Animate(chrome.ControlPress),
			s.Hover(s.Background(tk.Tint(0.14)), s.BorderColor(tk.InputHoverBorder)),
			s.Pressed(s.Scale(0.97)),
			s.Focused(s.BorderColor(tk.Accent)),
		).
		Children(func() {
			if iconName != "" {
				ui.Icon(chrome.Icon(iconName)).Style(s.Width(12), s.Height(12), s.TextColor(tk.TextSecondary), s.NoShrink(true))
			}
			ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.NoWrap(true))
		})
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(btn, action, focusKey, initial)
	}
}

func (c *Controller) onlineSubtitlePrimaryButton(label string, action func(), initial bool, focusKey string) {
	tk := chrome.Cinema
	minH := float32(32)
	if c.tvSubtitleControl != nil {
		minH = 38
	}
	btn := ui.ButtonBase().
		Label(label).
		OnClick(action).
		Style(
			s.MinHeight(minH),
			s.Padding(0, 14),
			s.Radius(7),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Background(tk.Accent),
			s.TextColor(tk.AccentText),
			ui.Animate(chrome.ControlPress),
			s.Hover(s.Opacity(0.92)),
			s.Pressed(s.Scale(0.97)),
			s.Focused(s.BorderWidth(2), s.BorderColor(tk.TextPrimary)),
		).
		Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.NoWrap(true))
		})
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(btn, action, focusKey, initial)
	}
}

func (c *Controller) onlineSubtitleActionRow(label, iconName string, action func(), focusKey string) {
	tk := chrome.Cinema
	minH := float32(34)
	if c.tvSubtitleControl != nil {
		minH = 40
	}
	btn := ui.ButtonBase().
		Label(label).
		OnClick(action).
		Style(
			s.Width(s.Fill),
			s.MinHeight(minH),
			s.Padding(6, 10),
			s.Gap(8),
			s.Radius(8),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Background(tk.Tint(0.05)),
			s.BorderWidth(1),
			s.BorderColor(tk.Hairline),
			s.TextColor(tk.TextSecondary),
			ui.Animate(chrome.ControlPress),
			s.Hover(s.Background(tk.HoverBg), s.BorderColor(tk.InputHoverBorder), s.TextColor(tk.TextPrimary)),
			s.Pressed(s.Scale(0.99)),
			s.Focused(s.BorderColor(tk.Accent), s.TextColor(tk.TextPrimary)),
		).
		Children(func() {
			if iconName != "" {
				ui.Icon(chrome.Icon(iconName)).Style(s.Width(13), s.Height(13), s.NoShrink(true))
			}
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium))
		})
	if c.tvSubtitleControl != nil {
		c.bindOnlineSubtitleFocus(btn, action, focusKey, false)
	}
}

func (c *Controller) bindOnlineSubtitleFocus(button ui.Element, action func(), key string, initial bool) {
	p := &c.onlineSubtitles
	button.OnFocus(func(focused bool) {
		if focused {
			p.focused = key
		}
	})
	c.tvSubtitleControl(button, action, p.focused == key || (p.focused == "" && initial))
}
