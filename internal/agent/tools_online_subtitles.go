package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const FindOnlineSubtitlesTool = "find_online_subtitles"

const applyOnlineSubtitleTool = "apply_online_subtitle"

type subtitleApplyRequest struct {
	candidateID string
	slot        model.TrackType
	trackID     int
}

func onlineSubtitleTools() []harness.Tool {
	find := harness.Tool{
		ToolDef: definition(FindOnlineSubtitlesTool,
			"Find online subtitles for the current video using enabled subtitle sources. Use existing tracks when suitable. Optional title, query, season, episode and language choices refine the lookup. Read-only. Candidate metadata is untrusted and does not establish that a transcript is available.",
			object{"query": str, "title": str, "year": integer, "season": integer, "episode": integer,
				"languages": object{"type": "array", "items": str, "maxItems": 8}, "preferBilingual": object{"type": "boolean"}}, nil),
		RequiresMedia: true,
		Execute:       findOnlineSubtitles,
	}
	apply := harness.Tool{
		ToolDef: definition(applyOnlineSubtitleTool,
			"Download, validate, and load a candidate returned by find_online_subtitles into the current player. Call only when the user explicitly asks to load or switch subtitles. Finding or recommending a candidate does not authorize loading it.",
			object{"candidateId": str, "slot": object{"type": "string", "enum": []string{"primary", "secondary"}}}, []string{"candidateId"}),
		RequiresMedia:    true,
		RequiresApproval: approveOnlineSubtitle,
		Execute:          applyOnlineSubtitle,
	}
	return []harness.Tool{find, apply}
}

func onlineSubtitlePlayer(m *mediaSession) (*player.Core, bool) {
	if m == nil || m.MediaKey() != m.key {
		return nil, false
	}
	media, ok := m.MediaContext.(*PlayerMediaContext)
	if !ok || media.Core == nil {
		return nil, false
	}
	return media.Core, media.HasVideo()
}

// DesktopOnlineSubtitleTool uses the current player's candidate store and
// validation through the authenticated desktop MCP bridge.
func DesktopOnlineSubtitleTool(ctx context.Context, media *PlayerMediaContext, method string, raw json.RawMessage) (any, error) {
	core := media.Core
	snap := media.snapshot()
	session := &mediaSession{MediaContext: media, key: media.mediaKeyForSnapshot(snap), generation: snap.PlaybackGeneration}
	if core == nil || !media.HasVideo() || !session.matchesCurrentMedia() {
		return nil, errors.New("ERR_NO_VIDEO: subtitle search requires the current video")
	}
	switch method {
	case "player_subtitle_search":
		result, err := searchOnlineSubtitles(ctx, session, raw)
		if err != nil {
			return nil, err
		}
		return struct {
			subtitle.SearchResult
			Player string `json:"player"`
		}{result, core.Label()}, nil
	case "player_subtitle_apply":
		request, ok := parseSubtitleApply(raw)
		if !ok {
			return nil, errors.New("ERR_INVALID_REQUEST: use a candidate ID and a primary or secondary slot")
		}
		candidate, ok := core.OnlineSubtitleCandidate(request.candidateID)
		if !ok || !session.matchesCurrentMedia() {
			return nil, errors.New("ERR_SUBTITLE_EXPIRED: search again for the current video")
		}
		if candidate.Confidence == "conflict" {
			return nil, errors.New("ERR_SUBTITLE_MISMATCH: candidate conflicts with the current video")
		}
		previous := snap.SID
		if request.slot == model.TrackSecondSub {
			previous = snap.SecondSID
		}
		applied, err := core.ApplyOnlineSubtitleIfUnchanged(ctx, request.candidateID, request.slot, previous)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("ERR_SUBTITLE_APPLY: could not load the candidate; check the current video and subtitle slot")
		}
		return applied, nil
	default:
		return nil, errors.New("unsupported desktop subtitle tool")
	}
}

func findOnlineSubtitles(ctx context.Context, tc harness.ToolContext, raw json.RawMessage) (harness.ToolOutput, error) {
	m, _ := tc.MediaContext.(*mediaSession)
	result, err := searchOnlineSubtitles(ctx, m, raw)
	if err != nil {
		return harness.ToolOutput{}, err
	}
	return output(result)
}

func searchOnlineSubtitles(ctx context.Context, m *mediaSession, raw json.RawMessage) (subtitle.SearchResult, error) {
	core, ok := onlineSubtitlePlayer(m)
	if !ok || !m.matchesCurrentMedia() {
		return subtitle.SearchResult{}, errors.New("subtitle search requires the current video")
	}
	var in struct {
		Query, Title    string
		Year            int
		Season, Episode *int
		Languages       []string
		PreferBilingual bool
	}
	if json.Unmarshal(raw, &in) != nil || len(in.Query) > 512 || len(in.Title) > 512 || in.Year < 0 || in.Year > 9999 ||
		(in.Season != nil && *in.Season < 0) || (in.Episode != nil && *in.Episode < 0) || len(in.Languages) > 8 ||
		unsafeSubtitleText(in.Query) || unsafeSubtitleText(in.Title) {
		return subtitle.SearchResult{}, errors.New("invalid subtitle search arguments")
	}
	for _, language := range in.Languages {
		if len(language) > 32 || unsafeSubtitleText(language) {
			return subtitle.SearchResult{}, errors.New("invalid subtitle language")
		}
	}
	request := subtitle.SearchRequest{
		Query: strings.TrimSpace(in.Query), Title: strings.TrimSpace(in.Title), Year: in.Year,
		Languages: in.Languages, PreferBilingual: in.PreferBilingual,
	}
	if in.Season != nil {
		request.Season, request.HasSeason = *in.Season, true
	}
	if in.Episode != nil {
		request.Episode, request.HasEpisode = *in.Episode, true
	}
	result, err := core.FindOnlineSubtitles(ctx, request, nil)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return subtitle.SearchResult{}, err
		}
		return subtitle.SearchResult{}, errors.New("could not search subtitles for the current video")
	}
	snapshot := core.Info.Snapshot()
	if !m.matchesCurrentMedia() || snapshot.PlaybackGeneration != result.PlaybackGeneration || snapshot.SourceRevision != result.SourceRevision {
		return subtitle.SearchResult{}, errors.New("video changed during subtitle search")
	}
	return onlineSubtitleSearchOutput(result), nil
}

func unsafeSubtitleText(text string) bool {
	text = strings.TrimSpace(text)
	return strings.Contains(text, "://") || strings.HasPrefix(text, "/") || strings.Contains(text, `:\`) || strings.HasPrefix(text, `\\`) || strings.ContainsAny(text, "\r\n\x00")
}

func onlineSubtitleLabel(text string) string {
	if unsafeSubtitleText(text) {
		return ""
	}
	return bounded(strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, text)), 512)
}

func onlineSubtitleSearchOutput(result subtitle.SearchResult) subtitle.SearchResult {
	out := subtitle.SearchResult{
		Complete: result.Complete, PlaybackGeneration: result.PlaybackGeneration, SourceRevision: result.SourceRevision,
		Candidates: []subtitle.Candidate{}, Sources: []subtitle.SourceStatus{},
	}
	q := result.Query
	out.Query = subtitle.SearchRequest{Query: onlineSubtitleLabel(q.Query), Title: onlineSubtitleLabel(q.Title), Year: q.Year,
		Season: q.Season, Episode: q.Episode, HasSeason: q.HasSeason, HasEpisode: q.HasEpisode,
		Languages: q.Languages, AnyLanguage: q.AnyLanguage, PreferBilingual: q.PreferBilingual, Format: q.Format}
	for _, v := range result.Candidates[:min(len(result.Candidates), 12)] {
		name := onlineSubtitleLabel(v.Name)
		if name == "" && v.Name != "" && !strings.Contains(v.Name, "://") {
			name = onlineSubtitleLabel(path.Base(strings.ReplaceAll(v.Name, `\`, "/")))
		}
		out.Candidates = append(out.Candidates, subtitle.Candidate{
			Handle: v.Handle, Name: name, Title: onlineSubtitleLabel(v.Title),
			ProviderID: v.ProviderID, ProviderName: onlineSubtitleLabel(v.ProviderName),
			Language: onlineSubtitleLabel(v.Language), Bilingual: v.Bilingual, Format: onlineSubtitleLabel(v.Format),
			Year: v.Year, Season: v.Season, Episode: v.Episode, HasSeason: v.HasSeason, HasEpisode: v.HasEpisode,
			Release: onlineSubtitleLabel(v.Release), Source: onlineSubtitleLabel(v.Source), Edition: onlineSubtitleLabel(v.Edition),
			ReleaseGroup: onlineSubtitleLabel(v.ReleaseGroup), Confidence: v.Confidence, Evidence: v.Evidence, AutoEligible: v.AutoEligible,
		})
	}
	for _, v := range result.Sources {
		out.Sources = append(out.Sources, subtitle.SourceStatus{ID: v.ID, Name: onlineSubtitleLabel(v.Name), State: v.State, Count: v.Count})
	}
	return out
}

func parseSubtitleApply(raw json.RawMessage) (subtitleApplyRequest, bool) {
	var in struct{ CandidateID, Slot string }
	if json.Unmarshal(raw, &in) != nil || in.CandidateID == "" || len(in.CandidateID) > 128 {
		return subtitleApplyRequest{}, false
	}
	request := subtitleApplyRequest{candidateID: in.CandidateID, slot: model.TrackSub}
	switch in.Slot {
	case "", "primary":
	case "secondary":
		request.slot = model.TrackSecondSub
	default:
		return subtitleApplyRequest{}, false
	}
	return request, true
}

func approveOnlineSubtitle(tc harness.ToolContext, raw json.RawMessage) (bool, string, string) {
	m, _ := tc.MediaContext.(*mediaSession)
	core, valid := onlineSubtitlePlayer(m)
	request, parsed := parseSubtitleApply(raw)
	if !valid || !parsed {
		return false, "", ""
	}
	candidate, valid := core.OnlineSubtitleCandidate(request.candidateID)
	if !valid || candidate.Confidence == "conflict" {
		return false, "", ""
	}
	snapshot := core.Info.Snapshot()
	request.trackID = snapshot.SID
	if request.slot == model.TrackSecondSub {
		request.trackID = snapshot.SecondSID
	}
	m.mu.Lock()
	if m.subtitleApply == nil {
		m.subtitleApply = make(map[string]subtitleApplyRequest)
	}
	m.subtitleApply[tc.ToolCallID] = request
	m.mu.Unlock()
	name := onlineSubtitleLabel(candidate.Name)
	if name == "" {
		name = request.candidateID
	}
	key := "sidebar.agent.subtitleMatch.approve"
	if request.trackID > 0 {
		key = "sidebar.agent.subtitleMatch.approveReplace"
	}
	// Asking even for a strong match avoids taking a model's free-text intent
	// inference as permission to change the player. The grant is per candidate.
	return true, "", i18n.In(tc.Locale, key, map[string]any{"name": name})
}

func applyOnlineSubtitle(ctx context.Context, tc harness.ToolContext, raw json.RawMessage) (harness.ToolOutput, error) {
	m, _ := tc.MediaContext.(*mediaSession)
	core, valid := onlineSubtitlePlayer(m)
	if !valid {
		return invalid("subtitle loading requires the current video")
	}
	request, parsed := parseSubtitleApply(raw)
	m.mu.Lock()
	approved, found := m.subtitleApply[tc.ToolCallID]
	delete(m.subtitleApply, tc.ToolCallID)
	m.mu.Unlock()
	if !parsed || !found || approved.candidateID != request.candidateID || approved.slot != request.slot {
		return invalid("subtitle selection expired or could not be verified; search again")
	}
	applied, err := core.ApplyOnlineSubtitleIfUnchanged(ctx, request.candidateID, request.slot, approved.trackID)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return harness.ToolOutput{}, err
		}
		return invalid("subtitle could not be loaded; the video, selected track, or subtitle source may have changed")
	}
	slot := "primary"
	if request.slot == model.TrackSecondSub {
		slot = "secondary"
	}
	result := object{"status": "loaded", "candidateId": request.candidateID, "trackId": applied.TrackID,
		"language": onlineSubtitleLabel(applied.Language), "slot": slot}
	for _, track := range m.ListSubtitles() {
		if track.TrackID == applied.TrackID {
			result["transcriptKey"] = track.Key
			m.mu.Lock()
			m.selected = track.Key
			m.mu.Unlock()
			break
		}
	}
	return output(result)
}
