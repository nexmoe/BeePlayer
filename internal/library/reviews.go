package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nexmoe/BeePlayer/internal/model"
)

const reviewLimit = 10

// OrderReviews keeps every review, including untranslated results. Compare
// the body rather than the author or a potentially foreign film title.
// Within a language and provider, preserve the original popularity order.
func (q *ScrapeQueue) OrderReviews(language string, items []model.MediaReview) {
	if len(items) < 2 {
		return
	}
	_, ranks := q.orderedProviders(language)
	slices.SortStableFunc(items, func(a, b model.MediaReview) int {
		return cmp.Compare(ranks[a.Source], ranks[b.Source])
	})
	// Check each potentially long review only once.
	other := make([]model.MediaReview, 0, len(items))
	preferred := items[:0]
	for _, item := range items {
		if localizedScript(language, item.Body) {
			preferred = append(preferred, item)
		} else {
			other = append(other, item)
		}
	}
	copy(items[len(preferred):], other)
}

// Reviews are requested only while reading a detail page. Use the existing
// rate limits and bounded, expiring scrape cache, never the synced work.
func (q *ScrapeQueue) Reviews(ctx context.Context, source string, req DetailRequest, short bool) ([]model.MediaReview, error) {
	p, ok := q.registry.Get(source)
	if !ok {
		return nil, nil
	}
	id, err := metadataID(req.ExternalID)
	if err != nil || req.Kind != "movie" && req.Kind != "series" {
		return nil, fs.ErrInvalid
	}
	req.ExternalID = id
	op := "reviews"
	if short {
		op = "interests"
	}
	load := func() ([]model.MediaReview, error) {
		switch provider := p.(type) {
		case *Douban:
			return provider.reviews(ctx, req, op)
		case *TMDB:
			if !short {
				return provider.reviews(ctx, req)
			}
		}
		return nil, nil
	}
	var rows []model.MediaReview
	err = q.withSlot(ctx, func() error {
		var err error
		rows, err = scrapeRequest(ctx, q, p, op, req, load, func(rows []model.MediaReview) ([]model.MediaReview, bool) {
			return rows, true
		})
		return err
	})
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyMetadataResponse) {
		return nil, nil
	}
	// Providers such as Douban can return the same comments in every locale.
	// Apply English display filtering after the cache so original reviews
	// are still available when the user switches back.
	lang, _, _ := strings.Cut(strings.ToLower(req.Language), "-")
	if lang == "en" {
		rows = slices.DeleteFunc(slices.Clone(rows), func(row model.MediaReview) bool {
			return hasCJK(row.Body)
		})
	}
	return rows, err
}

type reviewList struct {
	items []model.MediaReview
	seen  map[string]bool
}

func (l *reviewList) add(id string, r model.MediaReview) {
	r.Body = strings.TrimSpace(html.UnescapeString(r.Body))
	if r.Body == "" || len(l.items) >= reviewLimit {
		return
	}
	if l.seen == nil {
		l.seen = make(map[string]bool)
	}
	if id != "" && l.seen[id] {
		return
	}
	l.seen[id] = true
	r.Title = strings.TrimSpace(html.UnescapeString(r.Title))
	r.Author = strings.TrimSpace(r.Author)
	r.Date = strings.TrimSpace(r.Date)
	if len(r.Date) > 10 {
		r.Date = r.Date[:10]
	}
	if r.Rating <= 0 || r.Rating > r.Scale {
		r.Rating = 0
	}
	// A single long review should not crowd out the rest of the page.
	if utf8.RuneCountInString(r.Body) > 5000 {
		r.Body = string([]rune(r.Body)[:5000]) + "…"
	}
	l.items = append(l.items, r)
}

func (d *Douban) reviews(ctx context.Context, req DetailRequest, op string) ([]model.MediaReview, error) {
	type item struct {
		ID, Title, Abstract, Comment string
		Created                      string `json:"create_time"`
		User                         struct{ Name string }
		Rating                       doubanRating
		Spoiler                      bool `json:"is_spoiler"`
		Subject                      struct{ ID string }
	}
	var result struct{ Reviews, Interests []item }
	kind := "movie"
	if req.Kind == "series" {
		kind = "tv"
	}
	params := url.Values{"start": {"0"}, "count": {strconv.Itoa(reviewLimit)}, "order_by": {"hot"}}
	if err := d.get(ctx, "api/v2/"+kind+"/"+req.ExternalID+"/"+op, params, &result); err != nil {
		return nil, err
	}
	items := result.Reviews
	if op == "interests" {
		items = result.Interests
	}
	var list reviewList
	for _, row := range items {
		if row.Subject.ID != "" && row.Subject.ID != req.ExternalID {
			continue
		}
		r := model.MediaReview{Source: DoubanID, Author: row.User.Name, Date: row.Created, Title: row.Title, Body: row.Abstract,
			Rating: row.Rating.Value, Scale: row.Rating.Max, Spoiler: row.Spoiler}
		if r.Scale == 0 {
			r.Scale = 5
		}
		if op == "interests" {
			r.Body = row.Comment
		} else if id, err := metadataID(row.ID); err == nil {
			r.URL = "https://movie.douban.com/review/" + id + "/"
		}
		list.add(row.ID, r)
	}
	return list.items, nil
}

func (t *TMDB) reviews(ctx context.Context, req DetailRequest) ([]model.MediaReview, error) {
	kind, err := tmdbKind(req.Kind)
	if err != nil {
		return nil, err
	}
	var response struct {
		ID      int64
		Results []struct {
			ID, Author, Content string
			Created             string                   `json:"created_at"`
			Details             struct{ Rating float64 } `json:"author_details"`
		}
	}
	if err := t.get(ctx, kind+"/"+req.ExternalID+"/reviews", req.Language, nil, &response); err != nil {
		return nil, err
	}
	if strconv.FormatInt(response.ID, 10) != req.ExternalID {
		return nil, fmt.Errorf("TMDB returned reviews for an unexpected title ID %d", response.ID)
	}
	var list reviewList
	for _, row := range response.Results {
		r := model.MediaReview{Source: TMDBID, Author: row.Author, Date: row.Created, Body: row.Content, Rating: row.Details.Rating, Scale: 10}
		if row.ID != "" && len(row.ID) <= 64 && strings.Trim(row.ID, "0123456789abcdefABCDEF") == "" {
			r.URL = "https://www.themoviedb.org/review/" + row.ID
		}
		list.add(row.ID, r)
	}
	return list.items, nil
}
