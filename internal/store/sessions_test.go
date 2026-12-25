package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/model"
)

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

func TestListSessionsCountsTheSameRowsAsTheBreakdown(t *testing.T) {
	s := testStore(t)
	seedSession(t, s, 0, 7, -5*time.Minute)  // clock went backwards: skipped
	seedSession(t, s, 0, 8, -30*time.Second) // under a minute: counted as 0
	if _, err := s.db.Exec(
		`INSERT INTO reading_sessions (book_id, started_at, ended_at, notes) VALUES (NULL, ?, ?, NULL)`,
		"2026-09-09T12:00:00Z", "2026-09-09T12:10:00Z",
	); err != nil {
		t.Fatal(err)
	}

	sessions, err := s.ListSessions(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[0].BookID != 0 || sessions[0].StartedAt.Day() != 9 || sessions[1].StartedAt.Day() != 8 {
		t.Errorf("sessions = %+v, want the ones of the 9th (no book) and the 8th", sessions)
	}
	got, err := s.GetTimerBreakdown(
		time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 9, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sessions != 2 || got.Total != 10 || got.WithoutBook != 10 {
		t.Errorf("Sessions, Total, WithoutBook = %d, %d, %d, want 2, 10, 10", got.Sessions, got.Total, got.WithoutBook)
	}
}
