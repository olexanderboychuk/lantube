package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	homeTTL           = 10 * time.Minute
	ytLibraryTTL      = 30 * time.Minute
	ytBlockDuration   = 24 * time.Hour
	likedPlaylistName = "Liked videos"
	accountRowsLimit  = 10000
)

const (
	recommendedBrowseID   = "FEwhat_to_watch"
	historyBrowseID       = "FEhistory"
	likedBrowseID         = "VLLL"
	subscriptionsBrowseID = "FEsubscriptions"
)

type accountManager struct {
	store       *Store
	cookiesPath string
	// mu is the network lock: InnerTube requests are serialised, one per page kind at a time.
	mu sync.Mutex
	// viewMu guards the two fields the status endpoint needs. It is never held across a request, so
	// a phone polling /api/account while a 12 MB page downloads gets an answer immediately.
	viewMu       sync.Mutex
	jar          *cookieJar
	blockedUntil time.Time
	lastFetch    map[string]time.Time
}

func newAccountManager(store *Store, cookiesPath string) *accountManager {
	if p, err := filepath.Abs(cookiesPath); err == nil {
		cookiesPath = p
	}
	return &accountManager{store: store, cookiesPath: cookiesPath, lastFetch: map[string]time.Time{}}
}

type accountStatus struct {
	State               accountState `json:"state"`
	Message             string       `json:"message,omitempty"`
	CookiePath          string       `json:"cookiePath"`
	LastFetched         int64        `json:"lastFetched"`
	Recommended         int          `json:"recommended"`
	YTHistory           int          `json:"ytHistory"`
	Liked               int          `json:"liked"`
	Channels            int          `json:"channels"`
	BlockedUntil        int64        `json:"blockedUntil,omitempty"`
	InsecurePermissions bool         `json:"insecurePermissions,omitempty"`
}

type importReport struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

func (a *accountManager) ensureJar() (*cookieJar, accountState, string) {
	a.viewMu.Lock()
	defer a.viewMu.Unlock()
	fi, err := os.Stat(a.cookiesPath)
	if err != nil {
		a.jar = nil
		if errors.Is(err, os.ErrNotExist) {
			return nil, stateNoCookies, "YouTube cookie export not found."
		}
		return nil, stateCookiesIncomplete, "Cannot read YouTube cookie export."
	}
	if a.jar != nil && fi.ModTime().Equal(a.jar.ModTime) {
		if !a.jar.Auth.LoggedIn {
			return nil, stateCookiesIncomplete, "Cookie export is missing login cookies."
		}
		return a.jar, "", ""
	}
	jar, err := readCookieJar(a.cookiesPath)
	if err != nil {
		a.jar = nil
		return nil, stateCookiesIncomplete, "Cannot read YouTube cookie export."
	}
	a.jar = jar
	if !jar.Auth.LoggedIn {
		return nil, stateCookiesIncomplete, "Cookie export is missing login cookies."
	}
	return jar, "", ""
}

func (a *accountManager) blocked(now time.Time) bool {
	a.viewMu.Lock()
	defer a.viewMu.Unlock()
	if a.blockedUntil.IsZero() {
		if _, _, until, _ := a.store.accountStateRow(); until > 0 {
			a.blockedUntil = time.Unix(until, 0)
		}
	}
	return now.Before(a.blockedUntil)
}

func (a *accountManager) currentState() (accountState, string) {
	st, msg, _, _ := a.store.accountStateRow()
	if st == "" {
		return stateUnavailable, "Nothing fetched yet."
	}
	return st, msg
}

func (a *accountManager) saveState(st accountState, msg string, now time.Time) {
	until := time.Time{}
	if st == stateBlocked {
		until = now.Add(ytBlockDuration)
		a.viewMu.Lock()
		a.blockedUntil = until
		a.viewMu.Unlock()
	}
	_ = a.store.setAccountState(st, msg, until, now)
}

// responseState turns a browse response into an account state. accountStateOf already rejected
// blocks, quota and sign-in prompts, so any other 2xx we served is working; whether it held any
// cards is the caller's problem, because only the caller knows what its page holds (video lockups,
// channel cards) and whether an empty list would replace a non-empty cache. items is the count the
// caller parsed: cards that parsed outrank the marker scan, because "captcha" and "consent" appear
// in ordinary titles, and answering 0 here would park a working account in a 24 h hard stop.
func responseState(status int, body []byte, items int) accountState {
	if st := accountStateOf(status, body, items); st != stateUnavailable {
		return st
	}
	if status >= 200 && status < 300 && !strings.Contains(string(body), `"signInEndpoint"`) {
		return stateWorking
	}
	return stateUnavailable
}

// fetchPage is called with mu held; it serializes InnerTube requests and applies the shared block,
// cookie and state handling before any caller replaces cached rows. current is how many rows that
// kind holds now, which is what tells an empty feed apart from a YouTube shape change.
func (a *accountManager) fetchPage(ctx context.Context, now time.Time, browseID, params, continuation string, current int) ([]ytItem, string, accountState, error) {
	jar, st, msg := a.ensureJar()
	if jar == nil {
		a.saveState(st, msg, now)
		return nil, "", st, nil
	}
	body, status, err := ytBrowse(ctx, jar, browseID, params, continuation)
	if err != nil {
		if ctx.Err() != nil {
			// The phone navigated away mid-request; YouTube told us nothing.
			return nil, "", a.currentStateValue(), err
		}
		a.saveState(stateUnavailable, err.Error(), now)
		return nil, "", stateUnavailable, err
	}
	items, cont, _ := walkBrowse(body)
	st = responseState(status, body, len(items))
	if st == stateWorking && len(items) == 0 && current > 0 {
		// Cards used to parse from this page and none do now: YouTube renamed its renderers. Keep
		// the rows and say so instead of replacing Home with an empty shelf.
		st = stateUnavailable
	}
	return items, cont, st, nil
}

func (a *accountManager) cached(kind string, now time.Time, ttl time.Duration) bool {
	at, ok := a.lastFetch[kind]
	return ok && now.Sub(at) >= 0 && now.Sub(at) < ttl
}

func (a *accountManager) refreshRecommended(ctx context.Context, now time.Time, fresh bool) (int, accountState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.blocked(now) {
		return 0, stateBlocked
	}
	if !fresh && a.cached("recommended", now, homeTTL) {
		st, _ := a.currentState()
		return a.store.countYTItems("recommended"), st
	}
	items, _, st, err := a.fetchPage(ctx, now, recommendedBrowseID, "", "", a.store.countYTItems("recommended"))
	if err != nil {
		return 0, st
	}
	if st != stateWorking {
		a.saveState(st, stateMessage(st), now)
		return 0, st
	}
	a.saveState(stateWorking, "", now)
	finished := a.store.finishedVideoIDs()
	inFeed := map[string]bool{}
	for _, it := range a.store.feed(accountRowsLimit) {
		inFeed[it.ID] = true
	}
	out := make([]ytItem, 0, 30)
	for _, it := range items {
		if finished[it.ID] || inFeed[it.ID] || it.Duration == 0 {
			continue
		}
		out = append(out, it)
		if len(out) == 30 {
			break
		}
	}
	if err := a.store.replaceYTItems("recommended", out, now); err != nil {
		a.saveState(stateUnavailable, err.Error(), now)
		return 0, stateUnavailable
	}
	a.lastFetch["recommended"] = now
	return len(out), stateWorking
}

func (a *accountManager) refreshYTHistory(ctx context.Context, now time.Time, fresh bool) (int, accountState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.blocked(now) {
		return 0, stateBlocked
	}
	if !fresh && a.cached("yt_history", now, ytLibraryTTL) {
		st, _ := a.currentState()
		return a.store.countYTItems("yt_history"), st
	}
	items, _, st, err := a.fetchPage(ctx, now, historyBrowseID, "", "", a.store.countYTItems("yt_history"))
	if err != nil {
		return 0, st
	}
	if st != stateWorking {
		a.saveState(st, stateMessage(st), now)
		return 0, st
	}
	a.saveState(stateWorking, "", now)
	if err := a.store.replaceYTItems("yt_history", items, now); err != nil {
		a.saveState(stateUnavailable, err.Error(), now)
		return 0, stateUnavailable
	}
	a.lastFetch["yt_history"] = now
	return len(items), stateWorking
}

// refreshLiked replaces the local "Liked videos" list with the account's. The third result is an
// error the caller must show the user (a playlist of theirs is in the way), not an account problem.
func (a *accountManager) refreshLiked(ctx context.Context, now time.Time, fresh bool) (int, accountState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.blocked(now) {
		return 0, stateBlocked, nil
	}
	if !fresh && a.cached("liked", now, ytLibraryTTL) {
		return a.likedCount(), a.currentStateValue(), nil
	}
	// Checked before the request: a user playlist under this name is settled from the database, and
	// finding it after the fetch would spend a logged-in page to deliver a refusal.
	pid, err := a.store.ensureSyncedPlaylist(likedPlaylistName, now)
	if err != nil {
		return 0, a.currentStateValue(), err
	}
	items, _, st, err := a.fetchPage(ctx, now, likedBrowseID, "", "", a.likedCount())
	if err != nil {
		return 0, st, err
	}
	if st != stateWorking {
		a.saveState(st, stateMessage(st), now)
		return 0, st, nil
	}
	a.saveState(stateWorking, "", now)
	if len(items) > 100 {
		items = items[:100]
	}
	playlist := make([]playlistItem, len(items))
	for i, it := range items {
		playlist[i] = playlistItem{ID: it.ID, Title: it.Title, Thumbnail: it.Thumbnail, Channel: it.Channel, Duration: it.Duration}
	}
	if err := a.store.replacePlaylistItems(pid, playlist, now); err != nil {
		a.saveState(stateUnavailable, err.Error(), now)
		return 0, stateUnavailable, err
	}
	a.lastFetch["liked"] = now
	return len(items), stateWorking, nil
}

func stateMessage(st accountState) string {
	switch st {
	case stateCookiesRejected:
		return "YouTube rejected the cookie export."
	case stateBlocked:
		return "YouTube temporarily blocked account requests."
	case stateUnavailable:
		return "YouTube account response was unavailable."
	default:
		return ""
	}
}
func (a *accountManager) currentStateValue() accountState { st, _ := a.currentState(); return st }

// likedCount reads the number only: the account page shows a count, the list itself is a separate
// request.
func (a *accountManager) likedCount() int {
	return a.store.playlistItemCount(likedPlaylistName)
}

// status never touches the network and never waits for one: the Home screen asks for it on every
// load, and a refresh in flight can hold the InnerTube lock for up to ytTimeout.
func (a *accountManager) status(now time.Time) accountStatus {
	jar, cookieState, cookieMessage := a.ensureJar()
	state, message := a.currentState()
	if cookieState != "" {
		state, message = cookieState, cookieMessage
	}
	isBlocked := a.blocked(now)
	if isBlocked {
		state, message = stateBlocked, stateMessage(stateBlocked)
	} else if state == stateBlocked {
		// The block expired or the user pressed Try again; nothing else overwrites the row.
		state, message = stateUnavailable, "Nothing fetched yet."
	}
	_, _, until, updated := a.store.accountStateRow()
	out := accountStatus{State: state, Message: message, CookiePath: a.cookiesPath, LastFetched: updated, Recommended: a.store.countYTItems("recommended"), YTHistory: a.store.countYTItems("yt_history"), Liked: a.likedCount(), Channels: len(a.store.listSubs())}
	if isBlocked {
		out.BlockedUntil = until // the stored deadline, so a restart still knows when it ends
	}
	if jar != nil {
		out.InsecurePermissions = jar.WorldReadable
	}
	return out
}

// resetBlock lifts the 24 h silence and clears the stored state with it: leaving "blocked" in the
// row would keep the banner up until some unrelated refresh happened to overwrite it.
func (a *accountManager) resetBlock(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.viewMu.Lock()
	a.blockedUntil = time.Time{}
	a.viewMu.Unlock()
	_ = a.store.setAccountState("", "", time.Time{}, now)
}

// collectSubscriptions reads the channels the user follows and the token for the next page in one
// pass over the browse response.
func collectSubscriptions(body []byte) (ids []string, continuation string) {
	var root any
	if json.Unmarshal(body, &root) != nil {
		return nil, ""
	}
	seen := map[string]bool{}
	// The subscription grid is the only place a channel id means "the user follows this": the header
	// carries the viewer's own channel, the guide a capped rail, and onResponseReceivedEndpoints
	// whatever YouTube wanted to show after the page.
	var visit func(any)
	visit = func(node any) {
		switch v := node.(type) {
		case map[string]any:
			if endpoint, ok := v["browseEndpoint"].(map[string]any); ok {
				if id, _ := endpoint["browseId"].(string); validChannelID(id) && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
			if continuation == "" {
				if c, ok := v["continuationItemRenderer"].(map[string]any); ok {
					continuation = pathStr(c, "continuationEndpoint", "continuationCommand", "token")
				} else if c, ok := v["continuationItemViewModel"].(map[string]any); ok {
					continuation = pathStr(c, "continuationCommand", "innertubeCommand", "continuationCommand", "token")
				}
			}
			for key, child := range v {
				if skipKeys[key] {
					continue
				}
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		}
	}
	visit(root)
	return ids, continuation
}

var skipKeys = map[string]bool{
	"header":                      true,
	"topbar":                      true,
	"guide":                       true,
	"onResponseReceivedEndpoints": true,
	"microformat":                 true,
	"alerts":                      true,
	"liveChat":                    true,
	"trackingParams":              true,
}

func (a *accountManager) importSubscriptions(ctx context.Context, now time.Time) (importReport, accountState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var report importReport
	if a.blocked(now) {
		return report, stateBlocked, nil
	}
	jar, st, msg := a.ensureJar()
	if jar == nil {
		a.saveState(st, msg, now)
		return report, st, nil
	}
	seen := map[string]bool{}
	continuation := ""
	for {
		body, status, err := ytBrowse(ctx, jar, subscriptionsBrowseID, "", continuation)
		if err != nil {
			if ctx.Err() != nil {
				// The phone navigated away mid-import. YouTube told us nothing about the account, so
				// the state row keeps whatever the last completed fetch said.
				return report, a.currentStateValue(), err
			}
			a.saveState(stateUnavailable, err.Error(), now)
			return report, stateUnavailable, err
		}
		// The subscription grid holds channel cards, not video cards, so there is nothing for
		// walkBrowse to return here - and one parse of an 8 MB page is enough.
		ids, next := collectSubscriptions(body)
		st = responseState(status, body, len(ids))
		if st != stateWorking {
			a.saveState(st, stateMessage(st), now)
			return report, st, nil
		}
		newOnPage := 0
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			newOnPage++
			if a.store.isSubscribed(id) {
				report.Skipped++
				continue
			}
			if err := a.store.subscribe(id, now); err != nil {
				return report, st, err
			}
			report.Added++
			if report.Added >= 200 {
				break
			}
		}
		a.saveState(stateWorking, "", now)
		if report.Added >= 200 || next == "" || newOnPage == 0 {
			break
		}
		continuation = next
	}
	return report, stateWorking, nil
}
