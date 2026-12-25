package app

import (
	"context"
	"errors"
	"time"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/model"
)

// Hardcover is the seam between App and the Hardcover API: every remote call
// App makes goes through it. *api.Client is the production adapter; tests
// substitute an in-memory fake. It speaks api types; hardcover_map.go turns
// them into model types.
type Hardcover interface {
	GetMe(ctx context.Context) (int, string, error)
	GetAccountPrivacySetting(ctx context.Context) (int, error)

	ListUserBooks(ctx context.Context, statusID int) ([]api.APIUserBook, error)
	LibraryEntry(ctx context.Context, bookID int) (api.LibraryEntry, error)
	InsertUserBook(ctx context.Context, bookID int, statusID int) (int, error)
	UpdateUserBookStatus(ctx context.Context, userBookID int, statusID int) error
	UpdateUserBookRating(ctx context.Context, userBookID int, rating float64) error
	UpdateUserBookReviewAndRating(ctx context.Context, userBookID int, rating float64, review string, reviewedAt string) error
	LatestOpenRead(ctx context.Context, userBookID int) (*api.APIUserBookRead, error)
	InsertUserBookRead(ctx context.Context, userBookID int, progressPages int) (*api.APIUserBookRead, error)
	UpdateReadProgress(ctx context.Context, userBookReadID int, progressPages int) error

	InsertProgressJournal(ctx context.Context, bookID, progressPages, totalPages, privacySettingID int) error
	ListReadingJournals(ctx context.Context, userID int, since time.Time) ([]api.APIReadingJournal, error)
	CreateJournalEntry(ctx context.Context, bookID int, event, entry string, privacy int) (int, error)
	BookJournal(ctx context.Context, bookID int) ([]api.JournalEntry, error)

	ListGoals(ctx context.Context) ([]api.APIGoal, error)
	GoalSettings(ctx context.Context, id int) (api.GoalInput, error)
	SaveGoal(ctx context.Context, id int, g api.GoalInput) (int, error)

	SearchBooks(ctx context.Context, query string, perPage int, mode model.SearchMode) ([]api.TypesenseBookDoc, error)
	GetBookRatingsByIDs(ctx context.Context, ids []int) (map[int]api.APIBook, error)
	BookDetail(ctx context.Context, id int) (*api.BookDetail, error)
	Trending(ctx context.Context, duration string, limit int) ([]api.APIBook, error)

	ReadingQueue(ctx context.Context, create bool) (int, []api.RankedBook, error)
	QueueBooks(ctx context.Context, listID int, books []api.RankedBook) error
	SetQueuePositions(ctx context.Context, listID int, rows []api.RankedBook) error

	ExportLibrary(ctx context.Context) ([]api.APIUserBook, error)
	LookupISBN(ctx context.Context, isbn string) (int, error)
	ImportReads(ctx context.Context, userBookID int, reads []api.APIUserBookRead) error
}

var _ Hardcover = (*api.Client)(nil)

// ErrOffline reports that an operation needs Hardcover but the App was built
// without a client, as local-only commands are.
var ErrOffline = errors.New("Hardcover is unavailable")

// MissingPermission reports whether err is Hardcover refusing requests
// because the signed-in token lacks permissions, and if so explains which
// ones oku knows, what they are for and how to get them, without the call-site context
// wrapped around it.
func MissingPermission(err error) (string, bool) {
	if !errors.Is(err, api.ErrInsufficientScope) {
		return "", false
	}
	why := api.DescribeMissingScopes(api.KnownScopes(api.MissingScopes(err)))
	if remedy := api.ScopeRemedy(err); remedy != "" {
		why += ". " + remedy
	}
	return why, true
}

// LoginRejected reports whether err is Hardcover refusing the login itself:
// a token that is wrong, revoked, expired beyond refreshing, or nobody's.
func LoginRejected(err error) bool {
	return errors.Is(err, api.ErrUnauthorized)
}

// RateLimited reports whether err is Hardcover refusing requests because
// there were too many. Such an error is Unreachable too.
func RateLimited(err error) bool {
	return errors.Is(err, api.ErrRateLimited)
}

// Unreachable reports whether err is a failure that may pass by itself: no
// network, a timeout, or Hardcover not answering properly.
func Unreachable(err error) bool {
	return api.IsNetworkError(err) || errors.Is(err, context.DeadlineExceeded)
}

// Forbidden reports whether err is Hardcover not allowing the login to do
// something, permissions included (see MissingPermission). A request refused
// for its shape or size, which is a 403 too, says nothing about the login.
func Forbidden(err error) bool {
	return errors.Is(err, api.ErrForbidden) &&
		!errors.Is(err, api.ErrUnsupportedOp) &&
		!errors.Is(err, api.ErrTopLevelLimit) &&
		!errors.Is(err, api.ErrOverCapacity)
}

// Online reports whether the App can reach Hardcover. A nil App is offline.
func (a *App) Online() bool {
	return a != nil && a.hc != nil
}

// requireOnline returns ErrOffline when there is no Hardcover client.
func (a *App) requireOnline() error {
	if !a.Online() {
		return ErrOffline
	}
	return nil
}
