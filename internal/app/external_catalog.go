package app

import (
	"context"
	"io/fs"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/catalog/streaming"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func externalRef(src welcome.CatalogSource, item string) welcome.ExternalCatalogRef {
	return welcome.ExternalCatalogRef{SourceID: src.ID, ItemID: item, Name: src.ExternalName, Revision: src.Revision}
}

// A lookup is only made for an explicitly opened detail. Keep provider URLs,
// credentials and private paths out of the cross-source matching layer.
func (b welcomeLibrary) lookupExternalMatch(ctx context.Context, src welcome.CatalogSource, target detailIdentity) (detailCatalogMatch, bool) {
	cp, binding, ok := b.app.activeCatalog(src.ID)
	provider, native := cp.(*streaming.Provider)
	if !ok || !native || sourceVersion(src) != sourceVersion(binding) {
		return detailCatalogMatch{}, false
	}
	card, err := provider.LookupExternal(ctx, target.Kind, map[string]string{"imdb": target.ExternalIDs["imdb"], "tmdb": target.ExternalIDs["tmdb"]})
	if err != nil || card.ID == "" {
		return detailCatalogMatch{}, false
	}
	view := catalogView{source: sourceVersion(src), language: b.app.scrapeLanguage(), record: library.CatalogRecord{SourceID: src.ID, Card: card}}
	id := library.CatalogItemID(src.ID, card.ID)
	if match, strong := target.match(catalogDetailIdentity(view)); !match || !strong {
		return detailCatalogMatch{}, false
	}
	state := &b.app.media.catalog
	state.mu.Lock()
	defer state.mu.Unlock()
	if _, now, ok := b.app.activeCatalog(src.ID); !ok || sourceVersion(now) != view.source || ctx.Err() != nil {
		return detailCatalogMatch{}, false
	}
	state.saveLocked(id, view)
	return detailCatalogMatch{id, view, src}, true
}

func (a *Application) openCatalogExternal(ctx context.Context, ref welcome.ExternalCatalogRef) error {
	return a.dispatchExternal(ctx, ref, mygo.Shell.OpenExternal)
}

// Only a registered native streaming adapter can turn a user gesture into a
// system action. Neither JS plugin metadata nor a UI-supplied URL is trusted.
func (a *Application) dispatchExternal(ctx context.Context, ref welcome.ExternalCatalogRef, open func(string) error) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cp, src, ok := a.activeCatalog(ref.SourceID)
	p, native := cp.(*streaming.Provider)
	if !ok || !native || !src.ExternalOnly || ref.ItemID == "" || src.Revision != ref.Revision {
		return fs.ErrNotExist
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := p.ResolveExternal(ctx, ref.ItemID)
	if err != nil {
		return err
	}
	current, now, ok := a.activeCatalog(ref.SourceID)
	if !ok || current != cp || sourceVersion(now) != sourceVersion(src) {
		return fs.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return open(target)
}
