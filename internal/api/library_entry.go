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
	// Book is nil when Hardcover has no book with the ID asked for.
	Book *LibraryEntryBook
	// StatusID is nil when the book is not in the user's library.
	StatusID *int
}

type LibraryEntryBook struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	// CanonicalID is set on a duplicate, to the book that replaced it.
	CanonicalID *int `json:"canonical_id"`
}

// LibraryEntry looks up one book in the user's library and in the catalogue,
// in one request.
func (c *Client) LibraryEntry(ctx context.Context, bookID int) (LibraryEntry, error) {
	req := graphql.NewRequest(`query($id: Int!) {
  ` + permissionCheck("user_books") + `
  me {
    user_books(where: { book_id: { _eq: $id } }, order_by: { id: desc }, limit: 1) {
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
			UserBooks []struct {
				StatusID int `json:"status_id"`
			} `json:"user_books"`
		} `json:"me"`
		Book *LibraryEntryBook `json:"books_by_pk"`
	}
	if err := c.do(ctx, req, &resp); err != nil {
		return LibraryEntry{}, fmt.Errorf("LibraryEntry: %w", err)
	}
	if len(resp.Me) == 0 {
		return LibraryEntry{}, fmt.Errorf("LibraryEntry: %w", &AuthError{})
	}
	entry := LibraryEntry{Book: resp.Book}
	if books := resp.Me[0].UserBooks; len(books) > 0 {
		entry.StatusID = &books[0].StatusID
	}
	return entry, nil
}
