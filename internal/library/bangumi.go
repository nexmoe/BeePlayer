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
	"strconv"
	"strings"
	"time"
)

const BangumiID = "bangumi"

type BangumiOptions struct {
	BaseURL string
	Client  *http.Client
}

type Bangumi struct{ api builtinScraperAPI }

func NewBangumi(opts BangumiOptions) (*Bangumi, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, "https://api.bgm.tv", opts.Client)
	if err != nil {
		return nil, err
	}
	return &Bangumi{api}, nil
}

func (*Bangumi) ID() string      { return BangumiID }
func (*Bangumi) Name() string    { return "Bangumi" }
func (*Bangumi) Kinds() []string { return []string{"movie", "series"} }

type bangumiSubject struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	NameCN  string `json:"name_cn"`
	Date    string `json:"date"`
	AirDate string `json:"air_date"`
	Summary string `json:"summary"`
	Image   string `json:"image"`
	Images  struct {
		Large  string `json:"large"`
		Common string `json:"common"`
	} `json:"images"`
	Rating struct {
		Score float64 `json:"score"`
	} `json:"rating"`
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
		PosterURL: firstText(s.Images.Large, firstText(s.Images.Common, s.Image)),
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
	return ScrapeDetail{
		ScrapeCandidate: candidate, Rating: subject.Rating.Score,
		ExternalIDs: map[string]string{BangumiID: id},
	}, nil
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

func (b *Bangumi) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	if req.Season > 1 {
		return nil, nil
	}
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return nil, err
	}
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
				Episode: number, Title: bangumiTitle(ep.Name, ep.NameCN, req.Language),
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
