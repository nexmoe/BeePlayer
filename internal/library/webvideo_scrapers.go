package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const (
	youtubeBaseURL    = "https://www.youtube.com"
	bilibiliBaseURL   = "https://api.bilibili.com"
	bilibiliReferer   = "https://www.bilibili.com/"
	bilibiliUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

type WebVideoScraperOptions struct {
	BaseURL string
	Client  *http.Client
}

type webVideoAPI struct {
	base   *url.URL
	client *http.Client
}

func newWebVideoAPI(opts WebVideoScraperOptions, fallback string) (webVideoAPI, error) {
	base, err := metadataURL(firstText(opts.BaseURL, fallback))
	if err != nil {
		return webVideoAPI{}, err
	}
	client := opts.Client
	if client == nil {
		client = netutil.NewClient(20 * time.Second)
	}
	copy := *client
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.User != nil || req.URL.Scheme != base.Scheme || !strings.EqualFold(req.URL.Host, base.Host) {
			return fs.ErrPermission
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	return webVideoAPI{base, &copy}, nil
}

func (webVideoAPI) Kinds() []string { return []string{"video"} }
func (webVideoAPI) Search(context.Context, ScrapeQuery) ([]ScrapeCandidate, error) {
	return nil, nil
}
func (webVideoAPI) GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error) {
	return nil, fs.ErrInvalid
}

func (api webVideoAPI) get(ctx context.Context, route string, query url.Values, referer string, result any) error {
	u := api.base.JoinPath(route)
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if referer != "" {
		req.Header.Set("Referer", referer)
		req.Header.Set("User-Agent", bilibiliUserAgent)
	}
	resp, err := api.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fs.ErrNotExist
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("web video HTTP status %d", resp.StatusCode)
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("web video response exceeds size limit")
	}
	return json.Unmarshal(data, result)
}

type YouTubeScraper struct{ webVideoAPI }

func NewYouTubeScraper(opts WebVideoScraperOptions) (*YouTubeScraper, error) {
	api, err := newWebVideoAPI(opts, youtubeBaseURL)
	if err != nil {
		return nil, err
	}
	return &YouTubeScraper{api}, nil
}

func (*YouTubeScraper) ID() string   { return YouTubeID }
func (*YouTubeScraper) Name() string { return "YouTube" }
func (*YouTubeScraper) acceptsExternalID(id string) bool {
	return youtubeVideoID.MatchString(id)
}

func (s *YouTubeScraper) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	watchURL := canonicalWebVideoURL(YouTubeID, req.ExternalID)
	if req.Kind != "video" || watchURL == "" {
		return ScrapeDetail{}, fs.ErrInvalid
	}
	var result struct {
		Title     string `json:"title"`
		Author    string `json:"author_name"`
		Thumbnail string `json:"thumbnail_url"`
	}
	if err := s.get(ctx, "oembed", url.Values{"url": {watchURL}, "format": {"json"}}, "", &result); err != nil {
		return ScrapeDetail{}, err
	}
	if strings.TrimSpace(result.Title) == "" {
		return ScrapeDetail{}, errors.New("YouTube response is missing a video title")
	}
	art := firstText(webThumbnailURL(result.Thumbnail), "https://i.ytimg.com/vi/"+req.ExternalID+"/hqdefault.jpg")
	return ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{ExternalID: req.ExternalID, Title: html.UnescapeString(result.Title), PosterURL: art},
		Creator:         html.UnescapeString(result.Author), Platform: YouTubeID, BackdropURL: art, ExternalIDs: map[string]string{YouTubeID: req.ExternalID},
	}, nil
}

type BilibiliScraper struct{ webVideoAPI }

func NewBilibiliScraper(opts WebVideoScraperOptions) (*BilibiliScraper, error) {
	api, err := newWebVideoAPI(opts, bilibiliBaseURL)
	if err != nil {
		return nil, err
	}
	return &BilibiliScraper{api}, nil
}

func (*BilibiliScraper) ID() string   { return BilibiliID }
func (*BilibiliScraper) Name() string { return "Bilibili" }
func (*BilibiliScraper) acceptsExternalID(id string) bool {
	return bilibiliVideoID.MatchString(id)
}

func (s *BilibiliScraper) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	if req.Kind != "video" || !bilibiliVideoID.MatchString(req.ExternalID) {
		return ScrapeDetail{}, fs.ErrInvalid
	}
	var result struct {
		Code int `json:"code"`
		Data struct {
			Title   string `json:"title"`
			Desc    string `json:"desc"`
			Pic     string `json:"pic"`
			PubDate int64  `json:"pubdate"`
			Owner   struct {
				Name string `json:"name"`
			} `json:"owner"`
		} `json:"data"`
	}
	if err := s.get(ctx, "x/web-interface/view", url.Values{"bvid": {req.ExternalID}}, bilibiliReferer, &result); err != nil {
		return ScrapeDetail{}, err
	}
	if result.Code != 0 {
		return ScrapeDetail{}, fmt.Errorf("Bilibili view API code %d", result.Code)
	}
	data := result.Data
	if strings.TrimSpace(data.Title) == "" {
		return ScrapeDetail{}, errors.New("Bilibili response is missing a video title")
	}
	year := 0
	if data.PubDate > 0 {
		year = time.Unix(data.PubDate, 0).In(time.FixedZone("CST", 8*60*60)).Year()
	}
	art := webThumbnailURL(data.Pic)
	if u, err := url.Parse(art); err == nil && u.Scheme == "http" {
		u.Scheme = "https"
		art = u.String()
	}
	return ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{ExternalID: req.ExternalID, Title: html.UnescapeString(data.Title), Overview: html.UnescapeString(data.Desc), Year: year, PosterURL: art},
		Creator:         html.UnescapeString(data.Owner.Name), Platform: BilibiliID, BackdropURL: art, ExternalIDs: map[string]string{BilibiliID: req.ExternalID},
	}, nil
}

func webThumbnailURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.Fragment = ""
	return u.String()
}
