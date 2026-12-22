package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testID = "dQw4w9WgXcQ"

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// setupFake points videosDir at a temp dir and installs a fake downloader that
// writes payload as {id}.mp4. Returns the call counter.
func setupFake(t *testing.T, payload []byte, ferr error, wantID string) *int {
	t.Helper()
	oldDir, oldMax, oldFn, oldMetaFn := videosDir, cacheMaxBytes, downloadFn, metaFn
	videosDir = t.TempDir()
	cacheMaxBytes = 1500 << 20
	calls := 0
	downloadFn = func(id string, quality int) (ytInfo, string, error) {
		calls++
		if ferr != nil {
			return ytInfo{}, "", ferr
		}
		id = wantID
		suffix := ""
		if quality != 360 {
			suffix = "." + strconv.Itoa(quality)
		}
		path := filepath.Join(videosDir, id+suffix+".mp4")
		if err := os.WriteFile(path, payload, 0o644); err != nil {
			t.Error(err)
		}
		return ytInfo{ID: id, Title: "fake title", Duration: 100,
			Height: 360, Width: 640, Ext: "mp4",
			RequestedFormats: []ytFormat{{FormatID: "230", Ext: "mp4", Height: 360, Width: 640, Vcodec: "avc1.4D401E", Acodec: "none"}, {FormatID: "140", Ext: "m4a", Vcodec: "none", Acodec: "mp4a.40.2"}},
		}, path, nil
	}
	t.Cleanup(func() { videosDir, cacheMaxBytes, downloadFn, metaFn = oldDir, oldMax, oldFn, oldMetaFn })
	// No HLS manifests in tests by default: exercises the whole-file mp4 mode.
	metaFn = func(id string) (ytInfo, error) {
		return ytInfo{ID: id, Title: "fake title", Duration: 100, Height: 360, Width: 640, Ext: "mp4",
			RequestedFormats: []ytFormat{{FormatID: "230", Ext: "mp4", Height: 360, Width: 640, Vcodec: "avc1.4D401E", Acodec: "none"}, {FormatID: "140", Ext: "m4a", Vcodec: "none", Acodec: "mp4a.40.2"}}}, nil
	}
	return &calls
}

func TestVideoAndStreamServeDownloadedFile(t *testing.T) {
	store := newTestStore(t)
	payload := bytes.Repeat([]byte("0123456789"), 116) // 1160 bytes
	calls := setupFake(t, payload, nil, testID)

	r := httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("video status = %d (body %s)", w.Code, w.Body.String())
	}
	var vr videoResp
	if err := json.Unmarshal(w.Body.Bytes(), &vr); err != nil {
		t.Fatal(err)
	}
	if vr.Title != "fake title" || vr.Stream.Height != 360 || vr.Stream.Vcodec != "avc1.4D401E" || vr.Stream.Acodec != "mp4a.40.2" {
		t.Fatalf("bad video resp: %+v", vr)
	}
	if vr.Stream.Size != int64(len(payload)) {
		t.Errorf("stream size = %d, want %d", vr.Stream.Size, len(payload))
	}

	h := newMux(store)
	cases := []struct {
		name, rng       string
		wantStatus      int
		wantBody        []byte
		wantRangeHeader string
	}{
		{"full", "", http.StatusOK, payload, ""},
		{"mid slice", "bytes=10-19", http.StatusPartialContent, payload[10:20], "bytes 10-19/1160"},
		{"to end", "bytes=1150-", http.StatusPartialContent, payload[1150:], "bytes 1150-1159/1160"},
		{"suffix", "bytes=-5", http.StatusPartialContent, payload[len(payload)-5:], "bytes 1155-1159/1160"},
		{"past end", "bytes=5000-", http.StatusRequestedRangeNotSatisfiable, nil, "bytes */1160"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID, nil)
			if c.rng != "" {
				r.Header.Set("Range", c.rng)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d (body: %.40s)", w.Code, c.wantStatus, w.Body.String())
			}
			if c.wantBody != nil && !bytes.Equal(w.Body.Bytes(), c.wantBody) {
				t.Errorf("body mismatch, got %d bytes", w.Body.Len())
			}
			if got := w.Header().Get("Content-Range"); got != c.wantRangeHeader {
				t.Errorf("Content-Range = %q, want %q", got, c.wantRangeHeader)
			}
		})
	}
	if *calls != 1 {
		t.Fatalf("downloadFn called %d times, want 1 (cache not honored)", *calls)
	}
}

func TestStreamTriggersDownloadWhenMissing(t *testing.T) {
	store := newTestStore(t)
	payload := bytes.Repeat([]byte("X"), 500)
	calls := setupFake(t, payload, nil, testID)
	r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), payload) {
		t.Fatalf("status = %d, want 200 with file body", w.Code)
	}
	if *calls != 1 {
		t.Fatalf("downloadFn called %d times, want 1", *calls)
	}
}

func TestStreamRejectsBadIDs(t *testing.T) {
	store := newTestStore(t)
	calls := setupFake(t, []byte("x"), nil, testID)
	h := newMux(store)
	cases := []struct{ name, id string }{
		{"bad id", "bad id;rm"},
		{"shell in id", "$(reboot)"},
		{"too long id", "dQw4w9WgXcQ12"},
		{"trailing newline", "dQw4w9WgXcQ\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			seg := strings.NewReplacer(" ", "%20", "\n", "%0A").Replace(c.id)
			r := httptest.NewRequest(http.MethodGet, "/api/stream/"+seg, nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", w.Code)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("hostile ids triggered %d downloads, want 0", *calls)
	}
}

func TestDownloadFailure502(t *testing.T) {
	store := newTestStore(t)
	setupFake(t, nil, errors.New("yt-dlp failed: format not available"), testID)
	for _, path := range []string{"/api/videos/" + testID, "/api/stream/" + testID} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		if w.Code != http.StatusBadGateway {
			t.Fatalf("%s: status = %d, want 502", path, w.Code)
		}
	}
	// failed fetch must not be cached: next attempt retries the downloader
	calls2 := setupFake(t, []byte("ok"), nil, testID)
	r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK || *calls2 != 1 {
		t.Fatalf("retry after failure: status %d calls %d", w.Code, *calls2)
	}
}

func TestFetchIDMismatch(t *testing.T) {
	store := newTestStore(t)
	setupFake(t, []byte("x"), nil, "OTHERVIDEO123")
	r := httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
}

func TestLRUEvictionAndRefetch(t *testing.T) {
	store := newTestStore(t)
	oldDir, oldMax, oldFn := videosDir, cacheMaxBytes, downloadFn
	cacheMaxBytes = 2500
	videosDir = t.TempDir()
	payload := bytes.Repeat([]byte("X"), 1000)
	calls := 0
	downloadFn = func(id string, quality int) (ytInfo, string, error) {
		calls++
		path := filepath.Join(videosDir, id+".mp4")
		if err := os.WriteFile(path, payload, 0o644); err != nil {
			t.Error(err)
		}
		return ytInfo{ID: id, Title: id}, path, nil
	}
	t.Cleanup(func() { videosDir, cacheMaxBytes, downloadFn = oldDir, oldMax, oldFn })

	ids := []string{"aaaaaaaaaaa", "bbbbbbbbbbb", "ccccccccccc"}
	for _, id := range ids {
		r := httptest.NewRequest(http.MethodGet, "/api/stream/"+id, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("stream %s: status %d", id, w.Code)
		}
		time.Sleep(15 * time.Millisecond) // distinct mtimes for deterministic LRU order
	}
	if _, err := os.Stat(filepath.Join(videosDir, ids[0]+".mp4")); !os.IsNotExist(err) {
		t.Errorf("oldest file %s not evicted", ids[0])
	}
	if _, err := os.Stat(filepath.Join(videosDir, ids[2]+".mp4")); err != nil {
		t.Errorf("newest file evicted: %v", err)
	}
	// evicted video refetches on demand
	r := httptest.NewRequest(http.MethodGet, "/api/stream/"+ids[0], nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), payload) {
		t.Fatalf("refetch after eviction: status %d", w.Code)
	}
	if calls != 4 {
		t.Fatalf("download calls = %d, want 4 (3 + 1 refetch)", calls)
	}
}
