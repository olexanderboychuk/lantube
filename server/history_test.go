package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func putHistory(t *testing.T, store *Store, body string) int {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/api/history", strings.NewReader(body))
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	return w.Code
}

func TestHistoryPutValidation(t *testing.T) {
	store := newTestStore(t)
	cases := []struct{ body, why string }{
		{`{"id":"bad","position":10}`, "short id"},
		{`{"id":"dQw4w9WgXcQ","position":-1}`, "negative"},
		{`{"id":"dQw4w9WgXcQ","position":900000}`, "absurdly large"},
		{`{"id":"dQw4w9WgXcQ"}`, "missing position"},
		{`not json`, "malformed"},
	}
	for _, c := range cases {
		if code := putHistory(t, store, c.body); code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", c.why, code)
		}
	}
	if code := putHistory(t, store, `{"id":"dQw4w9WgXcQ","position":42.5}`); code != http.StatusNoContent {
		t.Fatalf("valid put: status %d, want 204", code)
	}
	if pos, ok := store.historyPos(testID); !ok || pos != 42.5 {
		t.Fatalf("stored position %v ok=%v, want 42.5", pos, ok)
	}
}

func seedVideo(t *testing.T, store *Store, id, title string, at time.Time) {
	t.Helper()
	meta, err := json.Marshal(ytInfo{ID: id, Title: title, Channel: "ch", Duration: 100, Thumbnail: "http://x/t" + id})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.putVideo(id, meta, "/tmp/"+id+".mp4"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE videos SET fetched_at=? WHERE video_id=?`, at.Unix(), id); err != nil {
		t.Fatal(err)
	}
}

func TestContinueWatchingOrderAndShape(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	seedVideo(t, store, testID, "Older video", now)
	seedVideo(t, store, "AAAAAAAAAAA", "Newer video", now)
	if code := putHistory(t, store, `{"id":"`+testID+`","position":10}`); code != 204 {
		t.Fatal(code)
	}
	if _, err := store.db.Exec(`UPDATE history SET updated_at=? WHERE video_id=?`, now.Add(-1*time.Hour).Unix(), testID); err != nil {
		t.Fatal(err)
	}
	if code := putHistory(t, store, `{"id":"AAAAAAAAAAA","position":55.5}`); code != 204 {
		t.Fatal(code)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	var body struct {
		Videos []historyEntry `json:"videos"`
	}
	if json.Unmarshal(w.Body.Bytes(), &body) != nil {
		t.Fatalf("bad json: %s", w.Body.String())
	}
	if len(body.Videos) != 2 {
		t.Fatalf("videos = %+v, want 2", body.Videos)
	}
	first, second := body.Videos[0], body.Videos[1]
	if first.ID != "AAAAAAAAAAA" || first.Title != "Newer video" || first.Position != 55.5 || first.Duration != 100 {
		t.Fatalf("first entry %+v, want most recent progress first", first)
	}
	if second.ID != testID || second.Position != 10 {
		t.Fatalf("second entry %+v", second)
	}
}

func TestVideoResponseCarriesResume(t *testing.T) {
	store := newTestStore(t)
	calls := setupFake(t, []byte("payload"), nil, testID)
	r := httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("first fetch: status %d body %s", w.Code, w.Body.String())
	}
	if code := putHistory(t, store, `{"id":"`+testID+`","position":77.25}`); code != 204 {
		t.Fatal(code)
	}
	r = httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w = httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	var resp videoResp
	if json.Unmarshal(w.Body.Bytes(), &resp) != nil {
		t.Fatal(w.Body.String())
	}
	if resp.Resume != 77.25 {
		t.Fatalf("resume = %v, want 77.25", resp.Resume)
	}
	if *calls != 1 {
		t.Fatalf("download calls = %d, want 1 (second fetch served from cache)", *calls)
	}
}
