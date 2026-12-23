package main

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// accountPageRows caps the cached rows one page request returns: the Home and History shelves
// scroll through this many, and ?fresh=1 fetches a new set before they are read.
const accountPageRows = 300

// GET /api/account: the Settings view - state, counts, cookie path. Cookie names and values never
// reach the browser.
func handleAccount(a *accountManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.status(time.Now()))
	}
}

// ytListRefresh is the one network call a ?fresh=1 request may make.
type ytListRefresh func(ctx context.Context, now time.Time, fresh bool) (int, accountState)

// handleYTList serves a cached yt_items kind. Without ?fresh it never touches the network, so the
// Home screen paints from SQLite even when YouTube is slow or the account is blocked.
func handleYTList(store *Store, a *accountManager, kind string, refresh ytListRefresh) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		// The whole ?fresh contract: only 1/true re-reads YouTube. Any other value, "0" and "false"
		// included, means the caller wants the cache.
		if f := r.URL.Query().Get("fresh"); f == "1" || f == "true" {
			refresh(r.Context(), now, true)
			now = time.Now()
		}
		videos := store.ytItems(kind, accountPageRows)
		if videos == nil {
			videos = []ytItem{}
		}
		s := a.status(now)
		writeJSON(w, map[string]any{
			"videos": videos, "state": s.State, "message": s.Message, "refreshedAt": s.LastFetched,
		})
	}
}

func handleRecommended(store *Store, a *accountManager) http.HandlerFunc {
	return handleYTList(store, a, "recommended", a.refreshRecommended)
}

func handleYTHistory(store *Store, a *accountManager) http.HandlerFunc {
	return handleYTList(store, a, "yt_history", a.refreshYTHistory)
}

// POST /api/account/import follows every channel the cookie account subscribes to.
func handleAccountImport(a *accountManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		report, st, err := a.importSubscriptions(r.Context(), time.Now())
		if err != nil {
			httpErr(w, http.StatusBadGateway, "YouTube subscription import failed.")
			return
		}
		writeJSON(w, map[string]any{"added": report.Added, "skipped": report.Skipped, "state": st})
	}
}

// POST /api/account/try ends the 24 h silence after YouTube blocked the account.
func handleAccountReset(a *accountManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.resetBlock(time.Now())
		writeJSON(w, a.status(time.Now()))
	}
}

// POST /api/account/liked re-reads the Liked videos playlist into the local list of the same name.
func handleAccountLiked(a *accountManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, st, err := a.refreshLiked(r.Context(), time.Now(), true)
		if err != nil {
			if errors.Is(err, errPlaylistOwned) {
				httpErr(w, http.StatusConflict, err.Error())
				return
			}
			httpErr(w, http.StatusBadGateway, "Liked videos sync failed.")
			return
		}
		writeJSON(w, map[string]any{"liked": n, "state": st})
	}
}
