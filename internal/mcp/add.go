package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// addTimeout bounds a whole call, waiting for another add included.
// AddWantToRead stops short of the insert when too little of it is left.
const addTimeout = 40 * time.Second

// Calling again is the way to find out because add_book asks Hardcover first.
// list_library would mislead here: it reads oku's local copy, which does not
// have the book whether or not it was added. The wait is for an insert that
// Hardcover is still working on: a check made before it lands finds nothing,
// and the book would be added twice.
const addUnconfirmed = toolError("It is not known whether the book was added: Hardcover did not confirm it. " +
	"Wait about a minute, then call add_book again with the same book_id: it checks Hardcover first. " +
	"Do not call it sooner, because the first add may still be under way and the book could be added twice.")

type addBookInput struct {
	BookID int `json:"book_id" jsonschema:"Hardcover book id, taken from a search_books result"`
}

type addBookOutput struct {
	Added   bool   `json:"added" jsonschema:"True when this call added the book; false when it was already in the library and nothing was changed"`
	BookID  int    `json:"book_id" jsonschema:"The book's Hardcover id in the library; for a book Hardcover merged this can be its older id"`
	Title   string `json:"title,omitempty" jsonschema:"Book title, absent when unknown"`
	Shelf   string `json:"shelf,omitempty" jsonschema:"The shelf the book is on now, named as in list_library"`
	Warning string `json:"warning,omitempty" jsonschema:"Set when the result stands but oku's local copy of the library is behind"`
}

func addBook(login Login) sdk.ToolHandlerFor[addBookInput, addBookOutput] {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in addBookInput) (*sdk.CallToolResult, addBookOutput, error) {
		// Checked before connecting: further in, 0 means "the active book".
		if in.BookID <= 0 {
			return nil, addBookOutput{}, fmt.Errorf("book_id must be a positive id from search_books (got %d)", in.BookID)
		}

		ctx, cancel := context.WithTimeout(ctx, addTimeout)
		defer cancel()
		var result model.AddResult
		var cacheErr error
		err := login.do(func(online Online) (err error) {
			result, err = online.AddWantToRead(ctx, in.BookID)
			if errors.Is(err, app.ErrCacheRefresh) {
				cacheErr, err = err, nil
			}
			return addWording(err)
		})
		if errors.Is(err, addUnconfirmed) {
			return nil, addBookOutput{}, err
		}
		if err != nil {
			return nil, addBookOutput{}, fmt.Errorf("The book was not added; nothing was changed. Reason: %w", err)
		}

		out := addBookOutput{
			Added:  result.Added,
			BookID: result.BookID,
			Title:  result.Title,
			Shelf:  shelfName(result.Status),
		}
		switch {
		case errors.Is(cacheErr, app.ErrOtherCache):
			out.Warning = "oku's local library belongs to a different login, or has not been synced for this one, so it " +
				"was left as it is and list_library does not reflect this book. Do not add it again; ask the user " +
				"to run `oku sync` with the same login as this server."
		case cacheErr != nil:
			out.Warning = "oku's local copy of the library could not be refreshed, so list_library and the oku app " +
				"may not show this book where it is yet. Do not add it again; ask the user to run `oku sync`."
		}
		return nil, out, nil
	}
}

// addWording words the failures only an add has; the rest are left to do.
func addWording(err error) error {
	var merged *app.MergedBookError
	switch {
	case errors.Is(err, app.ErrAddUnconfirmed):
		return addUnconfirmed
	case errors.Is(err, app.ErrNoSuchBook):
		return toolError("Hardcover has no book with this book_id. Use a book_id from search_books.")
	case errors.As(err, &merged):
		return toolError(fmt.Sprintf("Hardcover merged this book into another one. Use book_id %d instead.", merged.Into))
	case errors.Is(err, app.ErrAddNoTime):
		return toolError("There was not enough time left to add it safely, because Hardcover was slow or other adds came first. It can be tried again.")
	case errors.Is(err, app.ErrAddRefused):
		return toolError("Hardcover refused to add it.")
	}
	return err
}
