// Package mcp serves oku's data to AI assistants over the Model Context
// Protocol. It is a front door beside the CLI and the dashboard: every tool
// is written against Backend, plus Online for the ones that need Hardcover.
package mcp

import (
	"context"
	"fmt"
	"time"

	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Backend is what the tools need from oku's local data, in the server's own
// terms. *app.App is the production backend.
type Backend interface {
	// TimerBreakdown sums the timer sessions of the last weeks calendar
	// weeks, the current one included.
	TimerBreakdown(weeks int) (model.TimerBreakdown, error)
	// TimerList returns the most recent finished timer sessions, newest first.
	TimerList(limit int) ([]model.ReadingSession, error)
	// CachedBooks returns a shelf from the local cache, without the network.
	CachedBooks(status model.Status) ([]model.UserBook, error)
	// CachedUserBook returns the cached library entry for a book, nil when it
	// is not in the cached library.
	CachedUserBook(bookID int) (*model.UserBook, error)
	// ShelfSyncedAt is when that shelf was last synced, zero when never.
	ShelfSyncedAt(status model.Status) (time.Time, error)
}

// NewServer builds the MCP server with every tool registered. login is not
// used until a tool needs Hardcover. version is oku's own, reported to the
// client.
func NewServer(b Backend, login Login, version string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "oku", Title: "oku", Version: version}, nil)

	sdk.AddTool(s, &sdk.Tool{
		Name: "reading_time",
		Description: "How long the user spent reading, from oku's reading timer: total minutes, " +
			"number of timer sessions and minutes per weekday, over the last N calendar weeks " +
			"(weeks start on Monday; 1 means the current week so far; at most 520). " +
			"Over several weeks, each weekday's minutes are summed across all of them. " +
			"Only finished timer sessions count: a timer still running is not included, " +
			"and neither is reading done without the timer. " +
			"Also splits the minutes by book (timer sessions started without a book are only in " +
			"total_minutes, sessions and minutes_without_book) and, when weeks is 13 or fewer, " +
			"by calendar date; longer periods have no minutes_by_date.",
		Annotations: readOnly("Reading time"),
	}, readingTime(b))

	sdk.AddTool(s, &sdk.Tool{
		Name: "list_sessions",
		Description: "The user's most recent finished sessions from oku's reading timer, newest first: " +
			"book, start time and length in whole minutes. A book_id of 0 means the timer was " +
			"started without a book. A timer still running is not listed, and neither is reading " +
			"done without the timer.",
		Annotations: readOnly("Reading sessions"),
	}, listSessions(b))

	sdk.AddTool(s, &sdk.Tool{
		Name: "list_library",
		Description: "The books on one of the user's shelves, with page progress and the user's own " +
			"rating. total_books is how many are on the shelf; books holds at most limit of them. " +
			"Ordered by when the library entry last changed (such as being added, moved or rated), " +
			"newest first, which is not the order of last reading. Reads oku's local copy of the " +
			"Hardcover library, which is only as new as last_synced_at and belongs to the account that was " +
			"synced last; it never contacts Hardcover.",
		InputSchema: listLibrarySchema(),
		Annotations: readOnly("Library shelf"),
	}, listLibrary(b))

	sdk.AddTool(s, &sdk.Tool{
		Name: "search_books",
		Description: "Search Hardcover's public book catalogue by title or author. Use it to find a " +
			"book's book_id, which is what other tools take, and to check whether the user already has " +
			"the book: shelf is the user's own shelf it is on. shelf comes from oku's local copy of the " +
			"library, which is only as new as the last sync, so a book without one may still have been " +
			"added elsewhere since. note says what could not be filled in. Needs a network connection and the user to be logged in to oku.",
		Annotations: readOnlyOnline("Search books"),
	}, searchBooks(b, login))

	sdk.AddTool(s, &sdk.Tool{
		Name: "add_book",
		Description: "Add a book to the user's want-to-read shelf on Hardcover. Take the book_id from a " +
			"search_books result, and make sure it is the book the user meant. It only ever adds to " +
			"want-to-read: it never moves or changes a book that is already in the library, on any shelf, " +
			"but returns added=false and the shelf the book is on. If a call fails without saying whether the " +
			"book was added, wait about a minute before calling again with the same book_id, so that the " +
			"check can see the first add. Needs a network connection and the user to be logged in to oku.",
		Annotations: addsOnline("Add to want-to-read"),
	}, addBook(login))

	return s
}

// Run serves one client over the given transport until it disconnects or ctx
// is cancelled.
func Run(ctx context.Context, b Backend, login Login, version string, t sdk.Transport) error {
	return NewServer(b, login, version).Run(ctx, t)
}

// readOnly marks a tool that only reads oku's own local data.
func readOnly(title string) *sdk.ToolAnnotations {
	closed := false
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, OpenWorldHint: &closed}
}

// addsOnline marks a tool that adds to the user's Hardcover library. It is
// not declared idempotent, although it checks before adding: a client may take
// that as leave to repeat a call at once, and the check cannot see an earlier
// add that Hardcover is still working on.
func addsOnline(title string) *sdk.ToolAnnotations {
	destructive, open := false, true
	return &sdk.ToolAnnotations{Title: title, DestructiveHint: &destructive, OpenWorldHint: &open}
}

// readOnlyOnline marks a tool that only reads, but from Hardcover.
func readOnlyOnline(title string) *sdk.ToolAnnotations {
	open := true
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, OpenWorldHint: &open}
}

// optionalInt is an optional numeric argument between 1 and highest. Only a
// missing value takes the fallback: an explicit 0 is out of range.
func optionalInt(name string, value *int, fallback, highest int) (int, error) {
	if value == nil {
		return fallback, nil
	}
	if *value < 1 || *value > highest {
		return 0, fmt.Errorf("%s must be between 1 and %d (got %d)", name, highest, *value)
	}
	return *value, nil
}
