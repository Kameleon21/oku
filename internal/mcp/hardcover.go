package mcp

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/model"
)

// Online is what the tools need from Hardcover, in the server's own terms.
// An *app.App with a Hardcover client is the production one.
type Online interface {
	SearchBooks(ctx context.Context, query string, limit int, mode model.SearchMode) ([]model.SearchResult, error)
}

// Login is how the server reaches Hardcover as the user. The command that
// runs the server supplies it, so nothing here knows where a login is kept.
type Login struct {
	// Connect returns Hardcover signed in as the user, or an error saying how
	// to log in. It takes no context on purpose: what it returns outlives the
	// tool call that asked for it, and a token refresh tied to that call's
	// context would fail in every later one.
	Connect func() (Online, error)
	// RejectedHint says what to do about err, Hardcover's refusal of the
	// login Connect used.
	RejectedHint func(err error) string
}

// hardcover is the one connection the network tools share. It is made on the
// first call that needs it, so the server starts and the local tools work
// with nobody logged in, and then kept, because the client behind it is what
// spaces requests to stay under Hardcover's rate limit.
type hardcover struct {
	login Login

	mu     sync.Mutex
	online Online // nil until connected
}

// do runs fn against Hardcover, connecting first if needed. The error it
// returns is written for the assistant.
//
// Failures are described here rather than passed on: a raw one can quote
// whatever the server sent back. A tool with more to say about a failure
// deals with it inside fn.
func (h *hardcover) do(fn func(Online) error) error {
	online, err := h.connect()
	if err != nil {
		return fmt.Errorf("cannot connect to Hardcover: %w", err)
	}

	err = fn(online)
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		return err
	case app.LoginRejected(err):
		h.forget(online)
		msg := "Hardcover did not accept oku's login."
		if h.login.RejectedHint != nil {
			msg += " " + h.login.RejectedHint(err)
		}
		return errors.New(msg)
	// Before Unreachable, which a rate limit also counts as.
	case app.RateLimited(err):
		return errors.New("Hardcover's rate limit was reached. Wait at least a minute before calling this again; do not retry immediately.")
	case app.Unreachable(err):
		return errors.New("Hardcover could not be reached, or is not answering. Check the network connection, or try again later.")
	}
	if why, ok := app.MissingPermission(err); ok {
		return errors.New(why)
	}
	return errors.New("Hardcover refused the request, or sent an answer oku could not read.")
}

// connect returns the shared connection. A failure is not remembered: the
// user may log in while the server runs. The lock is held throughout, so
// calls arriving together wait for one connection instead of making several.
func (h *hardcover) connect() (Online, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.online == nil {
		online, err := h.login.Connect()
		if err != nil {
			return nil, err
		}
		h.online = online
	}
	return h.online, nil
}

// forget drops a connection whose login was rejected: it holds on to the old
// token, so only a new one sees that the user has logged in again. A newer
// connection made meanwhile by another call stays.
func (h *hardcover) forget(rejected Online) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.online == rejected {
		h.online = nil
	}
}
