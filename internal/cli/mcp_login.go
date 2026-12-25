package cli

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/auth"
	okumcp "github.com/Kameleon21/oku/internal/mcp"
)

// restartMCP follows any advice to change HARDCOVER_TOKEN: a running process
// never sees its environment change.
const restartMCP = "then restart the MCP server (reconnect oku in the assistant), which reads the variable only when it starts"

// storedLogin connects a long-running `oku mcp` to Hardcover as whoever is
// logged in to oku now, over the store the local app already has open.
//
// The stored credential is read again for every connection, because another
// process may have logged out or switched account, and a client made earlier
// would go on using the old token for as long as Hardcover accepts it.
//
// "The same login" means the very same stored token (auth.Credential.Same).
// Nothing stored says whose a token is, so one that changed counts as another
// login even when it was only refreshed. That costs nothing but a new client
// around the refreshed token, while taking a different account for the same
// one could write to the wrong library.
type storedLogin struct {
	local   *app.App
	current func(context.Context) (auth.Credential, error)

	// limiter outlives the clients, so a new one cannot exceed Hardcover's
	// rate limit by starting to count from zero.
	limiter api.Limiter

	// mu is held while connecting, so calls arriving together share a client.
	mu     sync.Mutex
	cred   auth.Credential
	online *app.App // signed in with cred, nil when not connected
}

// mcpLogin is the login `oku mcp` serves its network tools with.
func mcpLogin(a *app.App) okumcp.Login {
	l := &storedLogin{local: a, current: auth.Current}
	return okumcp.Login{Connect: l.connect, Hint: l.hint}
}

func (l *storedLogin) connect() (okumcp.Online, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	// The client keeps this context for token refreshes, so it must be one
	// that does not end with a tool call.
	cred, err := l.current(ctx())
	if err != nil {
		l.cred, l.online = auth.Credential{}, nil
		if errors.Is(err, auth.ErrKeyringUnavailable) {
			// Its text ends by suggesting HARDCOVER_TOKEN.
			err = fmt.Errorf("%w, %s", err, restartMCP)
		}
		return nil, err
	}
	if l.online == nil || !cred.Same(l.cred) {
		client := newHardcoverClient(cred)
		client.ScopeRemedy = mcpRemedy(cred.Kind)
		client.Limiter = &l.limiter
		l.cred, l.online = cred, l.local.WithHardcover(client)
	}
	return l.online, nil
}

// hint is errorHint for a running server.
func (l *storedLogin) hint(err error) string {
	if errors.Is(err, api.ErrUnauthorized) {
		if auth.EnvTokenSet() {
			return "Hint: the HARDCOVER_TOKEN environment variable was rejected; fix it, or unset it to use the stored login, " + restartMCP
		}
		return errorHint(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return "Hint: " + mcpRemedy(l.cred.Kind)
}

// mcpRemedy is auth.Remedy for a running server.
func mcpRemedy(k auth.Kind) string {
	remedy := auth.Remedy(k)
	if k == auth.KindEnv {
		remedy += ", " + restartMCP
	}
	return remedy
}
