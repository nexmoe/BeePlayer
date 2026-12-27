package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const BangumiID = "bangumi"

type BangumiOptions struct {
	BaseURL string
	Client  *http.Client
}

type bangumiCachedDetail struct {
	detail  ScrapeDetail
	airDate string
}

type Bangumi struct {
	api         builtinScraperAPI
	cacheMu     sync.RWMutex
	titleCache  map[string][2]string
	detailCache map[string]bangumiCachedDetail
}

func NewBangumi(opts BangumiOptions) (*Bangumi, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, "https://api.bgm.tv", opts.Client)
	if err != nil {
		return nil, err
	}
	return &Bangumi{
		api:         api,
		titleCache:  make(map[string][2]string),
		detailCache: make(map[string]bangumiCachedDetail),
	}, nil
}

func (*Bangumi) ID() string      { return BangumiID }
func (*Bangumi) Name() string    { return "Bangumi" }
func (*Bangumi) Kinds() []string { return []string{"movie", "series"} }

type bangumiImages struct {
	Large  string `json:"large"`
	Common string `json:"common"`
	Medium string `json:"medium"`
	Small  string `json:"small"`
	Grid   string `json:"grid"`
}

func bangumiOriginalCoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Host == "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, "bgm.tv") && !strings.HasSuffix(host, "bangumi.tv") {
		return raw
	}
	p := u.Path
	// Strip Bangumi CDN thumbnail resize prefix "/r/<size>/" (e.g. /r/400/pic/cover/l/... -> /pic/cover/l/...).
	if strings.HasPrefix(p, "/r/") {
		rest := p[3:]
		if slash := strings.IndexByte(rest, '/'); slash > 0 {
			p = rest[slash:]
		}
	}
	// Promote medium/common cover path segments to full-size "/l/".
	for _, smallSeg := range []string{"/pic/cover/c/", "/pic/cover/m/", "/pic/cover/s/", "/pic/cover/g/"} {
		if strings.Contains(p, smallSeg) {
			p = strings.Replace(p, smallSeg, "/pic/cover/l/", 1)
			break
		}
	}
	if p == u.Path {
		return raw
	}
	u.Path = p
	u.RawPath = ""
	return u.String()
}

func (img bangumiImages) portraitURL() string {
	return bangumiOriginalCoverURL(firstText(img.Large, firstText(img.Common, firstText(img.Medium, firstText(img.Grid, img.Small)))))
}

type bangumiSubject struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	NameCN   string   `json:"name_cn"`
	Date     string   `json:"date"`
	AirDate  string   `json:"air_date"`
	Summary  string   `json:"summary"`
	Image    string   `json:"image"`
	MetaTags []string `json:"meta_tags"`
	Tags     []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Images bangumiImages `json:"images"`
	Rating struct {
		Score float64 `json:"score"`
	} `json:"rating"`
}

type bangumiCharacter struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Relation string `json:"relation"`
	Actors   []struct {
		ID     int64         `json:"id"`
		Name   string        `json:"name"`
		Images bangumiImages `json:"images"`
	} `json:"actors"`
}

type bangumiPerson struct {
	ID       int64         `json:"id"`
	Name     string        `json:"name"`
	Relation string        `json:"relation"`
	Images   bangumiImages `json:"images"`
}

func bangumiCharacterPriority(relation string) int {
	switch strings.TrimSpace(relation) {
	case "主角":
		return 0
	case "配角":
		return 1
	default:
		return 2
	}
}

func isBangumiDirectorRelation(relation string) bool {
	switch strings.TrimSpace(relation) {
	case "导演", "总导演", "监督", "总监督", "Director", "director":
		return true
	default:
		return false
	}
}

func bangumiTitle(name, chinese, language string) string {
	if strings.HasPrefix(strings.ToLower(language), "zh") {
		return firstText(chinese, name)
	}
	return firstText(name, chinese)
}

func (s bangumiSubject) candidate(language string) ScrapeCandidate {
	year := metadataYear(s.Date)
	if year == 0 {
		year = metadataYear(s.AirDate)
	}
	return ScrapeCandidate{
		ExternalID: strconv.FormatInt(s.ID, 10), Title: bangumiTitle(s.Name, s.NameCN, language),
		OriginalTitle: s.Name, Year: year, Overview: s.Summary,
		PosterURL: bangumiOriginalCoverURL(firstText(s.Images.Large, firstText(s.Images.Common, s.Image))),
	}
}

func (b *Bangumi) Search(ctx context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	title := strings.TrimSpace(query.Title)
	if title == "" {
		return nil, fs.ErrInvalid
	}
	body, err := json.Marshal(map[string]any{"keyword": title, "filter": map[string][]int{"type": {2}}})
	if err != nil {
		return nil, err
	}
	var modern struct {
		Data []bangumiSubject `json:"data"`
	}
	err = b.api.request(ctx, http.MethodPost, "v0/search/subjects", nil, bytes.NewReader(body), &modern)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errEmptyMetadataResponse) &&
		!errors.Is(err, scraperHTTPStatus(http.StatusMethodNotAllowed)) {
		return nil, err
	}
	if candidates := bangumiCandidates(modern.Data, query.Language); len(candidates) > 0 {
		return candidates, nil
	}

	keyword := url.PathEscape(title)
	if keyword == "." || keyword == ".." {
		keyword = strings.ReplaceAll(keyword, ".", "%2E")
	}
	params := url.Values{"type": {"2"}, "responseGroup": {"medium"}}
	var legacy struct {
		List []bangumiSubject `json:"list"`
	}
	err = b.api.get(ctx, "search/subject/"+keyword, params, &legacy)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyMetadataResponse) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return bangumiCandidates(legacy.List, query.Language), nil
}

func bangumiCandidates(subjects []bangumiSubject, language string) []ScrapeCandidate {
	var candidates []ScrapeCandidate
	for _, subject := range subjects {
		if subject.ID > 0 {
			candidates = append(candidates, subject.candidate(language))
		}
	}
	return candidates
}

func (b *Bangumi) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	var subject bangumiSubject
	if err := b.api.get(ctx, "v0/subjects/"+id, nil, &subject); err != nil {
		return ScrapeDetail{}, err
	}
	candidate := subject.candidate(req.Language)
	if candidate.ExternalID != id {
		return ScrapeDetail{}, errors.New("Bangumi returned an unexpected subject ID")
	}
	var genres []string
	seen := make(map[string]bool)
	for _, g := range subject.MetaTags {
		if g = strings.TrimSpace(g); g != "" && !seen[g] {
			seen[g] = true
			genres = append(genres, g)
			if len(genres) >= 4 {
				break
			}
		}
	}
	if len(genres) == 0 {
		for _, t := range subject.Tags {
			if g := strings.TrimSpace(t.Name); g != "" && !seen[g] {
				seen[g] = true
				genres = append(genres, g)
				if len(genres) >= 4 {
					break
				}
			}
		}
	}
	var cast []string
	var castMembers []CastMember
	seenCast := make(map[string]bool)
	var characters []bangumiCharacter
	if err := b.api.get(ctx, "v0/subjects/"+id+"/characters", nil, &characters); err == nil {
		slices.SortStableFunc(characters, func(a, b bangumiCharacter) int {
			return bangumiCharacterPriority(a.Relation) - bangumiCharacterPriority(b.Relation)
		})
		for _, ch := range characters {
			for _, actor := range ch.Actors {
				name := strings.TrimSpace(actor.Name)
				if name == "" {
					continue
				}
				if !seenCast[name] {
					seenCast[name] = true
					cast = append(cast, name)
					castMembers = append(castMembers, CastMember{
						Name:       name,
						Character:  strings.TrimSpace(ch.Name),
						Role:       "cast",
						ProfileURL: actor.Images.portraitURL(),
					})
				}
				break
			}
			if len(cast) >= 16 {
				break
			}
		}
	} else if ctx.Err() != nil {
		return ScrapeDetail{}, ctx.Err()
	}

	var directors []string
	seenDir := make(map[string]bool)
	var persons []bangumiPerson
	if err := b.api.get(ctx, "v0/subjects/"+id+"/persons", nil, &persons); err == nil {
		for _, p := range persons {
			if !isBangumiDirectorRelation(p.Relation) {
				continue
			}
			name := strings.TrimSpace(p.Name)
			if name == "" || seenDir[name] {
				continue
			}
			seenDir[name] = true
			directors = append(directors, name)
			if !seenCast[name] {
				seenCast[name] = true
				castMembers = append(castMembers, CastMember{
					Name:       name,
					Role:       "director",
					ProfileURL: p.Images.portraitURL(),
				})
			}
		}
	} else if ctx.Err() != nil {
		return ScrapeDetail{}, ctx.Err()
	}

	detail := ScrapeDetail{
		ScrapeCandidate: candidate,
		Rating:          subject.Rating.Score,
		ExternalIDs:     map[string]string{BangumiID: id},
		Genres:          genres,
		Directors:       directors,
		Cast:            cast,
		CastMembers:     castMembers,
	}
	b.cacheDetail(id, req.Language, subject, detail)
	return detail, nil
}

func (b *Bangumi) cacheDetail(id, lang string, subject bangumiSubject, detail ScrapeDetail) {
	b.cacheMu.Lock()
	defer b.cacheMu.Unlock()
	if b.titleCache == nil {
		b.titleCache = make(map[string][2]string)
	}
	if b.detailCache == nil {
		b.detailCache = make(map[string]bangumiCachedDetail)
	}
	b.titleCache[id] = [2]string{strings.TrimSpace(subject.Name), strings.TrimSpace(subject.NameCN)}
	key := id + "\x00" + strings.ToLower(strings.TrimSpace(lang))
	b.detailCache[key] = bangumiCachedDetail{
		detail:  detail,
		airDate: firstText(strings.TrimSpace(subject.Date), strings.TrimSpace(subject.AirDate)),
	}
}

func (b *Bangumi) lookupCachedDetail(id, lang string) (bangumiCachedDetail, bool) {
	b.cacheMu.RLock()
	defer b.cacheMu.RUnlock()
	if b.detailCache == nil {
		return bangumiCachedDetail{}, false
	}
	key := id + "\x00" + strings.ToLower(strings.TrimSpace(lang))
	cached, ok := b.detailCache[key]
	return cached, ok
}

func (b *Bangumi) cachedSubjectTitles(id string) (string, string, bool) {
	b.cacheMu.RLock()
	defer b.cacheMu.RUnlock()
	if b.titleCache == nil {
		return "", "", false
	}
	titles, ok := b.titleCache[id]
	return titles[0], titles[1], ok
}

type bangumiEpisode struct {
	Ep              float64 `json:"ep"`
	Sort            float64 `json:"sort"`
	Name            string  `json:"name"`
	NameCN          string  `json:"name_cn"`
	Description     string  `json:"desc"`
	AirDate         string  `json:"airdate"`
	DurationSeconds float64 `json:"duration_seconds"`
	Duration        string  `json:"duration"`
}

func bangumiEpisodeNumber(n float64) int {
	if n < 1 || n > math.MaxInt32 || math.Trunc(n) != n {
		return 0
	}
	return int(n)
}

func bangumiDuration(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if d, err := time.ParseDuration(raw); err == nil {
		return max(0, d.Seconds())
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return 0
	}
	hours, hErr := strconv.ParseUint(parts[0], 10, 32)
	minutes, mErr := strconv.ParseUint(parts[1], 10, 6)
	seconds, sErr := strconv.ParseUint(parts[2], 10, 6)
	if hErr != nil || mErr != nil || sErr != nil || minutes >= 60 || seconds >= 60 {
		return 0
	}
	return float64(hours*3600 + minutes*60 + seconds)
}

type bangumiRelatedSubject struct {
	ID       int64  `json:"id"`
	Type     int    `json:"type"`
	Relation string `json:"relation"`
	Name     string `json:"name"`
	NameCN   string `json:"name_cn"`
}

var (
	bangumiSeasonCNPattern = regexp.MustCompile(`第\s*([0-9零〇一二两兩三四五六七八九十百千]+)\s*[季期部]`)
	bangumiSeasonENPattern = regexp.MustCompile(`(?i)\b(?:season\s*0*(\d+)|s0*(\d+)|(\d+)(?:nd|rd|th)\s+season)\b`)
	bangumiOrdinalWord     = map[string]int{"second": 2, "third": 3, "fourth": 4, "fifth": 5, "sixth": 6}
	bangumiRomanTail       = map[string]int{"II": 2, "III": 3, "IV": 4, "V": 5, "VI": 6, "VII": 7, "VIII": 8}
)

func bangumiTitleMatchesSeason(title string, season int) bool {
	if season < 2 {
		return false
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return false
	}
	if m := bangumiSeasonCNPattern.FindStringSubmatch(title); len(m) == 2 {
		if subtitle.ChineseNumber(m[1]) == season {
			return true
		}
	}
	if m := bangumiSeasonENPattern.FindStringSubmatch(title); len(m) == 4 {
		for _, g := range m[1:] {
			if g != "" {
				if n, err := strconv.Atoi(g); err == nil && n == season {
					return true
				}
			}
		}
	}
	lower := strings.ToLower(title)
	for word, n := range bangumiOrdinalWord {
		if n == season && strings.Contains(lower, word+" season") {
			return true
		}
	}
	trimmed := strings.TrimRightFunc(title, func(r rune) bool {
		return unicode.IsSpace(r) || r == '!' || r == '！' || r == '?' || r == '？' || r == '.' || r == '。'
	})
	if trimmed == "" {
		return false
	}
	// Match trailing Roman numeral separated by whitespace (e.g. "Mob Psycho 100 II").
	if fields := strings.Fields(trimmed); len(fields) >= 2 {
		if n, ok := bangumiRomanTail[strings.ToUpper(fields[len(fields)-1])]; ok && n == season {
			return true
		}
	}
	// Match trailing standalone small season integer (e.g. "Cyberpunk: Edgerunners 2", "赛博朋克：边缘行者2").
	runes := []rune(trimmed)
	end := len(runes)
	start := end
	for start > 0 && runes[start-1] >= '0' && runes[start-1] <= '9' {
		start--
	}
	if start < end && start > 0 {
		if n, err := strconv.Atoi(string(runes[start:end])); err == nil && n == season {
			prev := runes[start-1]
			if unicode.IsSpace(prev) || prev == ':' || prev == '：' || prev == '-' || prev == '—' ||
				unicode.In(prev, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
				return true
			}
		}
	}
	return false
}

func bangumiIsFallbackSeasonRelation(relation string) bool {
	switch strings.TrimSpace(relation) {
	case "", "相同世界观", "衍生", "续篇", "番外篇":
		return true
	default:
		return false
	}
}

func (b *Bangumi) resolveSeasonSubjectID(ctx context.Context, baseID string, season int) (string, error) {
	if season <= 1 {
		return baseID, nil
	}
	if name, nameCN, ok := b.cachedSubjectTitles(baseID); ok {
		if bangumiTitleMatchesSeason(name, season) || bangumiTitleMatchesSeason(nameCN, season) {
			return baseID, nil
		}
	}
	curID := baseID
	visited := map[string]bool{curID: true}
	for step := 2; step <= season; step++ {
		var related []bangumiRelatedSubject
		if err := b.api.get(ctx, "v0/subjects/"+curID+"/subjects", nil, &related); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", nil
		}
		var sequelID, fallbackStepID, fallbackTargetID string
		for _, rel := range related {
			if rel.ID <= 0 || rel.Type != 2 {
				continue
			}
			candidate := strconv.FormatInt(rel.ID, 10)
			if visited[candidate] {
				continue
			}
			if strings.TrimSpace(rel.Relation) == "续集" {
				if sequelID == "" {
					sequelID = candidate
				}
				if bangumiTitleMatchesSeason(rel.Name, step) || bangumiTitleMatchesSeason(rel.NameCN, step) {
					sequelID = candidate
					break
				}
				continue
			}
			if bangumiIsFallbackSeasonRelation(rel.Relation) {
				if fallbackTargetID == "" && (bangumiTitleMatchesSeason(rel.Name, season) || bangumiTitleMatchesSeason(rel.NameCN, season)) {
					fallbackTargetID = candidate
				}
				if fallbackStepID == "" && step < season && (bangumiTitleMatchesSeason(rel.Name, step) || bangumiTitleMatchesSeason(rel.NameCN, step)) {
					fallbackStepID = candidate
				}
			}
		}
		if sequelID != "" {
			visited[sequelID] = true
			curID = sequelID
			continue
		}
		if fallbackTargetID != "" {
			return fallbackTargetID, nil
		}
		if fallbackStepID != "" {
			visited[fallbackStepID] = true
			curID = fallbackStepID
			continue
		}
		return "", nil
	}
	return curID, nil
}

func (b *Bangumi) fetchEpisodes(ctx context.Context, id, language string) ([]ScrapeEpisode, error) {
	const limit, maxPages = 100, 10
	params := url.Values{"subject_id": {id}, "type": {"0"}, "limit": {strconv.Itoa(limit)}}
	var episodes []ScrapeEpisode
	for page, offset := 0, 0; page < maxPages; page++ {
		if offset > 0 {
			params.Set("offset", strconv.Itoa(offset))
		}
		var result struct {
			Total int              `json:"total"`
			Data  []bangumiEpisode `json:"data"`
		}
		if err := b.api.get(ctx, "v0/episodes", params, &result); err != nil {
			return nil, err
		}
		for _, ep := range result.Data {
			number := bangumiEpisodeNumber(ep.Ep)
			if number == 0 {
				number = bangumiEpisodeNumber(ep.Sort)
			}
			if number == 0 {
				continue
			}
			runtime := ep.DurationSeconds
			if runtime <= 0 {
				runtime = bangumiDuration(ep.Duration)
			}
			episodes = append(episodes, ScrapeEpisode{
				Episode: number, Title: bangumiTitle(ep.Name, ep.NameCN, language),
				Overview: ep.Description, AirDate: ep.AirDate, RuntimeSec: runtime,
			})
		}
		offset += len(result.Data)
		if len(result.Data) == 0 || (result.Total > 0 && offset >= result.Total) ||
			(result.Total == 0 && len(result.Data) < limit) {
			break
		}
	}
	return episodes, nil
}

func (b *Bangumi) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	if req.Season < 1 {
		return nil, nil
	}
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return nil, err
	}
	id, err = b.resolveSeasonSubjectID(ctx, id, req.Season)
	if err != nil || id == "" {
		return nil, err
	}
	return b.fetchEpisodes(ctx, id, req.Language)
}

func (b *Bangumi) GetSeasonDetail(ctx context.Context, req SeasonRequest) (ScrapeSeason, error) {
	if req.Season < 1 {
		return ScrapeSeason{}, nil
	}
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeSeason{}, err
	}
	seasonID, err := b.resolveSeasonSubjectID(ctx, id, req.Season)
	if err != nil || seasonID == "" {
		return ScrapeSeason{}, err
	}
	episodes, err := b.fetchEpisodes(ctx, seasonID, req.Language)
	if err != nil {
		return ScrapeSeason{}, err
	}
	var detail ScrapeDetail
	var airDate string
	if cached, ok := b.lookupCachedDetail(seasonID, req.Language); ok {
		detail, airDate = cached.detail, cached.airDate
	} else {
		fetched, detailErr := b.GetDetail(ctx, DetailRequest{Kind: req.Kind, ExternalID: seasonID, Language: req.Language})
		if detailErr != nil {
			if ctx.Err() != nil {
				return ScrapeSeason{}, ctx.Err()
			}
		} else {
			detail = fetched
			if cached, ok := b.lookupCachedDetail(seasonID, req.Language); ok {
				airDate = cached.airDate
			}
		}
	}
	return ScrapeSeason{Detail: detail, AirDate: airDate, Episodes: episodes}, nil
}
