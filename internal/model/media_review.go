package model

// MediaReview contains only public display fields. Some providers supply an
// excerpt, with the rest of the review available at the original URL.
type MediaReview struct {
	Source, Author, Date string
	Title, Body, URL     string
	Rating, Scale        float64
	Spoiler              bool
}
