package app

import (
	"fmt"
	"testing"

	"github.com/Kameleon21/oku/internal/api"
)

func TestSyncStatsKeepsGoalsWhenTheJournalIsRefused(t *testing.T) {
	hc := newFakeHardcover()
	hc.goals = []api.APIGoal{{ID: 7, Goal: 24, Metric: "book"}}
	hc.errs = map[string]error{"ListReadingJournals": &api.StatusError{Code: 403, APIError: "insufficient_scope", Scope: "read:journal"}}
	a := newTestAppWith(t, hc)
	if err := a.store.SetState(userIDKey, "1"); err != nil {
		t.Fatal(err)
	}

	err := a.SyncStats(t.Context())
	if _, ok := MissingPermission(err); !ok {
		t.Fatalf("SyncStats err = %v, want the missing permission", err)
	}
	goals, err := a.store.ListGoals()
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 1 || goals[0].ID != 7 {
		t.Fatalf("cached goals = %+v, want goal 7 despite the refused journal", goals)
	}
}

// A refused permission is explained with the remedy the client attached to
// it, and without one when the client knew none.
func TestMissingPermissionSaysHowToGetIt(t *testing.T) {
	refused := &api.StatusError{Code: 403, APIError: "insufficient_scope", Scope: "read:goals"}
	const why = "Hardcover hasn't granted oku the read:goals permission, needed for reading goals"
	if got, ok := MissingPermission(fmt.Errorf("goals: %w", refused)); !ok || got != why {
		t.Fatalf("MissingPermission = %q, %v; want %q", got, ok, why)
	}
	refused.Remedy = "Run the fix"
	if got, _ := MissingPermission(fmt.Errorf("goals: %w", refused)); got != why+". Run the fix" {
		t.Fatalf("MissingPermission = %q, want the remedy after the explanation", got)
	}
}

// A refusal's scope names are Hardcover's own text, so only permissions oku
// asks for are repeated, and the remedy is given even when none is left.
func TestMissingPermissionNamesOnlyKnownPermissions(t *testing.T) {
	const unnamed = "Hardcover hasn't granted oku a permission this needs. Run the fix"
	for scope, want := range map[string]string{
		"":                       unnamed,
		"anything else":          unnamed,
		"read:goals:x surprise ": "Hardcover hasn't granted oku the read:goals permission, needed for reading goals. Run the fix",
	} {
		err := &api.StatusError{Code: 403, APIError: "insufficient_scope", Scope: scope, Remedy: "Run the fix"}
		if got, ok := MissingPermission(err); !ok || got != want {
			t.Errorf("scope %q: MissingPermission = %q, %v; want %q", scope, got, ok, want)
		}
	}
}

func TestForbiddenIsAboutTheLoginOnly(t *testing.T) {
	for apiError, want := range map[string]bool{
		"": true, "insufficient_scope": true,
		"unsupported_operation": false, "top_level_limit_exceeded": false, "request_exceeds_capacity": false,
	} {
		if got := Forbidden(&api.StatusError{Code: 403, APIError: apiError}); got != want {
			t.Errorf("Forbidden(403 %q) = %v, want %v", apiError, got, want)
		}
	}
	if !LoginRejected(fmt.Errorf("GetMe: %w", &api.AuthError{})) {
		t.Error("an answer with no user is not a rejected login")
	}
}
