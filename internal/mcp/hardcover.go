package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/model"
)

// Online is what the tools need from Hardcover, in the server's own terms.
// An *app.App with a Hardcover client is the production one.
type Online interface {
	// FindBooks searches the catalogue. partial says why the results lack
	// their release years, nil when they do not.
	FindBooks(ctx context.Context, query string, limit int, mode model.SearchMode) (results []model.SearchResult, partial, err error)
	// OwnsCache reports whether oku's cached library is that of the account
	// signed in here, and not of another one that synced it.
	OwnsCache(ctx context.Context) (bool, error)
	// AddWantToRead puts a book on the want-to-read shelf, or reports the
	// shelf it is already on and changes nothing. An error wrapping
	// app.ErrCacheRefresh comes with a valid result.
	AddWantToRead(ctx context.Context, bookID int) (model.AddResult, error)
}

// Login is how the server reaches Hardcover as the user. The command that
// runs the server supplies it, so nothing here knows where a login is kept.
type Login struct {
	// Connect returns Hardcover signed in as whoever is logged in to oku at
	// this moment, or an error saying how to log in. It is called before
	// every use, by calls running at once, and the result must not be kept:
	// the user can log out or switch account while the server runs.
	//
	// It takes no context on purpose: what it returns may serve later tool
	// calls, and a token refresh tied to this one's context would fail in
	// them.
	Connect func() (Online, error)
	// Hint says what to do about err, Hardcover rejecting the login or not
	// allowing it to do something.
	Hint func(err error) string
}

// toolError is a failure already worded for the assistant.
type toolError string

func (e toolError) Error() string { return string(e) }

// do runs fn against Hardcover. The error it returns is written for the
// assistant: raw ones are not passed on, since they can quote whatever the
// server sent back.
//
// The shared wording says what happened, and never that the call may be
// repeated after a lost connection: that is not safe for a tool that writes.
// A tool with more to say returns a toolError from fn, which is kept as is.
func (l Login) do(fn func(Online) error) error {
	online, err := l.Connect()
	if err != nil {
		return fmt.Errorf("cannot connect to Hardcover: %w", err)
	}

	err = fn(online)
	var worded toolError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &worded):
		return worded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case app.LoginRejected(err):
		return toolError("Hardcover did not accept oku's login. " + l.Hint(err))
	// Before Unreachable, which a rate limit also counts as.
	case app.RateLimited(err):
		return toolError("Hardcover's rate limit was reached. Wait at least a minute before calling this again; do not retry immediately.")
	case app.Unreachable(err):
		return toolError("Hardcover could not be reached, or did not answer in time.")
	}
	if why, ok := app.MissingPermission(err); ok {
		return toolError(why)
	}
	if app.Forbidden(err) {
		return toolError("Hardcover did not allow this. The login may lack a permission oku needs. " + l.Hint(err))
	}
	return toolError("Hardcover refused the request, or sent an answer oku could not read.")
}
