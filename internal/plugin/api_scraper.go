package plugin

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/library"
)

type ScraperHost interface {
	RegisterProvider(library.ScraperProvider) error
	UnregisterProvider(string) error
}

type jsScraper struct {
	*extensionObject
	id, name string
	kinds    []string
}

func (i *PluginInstance) registerScraper(object *extensionObject, id string) (func() error, error) {
	if i.opts.Scraper == nil {
		return nil, errors.New("scraper host unavailable")
	}
	if id == library.TMDBID {
		return nil, fs.ErrPermission
	}
	name, err := object.text("name")
	if err != nil {
		return nil, err
	}
	kinds, err := i.rt.Get(object.object, "kinds")
	if err != nil {
		return nil, err
	}
	p := &jsScraper{extensionObject: object, id: id, name: name}
	if err := i.rt.ToGoInto(kinds, &p.kinds); err != nil || len(p.kinds) == 0 {
		return nil, fs.ErrInvalid
	}
	for n, kind := range p.kinds {
		switch kind {
		case "tv":
			p.kinds[n] = "series"
		case "series", "movie":
		default:
			return nil, fs.ErrInvalid
		}
	}
	for _, name := range []string{"search", "getDetail", "getSeason"} {
		if err := object.method(name, name == "getSeason" && !slices.Contains(p.kinds, "series")); err != nil {
			return nil, err
		}
	}
	if err := i.opts.Scraper.RegisterProvider(p); err != nil {
		return nil, err
	}
	return func() error { return i.opts.Scraper.UnregisterProvider(id) }, nil
}

func (p *jsScraper) ScrapeCacheScope() string {
	m := p.instance.opts.Manifest
	return m.Identifier + "@" + m.Version
}

func (p *jsScraper) PluginID() string { return p.instance.opts.Manifest.Identifier }
func (p *jsScraper) ID() string       { return p.id }
func (p *jsScraper) Name() string     { return p.name }
func (p *jsScraper) Kinds() []string  { return slices.Clone(p.kinds) }
func (p *jsScraper) Search(ctx context.Context, q library.ScrapeQuery) ([]library.ScrapeCandidate, error) {
	var out []library.ScrapeCandidate
	if err := p.call(ctx, "search", q, &out); err != nil {
		return nil, err
	}
	for _, candidate := range out {
		if err := p.checkArtwork(candidate.PosterURL); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (p *jsScraper) checkArtwork(raw string) error {
	if raw == "" {
		return nil
	}
	if parsed, err := url.Parse(raw); err != nil || parsed.Fragment != "" || !p.instance.opts.Manifest.AllowsNetwork(raw) {
		return fs.ErrPermission
	}
	return nil
}

func (p *jsScraper) GetDetail(ctx context.Context, req library.DetailRequest) (library.ScrapeDetail, error) {
	var out library.ScrapeDetail
	if err := p.call(ctx, "getDetail", req, &out); err != nil {
		return library.ScrapeDetail{}, err
	}
	for _, artwork := range []string{out.PosterURL, out.BackdropURL, out.LogoURL} {
		if err := p.checkArtwork(artwork); err != nil {
			return library.ScrapeDetail{}, err
		}
	}
	return out, nil
}

func (p *jsScraper) GetSeason(ctx context.Context, req library.SeasonRequest) ([]library.ScrapeEpisode, error) {
	var out []library.ScrapeEpisode
	if err := p.call(ctx, "getSeason", req, &out); err != nil {
		return nil, err
	}
	for _, episode := range out {
		if err := p.checkArtwork(episode.StillURL); err != nil {
			return nil, err
		}
	}
	return out, nil
}
