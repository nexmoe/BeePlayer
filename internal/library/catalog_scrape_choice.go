package library

// Version 8 stored explicit corrections separately. Only the schema
// upgrade reads this format. All active edits go directly to Work.
type CatalogScrapeChoice struct {
	Locked   bool
	Provider string // empty when locking a title without a manual selection
	ID       string
	Language string
	Results  []CatalogScrapeResult
}

type CatalogScrapeResult struct {
	Provider string
	Number   int
	Primary  bool
	Detail   ScrapeDetail
	Season   ScrapeSeason
}
