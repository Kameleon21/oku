package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Kameleon21/oku/internal/model"
)

// ChangeStatus reads 0 as the single active book; an add must not, whoever
// calls it.
func TestAddWantToReadNeverMeansTheActiveBook(t *testing.T) {
	hc := newFakeHardcover()
	a := newTestAppWith(t, hc)
	upsertReadingBook(t, a, 100, 1, "Dune")
	if err := a.AddActiveBook(1); err != nil {
		t.Fatal(err)
	}

	for _, id := range []int{0, -1} {
		if _, err := a.AddWantToRead(context.Background(), id); err == nil {
			t.Errorf("id %d was accepted", id)
		}
	}

	if len(hc.calls) != 0 {
		t.Errorf("sent %v, want nothing", hc.calls)
	}
	if ub := cachedUserBook(t, a, 1); ub.StatusID != model.StatusCurrentlyReading {
		t.Errorf("the active book moved to %v", ub.StatusID)
	}
}

func TestAddWantToReadInsertsOnceWhateverTheOutcome(t *testing.T) {
	hc := newFakeHardcover()
	hc.errs = map[string]error{"InsertUserBook": errors.New("reset")}
	a := newTestAppWith(t, hc)

	if _, err := a.AddWantToRead(context.Background(), 42); !errors.Is(err, ErrAddUnconfirmed) {
		t.Fatalf("err = %v, want ErrAddUnconfirmed", err)
	}
	assertCalls(t, hc, "InsertUserBook", "InsertUserBook(42, 1)")

	hc.errs = nil
	for i, want := range []bool{true, false} {
		got, err := a.AddWantToRead(context.Background(), 42)
		if err != nil || got.Added != want || got.Status != model.StatusWantToRead {
			t.Fatalf("add %d = %+v, %v; want added %v on want-to-read", i, got, err, want)
		}
	}
	assertCalls(t, hc, "InsertUserBook", "InsertUserBook(42, 1)", "InsertUserBook(42, 1)")
}
