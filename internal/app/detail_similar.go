package app

import (
	"cmp"
	"context"

	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func (b welcomeLibrary) EnglishRecommendationTitle(ctx context.Context, card welcome.MediaCard) string {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return ""
	}
	defer done()
	return b.app.Library.ScrapeQueue.EnglishCatalogTitle(ctx, string(card.Kind), cmp.Or(card.CatalogTitle, card.Title), card.Year, card.ExternalIDs)
}
