package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/model"
)

var (
	// ErrAddUnconfirmed reports an add that was sent but not answered
	// clearly, so the book may or may not be in the library now.
	// AddWantToRead can be called again: it checks first.
	ErrAddUnconfirmed = errors.New("Hardcover did not confirm whether the book was added")

	// ErrNoSuchBook reports a book ID Hardcover does not have.
	ErrNoSuchBook = errors.New("no such book on Hardcover")

	// ErrAddRefused reports Hardcover declining to add a book.
	ErrAddRefused = errors.New("Hardcover refused to add the book")
)

// MergedBookError reports a book ID that is a duplicate of another book.
// Adding it could double a book the library has under the other ID.
type MergedBookError struct {
	ID, Into int
}

func (e *MergedBookError) Error() string {
	return fmt.Sprintf("book %d was merged into book %d on Hardcover", e.ID, e.Into)
}

// addCheckTimeout bounds the check before an add, which the client retries,
// so a slow one does not leave the insert too little time to be answered.
const addCheckTimeout = 15 * time.Second

// addMu keeps adds in this process apart: two at once for the same book would
// both find it missing and both insert it.
var addMu sync.Mutex

// AddWantToRead puts a book on the want-to-read shelf unless it is already in
// the user's library, in which case it changes nothing on Hardcover and
// reports the shelf the book is on. Unlike ChangeStatus it never moves a
// book, never reads a bookID of 0 as the active book, and asks Hardcover
// rather than the cache, which may be stale or empty.
//
// An add takes 3 requests: the check, the insert and the re-read of the
// want-to-read shelf that fills the cache. Hardcover counts every top-level
// field, which makes it 6 (3, 1 and 2) of the 60 a minute a free account has.
// A book already in the library takes the check alone when the cache agrees.
//
// The insert is sent once. An error wrapping ErrAddUnconfirmed means it may
// have worked; one wrapping ErrCacheRefresh comes with a valid result, and
// only the cache is behind. After any other error nothing was changed.
func (a *App) AddWantToRead(ctx context.Context, bookID int) (model.AddResult, error) {
	if bookID <= 0 {
		return model.AddResult{}, fmt.Errorf("invalid book ID: %d", bookID)
	}
	if err := a.requireOnline(); err != nil {
		return model.AddResult{}, err
	}
	addMu.Lock()
	defer addMu.Unlock()

	checkCtx, cancel := context.WithTimeout(ctx, addCheckTimeout)
	defer cancel()
	entry, err := a.hc.LibraryEntry(checkCtx, bookID)
	if err != nil {
		return model.AddResult{}, fmt.Errorf("check the library: %w", err)
	}

	var result model.AddResult
	if entry.Book != nil {
		result.Title = entry.Book.Title
	}
	if entry.StatusID != nil {
		result.Status = model.Status(*entry.StatusID)
		return result, a.cacheShelfOf(ctx, bookID, result.Status)
	}
	if entry.Book == nil {
		return model.AddResult{}, fmt.Errorf("book %d: %w", bookID, ErrNoSuchBook)
	}
	if into := entry.Book.CanonicalID; into != nil && *into != bookID {
		return model.AddResult{}, &MergedBookError{ID: bookID, Into: *into}
	}

	err = a.addToLibrary(ctx, bookID, model.StatusWantToRead)
	if err != nil && !errors.Is(err, ErrCacheRefresh) {
		return model.AddResult{}, addFailure(err)
	}
	result.Added, result.Status = true, model.StatusWantToRead
	return result, err
}

// cacheShelfOf re-reads the shelf Hardcover has a book on when the cache has
// it elsewhere or not at all. That is how a book whose add went unconfirmed
// reaches the cache once a second call finds it.
func (a *App) cacheShelfOf(ctx context.Context, bookID int, status model.Status) error {
	ub, err := a.store.GetUserBookByBookID(bookID)
	if err != nil {
		return cacheRefreshed(err)
	}
	if ub != nil && ub.StatusID == status || !slices.Contains(model.AllStatuses, status) {
		return nil
	}
	return cacheRefreshed(a.syncStatus(ctx, status))
}

// addFailure tells an insert that certainly did nothing from one that may
// have worked. Only a clear refusal counts as the former; everything else,
// a GraphQL error included, can follow an insert that went through.
func addFailure(err error) error {
	var refused *api.RefusedError
	if errors.As(err, &refused) {
		return fmt.Errorf("%w: %w", ErrAddRefused, err)
	}
	var status *api.StatusError
	clientError := errors.As(err, &status) && status.Code >= 400 && status.Code < 500 &&
		status.Code != http.StatusRequestTimeout
	if clientError || errors.Is(err, api.ErrNotSent) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrAddUnconfirmed, err)
}
