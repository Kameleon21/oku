package mcp_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeLibrary is a Hardcover that knows some books and keeps the user's
// shelves. Any call an add does not make hits the nil embedded interface.
type fakeLibrary struct {
	app.Hardcover

	mu      sync.Mutex
	books   map[int]string // title by book id
	merged  map[int]int    // duplicate book id to the one that replaced it
	shelves map[int]model.Status
	calls   []string

	lookupErr, insertErr, listErr error
	// lost makes a failing insert take effect all the same, as when only
	// the answer goes missing.
	lost bool
	// slow is how long each request takes, unless its context ends first.
	slow time.Duration
	// lag is how many checks still miss an insert, and listLags makes the
	// shelf lists miss it too.
	lag      int
	listLags bool
	landing  map[int]int // book id to the checks left before it shows
	user     int         // the account signed in; 0 stands for cacheOwner
}

func (f *fakeLibrary) wait(ctx context.Context) error {
	select {
	case <-time.After(f.slow):
		return nil
	case <-ctx.Done():
		return &api.NetworkError{Err: ctx.Err()}
	}
}

func newLibrary() *fakeLibrary {
	return &fakeLibrary{books: map[int]string{1: "Dune", 2: "Emma"}, merged: map[int]int{}, shelves: map[int]model.Status{}, landing: map[int]int{}}
}

func (f *fakeLibrary) LibraryEntry(ctx context.Context, id int) (api.LibraryEntry, error) {
	if err := f.wait(ctx); err != nil {
		return api.LibraryEntry{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "lookup")
	if f.lookupErr != nil {
		return api.LibraryEntry{}, f.lookupErr
	}
	entry := api.LibraryEntry{UserID: cmp.Or(f.user, cacheOwner)}
	if title, ok := f.books[id]; ok {
		entry.Book = &api.LibraryEntryBook{ID: id, Title: title}
		if into, ok := f.merged[id]; ok {
			entry.Book.CanonicalID = &into
		}
	}
	for shelved, status := range f.shelves {
		if shelved != id && f.merged[shelved] != id {
			continue
		}
		if f.landing[shelved] > 0 {
			f.landing[shelved]--
			continue
		}
		entry.Shelved = &api.ShelvedBook{BookID: shelved, StatusID: int(status)}
	}
	return entry, nil
}

func (f *fakeLibrary) InsertUserBook(ctx context.Context, id, status int) (int, error) {
	if err := f.wait(ctx); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "insert")
	if f.insertErr == nil || f.lost {
		f.shelves[id] = model.Status(status)
		f.landing[id] = f.lag
	}
	return 100 + id, f.insertErr
}

func (f *fakeLibrary) ListUserBooks(ctx context.Context, status int) ([]api.APIUserBook, error) {
	if err := f.wait(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "list")
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []api.APIUserBook
	for id, s := range f.shelves {
		if int(s) == status && !f.listLags {
			out = append(out, api.APIUserBook{ID: 100 + id, StatusID: status, Book: api.APIBook{ID: id, Title: f.books[id]}})
		}
	}
	return out, nil
}

type added struct {
	Added   *bool  `json:"added"`
	BookID  int    `json:"book_id"`
	Title   string `json:"title"`
	Shelf   string `json:"shelf"`
	Warning string `json:"warning"`
}

func add(t *testing.T, cs *sdk.ClientSession, id int) (added, *sdk.CallToolResult) {
	t.Helper()
	var got added
	res := call(t, cs, "add_book", map[string]any{"book_id": id}, &got)
	return got, res
}

// assertAdded checks a successful result against what it should be.
func assertAdded(t *testing.T, got added, res *sdk.CallToolResult, wasAdded bool, title, shelf string) {
	t.Helper()
	if res.IsError {
		t.Fatalf("add_book failed: %s", errorText(t, res))
	}
	if got.Added == nil || *got.Added != wasAdded || got.Title != title || got.Shelf != shelf {
		t.Errorf("result = %+v, want added=%v %q on %s", got, wasAdded, title, shelf)
	}
}

func assertSent(t *testing.T, hc *fakeLibrary, want ...string) {
	t.Helper()
	if !slices.Equal(hc.calls, want) {
		t.Errorf("sent %v, want %v", hc.calls, want)
	}
}

// shelfHolds reports whether list_library, which reads only the local cache,
// has the book on the shelf.
func shelfHolds(t *testing.T, cs *sdk.ClientSession, shelf string, id int) bool {
	t.Helper()
	var got library
	call(t, cs, "list_library", map[string]any{"status": shelf}, &got)
	for _, b := range got.Books {
		if b.BookID == id {
			return true
		}
	}
	return false
}

func TestAddBookPutsANewBookOnWantToRead(t *testing.T) {
	hc := newLibrary()
	cs := connectOnline(t, &hardcoverLogin{hc: hc})

	got, res := add(t, cs, 1)

	assertAdded(t, got, res, true, "Dune", "want_to_read")
	if got.BookID != 1 || got.Warning != "" {
		t.Errorf("result = %+v", got)
	}
	assertSent(t, hc, "lookup", "insert", "list")
	if !shelfHolds(t, cs, "want_to_read", 1) {
		t.Error("the added book is not in the local library")
	}
}

func TestAddBookRefusesAnIDThatIsNotABook(t *testing.T) {
	login := &hardcoverLogin{hc: newLibrary()}
	// A single active book is what the app layer takes 0 to mean.
	cs := connectOnline(t, login, onShelf(2, model.StatusCurrentlyReading, "Emma"))

	for _, args := range []map[string]any{{"book_id": 0}, {"book_id": -1}, {}} {
		if msg := errorText(t, call(t, cs, "add_book", args, nil)); !strings.Contains(msg, "book_id") {
			t.Errorf("%v: error %q does not mention book_id", args, msg)
		}
	}
	if login.attempts != 0 {
		t.Errorf("connected %d times for ids that are not books", login.attempts)
	}
}

func TestAddBookLeavesABookInTheLibraryAlone(t *testing.T) {
	for shelf, status := range map[string]model.Status{
		"want_to_read": 1, "currently_reading": 2, "read": 3, "paused": 4, "did_not_finish": 5, "ignored": 6,
	} {
		for name, seeds := range map[string][]seed{
			"cached":        {onShelf(1, status, "Dune")},
			"not cached":    nil,
			"cached stale":  {onShelf(1, status%6+1, "Dune")},
			"never fetched": {onShelf(2, model.StatusRead, "Emma")},
		} {
			t.Run(shelf+" "+name, func(t *testing.T) {
				hc := newLibrary()
				hc.shelves[1] = status
				cs := connectOnline(t, &hardcoverLogin{hc: hc}, seeds...)

				got, res := add(t, cs, 1)

				assertAdded(t, got, res, false, "Dune", shelf)
				if slices.Contains(hc.calls, "insert") || hc.shelves[1] != status {
					t.Errorf("the library was changed: sent %v, now on %v", hc.calls, hc.shelves[1])
				}
				if name == "cached" {
					assertSent(t, hc, "lookup")
				}
				if !shelfHolds(t, cs, shelf, 1) {
					t.Error("list_library disagrees with the shelf reported")
				}
			})
		}
	}
}

// Hardcover decides, not a cache left over from before the book was removed.
func TestAddBookAddsABookOnlyTheCacheStillHas(t *testing.T) {
	hc := newLibrary()
	cs := connectOnline(t, &hardcoverLogin{hc: hc}, onShelf(1, model.StatusRead, "Dune"))

	got, res := add(t, cs, 1)

	assertAdded(t, got, res, true, "Dune", "want_to_read")
	if !shelfHolds(t, cs, "want_to_read", 1) || shelfHolds(t, cs, "read", 1) {
		t.Error("the local library still has the book where it was")
	}
}

func TestAddBookWarnsWhenTheCacheCouldNotBeRefreshed(t *testing.T) {
	for name, tc := range map[string]struct {
		onHardcover bool
		calls       []string
	}{
		"after adding":           {false, []string{"lookup", "insert", "list"}},
		"already in the library": {true, []string{"lookup", "list"}},
	} {
		t.Run(name, func(t *testing.T) {
			hc := newLibrary()
			hc.listErr = errors.New("hc_pat_secret")
			if tc.onHardcover {
				hc.shelves[1] = model.StatusWantToRead
			}
			cs := connectOnline(t, &hardcoverLogin{hc: hc})

			got, res := add(t, cs, 1)

			assertAdded(t, got, res, !tc.onHardcover, "Dune", "want_to_read")
			if !strings.Contains(got.Warning, "oku sync") || strings.Contains(got.Warning, "secret") {
				t.Errorf("warning = %q", got.Warning)
			}
			assertSent(t, hc, tc.calls...)
		})
	}
}

func TestAddBookUnclearFailureIsSettledByCallingAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		lost bool // the insert took effect
	}{
		"answer lost":          {&api.NetworkError{Err: errors.New("reset")}, true},
		"request lost":         {&api.NetworkError{Err: errors.New("reset")}, false},
		"timed out":            {context.DeadlineExceeded, true},
		"server error":         {&api.NetworkError{Err: &api.StatusError{Code: http.StatusBadGateway}}, true},
		"request timeout":      {&api.StatusError{Code: http.StatusRequestTimeout}, true},
		"unreadable answer":    {errors.New("graphql: something"), true},
		"cancelled on the way": {context.Canceled, true},
	} {
		t.Run(name, func(t *testing.T) {
			hc := newLibrary()
			hc.insertErr, hc.lost = tc.err, tc.lost
			cs := connectOnline(t, &hardcoverLogin{hc: hc})

			_, res := add(t, cs, 1)
			msg := errorText(t, res)
			for _, want := range []string{"not known whether", "Wait about a minute", "add_book again", "same book_id"} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not say %q", msg, want)
				}
			}
			if strings.Contains(msg, "othing was changed") {
				t.Errorf("error %q claims to know", msg)
			}
			assertSent(t, hc, "lookup", "insert")

			hc.insertErr = nil
			got, res := add(t, cs, 1)
			assertAdded(t, got, res, !tc.lost, "Dune", "want_to_read")
			if !shelfHolds(t, cs, "want_to_read", 1) {
				t.Error("list_library does not have the book the second call reported")
			}
		})
	}
}

func TestAddBookFailuresThatChangedNothingSaySo(t *testing.T) {
	limited := &api.NetworkError{Err: &api.StatusError{Code: http.StatusTooManyRequests}}
	offline := &api.NetworkError{Err: errors.New("no route")}
	for name, tc := range map[string]struct {
		login          error
		lookup, insert error
		merged         int
		id             int
		want           string
	}{
		"logged out":                {login: errors.New("no token found; run: oku auth login"), id: 1, want: "oku auth login"},
		"login rejected":            {lookup: &api.StatusError{Code: http.StatusUnauthorized}, id: 1, want: "run the login remedy"},
		"rate limited in the check": {lookup: limited, id: 1, want: "Wait"},
		"no network in the check":   {lookup: offline, id: 1, want: "could not be reached"},
		"rate limited in the add":   {insert: limited, id: 1, want: "Wait"},
		"add not allowed":           {insert: &api.StatusError{Code: http.StatusForbidden, APIError: "insufficient_scope", Scope: "write:library"}, id: 1, want: "write:library"},
		"add refused":               {insert: &api.RefusedError{Reason: "hc_pat_secret"}, id: 1, want: "Hardcover refused"},
		"add never sent":            {insert: fmt.Errorf("%w: %w", api.ErrNotSent, context.DeadlineExceeded), id: 1, want: "could not be reached"},
		"no such book":              {id: 99, want: "search_books"},
		"merged book":               {merged: 2, id: 1, want: "book_id 2"},
	} {
		t.Run(name, func(t *testing.T) {
			hc := newLibrary()
			hc.lookupErr, hc.insertErr = tc.lookup, tc.insert
			if tc.merged != 0 {
				hc.merged[tc.id] = tc.merged
			}
			cs := connectOnline(t, &hardcoverLogin{hc: hc, err: tc.login})

			_, res := add(t, cs, tc.id)
			msg := errorText(t, res)

			if !strings.Contains(msg, "othing was changed") || !strings.Contains(msg, tc.want) {
				t.Errorf("error %q, want nothing changed and %q", msg, tc.want)
			}
			if strings.Contains(msg, "secret") || strings.Contains(msg, "not known whether") {
				t.Errorf("error = %q", msg)
			}
			if tc.insert == nil && slices.Contains(hc.calls, "insert") {
				t.Error("an insert was sent")
			}
			if len(hc.shelves) != 0 {
				t.Errorf("the library was changed: %v", hc.shelves)
			}
		})
	}
}

// An assistant can send the same call twice at once; checking first helps
// only if the second check waits for the first insert.
func TestAddBookAtOnceAddsOnce(t *testing.T) {
	hc := newLibrary()
	hc.slow = 50 * time.Millisecond
	cs := connectOnline(t, &hardcoverLogin{hc: hc})

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "add_book", Arguments: map[string]any{"book_id": 1}})
			if err != nil || res.IsError {
				t.Errorf("add_book: %v %+v", err, res)
			}
		})
	}
	wg.Wait()

	inserts := 0
	for _, c := range hc.calls {
		if c == "insert" {
			inserts++
		}
	}
	if inserts != 1 {
		t.Errorf("sent %d inserts, want 1: %v", inserts, hc.calls)
	}
}

func TestOnlyAddBookIsListedAsMakingChanges(t *testing.T) {
	res, err := connect(t).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range res.Tools {
		a := tool.Annotations
		if tool.Name != "add_book" {
			if !a.ReadOnlyHint {
				t.Errorf("%s is not declared read-only", tool.Name)
			}
			continue
		}
		found = true
		if a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint || a.IdempotentHint || a.OpenWorldHint == nil || !*a.OpenWorldHint {
			t.Errorf("add_book annotations = %+v, want an additive change to the open world, not to be repeated freely", a)
		}
		for _, want := range []string{"search_books", "want-to-read", "never moves", "wait about a minute"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("description does not say %q: %s", want, tool.Description)
			}
		}
	}
	if !found {
		t.Error("add_book is not listed")
	}
}

// Why the assistant is told to wait: an insert Hardcover has not finished is
// invisible to the check, and calling again too soon adds the book twice.
func TestAddBookCalledAgainTooSoonCannotSeeTheFirstAdd(t *testing.T) {
	for name, tc := range map[string]struct {
		lag  int // checks made before the first insert has landed
		sent []string
	}{
		"at once":       {1, []string{"lookup", "insert", "lookup", "insert"}},
		"after waiting": {0, []string{"lookup", "insert", "lookup", "list"}},
	} {
		t.Run(name, func(t *testing.T) {
			hc := newLibrary()
			hc.insertErr, hc.lost, hc.lag = &api.NetworkError{Err: errors.New("timeout")}, true, tc.lag
			cs := connectOnline(t, &hardcoverLogin{hc: hc})

			for range 2 {
				add(t, cs, 1)
			}

			assertSent(t, hc, tc.sent...)
		})
	}
}

func TestAddBookFindsABookUnderItsOldID(t *testing.T) {
	hc := newLibrary()
	hc.merged[1] = 2
	hc.shelves[1] = model.StatusRead
	cs := connectOnline(t, &hardcoverLogin{hc: hc})

	got, res := add(t, cs, 2)

	assertAdded(t, got, res, false, "Emma", "read")
	if got.BookID != 1 || got.Warning != "" || !shelfHolds(t, cs, "read", got.BookID) {
		t.Errorf("result = %+v, want the id list_library knows the book by", got)
	}
	assertSent(t, hc, "lookup", "list")
}

func TestAddBookWarnsWhenTheShelfCameBackWithoutTheBook(t *testing.T) {
	for name, onHardcover := range map[string]bool{"after adding": false, "already in the library": true} {
		t.Run(name, func(t *testing.T) {
			hc := newLibrary()
			hc.listLags = true
			if onHardcover {
				hc.shelves[1] = model.StatusWantToRead
			}
			cs := connectOnline(t, &hardcoverLogin{hc: hc})

			got, res := add(t, cs, 1)

			assertAdded(t, got, res, !onHardcover, "Dune", "want_to_read")
			if !strings.Contains(got.Warning, "oku sync") {
				t.Errorf("warning = %q, though list_library lacks the book", got.Warning)
			}
		})
	}
}

func TestAddBookKeepsBooksOutOfAnotherAccountsLibrary(t *testing.T) {
	hc := newLibrary()
	hc.user = 2
	cs := connectOnline(t, &hardcoverLogin{hc: hc}, onShelf(2, model.StatusWantToRead, "Emma"))

	got, res := add(t, cs, 1)

	assertAdded(t, got, res, true, "Dune", "want_to_read")
	for _, want := range []string{"different login", "oku sync", "same login as this server"} {
		if !strings.Contains(got.Warning, want) {
			t.Errorf("warning %q does not say %q", got.Warning, want)
		}
	}
	if shelfHolds(t, cs, "want_to_read", 1) || !shelfHolds(t, cs, "want_to_read", 2) {
		t.Error("the other account's cached shelf was changed")
	}
	assertSent(t, hc, "lookup", "insert")
}
