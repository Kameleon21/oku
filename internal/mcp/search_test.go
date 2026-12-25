package mcp_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/config"
	okumcp "github.com/Kameleon21/oku/internal/mcp"
	"github.com/Kameleon21/oku/internal/model"
	"github.com/Kameleon21/oku/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeHardcover answers the calls a search makes. Any other call hits the nil
// embedded interface and panics.
type fakeHardcover struct {
	app.Hardcover
	hits  []api.TypesenseBookDoc
	books map[int]api.APIBook // what the follow-up lookup by id knows
	err   error               // fails the search

	mu      sync.Mutex
	queries []string
}

func (f *fakeHardcover) SearchBooks(_ context.Context, query string, perPage int, _ model.SearchMode) ([]api.TypesenseBookDoc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	if f.err != nil {
		return nil, fmt.Errorf("SearchBooks: %w", f.err)
	}
	return f.hits[:min(perPage, len(f.hits))], nil
}

func (f *fakeHardcover) GetBookRatingsByIDs(context.Context, []int) (map[int]api.APIBook, error) {
	return f.books, nil
}

// hardcoverLogin stands in for the login the oku command supplies: hc is the
// client a connection gets, and err, when set, is why there is none.
type hardcoverLogin struct {
	hc       app.Hardcover
	err      error
	mu       sync.Mutex
	attempts int
}

// connectOnline is connect with a Hardcover login behind the network tools.
func connectOnline(t *testing.T, login *hardcoverLogin, seeds ...seed) *sdk.ClientSession {
	t.Helper()
	db, err := store.New(filepath.Join(t.TempDir(), "oku.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range seeds {
		if err := s.add(db); err != nil {
			t.Fatal(err)
		}
	}
	a := app.New(nil, db, config.Defaults())
	t.Cleanup(func() { a.Close() })
	return serveLogin(t, a, okumcp.Login{
		Connect: func() (okumcp.Online, error) {
			login.mu.Lock()
			defer login.mu.Unlock()
			login.attempts++
			if login.err != nil {
				return nil, login.err
			}
			return a.WithHardcover(login.hc), nil
		},
		RejectedHint: func(error) string { return "Hint: run the login remedy" },
	})
}

type searchResults struct {
	Results []map[string]any `json:"results"`
}

func hit(id int, title string, authors ...string) api.TypesenseBookDoc {
	return api.TypesenseBookDoc{ID: api.FlexibleInt(id), Title: title, AuthorNames: authors, Rating: 4.2, Ratings: 900}
}

func TestSearchBooksDescribesEachResult(t *testing.T) {
	released := "1965-08-01"
	hc := &fakeHardcover{
		hits:  []api.TypesenseBookDoc{hit(1, "Dune", "Frank Herbert", "Brian Herbert"), hit(2, "Dune Atlas")},
		books: map[int]api.APIBook{1: {ID: 1, ReleaseDate: &released, Rating: 4.2}},
	}
	mine := onShelf(1, model.StatusRead, "Dune")
	mine.Review = "private words"
	cs := connectOnline(t, &hardcoverLogin{hc: hc}, mine)

	var got searchResults
	call(t, cs, "search_books", map[string]any{"query": "  dune  "}, &got)

	// The whole objects: a field too many would be data that must not leave.
	want := "[map[author:Frank Herbert, Brian Herbert book_id:1 shelf:read title:Dune year:1965]" +
		" map[author: book_id:2 title:Dune Atlas]]"
	if s := fmt.Sprint(got.Results); s != want {
		t.Errorf("results =\n%s\nwant\n%s", s, want)
	}
	if len(hc.queries) != 1 || hc.queries[0] != "dune" {
		t.Errorf("queries sent = %q, want the trimmed one once", hc.queries)
	}
}

func TestSearchBooksNamesEachShelfAsListLibraryDoes(t *testing.T) {
	hc := &fakeHardcover{}
	var seeds []seed
	for i, status := range model.AllStatuses {
		hc.hits = append(hc.hits, hit(i+1, "Book"))
		seeds = append(seeds, onShelf(i+1, status, "Book"))
	}
	cs := connectOnline(t, &hardcoverLogin{hc: hc}, seeds...)

	var got searchResults
	call(t, cs, "search_books", map[string]any{"query": "book"}, &got)

	want := []string{"want_to_read", "currently_reading", "read", "paused", "did_not_finish", "ignored"}
	if len(got.Results) != len(want) {
		t.Fatalf("got %d results, want %d", len(got.Results), len(want))
	}
	for i, r := range got.Results {
		if r["shelf"] != want[i] {
			t.Errorf("result %d shelf = %v, want %s", i, r["shelf"], want[i])
		}
	}
}

func TestSearchBooksWithNoMatchIsAnEmptyList(t *testing.T) {
	cs := connectOnline(t, &hardcoverLogin{hc: &fakeHardcover{}})

	var got searchResults
	res := call(t, cs, "search_books", map[string]any{"query": "zzz"}, &got)

	if res.IsError || got.Results == nil || len(got.Results) != 0 {
		t.Errorf("no match = %+v (error %v), want an empty list", got.Results, res.IsError)
	}
}

func TestSearchBooksLimit(t *testing.T) {
	hc := &fakeHardcover{}
	for id := 1; id <= 40; id++ {
		hc.hits = append(hc.hits, hit(id, "Book"))
	}
	cs := connectOnline(t, &hardcoverLogin{hc: hc})

	for _, tc := range []struct {
		limit any
		want  int
	}{{nil, 10}, {1, 1}, {25, 25}} {
		args := map[string]any{"query": "book"}
		if tc.limit != nil {
			args["limit"] = tc.limit
		}
		var got searchResults
		call(t, cs, "search_books", args, &got)
		if len(got.Results) != tc.want {
			t.Errorf("limit %v: got %d results, want %d", tc.limit, len(got.Results), tc.want)
		}
	}
}

func TestSearchBooksRefusesBadInputBeforeConnecting(t *testing.T) {
	login := &hardcoverLogin{hc: &fakeHardcover{}}
	cs := connectOnline(t, login)

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"query": "dune", "limit": 0}, "between 1 and 25"},
		{map[string]any{"query": "dune", "limit": -1}, "between 1 and 25"},
		{map[string]any{"query": "dune", "limit": 26}, "between 1 and 25"},
		{map[string]any{"query": ""}, "query"},
		{map[string]any{"query": " \n"}, "query"},
		{nil, "query"},
	} {
		if msg := errorText(t, call(t, cs, "search_books", tc.args, nil)); !strings.Contains(msg, tc.want) {
			t.Errorf("%v: error %q does not mention %q", tc.args, msg, tc.want)
		}
	}
	if login.attempts != 0 {
		t.Errorf("connected %d times for calls that could not succeed", login.attempts)
	}
}

func TestSearchBooksWorksOnceTheUserLogsIn(t *testing.T) {
	login := &hardcoverLogin{
		hc:  &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}},
		err: errors.New("no token found; run: oku auth login"),
	}
	cs := connectOnline(t, login, onShelf(1, model.StatusRead, "Dune"))

	for range 2 {
		if msg := errorText(t, call(t, cs, "search_books", map[string]any{"query": "dune"}, nil)); !strings.Contains(msg, "oku auth login") {
			t.Errorf("error %q does not name the login command", msg)
		}
	}
	var shelf library
	if res := call(t, cs, "list_library", map[string]any{"status": "read"}, &shelf); res.IsError || len(shelf.Books) != 1 {
		t.Errorf("list_library while logged out = %+v", res.Content)
	}

	login.mu.Lock()
	login.err = nil
	login.mu.Unlock()
	var got searchResults
	for range 2 {
		if res := call(t, cs, "search_books", map[string]any{"query": "dune"}, &got); res.IsError || len(got.Results) != 1 {
			t.Fatalf("search after logging in = %+v", res.Content)
		}
	}
	// Two failures, then one connection that both later searches share.
	if login.attempts != 3 {
		t.Errorf("connected %d times, want 3", login.attempts)
	}
}

func TestSearchBooksAtOnceShareOneConnection(t *testing.T) {
	login := &hardcoverLogin{hc: &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}}}
	cs := connectOnline(t, login)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "search_books", Arguments: map[string]any{"query": "dune"}})
			if err != nil || res.IsError {
				t.Errorf("concurrent search failed: %v %+v", err, res)
			}
		})
	}
	wg.Wait()

	if login.attempts != 1 {
		t.Errorf("connected %d times, want 1", login.attempts)
	}
}

// failing connects to a Hardcover whose searches fail with err, and returns
// what the tool says about it.
func failing(t *testing.T, err error) string {
	t.Helper()
	cs := connectOnline(t, &hardcoverLogin{hc: &fakeHardcover{err: err}})
	return errorText(t, call(t, cs, "search_books", map[string]any{"query": "dune"}, nil))
}

func TestSearchBooksExplainsHardcoverFailures(t *testing.T) {
	const secret = "hc_pat_secret"
	status := func(code int) *api.StatusError { return &api.StatusError{Code: code, Body: secret} }

	for name, tc := range map[string]struct {
		err  error
		want []string
	}{
		// The client reports an exhausted 429 as a network error too.
		"rate limited": {&api.NetworkError{Err: status(http.StatusTooManyRequests)}, []string{"rate limit", "Wait", "do not retry immediately"}},
		"no network":   {&api.NetworkError{Err: errors.New("dial tcp: " + secret)}, []string{"could not be reached"}},
		"server down":  {&api.NetworkError{Err: status(http.StatusServiceUnavailable)}, []string{"could not be reached"}},
		"rejected":     {status(http.StatusUnauthorized), []string{"login", "run the login remedy"}},
		"no permission": {&api.StatusError{Code: http.StatusForbidden, APIError: "insufficient_scope", Scope: "read:catalog", Remedy: "Run the scope remedy"},
			[]string{"read:catalog", "Run the scope remedy"}},
		"anything else": {errors.New("parse " + secret), []string{"Hardcover"}},
	} {
		t.Run(name, func(t *testing.T) {
			msg := failing(t, tc.err)
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not say %q", msg, want)
				}
			}
			if strings.Contains(msg, secret) {
				t.Errorf("error passes on the raw failure: %q", msg)
			}
		})
	}
}

// A rejected login is replaced by logging in again, which the server only
// sees if it stops using the client that holds the old token.
func TestSearchBooksReconnectsAfterARejectedLogin(t *testing.T) {
	login := &hardcoverLogin{hc: &fakeHardcover{err: &api.StatusError{Code: http.StatusUnauthorized}}}
	cs := connectOnline(t, login)
	errorText(t, call(t, cs, "search_books", map[string]any{"query": "dune"}, nil))

	login.mu.Lock()
	login.hc = &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}}
	login.mu.Unlock()

	var got searchResults
	if res := call(t, cs, "search_books", map[string]any{"query": "dune"}, &got); res.IsError || len(got.Results) != 1 {
		t.Errorf("search after logging in again = %+v", res.Content)
	}
}

func TestSearchBooksIsListedAsReadOnlyAndOpenWorld(t *testing.T) {
	cs := connect(t)
	assertReadOnly(t, cs, "search_books")

	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		open := tool.Annotations.OpenWorldHint
		if want := tool.Name == "search_books"; open == nil || *open != want {
			t.Errorf("%s: openWorldHint = %v, want %v", tool.Name, open, want)
		}
	}
}
