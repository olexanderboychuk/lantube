package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func managementRequest(t *testing.T, store *Store, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	return w
}

func managementLists(t *testing.T, store *Store) []playlistEntry {
	t.Helper()
	w := managementRequest(t, store, http.MethodGet, "/api/playlists", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list playlists: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Playlists []playlistEntry `json:"playlists"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Playlists
}

func managementPlaylistByID(lists []playlistEntry, id int64) (playlistEntry, bool) {
	for _, p := range lists {
		if p.ID == id {
			return p, true
		}
	}
	return playlistEntry{}, false
}

func TestLocalPlaylistCRUD(t *testing.T) {
	store := newTestStore(t)
	w := managementRequest(t, store, http.MethodPost, "/api/playlists", `{"name":"Road trip"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Playlist int64 `json:"playlist"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Playlist == 0 {
		t.Fatalf("create response: %+v, %v", created, err)
	}
	pid := created.Playlist
	if w := managementRequest(t, store, http.MethodPost, "/api/playlists", `{"name":"Road trip"}`); w.Code != http.StatusConflict {
		t.Fatalf("duplicate create: %d %s", w.Code, w.Body.String())
	}
	if w := managementRequest(t, store, http.MethodPost, "/api/playlists", `{"name":"  "}`); w.Code != http.StatusBadRequest {
		t.Fatalf("blank create: %d %s", w.Code, w.Body.String())
	}

	path := "/api/playlists/" + strconv.FormatInt(pid, 10)
	if w := managementRequest(t, store, http.MethodPatch, path, `{"name":"Weekend"}`); w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	lists := managementLists(t, store)
	p, ok := managementPlaylistByID(lists, pid)
	if !ok || p.Name != "Weekend" {
		t.Fatalf("renamed playlist: %+v", lists)
	}

	addBody := `{"playlist_id":` + strconv.FormatInt(pid, 10) + `,"video_id":"` + testID + `","title":"Saved video"}`
	if w := managementRequest(t, store, http.MethodPost, "/api/playlists", addBody); w.Code != http.StatusOK {
		t.Fatalf("add to playlist: %d %s", w.Code, w.Body.String())
	}
	if w := managementRequest(t, store, http.MethodPost, "/api/playlists", addBody); w.Code != http.StatusConflict {
		t.Fatalf("duplicate add: %d %s", w.Code, w.Body.String())
	}
	lists = managementLists(t, store)
	p, ok = managementPlaylistByID(lists, pid)
	if !ok || len(p.Items) != 1 || p.Items[0].ID != testID {
		t.Fatalf("playlist after add: %+v", lists)
	}

	if w := managementRequest(t, store, http.MethodDelete, path, ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if _, ok := managementPlaylistByID(managementLists(t, store), pid); ok {
		t.Fatal("deleted playlist is still listed")
	}

	lists = managementLists(t, store)
	var watchLater playlistEntry
	for _, p := range lists {
		if p.Name == watchLaterName {
			watchLater = p
		}
	}
	if watchLater.ID == 0 {
		t.Fatal("default Watch later playlist was not preserved")
	}
	if w := managementRequest(t, store, http.MethodDelete, "/api/playlists/"+strconv.FormatInt(watchLater.ID, 10), ""); w.Code != http.StatusConflict {
		t.Fatalf("delete Watch later: %d %s", w.Code, w.Body.String())
	}
}

func TestLocalPlaylistReorderRejectsInvalidMembership(t *testing.T) {
	store := newTestStore(t)
	pid, err := store.ensurePlaylist("Road trip", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []playlistItem{{ID: testID, Title: "one"}, {ID: testID2, Title: "two"}} {
		if err := store.addToPlaylist(pid, it, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/playlists/" + strconv.FormatInt(pid, 10)
	if w := managementRequest(t, store, http.MethodPatch, path, `{"video_ids":["`+testID2+`","`+testID+`"]}`); w.Code != http.StatusOK {
		t.Fatalf("reorder: %d %s", w.Code, w.Body.String())
	}
	p, ok := managementPlaylistByID(managementLists(t, store), pid)
	if !ok || len(p.Items) != 2 || p.Items[0].ID != testID2 || p.Items[1].ID != testID {
		t.Fatalf("reordered items: %+v", p.Items)
	}

	// The first ID is already in the requested position differently; an invalid later ID must not
	// leave a partially updated order behind.
	for _, body := range []string{
		`{"video_ids":["` + testID + `","` + testID + `"]}`,
		`{"video_ids":["` + testID + `"]}`,
		`{"video_ids":["` + testID + `","aaaaaaaaaaa"]}`,
		`{"video_ids":["bad","` + testID2 + `"]}`,
	} {
		if w := managementRequest(t, store, http.MethodPatch, path, body); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid reorder %s: %d %s", body, w.Code, w.Body.String())
		}
		p, ok = managementPlaylistByID(managementLists(t, store), pid)
		if !ok || len(p.Items) != 2 || p.Items[0].ID != testID2 || p.Items[1].ID != testID {
			t.Fatalf("order changed after invalid reorder %s: %+v", body, p.Items)
		}
	}

	if w := managementRequest(t, store, http.MethodDelete, path+"/"+testID2, ""); w.Code != http.StatusOK {
		t.Fatalf("remove item: %d %s", w.Code, w.Body.String())
	}
	if w := managementRequest(t, store, http.MethodPatch, path, `{"video_ids":["`+testID+`"]}`); w.Code != http.StatusOK {
		t.Fatalf("reorder after remove: %d %s", w.Code, w.Body.String())
	}
	if w := managementRequest(t, store, http.MethodDelete, path+"/"+testID, ""); w.Code != http.StatusOK {
		t.Fatalf("remove last item: %d %s", w.Code, w.Body.String())
	}
	if w := managementRequest(t, store, http.MethodPatch, path, `{"video_ids":[]}`); w.Code != http.StatusOK {
		t.Fatalf("reorder empty playlist: %d %s", w.Code, w.Body.String())
	}
}

func TestLocalPlaylistReorderAcceptsLargeMembership(t *testing.T) {
	store := newTestStore(t)
	pid, err := store.ensurePlaylist("Large", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 300)
	items := make([]playlistItem, len(ids))
	at := time.Now()
	for i := range ids {
		suffix := strconv.Itoa(i)
		ids[i] = "video" + strings.Repeat("0", 11-len(suffix)-len("video")) + suffix
		items[i] = playlistItem{ID: ids[i], Title: ids[i]}
		if err := store.addToPlaylist(pid, items[i], at); err != nil {
			t.Fatal(err)
		}
	}
	requested := append([]string(nil), ids...)
	requested[0], requested[len(requested)-1] = requested[len(requested)-1], requested[0]
	body, err := json.Marshal(map[string]any{"video_ids": requested})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= 4096 {
		t.Fatalf("large reorder fixture is only %d bytes", len(body))
	}
	path := "/api/playlists/" + strconv.FormatInt(pid, 10)
	if w := managementRequest(t, store, http.MethodPatch, path, string(body)); w.Code != http.StatusOK {
		t.Fatalf("large reorder: %d %s", w.Code, w.Body.String())
	}
	p, ok := managementPlaylistByID(managementLists(t, store), pid)
	if !ok || len(p.Items) != len(ids) || p.Items[0].ID != ids[len(ids)-1] {
		t.Fatalf("large reorder result: %+v", p.Items)
	}
}

func TestSyncedPlaylistRejectsLocalMutations(t *testing.T) {
	store := newTestStore(t)
	pid, err := store.ensureSyncedPlaylist(likedPlaylistName, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.addToPlaylist(pid, playlistItem{ID: testID, Title: "Liked"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	path := "/api/playlists/" + strconv.FormatInt(pid, 10)
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPatch, path, `{"name":"Renamed"}`},
		{http.MethodPatch, path, `{"video_ids":["` + testID + `"]}`},
		{http.MethodPost, "/api/playlists", `{"playlist_id":` + strconv.FormatInt(pid, 10) + `,"video_id":"` + testID2 + `"}`},
		{http.MethodPost, "/api/playlists", `{"name":"` + likedPlaylistName + `","video_id":"` + testID2 + `"}`},
		{http.MethodDelete, path, ""},
		{http.MethodDelete, path + "/" + testID, ""},
	} {
		if w := managementRequest(t, store, tc.method, tc.path, tc.body); w.Code != http.StatusConflict {
			t.Fatalf("synced mutation %s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	p, ok := managementPlaylistByID(managementLists(t, store), pid)
	if !ok || p.Name != likedPlaylistName || !p.Synced || len(p.Items) != 1 || p.Items[0].ID != testID {
		t.Fatalf("synced playlist changed: %+v", p)
	}
}
