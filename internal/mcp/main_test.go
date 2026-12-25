package mcp_test

import (
	"os"
	"testing"
	"time"
)

// TestMain pins the timezone to UTC, which the seeded sessions assume. Go
// buckets them by time.Local and SQLite by the TZ variable, which the driver
// reads once: pinning it inside a test is too late once a database is open.
func TestMain(m *testing.M) {
	os.Setenv("TZ", "UTC")
	time.Local = time.UTC
	os.Exit(m.Run())
}
