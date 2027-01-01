package subtitle

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const SubF2MID = ":subf2m"

var (
	subF2MTitlePath    = regexp.MustCompile(`^/subtitles/[a-z0-9-]+$`)
	subF2MEntryPath    = regexp.MustCompile(`^/subtitles/[a-z0-9-]+/[a-z0-9-]+/[0-9]+$`)
	subF2MYearSuffix   = regexp.MustCompile(`\s+\((\d{4})\)$`)
	subF2MSeasonSuffix = regexp.MustCompile(`(?i)\s+(?:-\s+([a-z]+|\d+)\s+(?:season|series)|\(?season\s+(\d+)\)?)$`)
	subF2MRange        = regexp.MustCompile(`(?i)e\(?(\d{1,4})[ ]*-[ ]*e?(\d{1,4})`)
)

var subF2MOrdinalSeasons = []string{
	"special", "first", "second", "third", "fourth", "fifth", "sixth",
	"seventh", "eighth", "ninth", "tenth", "eleventh", "twelfth",
	"thirteenth", "fourteenth", "fifteenth", "sixteenth", "seventeenth",
	"eighteenth", "nineteenth", "twentieth",
}

// SubF2MProvider uses the site's public title search, language listing and
// advertised download link. Catalog requests stay on the configured origin.
// Downloads can also redirect to the site's published ZIP file host.
type SubF2MProvider struct {
	base   string
	client *http.Client
}

func NewSubF2MProvider(base string, client *http.Client) *SubF2MProvider {
	if base == "" {
		base = "https://subf2m.co"
	}
	return &SubF2MProvider{base: strings.TrimRight(base, "/"), client: client}
}

func (*SubF2MProvider) ID() string                   { return SubF2MID }
func (*SubF2MProvider) Name() string                 { return "SubF2M" }
func (*SubF2MProvider) Origin() Origin               { return BuiltinOrigin }
func (*SubF2MProvider) LoggedIn() bool               { return false }
func (*SubF2MProvider) Logout(context.Context) error { return nil }

type subF2MTitle struct {
	link, name   string
	year, season int
	hasSeason    bool
}

func (p *SubF2MProvider) Search(ctx context.Context, request SearchRequest) ([]Candidate, error) {
	title := cmp.Or(strings.TrimSpace(request.Title), request.query())
	slugs := subF2MSearchLanguages(request)
	if title == "" || len(slugs) == 0 {
		return nil, ErrSourceUnsupported
	}
	params := url.Values{"query": {title}, "l": {""}}
	doc, err := p.page(ctx, "/subtitles/searchbytitle?"+params.Encode())
	if err != nil {
		return nil, err
	}
	titles := subF2MSearchResults(doc, title, request)
	seen := map[string]bool{}
	var candidates []Candidate
	for _, result := range titles[:min(len(titles), 2)] {
		for _, slug := range slugs[:min(len(slugs), 2)] {
			link := result.link
			if slug != "" {
				link += "/" + slug
			}
			doc, err := p.page(ctx, link)
			if err != nil {
				var failure *HTTPError
				if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
					continue
				}
				return nil, err
			}
			for _, candidate := range subF2MCandidates(doc, result, request) {
				if !seen[candidate.ID] {
					seen[candidate.ID] = true
					candidates = append(candidates, candidate)
				}
				if len(candidates) >= 40 {
					return candidates, nil
				}
			}
		}
		if len(candidates) > 0 {
			break
		}
	}
	return candidates, nil
}

func (p *SubF2MProvider) Download(ctx context.Context, candidate Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, candidate); err != nil {
		return nil, err
	}
	if !subF2MEntryPath.MatchString(candidate.ID) {
		return nil, errors.New("invalid SubF2M subtitle")
	}
	doc, err := p.page(ctx, candidate.ID)
	if err != nil {
		return nil, err
	}
	anchor := subF2MFind(doc, func(node *html.Node) bool {
		return node.Data == "a" && subF2MAttr(node, "id") == "downloadButton"
	})
	if anchor == nil {
		return nil, errors.New("SubF2M download link unavailable")
	}
	link := subF2MAttr(anchor, "href")
	u, err := url.Parse(link)
	if err != nil || (!strings.HasPrefix(u.Path, "/subtitles/") ||
		(u.Path != candidate.ID+"/download" && !strings.EqualFold(path.Ext(u.Path), ".zip"))) {
		return nil, errors.New("SubF2M did not offer a ZIP subtitle download")
	}
	payload, err := p.get(ctx, link, "application/zip, application/octet-stream, */*", true)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(payload, []byte("PK\x03\x04")) {
		return nil, errors.New("SubF2M did not return a ZIP subtitle")
	}
	name := path.Base(u.Path)
	if !strings.EqualFold(path.Ext(name), ".zip") {
		name = path.Base(candidate.ID) + ".zip"
	}
	return []DownloadedFile{{Name: name, Data: payload}}, nil
}

func (p *SubF2MProvider) page(ctx context.Context, link string) (*html.Node, error) {
	payload, err := p.get(ctx, link, "text/html", false)
	if err != nil {
		return nil, err
	}
	return html.Parse(bytes.NewReader(payload))
}

func (p *SubF2MProvider) get(ctx context.Context, link, accept string, download bool) ([]byte, error) {
	base, err := url.Parse(p.base)
	if err != nil || !validHTTPURL(base) {
		return nil, errors.New("invalid SubF2M origin")
	}
	target, err := base.Parse(link)
	sameOrigin := func(u *url.URL) bool {
		return validHTTPURL(u) && u.Scheme == base.Scheme && strings.EqualFold(u.Host, base.Host)
	}
	isPublishedZIP := func(u *url.URL) bool {
		return download && strings.EqualFold(base.Host, "subf2m.co") && u.Scheme == "https" &&
			strings.EqualFold(u.Host, "isubcdn.com") && u.User == nil &&
			strings.HasPrefix(u.Path, "/subtitles/") && strings.EqualFold(path.Ext(u.Path), ".zip")
	}
	if err != nil || !sameOrigin(target) {
		return nil, errors.New("SubF2M link points outside its configured origin")
	}
	client := *clientOrDefault(p.client)
	redirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || (!sameOrigin(req.URL) && !isPublishedZIP(req.URL)) {
			return errors.New("invalid SubF2M redirect")
		}
		if redirect != nil {
			return redirect(req, via)
		}
		return nil
	}
	data, err := requestBytes(ctx, &client, http.MethodGet, target.String(), nil, http.Header{
		"Accept": {accept}, "User-Agent": {"BeePlayer/1.0"},
	})
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		return nil, requestErr.Err
	}
	return data, err
}

func subF2MSearchResults(doc *html.Node, title string, request SearchRequest) []subF2MTitle {
	var results []subF2MTitle
	seen := map[string]bool{}
	for n := range subF2MWalk(doc) {
		if n.Data != "a" || n.Parent == nil || !subF2MClass(n.Parent, "title") {
			continue
		}
		link := subF2MAttr(n, "href")
		if seen[link] || !subF2MTitlePath.MatchString(link) {
			continue
		}
		name := subF2MText(n)
		result := subF2MTitle{link: link}
		if match := subF2MYearSuffix.FindStringSubmatchIndex(name); match != nil {
			result.year, _ = strconv.Atoi(name[match[2]:match[3]])
			name = strings.TrimSpace(name[:match[0]])
		}
		if match := subF2MSeasonSuffix.FindStringSubmatch(name); match != nil {
			ordinal := strings.ToLower(cmp.Or(match[1], match[2]))
			result.season = slices.Index(subF2MOrdinalSeasons, ordinal)
			if result.season < 0 {
				if season, err := strconv.Atoi(ordinal); err == nil {
					result.season = season
				}
			}
			result.hasSeason = result.season >= 0
			name = strings.TrimSpace(strings.TrimSuffix(name, match[0]))
		}
		episodic := request.HasSeason || request.Season > 0 || request.HasEpisode || request.Episode > 0
		if cleanTitle(name) != cleanTitle(title) || episodic != result.hasSeason ||
			((request.HasSeason || request.Season > 0) && request.Season != result.season) ||
			((!episodic || result.season == 1) && request.Year > 0 && result.year > 0 && request.Year != result.year) {
			continue
		}
		if result.hasSeason && result.season != 1 && result.year != request.Year {
			// Later season pages can describe that season's own release year.
			result.year = 0
		}
		result.name = name
		seen[link] = true
		results = append(results, result)
	}
	return results
}

func subF2MCandidates(doc *html.Node, title subF2MTitle, request SearchRequest) []Candidate {
	var candidates []Candidate
	for n := range subF2MWalk(doc) {
		if n.Data != "li" || !subF2MClass(n, "item") {
			continue
		}
		download := subF2MFind(n, func(node *html.Node) bool { return node.Data == "a" && subF2MClass(node, "download") })
		list := subF2MFind(n, func(node *html.Node) bool { return node.Data == "ul" && subF2MClass(node, "scrolllist") })
		if download == nil || list == nil {
			continue
		}
		id := subF2MAttr(download, "href")
		if !subF2MEntryPath.MatchString(id) || !strings.HasPrefix(id, title.link+"/") {
			continue
		}
		language := subF2MLanguage(path.Base(path.Dir(id)))
		if language == "" {
			continue
		}
		for child := list.FirstChild; child != nil; child = child.NextSibling {
			if child.Type != html.ElementNode || child.Data != "li" {
				continue
			}
			name := subF2MText(child)
			if name == "" {
				continue
			}
			info := DescribeOnlineMedia(name)
			if title.hasSeason && info.HasSeason && title.season != info.Season {
				continue
			}
			pack := title.hasSeason && !info.HasEpisode
			if match := subF2MRange.FindStringSubmatch(name); match != nil {
				start, _ := strconv.Atoi(match[1])
				end, _ := strconv.Atoi(match[2])
				if start < end {
					if (request.HasEpisode || request.Episode > 0) && (request.Episode < start || request.Episode > end) {
						continue
					}
					pack = true
				}
			}
			if (request.HasEpisode || request.Episode > 0) && !pack && info.HasEpisode && info.Episode != request.Episode {
				continue
			}
			candidate := Candidate{ProviderID: SubF2MID, ID: id, Name: name, Release: name,
				Title: title.name, Year: title.year, Language: language, Season: title.season, HasSeason: title.hasSeason,
				Episode: info.Episode, HasEpisode: info.HasEpisode && !pack, SeasonPack: pack}
			if pack {
				candidate.Episode = 0
			}
			candidates = append(candidates, candidate)
			break
		}
	}
	return candidates
}

var subF2MLanguages = [][2]string{
	{"zh-Hans", "chinese-bg-code"}, {"zh-Hant", "chinese-big-5-code"},
	{"en", "english"}, {"ja", "japanese"}, {"ko", "korean"}, {"es", "spanish"},
	{"fr", "french"}, {"de", "german"}, {"it", "italian"}, {"pt", "portuguese"},
	{"ru", "russian"}, {"th", "thai"}, {"vi", "vietnamese"}, {"id", "indonesian"},
	{"ms", "malay"}, {"ar", "arabic"}, {"nl", "dutch"}, {"tr", "turkish"},
	{"pl", "polish"}, {"uk", "ukrainian"},
}

func subF2MSearchLanguages(request SearchRequest) []string {
	if request.AnyLanguage || len(request.Languages) == 0 {
		return []string{""}
	}
	var slugs []string
	for _, wanted := range request.Languages {
		for _, pair := range subF2MLanguages {
			if OnlineLanguageMatches(wanted, pair[0]) && !slices.Contains(slugs, pair[1]) {
				slugs = append(slugs, pair[1])
			}
		}
	}
	return slugs
}

func subF2MLanguage(slug string) string {
	for _, pair := range subF2MLanguages {
		if pair[1] == slug {
			return pair[0]
		}
	}
	return OnlineLanguage(slug)
}

func subF2MWalk(root *html.Node) func(func(*html.Node) bool) {
	return func(yield func(*html.Node) bool) {
		var walk func(*html.Node) bool
		walk = func(n *html.Node) bool {
			if !yield(n) {
				return false
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				if !walk(child) {
					return false
				}
			}
			return true
		}
		walk(root)
	}
}

func subF2MFind(root *html.Node, predicate func(*html.Node) bool) *html.Node {
	for node := range subF2MWalk(root) {
		if node.Type == html.ElementNode && predicate(node) {
			return node
		}
	}
	return nil
}

func subF2MAttr(node *html.Node, name string) string {
	for _, attr := range node.Attr {
		if attr.Key == name {
			return attr.Val
		}
	}
	return ""
}

func subF2MClass(node *html.Node, name string) bool {
	return slices.Contains(strings.Fields(subF2MAttr(node, "class")), name)
}

func subF2MText(root *html.Node) string {
	var out strings.Builder
	for n := range subF2MWalk(root) {
		if n.Type == html.TextNode {
			out.WriteString(n.Data)
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}
