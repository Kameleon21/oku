package mcp_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

	booksErr error         // fails the lookup by id
	user     int           // the account signed in; 0 stands for cacheOwner
	userErr  error         // fails the lookup of that account
	hang     chan struct{} // when set, a search closes it and waits to be cancelled

	mu        sync.Mutex
	queries   []string
	userCalls int
	deadlines []time.Time // of each request, zero when it had none
}

func (f *fakeHardcover) SearchBooks(ctx context.Context, query string, perPage int, _ model.SearchMode) ([]api.TypesenseBookDoc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	deadline, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, deadline)
	if f.hang != nil {
		close(f.hang)
		<-ctx.Done()
		f.hang = nil
		return nil, ctx.Err()
	}
	if f.err != nil {
		return nil, fmt.Errorf("SearchBooks: %w", f.err)
	}
	return f.hits[:min(perPage, len(f.hits))], nil
}

func (f *fakeHardcover) GetBookRatingsByIDs(ctx context.Context, _ []int) (map[int]api.APIBook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	deadline, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, deadline)
	return f.books, f.booksErr
}

// cacheOwner is the account the seeded library belongs to unless a test says
// otherwise.
const cacheOwner = 1

func (f *fakeHardcover) GetMe(context.Context) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userCalls++
	return cmp.Or(f.user, cacheOwner), "reader", f.userErr
}

// ownedBy records whose library is cached, as signing in and syncing do.
type ownedBy string

func (o ownedBy) add(db *store.Store) error { return db.SetState("user_id", string(o)) }

// hardcoverLogin stands in for the login the oku command supplies: hc is the
// client a connection gets, and err, when set, is why there is none. Like the
// real one it keeps a connection until the login, here hc, changes.
type hardcoverLogin struct {
	hc       app.Hardcover
	online   *app.App
	onlineHC app.Hardcover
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
	for _, s := range append([]seed{ownedBy(fmt.Sprint(cacheOwner))}, seeds...) {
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
			if login.online == nil || login.onlineHC != login.hc {
				login.online, login.onlineHC = a.WithHardcover(login.hc), login.hc
			}
			return login.online, nil
		},
		Hint: func(error) string { return "Hint: run the login remedy" },
	})
}

type searchResults struct {
	Note    string           `json:"note"`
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
	cs := connectOnline(t, &hardcoverLogin{hc: hc}, append(everyShelfSynced(), mine)...)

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
	seeds := everyShelfSynced()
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

	// The login is asked for before every search, so logging out counts too.
	login.mu.Lock()
	login.err = errors.New("no token found; run: oku auth login")
	login.mu.Unlock()
	if msg := errorText(t, call(t, cs, "search_books", map[string]any{"query": "dune"}, nil)); !strings.Contains(msg, "oku auth login") {
		t.Errorf("search after logging out: error %q does not name the login command", msg)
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
		"no user":      {fmt.Errorf("GetMe: %w", &api.AuthError{}), []string{"login", "run the login remedy"}},
		"timed out":    {context.DeadlineExceeded, []string{"could not be reached"}},
		"forbidden":    {status(http.StatusForbidden), []string{"permission", "run the login remedy"}},
		"unnamed permission": {&api.StatusError{Code: http.StatusForbidden, APIError: "insufficient_scope", Remedy: "Run the scope remedy"},
			[]string{"permission", "Run the scope remedy"}},
		"unknown permission": {&api.StatusError{Code: http.StatusForbidden, APIError: "insufficient_scope", Scope: secret + " read:journal:" + secret, Remedy: "Run the scope remedy"},
			[]string{"read:journal", "Run the scope remedy"}},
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

func TestSearchBooksIsListedAsReadOnlyAndOpenWorld(t *testing.T) {
	cs := connect(t)
	assertReadOnly(t, cs, "search_books")

	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		open := tool.Annotations.OpenWorldHint
		if want := tool.Name == "search_books" || tool.Name == "add_book"; open == nil || *open != want {
			t.Errorf("%s: openWorldHint = %v, want %v", tool.Name, open, want)
		}
	}
}

func TestSearchBooksSaysWhenYearsCouldNotBeLoaded(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		wait bool
	}{
		"rate limited": {&api.NetworkError{Err: &api.StatusError{Code: http.StatusTooManyRequests}}, true},
		"other":        {errors.New("hc_pat_secret"), false},
	} {
		t.Run(name, func(t *testing.T) {
			hc := &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}, booksErr: tc.err}
			cs := connectOnline(t, &hardcoverLogin{hc: hc}, everyShelfSynced()...)

			var got searchResults
			res := call(t, cs, "search_books", map[string]any{"query": "dune"}, &got)

			if res.IsError || len(got.Results) != 1 {
				t.Fatalf("the results were lost with the years: %+v", res.Content)
			}
			if !strings.Contains(got.Note, "years could not be loaded") || strings.Contains(got.Note, "secret") {
				t.Errorf("note = %q", got.Note)
			}
			if waits := strings.Contains(got.Note, "Wait"); waits != tc.wait {
				t.Errorf("note %q says to wait: %v, want %v", got.Note, waits, tc.wait)
			}
		})
	}
}

func TestSearchBooksHasOneDeadlineForTheWholeCall(t *testing.T) {
	hc := &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}}
	cs := connectOnline(t, &hardcoverLogin{hc: hc})
	before := time.Now()

	call(t, cs, "search_books", map[string]any{"query": "dune"}, &searchResults{})

	if len(hc.deadlines) != 2 || !hc.deadlines[0].Equal(hc.deadlines[1]) {
		t.Fatalf("deadlines = %v, want the same one for both requests", hc.deadlines)
	}
	if left := hc.deadlines[0].Sub(before); left <= 0 || left > 25*time.Second {
		t.Errorf("the call may take %v", left)
	}
}

// everyShelfSynced stamps all six shelves.
func everyShelfSynced() []seed {
	var seeds []seed
	for _, status := range model.AllStatuses {
		seeds = append(seeds, synced{status, time.Date(2026, 9, 2, 8, 30, 0, 0, time.UTC)})
	}
	return seeds
}

func TestSearchBooksSaysWhenShelvesWereNeverSynced(t *testing.T) {
	for name, tc := range map[string]struct {
		seeds []seed
		want  []string // all of these in the note; none means no note
	}{
		"never":      {nil, []string{"unavailable", "oku sync"}},
		"one synced": {[]seed{synced{model.StatusRead, time.Now()}}, []string{"want_to_read, currently_reading, paused, did_not_finish, ignored", "oku sync"}},
		"all synced": {everyShelfSynced(), nil},
	} {
		t.Run(name, func(t *testing.T) {
			hc := &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}}
			cs := connectOnline(t, &hardcoverLogin{hc: hc}, tc.seeds...)

			var got searchResults
			call(t, cs, "search_books", map[string]any{"query": "dune"}, &got)

			if len(tc.want) == 0 && got.Note != "" {
				t.Errorf("note = %q on a synced library", got.Note)
			}
			for _, want := range tc.want {
				if !strings.Contains(got.Note, want) {
					t.Errorf("note %q does not say %q", got.Note, want)
				}
			}
		})
	}
}

func TestSearchBooksStopsWhenTheAssistantCancels(t *testing.T) {
	hang := make(chan struct{})
	hc := &fakeHardcover{hits: []api.TypesenseBookDoc{hit(1, "Dune")}, hang: hang}
	cs := connectOnline(t, &hardcoverLogin{hc: hc})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-hang
		cancel()
	}()
	_, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "search_books", Arguments: map[string]any{"query": "dune"}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled call: err = %v, want context.Canceled", err)
	}

	// The fake holds its lock until the cancellation reaches it, so this
	// answers only if it did, and long before the deadline.
	start := time.Now()
	var got searchResults
	if res := call(t, cs, "search_books", map[string]any{"query": "dune"}, &got); res.IsError || len(got.Results) != 1 {
		t.Errorf("search after a cancelled one = %+v", res.Content)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the cancelled search ran on for %v", took)
	}
}

// The cache is the library of whoever synced last, which need not be the
// account the server is signed in to.
func TestSearchBooksShowsShelvesOfTheSignedInAccountOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		owner  ownedBy
		synced bool
		hc     *fakeHardcover
		shelf  any      // of the one result, nil when absent
		note   []string // what the note says; none means no note
	}{
		"same account":     {"1", true, &fakeHardcover{user: 1}, "read", nil},
		"another account":  {"1", true, &fakeHardcover{user: 2}, nil, []string{"different Hardcover account", "oku sync"}},
		"owner unknown":    {"", true, &fakeHardcover{user: 1}, nil, []string{"different Hardcover account", "oku sync"}},
		"lookup fails":     {"1", true, &fakeHardcover{userErr: errors.New("hc_pat_secret")}, nil, []string{"could not check"}},
		"never synced":     {"", false, &fakeHardcover{user: 1}, nil, []string{"never been synced", "oku sync"}},
		"theirs, unsynced": {"2", false, &fakeHardcover{user: 1}, nil, []string{"never been synced", "oku sync"}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.hc.hits = []api.TypesenseBookDoc{hit(1, "Dune")}
			seeds := []seed{tc.owner, onShelf(1, model.StatusRead, "Dune")}
			if tc.synced {
				seeds = append(seeds, everyShelfSynced()...)
			}
			cs := connectOnline(t, &hardcoverLogin{hc: tc.hc}, seeds...)

			for range 2 {
				var got searchResults
				res := call(t, cs, "search_books", map[string]any{"query": "dune"}, &got)

				if res.IsError || len(got.Results) != 1 {
					t.Fatalf("search = %+v", res.Content)
				}
				if got.Results[0]["shelf"] != tc.shelf {
					t.Errorf("shelf = %v, want %v", got.Results[0]["shelf"], tc.shelf)
				}
				if len(tc.note) == 0 && got.Note != "" {
					t.Errorf("note = %q, want none", got.Note)
				}
				for _, want := range tc.note {
					if !strings.Contains(got.Note, want) {
						t.Errorf("note %q does not say %q", got.Note, want)
					}
				}
				if strings.Contains(got.Note, "secret") || strings.Count(got.Note, "oku sync") > 1 {
					t.Errorf("note = %q", got.Note)
				}
			}

			// Nothing to compare costs nothing; a failure is tried again.
			want := 1
			if tc.owner == "" || !tc.synced {
				want = 0
			} else if tc.hc.userErr != nil {
				want = 2
			}
			if tc.hc.userCalls != want {
				t.Errorf("looked the account up %d times in two searches, want %d", tc.hc.userCalls, want)
			}

			// A tool that only reads leaves the other account's library be.
			var shelf library
			call(t, cs, "list_library", map[string]any{"status": "read"}, &shelf)
			if len(shelf.Books) != 1 {
				t.Errorf("cached shelf = %+v, want Dune kept", shelf.Books)
			}
		})
	}
}

func TestSearchBooksChecksTheAccountAgainAfterALoginChange(t *testing.T) {
	hits := []api.TypesenseBookDoc{hit(1, "Dune")}
	login := &hardcoverLogin{hc: &fakeHardcover{hits: hits, user: 1}}
	cs := connectOnline(t, login, append(everyShelfSynced(), onShelf(1, model.StatusRead, "Dune"))...)

	for _, tc := range []struct {
		user  int
		shelf any
	}{{1, "read"}, {2, nil}, {1, "read"}} {
		login.mu.Lock()
		login.hc = &fakeHardcover{hits: hits, user: tc.user}
		login.mu.Unlock()

		var got searchResults
		call(t, cs, "search_books", map[string]any{"query": "dune"}, &got)
		if len(got.Results) != 1 || got.Results[0]["shelf"] != tc.shelf {
			t.Errorf("signed in as %d: results = %v, want shelf %v", tc.user, got.Results, tc.shelf)
		}
	}
}
