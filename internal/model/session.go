package model

import "time"

// ReadingSession represents a timed reading session stored locally.
type ReadingSession struct {
	ID        int
	BookID    int // 0 = no book associated
	StartedAt time.Time
	EndedAt   *time.Time // nil = still running (should not be stored without end)
	Notes     string
	BookTitle string // denormalized for display
}

// Duration returns the session duration. Returns zero if EndedAt is nil.
func (s ReadingSession) Duration() time.Duration {
	if s.EndedAt == nil {
		return 0
	}
	return s.EndedAt.Sub(s.StartedAt)
}

// TimerState represents the currently running timer, stored as JSON in the state KV table.
type TimerState struct {
	BookID    int       `json:"book_id"`
	StartedAt time.Time `json:"started_at"`
}

// DayActivity represents total reading minutes for a single day.
type DayActivity struct {
	Date        time.Time
	Minutes     int
	Entries     int  // journal entries that day (progress updates, finished books, ...)
	HasActivity bool // progress update or finished book that day (no timer minutes required)
}

// WeeklyStats holds aggregated stats for a time period.
type WeeklyStats struct {
	Days       [7]int // minutes per day (Mon=0 .. Sun=6)
	Total      int    // total minutes in the period
	Sessions   int    // total number of sessions
	LongestDay int    // index of day with most reading
}

// TimerBreakdown is a period's timer minutes split by book and by date. All of
// it comes from the same sessions, so the parts add up to the totals.
type TimerBreakdown struct {
	WeeklyStats
	Books       []BookMinutes // sessions with a book, most minutes first
	WithoutBook int           // minutes of sessions with no book
	Dates       []DateMinutes // dates with minutes, oldest first
}

// BookMinutes is one book's share of a period.
type BookMinutes struct {
	BookID   int
	Title    string // empty when the book is not cached
	Minutes  int
	Sessions int
}

// DateMinutes is one local calendar date's share of a period.
type DateMinutes struct {
	Date    string // YYYY-MM-DD
	Minutes int
}
