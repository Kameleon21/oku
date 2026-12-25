package mcp

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/app"
)

// A tool that writes has to say something else about a lost connection than
// one that reads: its request may have gone through.
func TestDoKeepsAToolsOwnWording(t *testing.T) {
	login := Login{Connect: func() (Online, error) { return nil, nil }}
	lost := &api.NetworkError{Err: errors.New("reset")}

	err := login.do(func(Online) error { return fmt.Errorf("add: %w", toolError("check list_library first")) })
	if err == nil || err.Error() != "check list_library first" {
		t.Errorf("err = %v, want the tool's own words", err)
	}

	err = login.do(func(Online) error { return lost })
	if err == nil || strings.Contains(strings.ToLower(err.Error()), "again") {
		t.Errorf("err = %v, which tells any tool, a writing one too, to try again", err)
	}
}

func TestAddWordingWhenTimeRanOut(t *testing.T) {
	if got := addWording(app.ErrAddNoTime).Error(); !strings.Contains(got, "not enough time") {
		t.Errorf("wording = %q", got)
	}
}
