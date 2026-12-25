package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxWeeks bounds reading_time's window: ten years is past any history worth
// asking an assistant about, and keeps a mistaken huge number out of the
// date arithmetic.
const maxWeeks = 520

// maxWeeksByDate is the longest period reading_time lists date by date: a
// quarter. Years of daily entries would swamp the conversation.
const maxWeeksByDate = 13

const (
	defaultSessions = 10
	maxSessions     = 100
)

type readingTimeInput struct {
	Weeks *int `json:"weeks,omitempty" jsonschema:"How many calendar weeks back to include, counting the current week. From 1 to 520. Defaults to 1."`
}

type weekdayMinutes struct {
	Weekday string `json:"weekday" jsonschema:"Day of the week, lowercase English"`
	Minutes int    `json:"minutes" jsonschema:"Minutes read on that weekday, summed over the whole period. A session running past midnight counts on the day it started"`
}

type readingTimeOutput struct {
	Weeks            int              `json:"weeks" jsonschema:"The number of calendar weeks covered, the current week included"`
	TotalMinutes     int              `json:"total_minutes" jsonschema:"Minutes read in the period"`
	Sessions         int              `json:"sessions" jsonschema:"Number of completed timer sessions in the period"`
	MinutesByWeekday []weekdayMinutes `json:"minutes_by_weekday" jsonschema:"Monday to Sunday, always seven entries"`
	MinutesByBook    []bookMinutes    `json:"minutes_by_book" jsonschema:"One entry per book, most minutes first. Sessions without a book are not listed here"`
	WithoutBook      int              `json:"minutes_without_book" jsonschema:"Minutes from timer sessions with no book, included in total_minutes"`
	MinutesByDate    []dateMinutes    `json:"minutes_by_date,omitzero" jsonschema:"One entry per calendar date with reading, oldest first. Dates without reading are left out. Absent when weeks is more than 13"`
}

type bookMinutes struct {
	BookID   int    `json:"book_id" jsonschema:"Hardcover book id"`
	Title    string `json:"title" jsonschema:"Book title, empty when oku has not cached the book"`
	Minutes  int    `json:"minutes" jsonschema:"Minutes read in the period"`
	Sessions int    `json:"sessions" jsonschema:"Number of completed timer sessions in the period"`
}

type dateMinutes struct {
	Date    string `json:"date" jsonschema:"Local calendar date on which the sessions started, YYYY-MM-DD"`
	Minutes int    `json:"minutes" jsonschema:"Minutes read on that date"`
}

var weekdays = [7]string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

func readingTime(b Backend) sdk.ToolHandlerFor[readingTimeInput, readingTimeOutput] {
	return func(_ context.Context, _ *sdk.CallToolRequest, in readingTimeInput) (*sdk.CallToolResult, readingTimeOutput, error) {
		weeks, err := optionalInt("weeks", in.Weeks, 1, maxWeeks)
		if err != nil {
			return nil, readingTimeOutput{}, err
		}

		stats, err := b.TimerBreakdown(weeks)
		if err != nil {
			return nil, readingTimeOutput{}, fmt.Errorf("read timer sessions: %w", err)
		}

		out := readingTimeOutput{
			Weeks:            weeks,
			TotalMinutes:     stats.Total,
			Sessions:         stats.Sessions,
			MinutesByWeekday: make([]weekdayMinutes, len(weekdays)),
			MinutesByBook:    make([]bookMinutes, len(stats.Books)),
			WithoutBook:      stats.WithoutBook,
		}
		for i, book := range stats.Books {
			out.MinutesByBook[i] = bookMinutes{BookID: book.BookID, Title: book.Title, Minutes: book.Minutes, Sessions: book.Sessions}
		}
		if weeks <= maxWeeksByDate {
			out.MinutesByDate = make([]dateMinutes, len(stats.Dates))
			for i, d := range stats.Dates {
				out.MinutesByDate[i] = dateMinutes{Date: d.Date, Minutes: d.Minutes}
			}
		}
		for i, name := range weekdays {
			out.MinutesByWeekday[i] = weekdayMinutes{Weekday: name, Minutes: stats.Days[i]}
		}
		return nil, out, nil
	}
}

type listSessionsInput struct {
	Limit *int `json:"limit,omitempty" jsonschema:"How many sessions to return, from 1 to 100. Defaults to 10."`
}

type timerSession struct {
	BookID    int    `json:"book_id" jsonschema:"Hardcover book id, 0 when the session has no book"`
	BookTitle string `json:"book_title" jsonschema:"Book title, empty when there is no book or oku has not cached it"`
	StartedAt string `json:"started_at" jsonschema:"When the timer was started, RFC 3339 in local time"`
	Minutes   int    `json:"minutes" jsonschema:"Length in whole minutes"`
}

type listSessionsOutput struct {
	Sessions []timerSession `json:"sessions" jsonschema:"Most recent first, empty when no session was ever recorded"`
}

func listSessions(b Backend) sdk.ToolHandlerFor[listSessionsInput, listSessionsOutput] {
	return func(_ context.Context, _ *sdk.CallToolRequest, in listSessionsInput) (*sdk.CallToolResult, listSessionsOutput, error) {
		limit, err := optionalInt("limit", in.Limit, defaultSessions, maxSessions)
		if err != nil {
			return nil, listSessionsOutput{}, err
		}

		sessions, err := b.TimerList(limit)
		if err != nil {
			return nil, listSessionsOutput{}, fmt.Errorf("read timer sessions: %w", err)
		}

		out := listSessionsOutput{Sessions: make([]timerSession, len(sessions))}
		for i, s := range sessions {
			out.Sessions[i] = timerSession{
				BookID:    s.BookID,
				BookTitle: s.BookTitle,
				StartedAt: s.StartedAt.Local().Format(time.RFC3339),
				Minutes:   int(s.Duration().Minutes()),
			}
		}
		return nil, out, nil
	}
}
