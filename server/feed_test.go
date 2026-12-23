package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const chanA = "UCaaaaaaaaaaaaaaaaaaaaaa" // UC + 22 chars
const testID2 = "ZmFr3chann3"

func TestParseChannelInput(t *testing.T) {
	ok := map[string]string{ // input -> expected direct id ("" = needs URL resolve)
		"UCBa659QWEk1AI4Tg--mrJ2A":                                        "UCBa659QWEk1AI4Tg--mrJ2A",
		"https://www.youtube.com/channel/UCBa659QWEk1AI4Tg--mrJ2A":        "UCBa659QWEk1AI4Tg--mrJ2A",
		"https://www.youtube.com/channel/UCBa659QWEk1AI4Tg--mrJ2A/videos": "", // wrong shape but valid id path? path has /videos -> no match
	}
	for in, want := range ok {
		target, err := parseChannelInput(in)
		if in == "https://www.youtube.com/channel/UCBa659QWEk1AI4Tg--mrJ2A/videos" {
			if err == nil {
				t.Fatalf("%q should fail (path must be /channel/UC… exactly)", in)
			}
			continue
		}
		if err != nil || target.id != want {
			t.Fatalf("%q -> %+v, %v", in, target, err)
		}
	}
	urlCases := []string{
		"https://www.youtube.com/@TomScottGo",
		"http://youtube.com/c/Numberphile",
		"https://m.youtube.com/user/Apple",
		"@TomScottGo",
	}
	for _, in := range urlCases {
		target, err := parseChannelInput(in)
		if err != nil || target.id != "" || !strings.HasPrefix(target.url, "https://") {
			t.Fatalf("%q -> %+v, %v", in, target, err)
		}
	}
	bad := []string{
		"",
		"https://evil.com/channel/UCBa659QWEk1AI4Tg--mrJ2A",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://www.youtube.com/playlist?list=PL123",
		"UCshort",
		"ucBa659QWEk1AI4Tg--mrJ2A",
		"https://www.youtube.com/channel/UCBa659QWEk1AI4Tg--mrJ2A;rm -rf",
		"@a",
		"https://youtube.com/@" + strings.Repeat("x", 50),
	}
	for _, in := range bad {
		if target, err := parseChannelInput(in); err == nil {
			t.Fatalf("%q should fail, got %+v", in, target)
		}
	}
}

const rssFixture = `<?xml version="1.0"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/" xmlns:yt="http://www.youtube.com/xml/schemas/2015">
 <title>Tom Scott</title>
 <entry>
  <yt:videoId>aqz-KE-bpKQ</yt:videoId>
  <title>Why roads are named after rivers</title>
  <published>2026-12-01T09:00:00+00:00</published>
  <media:group>
   <media:thumbnail url="http://i1.ytimg.com/vi/aqz-KE-bpKQ/hq1.jpg"/>
   <media:community><media:statistics views="1234567"/></media:community>
  </media:group>
 </entry>
 <entry>
  <yt:videoId>bad id!!</yt:videoId>
  <title>should be filtered out</title>
  <published>not-a-time</published>
 </entry>
 <entry>
  <yt:videoId>ZmFr3chann3</yt:videoId>
  <title>Second video</title>
  <published>2026-12-10T09:00:00+00:00</published>
  <media:group>
   <media:thumbnail url="https://i2.ytimg.com/vi/ZmFr3chann3/hq2.jpg"/>
   <media:community><media:statistics views="42"/></media:community>
  </media:group>
 </entry>
</feed>`

func TestParseRSS(t *testing.T) {
	title, vids, err := parseRSS([]byte(rssFixture))
	if err != nil {
		t.Fatal(err)
	}
	if title != "Tom Scott" {
		t.Fatalf("title = %q", title)
	}
	if len(vids) != 2 {
		t.Fatalf("videos = %d, want 2 (invalid id filtered)", len(vids))
	}
	if vids[0].ID != "aqz-KE-bpKQ" || vids[0].Views != 1234567 ||
		!strings.HasPrefix(vids[0].Thumbnail, "https://") {
		t.Fatalf("entry0 = %+v", vids[0])
	}
	if got := time.Unix(vids[0].Published, 0).UTC().Format("2006-01-02"); got != "2026-12-01" {
		t.Fatalf("published = %s", got)
	}
}

func TestFeedMergeAndStale(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	other := "UC0123456789abcdefghijkl"
	for _, id := range []string{chanA, other} {
		if err := store.upsertChannel(id, "chan "+id, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := store.subscribe(id, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.replaceChannelVideos(chanA, []channelVideo{
		{ID: "aaaaaaaaaaa", Title: "old", Published: now.Add(-3 * time.Hour).Unix()},
		{ID: "bbbbbbbbbbb", Title: "new", Published: now.Unix()},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.replaceChannelVideos(other, []channelVideo{
		{ID: "ccccccccccc", Title: "mid", Published: now.Add(-time.Hour).Unix()},
	}, now); err != nil {
		t.Fatal(err)
	}
	feed := store.feed(10)
	if len(feed) != 3 || feed[0].Title != "new" || feed[1].Title != "mid" || feed[2].Title != "old" {
		t.Fatalf("feed order: %+v", feed)
	}
	if feed[0].Channel != "chan "+chanA {
		t.Fatalf("channel name missing: %+v", feed[0])
	}
	stale := store.staleSubs(feedTTL, now)
	if len(stale) != 2 {
		t.Fatalf("stale = %d, want 2", len(stale))
	}
	store.upsertChannel(chanA, "chan "+chanA, now)
	if stale := store.staleSubs(feedTTL, now); len(stale) != 1 || stale[0] != other {
		t.Fatalf("stale after refresh: %v", stale)
	}
	if err := store.unsubscribe(other); err != nil {
		t.Fatal(err)
	}
	if feed := store.feed(10); len(feed) != 2 {
		t.Fatalf("feed after unsubscribe: %d", len(feed))
	}
}

// TestLikedPlaylistSurvivesTheUpgrade pins both halves of the synced column landing on a database
// that already has data: the "Liked videos" list the earlier sync created keeps syncing, and one the
// user made afterwards stays theirs however often the server restarts.
func TestLikedPlaylistSurvivesTheUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE playlists(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		created_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO playlists(name, created_at) VALUES(?,1700000000)`, likedPlaylistName); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ensureSyncedPlaylist(likedPlaylistName, time.Unix(1700000000, 0)); err != nil {
		t.Errorf("after the upgrade the sync refuses the list it created before: %v", err)
	}
	if _, err := s.db.Exec(`DELETE FROM playlists WHERE name=?`, likedPlaylistName); err != nil {
		t.Fatal(err)
	}
	user, err := s.ensurePlaylist(likedPlaylistName, time.Unix(1700000001, 0)) // made after the upgrade
	if err != nil {
		t.Fatal(err)
	}
	if err := s.addToPlaylist(user, playlistItem{ID: testID, Title: "saved by hand"}, time.Unix(1700000001, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if _, err := s2.ensureSyncedPlaylist(likedPlaylistName, time.Unix(1700000002, 0)); !errors.Is(err, errPlaylistOwned) {
		t.Errorf("restart re-marked the user's list as sync-owned: %v", err)
	}
}

func TestPlaylistsStore(t *testing.T) {
	store := newTestStore(t)
	pid, err := store.ensurePlaylist("Watch later", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ensurePlaylist("Watch later", time.Now()); err != nil {
		t.Fatal(err) // idempotent
	}
	it := playlistItem{ID: testID, Title: "Video", Thumbnail: "https://x/thumb.jpg", Channel: "Chan", Duration: 100}
	if err := store.addToPlaylist(pid, it, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.addToPlaylist(pid, it, time.Now()); err != nil { // dedup
		t.Fatal(err)
	}
	if err := store.addToPlaylist(pid, playlistItem{ID: testID2, Title: "Two"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	lists := store.listPlaylists()
	if len(lists) != 1 || lists[0].Name != "Watch later" || len(lists[0].Items) != 2 {
		t.Fatalf("lists: %+v", lists)
	}
	if lists[0].Items[0].ID != testID || lists[0].Items[1].ID != testID2 {
		t.Fatalf("item order: %+v", lists[0].Items)
	}
	if err := store.removeFromPlaylist(pid, testID); err != nil {
		t.Fatal(err)
	}
	if lists := store.listPlaylists(); len(lists[0].Items) != 1 {
		t.Fatalf("after remove: %+v", lists[0].Items)
	}
}

func TestLibraryAPI(t *testing.T) {
	store := newTestStore(t)
	oldFetch := feedFetch
	feedFetch = func(id string) (string, []channelVideo, error) {
		return "Fake Channel", []channelVideo{{ID: testID, Title: "Fresh", Published: time.Now().Unix()}}, nil
	}
	defer func() { feedFetch = oldFetch }()

	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		return w
	}
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		return w
	}

	if w := post("/api/subscriptions", `{"url":"UC0123456789abcdefghijkl"}`); w.Code != 200 {
		t.Fatalf("add sub: %d %s", w.Code, w.Body.String())
	}
	if w := post("/api/subscriptions", `{"url":"https://evil.com/channel/UC0123456789abcdefghijkl"}`); w.Code != 400 {
		t.Fatalf("evil url: %d", w.Code)
	}
	var subs struct {
		Channels []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"channels"`
	}
	if json.Unmarshal(get("/api/subscriptions").Body.Bytes(), &subs) != nil ||
		len(subs.Channels) != 1 || subs.Channels[0].Title != "Fake Channel" {
		t.Fatalf("subs list: %s", get("/api/subscriptions").Body.String())
	}

	ch := get("/api/channels/UC0123456789abcdefghijkl")
	if ch.Code != 200 || !strings.Contains(ch.Body.String(), `"Fresh"`) ||
		!strings.Contains(ch.Body.String(), `"subscribed":true`) {
		t.Fatalf("channel page: %d %s", ch.Code, ch.Body.String())
	}
	if code := get("/api/channels/notachannelid").Code; code != 400 {
		t.Fatalf("bad channel id: %d", code)
	}
	feed := get("/api/feed")
	if feed.Code != 200 || !strings.Contains(feed.Body.String(), `"Fresh"`) {
		t.Fatalf("feed: %d %s", feed.Code, feed.Body.String())
	}

	if w := post("/api/playlists", `{"video_id":"bad","title":"x"}`); w.Code != 400 {
		t.Fatalf("bad video id: %d", w.Code)
	}
	if w := post("/api/playlists", `{"video_id":"`+testID+`","title":"Saved video","duration":120}`); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	var pl struct {
		Playlists []struct {
			ID    int64  `json:"id"`
			Name  string `json:"name"`
			Items []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"items"`
		} `json:"playlists"`
	}
	if json.Unmarshal(get("/api/playlists").Body.Bytes(), &pl) != nil ||
		len(pl.Playlists) != 1 || pl.Playlists[0].Name != "Watch later" ||
		len(pl.Playlists[0].Items) != 1 || pl.Playlists[0].Items[0].Title != "Saved video" {
		t.Fatalf("playlists: %s", get("/api/playlists").Body.String())
	}
	pid := pl.Playlists[0].ID
	r := httptest.NewRequest(http.MethodDelete, "/api/playlists/"+strconv.FormatInt(pid, 10)+"/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("remove: %d", w.Code)
	}
	if json.Unmarshal(get("/api/playlists").Body.Bytes(), &pl) != nil || len(pl.Playlists[0].Items) != 0 {
		t.Fatalf("after remove: %s", get("/api/playlists").Body.String())
	}

	// unsubscribe removes cached feed rows
	if w := httptest.NewRecorder(); true {
		r := httptest.NewRequest(http.MethodDelete, "/api/subscriptions/UC0123456789abcdefghijkl", nil)
		newMux(store).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("unsub: %d", w.Code)
		}
	}
	if body := get("/api/feed").Body.String(); strings.Contains(body, "Fresh") {
		t.Fatalf("feed still has unsubscribed video: %s", body)
	}
}
