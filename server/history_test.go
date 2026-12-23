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

type historyBody struct {
	Videos      []historyEntry `json:"videos"`
	Events      []watchEvent   `json:"events"`
	Groups      []watchGroup   `json:"groups"`
	FromYouTube []ytItem       `json:"fromYouTube"`
	State       string         `json:"state"`
}

func historyReq(t *testing.T, store *Store, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func getHistory(t *testing.T, store *Store) historyBody {
	t.Helper()
	w := historyReq(t, store, http.MethodGet, "/api/history")
	if w.Code != http.StatusOK {
		t.Fatalf("get history: status %d body %s", w.Code, w.Body.String())
	}
	var body historyBody
	if json.Unmarshal(w.Body.Bytes(), &body) != nil {
		t.Fatalf("bad json: %s", w.Body.String())
	}
	return body
}

// Three heartbeats are one session; the next one after watchSessionGap is a second session on the
// same day, and the resume position is still whatever the player last reported.
func TestHistoryGroupsAndReloadSplit(t *testing.T) {
	store := newTestStore(t)
	seedVideo(t, store, testID, "One session", time.Now())
	for _, pos := range []string{"10", "15", "20"} {
		if code := putHistory(t, store, `{"id":"`+testID+`","position":`+pos+`}`); code != http.StatusNoContent {
			t.Fatalf("put %s: status %d", pos, code)
		}
	}
	if events := getHistory(t, store).Events; len(events) != 1 || events[0].Position != 20 {
		t.Fatalf("events = %+v, want one session at position 20", events)
	}
	if _, err := store.db.Exec(`UPDATE watch_events SET started_at=started_at-2100, updated_at=updated_at-2100`); err != nil {
		t.Fatal(err)
	}
	if code := putHistory(t, store, `{"id":"`+testID+`","position":2120}`); code != http.StatusNoContent {
		t.Fatalf("second session: status %d", code)
	}
	body := getHistory(t, store)
	if len(body.Groups) != 1 || body.Groups[0].Label != "Today" {
		t.Fatalf("groups = %+v, want a single Today group", body.Groups)
	}
	if got := body.Groups[0].Events; len(got) != 2 || got[0].Position != 2120 || got[1].Position != 20 {
		t.Fatalf("Today events = %+v, want the two sessions newest first", got)
	}
	if len(body.Videos) != 1 || body.Videos[0].Position != 2120 {
		t.Fatalf("resume list = %+v, want the last put position", body.Videos)
	}
}

func TestHistoryGroupLabels(t *testing.T) {
	// A fixed anchor: -20 h and -50 h have to land on the day before and the day before that,
	// whatever time of day the suite runs at.
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.Local)
	events := []watchEvent{
		{VideoID: testID, StartedAt: now.Unix()},
		{VideoID: "AAAAAAAAAAA", StartedAt: now.Add(-20 * time.Hour).Unix()},
		{VideoID: "BBBBBBBBBBB", StartedAt: now.Add(-50 * time.Hour).Unix()},
	}
	want := []string{"Today", "Yesterday", now.Add(-50 * time.Hour).Format("2 January 2006")}
	groups := groupWatchEvents(events, now)
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v, want labels %v", groups, want)
	}
	for i, g := range groups {
		if g.Label != want[i] {
			t.Fatalf("groups[%d].label = %q, want %q", i, g.Label, want[i])
		}
		if len(g.Events) != 1 || g.Events[0].VideoID != events[i].VideoID {
			t.Fatalf("groups[%d].events = %+v, want one event and the newest-first order kept", i, g.Events)
		}
	}
	if len(groupWatchEvents(nil, now)) != 0 {
		t.Fatal("no events, want no groups")
	}
}

func TestHistoryEventUnknownDuration(t *testing.T) {
	store := newTestStore(t)
	if code := putHistory(t, store, `{"id":"AAAAAAAAAAA","position":30}`); code != http.StatusNoContent {
		t.Fatalf("put without a videos row: status %d", code)
	}
	events := getHistory(t, store).Events
	if len(events) != 1 || events[0].VideoID != "AAAAAAAAAAA" || events[0].Duration != 0 {
		t.Fatalf("events = %+v, want one event with duration 0", events)
	}
}

func TestHistoryFromYouTubeSection(t *testing.T) {
	store := newTestStore(t)
	items := []ytItem{{ID: testID, Title: "One"}, {ID: "AAAAAAAAAAA", Title: "Two"}}
	if err := store.replaceYTItems("yt_history", items, time.Now()); err != nil {
		t.Fatal(err)
	}
	got := getHistory(t, store).FromYouTube
	if len(got) != 2 || got[0].ID != testID || got[1].ID != "AAAAAAAAAAA" {
		t.Fatalf("fromYouTube = %+v, want the two seeded items in feed order", got)
	}
}

func TestHistoryDeleteOneAndClear(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	seedVideo(t, store, testID, "Forget me", now)
	seedVideo(t, store, "AAAAAAAAAAA", "Keep me", now)
	for _, id := range []string{testID, "AAAAAAAAAAA"} {
		if code := putHistory(t, store, `{"id":"`+id+`","position":40}`); code != http.StatusNoContent {
			t.Fatalf("put %s: status %d", id, code)
		}
	}
	if w := historyReq(t, store, http.MethodDelete, "/api/history/"+testID); w.Code != http.StatusNoContent {
		t.Fatalf("delete one: status %d body %s", w.Code, w.Body.String())
	}
	body := getHistory(t, store)
	if len(body.Events) != 1 || body.Events[0].VideoID != "AAAAAAAAAAA" {
		t.Fatalf("events after deleting one: %+v", body.Events)
	}
	if len(body.Videos) != 1 || body.Videos[0].ID != "AAAAAAAAAAA" {
		t.Fatalf("resume rows after deleting one: %+v", body.Videos)
	}
	if _, ok := store.videoMeta(testID); !ok {
		t.Fatal("deleting history must not drop the cached video itself")
	}
	if w := historyReq(t, store, http.MethodDelete, "/api/history"); w.Code != http.StatusNoContent {
		t.Fatalf("clear: status %d body %s", w.Code, w.Body.String())
	}
	body = getHistory(t, store)
	if len(body.Events) != 0 || len(body.Groups) != 0 || len(body.Videos) != 0 {
		t.Fatalf("after clear: events %+v groups %+v videos %+v", body.Events, body.Groups, body.Videos)
	}
}

func TestHistoryEmptyLists(t *testing.T) {
	store := newTestStore(t)
	w := historyReq(t, store, http.MethodGet, "/api/history")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	raw := w.Body.String()
	for _, want := range []string{`"videos":[]`, `"events":[]`, `"groups":[]`, `"fromYouTube":[]`, `"state":""`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("body %s, want %s", raw, want)
		}
	}
}
