package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec.Code, rec.Body.String()
}

func post(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
	return rec.Code, rec.Body.String()
}

// TestAccountStatusNoCookieValues: the Settings panel shows where the export lives and how many
// rows were fetched, never the cookies themselves.
func TestAccountStatusNoCookieValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.txt")
	body := "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tsup3rs3cr3t\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	s := accountStore(t)
	mux := newMuxWith(s, newAccountManager(s, path))
	code, got := get(t, mux, "/api/account")
	if code != 200 {
		t.Fatalf("code %d: %s", code, got)
	}
	for _, secret := range []string{"sup3rs3cr3t", "LOGIN_INFO", "SAPISID", "\tTRUE\t"} {
		if strings.Contains(got, secret) {
			t.Errorf("status leaked %q: %s", secret, got)
		}
	}
	for _, key := range []string{`"state"`, `"cookiePath"`, `"recommended"`, `"ytHistory"`, `"liked"`, `"channels"`} {
		if !strings.Contains(got, key) {
			t.Errorf("status missing %s: %s", key, got)
		}
	}
	if !strings.Contains(got, "cookies.txt") {
		t.Errorf("status lost the cookie path: %s", got)
	}
}

// TestRecommendedEmptyList: an empty shelf is [], so the frontend never renders "undefined".
func TestRecommendedEmptyList(t *testing.T) {
	s := accountStore(t)
	mux := newMuxWith(s, newAccountManager(s, filepath.Join(t.TempDir(), "missing")))
	code, got := get(t, mux, "/api/recommended")
	if code != 200 {
		t.Fatalf("code %d: %s", code, got)
	}
	if !strings.Contains(got, `"videos":[]`) {
		t.Errorf("empty list is not []: %s", got)
	}
	if !strings.Contains(got, `"state":"no_cookies"`) {
		t.Errorf("state missing: %s", got)
	}
}

// TestRecommendedFreshHitsOnce: the plain GET is the fast path; only ?fresh=1 spends a request.
func TestRecommendedFreshHitsOnce(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": accountPage(t, accountItem("aqz-KE-bpKQ", "UC0000000000000000000001", 100))}, nil)
	s := accountStore(t)
	mux := newMuxWith(s, newAccountManager(s, accountCookies(t)))
	if _, got := get(t, mux, "/api/recommended"); !strings.Contains(got, `"videos":[]`) {
		t.Fatalf("plain GET served rows it never fetched: %s", got)
	}
	if n := f.requests(); n != 0 {
		t.Fatalf("plain GET made %d InnerTube calls", n)
	}
	code, got := get(t, mux, "/api/recommended?fresh=1")
	if code != 200 {
		t.Fatalf("code %d: %s", code, got)
	}
	if !strings.Contains(got, "aqz-KE-bpKQ") {
		t.Errorf("fresh GET served no rows: %s", got)
	}
	if n := f.requests(); n != 1 {
		t.Errorf("InnerTube requests %d, want 1", n)
	}
	get(t, mux, "/api/recommended")
	if n := f.requests(); n != 1 {
		t.Errorf("second plain GET made %d requests, want still 1", n)
	}
	// A caller that says no still means no: only 1/true spends a page.
	get(t, mux, "/api/recommended?fresh=0")
	get(t, mux, "/api/recommended?fresh=false")
	if n := f.requests(); n != 1 {
		t.Errorf("?fresh=0 and ?fresh=false made %d requests in total, want still 1", n)
	}
	// Refresh inside the 10 minute TTL still means the user asked for a new page.
	get(t, mux, "/api/recommended?fresh=1")
	if n := f.requests(); n != 2 {
		t.Errorf("?fresh=1 inside the TTL made %d requests, want 2", n)
	}
}

// TestAccountImportReportsCounts: the import tells the user how many channels it followed.
func TestAccountImportReportsCounts(t *testing.T) {
	page := jsonBytes(t, richGrid(
		video("00000000001", "t", "First channel", "UC0000000000000000000001", "1K views"),
		video("00000000002", "t", "Second channel", "UC0000000000000000000002", "1K views")))
	fakeInnerTube(t, map[string][]byte{"FEsubscriptions": page}, nil)
	s := accountStore(t)
	mux := newMuxWith(s, newAccountManager(s, accountCookies(t)))
	code, got := post(t, mux, "/api/account/import")
	if code != 200 {
		t.Fatalf("code %d: %s", code, got)
	}
	if !strings.Contains(got, `"added":2`) || !strings.Contains(got, `"skipped":0`) {
		t.Errorf("report: %s", got)
	}
	if _, subs := get(t, mux, "/api/subscriptions"); !strings.Contains(subs, "UC0000000000000000000002") {
		t.Errorf("imported channels are not in the subscription list: %s", subs)
	}
}

// TestAccountTryResetsBlock: "Try again" has to clear the banner, not just the timer.
func TestAccountTryResetsBlock(t *testing.T) {
	s := accountStore(t)
	a := newAccountManager(s, accountCookies(t))
	a.saveState(stateBlocked, "YouTube temporarily blocked account requests.", time.Now())
	mux := newMuxWith(s, a)
	if _, got := get(t, mux, "/api/account"); !strings.Contains(got, `"state":"blocked"`) {
		t.Fatalf("expected the block to show: %s", got)
	}
	if code, got := post(t, mux, "/api/account/try"); code != 200 {
		t.Fatalf("try: code %d %s", code, got)
	}
	_, got := get(t, mux, "/api/account")
	if strings.Contains(got, "blocked") {
		t.Errorf("still blocked after try: %s", got)
	}
	if !strings.Contains(got, `"state":"unavailable"`) {
		t.Errorf("expected a fresh start after try: %s", got)
	}
}

// TestAccountLikedWritesList: Liked videos land in a local playlist the player can open.
func TestAccountLikedWritesList(t *testing.T) {
	fakeInnerTube(t, map[string][]byte{"VLLL": accountPage(t,
		accountItem("aqz-KE-bpKQ", "UC0000000000000000000001", 100),
		accountItem("M7lc1UVf-VE", "UC0000000000000000000001", 200))}, nil)
	s := accountStore(t)
	mux := newMuxWith(s, newAccountManager(s, accountCookies(t)))
	code, got := post(t, mux, "/api/account/liked")
	if code != 200 {
		t.Fatalf("code %d: %s", code, got)
	}
	if !strings.Contains(got, `"liked":2`) || !strings.Contains(got, `"state":"working"`) {
		t.Errorf("liked report: %s", got)
	}
	_, body := get(t, mux, "/api/playlists")
	var envelope struct {
		Playlists []playlistEntry `json:"playlists"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		t.Fatalf("playlists: %v: %s", err, body)
	}
	lists := envelope.Playlists
	for _, p := range lists {
		if p.Name == likedPlaylistName {
			if len(p.Items) != 2 {
				t.Fatalf("playlist %q has %d items, want 2", p.Name, len(p.Items))
			}
			return
		}
	}
	t.Fatalf("no %q playlist in %s", likedPlaylistName, body)
}
