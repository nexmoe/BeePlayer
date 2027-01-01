package streaming

import (
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"embed"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

//go:embed data/*.tsv.gz
var snapshots embed.FS

var (
	movieDB   = regexp.MustCompile(`^(tv|movie)/[1-9][0-9]{0,15}$`)
	imdbID    = regexp.MustCompile(`^tt[0-9]{1,16}$`)
	netflixID = regexp.MustCompile(`^[1-9][0-9]{0,15}$`)
	appleID   = regexp.MustCompile(`^umc\.cmc\.[a-zA-Z0-9]{1,64}$`)
	disneyID  = regexp.MustCompile(`^entity-[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$`)
	indexes   = map[vfs.SourceKind]func() (*index, error){
		vfs.SourceNetflix:    lazyIndex(vfs.SourceNetflix),
		vfs.SourceAppleTV:    lazyIndex(vfs.SourceAppleTV),
		vfs.SourceDisneyPlus: lazyIndex(vfs.SourceDisneyPlus),
	}
)

type work struct {
	id, imdb, platformID, en, zh string
	year                         int
}
type index struct {
	works []work
	byID  map[string]int
}

// Share the immutable snapshot across windows. Adding a platform or restoring
// the profile never has to decompress it on the UI thread.
func lazyIndex(kind vfs.SourceKind) func() (*index, error) {
	return sync.OnceValues(func() (*index, error) {
		file, err := snapshots.Open("data/" + string(kind) + ".tsv.gz")
		if err != nil {
			return nil, err
		}
		defer file.Close()
		z, err := gzip.NewReader(file)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		idx := &index{byID: make(map[string]int)}
		sc := bufio.NewScanner(z)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) != 6 || !movieDB.MatchString(f[0]) || f[1] != "" && !imdbID.MatchString(f[1]) || f[4] == "" && f[5] == "" {
				return nil, fs.ErrInvalid
			}
			year, err := strconv.Atoi(f[3])
			if err != nil || year < 0 || year > 9999 {
				return nil, fs.ErrInvalid
			}
			w := work{id: f[0], imdb: f[1], platformID: f[2], year: year, en: f[4], zh: f[5]}
			if w.officialPage(kind, "") == "" {
				return nil, fs.ErrInvalid
			}
			for _, id := range []string{w.id, w.imdb} {
				if id == "" {
					continue
				}
				if _, exists := idx.byID[id]; exists {
					return nil, fs.ErrInvalid
				}
				idx.byID[id] = len(idx.works)
			}
			idx.works = append(idx.works, w)
		}
		return idx, sc.Err()
	})
}

func (w work) kind() string {
	if strings.HasPrefix(w.id, "tv/") {
		return "series"
	}
	return "movie"
}

func (w work) title(zh bool) string {
	if zh {
		return cmp.Or(w.zh, w.en)
	}
	return cmp.Or(w.en, w.zh)
}

func (w work) card(zh bool) vfs.CatalogCard {
	_, n, _ := strings.Cut(w.id, "/")
	c := vfs.CatalogCard{ID: w.id, MediaKind: w.kind(), ExternalIDs: map[string]string{"tmdb": n}}
	if w.imdb != "" {
		c.ExternalIDs["imdb"] = w.imdb
	}
	c.Title, c.Year = w.title(zh), w.year
	if c.Title != w.en {
		c.OriginalTitle = w.en
	}
	return c
}

const posterBase = "https://live.metahub.space/poster/medium/"

// PosterURL provides a display fallback without fetching metadata or adding
// URLs to the bundled catalog. Restored cards can also carry user-edited IDs.
func PosterURL(imdb string) string {
	if !imdbID.MatchString(imdb) {
		return ""
	}
	return posterBase + imdb + "/img"
}

// IsPosterURL identifies fallback artwork that a later scrape can replace.
func IsPosterURL(raw string) bool {
	return strings.HasPrefix(raw, posterBase)
}

// Only strict platform IDs from the embedded index can be interpolated. No
// provider-supplied URL, redirect parameter or user-configured host is used.
func (w work) officialPage(kind vfs.SourceKind, market string) string {
	switch {
	case kind == vfs.SourceNetflix && netflixID.MatchString(w.platformID):
		return "https://www.netflix.com/title/" + w.platformID
	case kind == vfs.SourceDisneyPlus && disneyID.MatchString(w.platformID):
		return "https://www.disneyplus.com/browse/" + w.platformID
	case kind == vfs.SourceAppleTV && appleID.MatchString(w.platformID):
		path := "movie/"
		if w.kind() == "series" {
			path = "show/"
		}
		if market != "" {
			if !marketCode.MatchString(market) {
				return ""
			}
			path = market + "/" + path
		}
		return "https://tv.apple.com/" + path + w.platformID
	}
	return ""
}

func (p *Provider) lookup(ctx context.Context, id string) (work, error) {
	if err := p.check(ctx); err != nil {
		return work{}, err
	}
	idx, err := indexes[p.kind]()
	if err != nil {
		return work{}, err
	}
	if err := p.check(ctx); err != nil {
		return work{}, err
	}
	i, ok := idx.byID[id]
	if !ok {
		return work{}, fs.ErrNotExist
	}
	return idx.works[i], nil
}

func (p *Provider) ResolveExternal(ctx context.Context, id string) (string, error) {
	w, err := p.lookup(ctx, id)
	if err != nil {
		return "", err
	}
	page := w.officialPage(p.kind, p.market)
	if page == "" {
		return "", fs.ErrInvalid
	}
	return page, nil
}

func (p *Provider) GetCatalogDetail(ctx context.Context, r vfs.CatalogDetailRequest) (vfs.CatalogDetail, error) {
	if r.Cursor != "" || r.AnchorPath != "" {
		return vfs.CatalogDetail{}, fs.ErrInvalid
	}
	w, err := p.lookup(ctx, r.ID)
	if err != nil {
		return vfs.CatalogDetail{}, err
	}
	c := w.card(strings.HasPrefix(r.Language, "zh"))
	c.ID = r.ID // Retain the identity of IMDb-only favorites from older profiles.
	return vfs.CatalogDetail{Card: c, Episodes: []vfs.CatalogEpisode{}}, nil
}

// LookupExternal is an exact cross-source lookup. A matching name cannot
// repair a conflict between two work IDs.
func (p *Provider) LookupExternal(ctx context.Context, kind string, ids map[string]string) (vfs.CatalogCard, error) {
	if kind != "movie" && kind != "series" {
		return vfs.CatalogCard{}, fs.ErrInvalid
	}
	id := ids["imdb"]
	if n := ids["tmdb"]; n != "" {
		id = "movie/" + n
		if kind == "series" {
			id = "tv/" + n
		}
	} else if !imdbID.MatchString(id) {
		return vfs.CatalogCard{}, fs.ErrNotExist
	}
	w, err := p.lookup(ctx, id)
	if err != nil {
		return vfs.CatalogCard{}, err
	}
	if w.kind() != kind || ids["imdb"] != "" && ids["imdb"] != w.imdb {
		return vfs.CatalogCard{}, fs.ErrNotExist
	}
	return w.card(false), nil
}
