package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kameleon21/oku/internal/api"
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
	ownCache(t, a, "1")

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

func ownCache(t *testing.T, a *App, userID string) {
	t.Helper()
	if err := a.store.SetState(userIDKey, userID); err != nil {
		t.Fatal(err)
	}
}

// slowHardcover takes its time to answer, and like the real client gives up
// when the context does.
type slowHardcover struct {
	*fakeHardcover
	check, insert time.Duration
	checkLimit    time.Duration // how long the check was given
	inserting     func()        // runs once an insert is on its way
}

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return &api.NetworkError{Err: ctx.Err()}
	}
}

func (s *slowHardcover) LibraryEntry(ctx context.Context, bookID int) (api.LibraryEntry, error) {
	if deadline, ok := ctx.Deadline(); ok {
		s.checkLimit = time.Until(deadline)
	}
	if err := wait(ctx, s.check); err != nil {
		return api.LibraryEntry{}, err
	}
	return s.fakeHardcover.LibraryEntry(ctx, bookID)
}

func (s *slowHardcover) InsertUserBook(ctx context.Context, bookID, statusID int) (int, error) {
	if s.inserting != nil {
		s.inserting()
	}
	id, err := s.fakeHardcover.InsertUserBook(ctx, bookID, statusID)
	if waitErr := wait(ctx, s.insert); waitErr != nil {
		return 0, waitErr
	}
	return id, err
}

func TestAddWantToReadStopsBeforeAnInsertItCouldNotHearBackFrom(t *testing.T) {
	hc := &slowHardcover{fakeHardcover: newFakeHardcover()}
	a := newTestAppWith(t, hc)

	short, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.AddWantToRead(short, 42); !errors.Is(err, ErrAddNoTime) {
		t.Errorf("with 5 seconds left: err = %v, want ErrAddNoTime", err)
	}

	hc.check = time.Hour
	shorter, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := a.AddWantToRead(shorter, 42); !Unreachable(err) || errors.Is(err, ErrAddUnconfirmed) {
		t.Errorf("with a check that never answers: err = %v, want a plain timeout", err)
	}

	assertCalls(t, hc.fakeHardcover, "InsertUserBook")
}

func TestAddWantToReadBoundsTheCheck(t *testing.T) {
	hc := &slowHardcover{fakeHardcover: newFakeHardcover()}
	a := newTestAppWith(t, hc)
	ownCache(t, a, "1")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	if _, err := a.AddWantToRead(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if hc.checkLimit <= 0 || hc.checkLimit > 15*time.Second {
		t.Errorf("the check was given %v, want at most 15s", hc.checkLimit)
	}
}

func TestAddWantToReadCutOffDuringTheInsertIsUnconfirmed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	hc := &slowHardcover{fakeHardcover: newFakeHardcover(), insert: time.Hour, inserting: cancel}
	a := newTestAppWith(t, hc)

	if _, err := a.AddWantToRead(ctx, 42); !errors.Is(err, ErrAddUnconfirmed) {
		t.Errorf("err = %v, want ErrAddUnconfirmed", err)
	}
}

func TestAddWantToReadCanGiveUpWaitingForAnotherAdd(t *testing.T) {
	hc := &slowHardcover{fakeHardcover: newFakeHardcover()}
	a := newTestAppWith(t, hc)
	ownCache(t, a, "1")
	var timedOut, cancelled error
	hc.inserting = func() {
		// The first add holds its place while these two wait for it.
		short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, timedOut = a.AddWantToRead(short, 43)
		gone, cancel := context.WithCancel(context.Background())
		cancel()
		_, cancelled = a.AddWantToRead(gone, 43)
	}

	if _, err := a.AddWantToRead(context.Background(), 42); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(timedOut, ErrAddNoTime) || !errors.Is(cancelled, context.Canceled) {
		t.Errorf("waiting adds = %v and %v, want ErrAddNoTime and context.Canceled", timedOut, cancelled)
	}
	assertCalls(t, hc.fakeHardcover, "LibraryEntry", "LibraryEntry(42)")
}

// Neither the shelf nor the active list of whoever owns the cache is touched.
func TestAddWantToReadLeavesAnotherAccountsCacheAlone(t *testing.T) {
	for name, owner := range map[string]string{"another account": "2", "unknown": ""} {
		t.Run(name, func(t *testing.T) {
			hc := newFakeHardcover() // signed in as 1
			a := newTestAppWith(t, hc)
			upsertReadingBook(t, a, 100, 42, "Dune")
			if err := a.AddActiveBook(42); err != nil {
				t.Fatal(err)
			}
			ownCache(t, a, owner)

			for _, added := range []bool{true, false} {
				got, err := a.AddWantToRead(context.Background(), 42)
				if !errors.Is(err, ErrOtherCache) || !errors.Is(err, ErrCacheRefresh) || got.Added != added {
					t.Fatalf("AddWantToRead() = %+v, %v; want added %v and ErrOtherCache", got, err, added)
				}
			}

			assertCalls(t, hc, "InsertUserBook", "InsertUserBook(42, 1)")
			assertCalls(t, hc, "ListUserBooks")
			assertActiveIDs(t, a, []int{42})
			if ub := cachedUserBook(t, a, 42); ub.StatusID != model.StatusCurrentlyReading {
				t.Errorf("cached book moved to %v", ub.StatusID)
			}
		})
	}
}

// switchingHardcover has somebody else sign in while a shelf is being read.
type switchingHardcover struct {
	*fakeHardcover
	listing func()
}

func (s *switchingHardcover) ListUserBooks(ctx context.Context, statusID int) ([]api.APIUserBook, error) {
	books, err := s.fakeHardcover.ListUserBooks(ctx, statusID)
	s.listing()
	return books, err
}

// The shelf read for one account must not land in a cache that became
// another's while it was on its way.
func TestAddWantToReadDropsAShelfReadForAPreviousOwner(t *testing.T) {
	hc := &switchingHardcover{fakeHardcover: newFakeHardcover()} // signed in as 1
	a := newTestAppWith(t, hc)
	ownCache(t, a, "1")
	hc.listing = func() {
		if _, err := a.RememberUser(2); err != nil {
			t.Error(err)
		}
	}

	got, err := a.AddWantToRead(context.Background(), 42)
	if !errors.Is(err, ErrOtherCache) || !got.Added {
		t.Fatalf("AddWantToRead() = %+v, %v; want added and ErrOtherCache", got, err)
	}
	if ub, err := a.CachedUserBook(42); err != nil || ub != nil {
		t.Errorf("cache of account 2 holds %+v, %v; want nothing", ub, err)
	}
	if stamp, _ := a.store.GetState(syncStateKey(model.StatusWantToRead)); stamp != "" {
		t.Errorf("shelf marked as synced at %q", stamp)
	}
}
