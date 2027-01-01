package player

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const maxRememberedSubtitleScopes = 200

// SubtitleTrackChoice captures the user's selected subtitle track (or explicit Off)
// in a way that transfers reliably across episodes, folders, and app restarts.
type SubtitleTrackChoice struct {
	Disabled bool   `json:"disabled,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Title    string `json:"title,omitempty"`
	External bool   `json:"external,omitempty"`
	Codec    string `json:"codec,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
	Index    int    `json:"index,omitempty"`
}

// SubtitleSelectionMemory remembers the user's primary and secondary subtitle
// choices for a scope (series/folder) or globally.
type SubtitleSelectionMemory struct {
	Primary   *SubtitleTrackChoice `json:"primary,omitempty"`
	Secondary *SubtitleTrackChoice `json:"secondary,omitempty"`
	UpdatedAt int64                `json:"updatedAt,omitempty"`
}

type subtitleMemoryState struct {
	mu              sync.Mutex
	scope           string
	mediaURL        string
	generation      uint64
	manualPrimary   uint64
	manualSecondary uint64
	preparedTrackID int
	sessionGlobal   SubtitleSelectionMemory
	sessionScoped   map[string]SubtitleSelectionMemory
}

var (
	subEpisodeTokenRe = regexp.MustCompile(`(?i)\b(?:s\d{1,3}[ ._\-]*e\d{1,4}|\d{1,3}x\d{1,4}|ep(?:isode)?[ ._\-]*\d{1,4})\b`)
	subZhEpisodeRe    = regexp.MustCompile(`第[0-9零〇一二两兩三四五六七八九十百千]+[集話话]`)
	subFileExtRe      = regexp.MustCompile(`(?i)\.(?:srt|ass|ssa|vtt|sup|sub|idx|smi|mks|lrc)$`)
)

func (c *Core) setActiveSubtitleScope(generation uint64, displayURL string, tracked *TrackedMedia) {
	scope := subtitleScopeForMedia(displayURL, tracked)
	c.subMemory.mu.Lock()
	c.subMemory.generation = generation
	c.subMemory.mediaURL = displayURL
	c.subMemory.scope = scope
	c.subMemory.preparedTrackID = 0
	c.subMemory.mu.Unlock()
}

func subtitleScopeForMedia(displayURL string, tracked *TrackedMedia) string {
	if tracked != nil {
		if s := strings.TrimSpace(tracked.ScopeKey); s != "" {
			return s
		}
		if id := strings.TrimSpace(tracked.SeriesID); id != "" {
			return "series:" + id
		}
	}
	if local := localPath(displayURL); local != "" {
		dir := filepath.Clean(filepath.Dir(local))
		if dir != "" && dir != "." {
			return "dir:" + dir
		}
	}
	return ""
}

// rememberSubtitleTrack records the user's explicit subtitle selection so subsequent
// episodes and sessions automatically restore the same primary/secondary tracks.
// Must be called while holding c.subtitleMu.
func (c *Core) rememberSubtitleTrackLocked(kind model.TrackType, id int) {
	if kind != model.TrackSub && kind != model.TrackSecondSub {
		return
	}
	snap := c.Info.Snapshot()
	gen := snap.PlaybackGeneration

	var tracks []model.Track
	if c.MPV != nil {
		if node, err := c.MPV.GetNode("track-list"); err == nil {
			if decoded, err := mpv.DecodeTracks(node); err == nil {
				for _, tr := range decoded {
					if tr.Type == model.TrackSub {
						tracks = append(tracks, tr)
					}
				}
			}
		}
	}
	if len(tracks) == 0 {
		tracks = snap.SubTracks
	}

	c.subMemory.mu.Lock()
	scope := c.subMemory.scope
	mediaURL := c.subMemory.mediaURL
	if mediaURL == "" {
		mediaURL = snap.CurrentURL
	}
	if kind == model.TrackSub {
		c.subMemory.manualPrimary = gen
	} else {
		c.subMemory.manualSecondary = gen
	}
	c.subMemory.mu.Unlock()

	var choice SubtitleTrackChoice
	var selected model.Track
	if id <= 0 {
		choice = SubtitleTrackChoice{Disabled: true}
	} else {
		tr, ordinal, ok := findSubtitleTrackByID(tracks, id)
		if !ok {
			return
		}
		selected = tr
		choice = buildSubtitleTrackChoice(tr, ordinal, mediaURL)
	}
	if err := c.rememberCachedOnlineSubtitle(snap, kind, selected); err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "Save cached online subtitle selection: %v", err)
	}

	now := time.Now().Unix()
	c.subMemory.mu.Lock()
	if scope != "" {
		if c.subMemory.sessionScoped == nil {
			c.subMemory.sessionScoped = make(map[string]SubtitleSelectionMemory)
		}
		mem := c.subMemory.sessionScoped[scope]
		setMemoryChoice(&mem, kind, choice, now)
		c.subMemory.sessionScoped[scope] = mem
	}
	// Update global fallback when enabling a track, or when turning off secondary subtitles.
	// Turning off primary subtitles stays scoped to the current series/folder so unrelated
	// foreign-language media is not silently muted.
	if !choice.Disabled || kind == model.TrackSecondSub {
		setMemoryChoice(&c.subMemory.sessionGlobal, kind, choice, now)
	}
	c.subMemory.mu.Unlock()

	c.persistSubtitleSelection(scope, kind, choice, now)
}

func setMemoryChoice(mem *SubtitleSelectionMemory, kind model.TrackType, choice SubtitleTrackChoice, now int64) {
	copyChoice := choice
	if kind == model.TrackSub {
		mem.Primary = &copyChoice
	} else {
		mem.Secondary = &copyChoice
	}
	mem.UpdatedAt = now
}

func (c *Core) persistSubtitleSelection(scope string, kind model.TrackType, choice SubtitleTrackChoice, now int64) {
	cfg := c.deps.Config
	if cfg == nil {
		return
	}
	if scope != "" {
		scoped := readScopedSubtitleSelections(cfg)
		mem := scoped[scope]
		setMemoryChoice(&mem, kind, choice, now)
		scoped[scope] = mem
		pruneScopedSubtitleSelections(scoped, maxRememberedSubtitleScopes)
		if err := cfg.Set(config.KeyRememberedSeriesSubSelections, scoped); err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "Save scoped subtitle selection: %v", err)
		}
	}
	if !choice.Disabled || kind == model.TrackSecondSub {
		var global SubtitleSelectionMemory
		_ = cfg.JSON(config.KeyRememberedSubSelection, &global)
		setMemoryChoice(&global, kind, choice, now)
		if err := cfg.Set(config.KeyRememberedSubSelection, global); err != nil {
			logger.Logf(logger.General, logger.LevelWarning, "Save global subtitle selection: %v", err)
		}
	}
}

func readScopedSubtitleSelections(cfg *config.Store) map[string]SubtitleSelectionMemory {
	out := make(map[string]SubtitleSelectionMemory)
	if cfg == nil {
		return out
	}
	_ = cfg.JSON(config.KeyRememberedSeriesSubSelections, &out)
	if out == nil {
		out = make(map[string]SubtitleSelectionMemory)
	}
	return out
}

func pruneScopedSubtitleSelections(m map[string]SubtitleSelectionMemory, limit int) {
	if len(m) <= limit {
		return
	}
	keys := slices.Collect(maps.Keys(m))
	slices.SortFunc(keys, func(a, b string) int {
		if m[a].UpdatedAt != m[b].UpdatedAt {
			if m[a].UpdatedAt < m[b].UpdatedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, k := range keys[:len(keys)-limit] {
		delete(m, k)
	}
}

func (c *Core) loadSubtitleSelectionMemory(scope string) (scoped SubtitleSelectionMemory, hasScoped bool, global SubtitleSelectionMemory) {
	if cfg := c.deps.Config; cfg != nil {
		_ = cfg.JSON(config.KeyRememberedSubSelection, &global)
		if scope != "" {
			all := readScopedSubtitleSelections(cfg)
			if mem, ok := all[scope]; ok {
				scoped, hasScoped = mem, true
			}
		}
	}
	c.subMemory.mu.Lock()
	defer c.subMemory.mu.Unlock()
	if scope != "" {
		if mem, ok := c.subMemory.sessionScoped[scope]; ok {
			if !hasScoped || mem.UpdatedAt >= scoped.UpdatedAt {
				scoped, hasScoped = mem, true
			}
		}
	}
	if c.subMemory.sessionGlobal.UpdatedAt >= global.UpdatedAt &&
		(c.subMemory.sessionGlobal.Primary != nil || c.subMemory.sessionGlobal.Secondary != nil) {
		global = c.subMemory.sessionGlobal
	}
	return scoped, hasScoped, global
}

func (c *Core) applyRememberedSubtitles(generation uint64) bool {
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	return c.applyRememberedSubtitlesLocked(generation)
}

func (c *Core) isPrimarySubtitleExplicitlyDisabledLocked(generation uint64) bool {
	c.subMemory.mu.Lock()
	scope := c.subMemory.scope
	manualPrimary := c.subMemory.manualPrimary == generation
	c.subMemory.mu.Unlock()
	if manualPrimary {
		sid, _ := c.MPV.GetInt("sid")
		return sid <= 0
	}
	scoped, hasScoped, _ := c.loadSubtitleSelectionMemory(scope)
	return hasScoped && scoped.Primary != nil && scoped.Primary.Disabled
}

// applyRememberedSubtitlesLocked restores remembered primary and secondary subtitle
// tracks for the current file. Returns true if primary subtitle selection was handled
// (either matched or explicitly disabled). Caller must hold c.subtitleMu.
func (c *Core) applyRememberedSubtitlesLocked(generation uint64) bool {
	if c.MPV == nil {
		return false
	}
	c.subMemory.mu.Lock()
	activeGen := c.subMemory.generation
	scope := c.subMemory.scope
	mediaURL := c.subMemory.mediaURL
	manualPrimary := c.subMemory.manualPrimary == generation
	manualSecondary := c.subMemory.manualSecondary == generation
	preparedTrackID := c.subMemory.preparedTrackID
	c.subMemory.mu.Unlock()
	if activeGen != generation {
		return false
	}

	scoped, hasScoped, global := c.loadSubtitleSelectionMemory(scope)
	var primaryChoice, secondaryChoice *SubtitleTrackChoice
	var primaryScoped, secondaryScoped bool
	if hasScoped && scoped.Primary != nil {
		primaryChoice, primaryScoped = scoped.Primary, true
	} else if global.Primary != nil && !global.Primary.Disabled {
		primaryChoice = global.Primary
	}
	if hasScoped && scoped.Secondary != nil {
		secondaryChoice, secondaryScoped = scoped.Secondary, true
	} else if global.Secondary != nil {
		secondaryChoice = global.Secondary
	}
	if primaryChoice == nil && secondaryChoice == nil {
		return false
	}

	node, err := c.MPV.GetNode("track-list")
	if err != nil {
		return false
	}
	decoded, err := mpv.DecodeTracks(node)
	if err != nil {
		return false
	}
	var subTracks []model.Track
	for _, tr := range decoded {
		if tr.Type == model.TrackSub && tr.ID != preparedTrackID {
			subTracks = append(subTracks, tr)
		}
	}
	if len(subTracks) == 0 {
		return false
	}

	primaryHandled := false
	changed := false
	currentSID, _ := c.MPV.GetInt("sid")
	selectedPrimaryID := int(currentSID)
	var protectedSecondaryID int
	if manualSecondary {
		id, _ := c.MPV.GetInt("secondary-sid")
		protectedSecondaryID = int(id)
	}

	if !manualPrimary && primaryChoice != nil {
		if primaryChoice.Disabled {
			if currentSID > 0 {
				_ = c.MPV.SetString("sid", "no")
				changed = true
			}
			selectedPrimaryID = 0
			primaryHandled = true
		} else if matchedID := matchRememberedSubtitleTrack(subTracks, *primaryChoice, mediaURL, primaryScoped, protectedSecondaryID); matchedID > 0 {
			if int(currentSID) != matchedID {
				_ = c.selectSubtitleTrackLocked("sid", "secondary-sid", "sub-visibility", matchedID)
				changed = true
			}
			selectedPrimaryID = matchedID
			primaryHandled = true
		}
	}

	if !manualSecondary && secondaryChoice != nil {
		currentSecondSID, _ := c.MPV.GetInt("secondary-sid")
		if secondaryChoice.Disabled {
			if currentSecondSID > 0 {
				_ = c.MPV.SetString("secondary-sid", "no")
				changed = true
			}
		} else if matchedID := matchRememberedSubtitleTrack(subTracks, *secondaryChoice, mediaURL, secondaryScoped, selectedPrimaryID); matchedID > 0 {
			if int(currentSecondSID) != matchedID {
				_ = c.selectSubtitleTrackLocked("secondary-sid", "sid", "secondary-sub-visibility", matchedID)
				changed = true
			}
		}
	}

	if changed {
		c.syncTrackSelection()
	}
	return primaryHandled
}

func (c *Core) selectSubtitleTrackLocked(name, other, visibility string, id int) error {
	if id <= 0 {
		return c.MPV.SetString(name, "no")
	}
	if selected, err := c.MPV.GetInt(other); err == nil && selected == int64(id) {
		if err := c.MPV.SetString(other, "no"); err != nil {
			return err
		}
	}
	if err := c.MPV.SetString(name, formatTrackID(id)); err != nil {
		return err
	}
	if c.deps.Config != nil {
		key := config.KeySubVisible
		if visibility == "secondary-sub-visibility" {
			key = config.KeySecondSubVisible
		}
		if !c.deps.Config.Bool(key) {
			return nil
		}
	}
	return c.MPV.SetFlag(visibility, true)
}

func formatTrackID(id int) string {
	if id <= 0 {
		return "no"
	}
	return stringInt(id)
}

func stringInt(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func findSubtitleTrackByID(tracks []model.Track, id int) (model.Track, int, bool) {
	extIdx, embIdx := 0, 0
	for _, tr := range tracks {
		if tr.Type != model.TrackSub {
			continue
		}
		var idx int
		if tr.External {
			idx = extIdx
			extIdx++
		} else {
			idx = embIdx
			embIdx++
		}
		if tr.ID == id {
			return tr, idx, true
		}
	}
	return model.Track{}, 0, false
}

func buildSubtitleTrackChoice(tr model.Track, ordinal int, mediaURL string) SubtitleTrackChoice {
	normTitle := normalizeSubtitleTrackTitle(tr.Title, tr.ExternalFilename, mediaURL)
	normLang := normalizeSubtitleLangTag(tr.Lang)
	if normLang == "" {
		normLang = inferLangFromTitle(normTitle)
	}
	return SubtitleTrackChoice{
		Lang:     normLang,
		Title:    normTitle,
		External: tr.External,
		Codec:    strings.ToLower(strings.TrimSpace(tr.Codec)),
		Forced:   tr.Forced,
		Index:    ordinal,
	}
}

func normalizeSubtitleTrackTitle(title, externalFilename, mediaURL string) string {
	raw := strings.TrimSpace(title)
	if raw == "" && externalFilename != "" {
		raw = filepath.Base(externalFilename)
	}
	if raw == "" {
		return ""
	}
	// Strip the media filename stem when an external subtitle carries the episode name.
	if mediaName := mediaFilename(mediaURL); mediaName != "" {
		mediaStem := strings.TrimSuffix(mediaName, filepath.Ext(mediaName))
		for _, stem := range []string{mediaStem, subtitle.StripDownloaderFormatSuffix(mediaStem)} {
			if stem != "" && len(raw) > len(stem) && strings.EqualFold(raw[:len(stem)], stem) {
				if trimmed := strings.TrimLeft(raw[len(stem):], ".-_ "); trimmed != "" {
					raw = trimmed
					break
				}
			}
		}
	}
	raw = subFileExtRe.ReplaceAllString(raw, "")
	raw = subEpisodeTokenRe.ReplaceAllString(raw, " ")
	raw = subZhEpisodeRe.ReplaceAllString(raw, " ")
	fields := strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == '[' || r == ']' || r == '(' || r == ')' || r == ' ' || r == '\t'
	})
	return strings.Join(fields, " ")
}

func normalizeSubtitleLangTag(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.ReplaceAll(raw, "_", "-")
	if raw == "" || raw == "und" || raw == "unknown" {
		return ""
	}
	// Handle common community Chinese tags.
	switch raw {
	case "chs", "sc", "gb", "zh-cn", "zh-sg", "zh-hans", "chi-hans", "zho-hans":
		return "zh-hans"
	case "cht", "tc", "big5", "zh-tw", "zh-hk", "zh-mo", "zh-hant", "chi-hant", "zho-hant":
		return "zh-hant"
	}
	base, rest, hasRest := strings.Cut(raw, "-")
	if canonical := subtitle.LanguageCode(base); canonical != "" {
		base = canonical
	}
	if !hasRest || rest == "" {
		return base
	}
	if base == "zh" {
		switch rest {
		case "cn", "sg", "hans", "chs", "sc":
			return "zh-hans"
		case "tw", "hk", "mo", "hant", "cht", "tc":
			return "zh-hant"
		}
	}
	return base + "-" + rest
}

func baseSubtitleLang(tag string) string {
	tag = normalizeSubtitleLangTag(tag)
	if tag == "" {
		return ""
	}
	base, _, _ := strings.Cut(tag, "-")
	return base
}

type subVariantTraits struct {
	script    string // "hans", "hant", ""
	bilingual bool
	forced    bool
	sdh       bool
}

func extractSubtitleTraits(lang, title string, forced bool) subVariantTraits {
	var t subVariantTraits
	t.forced = forced
	combined := strings.ToLower(lang + " " + title)
	switch {
	case strings.Contains(combined, "zh-hans") || strings.Contains(combined, "简体") || strings.Contains(combined, "简中") ||
		strings.Contains(combined, "简英") || strings.Contains(combined, "简日") || strings.Contains(combined, "simplified") ||
		hasWordToken(combined, "chs", "sc", "gb", "hans"):
		t.script = "hans"
	case strings.Contains(combined, "zh-hant") || strings.Contains(combined, "繁体") || strings.Contains(combined, "繁中") ||
		strings.Contains(combined, "繁英") || strings.Contains(combined, "繁日") || strings.Contains(combined, "traditional") ||
		hasWordToken(combined, "cht", "tc", "big5", "hant"):
		t.script = "hant"
	}
	if strings.Contains(combined, "双语") || strings.Contains(combined, "雙語") ||
		strings.Contains(combined, "简英") || strings.Contains(combined, "繁英") ||
		strings.Contains(combined, "简日") || strings.Contains(combined, "繁日") ||
		strings.Contains(combined, "中英") || strings.Contains(combined, "中日") ||
		strings.Contains(combined, "bilingual") || strings.Contains(combined, "dual") {
		t.bilingual = true
	}
	if strings.Contains(combined, "forced") || strings.Contains(combined, "强制") || strings.Contains(combined, "signs") {
		t.forced = true
	}
	if hasWordToken(combined, "sdh", "cc") || strings.Contains(combined, "hearing impaired") {
		t.sdh = true
	}
	return t
}

func inferLangFromTitle(normTitle string) string {
	if normTitle == "" {
		return ""
	}
	if strings.Contains(normTitle, "简体") || strings.Contains(normTitle, "简中") || strings.Contains(normTitle, "简英") || strings.Contains(normTitle, "简日") ||
		hasWordToken(normTitle, "chs", "sc", "gb") {
		return "zh-hans"
	}
	if strings.Contains(normTitle, "繁体") || strings.Contains(normTitle, "繁中") || strings.Contains(normTitle, "繁英") || strings.Contains(normTitle, "繁日") ||
		hasWordToken(normTitle, "cht", "tc", "big5") {
		return "zh-hant"
	}
	if strings.Contains(normTitle, "中文") || strings.Contains(normTitle, "国语") || strings.Contains(normTitle, "中字") || strings.Contains(normTitle, "中英") || strings.Contains(normTitle, "中日") {
		return "zh"
	}
	if strings.Contains(normTitle, "english") || strings.Contains(normTitle, "英文") || strings.Contains(normTitle, "英语") {
		return "en"
	}
	if strings.Contains(normTitle, "japanese") || strings.Contains(normTitle, "日文") || strings.Contains(normTitle, "日语") || strings.Contains(normTitle, "日本語") {
		return "ja"
	}
	if strings.Contains(normTitle, "korean") || strings.Contains(normTitle, "韩文") || strings.Contains(normTitle, "韩语") || strings.Contains(normTitle, "한국어") {
		return "ko"
	}
	for _, token := range strings.Fields(normTitle) {
		if len(token) == 2 || len(token) == 3 {
			if code := subtitle.LanguageCode(token); code != "" {
				return code
			}
		}
	}
	return ""
}

func hasWordToken(s string, targets ...string) bool {
	tokens := strings.FieldsFunc(s, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	for _, tok := range tokens {
		for _, target := range targets {
			if tok == target {
				return true
			}
		}
	}
	return false
}

func matchRememberedSubtitleTrack(tracks []model.Track, want SubtitleTrackChoice, mediaURL string, allowOrdinalFallback bool, excludeID int) int {
	if want.Disabled || len(tracks) == 0 {
		return 0
	}
	wantLang := normalizeSubtitleLangTag(want.Lang)
	wantBase := baseSubtitleLang(wantLang)
	wantTraits := extractSubtitleTraits(wantLang, want.Title, want.Forced)
	wantWords := strings.Fields(want.Title)

	bestID := 0
	bestScore := 0
	extIdx, embIdx := 0, 0
	for _, tr := range tracks {
		if tr.Type != model.TrackSub {
			continue
		}
		var ordinal int
		if tr.External {
			ordinal = extIdx
			extIdx++
		} else {
			ordinal = embIdx
			embIdx++
		}
		if tr.ID <= 0 || tr.ID == excludeID {
			continue
		}

		candTitle := normalizeSubtitleTrackTitle(tr.Title, tr.ExternalFilename, mediaURL)
		candLang := normalizeSubtitleLangTag(tr.Lang)
		if candLang == "" {
			candLang = inferLangFromTitle(candTitle)
		}
		candBase := baseSubtitleLang(candLang)
		candTraits := extractSubtitleTraits(candLang, candTitle, tr.Forced)

		score := 0
		hasIdentitySignal := false

		// 1. Language matching.
		if wantLang != "" && candLang != "" {
			if wantLang == candLang {
				score += 110
				hasIdentitySignal = true
			} else if wantBase != "" && wantBase == candBase {
				score += 75
				hasIdentitySignal = true
			} else {
				// Distinct non-empty languages should never cross-match.
				continue
			}
		}

		// 2. Title matching (after stripping episode stem/codes).
		if want.Title != "" && candTitle != "" {
			if want.Title == candTitle {
				score += 95
				hasIdentitySignal = true
			} else if len(wantWords) > 0 {
				candWords := strings.Fields(candTitle)
				shared := 0
				for _, w := range wantWords {
					if slices.Contains(candWords, w) {
						shared++
					}
				}
				if shared > 0 {
					score += (shared * 45) / max(len(wantWords), len(candWords))
					hasIdentitySignal = true
				}
			}
		}

		// 3. Script & variant traits (Simplified vs Traditional, Bilingual, Forced, SDH).
		if wantTraits.script != "" && candTraits.script != "" {
			if wantTraits.script == candTraits.script {
				score += 45
				hasIdentitySignal = true
			} else {
				score -= 45
			}
		}
		if wantTraits.bilingual == candTraits.bilingual {
			if wantTraits.bilingual {
				score += 35
			}
		} else {
			score -= 25
		}
		if wantTraits.forced == candTraits.forced {
			score += 20
		} else {
			score -= 35
		}
		if wantTraits.sdh == candTraits.sdh {
			if wantTraits.sdh {
				score += 15
			}
		} else {
			score -= 10
		}

		// 4. External vs embedded and codec.
		if tr.External == want.External {
			score += 25
		}
		if want.Codec != "" && strings.EqualFold(tr.Codec, want.Codec) {
			score += 10
		}

		// 5. Same-series/folder ordinal match (tie-breaker, or primary signal when tracks lack lang/title).
		if allowOrdinalFallback && tr.External == want.External && ordinal == want.Index {
			if wantLang == "" && want.Title == "" {
				score += 70
				hasIdentitySignal = true
			} else {
				score += 15
			}
		}

		if !hasIdentitySignal || score <= 0 {
			continue
		}
		if score > bestScore {
			bestScore = score
			bestID = tr.ID
		}
	}
	return bestID
}

func splitSubLangs(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';'
	}) {
		if norm := normalizeSubtitleLangTag(part); norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

func matchPreferredLangTrack(tracks []model.Track, langs []string) int {
	for _, want := range langs {
		wantBase := baseSubtitleLang(want)
		for _, tr := range tracks {
			cand := normalizeSubtitleLangTag(tr.Lang)
			if cand == "" {
				cand = inferLangFromTitle(normalizeSubtitleTrackTitle(tr.Title, tr.ExternalFilename, ""))
			}
			if cand == want {
				return tr.ID
			}
			if wantBase != "" && baseSubtitleLang(cand) == wantBase {
				return tr.ID
			}
		}
	}
	return 0
}
