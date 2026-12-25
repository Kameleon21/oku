// Package mcp serves oku's data to AI assistants over the Model Context
// Protocol. It is a front door beside the CLI and the dashboard: every tool
// is written against Backend and nothing else.
package mcp

import (
	"context"
	"fmt"

	"github.com/Kameleon21/oku/internal/model"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Backend is what the tools need from the app, in the server's own terms.
// *app.App is the production backend.
type Backend interface {
	// TimerStats sums the timer sessions of the last weeks calendar weeks,
	// the current one included.
	TimerStats(weeks int) (model.WeeklyStats, error)
}

// maxWeeks bounds reading_time's window: ten years is past any history worth
// asking an assistant about, and keeps a mistaken huge number out of the
// date arithmetic.
const maxWeeks = 520

// NewServer builds the MCP server with every tool registered. version is
// oku's own, reported to the client.
func NewServer(b Backend, version string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "oku", Title: "oku", Version: version}, nil)

	sdk.AddTool(s, &sdk.Tool{
		Name: "reading_time",
		Description: "How long the user spent reading, from oku's reading timer: total minutes, " +
			"number of timer sessions and minutes per weekday, over the last N calendar weeks " +
			"(weeks start on Monday; 1 means the current week so far; at most 520). " +
			"Over several weeks, each weekday's minutes are summed across all of them. " +
			"Only finished timer sessions count: a timer still running is not included, " +
			"and neither is reading done without the timer.",
		Annotations: &sdk.ToolAnnotations{Title: "Reading time", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, readingTime(b))

	return s
}

// Run serves one client over the given transport until it disconnects or ctx
// is cancelled.
func Run(ctx context.Context, b Backend, version string, t sdk.Transport) error {
	return NewServer(b, version).Run(ctx, t)
}

type readingTimeInput struct {
	Weeks *int `json:"weeks,omitempty" jsonschema:"How many calendar weeks back to include, counting the current week. From 1 to 520. Defaults to 1."`
}

type weekdayMinutes struct {
	Weekday string `json:"weekday" jsonschema:"Day of the week, lowercase English"`
	Minutes int    `json:"minutes" jsonschema:"Minutes read on that weekday, summed over the whole period"`
}

type readingTimeOutput struct {
	Weeks            int              `json:"weeks" jsonschema:"The number of calendar weeks covered, the current week included"`
	TotalMinutes     int              `json:"total_minutes" jsonschema:"Minutes read in the period"`
	Sessions         int              `json:"sessions" jsonschema:"Number of completed timer sessions in the period"`
	MinutesByWeekday []weekdayMinutes `json:"minutes_by_weekday" jsonschema:"Monday to Sunday, always seven entries"`
}

var weekdays = [7]string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

func readingTime(b Backend) sdk.ToolHandlerFor[readingTimeInput, readingTimeOutput] {
	return func(_ context.Context, _ *sdk.CallToolRequest, in readingTimeInput) (*sdk.CallToolResult, readingTimeOutput, error) {
		// Only a missing value defaults: an explicit 0 is out of range.
		weeks := 1
		if in.Weeks != nil {
			weeks = *in.Weeks
		}
		if weeks < 1 || weeks > maxWeeks {
			return nil, readingTimeOutput{}, fmt.Errorf("weeks must be between 1 and %d (got %d)", maxWeeks, weeks)
		}

		stats, err := b.TimerStats(weeks)
		if err != nil {
			return nil, readingTimeOutput{}, fmt.Errorf("read timer sessions: %w", err)
		}

		out := readingTimeOutput{
			Weeks:            weeks,
			TotalMinutes:     stats.Total,
			Sessions:         stats.Sessions,
			MinutesByWeekday: make([]weekdayMinutes, len(weekdays)),
		}
		for i, name := range weekdays {
			out.MinutesByWeekday[i] = weekdayMinutes{Weekday: name, Minutes: stats.Days[i]}
		}
		return nil, out, nil
	}
}

func boolPtr(v bool) *bool { return &v }
