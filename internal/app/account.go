package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Kameleon21/oku/internal/model"
)

const userIDKey = "user_id"

// accountStateKeys are the state entries that belong to one Hardcover
// account rather than to this device: the per-status sync stamps, the
// reading queue order, the account's privacy setting and the active books.
func accountStateKeys() []string {
	keys := []string{queueStateKey, privacySettingKey, activeBookIDKey, activeBookIDsKey, lastProgressKey}
	for _, status := range model.AllStatuses {
		keys = append(keys, syncStateKey(status))
	}
	return keys
}

// cacheOwner is the Hardcover account the cached library belongs to, 0 when
// none was recorded.
func (a *App) cacheOwner() (int, error) {
	raw, err := a.store.GetState(userIDKey)
	if err != nil {
		return 0, err
	}
	id, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || id < 0 {
		return 0, nil
	}
	return id, nil
}

// OwnsCache reports whether the cached library is that of the account the
// client is signed in as. It is false when nobody is recorded as the owner.
//
// Unlike RememberUser it changes nothing, so a caller that only reads can
// ask without dropping another account's library. The signed-in account is
// looked up once and kept, a client's login being fixed; the owner is read
// every time, since another process may sync or sign in.
func (a *App) OwnsCache(ctx context.Context) (bool, error) {
	if err := a.requireOnline(); err != nil {
		return false, err
	}
	owner, err := a.cacheOwner()
	if err != nil || owner == 0 {
		return false, err
	}
	a.signedInMu.Lock()
	defer a.signedInMu.Unlock()
	if a.signedInID == 0 {
		id, _, err := a.hc.GetMe(ctx)
		if err != nil {
			return false, err
		}
		a.signedInID = id
	}
	return a.signedInID == owner, nil
}

// RememberUser records the Hardcover account the client is signed in as and
// reports whether that dropped a previous account's cache. When a different
// account was recorded before, everything cached for it is dropped first, so
// its library is never shown as the new account's. With no account recorded
// yet nothing is dropped. The new ID is stored last: a clear that fails is
// retried the next time.
func (a *App) RememberUser(id int) (cleared bool, err error) {
	prev, err := a.cacheOwner()
	if err != nil {
		return false, err
	}
	if prev > 0 && prev != id {
		if err := a.store.ClearAccount(accountStateKeys()); err != nil {
			return false, fmt.Errorf("clear the previous account's cache: %w", err)
		}
		cleared = true
	}
	if err := a.store.SetState(userIDKey, strconv.Itoa(id)); err != nil {
		return cleared, fmt.Errorf("record the signed-in account: %w", err)
	}
	return cleared, nil
}
