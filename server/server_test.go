package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

func seedVideo(t *testing.T, s *Store, id, url string, expiresAt int64) {
	t.Helper()
	info := ytInfo{ID: id, Title: "seeded", Formats: []ytFormat{
		{FormatID: "18", Ext: "mp4", Vcodec: "avc1", Acodec: "mp4a", Height: 360, URL: url},
	}}
	meta, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.putVideo(id, meta, time.Now().Unix(), expiresAt); err != nil {
		t.Fatal(err)
	}
}

// upstream honors Range via http.ServeContent.
func upstream(t *testing.T) (*httptest.Server, []byte) {
	t.Helper()
	data := bytes.Repeat([]byte("0123456789"), 116) // exactly 1160 bytes
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "video/mp4", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	return srv, data
}

func noExtract(t *testing.T) {
	t.Helper()
	old := extractFn
	extractFn = func(string) ([]byte, error) {
		t.Error("unexpected extraction")
		return nil, errors.New("extraction should not happen")
	}
	t.Cleanup(func() { extractFn = old })
}

func TestStreamFullAndRanges(t *testing.T) {
	store := newTestStore(t)
	srv, data := upstream(t)
	seedVideo(t, store, testID, srv.URL+"/media", time.Now().Add(time.Hour).Unix())
	noExtract(t)
	h := newMux(store)

	cases := []struct {
		name, rng       string
		wantStatus      int
		wantBody        []byte
		wantRangeHeader string
	}{
		{"full", "", http.StatusOK, data, ""},
		{"mid slice", "bytes=10-19", http.StatusPartialContent, data[10:20], "bytes 10-19/1160"},
		{"to end", "bytes=1150-", http.StatusPartialContent, data[1150:], "bytes 1150-1159/1160"},
		{"suffix", "bytes=-5", http.StatusPartialContent, data[len(data)-5:], "bytes 1155-1159/1160"},
		{"past end", "bytes=5000-", http.StatusRequestedRangeNotSatisfiable, nil, "bytes */1160"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID+"/18", nil)
			if c.rng != "" {
				r.Header.Set("Range", c.rng)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, c.wantStatus, w.Body.String())
			}
			if c.wantBody != nil && !bytes.Equal(w.Body.Bytes(), c.wantBody) {
				t.Errorf("body = %q..., want %d exact bytes", w.Body.String()[:20], len(c.wantBody))
			}
			if got := w.Header().Get("Content-Range"); got != c.wantRangeHeader {
				t.Errorf("Content-Range = %q, want %q", got, c.wantRangeHeader)
			}
			if c.wantStatus == http.StatusOK && w.Header().Get("Content-Length") != "" {
				// pass-through length must match body
				if int64(w.Body.Len()) != dataLen(w.Header().Get("Content-Length"), t) {
					t.Errorf("Content-Length %s != body %d", w.Header().Get("Content-Length"), w.Body.Len())
				}
			}
		})
	}
}

func dataLen(s string, t *testing.T) int64 {
	t.Helper()
	var n int64
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			t.Fatalf("bad Content-Length %q", s)
		}
		n = n*10 + int64(ch-'0')
	}
	return n
}

func TestStreamSuffixRangeConverted(t *testing.T) {
	store := newTestStore(t)
	data := bytes.Repeat([]byte("0123456789"), 116) // 1160 bytes
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=-") {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable) // like googlevideo
			return
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "1160")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.ServeContent(w, r, "video/mp4", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(bad.Close)
	seedVideo(t, store, testID, bad.URL+"/media", time.Now().Add(time.Hour).Unix())
	noExtract(t)
	r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID+"/18", nil)
	r.Header.Set("Range", "bytes=-10")
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), data[1150:]) {
		t.Fatalf("suffix range: status %d body %q, want 206 + last 10 bytes", w.Code, w.Body.String())
	}
}

func TestStreamRejectsBadIDs(t *testing.T) {
	store := newTestStore(t)
	srv, _ := upstream(t)
	seedVideo(t, store, testID, srv.URL+"/media", time.Now().Add(time.Hour).Unix())
	noExtract(t)
	h := newMux(store)

	cases := []struct {
		name, id, format string
		want             int
	}{
		{"bad video id", "bad id;rm", "18", http.StatusBadRequest},
		{"shell in id", "$(reboot)", "18", http.StatusBadRequest},
		{"too long id", "dQw4w9WgXcQ12", "18", http.StatusBadRequest},
		{"shell in format", testID, "18;rm -rf /", http.StatusBadRequest},
		{"non-numeric format", testID, "18wget", http.StatusBadRequest},
		{"unknown format", testID, "999", http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// escape only space and "/" so NewRequest accepts the hostile segment verbatim after decode
			seg := func(s string) string {
				s = strings.ReplaceAll(s, " ", "%20")
				return strings.ReplaceAll(s, "/", "%2F")
			}
			r := httptest.NewRequest(http.MethodGet, "/api/stream/"+seg(c.id)+"/"+seg(c.format), nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.want {
				t.Fatalf("status = %d, want %d", w.Code, c.want)
			}
		})
	}
}

func TestStreamUpstreamRefused(t *testing.T) {
	store := newTestStore(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "403 forbidden", http.StatusForbidden)
	}))
	t.Cleanup(bad.Close)
	seedVideo(t, store, testID, bad.URL+"/media", time.Now().Add(time.Hour).Unix())
	noExtract(t)
	r := httptest.NewRequest(http.MethodGet, "/api/stream/"+testID+"/18", nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
}

func TestExpiryTriggersReextract(t *testing.T) {
	store := newTestStore(t)
	srv, data := upstream(t)
	seedVideo(t, store, testID, srv.URL+"/stale", time.Now().Add(-10*time.Second).Unix())

	calls := 0
	old := extractFn
	extractFn = func(id string) ([]byte, error) {
		calls++
		return json.Marshal(ytInfo{ID: id, Title: "refetched", Formats: []ytFormat{
			{FormatID: "42", Ext: "mp4", Vcodec: "avc1", Acodec: "mp4a", Height: 360, URL: srv.URL + "/fresh"},
		}})
	}
	t.Cleanup(func() { extractFn = old })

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
	if vr.Title != "refetched" || len(vr.Formats) != 1 || vr.Formats[0].FormatID != "42" {
		t.Fatalf("refetch not served: %+v", vr)
	}

	// stream now uses the new URL
	r = httptest.NewRequest(http.MethodGet, "/api/stream/"+testID+"/42", nil)
	w = httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatalf("stream after refetch: status %d", w.Code)
	}

	// second request is served from cache: no new extraction, expiry ≈ now+4h
	r = httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w = httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if calls != 1 {
		t.Fatalf("extractFn called %d times, want 1 (cache not honored)", calls)
	}
	var expiresAt int64
	if err := store.db.QueryRow(`SELECT expires_at FROM videos WHERE video_id=?`, testID).Scan(&expiresAt); err != nil {
		t.Fatal(err)
	}
	wantMin := time.Now().Add(3 * time.Hour).Unix()
	if expiresAt < wantMin {
		t.Errorf("expires_at = %d, want ≥ %d (4h fallback)", expiresAt, wantMin)
	}
}

func TestExtractIDMismatch(t *testing.T) {
	store := newTestStore(t)
	old := extractFn
	extractFn = func(string) ([]byte, error) {
		return json.Marshal(ytInfo{ID: "OTHERVIDEO123", Title: "wrong"})
	}
	t.Cleanup(func() { extractFn = old })
	r := httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
}

func TestVideoFiltersSeparateStreams(t *testing.T) {
	store := newTestStore(t)
	srv, _ := upstream(t)
	info := ytInfo{ID: testID, Title: "mixed", Formats: []ytFormat{
		{FormatID: "137", Ext: "mp4", Vcodec: "avc1", Acodec: "none", Height: 1080, URL: srv.URL + "/v"},
		{FormatID: "140", Ext: "m4a", Vcodec: "none", Acodec: "mp4a", URL: srv.URL + "/a"},
		{FormatID: "18", Ext: "mp4", Vcodec: "avc1", Acodec: "mp4a", Height: 360, URL: srv.URL + "/c"},
		{FormatID: "134", Ext: "mp4", Vcodec: "avc1", Acodec: "none", Height: 360, URL: srv.URL + "/v2"},
	}}
	meta, _ := json.Marshal(info)
	if err := store.putVideo(testID, meta, time.Now().Unix(), time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var vr videoResp
	if err := json.Unmarshal(w.Body.Bytes(), &vr); err != nil {
		t.Fatal(err)
	}
	if len(vr.Formats) != 1 || vr.Formats[0].FormatID != "18" {
		t.Fatalf("formats = %+v, want only combined 18", vr.Formats)
	}
	// metadata must not leak stream URLs
	if bytes.Contains(w.Body.Bytes(), []byte(srv.URL)) {
		t.Error("video JSON leaked stream URLs")
	}
}
