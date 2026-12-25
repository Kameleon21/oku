package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/model"
)

var (
	// ErrAddUnconfirmed reports an add that was sent but not answered
	// clearly, so the book may or may not be in the library now.
	// Hardcover may still be working on it, and a check made too soon would
	// miss it, so leave it a minute before calling AddWantToRead again.
	ErrAddUnconfirmed = errors.New("Hardcover did not confirm whether the book was added")

	// ErrNoSuchBook reports a book ID Hardcover does not have.
	ErrNoSuchBook = errors.New("no such book on Hardcover")

	// ErrAddRefused reports Hardcover declining to add a book.
	ErrAddRefused = errors.New("Hardcover refused to add the book")

	// ErrAddNoTime reports an add given up before its insert, because too
	// little time was left to hear whether it worked.
	ErrAddNoTime = errors.New("not enough time left to add the book")

	// ErrOtherCache is the ErrCacheRefresh of a cache that was left alone,
	// because it is not known to be the library of the signed-in account.
	ErrOtherCache = fmt.Errorf("%w: it belongs to another account", ErrCacheRefresh)
)

// MergedBookError reports a book ID that is a duplicate of another book.
// Adding it could double a book the library has under the other ID.
type MergedBookError struct {
	ID, Into int
}

func (e *MergedBookError) Error() string {
	return fmt.Sprintf("book %d was merged into book %d on Hardcover", e.ID, e.Into)
}

const (
	// addCheckTimeout bounds the check before an add, which the client would
	// otherwise retry for as long as the caller allows.
	addCheckTimeout = 15 * time.Second

	// minInsertTime is what must be left before an insert is sent: the 10
	// seconds the client gives one attempt, and its wait for a turn under the
	// rate limit. An insert cut off sooner would leave its outcome unknown.
	minInsertTime = 12 * time.Second
)

// addSlot keeps adds in this process apart: two at once for the same book
// would both find it missing and both insert it. It is a channel and not a
// mutex so that waiting for it can be given up.
var addSlot = make(chan struct{}, 1)

// AddWantToRead puts a book on the want-to-read shelf unless it is already in
// the user's library, in which case it changes nothing on Hardcover and
// reports the shelf the book is on. Unlike ChangeStatus it never moves a
// book, never reads a bookID of 0 as the active book, and asks Hardcover
// rather than the cache, which may be stale or empty.
//
// An add takes 3 requests: the check, the insert and the re-read of the
// want-to-read shelf that fills the cache. Hardcover's limit of 60 a minute
// for a free account counts top-level fields, not requests, so one add costs
// 6: 3 for the check, 1 for the insert and 2 for the re-read. A book already
// in the library costs the 3 of the check when the cache agrees.
//
// The insert is sent once. An error wrapping ErrAddUnconfirmed means it may
// have worked; one wrapping ErrCacheRefresh comes with a valid result, and
// only the cache is behind. After any other error nothing was changed.
//
// Two limits are known. The check cannot see an insert Hardcover is still
// working on, sent by a call that gave up on it or by another program. And
// the check and the insert each use the login current at that moment: should
// a browser login expire between them just as the user signs in as somebody
// else, the client picks up the new login and the insert goes to that account.
func (a *App) AddWantToRead(ctx context.Context, bookID int) (model.AddResult, error) {
	if bookID <= 0 {
		return model.AddResult{}, fmt.Errorf("invalid book ID: %d", bookID)
	}
	if err := a.requireOnline(); err != nil {
		return model.AddResult{}, err
	}
	select {
	case addSlot <- struct{}{}:
		defer func() { <-addSlot }()
	case <-ctx.Done():
		return model.AddResult{}, addNotStarted(ctx)
	}

	checkCtx, cancel := context.WithTimeout(ctx, addCheckTimeout)
	defer cancel()
	entry, err := a.hc.LibraryEntry(checkCtx, bookID)
	if err != nil {
		return model.AddResult{}, fmt.Errorf("check the library: %w", err)
	}

	result := model.AddResult{BookID: bookID}
	if entry.Book != nil {
		result.Title = entry.Book.Title
	}
	if mine := entry.Shelved; mine != nil {
		// Named as the library has it, which is how the cache does too.
		result.BookID = cmp.Or(mine.BookID, bookID)
		result.Status = model.Status(mine.StatusID)
		return result, a.cacheFoundBook(ctx, entry.UserID, result)
	}
	if entry.Book == nil {
		return model.AddResult{}, fmt.Errorf("book %d: %w", bookID, ErrNoSuchBook)
	}
	if into := entry.Book.CanonicalID; into != nil && *into != bookID {
		return model.AddResult{}, &MergedBookError{ID: bookID, Into: *into}
	}

	if deadline, ok := ctx.Deadline(); ctx.Err() != nil || ok && time.Until(deadline) < minInsertTime {
		return model.AddResult{}, addNotStarted(ctx)
	}
	result.Added, result.Status = true, model.StatusWantToRead
	if _, err := a.hc.InsertUserBook(ctx, bookID, int(result.Status)); err != nil {
		return model.AddResult{}, addFailure(err)
	}
	if err := a.requireCacheOf(entry.UserID); err != nil {
		return result, err
	}
	if err := a.cacheShelfOf(ctx, entry.UserID, result); err != nil {
		return result, err
	}
	return result, cacheRefreshed(a.updateActiveBooksForStatus(bookID, result.Status))
}

// addNotStarted is the error for an add given up before its insert.
func addNotStarted(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	return ErrAddNoTime
}

// requireCacheOf returns ErrOtherCache unless the cached library is that of
// the account userID, whose books must not be mixed into another one's.
func (a *App) requireCacheOf(userID int) error {
	owner, err := a.cacheOwner()
	if err != nil {
		return cacheRefreshed(err)
	}
	if owner == 0 || owner != userID {
		return ErrOtherCache
	}
	return nil
}

// cacheFoundBook brings the cache up to date with a book found in the
// library, when it has the book elsewhere or not at all. That is how a book
// whose add went unconfirmed reaches the cache once a second call finds it.
func (a *App) cacheFoundBook(ctx context.Context, userID int, found model.AddResult) error {
	if err := a.requireCacheOf(userID); err != nil {
		return err
	}
	cached, err := a.isCachedOn(found.BookID, found.Status)
	if err != nil {
		return cacheRefreshed(err)
	}
	if cached || !slices.Contains(model.AllStatuses, found.Status) {
		return nil
	}
	return a.cacheShelfOf(ctx, userID, found)
}

// cacheShelfOf re-reads the shelf a book is on and makes sure the book came
// with it: Hardcover can answer with a list from before a recent add. The
// shelf is that of the account userID, and is dropped if the cache is no
// longer that account's by the time it arrives.
func (a *App) cacheShelfOf(ctx context.Context, userID int, book model.AddResult) error {
	if err := a.syncStatusFor(ctx, book.Status, userID); err != nil {
		if errors.Is(err, ErrOtherCache) {
			return err
		}
		return cacheRefreshed(err)
	}
	_ = a.store.PruneOrphanBooks(orphanBookMaxAgeDays)
	cached, err := a.isCachedOn(book.BookID, book.Status)
	if err == nil && !cached {
		err = fmt.Errorf("book %d is not on the shelf Hardcover returned", book.BookID)
	}
	return cacheRefreshed(err)
}

func (a *App) isCachedOn(bookID int, status model.Status) (bool, error) {
	ub, err := a.store.GetUserBookByBookID(bookID)
	return ub != nil && ub.StatusID == status, err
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
