package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func setupFakeSearch(t *testing.T, entries []searchEntry, ferr error, gotQuery *string) *int {
	t.Helper()
	oldFn := searchFn
	calls := 0
	searchFn = func(q string) ([]searchEntry, error) {
		calls++
		if gotQuery != nil {
			*gotQuery = q
		}
		if ferr != nil {
			return nil, ferr
		}
		return entries, nil
	}
	t.Cleanup(func() { searchFn = oldFn })
	return &calls
}

func TestSearchEndpoint(t *testing.T) {
	store := newTestStore(t)
	entries := []searchEntry{
		{ID: "kJQP7kiw5Fk", Title: "Despacito", Channel: "Luis Fonsi", Duration: 282, ViewCount: 9213935830, Thumbnail: "https://i.ytimg.com/vi/kJQP7kiw5Fk/hqdefault.jpg"},
		{ID: "bad", Title: "filtered out"},
	}
	var got string
	calls := setupFakeSearch(t, entries, nil, &got)

	r := httptest.NewRequest(http.MethodGet, "/api/search?q=despacito", nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", w.Code, w.Body.String())
	}
	var out struct {
		Results []searchEntry `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 1 || out.Results[0].ID != "kJQP7kiw5Fk" {
		t.Fatalf("results = %+v", out.Results)
	}
	if got != "despacito" {
		t.Fatalf("searchFn got %q", got)
	}
	// cached second call: no new search
	r = httptest.NewRequest(http.MethodGet, "/api/search?q=despacito", nil)
	w = httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if *calls != 1 {
		t.Fatalf("searchFn called %d times, want 1 (cache not honored)", *calls)
	}
}

func TestSearchCacheExpiry(t *testing.T) {
	store := newTestStore(t)
	calls := setupFakeSearch(t, []searchEntry{{ID: "kJQP7kiw5Fk", Title: "fresh"}}, nil, nil)
	if err := store.putSearch("despacito", []searchEntry{{ID: "stalestalesta", Title: "stale"}}, time.Now().Add(-31*time.Minute)); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/search?q=despacito", nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	var out struct {
		Results []searchEntry `json:"results"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if *calls != 1 || len(out.Results) != 1 || out.Results[0].Title != "fresh" {
		t.Fatalf("expired cache not refetched: calls=%d results=%+v", *calls, out.Results)
	}
}

func TestSearchRejectsBadQueries(t *testing.T) {
	store := newTestStore(t)
	calls := setupFakeSearch(t, nil, nil, nil)
	bad := []string{
		"",
		strings.Repeat("x", 121),
		"hello\nworld",
		"tab\there",
		"nul\x00byte",
	}
	for _, q := range bad {
		r := httptest.NewRequest(http.MethodGet, "/api/search?q="+url.QueryEscape(q), nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("q=%q: status = %d, want 400", q, w.Code)
		}
	}
	if *calls != 0 {
		t.Fatalf("bad queries triggered %d searches, want 0", *calls)
	}
	// unicode query is accepted and passed through verbatim
	ok := "żółć 日本 123"
	var got string
	calls2 := setupFakeSearch(t, []searchEntry{}, nil, &got)
	r := httptest.NewRequest(http.MethodGet, "/api/search?q="+url.QueryEscape(ok), nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK || got != ok || *calls2 != 1 {
		t.Fatalf("unicode query: status %d got %q calls %d", w.Code, got, *calls2)
	}
}

func TestSearchFailure502(t *testing.T) {
	store := newTestStore(t)
	setupFakeSearch(t, nil, errors.New("yt-dlp search failed: bot check"), nil)
	r := httptest.NewRequest(http.MethodGet, "/api/search?q=x", nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
}

func TestRecentEndpoint(t *testing.T) {
	store := newTestStore(t)
	setupFake(t, []byte("x"), nil, testID)
	r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r) // plays => cached in videos table
	if w.Code != http.StatusOK {
		t.Fatalf("stream status %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodGet, "/api/recent", nil)
	w = httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	var out struct {
		Videos []searchEntry `json:"videos"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Videos) != 1 || out.Videos[0].ID != testID || out.Videos[0].Title != "fake title" {
		t.Fatalf("recent = %+v", out.Videos)
	}
}
