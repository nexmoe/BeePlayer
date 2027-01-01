// Package streaming exposes read-only platform indexes. Only an explicit
// host action can turn an indexed work ID into an official HTTPS link.
package streaming

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var (
	nextRevision atomic.Uint64
	marketCode   = regexp.MustCompile("^[a-z]{2}$")

	_ vfs.Provider        = (*Provider)(nil)
	_ vfs.CatalogProvider = (*Provider)(nil)
)

type Provider struct {
	id, name, market string
	kind             vfs.SourceKind
	caps             vfs.CatalogCapabilities
	closed           atomic.Bool
}

func New(id string, cfg vfs.SourceConfig) (*Provider, error) {
	// Older profiles have per-market instances. Retain their identity and
	// Apple storefront without suggesting the index measures availability.
	market := strings.ToLower(strings.TrimSpace(cfg.Market))
	if id == "" || !cfg.Kind.IsStreaming() || market != "" && !marketCode.MatchString(market) {
		return nil, fs.ErrInvalid
	}
	name := cmp.Or(strings.TrimSpace(cfg.Name), cfg.Kind.StreamingName())
	label := name
	if len([]rune(label)) > 64 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		label = cfg.Kind.StreamingName()
	}
	if market != "" && label == cfg.Kind.StreamingName() {
		label += " · " + strings.ToUpper(market)
	}
	caps := vfs.CatalogCapabilities{
		Provider: "io.beeplayer.source." + string(cfg.Kind) + "/" + cmp.Or(market, "index"),
		Revision: nextRevision.Add(1), Browse: true, Search: true,
		Schema: vfs.PluginLibrarySchema{
			Catalog: &vfs.CatalogSchema{
				Version: 1, Categories: []string{"movies", "series"},
				Sorts: []vfs.CatalogSort{{ID: "year"}, {ID: "title"}},
			},
			Layout: &vfs.LibraryLayout{Preset: "media", Slots: map[string][]vfs.LibraryMutation{
				"welcome.home.sections": {{ID: "subscription", Kind: "insert", Category: "all", Presentation: "shelf", Label: label}},
			}},
			ScrapeOnOpen: true,
		},
	}
	return &Provider{id: id, name: name, market: market, kind: cfg.Kind, caps: caps}, nil
}

func (p *Provider) ID() string           { return p.id }
func (p *Provider) Name() string         { return p.name }
func (p *Provider) Kind() vfs.SourceKind { return p.kind }
func (p *Provider) ScanAllowed() bool    { return false }
func (p *Provider) CatalogCapabilities() (vfs.CatalogCapabilities, bool) {
	return p.caps, !p.closed.Load()
}
func (p *Provider) List(context.Context, string) ([]vfs.Entry, error) {
	return nil, errors.ErrUnsupported
}
func (p *Provider) Stat(context.Context, string) (vfs.Entry, error) {
	return vfs.Entry{}, errors.ErrUnsupported
}
func (p *Provider) OpenRange(context.Context, string, int64, int64) (vfs.ReadSeekCloser, int64, error) {
	return nil, 0, errors.ErrUnsupported
}
func (p *Provider) Close() error {
	p.closed.Store(true)
	return nil
}

func (p *Provider) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.closed.Load() {
		return fs.ErrClosed
	}
	return nil
}
