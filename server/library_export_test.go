package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

const exportChannelID = "UC0123456789abcdefghijkl"

func managementPlaylistByName(lists []playlistEntry, name string) (playlistEntry, bool) {
	for _, p := range lists {
		if p.Name == name {
			return p, true
		}
	}
	return playlistEntry{}, false
}

func TestLibraryExportContainsOnlyLocalPlaylists(t *testing.T) {
	store := newTestStore(t)
	localID, err := store.ensurePlaylist("Road trip", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.addToPlaylist(localID, playlistItem{
		ID: testID, Title: "Local video", Thumbnail: "https://i.ytimg.com/vi/" + testID + "/hqdefault.jpg",
		Channel: "Local channel", Duration: 12.5,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	syncedID, err := store.ensureSyncedPlaylist(likedPlaylistName, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.addToPlaylist(syncedID, playlistItem{ID: testID2, Title: "Synced video"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.upsertChannel(exportChannelID, "Exported channel", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.subscribe(exportChannelID, time.Now()); err != nil {
		t.Fatal(err)
	}

	w := managementRequest(t, store, http.MethodGet, "/api/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Version   int `json:"version"`
		Playlists []struct {
			Name  string `json:"name"`
			Items []struct {
				ID       string  `json:"id"`
				Title    string  `json:"title"`
				Duration float64 `json:"duration"`
			} `json:"items"`
		} `json:"playlists"`
		Subscriptions []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Version != 1 || len(out.Playlists) != 1 || out.Playlists[0].Name != "Road trip" ||
		len(out.Playlists[0].Items) != 1 || out.Playlists[0].Items[0].ID != testID ||
		out.Playlists[0].Items[0].Title != "Local video" || out.Playlists[0].Items[0].Duration != 12.5 {
		t.Fatalf("exported playlists: %+v", out)
	}
	if len(out.Subscriptions) != 1 || out.Subscriptions[0].ID != exportChannelID || out.Subscriptions[0].Title != "Exported channel" {
		t.Fatalf("exported subscriptions: %+v", out.Subscriptions)
	}
}

func TestLibraryImportVersionedData(t *testing.T) {
	store := newTestStore(t)
	body := `{"version":1,"playlists":[{"name":"Imported","items":[{"id":"` + testID + `","title":"Imported video","thumbnail":"https://i.ytimg.com/vi/` + testID + `/hqdefault.jpg","channel":"Imported channel","duration":12.5}]}],"subscriptions":[{"id":"` + exportChannelID + `","title":"Imported channel"}]}`
	w := managementRequest(t, store, http.MethodPost, "/api/import", body)
	if w.Code != http.StatusOK {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	p, ok := managementPlaylistByName(managementLists(t, store), "Imported")
	if !ok || len(p.Items) != 1 || p.Items[0].ID != testID || p.Items[0].Title != "Imported video" || p.Items[0].Duration != 12.5 || p.Synced {
		t.Fatalf("imported playlist: %+v", p)
	}
	subs := store.listSubs()
	if len(subs) != 1 || subs[0].ChannelID != exportChannelID || subs[0].Title != "Imported channel" {
		t.Fatalf("imported subscriptions: %+v", subs)
	}
}

func TestLibraryImportConflictIsAtomicAndReported(t *testing.T) {
	store := newTestStore(t)
	existingID, err := store.ensurePlaylist("Existing", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.addToPlaylist(existingID, playlistItem{ID: testID, Title: "Original"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	syncedID, err := store.ensureSyncedPlaylist(likedPlaylistName, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.addToPlaylist(syncedID, playlistItem{ID: testID2, Title: "Synced original"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.upsertChannel(exportChannelID, "Existing channel", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.subscribe(exportChannelID, time.Now()); err != nil {
		t.Fatal(err)
	}
	newChannelID := "UCaaaaaaaaaaaaaaaaaaaaaa"
	body := `{"version":1,"playlists":[{"name":"New","items":[{"id":"` + testID2 + `"}]},{"name":"Existing","items":[{"id":"` + testID2 + `","title":"Replacement"}]},{"name":"Liked videos","items":[]}],"subscriptions":[{"id":"` + exportChannelID + `","title":"Replacement channel"},{"id":"` + newChannelID + `","title":"New channel"}]}`
	w := managementRequest(t, store, http.MethodPost, "/api/import", body)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Existing") {
		t.Fatalf("conflict import: %d %s", w.Code, w.Body.String())
	}
	lists := managementLists(t, store)
	if _, ok := managementPlaylistByName(lists, "New"); ok {
		t.Fatal("a non-conflicting playlist was committed alongside a conflict")
	}
	existing, ok := managementPlaylistByName(lists, "Existing")
	if !ok || len(existing.Items) != 1 || existing.Items[0].ID != testID || existing.Items[0].Title != "Original" {
		t.Fatalf("existing playlist was overwritten: %+v", existing)
	}
	synced, ok := managementPlaylistByName(lists, likedPlaylistName)
	if !ok || !synced.Synced || len(synced.Items) != 1 || synced.Items[0].ID != testID2 {
		t.Fatalf("synced playlist was converted or changed: %+v", synced)
	}
	if store.isSubscribed(newChannelID) {
		t.Fatal("a subscription was committed alongside a conflict")
	}
}

func TestLibraryExportImportFreshInstallMergesWatchLater(t *testing.T) {
	source := newTestStore(t)
	watchID, err := source.ensurePlaylist(watchLaterName, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := source.addToPlaylist(watchID, playlistItem{ID: testID, Title: "Imported watch"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	roadID, err := source.ensurePlaylist("Road trip", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := source.addToPlaylist(roadID, playlistItem{ID: testID2, Title: "Imported custom"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	exportResponse := managementRequest(t, source, http.MethodGet, "/api/export", "")
	if exportResponse.Code != http.StatusOK {
		t.Fatalf("export: %d %s", exportResponse.Code, exportResponse.Body.String())
	}
	body := exportResponse.Body.String()
	var doc libraryExport
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}

	// The normal Library flow ensures the reserved list before showing Import.
	dest := newTestStore(t)
	if w := managementRequest(t, dest, http.MethodGet, "/api/playlists", ""); w.Code != http.StatusOK {
		t.Fatalf("fresh Library: %d %s", w.Code, w.Body.String())
	}
	watch, ok := managementPlaylistByName(managementLists(t, dest), watchLaterName)
	if !ok {
		t.Fatal("fresh Library did not create Watch later")
	}
	if err := dest.addToPlaylist(watch.ID, playlistItem{ID: testID2, Title: "Existing watch"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	importResponse := managementRequest(t, dest, http.MethodPost, "/api/import", body)
	if importResponse.Code != http.StatusOK {
		t.Fatalf("fresh round-trip import: %d %s", importResponse.Code, importResponse.Body.String())
	}
	var result struct {
		WatchLaterMerged bool `json:"watch_later_merged"`
	}
	if err := json.Unmarshal(importResponse.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.WatchLaterMerged {
		t.Fatal("reserved Watch later merge was not reported")
	}
	watch, ok = managementPlaylistByName(managementLists(t, dest), watchLaterName)
	if !ok || len(watch.Items) != 2 || watch.Items[0].ID != testID2 || watch.Items[1].ID != testID {
		t.Fatalf("Watch later merge overwrote or lost rows: %+v", watch.Items)
	}
	if _, ok := managementPlaylistByName(managementLists(t, dest), "Road trip"); !ok {
		t.Fatal("non-reserved playlist was not imported")
	}
}

func TestLibraryExportStoreReadFailure(t *testing.T) {
	store := newTestStore(t)
	if err := store.db.Close(); err != nil {
		t.Fatal(err)
	}
	w := managementRequest(t, store, http.MethodGet, "/api/export", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("export after store read failure = %d, want %d; body = %s", w.Code, http.StatusInternalServerError, w.Body.String())
	}
}

func TestLibraryImportRejectsMalformedPayloadWithoutMutation(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"version", `{"version":2,"playlists":[{"name":"Should not exist","items":[]}]}`},
		{"item id", `{"version":1,"playlists":[{"name":"Should not exist","items":[{"id":"bad"}]}]}`},
		{"duplicate playlist", `{"version":1,"playlists":[{"name":"Duplicate"},{"name":"Duplicate"}]}`},
		{"duplicate item", `{"version":1,"playlists":[{"name":"Should not exist","items":[{"id":"` + testID + `"},{"id":"` + testID + `"}]}]}`},
		{"subscription id", `{"version":1,"playlists":[{"name":"Should not exist","items":[]}],"subscriptions":[{"id":"bad"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			w := managementRequest(t, store, http.MethodPost, "/api/import", tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("malformed import: %d %s", w.Code, w.Body.String())
			}
			for _, p := range managementLists(t, store) {
				if p.Name != watchLaterName {
					t.Fatalf("malformed import created playlist %q", p.Name)
				}
			}
		})
	}
}
