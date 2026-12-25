package mcp_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// call calls a tool and decodes its structured result into out, which is left
// alone when the tool reports an error.
func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any, out any) *sdk.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: protocol error %v, want a tool result", name, args, err)
	}
	if !res.IsError {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}
	return res
}

// errorText is the message of a tool error, failing the test if the call
// succeeded.
func errorText(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("call was accepted: %+v", res.StructuredContent)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if text, ok := c.(*sdk.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

// assertReadOnly fails unless the named tool is listed, described and declared
// read-only.
func assertReadOnly(t *testing.T, cs *sdk.ClientSession, name string) {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != name {
			continue
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not declared read-only: %+v", name, tool.Annotations)
		}
		if tool.Description == "" {
			t.Errorf("%s has no description", name)
		}
		return
	}
	t.Fatalf("%s is not listed: %+v", name, res.Tools)
}

type bookMinutes struct {
	BookID   int    `json:"book_id"`
	Title    string `json:"title"`
	Minutes  int    `json:"minutes"`
	Sessions int    `json:"sessions"`
}

type dateMinutes struct {
	Date    string `json:"date"`
	Minutes int    `json:"minutes"`
}

type breakdown struct {
	TotalMinutes int           `json:"total_minutes"`
	Sessions     int           `json:"sessions"`
	ByBook       []bookMinutes `json:"minutes_by_book"`
	WithoutBook  *int          `json:"minutes_without_book"`
	ByDate       []dateMinutes `json:"minutes_by_date"`
}

func TestReadingTimeBreaksMinutesDownByBook(t *testing.T) {
	cs := connect(t,
		book{ID: 1, Title: "Dune"}, book{ID: 2, Title: "Emma"},
		session{daysAgo: 0, minutes: 10, bookID: 1},
		session{daysAgo: 0, minutes: 45, bookID: 2},
		session{daysAgo: 1, minutes: 20, bookID: 1},
		session{daysAgo: 0, minutes: 5},
	)

	var got breakdown
	call(t, cs, "reading_time", map[string]any{"weeks": 2}, &got)

	want := []bookMinutes{
		{BookID: 2, Title: "Emma", Minutes: 45, Sessions: 1},
		{BookID: 1, Title: "Dune", Minutes: 30, Sessions: 2},
	}
	if !reflect.DeepEqual(got.ByBook, want) {
		t.Errorf("minutes_by_book = %+v, want %+v", got.ByBook, want)
	}
	// 45 + 30 by book, plus 5 with none.
	if n := deref(t, "minutes_without_book", got.WithoutBook); n != 5 {
		t.Errorf("minutes_without_book = %d, want 5", n)
	}
	if got.TotalMinutes != 80 || got.Sessions != 4 {
		t.Errorf("total_minutes, sessions = %d, %d, want 80, 4", got.TotalMinutes, got.Sessions)
	}
}

func TestReadingTimeBreaksMinutesDownByDate(t *testing.T) {
	cs := connect(t,
		session{daysAgo: 0, minutes: 30},
		session{daysAgo: 3, minutes: 20, bookID: 1},
		session{daysAgo: 3, minutes: 25},
		session{daysAgo: 100, minutes: 60}, // outside four weeks
	)

	var got breakdown
	call(t, cs, "reading_time", map[string]any{"weeks": 4}, &got)

	want := []dateMinutes{
		{Date: noon(3).Format("2006-01-02"), Minutes: 45},
		{Date: noon(0).Format("2006-01-02"), Minutes: 30},
	}
	if !reflect.DeepEqual(got.ByDate, want) {
		t.Errorf("minutes_by_date = %+v, want %+v", got.ByDate, want)
	}
}

func TestReadingTimeGivesDatesForUpToThirteenWeeksOnly(t *testing.T) {
	cs := connect(t, session{daysAgo: 0, minutes: 30})

	var short breakdown
	call(t, cs, "reading_time", map[string]any{"weeks": 13}, &short)
	if len(short.ByDate) != 1 {
		t.Errorf("13 weeks: minutes_by_date = %+v, want today's entry", short.ByDate)
	}

	var long breakdown
	call(t, cs, "reading_time", map[string]any{"weeks": 14}, &long)
	if long.ByDate != nil {
		t.Errorf("14 weeks: minutes_by_date = %+v, want it left out", long.ByDate)
	}
	if long.TotalMinutes != 30 {
		t.Errorf("14 weeks: total_minutes = %d, want 30", long.TotalMinutes)
	}
}

func TestSessionToolsAgreeOnAClockSetBack(t *testing.T) {
	cs := connect(t,
		session{daysAgo: 0, minutes: 30},
		session{daysAgo: 0, minutes: -5},
	)

	var list sessionList
	call(t, cs, "list_sessions", nil, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].Minutes != 30 {
		t.Errorf("list_sessions = %+v, want the 30 minute session only", list.Sessions)
	}
	var totals breakdown
	call(t, cs, "reading_time", nil, &totals)
	if totals.Sessions != 1 {
		t.Errorf("reading_time sessions = %d, want 1", totals.Sessions)
	}
}

func TestReadingTimeWithNoSessionsHasEmptyBreakdowns(t *testing.T) {
	cs := connect(t)

	var got breakdown
	call(t, cs, "reading_time", nil, &got)

	if got.ByBook == nil || len(got.ByBook) != 0 {
		t.Errorf("minutes_by_book = %#v, want an empty list", got.ByBook)
	}
	if got.ByDate == nil || len(got.ByDate) != 0 {
		t.Errorf("minutes_by_date = %#v, want an empty list", got.ByDate)
	}
}

type sessionList struct {
	Sessions []struct {
		BookID    int    `json:"book_id"`
		BookTitle string `json:"book_title"`
		StartedAt string `json:"started_at"`
		Minutes   int    `json:"minutes"`
	} `json:"sessions"`
}

func TestListSessionsIsMostRecentFirst(t *testing.T) {
	cs := connect(t,
		book{ID: 1, Title: "Dune"},
		session{daysAgo: 5, minutes: 15},
		session{daysAgo: 1, minutes: 30, bookID: 1},
		session{daysAgo: 40, minutes: 45, bookID: 1},
	)

	var got sessionList
	call(t, cs, "list_sessions", nil, &got)

	if len(got.Sessions) != 3 {
		t.Fatalf("got %d sessions, want 3: %+v", len(got.Sessions), got.Sessions)
	}
	first := got.Sessions[0]
	if first.BookID != 1 || first.BookTitle != "Dune" || first.Minutes != 30 {
		t.Errorf("most recent session = %+v", first)
	}
	if want := noon(1).Format("2006-01-02") + "T12:00:00Z"; first.StartedAt != want {
		t.Errorf("started_at = %q, want %q", first.StartedAt, want)
	}
	if s := got.Sessions[1]; s.BookID != 0 || s.BookTitle != "" || s.Minutes != 15 {
		t.Errorf("session without a book = %+v", s)
	}
	if got.Sessions[2].Minutes != 45 {
		t.Errorf("oldest session = %+v", got.Sessions[2])
	}
}

func TestListSessionsLimit(t *testing.T) {
	var seeds []seed
	for day := range 12 {
		seeds = append(seeds, session{daysAgo: day, minutes: day + 1})
	}
	cs := connect(t, seeds...)

	for _, tc := range []struct {
		args map[string]any
		want int
	}{
		{nil, 10},
		{map[string]any{"limit": 1}, 1},
		{map[string]any{"limit": 100}, 12},
	} {
		var got sessionList
		call(t, cs, "list_sessions", tc.args, &got)
		if len(got.Sessions) != tc.want {
			t.Errorf("%v: got %d sessions, want %d", tc.args, len(got.Sessions), tc.want)
		} else if got.Sessions[0].Minutes != 1 {
			t.Errorf("%v: first session = %+v, want today's", tc.args, got.Sessions[0])
		}
	}
}

func TestListSessionsRejectsALimitOutOfRange(t *testing.T) {
	cs := connect(t)

	for _, limit := range []int{0, -1, 101} {
		var got sessionList
		msg := errorText(t, call(t, cs, "list_sessions", map[string]any{"limit": limit}, &got))
		if !strings.Contains(msg, "between 1 and 100") {
			t.Errorf("limit=%d: error %q does not give the range", limit, msg)
		}
	}
}

func TestListSessionsWithNoHistoryIsAnEmptyList(t *testing.T) {
	cs := connect(t)

	var got sessionList
	res := call(t, cs, "list_sessions", nil, &got)

	if res.IsError {
		t.Fatalf("empty history is an error: %+v", res.Content)
	}
	if got.Sessions == nil || len(got.Sessions) != 0 {
		t.Errorf("sessions = %#v, want an empty list", got.Sessions)
	}
}

func TestListSessionsIsListedAsReadOnly(t *testing.T) {
	assertReadOnly(t, connect(t), "list_sessions")
}
