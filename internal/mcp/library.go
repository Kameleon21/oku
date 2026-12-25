package mcp

import (
	"context"
	"fmt"
	"time"

	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultBooks = 50
	maxBooks     = 500
)

const neverSynced = "This shelf has never been synced from Hardcover, so what is listed here " +
	"may be missing books, or all of them. Ask the user to run `oku sync` to fill the cache."

type listLibraryInput struct {
	Status string `json:"status" jsonschema:"Shelf to list: oku (want to read), reading, finished, paused, dnf (did not finish) or ignored"`
	Limit  *int   `json:"limit,omitempty" jsonschema:"How many books to return, from 1 to 500. Defaults to 50."`
}

type libraryBook struct {
	BookID      int      `json:"book_id" jsonschema:"Hardcover book id"`
	Title       string   `json:"title"`
	Author      string   `json:"author" jsonschema:"Authors separated by commas"`
	Pages       int      `json:"pages" jsonschema:"Pages in the book, 0 when unknown"`
	CurrentPage int      `json:"current_page" jsonschema:"The page the user has reached"`
	Rating      *float64 `json:"rating,omitempty" jsonschema:"The user's own rating from 0.5 to 5, absent when unrated"`
	Status      string   `json:"status" jsonschema:"The shelf the book is on"`
}

type listLibraryOutput struct {
	Status       string        `json:"status" jsonschema:"The shelf listed"`
	LastSyncedAt string        `json:"last_synced_at,omitempty" jsonschema:"When this shelf was last synced from Hardcover, RFC 3339; absent when never"`
	Note         string        `json:"note,omitempty" jsonschema:"Set when the shelf has never been synced, saying how to fill it"`
	Books        []libraryBook `json:"books" jsonschema:"Most recently updated first"`
}

func listLibrary(b Backend) sdk.ToolHandlerFor[listLibraryInput, listLibraryOutput] {
	return func(_ context.Context, _ *sdk.CallToolRequest, in listLibraryInput) (*sdk.CallToolResult, listLibraryOutput, error) {
		status, err := model.StatusFromString(in.Status)
		if err != nil {
			return nil, listLibraryOutput{}, err
		}
		limit, err := optionalInt("limit", in.Limit, defaultBooks, maxBooks)
		if err != nil {
			return nil, listLibraryOutput{}, err
		}

		books, err := b.CachedBooks(status)
		if err != nil {
			return nil, listLibraryOutput{}, fmt.Errorf("read the cached library: %w", err)
		}
		books = books[:min(limit, len(books))]

		out := listLibraryOutput{Status: status.String(), Books: make([]libraryBook, len(books))}
		if at := b.ShelfSyncedAt(status); at.IsZero() {
			out.Note = neverSynced
		} else {
			out.LastSyncedAt = at.Local().Format(time.RFC3339)
		}
		for i, ub := range books {
			out.Books[i] = libraryBook{
				BookID:      ub.BookID,
				Title:       ub.Book.Title,
				Author:      ub.Book.AuthorString(),
				Pages:       ub.Book.Pages,
				CurrentPage: ub.Page(),
				Status:      ub.StatusID.String(),
			}
			if ub.Rating > 0 {
				out.Books[i].Rating = &ub.Rating
			}
		}
		return nil, out, nil
	}
}
