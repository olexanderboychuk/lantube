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
	store        *Store
	cookiesPath  string
	mu           sync.Mutex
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
	InsecurePermissions bool         `json:"insecurePermissions,omitempty"`
}

type importReport struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

func (a *accountManager) ensureJar() (*cookieJar, accountState, string) {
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
	if a.blockedUntil.IsZero() {
		_, _, until, _ := a.store.accountStateRow()
		if until > 0 {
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
		a.blockedUntil = until
	}
	_ = a.store.setAccountState(st, msg, until, now)
}

func responseState(status int, body []byte, n int) accountState {
	st := accountStateOf(status, body, n)
	if st == stateUnavailable && status >= 200 && status < 300 && !strings.Contains(string(body), `"signInEndpoint"`) {
		low := strings.ToLower(string(body))
		blocked := false
		for _, marker := range blockedMarkers {
			if strings.Contains(low, marker) {
				blocked = true
				break
			}
		}
		if !blocked {
			return stateWorking
		}
	}
	return st
}

// fetchPage is called with mu held; it serializes InnerTube requests and applies the shared block,
// cookie and state handling before any caller replaces cached rows.
func (a *accountManager) fetchPage(ctx context.Context, now time.Time, browseID, params, continuation string) ([]ytItem, string, accountState, error) {
	jar, st, msg := a.ensureJar()
	if jar == nil {
		a.saveState(st, msg, now)
		return nil, "", st, nil
	}
	body, status, err := ytBrowse(ctx, jar, browseID, params, continuation)
	if err != nil {
		a.saveState(stateUnavailable, err.Error(), now)
		return nil, "", stateUnavailable, err
	}
	items, cont, _ := walkBrowse(body)
	st = responseState(status, body, len(items))
	return items, cont, st, nil
}

func (a *accountManager) cached(kind string, now time.Time, ttl time.Duration) bool {
	at, ok := a.lastFetch[kind]
	return ok && now.Sub(at) >= 0 && now.Sub(at) < ttl
}

func (a *accountManager) refreshRecommended(ctx context.Context, now time.Time) (int, accountState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.blocked(now) {
		return 0, stateBlocked
	}
	if a.cached("recommended", now, homeTTL) {
		st, _ := a.currentState()
		return len(a.store.ytItems("recommended", accountRowsLimit)), st
	}
	items, _, st, err := a.fetchPage(ctx, now, recommendedBrowseID, "", "")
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

func (a *accountManager) refreshYTHistory(ctx context.Context, now time.Time) (int, accountState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.blocked(now) {
		return 0, stateBlocked
	}
	if a.cached("yt_history", now, ytLibraryTTL) {
		st, _ := a.currentState()
		return len(a.store.ytItems("yt_history", accountRowsLimit)), st
	}
	items, _, st, err := a.fetchPage(ctx, now, historyBrowseID, "", "")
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

func (a *accountManager) refreshLiked(ctx context.Context, now time.Time) (int, accountState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.blocked(now) {
		return 0, stateBlocked
	}
	if a.cached("liked", now, ytLibraryTTL) {
		return a.likedCount(), a.currentStateValue()
	}
	items, _, st, err := a.fetchPage(ctx, now, likedBrowseID, "", "")
	if err != nil {
		return 0, st
	}
	if st != stateWorking {
		a.saveState(st, stateMessage(st), now)
		return 0, st
	}
	a.saveState(stateWorking, "", now)
	if len(items) > 100 {
		items = items[:100]
	}
	pid, err := a.store.ensurePlaylist(likedPlaylistName, now)
	if err == nil {
		playlist := make([]playlistItem, len(items))
		for i, it := range items {
			playlist[i] = playlistItem{ID: it.ID, Title: it.Title, Thumbnail: it.Thumbnail, Channel: it.Channel, Duration: it.Duration}
		}
		err = a.store.replacePlaylistItems(pid, playlist, now)
	}
	if err != nil {
		a.saveState(stateUnavailable, err.Error(), now)
		return 0, stateUnavailable
	}
	a.lastFetch["liked"] = now
	return len(items), stateWorking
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
func (a *accountManager) likedCount() int {
	for _, p := range a.store.listPlaylists() {
		if p.Name == likedPlaylistName {
			return len(p.Items)
		}
	}
	return 0
}

func (a *accountManager) status(now time.Time) accountStatus {
	a.mu.Lock()
	jar, cookieState, cookieMessage := a.ensureJar()
	state, message := a.currentState()
	if cookieState != "" {
		state, message = cookieState, cookieMessage
	}
	if a.blocked(now) {
		state, message = stateBlocked, stateMessage(stateBlocked)
	}
	a.mu.Unlock()
	_, _, _, updated := a.store.accountStateRow()
	out := accountStatus{State: state, Message: message, CookiePath: a.cookiesPath, LastFetched: updated, Recommended: len(a.store.ytItems("recommended", accountRowsLimit)), YTHistory: len(a.store.ytItems("yt_history", accountRowsLimit)), Liked: a.likedCount(), Channels: len(a.store.listSubs())}
	if jar != nil {
		out.InsecurePermissions = jar.WorldReadable
	}
	return out
}

func (a *accountManager) resetBlock(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.blockedUntil = time.Time{}
	st, msg, _, _ := a.store.accountStateRow()
	_ = a.store.setAccountState(st, msg, time.Time{}, now)
}

func collectChannelIDs(body []byte) []string {
	var root any
	if json.Unmarshal(body, &root) != nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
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
			for _, child := range v {
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		}
	}
	visit(root)
	return ids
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
			a.saveState(stateUnavailable, err.Error(), now)
			return report, stateUnavailable, err
		}
		items, next, _ := walkBrowse(body)
		ids := collectChannelIDs(body)
		st = responseState(status, body, len(items)+len(ids))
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
