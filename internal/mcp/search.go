package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultResults = 10
	maxResults     = 25

	// searchTimeout bounds a whole call: two requests, each of which the
	// client would otherwise retry for up to half a minute.
	searchTimeout = 20 * time.Second
)

type searchBooksInput struct {
	Query string `json:"query" jsonschema:"What to search for: a title, an author, or both"`
	Limit *int   `json:"limit,omitempty" jsonschema:"How many results to return, from 1 to 25. Defaults to 10."`
}

// foundBook leaves out the community's ratings and reader counts that a
// search also returns: a result holds what identifies a book, plus the
// user's own shelf.
type foundBook struct {
	BookID int    `json:"book_id" jsonschema:"Hardcover book id"`
	Title  string `json:"title"`
	Author string `json:"author" jsonschema:"Authors separated by commas"`
	Year   int    `json:"year,omitempty" jsonschema:"Year of release, absent when unknown or when it could not be loaded"`
	Shelf  string `json:"shelf,omitempty" jsonschema:"The user's shelf the book is on, named as in list_library; absent when it is on none in oku's local copy"`
}

type searchBooksOutput struct {
	Note    string      `json:"note,omitempty" jsonschema:"Set when year or shelf could not be filled in, saying why and what to do"`
	Results []foundBook `json:"results" jsonschema:"Best match first, empty when nothing matched"`
}

func searchBooks(b Backend, login Login) sdk.ToolHandlerFor[searchBooksInput, searchBooksOutput] {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in searchBooksInput) (*sdk.CallToolResult, searchBooksOutput, error) {
		query := strings.TrimSpace(in.Query)
		if query == "" {
			return nil, searchBooksOutput{}, errors.New("query must not be empty")
		}
		limit, err := optionalInt("limit", in.Limit, defaultResults, maxResults)
		if err != nil {
			return nil, searchBooksOutput{}, err
		}

		ctx, cancel := context.WithTimeout(ctx, searchTimeout)
		defer cancel()
		var found []model.SearchResult
		var partial error
		err = login.do(func(online Online) (err error) {
			found, partial, err = online.FindBooks(ctx, query, limit, model.SearchModeBook)
			return err
		})
		if err != nil {
			return nil, searchBooksOutput{}, err
		}

		out := searchBooksOutput{Results: make([]foundBook, len(found))}
		if len(found) > 0 {
			// Before the shelves are read, for the reason list_library gives.
			unsynced, err := unsyncedNote(b)
			if err != nil {
				return nil, searchBooksOutput{}, err
			}
			out.Note = strings.TrimSpace(yearsNote(partial) + " " + unsynced)
		}
		for i, r := range found {
			mine, err := b.CachedUserBook(r.ID)
			if err != nil {
				return nil, searchBooksOutput{}, fmt.Errorf("read the cached library: %w", err)
			}
			out.Results[i] = foundBook{
				BookID: r.ID,
				Title:  r.Title,
				Author: strings.Join(r.Authors, ", "),
				Year:   r.Year,
			}
			if mine != nil {
				out.Results[i].Shelf = shelfName(mine.StatusID)
			}
		}
		return nil, out, nil
	}
}

// yearsNote explains years missing because of partial, the failure to load
// them, "" when there was none.
func yearsNote(partial error) string {
	switch {
	case partial == nil:
		return ""
	case app.RateLimited(partial):
		return "Release years could not be loaded because Hardcover's rate limit was reached. Wait at least a minute before searching again."
	}
	return "Release years could not be loaded."
}

// unsyncedNote names the shelves oku has never loaded: a book on one of them
// is found without a shelf, which must not read as "not in the library".
func unsyncedNote(b Backend) (string, error) {
	var never []string
	for _, s := range shelves {
		at, err := b.ShelfSyncedAt(s.status)
		if err != nil {
			return "", fmt.Errorf("read the last sync time: %w", err)
		}
		if at.IsZero() {
			never = append(never, s.name)
		}
	}
	switch len(never) {
	case 0:
		return "", nil
	case len(shelves):
		return "Shelf information is unavailable: the library has never been synced from Hardcover, " +
			"so a book without a shelf may still be on one. Ask the user to run `oku sync`.", nil
	}
	return "These shelves have never been synced from Hardcover, so a book without a shelf may be on one of them: " +
		strings.Join(never, ", ") + ". Ask the user to run `oku sync`.", nil
}
