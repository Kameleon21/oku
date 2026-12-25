package app

import (
	"errors"
	"testing"

	"github.com/Kameleon21/oku/internal/api"
	"github.com/Kameleon21/oku/internal/model"
)

func TestFindBooksReportsDetailsItCouldNotLoad(t *testing.T) {
	released := "1965-08-01"
	refused := errors.New("refused")
	hc := newFakeHardcover()
	hc.search = []api.TypesenseBookDoc{{ID: 1, Title: "Dune"}}
	hc.ratings = map[int]api.APIBook{1: {ID: 1, ReleaseDate: &released}}
	a := newTestAppWith(t, hc)

	results, partial, err := a.FindBooks(t.Context(), "dune", 5, model.SearchModeBook)
	if err != nil || partial != nil || len(results) != 1 || results[0].Year != 1965 {
		t.Fatalf("FindBooks = %+v, %v, %v; want Dune from 1965", results, partial, err)
	}

	hc.errs = map[string]error{"GetBookRatingsByIDs": refused}
	results, partial, err = a.FindBooks(t.Context(), "dune", 5, model.SearchModeBook)
	if err != nil || !errors.Is(partial, refused) || len(results) != 1 || results[0].Year != 0 {
		t.Fatalf("FindBooks = %+v, %v, %v; want Dune without a year and why", results, partial, err)
	}
	// The other callers of a search have no use for the reason.
	if results, err := a.SearchBooks(t.Context(), "dune", 5, model.SearchModeBook); err != nil || len(results) != 1 {
		t.Fatalf("SearchBooks = %+v, %v; want the results alone", results, err)
	}
}
