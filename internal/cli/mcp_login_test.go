package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/auth"
	"github.com/Kameleon21/oku/internal/config"
	okumcp "github.com/Kameleon21/oku/internal/mcp"
	"github.com/Kameleon21/oku/internal/model"
	"github.com/Kameleon21/oku/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

// fakeInternet replaces the transport every oku request ends up in, so a test
// sees which token was really sent and when. Searches find nothing unless
// hits is set, which keeps them to one request each; a token refresh yields
// the login "fresh". The account behind a token is its place in users.
type fakeInternet struct {
	hits      string
	users     []string
	mu        sync.Mutex
	sent      []string // Authorization header of each API request
	at        []time.Time
	refreshes int
}

func (f *fakeInternet) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body := `{"data":{"search":{"results":{"hits":[` + f.hits + `]}},"books":[]}}`
	if raw, _ := io.ReadAll(req.Body); strings.Contains(string(raw), "username") {
		id := slices.Index(f.users, strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")) + 1
		body = fmt.Sprintf(`{"data":{"me":[{"id":%d,"username":"reader"}]}}`, id)
	}
	if strings.HasSuffix(req.URL.Path, "/oauth2/token") {
		f.refreshes++
		body = `{"access_token":"fresh","refresh_token":"r1","token_type":"Bearer","expires_in":3600}`
	} else {
		f.sent = append(f.sent, req.Header.Get("Authorization"))
		f.at = append(f.at, time.Now())
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// localMCPApp is the app `oku mcp` starts with, over temp directories and an
// empty mock keychain.
func localMCPApp(t *testing.T) *app.App {
	t.Helper()
	isolateConfig(t)
	keyring.MockInit()
	t.Setenv("HARDCOVER_TOKEN", "")
	a, err := localApp(config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

// mcpSession is a running server with the real login code over a fake
// internet. The function it returns searches once.
func mcpSession(t *testing.T) (*fakeInternet, func() *sdk.CallToolResult) {
	t.Helper()
	a := localMCPApp(t)
	net := &fakeInternet{}
	real := http.DefaultTransport
	http.DefaultTransport = net
	t.Cleanup(func() { http.DefaultTransport = real })

	ctx := context.Background()
	serverSide, clientSide := sdk.NewInMemoryTransports()
	ss, err := okumcp.NewServer(a, mcpLogin(a), "test").Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })

	return net, func() *sdk.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "search_books", Arguments: map[string]any{"query": "dune"}})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
}

// searchSession is mcpSession with a function that gives back the tool's
// error text, "" when it succeeded.
func searchSession(t *testing.T) (*fakeInternet, func() string) {
	t.Helper()
	net, search := mcpSession(t)
	return net, func() string {
		t.Helper()
		res := search()
		if !res.IsError {
			return ""
		}
		return res.Content[0].(*sdk.TextContent).Text
	}
}

// Another process can sign in as somebody else while the server runs, and
// the cached shelves are not theirs.
func TestMCPSearchHidesShelvesOfAnotherAccount(t *testing.T) {
	net, search := mcpSession(t)
	net.hits = `{"document":{"id":"1","title":"Dune"}}`
	net.users = []string{"hc_pat_a", "hc_pat_b"}
	seedReading(t, model.UserBook{Book: model.Book{Title: "Dune"}})
	dbPath, err := config.DBPath()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for key, value := range map[string]string{"user_id": "1", "last_sync_status_2": "2026-09-02T08:30:00Z"} {
		if err := db.SetState(key, value); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		token string
		shelf bool
	}{{"hc_pat_a", true}, {"hc_pat_b", false}} {
		storeToken(t, oauth2.Token{AccessToken: tc.token})
		raw, err := json.Marshal(search().StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(raw), `"shelf":"currently_reading"`); got != tc.shelf {
			t.Errorf("signed in with %s: shelf shown = %v, want %v: %s", tc.token, got, tc.shelf, raw)
		}
		if got := strings.Contains(string(raw), "different Hardcover account"); got == tc.shelf {
			t.Errorf("signed in with %s: %s", tc.token, raw)
		}
	}
}

func storeToken(t *testing.T, token oauth2.Token) {
	t.Helper()
	if err := auth.SetToken(&token); err != nil {
		t.Fatal(err)
	}
}

func TestMCPFollowsTheStoredLogin(t *testing.T) {
	net, search := searchSession(t)

	if msg := search(); !strings.Contains(msg, "oku auth login") {
		t.Fatalf("search before any login = %q", msg)
	}
	storeToken(t, oauth2.Token{AccessToken: "hc_pat_a"})
	if msg := search(); msg != "" {
		t.Fatalf("search after logging in: %s", msg)
	}
	// Another account: key A still works on Hardcover, and must not be used.
	storeToken(t, oauth2.Token{AccessToken: "hc_pat_b"})
	if msg := search(); msg != "" {
		t.Fatalf("search after switching account: %s", msg)
	}
	if _, err := auth.Logout(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if msg := search(); !strings.Contains(msg, "oku auth login") {
		t.Errorf("search after logging out = %q, want the login command", msg)
	}

	if want := []string{"Bearer hc_pat_a", "Bearer hc_pat_b"}; !slices.Equal(net.sent, want) {
		t.Fatalf("sent %q, want %q", net.sent, want)
	}
	// The switch built a new client, which must not restart the pacing.
	if gap := net.at[1].Sub(net.at[0]); gap < 900*time.Millisecond {
		t.Errorf("requests %v apart across a new login, want about a second", gap)
	}
}

func TestMCPKeepsWorkingAcrossATokenRefresh(t *testing.T) {
	net, search := searchSession(t)
	storeToken(t, oauth2.Token{AccessToken: "stale", RefreshToken: "r0", TokenType: "Bearer", Expiry: time.Now().Add(-time.Hour)})

	// The first search refreshes the login itself.
	for range 2 {
		if msg := search(); msg != "" {
			t.Fatalf("search: %s", msg)
		}
	}
	// Then another oku process does.
	storeToken(t, oauth2.Token{AccessToken: "fresher", RefreshToken: "r2", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)})
	if msg := search(); msg != "" {
		t.Fatalf("search after another process refreshed: %s", msg)
	}

	if want := []string{"Bearer fresh", "Bearer fresh", "Bearer fresher"}; !slices.Equal(net.sent, want) {
		t.Errorf("sent %q, want %q", net.sent, want)
	}
	if net.refreshes != 1 {
		t.Errorf("refreshed %d times, want 1", net.refreshes)
	}
}

func TestMCPLoginReusesAnUnchangedLogin(t *testing.T) {
	a := localMCPApp(t)
	storeToken(t, oauth2.Token{AccessToken: "hc_pat_a"})
	login := mcpLogin(a)

	first, err := login.Connect()
	if err != nil {
		t.Fatal(err)
	}
	second, err := login.Connect()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Error("an unchanged login was connected again")
	}
	if a.Online() {
		t.Error("connecting changed the local app under tools already using it")
	}
}

func TestMCPLoginAtOnceConnectsOnce(t *testing.T) {
	a := localMCPApp(t)
	storeToken(t, oauth2.Token{AccessToken: "hc_pat_a"})
	release := make(chan struct{})
	var reading atomic.Int32
	l := &storedLogin{local: a, current: func(ctx context.Context) (auth.Credential, error) {
		reading.Add(1)
		<-release
		return auth.Current(ctx)
	}}

	got := make(chan okumcp.Online, 2)
	for range 2 {
		go func() {
			online, err := l.connect()
			if err != nil {
				t.Error(err)
			}
			got <- online
		}()
	}
	// Ample time for both calls to start; only one may be connecting.
	time.Sleep(100 * time.Millisecond)
	if n := reading.Load(); n != 1 {
		t.Errorf("%d calls were connecting at once, want 1", n)
	}
	close(release)
	if first, second := <-got, <-got; first != second {
		t.Error("two calls at once made two connections")
	}
}

func TestMCPLoginRemedies(t *testing.T) {
	rejected := &api.StatusError{Code: http.StatusUnauthorized}
	forbidden := &api.StatusError{Code: http.StatusForbidden}
	for name, tc := range map[string]struct {
		env  string
		err  error
		want []string
	}{
		"stored login rejected":  {"", rejected, []string{"run: oku auth login"}},
		"no user behind it":      {"", &api.AuthError{}, []string{"run: oku auth login"}},
		"stored key forbidden":   {"", forbidden, []string{"oku auth set-token"}},
		"variable rejected":      {"env-token", rejected, []string{"HARDCOVER_TOKEN", "restart the MCP server"}},
		"variable lacks a scope": {"env-token", forbidden, []string{"HARDCOVER_TOKEN", "restart the MCP server"}},
	} {
		t.Run(name, func(t *testing.T) {
			a := localMCPApp(t)
			storeToken(t, oauth2.Token{AccessToken: "hc_pat_a"})
			t.Setenv("HARDCOVER_TOKEN", tc.env)
			login := mcpLogin(a)
			if _, err := login.Connect(); err != nil {
				t.Fatal(err)
			}
			hint := login.Hint(tc.err)
			for _, want := range tc.want {
				if !strings.Contains(hint, want) {
					t.Errorf("hint %q does not say %q", hint, want)
				}
			}
			if tc.env == "" && strings.Contains(hint, "restart") {
				t.Errorf("hint %q asks for a restart the stored login does not need", hint)
			}
		})
	}
}

func TestMCPLoginWithoutAKeychainSaysTheVariableNeedsARestart(t *testing.T) {
	a := localMCPApp(t)
	keyring.MockInitWithError(errors.New("keychain locked"))
	t.Cleanup(keyring.MockInit)

	_, err := mcpLogin(a).Connect()

	if !errors.Is(err, auth.ErrKeyringUnavailable) || !strings.Contains(err.Error(), "restart the MCP server") {
		t.Errorf("err = %v, want the keychain problem and the restart", err)
	}
}
