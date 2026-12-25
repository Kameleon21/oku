package mcp

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Kameleon21/oku/internal/model"
	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultBooks = 50
	maxBooks     = 500
)

const neverSynced = "This shelf has never been synced from Hardcover, so what is listed here " +
	"may be missing books, or all of them. Ask the user to run `oku sync` to fill the cache."

// shelves names the shelves as the tools do: oku's own command-line aliases
// ("oku", "dnf") would mean nothing to a model.
type shelf struct {
	name   string
	status model.Status
}

var shelves = []shelf{
	{"want_to_read", model.StatusWantToRead},
	{"currently_reading", model.StatusCurrentlyReading},
	{"read", model.StatusRead},
	{"paused", model.StatusPaused},
	{"did_not_finish", model.StatusDidNotFinish},
	{"ignored", model.StatusIgnored},
}

// shelfName is the tools' name for a shelf, "" for one Hardcover does not have.
func shelfName(status model.Status) string {
	for _, s := range shelves {
		if s.status == status {
			return s.name
		}
	}
	return ""
}

// listLibrarySchema is the schema the SDK would infer from listLibraryInput,
// plus the allowed shelf names, which a struct tag cannot express.
func listLibrarySchema() *jsonschema.Schema {
	schema, err := jsonschema.For[listLibraryInput](nil)
	if err != nil {
		// Only a type that cannot be described fails, so never at run time.
		panic(err)
	}
	status := schema.Properties["status"]
	for _, shelf := range shelves {
		status.Enum = append(status.Enum, shelf.name)
	}
	return schema
}

type listLibraryInput struct {
	Status string `json:"status" jsonschema:"The shelf to list"`
	Limit  *int   `json:"limit,omitempty" jsonschema:"How many books to return, from 1 to 500. Defaults to 50."`
}

type libraryBook struct {
	BookID      int      `json:"book_id" jsonschema:"Hardcover book id"`
	Title       string   `json:"title"`
	Author      string   `json:"author" jsonschema:"Authors separated by commas"`
	Pages       int      `json:"pages" jsonschema:"Pages in the book, 0 when unknown"`
	CurrentPage int      `json:"current_page" jsonschema:"The page the user has reached; 0 also means no progress is recorded"`
	Rating      *float64 `json:"rating,omitempty" jsonschema:"The user's own rating from 0.5 to 5, absent when unrated"`
	Status      string   `json:"status" jsonschema:"The shelf the book is on"`
}

type listLibraryOutput struct {
	Status       string        `json:"status" jsonschema:"The shelf listed"`
	LastSyncedAt string        `json:"last_synced_at,omitempty" jsonschema:"When this shelf was last synced from Hardcover, RFC 3339; absent when never"`
	Note         string        `json:"note,omitempty" jsonschema:"Set when the shelf has never been synced, saying how to fill it"`
	TotalBooks   int           `json:"total_books" jsonschema:"Books on the shelf in oku's cache, before limit is applied"`
	Books        []libraryBook `json:"books" jsonschema:"Most recently changed library entry first"`
}

func listLibrary(b Backend) sdk.ToolHandlerFor[listLibraryInput, listLibraryOutput] {
	return func(_ context.Context, _ *sdk.CallToolRequest, in listLibraryInput) (*sdk.CallToolResult, listLibraryOutput, error) {
		// The input schema has already refused any other name.
		i := slices.IndexFunc(shelves, func(s shelf) bool { return s.name == in.Status })
		if i < 0 {
			return nil, listLibraryOutput{}, fmt.Errorf("unknown status %q", in.Status)
		}
		status := shelves[i].status
		limit, err := optionalInt("limit", in.Limit, defaultBooks, maxBooks)
		if err != nil {
			return nil, listLibraryOutput{}, err
		}

		// The stamp is read before the books: a sync finishing in between
		// then reports a full shelf as unsynced, never an empty one as synced.
		syncedAt, err := b.ShelfSyncedAt(status)
		if err != nil {
			return nil, listLibraryOutput{}, fmt.Errorf("read the last sync time: %w", err)
		}
		books, err := b.CachedBooks(status)
		if err != nil {
			return nil, listLibraryOutput{}, fmt.Errorf("read the cached library: %w", err)
		}
		total := len(books)
		books = books[:min(limit, total)]

		out := listLibraryOutput{Status: in.Status, TotalBooks: total, Books: make([]libraryBook, len(books))}
		if syncedAt.IsZero() {
			out.Note = neverSynced
		} else {
			out.LastSyncedAt = syncedAt.Local().Format(time.RFC3339)
		}
		for i, ub := range books {
			out.Books[i] = libraryBook{
				BookID:      ub.BookID,
				Title:       ub.Book.Title,
				Author:      ub.Book.AuthorString(),
				Pages:       ub.Book.Pages,
				CurrentPage: ub.Page(),
				Status:      in.Status,
			}
			if ub.Rating > 0 {
				out.Books[i].Rating = &ub.Rating
			}
		}
		return nil, out, nil
	}
}
