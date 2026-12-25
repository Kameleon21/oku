// Package mcp serves oku's data to AI assistants over the Model Context
// Protocol. It is a front door beside the CLI and the dashboard: every tool
// is written against Backend and nothing else.
package mcp

import (
	"context"
	"fmt"
	"time"

	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Backend is what the tools need from the app, in the server's own terms.
// *app.App is the production backend.
type Backend interface {
	// TimerBreakdown sums the timer sessions of the last weeks calendar
	// weeks, the current one included.
	TimerBreakdown(weeks int) (model.TimerBreakdown, error)
	// TimerList returns the most recent finished timer sessions, newest first.
	TimerList(limit int) ([]model.ReadingSession, error)
	// CachedBooks returns a shelf from the local cache, without the network.
	CachedBooks(status model.Status) ([]model.UserBook, error)
	// ShelfSyncedAt is when that shelf was last synced, zero when never.
	ShelfSyncedAt(status model.Status) (time.Time, error)
}

// NewServer builds the MCP server with every tool registered. version is
// oku's own, reported to the client.
func NewServer(b Backend, version string) *sdk.Server {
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
			"Hardcover library, which is only as new as last_synced_at; it never contacts Hardcover.",
		InputSchema: listLibrarySchema(),
		Annotations: readOnly("Library shelf"),
	}, listLibrary(b))

	return s
}

// Run serves one client over the given transport until it disconnects or ctx
// is cancelled.
func Run(ctx context.Context, b Backend, version string, t sdk.Transport) error {
	return NewServer(b, version).Run(ctx, t)
}

// readOnly marks a tool that only reads oku's own local data.
func readOnly(title string) *sdk.ToolAnnotations {
	closed := false
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, OpenWorldHint: &closed}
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
