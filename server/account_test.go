package main

import (
	"context"
	"encoding/json"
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
func (f *fakeTube) hit(k string) int       { f.mu.Lock(); defer f.mu.Unlock(); return f.hits[k] }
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
		cards = append(cards, video(it.ID, it.Title, it.Channel, it.ChannelID, "1K views", "2 days ago"))
	}
	return jsonBytes(t, richGrid(cards...))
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

func TestAccountNoCookieFile(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": {}}, nil)
	a := newAccountManager(accountStore(t), filepath.Join(t.TempDir(), "missing"))
	n, st := a.refreshRecommended(context.Background(), time.Now())
	if n != 0 || st != stateNoCookies || f.hit("FEwhat_to_watch") != 0 {
		t.Fatalf("%d %s hits=%d", n, st, f.hit("FEwhat_to_watch"))
	}
	s := a.status(time.Now())
	if s.State != stateNoCookies || s.Message == "" || !filepath.IsAbs(s.CookiePath) {
		t.Fatalf("status: %+v", s)
	}
}
func TestAccountIncompleteExport(t *testing.T) {
	f := fakeInnerTube(t, nil, nil)
	a := newAccountManager(accountStore(t), func() string { p := filepath.Join(t.TempDir(), "c"); accountJar(t, p, "sid", false); return p }())
	_, st := a.refreshRecommended(context.Background(), time.Now())
	if st != stateCookiesIncomplete || f.hit("FEwhat_to_watch") != 0 {
		t.Fatalf("state=%s hits=%d", st, f.hit("FEwhat_to_watch"))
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
	n, st := a.refreshRecommended(context.Background(), at)
	if n != 3 || st != stateWorking || a.status(at).Recommended != 3 || f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("n=%d st=%s status=%+v", n, st, a.status(at))
	}
}
func TestRecommendedCachedWithinTTL(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, _ = a.refreshRecommended(context.Background(), at)
	_, _ = a.refreshRecommended(context.Background(), at.Add(5*time.Minute))
	if f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("hits=%d", f.hit("FEwhat_to_watch"))
	}
}
func TestAccountBlockedSuppressesRequests(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": []byte("blocked")}, map[string]int{"FEwhat_to_watch": 403})
	s := accountStore(t)
	a := newAccountManager(s, accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, st := a.refreshRecommended(context.Background(), at)
	_, st2 := a.refreshRecommended(context.Background(), at.Add(time.Minute))
	if st != stateBlocked || st2 != stateBlocked || f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("%s %s hits=%d", st, st2, f.hit("FEwhat_to_watch"))
	}
	b := newAccountManager(s, accountCookies(t))
	if _, st = b.refreshRecommended(context.Background(), at.Add(time.Hour)); st != stateBlocked || f.hit("FEwhat_to_watch") != 1 {
		t.Fatalf("fresh manager state=%s hits=%d", st, f.hit("FEwhat_to_watch"))
	}
	_, _ = a.refreshRecommended(context.Background(), at.Add(25*time.Hour))
	if f.hit("FEwhat_to_watch") != 2 {
		t.Fatalf("after expiry hits=%d", f.hit("FEwhat_to_watch"))
	}
	a.resetBlock(at.Add(25 * time.Hour))
	_, _ = a.refreshRecommended(context.Background(), at.Add(25*time.Hour))
	if f.hit("FEwhat_to_watch") != 3 {
		t.Fatalf("after reset hits=%d", f.hit("FEwhat_to_watch"))
	}
}
func TestAccountCookieReloadOnMtime(t *testing.T) {
	p := accountCookies(t)
	f := fakeInnerTube(t, map[string][]byte{"FEwhat_to_watch": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))}, nil)
	a := newAccountManager(accountStore(t), p)
	at := time.Unix(1700000000, 0)
	_, _ = a.refreshRecommended(context.Background(), at)
	accountJar(t, p, "v2", true)
	newer := at.Add(time.Hour)
	_ = os.Chtimes(p, newer, newer)
	_, _ = a.refreshRecommended(context.Background(), at.Add(11*time.Minute))
	if !strings.Contains(f.cookie("FEwhat_to_watch"), "SAPISID=v2") {
		t.Fatalf("cookie=%q", f.cookie("FEwhat_to_watch"))
	}
}
func TestAccountEmptyFeedCounts(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"FEhistory": jsonBytes(t, sections()), "VLLL": jsonBytes(t, sections())}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, s1 := a.refreshYTHistory(context.Background(), at)
	_, s2 := a.refreshLiked(context.Background(), at)
	_, _ = a.refreshYTHistory(context.Background(), at.Add(time.Minute))
	_, _ = a.refreshLiked(context.Background(), at.Add(time.Minute))
	status := a.status(at)
	if s1 != stateWorking || s2 != stateWorking || status.Message != "" || status.YTHistory != 0 || status.Liked != 0 || f.hit("FEhistory") != 1 || f.hit("VLLL") != 1 {
		t.Fatalf("states=%s/%s status=%+v hits=%d/%d", s1, s2, status, f.hit("FEhistory"), f.hit("VLLL"))
	}
}
func TestLikedSyncReplacesList(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"VLLL": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100), accountItem("M7lc1UVf-VE", "", 120))}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, _ = a.refreshLiked(context.Background(), at)
	_, _ = a.refreshLiked(context.Background(), at.Add(31*time.Minute))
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
func TestRefreshLikedUses30MinTTL(t *testing.T) {
	f := fakeInnerTube(t, map[string][]byte{"VLLL": accountPage(t, accountItem("aqz-KE-bpKQ", "", 100))}, nil)
	a := newAccountManager(accountStore(t), accountCookies(t))
	at := time.Unix(1700000000, 0)
	_, _ = a.refreshLiked(context.Background(), at)
	_, _ = a.refreshLiked(context.Background(), at.Add(10*time.Minute))
	_, _ = a.refreshLiked(context.Background(), at.Add(31*time.Minute))
	if f.hit("VLLL") != 2 {
		t.Fatalf("hits=%d", f.hit("VLLL"))
	}
}
