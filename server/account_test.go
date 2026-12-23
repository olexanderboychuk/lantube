package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTube struct {
	*httptest.Server
	mu      sync.Mutex
	hits    map[string]int
	reqs    int
	cookies map[string]string
}

func fakeInnerTube(t *testing.T, pages map[string][]byte, codes map[string]int) *fakeTube {
	t.Helper()
	f := &fakeTube{hits: map[string]int{}, cookies: map[string]string{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			BrowseID     string `json:"browseId"`
			Continuation string `json:"continuation"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		pageKey := req.BrowseID
		if req.Continuation != "" {
			pageKey = req.Continuation
		}
		f.mu.Lock()
		f.hits[req.BrowseID]++
		f.reqs++
		f.cookies[req.BrowseID] = r.Header.Get("Cookie")
		f.mu.Unlock()
		if code := codes[req.BrowseID]; code != 0 {
			w.WriteHeader(code)
		}
		_, _ = w.Write(pages[pageKey])
	}))
	old := innertubeURL
	innertubeURL = f.URL
	t.Cleanup(func() { innertubeURL = old; f.Close() })
	return f
}
func (f *fakeTube) hit(k string) int { f.mu.Lock(); defer f.mu.Unlock(); return f.hits[k] }

// requests counts every call, whatever it carried: a logged-in request with an unexpected browseId
// must not slip past the "no cookies leave the box" assertions.
func (f *fakeTube) requests() int          { f.mu.Lock(); defer f.mu.Unlock(); return f.reqs }
func (f *fakeTube) cookie(k string) string { f.mu.Lock(); defer f.mu.Unlock(); return f.cookies[k] }

func accountJar(t *testing.T, path, sid string, login bool) {
	t.Helper()
	lines := []string{".youtube.com\tTRUE\t/\tTRUE\t1893456000\tSAPISID\t" + sid}
	if login {
		lines = append(lines, "#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tlogin")
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}
func accountItem(id, chanID string, duration float64) ytItem {
	return ytItem{ID: id, Title: id, Channel: "Channel", ChannelID: chanID, Thumbnail: "https://i.ytimg.com/vi/" + id + "/hq.jpg", Duration: duration}
}
func accountPage(t *testing.T, items ...ytItem) []byte {
	t.Helper()
	cards := make([]any, 0, len(items))
	for _, it := range items {
		cards = append(cards, lockup(it.ID, "LOCKUP_CONTENT_TYPE_VIDEO", it.Title, badge(it.Duration), it.Channel, it.ChannelID, "1K views", "2 days ago"))
	}
	return jsonBytes(t, richGrid(cards...))
}

// badge renders a duration the way YouTube's overlay does, so a fixture with duration 0 (a live or
// upcoming card) really has no badge for the walker to read.
func badge(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	s := int(seconds + 0.5)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
func accountStore(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func accountCookies(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "cookies.txt")
	accountJar(t, p, "v1", true)
	return p
}

// TestRecommendedSurvivesMarkerWords pins the wiring the accountStateOf table cannot reach: the
// caller has to hand its parsed card count into the state decision, or a recommendations page whose
// titles happen to contain a bot-check marker parks the account in a 24 h hard stop.
func TestRecommendedSurvivesMarkerWords(t *testing.T) {
	ch := "UCQADpHK-8V8IiyspG0g708w"
	spam := accountItem("hYB1qL1u0Rk", ch, 300)
	spam.Title = "Captcha consent and unusual traffic"
	page := accountPage(t, spam, accountItem("aqz-KE-bpKQ", ch, 600))
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": page}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))

	n, st := a.refreshRecommended(context.Background(), time.Now(), true)
	if st != stateWorking || n != 2 || f.requests() != 1 {
		t.Fatalf("n=%d state=%s requests=%d, want 2 working 1", n, st, f.requests())
	}
	if a.blocked(time.Now()) {
		t.Fatal("a video title containing a marker blocked the account")
	}
	if got := a.status(time.Now()).State; got != stateWorking {
		t.Errorf("status = %s, want working", got)
	}
}

func TestAccountNoCookieFile(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": {}}, nil)
	a := newAccountManager(accountStore(t), filepath.Join(t.TempDir(), "missing"))
	n, st := a.refreshRecommended(context.Background(), time.Now(), false)
	if n != 0 || st != stateNoCookies || f.requests() != 0 {
		t.Fatalf("%d %s requests=%d", n, st, f.requests())
	}
	s := a.status(time.Now())
	if s.State != stateNoCookies || s.Message == "" || !filepath.IsAbs(s.CookiePath) {
		t.Fatalf("status: %+v", s)
	}
}
func TestAccountIncompleteExport(t *testing.T) {
	f := fakeInnerTube(t, nil, nil)
	a := newAccountManager(accountStore(t), func() string { p := filepath.Join(t.TempDir(), "c"); accountJar(t, p, "sid", false); return p }())
	_, st := a.refreshRecommended(context.Background(), time.Now(), false)
	if st != stateCookiesIncomplete || f.requests() != 0 {
		t.Fatalf("state=%s requests=%d", st, f.requests())
	}
}
func TestRecommendedFilters(t *testing.T) {
	s := accountStore(t)
	at := time.Unix(1700000000, 0)
	_ = s.recordWatch("aqz-KE-bpKQ", 100, 100, at)
	ch := "UCQADpHK-8V8IiyspG0g708w"
	_ = s.subscribe(ch, at)
	_ = s.replaceChannelVideos(ch, []channelVideo{{ID: "M7lc1UVf-VE"}}, at)
	items := []ytItem{accountItem("aqz-KE-bpKQ", ch, 100), accountItem("M7lc1UVf-VE", ch, 100), accountItem("ScMzIvxBSi4", ch, 0), accountItem("ysz5S6PUM-U", ch, 100), accountItem("jNQXAC9IVRw", ch, 100), accountItem("E4WlUXrJgy4", ch, 100)}
	items[3].Thumbnail = ""
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": accountPage(t, items...)}, nil)
	a := newAccountManager(s, accountCookies(t))
	n, st := a.refreshRecommended(context.Background(), at, false)
	if n != 3 || st != stateWorking || a.status(at).Recommended != 3 || f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("n=%d st=%s status=%+v", n, st, a.status(at))
	}
}

// TestEmptyPageKeepsCachedRows: a 200 page whose cards the walker cannot read any more is a YouTube
// shape change, not an empty feed. Home keeps its rows and reports unavailable instead of wiping
// them and claiming success.
func TestEmptyPageKeepsCachedRows(t *testing.T) {
	pages := map[string][]byte{"FEwhat_to_watch": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100), accountItem("M7lc1UVf-VE", "", 200))}
	fakeInnerTube(t, pages, nil)
	s := accountStore(t)
	a := newAccountManager(s, accountCookies(t))
	at := time.Unix(1700000000, 0)
	if n, st := a.refreshRecommended(context.Background(), at, false); n != 2 || st != stateWorking {
		t.Fatalf("first refresh: %d %s", n, st)
	}
	pages["FEwhat_to_watch"] = jsonBytes(t, richGrid(map[string]any{"someNewRenderer": map[string]any{"items": []any{}}}))
	if n, st := a.refreshRecommended(context.Background(), at.Add(time.Minute), true); n != 0 || st != stateUnavailable {
		t.Fatalf("unreadable page: n=%d st=%s", n, st)
	}
	if got := s.ytItems("recommended", 10); len(got) != 2 {
		t.Errorf("Home kept %d rows, want the 2 cached ones", len(got))
	}
}

// TestBlockedStateEnds: the 24 h silence has to end by itself, on this manager and after a restart,
// and the UI needs the deadline to count down.
func TestBlockedStateEnds(t *testing.T) {
	s := accountStore(t)
	a := newAccountManager(s, accountCookies(t))
	at := time.Unix(1700000000, 0)
	a.saveState(stateBlocked, "YouTube temporarily blocked account requests.", at)
	st := a.status(at)
	if st.State != stateBlocked || st.BlockedUntil != at.Add(ytBlockDuration).Unix() {
		t.Fatalf("right after the block: %+v", st)
	}
	if got := a.status(at.Add(25 * time.Hour)).State; got == stateBlocked {
		t.Errorf("still blocked 25 h later: the banner never leaves the screen")
	}
	b := newAccountManager(s, accountCookies(t))
	if got := b.status(at.Add(23 * time.Hour)).State; got != stateBlocked {
		t.Errorf("after a restart, inside the window: %s, want blocked", got)
	}
	if got := b.status(at.Add(25 * time.Hour)).State; got == stateBlocked {
		t.Errorf("after a restart, past the window: %s", got)
	}
}

// TestImportIgnoresHeaderAndGuide: the viewer's own channel in the header and the discover rail in
// onResponseReceivedEndpoints are not subscriptions.
func TestImportIgnoresHeaderAndGuide(t *testing.T) {
	own := func() any {
		return map[string]any{"browseEndpoint": map[string]any{"browseId": "UCMYOWNCHANNEL0000000000"}}
	}
	page := jsonBytes(t, map[string]any{
		"header":                      map[string]any{"pageHeaderRenderer": own()},
		"topbar":                      map[string]any{"topbarRenderer": own()},
		"onResponseReceivedEndpoints": []any{map[string]any{"signInPromptViewModel": map[string]any{"browseEndpoint": map[string]any{"browseId": "UCDISCOVER00000000000000"}}}},
		"contents":                    richGrid(video("00000000001", "t", "First channel", "UC0000000000000000000001", "1K views")),
	})
	ids, cont := collectSubscriptions(page)
	if len(ids) != 1 || ids[0] != "UC0000000000000000000001" {
		t.Errorf("collected %v, want only the grid card", ids)
	}
	if cont != "" {
		t.Errorf("continuation %q from a page with none", cont)
	}
}

// TestStatusDoesNotWaitForARefresh: every screen load asks /api/account how the account is doing,
// and a page that takes seconds to arrive must not stall that answer.
func TestStatusDoesNotWaitForARefresh(t *testing.T) {
	page := accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write(page)
	}))
	old := innertubeURL
	innertubeURL = srv.URL
	t.Cleanup(func() { innertubeURL = old; srv.Close() })
	a := newAccountManager(accountStore(t), accountCookies(t))
	done := make(chan int)
	go func() {
		n, _ := a.refreshRecommended(context.Background(), time.Now(), true)
		done <- n
	}()
	<-entered
	start := time.Now()
	s := a.status(time.Now())
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("status waited %v behind a refresh", d)
	}
	if s.State == stateBlocked {
		t.Errorf("status while fetching: %+v", s)
	}
	close(release)
	if n := <-done; n != 1 {
		t.Errorf("refresh stored %d rows, want 1", n)
	}
}

func TestRecommendedCachedWithinTTL(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, _ = a.refreshRecommended(context.Background(), at, false)
	_, _ = a.refreshRecommended(context.Background(), at.Add(5*time.Minute), false)
	if f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("hits=%d", f.hit("FEwhat_to_watch"))
	}
}
func TestAccountBlockedSuppressesRequests(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": []byte("blocked")}, map[string]int{"FEwhat_to_watch": 403})
	s := accountStore(t)
	a := newAccountManager(s, accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, st := a.refreshRecommended(context.Background(), at, false)
	_, st2 := a.refreshRecommended(context.Background(), at.Add(time.Minute), false)
	if st != stateBlocked || st2 != stateBlocked || f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("%s %s hits=%d", st, st2, f.hit("FEwhat_to_watch"))
	}
	b := newAccountManager(s, accountCookies(t))
	if _, st = b.refreshRecommended(context.Background(), at.Add(time.Hour), false); st != stateBlocked || f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("fresh manager state=%s hits=%d", st, f.hit("FEwhat_to_watch"))
	}
	_, _ = a.refreshRecommended(context.Background(), at.Add(25*time.Hour), false)
	if f.hit("FEwhat_to_watch") != 2 {
		t.Fatalf("after expiry hits=%d", f.hit("FEwhat_to_watch"))
	}
	a.resetBlock(at.Add(25 * time.Hour))
	_, _ = a.refreshRecommended(context.Background(), at.Add(25*time.Hour), false)
	if f.hit("FEwhat_to_watch") != 3 {
		t.Fatalf("after reset hits=%d", f.hit("FEwhat_to_watch"))
	}
}
func TestAccountCookieReloadOnMtime(t *testing.T) {
	p := accountCookies(t)
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))}, nil)
	a := newAccountManager(accountStore(t), p)
	at := time.Unix(1700000000, 0)
	_, _ = a.refreshRecommended(context.Background(), at, false)
	accountJar(t, p, "v2", true)
	newer := at.Add(time.Hour)
	_ = os.Chtimes(p, newer, newer)
	_, _ = a.refreshRecommended(context.Background(), at.Add(11*time.Minute), false)
	if !strings.Contains(f.cookie("FEwhat_to_watch"), "SAPISID=v2") {
		t.Fatalf("cookie=%q", f.cookie("FEwhat_to_watch"))
	}
}
func TestAccountEmptyFeedCounts(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEhistory": jsonBytes(t, sections()), "VLLL": jsonBytes(t, sections())}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, s1 := a.refreshYTHistory(context.Background(), at, false)
	_, s2, _ := a.refreshLiked(context.Background(), at, false)
	_, _ = a.refreshYTHistory(context.Background(), at.Add(time.Minute), false)
	_, _, _ = a.refreshLiked(context.Background(), at.Add(time.Minute), false)
	status := a.status(at)
	if s1 != stateWorking || s2 != stateWorking || status.Message != "" || status.YTHistory != 0 || status.Liked != 0 || f.hit("FEhistory") != 1 || f.hit("VLLL") != 1 {
		t.Fatalf("states=%s/%s status=%+v hits=%d/%d", s1, s2, status, f.hit("FEhistory"), f.hit("VLLL"))
	}
}
func TestLikedSyncReplacesList(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"VLLL": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100), accountItem("M7lc1UVf-VE", "", 120))}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, _, _ = a.refreshLiked(context.Background(), at, false)
	_, _, _ = a.refreshLiked(context.Background(), at.Add(31*time.Minute), false)
	status := a.status(at.Add(31 * time.Minute))
	var found bool
	for _, p := range a.store.listPlaylists() {
		if p.Name == likedPlaylistName {
			found = true
			if len(p.Items) != 2 {
				t.Fatalf("items=%d", len(p.Items))
			}
		}
	}
	if !found || status.Liked != 2 || f.hit("VLLL") != 2 {
		t.Fatalf("status=%+v", status)
	}
}
func TestImportSubscriptionsPages(t *testing.T) {
	page := func(ids ...string) []byte {
		cards := []any{}
		for i, id := range ids {
			cards = append(cards, video(fmt.Sprintf("%011d", i+1), "title", "channel", id, "1K views"))
		}
		return jsonBytes(t, richGrid(cards...))
	}
	ids := []string{"UC0000000000000000000001", "UC0000000000000000000002", "UC0000000000000000000003", "UC0000000000000000000004"}
	ids2 := []string{"UC0000000000000000000005", "UC0000000000000000000006", "UC0000000000000000000007", "RDnoise", "@handle"}
	p1 := page(ids...)
	p1 = []byte(strings.TrimSuffix(string(p1), "}") + `,"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"CONT-1"}}}}`)
	f := fakeInnerTube(t, map[string][]byte{"FEsubscriptions": []byte(p1), "CONT-1": page(ids2...)}, nil)
	s := accountStore(t)
	calls := 0
	oldFetch := feedFetch
	feedFetch = func(string) (string, []channelVideo, error) { calls++; return "", nil, nil }
	t.Cleanup(func() { feedFetch = oldFetch })
	a := newAccountManager(s, accountCookies(t))
	r, st, err := a.importSubscriptions(context.Background(), time.Now())
	if err != nil || st != stateWorking || r.Added != 7 || len(s.listSubs()) != 7 || f.hit("FEsubscriptions") != 2 || calls != 0 {
		t.Fatalf("report=%+v state=%s err=%v subs=%d", r, st, err, len(s.listSubs()))
	}
	r, _, err = a.importSubscriptions(context.Background(), time.Now())
	if err != nil || r.Added != 0 || r.Skipped != 7 || calls != 0 {
		t.Fatalf("repeat=%+v err=%v", r, err)
	}
}
func TestImportSubscriptionsCap(t *testing.T) {
	var n int
	f := &fakeTube{hits: map[string]int{}, cookies: map[string]string{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Continuation string `json:"continuation"`
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		f.mu.Lock()
		key := q.Continuation
		if key == "" {
			key = "FEsubscriptions"
		}
		f.hits[key]++
		n++
		f.mu.Unlock()
		cards := []any{}
		for i := 0; i < 10; i++ {
			id := fmt.Sprintf("UC%022d", (n-1)*10+i)
			cards = append(cards, video(fmt.Sprintf("%011d", i+1), "t", "c", id, "1K views"))
		}
		cards = append(cards, map[string]any{"continuationItemRenderer": map[string]any{"continuationEndpoint": map[string]any{"continuationCommand": map[string]any{"token": fmt.Sprintf("C%d", n)}}}})
		b := jsonBytes(t, richGrid(cards...))
		_, _ = w.Write(b)
	}))
	old := innertubeURL
	innertubeURL = f.URL
	t.Cleanup(func() { innertubeURL = old; f.Close() })
	a := newAccountManager(accountStore(t), accountCookies(t))
	r, st, err := a.importSubscriptions(context.Background(), time.Now())
	if err != nil || st != stateWorking || r.Added != 200 || n > 21 {
		t.Fatalf("report=%+v state=%s err=%v requests=%d", r, st, err, n)
	}
}

// TestLikedSyncNeverOverwritesAUsersPlaylist: the sync owns only the list it created. A playlist the
// user made and happened to name "Liked videos" holds their saved videos, and one button press must
// not delete them — and must not spend a logged-in page finding that out.
func TestLikedSyncNeverOverwritesAUsersPlaylist(t *testing.T) {
	s := accountStore(t)
	at := time.Unix(1700000000, 0)
	pid, err := s.ensurePlaylist(likedPlaylistName, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.replacePlaylistItems(pid, []playlistItem{{ID: "aqz-KE-bpKQ", Title: "saved by hand"}}, at); err != nil {
		t.Fatal(err)
	}
	f := fakeInnerTube(t, map[string][]byte{"VLLL": accountPage(t, accountItem("hYB1qL1u0Rk", "UC0000000000000000000001", 100))}, nil)
	a := newAccountManager(s, accountCookies(t))

	a.saveState(stateWorking, "", at) // the banner says "Signed in" until this button is pressed
	n, st, err := a.refreshLiked(context.Background(), at, false)
	if !errors.Is(err, errPlaylistOwned) || n != 0 || st != stateWorking {
		t.Fatalf("n=%d state=%s err=%v, want 0 working errPlaylistOwned", n, st, err)
	}
	if got := a.status(at).State; got != stateWorking {
		t.Errorf("account state after the refusal = %s, want the playlist refusal left it alone", got)
	}
	if got := s.playlistItemCount(likedPlaylistName); got != 1 {
		t.Errorf("the user's playlist holds %d rows after a refused sync, want their 1 still there", got)
	}
	if f.requests() != 0 {
		t.Errorf("InnerTube requests=%d, want 0: the refusal is settled from the database", f.requests())
	}
	// Doing what the message says makes the next sync work: Library can empty the list, and an empty
	// one is safe to own.
	if err := s.removeFromPlaylist(pid, "aqz-KE-bpKQ"); err != nil {
		t.Fatal(err)
	}
	n, st, err = a.refreshLiked(context.Background(), at.Add(time.Minute), true)
	if err != nil || n != 1 || st != stateWorking {
		t.Fatalf("after the user emptied the list: n=%d state=%s err=%v", n, st, err)
	}
	if got := s.playlistItemCount(likedPlaylistName); got != 1 {
		t.Errorf("synced list holds %d rows, want the synced 1", got)
	}
}

func TestRefreshLikedUses30MinTTL(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"VLLL": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, _, _ = a.refreshLiked(context.Background(), at, false)
	_, _, _ = a.refreshLiked(context.Background(), at.Add(10*time.Minute), false)
	_, _, _ = a.refreshLiked(context.Background(), at.Add(31*time.Minute), false)
	if f.hit("VLLL") != 2 {
		t.Fatalf("hits=%d", f.hit("VLLL"))
	}
}
