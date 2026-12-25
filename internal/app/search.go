package app

import (
	"context"

	"github.com/Kameleon21/oku/internal/model"
)

// SearchBooks queries the Hardcover API for books matching the query and mode.
// A search whose details could not all be loaded counts as a success; use
// FindBooks to tell.
func (a *App) SearchBooks(ctx context.Context, query string, limit int, mode model.SearchMode) ([]model.SearchResult, error) {
	results, _, err := a.FindBooks(ctx, query, limit, mode)
	return results, err
}

// FindBooks is SearchBooks that also reports, in partial, why the release
// years and missing ratings of the results could not be loaded; they take a
// second request, which can fail by itself.
// Search always hits the API (not cache) since it uses Typesense.
func (a *App) FindBooks(ctx context.Context, query string, limit int, mode model.SearchMode) (results []model.SearchResult, partial, err error) {
	if err := a.requireOnline(); err != nil {
		return nil, nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	if mode == "" {
		mode = model.SearchModeBook
	}
	docs, err := a.hc.SearchBooks(ctx, query, limit, mode)
	if err != nil {
		return nil, nil, err
	}
	results = make([]model.SearchResult, 0, len(docs))
	for _, doc := range docs {
		results = append(results, mapSearchHit(doc))
	}
	if len(results) == 0 {
		return results, nil, nil
	}

	ids := make([]int, 0, len(results))
	for _, r := range results {
		if r.ID > 0 {
			ids = append(ids, r.ID)
		}
	}

	// Enrich search hits with ratings and the release year when available.
	byID, err := a.hc.GetBookRatingsByIDs(ctx, ids)
	if err != nil {
		// Keep search usable even if enrichment query fails.
		return results, err, nil
	}
	for i := range results {
		b, ok := byID[results[i].ID]
		if !ok {
			continue
		}
		meta := mapBook(b)
		if results[i].Rating <= 0 && meta.Rating > 0 {
			results[i].Rating = meta.Rating
		}
		if results[i].Ratings <= 0 && meta.RatingsCount > 0 {
			results[i].Ratings = meta.RatingsCount
		}
		if released, ok := parseAPITime(meta.ReleaseDate); ok {
			results[i].Year = released.Year()
		}
	}

	return results, nil, nil
}
