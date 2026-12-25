package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/machinebox/graphql"
)

// ErrNotSent marks a write that failed while still waiting for its turn, so
// Hardcover never saw it.
var ErrNotSent = errors.New("request not sent")

// RefusedError is Hardcover answering a write by declining it, as opposed to
// an answer that got lost: nothing was written.
type RefusedError struct {
	Reason string // Hardcover's own words
}

func (e *RefusedError) Error() string { return "API error: " + e.Reason }

// LibraryEntry is what Hardcover holds about one book for the signed-in user.
type LibraryEntry struct {
	// UserID is the account asked about, 0 when the answer left it out.
	UserID int
	// Book is nil when Hardcover has no book with the ID asked for.
	Book *LibraryEntryBook
	// Shelved is nil when the book is not in the user's library.
	Shelved *ShelvedBook
}

// ShelvedBook is the user's own entry for a book. BookID differs from the ID
// asked for when the entry is under a duplicate that was merged into it.
type ShelvedBook struct {
	BookID   int `json:"book_id"`
	StatusID int `json:"status_id"`
}

type LibraryEntryBook struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	// CanonicalID is set on a duplicate, to the book that replaced it.
	CanonicalID *int `json:"canonical_id"`
}

// LibraryEntry looks up one book in the user's library, under its own ID or
// that of a duplicate merged into it, and in the catalogue, in one request.
//
// Callers decide on it whether to add the book, so an answer that does not
// say what is in the library is an error, never "not there".
func (c *Client) LibraryEntry(ctx context.Context, bookID int) (LibraryEntry, error) {
	req := graphql.NewRequest(`query($id: Int!) {
  ` + permissionCheck("user_books") + `
  me {
    id
    user_books(
      where: { _or: [{ book_id: { _eq: $id } }, { book: { canonical_id: { _eq: $id } } }] }
      order_by: { id: desc }
      limit: 1
    ) {
      book_id
      status_id
    }
  }
  books_by_pk(id: $id) {
    id
    title
    canonical_id
  }
}`)
	req.Var("id", bookID)

	var resp struct {
		Me []struct {
			ID int `json:"id"`
			// nil when the field is missing or null, unlike an empty list.
			UserBooks []ShelvedBook `json:"user_books"`
		} `json:"me"`
		Book *LibraryEntryBook `json:"books_by_pk"`
	}
	if err := c.do(ctx, req, &resp); err != nil {
		return LibraryEntry{}, fmt.Errorf("LibraryEntry: %w", err)
	}
	if len(resp.Me) == 0 {
		return LibraryEntry{}, fmt.Errorf("LibraryEntry: %w", &AuthError{})
	}
	me := resp.Me[0]
	if me.UserBooks == nil {
		return LibraryEntry{}, errors.New("LibraryEntry: the answer does not include the library")
	}
	entry := LibraryEntry{UserID: me.ID, Book: resp.Book}
	if len(me.UserBooks) > 0 {
		entry.Shelved = &me.UserBooks[0]
	}
	return entry, nil
}
