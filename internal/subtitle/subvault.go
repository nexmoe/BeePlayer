package subtitle

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const SubVaultID = ":subvault"

var subVaultID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// SubVault publishes an anonymous API for episodic subtitles. The name used
// in links and the request hostname follow its published API reference.
type SubVaultProvider struct {
	base   string
	client *http.Client
}

func NewSubVaultProvider(base string, client *http.Client) *SubVaultProvider {
	if base == "" {
		base = "https://api.gestdown.info"
	}
	return &SubVaultProvider{base: strings.TrimRight(base, "/"), client: client}
}

func (*SubVaultProvider) ID() string                   { return SubVaultID }
func (*SubVaultProvider) Name() string                 { return "SubVault" }
func (*SubVaultProvider) Origin() Origin               { return BuiltinOrigin }
func (*SubVaultProvider) LoggedIn() bool               { return false }
func (*SubVaultProvider) Logout(context.Context) error { return nil }

func (p *SubVaultProvider) Search(ctx context.Context, r SearchRequest) ([]Candidate, error) {
	title := r.query()
	if len([]rune(title)) < 3 || !r.HasSeason || !r.HasEpisode {
		return nil, ErrSourceUnsupported
	}
	var shows struct {
		Shows []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"shows"`
	}
	if err := requestJSON(ctx, p.client, http.MethodGet, p.base+"/shows/search/"+url.PathEscape(title), nil, nil, &shows); err != nil {
		var status *HTTPError
		if errors.As(err, &status) && status.Status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	var matchID string
	for _, show := range shows.Shows {
		if strings.EqualFold(strings.TrimSpace(show.Name), title) && subVaultID.MatchString(show.ID) {
			if matchID != "" && matchID != show.ID {
				return nil, nil
			}
			matchID = show.ID
		}
	}
	if matchID == "" {
		return nil, nil
	}
	languages := providerLanguages(r, func(code string) string {
		switch strings.ToLower(code) {
		case "zh-hans", "zh-cn", "zh-hant", "zh-tw", "zh-hk":
			return "Chinese"
		}
		return LanguageName(code)
	})
	if languages == "" {
		languages = "English"
	}
	var candidates []Candidate
	for _, language := range strings.Split(languages, ",") {
		endpoint := p.base + "/subtitles/get/" + matchID + "/" + strconv.Itoa(r.Season) + "/" + strconv.Itoa(r.Episode) + "/" + url.PathEscape(language)
		var result struct {
			Episode struct {
				Show   string `json:"show"`
				Season *int   `json:"season"`
				Number *int   `json:"number"`
			} `json:"episode"`
			Subtitles []struct {
				ID              string `json:"subtitleId"`
				Version         string `json:"version"`
				Language        string `json:"language"`
				Downloads       int    `json:"downloadCount"`
				Completed       bool   `json:"completed"`
				HearingImpaired *bool  `json:"hearingImpaired"`
			} `json:"matchingSubtitles"`
		}
		if err := requestJSON(ctx, p.client, http.MethodGet, endpoint, nil, nil, &result); err != nil {
			var status *HTTPError
			if errors.As(err, &status) && status.Status == http.StatusNotFound {
				continue
			}
			return candidates, err
		}
		for _, row := range result.Subtitles {
			if !row.Completed || !subVaultID.MatchString(row.ID) {
				continue
			}
			name := row.Version
			if name == "" {
				name = title
			}
			c := Candidate{ProviderID: p.ID(), ID: row.ID, Name: name, Title: result.Episode.Show,
				Release: row.Version, Language: subSourceLanguageTag(row.Language), Downloads: row.Downloads}
			if row.HearingImpaired != nil {
				c.HearingImpaired, c.HearingImpairedKnown = *row.HearingImpaired, true
			}
			setSubtitleEpisode(&c, result.Episode.Season, result.Episode.Number)
			candidates = append(candidates, c)
		}
	}
	return candidates, nil
}

func (p *SubVaultProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	if !subVaultID.MatchString(c.ID) {
		return nil, errors.New("invalid SubVault subtitle ID")
	}
	return downloadFiles(ctx, p.client, p.base, []RemoteFile{{Name: c.Name + ".srt", URL: "/subtitles/download/" + c.ID}}, 0)
}
