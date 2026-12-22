package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// setupSB points sbBaseURL at a fake SponsorBlock API. Returns the hit counter.
func setupSB(t *testing.T, handler http.HandlerFunc) *int {
	t.Helper()
	old := sbBaseURL
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		handler(w, r)
	}))
	t.Cleanup(func() { sbBaseURL = old; srv.Close() })
	sbBaseURL = srv.URL
	return &hits
}

func getSegments(t *testing.T, store *Store, id string) (int, []segment) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/videos/"+id+"/segments", nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	var body struct {
		Segments []segment `json:"segments"`
	}
	json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body.Segments
}

func TestSegmentsFilterAndCache(t *testing.T) {
	store := newTestStore(t)
	hits := setupSB(t, func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(testID))
		if want := "/api/skipSegments/" + hex.EncodeToString(sum[:])[:4]; r.URL.Path != want {
			t.Errorf("path = %s, want %s (hash-prefix lookup)", r.URL.Path, want)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[
			{"videoID":"` + testID + `","segments":[
				{"category":"intro","segment":[10,12],"actionType":"skip"},
				{"category":"sponsor","segment":[1,5],"actionType":"skip"},
				{"category":"dealings","segment":[6,8],"actionType":"skip"},
				{"category":"sponsor","segment":[20,10],"actionType":"skip"},
				{"category":"sponsor","segment":[-1,2],"actionType":"mute"}
			]},
			{"videoID":"OTHERVIDEO1","segments":[{"category":"sponsor","segment":[0,9],"actionType":"skip"}]}
		]`))
	})
	code, segs := getSegments(t, store, testID)
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	want := []segment{{"sponsor", 1, 5}, {"intro", 10, 12}}
	if len(segs) != 2 || segs[0] != want[0] || segs[1] != want[1] {
		t.Fatalf("segments = %+v, want %+v (sorted, whitelisted, valid ranges, exact id)", segs, want)
	}
	if code, _ = getSegments(t, store, testID); code != 200 || *hits != 1 {
		t.Fatalf("second fetch: status %d hits %d, want cached (1 hit)", code, *hits)
	}
}

func TestSegmentsCacheTTL(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	if err := store.putSegments(testID, []segment{{"sponsor", 1, 5}}, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	hits := setupSB(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"videoID":"` + testID + `","segments":[{"category":"sponsor","segment":[50,60],"actionType":"skip"}]}]`))
	})
	_, segs := getSegments(t, store, testID)
	if *hits != 1 || len(segs) != 1 || segs[0].Start != 50 {
		t.Fatalf("stale cache: hits %d segs %+v, want refetch", *hits, segs)
	}
	if err := store.putSegments(testID, []segment{{"sponsor", 1, 5}}, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	_, segs = getSegments(t, store, testID)
	if *hits != 1 || len(segs) != 1 || segs[0].Start != 1 {
		t.Fatalf("fresh cache: hits %d segs %+v, want served from cache", *hits, segs)
	}
}

func TestSegmentsNotFoundCachesEmpty(t *testing.T) {
	store := newTestStore(t)
	hits := setupSB(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	code, segs := getSegments(t, store, testID)
	if code != 200 || len(segs) != 0 {
		t.Fatalf("status %d segs %+v, want 200 + empty", code, segs)
	}
	if code, _ = getSegments(t, store, testID); code != 200 || *hits != 1 {
		t.Fatalf("second fetch: status %d hits %d, want 1 (empty answer cached)", code, *hits)
	}
}

func TestSegmentsUpstreamDownIs502(t *testing.T) {
	store := newTestStore(t)
	setupSB(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	if code, _ := getSegments(t, store, testID); code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502 (client continues without segment bar)", code)
	}
}

func TestSegmentsRejectsBadIDs(t *testing.T) {
	store := newTestStore(t)
	hits := setupSB(t, func(w http.ResponseWriter, _ *http.Request) {})
	for _, id := range []string{"short", "bad.id", "AAAAAAAAAAA."} {
		if code, _ := getSegments(t, store, id); code != http.StatusBadRequest {
			t.Fatalf("id %q: status %d, want 400", id, code)
		}
	}
	if *hits != 0 {
		t.Fatalf("bad ids reached sponsorblock API %d times", *hits)
	}
}
