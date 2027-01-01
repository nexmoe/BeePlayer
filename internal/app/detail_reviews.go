package app

import (
	"context"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func (b welcomeLibrary) ReviewLanguage() string {
	return b.app.scrapeLanguage()
}

func (b welcomeLibrary) OrderReviews(language string, items []model.MediaReview) {
	b.app.Library.ScrapeQueue.OrderReviews(language, items)
}

func (b welcomeLibrary) DetailReviews(ctx context.Context, kind welcome.MediaKind, source, id, language string, short bool) ([]model.MediaReview, error) {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return b.app.Library.ScrapeQueue.Reviews(ctx, source, library.DetailRequest{Kind: string(kind), ExternalID: id, Language: language}, short)
}
