package main

import (
	"encoding/json"
	"testing"
	"time"
)

// seedMeta writes a videos row with exactly this metadata, so duration tests do not inherit
// seedVideo's 100.
func seedMeta(t *testing.T, s *Store, info ytInfo) {
	t.Helper()
	meta, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.putVideo(info.ID, meta, "/tmp/"+info.ID+".mp4"); err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// storedPositions reads the raw position column, since ytItem carries no position of its own.
func storedPositions(t *testing.T, s *Store, kind string) []int {
	t.Helper()
	rows, err := s.db.Query(`SELECT position FROM yt_items WHERE kind=? ORDER BY video_id`, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var p int
		if rows.Scan(&p) != nil {
			t.Fatal(rows.Err())
		}
		out = append(out, p)
	}
	return out
}

func mustWatch(t *testing.T, s *Store, id string, position, duration float64, at time.Time) {
	t.Helper()
	if err := s.recordWatch(id, position, duration, at); err != nil {
		t.Fatalf("recordWatch(%s, %v): %v", id, position, err)
	}
}

func TestRecordWatchCoalesces(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	for i := range 6 {
		mustWatch(t, s, "aqz-KE-bpKQ", float64(10*(i+1)), 300, now.Add(time.Duration(i)*5*time.Second))
	}
	got := s.watchEvents(10)
	if len(got) != 1 {
		t.Fatalf("6 calls 5s apart: %d events, want 1", len(got))
	}
	if got[0].Position != 60 {
		t.Errorf("position %v, want 60 (last reported)", got[0].Position)
	}
	if got[0].StartedAt != now.Unix() {
		t.Errorf("startedAt %d, want %d (first call of the session)", got[0].StartedAt, now.Unix())
	}

	mustWatch(t, s, "aqz-KE-bpKQ", 100, 300, now.Add(30*time.Minute))
	got = s.watchEvents(10)
	if len(got) != 2 {
		t.Fatalf("after 30 min: %d events, want 2", len(got))
	}
	if got[0].Position != 100 {
		t.Errorf("newest first: position %v, want 100", got[0].Position)
	}
}

func TestRecordWatchIgnoresTiny(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustWatch(t, s, "aqz-KE-bpKQ", 0, 300, now)
	mustWatch(t, s, "aqz-KE-bpKQ", 4, 300, now.Add(5*time.Second))
	if got := s.watchEvents(10); len(got) != 0 {
		t.Fatalf("positions 0 and 4: %d events, want 0", len(got))
	}
	mustWatch(t, s, "aqz-KE-bpKQ", 6, 300, now.Add(10*time.Second))
	if got := s.watchEvents(10); len(got) != 1 {
		t.Fatalf("position 6: %d events, want 1", len(got))
	}
}

func TestRecordWatchCompleted(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustWatch(t, s, "aqz-KE-bpKQ", 100, 300, now)
	mustWatch(t, s, "aqz-KE-bpKQ", 286, 300, now.Add(5*time.Second)) // 95.3 %
	got := s.watchEvents(10)
	if len(got) != 1 {
		t.Fatalf("%d events, want 1", len(got))
	}
	if !got[0].Completed {
		t.Errorf("completed=false after 286/300, want true")
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM watch_events`); n != 1 {
		t.Errorf("re-evaluating the open session created %d rows, want 1", n)
	}
	mustWatch(t, s, "dT0vX8xLz2E", 285.9, 300, now) // 95.3 % -> true
	mustWatch(t, s, "dT0vX8xLz2E", 10, 0, now.Add(time.Second))
	if got := s.watchEvents(10); len(got) != 2 {
		t.Fatalf("%d events, want 2", len(got))
	}
}

// TestRecordWatchSessionGap pins the coalescing boundary: the last report inside the gap updates
// the open session, the first one past it starts a new row, and a small position that arrives
// mid-session rewinds the session instead of being dropped.
func TestRecordWatchSessionGap(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustWatch(t, s, "aqz-KE-bpKQ", 100, 300, now)
	mustWatch(t, s, "aqz-KE-bpKQ", 5, 300, now.Add(60*time.Second))
	got := s.watchEvents(10)
	if len(got) != 1 {
		t.Fatalf("mid-session rewind: %d events, want 1", len(got))
	}
	if got[0].Position != 5 {
		t.Errorf("position %v, want 5 (the session follows the player back)", got[0].Position)
	}
	mustWatch(t, s, "aqz-KE-bpKQ", 120, 300, now.Add(600*time.Second))
	if n := countRows(t, s, `SELECT COUNT(*) FROM watch_events`); n != 1 {
		t.Errorf("exactly 600 s after the last report: %d rows, want 1 (the gap is inclusive)", n)
	}
	mustWatch(t, s, "aqz-KE-bpKQ", 200, 300, now.Add(1201*time.Second))
	if n := countRows(t, s, `SELECT COUNT(*) FROM watch_events`); n != 2 {
		t.Errorf("601 s after the last report: %d rows, want 2 (a new session)", n)
	}
	if got := s.watchEvents(10); got[0].StartedAt != now.Add(1201*time.Second).Unix() {
		t.Errorf("startedAt %d, want the new session's start %d", got[0].StartedAt, now.Add(1201*time.Second).Unix())
	}
}

// TestRecordWatchCompletedFlipsBack: a session that reached 95 % and was rewound must stop
// suppressing the video in recommendations, and must stay one row.
func TestRecordWatchCompletedFlipsBack(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustWatch(t, s, "aqz-KE-bpKQ", 286, 300, now)
	mustWatch(t, s, "aqz-KE-bpKQ", 200, 300, now.Add(60*time.Second))
	got := s.watchEvents(10)
	if len(got) != 1 {
		t.Fatalf("%d events, want 1", len(got))
	}
	if got[0].Completed {
		t.Error("completed stayed true after rewinding to 200/300")
	}
	if got[0].StartedAt != now.Unix() {
		t.Errorf("startedAt %d, want the session start %d", got[0].StartedAt, now.Unix())
	}
	if s.finishedVideoIDs()["aqz-KE-bpKQ"] {
		t.Error("finishedVideoIDs still reports the rewound video as finished")
	}
}

// TestWatchEventsOrder: reports for different videos in the same second share updated_at, so the
// row id keeps the newest-first order the history page shows deterministic.
func TestWatchEventsOrder(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	for _, id := range []string{"aqz-KE-bpKQ", "M7lc1UVf-VE", "t3Xlv_kDDu0"} {
		mustWatch(t, s, id, 10, 300, now)
	}
	got := s.watchEvents(10)
	if len(got) != 3 {
		t.Fatalf("%d events, want 3", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].ID >= got[i-1].ID {
			t.Errorf("events %d, %d are not newest-first with equal timestamps", got[i-1].ID, got[i].ID)
		}
	}
}

// TestReplaceYTItemsKeepsSameVideoPerGroup: walkBrowse dedupes by id+group, so one video watched on
// two dates arrives twice in one refresh and both rows have to survive.
func TestReplaceYTItemsKeepsSameVideoPerGroup(t *testing.T) {
	s := newTestStore(t)
	items := []ytItem{
		{ID: "aqz-KE-bpKQ", Title: "Example title 1", Group: "Nov 18"},
		{ID: "aqz-KE-bpKQ", Title: "Example title 1", Group: "Nov 6"},
		{ID: "M7lc1UVf-VE", Title: "Example title 2", Group: "Nov 6"},
	}
	if err := s.replaceYTItems("yt_history", items, time.Now()); err != nil {
		t.Fatalf("one video watched on two dates: %v", err)
	}
	got := s.ytItems("yt_history", 10)
	if len(got) != 3 {
		t.Fatalf("%d rows, want 3: %+v", len(got), got)
	}
	if got[0].ID != "aqz-KE-bpKQ" || got[0].Group != "Nov 18" || got[1].ID != "aqz-KE-bpKQ" || got[1].Group != "Nov 6" {
		t.Errorf("rows lost their feed order or their group: %+v", got)
	}
}
func TestFinishedVideoIDs(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustWatch(t, s, "completedEvent", 290, 300, now)
	seedMeta(t, s, ytInfo{ID: "almostDone", Title: "t", Duration: 200})
	if err := s.putHistory("almostDone", 190, now); err != nil {
		t.Fatal(err)
	}
	if err := s.putHistory("noMetadata", 190, now); err != nil {
		t.Fatal(err)
	}
	seedMeta(t, s, ytInfo{ID: "halfWatched", Title: "t", Duration: 200})
	if err := s.putHistory("halfWatched", 100, now); err != nil {
		t.Fatal(err)
	}

	got := s.finishedVideoIDs()
	for _, id := range []string{"completedEvent", "almostDone"} {
		if !got[id] {
			t.Errorf("%s missing from finished set %v", id, got)
		}
	}
	for _, id := range []string{"noMetadata", "halfWatched"} {
		if got[id] {
			t.Errorf("%s finished, want not", id)
		}
	}
	if len(got) != 2 {
		t.Errorf("finished set %v, want exactly the two above", got)
	}
}

func TestWatchEventsJoinMetadata(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	seedMeta(t, s, ytInfo{ID: testID, Title: "Rick", Channel: "rh", Duration: 212, Thumbnail: "http://x/t" + testID})
	mustWatch(t, s, testID, 40, 212, now)
	// LRU eviction clears the cached file but keeps the metadata row.
	if _, err := s.db.Exec(`UPDATE videos SET file_path='' WHERE video_id=?`, testID); err != nil {
		t.Fatal(err)
	}
	got := s.watchEvents(10)
	if len(got) != 1 {
		t.Fatalf("%d events, want 1", len(got))
	}
	e := got[0]
	if e.Title != "Rick" || e.Channel != "rh" || e.Thumbnail != "http://x/t"+testID {
		t.Errorf("joined fields %+v, want the metadata title/channel/thumbnail", e)
	}
	if e.Duration <= 0 {
		t.Errorf("duration %v, want > 0", e.Duration)
	}
	if e.VideoID != testID {
		t.Errorf("videoId %q, want %q", e.VideoID, testID)
	}
}

func TestWatchEventUnknownDuration(t *testing.T) {
	s := newTestStore(t)
	mustWatch(t, s, "notCached", 120, 0, time.Now())
	got := s.watchEvents(10)
	if len(got) != 1 {
		t.Fatalf("%d events, want 1", len(got))
	}
	if got[0].Duration != 0 || got[0].VideoID != "notCached" || got[0].Position != 120 {
		t.Errorf("event %+v, want the recorded position with Duration 0", got[0])
	}
}

func TestDeleteAndClearWatchEvents(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustWatch(t, s, "keep", 60, 300, now)
	mustWatch(t, s, "drop", 60, 300, now)
	mustWatch(t, s, "drop", 120, 300, now.Add(time.Hour))
	if err := s.deleteWatchEvents("drop"); err != nil {
		t.Fatal(err)
	}
	got := s.watchEvents(10)
	if len(got) != 1 || got[0].VideoID != "keep" {
		t.Fatalf("after delete: %+v, want only keep", got)
	}
	if err := s.clearWatchEvents(); err != nil {
		t.Fatal(err)
	}
	if got := s.watchEvents(10); len(got) != 0 {
		t.Fatalf("after clear: %+v, want none", got)
	}
}

func TestYTItemsRoundTrip(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	items := []ytItem{
		{ID: "a", Title: "A", Channel: "ch a", ChannelID: "UCa", Thumbnail: "http://x/a", Duration: 61.5, Views: 1200, Published: 100, Group: "Nov 18"},
		{ID: "b", Title: "B", Channel: "ch b", ChannelID: "UCb", Thumbnail: "http://x/b", Duration: 0, Views: 0, Published: 0},
		{ID: "c", Title: "C", ChannelID: "UCc", Duration: 12},
	}
	for i := range 2 {
		if err := s.replaceYTItems("recommended", items, now); err != nil {
			t.Fatalf("replaceYTItems pass %d: %v", i, err)
		}
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM yt_items WHERE kind='recommended'`); n != 3 {
		t.Fatalf("%d rows after replacing twice, want 3", n)
	}
	got := s.ytItems("recommended", 10)
	if len(got) != 3 {
		t.Fatalf("ytItems returned %d, want 3", len(got))
	}
	for i, want := range items {
		if got[i].ID != want.ID {
			t.Errorf("row %d is %+v, want id %s in feed order", i, got[i], want.ID)
		}
	}
	if pos := storedPositions(t, s, "recommended"); len(pos) != 3 || pos[0] != 0 || pos[1] != 1 || pos[2] != 2 {
		t.Errorf("stored positions %v, want 0,1,2", pos)
	}
	if got[0].Title != "A" || got[0].Channel != "ch a" || got[0].ChannelID != "UCa" ||
		got[0].Thumbnail != "http://x/a" || got[0].Duration != 61.5 || got[0].Views != 1200 ||
		got[0].Published != 100 || got[0].Group != "Nov 18" {
		t.Errorf("round-tripped %+v, want the item as written", got[0])
	}
	if got[1].Group != "" || got[1].Views != 0 || got[1].Duration != 0 {
		t.Errorf("empty fields round-tripped as %+v, want zeroes", got[1])
	}
	if two := s.ytItems("recommended", 2); len(two) != 2 || two[0].ID != "a" || two[1].ID != "b" {
		t.Errorf("limit 2 gave %+v, want a then b", two)
	}
	if hist := s.ytItems("yt_history", 10); len(hist) != 0 {
		t.Errorf("yt_history gave %+v, want none", hist)
	}
}

func TestReplacePlaylistItems(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	id, err := s.ensurePlaylist("Watch later", now)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := s.addToPlaylist(id, playlistItem{ID: string(rune('o' + i)), Title: "old"}, now); err != nil {
			t.Fatal(err)
		}
	}
	items := []playlistItem{
		{ID: "a", Title: "A", Channel: "ch a", Thumbnail: "http://x/a", Duration: 10},
		{ID: "b", Title: "B", Duration: 20},
		{ID: "c", Title: "C", Duration: 30},
	}
	if err := s.replacePlaylistItems(id, items, now); err != nil {
		t.Fatal(err)
	}
	lists := s.listPlaylists()
	if len(lists) != 1 {
		t.Fatalf("%d playlists, want 1", len(lists))
	}
	got := lists[0].Items
	if len(got) != 3 {
		t.Fatalf("items.length %d, want 3 (the 5 old rows are gone)", len(got))
	}
	for i, want := range items {
		if got[i].ID != want.ID || got[i].Position != i {
			t.Errorf("item %d is %+v, want id %s at position %d", i, got[i], want.ID, i)
		}
	}
	if got[0].Title != "A" || got[0].Channel != "ch a" || got[0].Thumbnail != "http://x/a" || got[0].Duration != 10 {
		t.Errorf("item fields %+v, want them as written", got[0])
	}
}

func TestAccountStateRoundTrip(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	blocked := now.Add(24 * time.Hour)
	if err := s.setAccountState(stateBlocked, "quota", blocked, now); err != nil {
		t.Fatal(err)
	}
	st, msg, blockedUntil, updatedAt := s.accountStateRow()
	if st != stateBlocked {
		t.Errorf("state %q, want %q", st, stateBlocked)
	}
	if msg != "quota" {
		t.Errorf("message %q, want quota", msg)
	}
	if blockedUntil != blocked.Unix() {
		t.Errorf("blockedUntil %d, want %d", blockedUntil, blocked.Unix())
	}
	if updatedAt != now.Unix() {
		t.Errorf("updatedAt %d, want %d", updatedAt, now.Unix())
	}
	if err := s.setAccountState(stateWorking, "", time.Time{}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM account_state`); n != 1 {
		t.Fatalf("%d rows in account_state, want 1", n)
	}
	st, _, blockedUntil, updatedAt = s.accountStateRow()
	if st != stateWorking || blockedUntil != 0 || updatedAt != now.Add(time.Minute).Unix() {
		t.Errorf("row %+v %d %d, want working/0/%d", st, blockedUntil, updatedAt, now.Add(time.Minute).Unix())
	}
}
