package library

import (
	"context"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const TVmazeID = "tvmaze"

type TVmazeOptions struct {
	BaseURL string
	Client  *http.Client
}

type tvmazeSeason struct {
	ID           int64       `json:"id"`
	Number       int         `json:"number"`
	Name         string      `json:"name"`
	PremiereDate string      `json:"premiereDate"`
	EndDate      string      `json:"endDate"`
	Image        tvmazeImage `json:"image"`
	Summary      string      `json:"summary"`
}

type TVmaze struct {
	api          builtinScraperAPI
	seasonMu     sync.RWMutex
	seasonsCache map[string][]tvmazeSeason
}

func NewTVmaze(opts TVmazeOptions) (*TVmaze, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, "https://api.tvmaze.com", opts.Client)
	if err != nil {
		return nil, err
	}
	return &TVmaze{api: api, seasonsCache: make(map[string][]tvmazeSeason)}, nil
}

func (*TVmaze) ID() string      { return TVmazeID }
func (*TVmaze) Name() string    { return "TVmaze" }
func (*TVmaze) Kinds() []string { return []string{"series"} }

var htmlTag = regexp.MustCompile(`(?is)<!--.*?-->|</?([a-z][a-z0-9:-]*)(?:\s+(?:[^<>"']|"[^"]*"|'[^']*')*)?\s*/?>`)

func stripHTMLTags(value string) string {
	var text strings.Builder
	start := 0
	for _, tag := range htmlTag.FindAllStringSubmatchIndex(value, -1) {
		text.WriteString(value[start:tag[0]])
		if tag[2] >= 0 {
			switch strings.ToLower(value[tag[2]:tag[3]]) {
			case "p", "br", "div", "li", "dt", "dd", "tr", "td", "th", "hr", "h1", "h2", "h3", "h4", "h5", "h6":
				text.WriteByte(' ')
			}
		}
		start = tag[1]
	}
	text.WriteString(value[start:])
	return strings.Join(strings.Fields(html.UnescapeString(text.String())), " ")
}

type tvmazeImage struct {
	Original string `json:"original"`
	Medium   string `json:"medium"`
}

func (i tvmazeImage) bestURL() string { return firstText(i.Original, i.Medium) }

type tvmazeShow struct {
	ID             int64       `json:"id"`
	Name           string      `json:"name"`
	Status         string      `json:"status"`
	Genres         []string    `json:"genres"`
	Runtime        float64     `json:"runtime"`
	AverageRuntime float64     `json:"averageRuntime"`
	Premiered      string      `json:"premiered"`
	Summary        string      `json:"summary"`
	Image          tvmazeImage `json:"image"`
	Network        *struct {
		Country *struct {
			Code string `json:"code"`
			Name string `json:"name"`
		} `json:"country"`
	} `json:"network"`
	WebChannel *struct {
		Country *struct {
			Code string `json:"code"`
			Name string `json:"name"`
		} `json:"country"`
	} `json:"webChannel"`
	Rating struct {
		Average float64 `json:"average"`
	} `json:"rating"`
	Externals struct {
		IMDb string `json:"imdb"`
		TVDB int64  `json:"thetvdb"`
	} `json:"externals"`
	Embedded struct {
		Cast []struct {
			Person struct {
				Name  string      `json:"name"`
				Image tvmazeImage `json:"image"`
			} `json:"person"`
			Character struct {
				Name string `json:"name"`
			} `json:"character"`
		} `json:"cast"`
	} `json:"_embedded"`
}

func (s tvmazeShow) candidate() ScrapeCandidate {
	return ScrapeCandidate{
		ExternalID: strconv.FormatInt(s.ID, 10), Title: s.Name, Year: metadataYear(s.Premiered),
		Overview: stripHTMLTags(s.Summary), PosterURL: s.Image.bestURL(),
	}
}

func (t *TVmaze) Search(ctx context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	title := strings.TrimSpace(query.Title)
	if title == "" {
		return nil, fs.ErrInvalid
	}
	var result []struct {
		Show tvmazeShow `json:"show"`
	}
	err := t.api.get(ctx, "search/shows", url.Values{"q": {title}}, &result)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	candidates := make([]ScrapeCandidate, 0, len(result))
	for _, entry := range result {
		if entry.Show.ID > 0 {
			candidates = append(candidates, entry.Show.candidate())
		}
	}
	// The search endpoint also matches aliases but returns only the primary
	// title. Verify the first localized hit against the show's own aliases.
	if len(candidates) > 0 && hasCJK(title) && !hasCJK(candidates[0].Title) &&
		query.Year > 0 && candidates[0].Year == query.Year {
		var aliases []struct {
			Name string `json:"name"`
		}
		if err := t.api.get(ctx, "shows/"+candidates[0].ExternalID+"/akas", nil, &aliases); err == nil {
			for _, alias := range aliases {
				if normalizedText(alias.Name, false) == normalizedText(title, false) {
					candidates[0].OriginalTitle = alias.Name
					break
				}
			}
		}
	}
	return candidates, nil
}

type tvmazeImageAsset struct {
	Type        string `json:"type"`
	Main        bool   `json:"main"`
	Resolutions struct {
		Original struct {
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"original"`
	} `json:"resolutions"`
}

func (t *TVmaze) fetchShowBackdrop(ctx context.Context, id string) string {
	var assets []tvmazeImageAsset
	if err := t.api.get(ctx, "shows/"+id+"/images", nil, &assets); err != nil {
		return ""
	}
	var bestURL string
	bestScore := -1
	for _, asset := range assets {
		if !strings.EqualFold(asset.Type, "background") {
			continue
		}
		orig := asset.Resolutions.Original
		raw := strings.TrimSpace(orig.URL)
		if raw == "" {
			continue
		}
		// Prefer wide 16:9 high-resolution main background artwork.
		score := orig.Width
		if orig.Width > 0 && orig.Height > 0 && orig.Width > orig.Height {
			score += 2000
		}
		if asset.Main {
			score += 500
		}
		if score > bestScore {
			bestScore = score
			bestURL = raw
		}
	}
	return bestURL
}

func (t *TVmaze) LookupExternalID(ctx context.Context, kind string, externalIDs map[string]string, _ string) (string, error) {
	if kind != "series" || len(externalIDs) == 0 {
		return "", nil
	}
	lookups := []struct {
		key, param string
	}{
		{"imdb", "imdb"},
		{"tvdb", "thetvdb"},
	}
	for _, entry := range lookups {
		val := strings.TrimSpace(externalIDs[entry.key])
		if val == "" {
			continue
		}
		var show tvmazeShow
		err := t.api.get(ctx, "lookup/shows", url.Values{entry.param: {val}}, &show)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyMetadataResponse) {
			continue
		}
		if err != nil {
			return "", err
		}
		if show.ID > 0 {
			return strconv.FormatInt(show.ID, 10), nil
		}
	}
	return "", nil
}

func (t *TVmaze) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	var show tvmazeShow
	if err := t.api.get(ctx, "shows/"+id, url.Values{"embed": {"cast"}}, &show); err != nil {
		return ScrapeDetail{}, err
	}
	candidate := show.candidate()
	if candidate.ExternalID != id {
		return ScrapeDetail{}, errors.New("TVmaze returned an unexpected show ID")
	}
	ids := map[string]string{TVmazeID: id}
	if show.Externals.IMDb != "" {
		ids["imdb"] = show.Externals.IMDb
	}
	if show.Externals.TVDB > 0 {
		ids["tvdb"] = strconv.FormatInt(show.Externals.TVDB, 10)
	}
	var countries []string
	if show.Network != nil && show.Network.Country != nil {
		if code := firstText(show.Network.Country.Code, show.Network.Country.Name); code != "" {
			countries = append(countries, code)
		}
	} else if show.WebChannel != nil && show.WebChannel.Country != nil {
		if code := firstText(show.WebChannel.Country.Code, show.WebChannel.Country.Name); code != "" {
			countries = append(countries, code)
		}
	}
	runtimeMin := show.AverageRuntime
	if runtimeMin <= 0 {
		runtimeMin = show.Runtime
	}
	var cast []string
	var castMembers []CastMember
	seenCast := make(map[string]bool)
	for _, entry := range show.Embedded.Cast {
		name := strings.TrimSpace(entry.Person.Name)
		if name == "" || seenCast[name] {
			continue
		}
		seenCast[name] = true
		cast = append(cast, name)
		castMembers = append(castMembers, CastMember{
			Name:       name,
			Character:  strings.TrimSpace(entry.Character.Name),
			Role:       "cast",
			ProfileURL: entry.Person.Image.bestURL(),
		})
		if len(cast) >= 16 {
			break
		}
	}
	backdropURL := t.fetchShowBackdrop(ctx, id)
	return ScrapeDetail{
		ScrapeCandidate: candidate,
		Rating:          show.Rating.Average,
		BackdropURL:     backdropURL,
		ExternalIDs:     ids,
		Genres:          show.Genres,
		Status:          strings.TrimSpace(show.Status),
		Countries:       countries,
		RuntimeSec:      max(0, runtimeMin) * 60,
		Cast:            cast,
		CastMembers:     castMembers,
	}, nil
}

func (t *TVmaze) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return nil, err
	}
	rows, _, err := t.episodes(ctx, id, req.Season)
	return rows, err
}

func (t *TVmaze) episodes(ctx context.Context, id string, season int) ([]ScrapeEpisode, map[string]string, error) {
	var result []struct {
		Season  int         `json:"season"`
		Number  int         `json:"number"`
		Name    string      `json:"name"`
		Summary string      `json:"summary"`
		Image   tvmazeImage `json:"image"`
		AirDate string      `json:"airdate"`
		Runtime float64     `json:"runtime"`
	}
	if err := t.api.get(ctx, "shows/"+id+"/episodes", nil, &result); err != nil {
		return nil, nil, err
	}
	var episodes []ScrapeEpisode
	byDate := make(map[string]string)
	for _, ep := range result {
		// Some long-running series restart numbering every January. Keep
		// only unique dates, including when a double bill has one image.
		if ep.Season >= 1900 && ep.AirDate != "" && metadataYear(ep.AirDate) == ep.Season {
			if _, duplicate := byDate[ep.AirDate]; duplicate {
				byDate[ep.AirDate] = ""
			} else {
				byDate[ep.AirDate] = ep.Image.bestURL()
			}
		}
		if ep.Season == season && ep.Number > 0 {
			episodes = append(episodes, ScrapeEpisode{
				Episode: ep.Number, Title: ep.Name, Overview: stripHTMLTags(ep.Summary),
				StillURL: ep.Image.bestURL(), AirDate: ep.AirDate, RuntimeSec: max(0, ep.Runtime) * 60,
			})
		}
	}
	if len(episodes) != 0 {
		byDate = nil
	}
	return episodes, byDate, nil
}

func (t *TVmaze) fetchSeasons(ctx context.Context, id string) ([]tvmazeSeason, error) {
	t.seasonMu.RLock()
	if cached, ok := t.seasonsCache[id]; ok {
		t.seasonMu.RUnlock()
		return cached, nil
	}
	t.seasonMu.RUnlock()
	var seasons []tvmazeSeason
	if err := t.api.get(ctx, "shows/"+id+"/seasons", nil, &seasons); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.seasonMu.Lock()
			if t.seasonsCache == nil {
				t.seasonsCache = make(map[string][]tvmazeSeason)
			}
			t.seasonsCache[id] = nil
			t.seasonMu.Unlock()
			return nil, nil
		}
		return nil, err
	}
	t.seasonMu.Lock()
	if t.seasonsCache == nil {
		t.seasonsCache = make(map[string][]tvmazeSeason)
	}
	t.seasonsCache[id] = seasons
	t.seasonMu.Unlock()
	return seasons, nil
}

func (t *TVmaze) GetSeasonDetail(ctx context.Context, req SeasonRequest) (ScrapeSeason, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeSeason{}, err
	}
	episodes, byDate, err := t.episodes(ctx, id, req.Season)
	if err != nil {
		return ScrapeSeason{}, err
	}
	var detail ScrapeDetail
	var airDate string
	seasons, seasonErr := t.fetchSeasons(ctx, id)
	if seasonErr != nil && ctx.Err() != nil {
		return ScrapeSeason{}, ctx.Err()
	}
	for _, s := range seasons {
		if s.Number != req.Season {
			continue
		}
		airDate = strings.TrimSpace(s.PremiereDate)
		detail = ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{
				ExternalID: id,
				Title:      strings.TrimSpace(s.Name),
				Year:       metadataYear(airDate),
				Overview:   stripHTMLTags(s.Summary),
				PosterURL:  s.Image.bestURL(),
			},
		}
		break
	}
	return ScrapeSeason{Detail: detail, AirDate: airDate, Episodes: episodes, StillsByAirDate: byDate}, nil
}
