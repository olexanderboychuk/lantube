package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testJar(t *testing.T, extra ...string) *cookieJar {
	t.Helper()
	lines := "# Netscape HTTP Cookie File\n" +
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tabc\n" +
		"SAPISID\tS3CR3T\n" +
		".youtube.com\tTRUE\t/\tFALSE\t1893456000\tVISITOR_INFO1_LIVE\tv12\n"
	lines += strings.Join(extra, "")
	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	jar, err := readCookieJar(path)
	if err != nil {
		t.Fatal(err)
	}
	if !jar.Auth.LoggedIn {
		t.Fatalf("test jar is not logged in: %+v", jar.Auth)
	}
	return jar
}

func TestSAPISIDHashDigest(t *testing.T) {
	want := sha1.Sum([]byte("1700000000 S3CR3T https://www.youtube.com"))
	got := sidAuthorization("S3CR3T", "https://www.youtube.com", 1700000000)
	wantHdr := "SAPISIDHASH 1700000000_" + hex.EncodeToString(want[:])
	if got != wantHdr {
		t.Errorf("sidAuthorization = %q, want %q", got, wantHdr)
	}
	if other := sidAuthorization("S3CR3T", "https://www.youtube.com", 1700000001); other == got {
		t.Error("a different timestamp must change the digest")
	}
}

func TestYtBrowseRequest(t *testing.T) {
	var got *http.Request
	var rawBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		rawBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"ok":1}`))
	}))
	defer srv.Close()

	old := innertubeURL
	innertubeURL = srv.URL
	defer func() { innertubeURL = old }()

	body, status, err := ytBrowse(context.Background(), testJar(t), "FEwhat_to_watch", "PARAMS")
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 {
		t.Fatalf("status = %d, want 200", status)
	}
	if string(body) != `{"ok":1}` {
		t.Errorf("body = %q", body)
	}
	if got.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", got.Method)
	}
	if q := got.URL.Query().Get("key"); q != innertubeKey {
		t.Errorf("key = %q, want %q", q, innertubeKey)
	}

	var payload struct {
		Context struct {
			Client map[string]string `json:"client"`
		} `json:"context"`
		BrowseID string `json:"browseId"`
		Params   string `json:"params"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		t.Fatalf("body is not JSON: %v (%s)", err, rawBody)
	}
	c := payload.Context.Client
	if c["clientName"] != "WEB" {
		t.Errorf("clientName = %q, want WEB", c["clientName"])
	}
	if c["clientVersion"] != ytClientVersion {
		t.Errorf("clientVersion = %q, want the pinned %q", c["clientVersion"], ytClientVersion)
	}
	if c["hl"] != "en" || c["gl"] != "US" {
		t.Errorf("hl/gl = %q/%q, want en/US", c["hl"], c["gl"])
	}
	if payload.BrowseID != "FEwhat_to_watch" {
		t.Errorf("browseId = %q", payload.BrowseID)
	}
	if payload.Params != "PARAMS" {
		t.Errorf("params = %q, want PARAMS", payload.Params)
	}

	h := got.Header
	if h.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %q", h.Get("Content-Type"))
	}
	for name, want := range map[string]string{
		"Origin":            "https://www.youtube.com",
		"Referer":           "https://www.youtube.com/",
		"X-Same-Domain":     "1",
		"X-Goog-AuthUser":   "0",
		"X-Goog-Visitor-Id": "v12",
	} {
		if v := h.Get(name); v != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
	if !strings.HasPrefix(h.Get("Authorization"), "SAPISIDHASH ") {
		t.Errorf("Authorization = %q", h.Get("Authorization"))
	}
	if ua := h.Get("User-Agent"); ua == "" || strings.HasPrefix(ua, "Go-http-client") {
		t.Errorf("User-Agent = %q, want a browser UA", ua)
	}
	names := map[string]bool{}
	for _, c := range got.Cookies() {
		names[c.Name] = true
	}
	for _, want := range []string{"LOGIN_INFO", "SAPISID", "VISITOR_INFO1_LIVE"} {
		if !names[want] {
			t.Errorf("cookie %s not sent (sent: %v)", want, names)
		}
	}
}

func TestYtBrowseNoAuthHeaderWithoutSID(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	old := innertubeURL
	innertubeURL = srv.URL
	defer func() { innertubeURL = old }()

	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte(".youtube.com\tTRUE\t/\tTRUE\t1893456000\tPREF\tf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jar, err := readCookieJar(path)
	if err != nil {
		t.Fatal(err)
	}
	if jar.Auth.SID != "" {
		t.Fatalf("test jar has a SID: %q", jar.Auth.SID)
	}
	if _, status, err := ytBrowse(context.Background(), jar, "FEwhat_to_watch", ""); err != nil || status != 200 {
		t.Fatalf("status = %d err = %v", status, err)
	}
	if v := got.Header.Get("Authorization"); v != "" {
		t.Errorf("Authorization = %q, want none", v)
	}
	if v := got.Header.Get("X-Goog-AuthUser"); v != "" {
		t.Errorf("X-Goog-AuthUser = %q, want none without a SID", v)
	}
}

func TestYtBrowseStatusPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("slow down"))
	}))
	defer srv.Close()
	old := innertubeURL
	innertubeURL = srv.URL
	defer func() { innertubeURL = old }()

	body, status, err := ytBrowse(context.Background(), testJar(t), "FEhistory", "")
	if err != nil {
		t.Fatalf("err = %v, want the status returned instead", err)
	}
	if status != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", status)
	}
	if string(body) != "slow down" {
		t.Errorf("body = %q", body)
	}
}

func TestYtBrowseOmitsEmptyParams(t *testing.T) {
	var raw []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	old := innertubeURL
	innertubeURL = srv.URL
	defer func() { innertubeURL = old }()

	if _, _, err := ytBrowse(context.Background(), testJar(t), "VLLL", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"params"`) {
		t.Errorf("empty params must not be sent: %s", raw)
	}
}
