package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestLibraryEntry(t *testing.T) {
	for name, tc := range map[string]struct {
		body  string
		mine  *ShelvedBook // nil when not in the library
		title string
	}{
		"on a shelf":      {`{"permission_check":[],"me":[{"id":5,"user_books":[{"book_id":7,"status_id":3}]}],"books_by_pk":{"id":7,"title":"Dune","canonical_id":null}}`, &ShelvedBook{7, 3}, "Dune"},
		"under an old id": {`{"permission_check":[],"me":[{"id":5,"user_books":[{"book_id":4,"status_id":1}]}],"books_by_pk":{"id":7,"title":"Dune","canonical_id":null}}`, &ShelvedBook{4, 1}, "Dune"},
		"not in library":  {`{"permission_check":[],"me":[{"id":5,"user_books":[]}],"books_by_pk":{"id":7,"title":"Dune","canonical_id":null}}`, nil, "Dune"},
		"no such book":    {`{"permission_check":[],"me":[{"id":5,"user_books":[]}],"books_by_pk":null}`, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var query readerRequest
			c, srv := testClientForServer(func(w http.ResponseWriter, r *http.Request) {
				query = readReaderRequest(t, r)
				fmt.Fprintf(w, `{"data":%s}`, tc.body)
			})
			defer srv.Close()

			got, err := c.LibraryEntry(t.Context(), 7)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Shelved, tc.mine) || got.UserID != 5 {
				t.Errorf("entry = %+v of user %d, want %+v of user 5", got.Shelved, got.UserID, tc.mine)
			}
			if !strings.Contains(query.Query, "canonical_id: { _eq: $id }") {
				t.Errorf("the query does not look for merged duplicates: %s", query.Query)
			}
			if (got.Book == nil) != (tc.title == "") || got.Book != nil && got.Book.Title != tc.title {
				t.Errorf("book = %+v, want %q", got.Book, tc.title)
			}
			// Without the check, a token that may not read the library gets
			// an empty one, and the book would be inserted over an entry.
			if !strings.Contains(query.Query, "permission_check: user_books") || string(query.Variables["id"]) != "7" {
				t.Errorf("query = %s %s", query.Query, query.Variables)
			}
		})
	}
}

// "Not in the library" leads to an insert, so it has to be said, not implied.
func TestLibraryEntryRefusesAnAnswerWithoutTheLibrary(t *testing.T) {
	for _, me := range []string{`[{}]`, `[{"id":5}]`, `[{"id":5,"user_books":null}]`} {
		c, srv := testClientForServer(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"data":{"permission_check":[],"me":%s,"books_by_pk":{"id":7,"title":"Dune","canonical_id":null}}}`, me)
		})
		if got, err := c.LibraryEntry(t.Context(), 7); err == nil {
			t.Errorf("me = %s: read as %+v, want an error", me, got)
		}
		srv.Close()
	}
}

// An answer with both an error and a record means something was written.
func TestInsertUserBookErrorWithARecordIsNotARefusal(t *testing.T) {
	for _, record := range []string{`"id":100,"user_book":null`, `"id":null,"user_book":{"id":100}`} {
		c, srv := testClientForServer(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"data":{"insert_user_book":{%s,"error":"odd"}}}`, record)
		})
		var refused *RefusedError
		if _, err := c.InsertUserBook(t.Context(), 7, 1); err == nil || errors.As(err, &refused) {
			t.Errorf("%s: err = %v, want an error that is no refusal", record, err)
		}
		srv.Close()
	}
}

func TestLibraryEntryWithoutAUserIsARejectedLogin(t *testing.T) {
	c, srv := testClientForServer(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":{"permission_check":[],"me":[],"books_by_pk":null}}`)
	})
	defer srv.Close()
	if _, err := c.LibraryEntry(t.Context(), 7); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("err = %v, want ErrUnauthorized", err)
	}
}

// Through the production client, OAuth transport and all: whatever goes wrong
// with an insert, Hardcover sees it once.
func TestInsertUserBookIsSentOnce(t *testing.T) {
	for name, fail := range map[string]func(http.ResponseWriter){
		"server error": func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) },
		"rate limited": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		},
		"timed out":    func(w http.ResponseWriter) { w.WriteHeader(http.StatusRequestTimeout) },
		"unauthorized": func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) },
		"redirect": func(w http.ResponseWriter) {
			w.Header().Set("Location", "/again")
			w.WriteHeader(http.StatusTemporaryRedirect)
		},
		"graphql error": func(w http.ResponseWriter) { fmt.Fprint(w, `{"errors":[{"message":"webhook failed"}]}`) },
		"garbage":       func(w http.ResponseWriter) { fmt.Fprint(w, `<html>`) },
		"connection cut": func(w http.ResponseWriter) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var inserts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(readReaderRequest(t, r).Query, "insert_user_book") {
					fmt.Fprint(w, `{"data":{"me":[{"id":1,"username":"reader"}]}}`)
					return
				}
				inserts.Add(1)
				fail(w)
			}))
			defer srv.Close()
			c := newOAuthClientWithEndpoint(t.Context(), srv.URL, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
			// A connection that was used before is the one case in which
			// net/http resends requests by itself.
			if _, _, err := c.GetMe(t.Context()); err != nil {
				t.Fatal(err)
			}

			_, err := c.InsertUserBook(t.Context(), 7, 1)

			if err == nil || errors.Is(err, ErrNotSent) {
				t.Errorf("err = %v, want a failure after sending", err)
			}
			if n := inserts.Load(); n != 1 {
				t.Errorf("the insert was sent %d times, want 1", n)
			}
		})
	}
}

func TestInsertUserBookSaysWhenItWasRefusedOrNeverSent(t *testing.T) {
	var calls atomic.Int32
	c, srv := testClientForServer(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"data":{"insert_user_book":{"id":null,"user_book":null,"error":"no thanks"}}}`)
	})
	defer srv.Close()

	var refused *RefusedError
	if _, err := c.InsertUserBook(t.Context(), 7, 1); !errors.As(err, &refused) || refused.Reason != "no thanks" {
		t.Errorf("err = %v, want a RefusedError", err)
	}

	// The next request has to wait about a second for its turn.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.InsertUserBook(ctx, 7, 1); !errors.Is(err, ErrNotSent) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want ErrNotSent", err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("%d requests sent, want 1", n)
	}
}
