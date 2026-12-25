package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/model"
)

// pinUTC makes Go's and SQLite's idea of the local date agree with the UTC
// timestamps the tests seed.
func pinUTC(t *testing.T) {
	t.Helper()
	orig := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = orig })
	t.Setenv("TZ", "UTC")
}

// seedSession records a session starting at noon UTC on a day of September 2026.
func seedSession(t *testing.T, s *Store, bookID, day int, length time.Duration) {
	t.Helper()
	start := time.Date(2026, 9, day, 12, 0, 0, 0, time.UTC)
	end := start.Add(length)
	if _, err := s.InsertSession(model.ReadingSession{BookID: bookID, StartedAt: start, EndedAt: &end}); err != nil {
		t.Fatal(err)
	}
}

func TestGetTimerBreakdownGroupsByBookAndDate(t *testing.T) {
	pinUTC(t)
	s := testStore(t)
	for _, b := range []model.Book{{ID: 1, Title: "Dune"}, {ID: 2, Title: "Emma"}} {
		if err := s.UpsertBook(b); err != nil {
			t.Fatal(err)
		}
	}
	seedSession(t, s, 1, 8, 10*time.Minute)
	seedSession(t, s, 2, 7, 45*time.Minute)
	seedSession(t, s, 1, 7, 20*time.Minute+50*time.Second) // 20 whole minutes
	seedSession(t, s, 0, 9, 5*time.Minute)                 // no book
	seedSession(t, s, 3, 9, 15*time.Minute)                // book not cached
	seedSession(t, s, 1, 10, -5*time.Minute)               // clock went backwards
	seedSession(t, s, 1, 6, 60*time.Minute)                // before the range
	seedSession(t, s, 1, 14, 60*time.Minute)               // after the range
	if _, err := s.InsertSession(model.ReadingSession{BookID: 1, StartedAt: time.Date(2026, 9, 8, 9, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err) // still running
	}

	got, err := s.GetTimerBreakdown(
		time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}

	wantBooks := []model.BookMinutes{
		{BookID: 2, Title: "Emma", Minutes: 45, Sessions: 1},
		{BookID: 1, Title: "Dune", Minutes: 30, Sessions: 2},
		{BookID: 3, Title: "", Minutes: 15, Sessions: 1},
	}
	if !reflect.DeepEqual(got.Books, wantBooks) {
		t.Errorf("Books = %+v, want %+v", got.Books, wantBooks)
	}
	wantDates := []model.DateMinutes{
		{Date: "2026-09-07", Minutes: 65},
		{Date: "2026-09-08", Minutes: 10},
		{Date: "2026-09-09", Minutes: 20},
	}
	if !reflect.DeepEqual(got.Dates, wantDates) {
		t.Errorf("Dates = %+v, want %+v", got.Dates, wantDates)
	}
	if got.WithoutBook != 5 {
		t.Errorf("WithoutBook = %d, want 5", got.WithoutBook)
	}
	if got.Total != 95 || got.Sessions != 5 {
		t.Errorf("Total, Sessions = %d, %d, want 95, 5", got.Total, got.Sessions)
	}
}

func TestGetTimerBreakdownWithNoSessions(t *testing.T) {
	s := testStore(t)

	got, err := s.GetTimerBreakdown(time.Now(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Books) != 0 || len(got.Dates) != 0 || got.Total != 0 || got.Sessions != 0 || got.WithoutBook != 0 {
		t.Errorf("breakdown of an empty history = %+v", got)
	}
}
