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
)

const TVmazeID = "tvmaze"

type TVmazeOptions struct {
	BaseURL string
	Client  *http.Client
}

type TVmaze struct{ api builtinScraperAPI }

func NewTVmaze(opts TVmazeOptions) (*TVmaze, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, "https://api.tvmaze.com", opts.Client)
	if err != nil {
		return nil, err
	}
	return &TVmaze{api}, nil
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
	ID        int64       `json:"id"`
	Name      string      `json:"name"`
	Premiered string      `json:"premiered"`
	Summary   string      `json:"summary"`
	Image     tvmazeImage `json:"image"`
	Rating    struct {
		Average float64 `json:"average"`
	} `json:"rating"`
	Externals struct {
		IMDb string `json:"imdb"`
		TVDB int64  `json:"thetvdb"`
	} `json:"externals"`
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
	return candidates, nil
}

func (t *TVmaze) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	var show tvmazeShow
	if err := t.api.get(ctx, "shows/"+id, nil, &show); err != nil {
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
	return ScrapeDetail{ScrapeCandidate: candidate, Rating: show.Rating.Average, ExternalIDs: ids}, nil
}

func (t *TVmaze) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return nil, err
	}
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
		return nil, err
	}
	var episodes []ScrapeEpisode
	for _, ep := range result {
		if ep.Season == req.Season && ep.Number > 0 {
			episodes = append(episodes, ScrapeEpisode{
				Episode: ep.Number, Title: ep.Name, Overview: stripHTMLTags(ep.Summary),
				StillURL: ep.Image.bestURL(), AirDate: ep.AirDate, RuntimeSec: max(0, ep.Runtime) * 60,
			})
		}
	}
	return episodes, nil
}
