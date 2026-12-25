package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultResults = 10
	maxResults     = 25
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
	Year   int    `json:"year,omitempty" jsonschema:"Year of release, absent when unknown"`
	Shelf  string `json:"shelf,omitempty" jsonschema:"The user's shelf the book is on, named as in list_library; absent when it is on none in oku's local copy"`
}

type searchBooksOutput struct {
	Results []foundBook `json:"results" jsonschema:"Best match first, empty when nothing matched"`
}

func searchBooks(b Backend, h *hardcover) sdk.ToolHandlerFor[searchBooksInput, searchBooksOutput] {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in searchBooksInput) (*sdk.CallToolResult, searchBooksOutput, error) {
		query := strings.TrimSpace(in.Query)
		if query == "" {
			return nil, searchBooksOutput{}, errors.New("query must not be empty")
		}
		limit, err := optionalInt("limit", in.Limit, defaultResults, maxResults)
		if err != nil {
			return nil, searchBooksOutput{}, err
		}

		var found []model.SearchResult
		err = h.do(func(online Online) (err error) {
			found, err = online.SearchBooks(ctx, query, limit, model.SearchModeBook)
			return err
		})
		if err != nil {
			return nil, searchBooksOutput{}, err
		}

		out := searchBooksOutput{Results: make([]foundBook, len(found))}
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
