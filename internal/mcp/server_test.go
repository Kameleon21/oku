package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/app"
	"github.com/Kameleon21/oku/internal/config"
	okumcp "github.com/Kameleon21/oku/internal/mcp"
	"github.com/Kameleon21/oku/internal/model"
	"github.com/Kameleon21/oku/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// seed is something to put in the database before the server starts.
type seed interface{ add(*store.Store) error }

// session is a timer session to seed: how many days ago it started (at noon
// UTC; connect pins the timezone to UTC) and how long it ran.
type session struct {
	daysAgo, minutes, bookID int
}

func (s session) add(db *store.Store) error {
	start := noon(s.daysAgo)
	end := start.Add(time.Duration(s.minutes) * time.Minute)
	_, err := db.InsertSession(model.ReadingSession{BookID: s.bookID, StartedAt: start, EndedAt: &end})
	return err
}

// today is noon UTC of the day the running test started on. connect reads the
// clock once per test, so a run across midnight cannot seed one day and expect
// another. Tests here do not run in parallel.
var today time.Time

// noon is noon UTC daysAgo days before today.
func noon(daysAgo int) time.Time { return today.AddDate(0, 0, -daysAgo) }

// book is a cached book that is on no shelf.
type book model.Book

func (b book) add(db *store.Store) error { return db.UpsertBook(model.Book(b)) }

// shelved is a book on one of the cached shelves.
type shelved model.UserBook

func (s shelved) add(db *store.Store) error {
	ub := model.UserBook(s)
	if err := db.UpsertUserBook(ub); err != nil {
		return err
	}
	for _, r := range ub.UserBookReads {
		if err := db.UpsertUserBookRead(r); err != nil {
			return err
		}
	}
	return nil
}

// synced stamps a shelf as synced from Hardcover, as `oku sync` does.
type synced struct {
	status model.Status
	at     time.Time
}

func (s synced) add(db *store.Store) error {
	return db.SetState(fmt.Sprintf("last_sync_status_%d", int(s.status)), s.at.Format(time.RFC3339))
}

// connect starts the real server over a real app and a database in a temp
// directory holding the given seeds, with no Hardcover client, and
// returns an MCP client session connected to it in memory.
func connect(t *testing.T, seeds ...seed) *sdk.ClientSession {
	t.Helper()
	today = time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)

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
	return serve(t, a)
}

// serve connects an MCP client in memory to the real server over the backend,
// with nobody logged in to Hardcover.
func serve(t *testing.T, b okumcp.Backend) *sdk.ClientSession {
	t.Helper()
	return serveLogin(t, b, okumcp.Login{
		Connect: func() (okumcp.Online, error) { return nil, errors.New("not logged in") },
	})
}

// serveLogin is serve with the given Hardcover login.
func serveLogin(t *testing.T, b okumcp.Backend, login okumcp.Login) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := sdk.NewInMemoryTransports()
	serverSession, err := okumcp.NewServer(b, login, "test").Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "test"}, nil)
	cs, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// readingTime is the reading_time result as a client sees it on the wire.
type readingTime struct {
	Weeks        *int `json:"weeks"`
	TotalMinutes *int `json:"total_minutes"`
	Sessions     *int `json:"sessions"`
	Weekdays     []struct {
		Weekday string `json:"weekday"`
		Minutes int    `json:"minutes"`
	} `json:"minutes_by_weekday"`
}

// callReadingTime calls the tool with the given arguments and decodes its
// structured result.
func callReadingTime(t *testing.T, cs *sdk.ClientSession, args map[string]any) (readingTime, *sdk.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "reading_time", Arguments: args})
	if err != nil {
		t.Fatalf("reading_time %v: %v", args, err)
	}
	var out readingTime
	if !res.IsError {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}
	return out, res
}

func deref(t *testing.T, name string, p *int) int {
	t.Helper()
	if p == nil {
		t.Fatalf("result has no %q field", name)
	}
	return *p
}

func TestReadingTimeTotalsThisWeeksSessions(t *testing.T) {
	cs := connect(t, session{daysAgo: 0, minutes: 30}, session{daysAgo: 0, minutes: 15})

	got, _ := callReadingTime(t, cs, map[string]any{"weeks": 1})

	if total := deref(t, "total_minutes", got.TotalMinutes); total != 45 {
		t.Errorf("total_minutes = %d, want 45", total)
	}
	if n := deref(t, "sessions", got.Sessions); n != 2 {
		t.Errorf("sessions = %d, want 2", n)
	}
}

func TestReadingTimeDefaultsToTheCurrentWeek(t *testing.T) {
	// 20 days ago is always before this week's Monday.
	cs := connect(t, session{daysAgo: 0, minutes: 30}, session{daysAgo: 20, minutes: 60})

	got, _ := callReadingTime(t, cs, nil)

	if weeks := deref(t, "weeks", got.Weeks); weeks != 1 {
		t.Errorf("weeks = %d, want 1", weeks)
	}
	if total := deref(t, "total_minutes", got.TotalMinutes); total != 30 {
		t.Errorf("total_minutes = %d, want 30 (the session 20 days ago is outside this week)", total)
	}
}

func TestReadingTimeReachesBackTheWeeksAsked(t *testing.T) {
	// 20 days ago is at most three Mondays back, so four weeks cover it.
	cs := connect(t, session{daysAgo: 0, minutes: 30}, session{daysAgo: 20, minutes: 60})

	got, _ := callReadingTime(t, cs, map[string]any{"weeks": 4})

	if total := deref(t, "total_minutes", got.TotalMinutes); total != 90 {
		t.Errorf("total_minutes = %d, want 90", total)
	}
	if n := deref(t, "sessions", got.Sessions); n != 2 {
		t.Errorf("sessions = %d, want 2", n)
	}
}

func TestReadingTimeBreaksMinutesDownByWeekday(t *testing.T) {
	cs := connect(t, session{daysAgo: 0, minutes: 30})

	got, _ := callReadingTime(t, cs, nil)

	names := []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}
	if len(got.Weekdays) != len(names) {
		t.Fatalf("minutes_by_weekday has %d entries, want 7: %+v", len(got.Weekdays), got.Weekdays)
	}
	seeded := strings.ToLower(today.Weekday().String())
	for i, d := range got.Weekdays {
		if d.Weekday != names[i] {
			t.Errorf("entry %d is %q, want %q", i, d.Weekday, names[i])
		}
		want := 0
		if d.Weekday == seeded {
			want = 30
		}
		if d.Minutes != want {
			t.Errorf("%s = %d minutes, want %d", d.Weekday, d.Minutes, want)
		}
	}
}

func TestReadingTimeWithNoSessionsIsAnEmptyResultNotAnError(t *testing.T) {
	cs := connect(t)

	got, res := callReadingTime(t, cs, nil)

	if res.IsError {
		t.Fatalf("empty history is an error: %+v", res.Content)
	}
	if total := deref(t, "total_minutes", got.TotalMinutes); total != 0 {
		t.Errorf("total_minutes = %d, want 0", total)
	}
	if n := deref(t, "sessions", got.Sessions); n != 0 {
		t.Errorf("sessions = %d, want 0", n)
	}
	if len(got.Weekdays) != 7 {
		t.Errorf("minutes_by_weekday has %d entries, want 7", len(got.Weekdays))
	}
}

func TestReadingTimeRejectsAWeeksValueOutOfRange(t *testing.T) {
	cs := connect(t, session{daysAgo: 0, minutes: 30})

	for _, weeks := range []int{0, -1, 100000} {
		res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "reading_time", Arguments: map[string]any{"weeks": weeks}})
		if err != nil {
			t.Fatalf("weeks=%d: protocol error %v, want a tool error the assistant can read", weeks, err)
		}
		if !res.IsError {
			t.Errorf("weeks=%d was accepted", weeks)
		}
	}
}

func TestReadingTimeIsListedAsReadOnly(t *testing.T) {
	cs := connect(t)

	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "reading_time" {
			continue
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("reading_time is not declared read-only: %+v", tool.Annotations)
		}
		if tool.Description == "" {
			t.Error("reading_time has no description")
		}
		return
	}
	t.Fatalf("reading_time is not listed: %+v", res.Tools)
}
