package mcp_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/config"
	"github.com/Kameleon21/oku/internal/model"
	"github.com/Kameleon21/oku/internal/store"
)

type library struct {
	Status       string  `json:"status"`
	LastSyncedAt *string `json:"last_synced_at"`
	Note         string  `json:"note"`
	TotalBooks   *int    `json:"total_books"`
	Books        []struct {
		BookID      int      `json:"book_id"`
		Title       string   `json:"title"`
		Author      string   `json:"author"`
		Pages       int      `json:"pages"`
		CurrentPage int      `json:"current_page"`
		Rating      *float64 `json:"rating"`
		Status      string   `json:"status"`
	} `json:"books"`
}

// onShelf is a cached book on a shelf; a higher id was updated more recently.
func onShelf(id int, status model.Status, title string) shelved {
	return shelved{
		ID: 100 + id, BookID: id, StatusID: status,
		Book:      model.Book{ID: id, Title: title},
		UpdatedAt: time.Date(2026, 9, 1, 0, 0, id, 0, time.UTC),
	}
}

func TestListLibraryDescribesEachBook(t *testing.T) {
	dune := onShelf(1, model.StatusCurrentlyReading, "Dune")
	dune.Book.Authors = []string{"Frank Herbert", "Brian Herbert"}
	dune.Book.Pages = 600
	dune.Rating = 4.5
	dune.CurrentPage = 10
	dune.UserBookReads = []model.UserBookRead{{ID: 7, UserBookID: 101, ProgressPages: 250}}
	cs := connect(t, dune, onShelf(2, model.StatusCurrentlyReading, "Emma"),
		synced{model.StatusCurrentlyReading, time.Date(2026, 9, 2, 8, 30, 0, 0, time.UTC)})

	var got library
	call(t, cs, "list_library", map[string]any{"status": "currently_reading"}, &got)

	if len(got.Books) != 2 {
		t.Fatalf("got %d books, want 2: %+v", len(got.Books), got.Books)
	}
	if emma := got.Books[0]; emma.Title != "Emma" || emma.Rating != nil || emma.CurrentPage != 0 {
		t.Errorf("unrated book = %+v, want no rating", emma)
	}
	b := got.Books[1]
	if b.BookID != 1 || b.Title != "Dune" || b.Author != "Frank Herbert, Brian Herbert" ||
		b.Pages != 600 || b.CurrentPage != 250 || b.Status != "currently_reading" {
		t.Errorf("book = %+v", b)
	}
	if b.Rating == nil || *b.Rating != 4.5 {
		t.Errorf("rating = %v, want 4.5", b.Rating)
	}
	if got.LastSyncedAt == nil || *got.LastSyncedAt != "2026-09-02T08:30:00Z" {
		t.Errorf("last_synced_at = %v", got.LastSyncedAt)
	}
	if got.Note != "" {
		t.Errorf("note = %q on a synced shelf", got.Note)
	}
}

func TestListLibraryReadsEachShelf(t *testing.T) {
	cs := connect(t,
		onShelf(1, model.StatusWantToRead, "Wanted"),
		onShelf(2, model.StatusCurrentlyReading, "Open"),
		onShelf(3, model.StatusRead, "Done"),
		onShelf(4, model.StatusPaused, "Shelved"),
		onShelf(5, model.StatusDidNotFinish, "Dropped"),
		onShelf(6, model.StatusIgnored, "Hidden"),
	)

	for _, tc := range []struct{ shelf, title string }{
		{"want_to_read", "Wanted"},
		{"currently_reading", "Open"},
		{"read", "Done"},
		{"paused", "Shelved"},
		{"did_not_finish", "Dropped"},
		{"ignored", "Hidden"},
	} {
		var got library
		call(t, cs, "list_library", map[string]any{"status": tc.shelf}, &got)
		var titles []string
		for _, b := range got.Books {
			titles = append(titles, b.Title)
			if b.Status != tc.shelf {
				t.Errorf("%s: book status %q", tc.shelf, b.Status)
			}
		}
		if got.Status != tc.shelf || !reflect.DeepEqual(titles, []string{tc.title}) {
			t.Errorf("%s: status %q, books %v; want [%s]", tc.shelf, got.Status, titles, tc.title)
		}
	}
}

var shelfNames = []string{"want_to_read", "currently_reading", "read", "paused", "did_not_finish", "ignored"}

func TestListLibraryRejectsAnUnknownStatus(t *testing.T) {
	cs := connect(t)

	// oku's own command-line names are not the tool's.
	for _, input := range []string{"abandoned", "oku", "dnf"} {
		var got library
		msg := errorText(t, call(t, cs, "list_library", map[string]any{"status": input}, &got))
		for _, name := range append([]string{input}, shelfNames...) {
			if !strings.Contains(msg, name) {
				t.Errorf("error %q does not mention %q", msg, name)
			}
		}
	}
}

func TestListLibraryInputSchemaListsTheShelves(t *testing.T) {
	cs := connect(t)

	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "list_library" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		if got := schema.Properties["status"].Enum; !reflect.DeepEqual(got, shelfNames) {
			t.Errorf("status enum = %v, want %v", got, shelfNames)
		}
		if !reflect.DeepEqual(schema.Required, []string{"status"}) {
			t.Errorf("required = %v, want status only", schema.Required)
		}
		return
	}
	t.Fatal("list_library is not listed")
}

// syncsMidCall is the real app with a sync of the shelf finishing just after
// its books were read.
type syncsMidCall struct {
	*app.App
	db *store.Store
}

func (s syncsMidCall) CachedBooks(status model.Status) ([]model.UserBook, error) {
	books, err := s.App.CachedBooks(status)
	if err != nil {
		return nil, err
	}
	return books, synced{status, time.Now()}.add(s.db)
}

func TestListLibrarySyncFinishingMidCallStillSaysNeverSynced(t *testing.T) {
	db, err := store.New(filepath.Join(t.TempDir(), "oku.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, config.Defaults())
	t.Cleanup(func() { a.Close() })
	cs := serve(t, syncsMidCall{a, db})

	var got library
	call(t, cs, "list_library", map[string]any{"status": "read"}, &got)

	if !strings.Contains(got.Note, "oku sync") {
		t.Errorf("an empty list read before the sync is reported as synced: %+v", got)
	}
}

func TestListLibraryNeedsAStatus(t *testing.T) {
	cs := connect(t)

	var got library
	errorText(t, call(t, cs, "list_library", nil, &got))
}

func TestListLibraryLimit(t *testing.T) {
	var seeds []seed
	for id := 1; id <= 60; id++ {
		seeds = append(seeds, onShelf(id, model.StatusRead, "Book"))
	}
	cs := connect(t, seeds...)

	for _, tc := range []struct {
		limit any
		want  int
	}{{nil, 50}, {1, 1}, {500, 60}} {
		args := map[string]any{"status": "read"}
		if tc.limit != nil {
			args["limit"] = tc.limit
		}
		var got library
		call(t, cs, "list_library", args, &got)
		if n := deref(t, "total_books", got.TotalBooks); n != 60 {
			t.Errorf("limit %v: total_books = %d, want 60", tc.limit, n)
		}
		if len(got.Books) != tc.want {
			t.Errorf("limit %v: got %d books, want %d", tc.limit, len(got.Books), tc.want)
		} else if got.Books[0].BookID != 60 {
			t.Errorf("limit %v: first book = %+v, want the most recently updated", tc.limit, got.Books[0])
		}
	}
	for _, limit := range []int{0, -1, 501} {
		var got library
		msg := errorText(t, call(t, cs, "list_library", map[string]any{"status": "read", "limit": limit}, &got))
		if !strings.Contains(msg, "between 1 and 500") {
			t.Errorf("limit=%d: error %q does not give the range", limit, msg)
		}
	}
}

func TestListLibraryNeverSyncedSaysHowToSync(t *testing.T) {
	// A sync of another shelf says nothing about this one.
	for name, seeds := range map[string][]seed{
		"nothing synced":     nil,
		"other shelf synced": {synced{model.StatusRead, time.Now()}},
	} {
		cs := connect(t, seeds...)

		var got library
		res := call(t, cs, "list_library", map[string]any{"status": "currently_reading"}, &got)

		if res.IsError {
			t.Fatalf("%s: an unsynced cache is an error: %+v", name, res.Content)
		}
		if got.LastSyncedAt != nil {
			t.Errorf("%s: last_synced_at = %q, want none", name, *got.LastSyncedAt)
		}
		if !strings.Contains(got.Note, "oku sync") {
			t.Errorf("%s: note %q does not name the command", name, got.Note)
		}
		if got.Books == nil || len(got.Books) != 0 {
			t.Errorf("%s: books = %#v, want an empty list", name, got.Books)
		}
	}
}

func TestListLibrarySyncedEmptyShelfHasNoNote(t *testing.T) {
	cs := connect(t, synced{model.StatusPaused, time.Now()})

	var got library
	call(t, cs, "list_library", map[string]any{"status": "paused"}, &got)

	if got.Note != "" || got.LastSyncedAt == nil || len(got.Books) != 0 {
		t.Errorf("synced empty shelf = %+v", got)
	}
}

func TestListLibraryIsListedAsReadOnly(t *testing.T) {
	assertReadOnly(t, connect(t), "list_library")
}
