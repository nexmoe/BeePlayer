package library

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DoubanID             = "douban"
	defaultDoubanBaseURL = "https://m.douban.com/rexxar"
	doubanUserAgent      = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148"
	doubanReferer        = "https://m.douban.com/movie/"
)

type DoubanOptions struct {
	BaseURL     string
	APIKey      string
	Client      *http.Client
	MinInterval time.Duration
}

type Douban struct {
	base        *url.URL
	apiKey      string
	client      *http.Client
	minInterval time.Duration
}

func NewDouban(opts DoubanOptions) (*Douban, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, defaultDoubanBaseURL, opts.Client)
	if err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(opts.APIKey)
	minInterval := opts.MinInterval
	if minInterval <= 0 {
		minInterval = time.Second
	}
	return &Douban{
		base:        api.base,
		apiKey:      apiKey,
		client:      api.client,
		minInterval: minInterval,
	}, nil
}

func (*Douban) ID() string                         { return DoubanID }
func (*Douban) Name() string                       { return "Douban" }
func (*Douban) Kinds() []string                    { return []string{"movie", "series"} }
func (d *Douban) rateLimitInterval() time.Duration { return d.minInterval }

func (d *Douban) get(ctx context.Context, route string, query url.Values, result any) error {
	if query == nil {
		query = make(url.Values)
	}
	if d.apiKey != "" && query.Get("apiKey") == "" && query.Get("apikey") == "" {
		query.Set("apiKey", d.apiKey)
	}
	u := d.base.JoinPath(route)
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fs.ErrInvalid
	}
	req.Header.Set("User-Agent", doubanUserAgent)
	req.Header.Set("Referer", doubanReferer)
	req.Header.Set("Accept", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return errors.New("Douban HTTP request failed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fs.ErrNotExist
	case http.StatusNoContent:
		return errEmptyMetadataResponse
	case http.StatusOK:
	default:
		return scraperHTTPStatus(resp.StatusCode)
	}
	const maxResult = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResult+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Douban response could not be read")
	}
	if len(data) > maxResult {
		return errors.New("Douban response exceeds size limit")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return errEmptyMetadataResponse
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New("invalid Douban API response")
	}
	return nil
}

type doubanPic struct {
	Large  string `json:"large"`
	Normal string `json:"normal"`
}

func (p doubanPic) bestURL() string {
	return firstText(strings.TrimSpace(p.Large), strings.TrimSpace(p.Normal))
}

type doubanRating struct {
	Value float64 `json:"value"`
	Count int     `json:"count"`
	Max   float64 `json:"max"`
}

type doubanPerson struct {
	Name            string    `json:"name"`
	Avatar          doubanPic `json:"avatar"`
	Character       string    `json:"character"`
	SimpleCharacter string    `json:"simple_character"`
	Category        string    `json:"category"`
	Roles           []string  `json:"roles"`
}

func doubanPortraitURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	lower := strings.ToLower(u)
	if strings.Contains(lower, "personage-default") || strings.Contains(lower, "celebrity-default") {
		return ""
	}
	return u
}

func isGenericDoubanRole(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "演员", "配音", "导演", "编剧", "原著作者", "制片人", "自己", "饰演",
		"actor", "actress", "voice", "director", "writer", "self",
		"演员 actor", "配音 voice", "导演 director":
		return true
	}
	return false
}

func cleanDoubanCharacter(raw string) string {
	s := strings.TrimSpace(raw)
	if isGenericDoubanRole(s) {
		return ""
	}
	// Strip parenthetical role descriptions like "配音 Voice (配 阿斯塔)" or "演员 Actor (饰 安迪)".
	if open := strings.IndexByte(s, '('); open >= 0 {
		if close := strings.LastIndexByte(s, ')'); close > open {
			inner := strings.TrimSpace(s[open+1 : close])
			if inner != "" {
				s = inner
			}
		}
	}
	if isGenericDoubanRole(s) {
		return ""
	}
	for _, prefix := range []string{"饰演 ", "饰演", "配音 ", "饰 ", "配 ", "饰", "配"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			rest = strings.TrimSpace(rest)
			if rest != "" {
				s = rest
				break
			}
		}
	}
	if isGenericDoubanRole(s) {
		return ""
	}
	return s
}

type doubanPhotoSize struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type doubanPhoto struct {
	Image struct {
		Large  doubanPhotoSize `json:"large"`
		Normal doubanPhotoSize `json:"normal"`
	} `json:"image"`
}

type doubanCover struct {
	doubanPhoto
	URL string
}

func (c *doubanCover) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var raw string
		if err := json.Unmarshal(trimmed, &raw); err == nil {
			c.URL = strings.TrimSpace(raw)
		}
		return nil
	}
	if trimmed[0] != '{' {
		return nil
	}
	return json.Unmarshal(trimmed, &c.doubanPhoto)
}

type doubanVendor struct {
	URI string `json:"uri"`
}

type doubanSubject struct {
	ID            string         `json:"id"`
	Type          string         `json:"type"`
	Title         string         `json:"title"`
	OriginalTitle string         `json:"original_title"`
	Year          string         `json:"year"`
	PubDate       []string       `json:"pubdate"`
	Intro         string         `json:"intro"`
	CardSubtitle  string         `json:"card_subtitle"`
	Cover         doubanCover    `json:"cover"`
	CoverURL      string         `json:"cover_url"`
	Pic           doubanPic      `json:"pic"`
	Rating        doubanRating   `json:"rating"`
	Genres        []string       `json:"genres"`
	Countries     []string       `json:"countries"`
	Durations     []string       `json:"durations"`
	Directors     []doubanPerson `json:"directors"`
	Actors        []doubanPerson `json:"actors"`
	Vendors       []doubanVendor `json:"vendors"`
	IMDb          string         `json:"imdb"`
	IMDbID        string         `json:"imdb_id"`
}

func (s doubanSubject) posterURL() string {
	return cmp.Or(strings.TrimSpace(s.Cover.Image.Large.URL), strings.TrimSpace(s.Cover.Image.Normal.URL),
		s.Pic.bestURL(), strings.TrimSpace(s.CoverURL), strings.TrimSpace(s.Cover.URL))
}

func (s doubanSubject) parsedYear() int {
	if y := metadataYear(strings.TrimSpace(s.Year)); y > 0 {
		return y
	}
	for _, pub := range s.PubDate {
		if y := metadataYear(strings.TrimSpace(pub)); y > 0 {
			return y
		}
	}
	if m := doubanYearPattern.FindString(s.CardSubtitle); m != "" {
		if y, err := strconv.Atoi(m); err == nil {
			return y
		}
	}
	return 0
}

func (s doubanSubject) candidate() ScrapeCandidate {
	return ScrapeCandidate{
		ExternalID:    strings.TrimSpace(s.ID),
		Title:         strings.TrimSpace(s.Title),
		OriginalTitle: strings.TrimSpace(s.OriginalTitle),
		Year:          s.parsedYear(),
		Overview:      firstText(strings.TrimSpace(s.Intro), strings.TrimSpace(s.CardSubtitle)),
		PosterURL:     s.posterURL(),
	}
}

type doubanSearchItem struct {
	Layout     string          `json:"layout"`
	TargetType string          `json:"target_type"`
	TypeName   string          `json:"type_name"`
	Target     json.RawMessage `json:"target"`
}

type doubanSearchResponse struct {
	Items    []doubanSearchItem `json:"items"`
	Subjects json.RawMessage    `json:"subjects"`
}

func doubanMatchesKind(kind, targetType string) bool {
	tt := strings.ToLower(strings.TrimSpace(targetType))
	if tt == "" {
		return true
	}
	switch kind {
	case "movie":
		return tt == "movie" || tt == "film"
	case "series":
		return tt == "tv" || tt == "series" || tt == "movie"
	default:
		return tt == "movie" || tt == "tv" || tt == "series"
	}
}

func (d *Douban) Search(ctx context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	title := strings.TrimSpace(query.Title)
	if title == "" {
		return nil, fs.ErrInvalid
	}
	params := url.Values{
		"q":     {title},
		"start": {"0"},
		"count": {"15"},
	}
	var resp doubanSearchResponse
	err := d.get(ctx, "api/v2/search/weixin", params, &resp)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyMetadataResponse) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return extractDoubanCandidates(resp, query.Kind), nil
}

func extractDoubanCandidates(resp doubanSearchResponse, kind string) []ScrapeCandidate {
	var matched, fallback []ScrapeCandidate
	seen := make(map[string]bool)
	appendCandidate := func(sub doubanSubject, targetType string) {
		id, err := metadataID(strings.TrimSpace(sub.ID))
		if err != nil || seen[id] {
			return
		}
		seen[id] = true
		sub.ID = id
		cand := sub.candidate()
		if cand.Title == "" {
			return
		}
		tt := firstText(targetType, sub.Type)
		// Skip non-video items like books or music.
		switch strings.ToLower(strings.TrimSpace(tt)) {
		case "", "movie", "tv", "series", "film":
		default:
			return
		}
		if doubanMatchesKind(kind, tt) {
			matched = append(matched, cand)
		} else {
			fallback = append(fallback, cand)
		}
	}
	appendItem := func(item doubanSearchItem) {
		if layout := strings.ToLower(strings.TrimSpace(item.Layout)); layout != "" && layout != "subject" {
			return
		}
		if tt := strings.ToLower(strings.TrimSpace(item.TargetType)); tt != "" {
			switch tt {
			case "movie", "tv", "series", "film":
			default:
				return
			}
		}
		if len(bytes.TrimSpace(item.Target)) == 0 {
			return
		}
		var sub doubanSubject
		if err := json.Unmarshal(item.Target, &sub); err != nil {
			return
		}
		appendCandidate(sub, item.TargetType)
	}
	for _, item := range resp.Items {
		appendItem(item)
	}
	if raw := bytes.TrimSpace(resp.Subjects); len(raw) > 0 {
		switch raw[0] {
		case '[':
			var subs []doubanSubject
			if err := json.Unmarshal(raw, &subs); err == nil {
				for _, sub := range subs {
					appendCandidate(sub, sub.Type)
				}
			}
		case '{':
			var wrapper struct {
				Items []doubanSearchItem `json:"items"`
			}
			if err := json.Unmarshal(raw, &wrapper); err == nil {
				for _, item := range wrapper.Items {
					appendItem(item)
				}
			}
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return fallback
}

var (
	doubanIMDbPattern     = regexp.MustCompile(`(?i)^tt\d+$`)
	doubanDurationPattern = regexp.MustCompile(`(\d+)\s*(?:分钟|分|min|m)`)
	doubanYearPattern     = regexp.MustCompile(`\b(19|20)\d{2}\b`)
	doubanBilibiliSeason  = regexp.MustCompile(`(?i)^bilibili://pgc/season/([1-9][0-9]{0,14})(?:[?#]|$)`)
)

func (d *Douban) LookupExternalID(ctx context.Context, kind string, externalIDs map[string]string, _ string) (string, error) {
	if len(externalIDs) == 0 {
		return "", nil
	}
	if raw := strings.TrimSpace(externalIDs[DoubanID]); raw != "" {
		if id, err := metadataID(raw); err == nil {
			return id, nil
		}
	}
	imdbID := strings.TrimSpace(externalIDs["imdb"])
	if !doubanIMDbPattern.MatchString(imdbID) {
		return "", nil
	}
	// Try direct IMDb lookup endpoint on custom mirrors (m.douban.com/rexxar
	// does not serve /api/v2/movie/imdb/{id} and resolves IMDb IDs via Search).
	if !strings.EqualFold(d.base.Hostname(), "m.douban.com") {
		var direct struct {
			ID      string `json:"id"`
			Subject struct {
				ID string `json:"id"`
			} `json:"subject"`
		}
		if err := d.get(ctx, "api/v2/movie/imdb/"+imdbID, nil, &direct); err == nil {
			if id, err := metadataID(firstText(strings.TrimSpace(direct.ID), strings.TrimSpace(direct.Subject.ID))); err == nil {
				return id, nil
			}
		} else if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}

	// Search resolves IMDb IDs directly on both Rexxar and Frodo mirrors.
	candidates, err := d.Search(ctx, ScrapeQuery{Kind: kind, Title: imdbID})
	if err != nil {
		return "", err
	}
	if len(candidates) > 0 {
		return candidates[0].ExternalID, nil
	}
	return "", nil
}

func (d *Douban) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	routes := []string{"api/v2/movie/" + id, "api/v2/tv/" + id}
	if req.Kind == "series" {
		routes = []string{"api/v2/tv/" + id, "api/v2/movie/" + id}
	}
	var subject doubanSubject
	var subjectRoute string
	for _, route := range routes {
		err = d.get(ctx, route, nil, &subject)
		if err == nil {
			subjectRoute = route
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return ScrapeDetail{}, err
		}
	}
	if err != nil {
		return ScrapeDetail{}, err
	}
	if strings.TrimSpace(subject.ID) == "" {
		subject.ID = id
	}
	cand := subject.candidate()
	if cand.ExternalID != id {
		return ScrapeDetail{}, fmt.Errorf("Douban returned an unexpected subject ID %q", cand.ExternalID)
	}

	ids := map[string]string{DoubanID: id}
	if imdb := firstText(strings.TrimSpace(subject.IMDb), strings.TrimSpace(subject.IMDbID)); doubanIMDbPattern.MatchString(imdb) {
		ids["imdb"] = imdb
	}
	for _, vendor := range subject.Vendors {
		if season := doubanBilibiliSeason.FindStringSubmatch(strings.TrimSpace(vendor.URI)); season != nil {
			ids["bilibili-pgc"] = season[1]
			break
		}
	}

	var directors []string
	seenDir := make(map[string]bool)
	for _, dir := range subject.Directors {
		name := strings.TrimSpace(dir.Name)
		if name == "" || seenDir[name] {
			continue
		}
		seenDir[name] = true
		directors = append(directors, name)
	}

	var cast []string
	var castMembers []CastMember
	seenCast := make(map[string]bool)
	for _, actor := range subject.Actors {
		name := strings.TrimSpace(actor.Name)
		if name == "" || seenCast[name] {
			continue
		}
		seenCast[name] = true
		cast = append(cast, name)
		castMembers = append(castMembers, CastMember{
			Name:       name,
			Character:  cleanDoubanCharacter(firstText(actor.SimpleCharacter, actor.Character)),
			Role:       "cast",
			ProfileURL: doubanPortraitURL(actor.Avatar.bestURL()),
		})
		if len(castMembers) >= 20 {
			break
		}
	}

	// Fetch widescreen stills and celebrity portraits concurrently. Douban's
	// main /api/v2/{tv,movie}/{id} endpoint omits actor avatars & characters,
	// which live under /{id}/celebrities (or /{id}/credits).
	var (
		backdrop    string
		stills      []string
		celebDirs   []doubanPerson
		celebActors []doubanPerson
		needCelebs  = !hasCastPortrait(castMembers) && (len(subject.Actors) > 0 || len(subject.Directors) > 0)
		auxWG       sync.WaitGroup
	)
	auxWG.Add(1)
	go func() {
		defer auxWG.Done()
		backdrop, stills = d.photos(ctx, subjectRoute)
	}()
	if needCelebs {
		auxWG.Add(1)
		go func() {
			defer auxWG.Done()
			celebDirs, celebActors = d.celebrities(ctx, subjectRoute)
		}()
	}
	auxWG.Wait()

	if len(celebActors) > 0 || len(celebDirs) > 0 {
		richCast, richDirs, richCastNames := buildDoubanCredits(celebDirs, celebActors)
		if len(richCast) > 0 {
			castMembers = mergeLibraryCastMembers(richCast, castMembers)
		}
		if len(richDirs) > 0 {
			for _, name := range richDirs {
				if !seenDir[name] {
					seenDir[name] = true
					directors = append(directors, name)
				}
			}
		}
		if len(richCastNames) > 0 && len(cast) == 0 {
			cast = richCastNames
		}
	}

	var rating float64
	var ratings []MediaRating
	if subject.Rating.Value > 0 {
		scale := subject.Rating.Max
		if scale <= 0 {
			scale = 10
		}
		val := subject.Rating.Value
		if scale != 10 && scale > 0 {
			val = (val / scale) * 10
		}
		if val > 0 && val <= 10 {
			rating = val
			ratings = append(ratings, MediaRating{
				Source: DoubanID,
				Value:  val,
				Scale:  10,
				Votes:  max(0, subject.Rating.Count),
			})
		}
	}

	return ScrapeDetail{
		ScrapeCandidate: cand,
		BackdropURL:     backdrop,
		StillURLs:       stills,
		Rating:          rating,
		Ratings:         ratings,
		ExternalIDs:     ids,
		Genres:          compactStrings(subject.Genres),
		Countries:       compactStrings(subject.Countries),
		RuntimeSec:      parseDoubanRuntimeSec(subject.Durations),
		Directors:       directors,
		Cast:            cast,
		CastMembers:     castMembers,
	}, nil
}

func (d *Douban) celebrities(ctx context.Context, subjectRoute string) (directors, actors []doubanPerson) {
	var resp struct {
		Directors []doubanPerson `json:"directors"`
		Actors    []doubanPerson `json:"actors"`
	}
	if err := d.get(ctx, subjectRoute+"/celebrities", nil, &resp); err == nil && (len(resp.Actors) > 0 || len(resp.Directors) > 0) {
		return resp.Directors, resp.Actors
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	var credits struct {
		Items []doubanPerson `json:"items"`
	}
	if err := d.get(ctx, subjectRoute+"/credits", nil, &credits); err != nil {
		return nil, nil
	}
	for _, p := range credits.Items {
		cat := strings.TrimSpace(p.Category)
		if cat == "导演" || strings.EqualFold(cat, "director") {
			directors = append(directors, p)
		} else if cat == "演员" || cat == "配音" || strings.EqualFold(cat, "actor") || strings.EqualFold(cat, "cast") {
			actors = append(actors, p)
		}
	}
	return directors, actors
}

func buildDoubanCredits(celebDirs, celebActors []doubanPerson) (castMembers []CastMember, directors []string, castNames []string) {
	const (
		maxDoubanCast      = 20
		maxDoubanDirectors = 4
	)
	seen := make(map[string]bool)
	for _, actor := range celebActors {
		name := strings.TrimSpace(actor.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		castNames = append(castNames, name)
		castMembers = append(castMembers, CastMember{
			Name:       name,
			Character:  cleanDoubanCharacter(firstText(actor.SimpleCharacter, actor.Character)),
			Role:       "cast",
			ProfileURL: doubanPortraitURL(actor.Avatar.bestURL()),
		})
		if len(castMembers) >= maxDoubanCast {
			break
		}
	}
	seenDir := make(map[string]bool)
	dirAdded := 0
	for _, dir := range celebDirs {
		name := strings.TrimSpace(dir.Name)
		if name == "" || seenDir[name] {
			continue
		}
		seenDir[name] = true
		directors = append(directors, name)
		if !seen[name] && dirAdded < maxDoubanDirectors {
			seen[name] = true
			dirAdded++
			castMembers = append(castMembers, CastMember{
				Name:       name,
				Role:       "director",
				ProfileURL: doubanPortraitURL(dir.Avatar.bestURL()),
			})
		}
	}
	return castMembers, directors, castNames
}

func (d *Douban) photos(ctx context.Context, subjectRoute string) (string, []string) {
	var response struct {
		Photos []doubanPhoto `json:"photos"`
	}
	if err := d.get(ctx, subjectRoute+"/photos", url.Values{"start": {"0"}, "count": {"20"}}, &response); err != nil {
		return "", nil
	}

	var stills []string
	const widescreenRatio = 16.0 / 9
	var bestURL string
	var bestArea float64
	var bestWidescreen bool
	for _, photo := range response.Photos {
		for _, size := range []doubanPhotoSize{photo.Image.Large, photo.Image.Normal} {
			imageURL := strings.TrimSpace(size.URL)
			if imageURL == "" || size.Height <= 0 || size.Width <= size.Height {
				continue
			}
			stills = append(stills, imageURL)
			ratio := float64(size.Width) / float64(size.Height)
			widescreen := math.Abs(ratio/widescreenRatio-1) <= 0.10
			area := float64(size.Width) * float64(size.Height)
			if (widescreen && !bestWidescreen) || (widescreen == bestWidescreen && area > bestArea) {
				bestURL, bestArea, bestWidescreen = imageURL, area, widescreen
			}
			break
		}
	}
	return bestURL, compactStrings(stills)
}

func (*Douban) GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error) {
	return nil, nil
}

func parseDoubanRuntimeSec(durations []string) float64 {
	for _, raw := range durations {
		if m := doubanDurationPattern.FindStringSubmatch(raw); len(m) == 2 {
			if mins, err := strconv.Atoi(m[1]); err == nil && mins > 0 {
				return float64(mins * 60)
			}
		}
	}
	return 0
}

func compactStrings(values []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
