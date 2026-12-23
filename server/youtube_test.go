package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func testJar(t *testing.T, extra ...string) *cookieJar {
	t.Helper()
	lines := append([]string{
		"# Netscape HTTP Cookie File",
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tabc",
		".youtube.com\tTRUE\t/\tTRUE\t1893456000\tSAPISID\tS3CR3T",
		".youtube.com\tTRUE\t/\tFALSE\t1893456000\tVISITOR_INFO1_LIVE\tVIS123",
		".youtube.com\tTRUE\t/\tFALSE\t0\tPREF\tf1",
	}, extra...)
	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jar, err := readCookieJar(path)
	if err != nil {
		t.Fatalf("readCookieJar: %v", err)
	}
	return jar
}

func TestSAPISIDHashDigest(t *testing.T) {
	want := sha1.Sum([]byte("1700000000 S3CR3T https://www.youtube.com"))
	got := sidAuthorization("S3CR3T", "https://www.youtube.com", 1700000000)
	if want := "SAPISIDHASH 1700000000_" + hex.EncodeToString(want[:]); got != want {
		t.Errorf("sidAuthorization = %q, want %q", got, want)
	}
}

// capturedRequest is what the server saw, snapshotted before the transport closes
// the body: the live *http.Request is unusable once the handler returns.
type capturedRequest struct {
	method  string
	header  http.Header
	cookies []*http.Cookie
	query   url.Values
	body    []byte
}

// captureBrowse points innertubeURL at a server that records the request and
// answers body, and restores the real URL afterwards.
func captureBrowse(t *testing.T, jar *cookieJar, browseID, params, continuation string, status int, body string) (*capturedRequest, []byte, int, error) {
	t.Helper()
	var got *capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = &capturedRequest{
			method:  r.Method,
			header:  r.Header.Clone(),
			cookies: r.Cookies(),
			query:   r.URL.Query(),
			body:    raw,
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	prev := innertubeURL
	innertubeURL = srv.URL
	defer func() { innertubeURL = prev }()

	raw, code, err := ytBrowse(context.Background(), jar, browseID, params, continuation)
	return got, raw, code, err
}

func TestYtBrowseRequest(t *testing.T) {
	jar := testJar(t)
	req, raw, code, err := captureBrowse(t, jar, "FE subscriptions", "tvm", "", 200, `{"ok":1}`)
	if err != nil {
		t.Fatalf("ytBrowse: %v", err)
	}
	if code != 200 || string(raw) != `{"ok":1}` {
		t.Fatalf("code = %d, body = %q, want 200 with the served body", code, raw)
	}
	if req.method != http.MethodPost {
		t.Errorf("method = %s, want POST", req.method)
	}
	if key := req.query.Get("key"); key != innertubeKey {
		t.Errorf("key = %q, want the InnerTube web key", key)
	}

	var body struct {
		Context struct {
			Client map[string]string `json:"client"`
		} `json:"context"`
		BrowseID string `json:"browseId"`
		Params   string `json:"params"`
	}
	if got := req.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if err := json.Unmarshal(req.body, &body); err != nil {
		t.Fatalf("body is not JSON: %v (%s)", err, req.body)
	}
	c := body.Context.Client
	if c["clientName"] != "WEB" || c["hl"] != "en" || c["gl"] != "US" {
		t.Errorf("client = %+v, want WEB/en/US", c)
	}
	if c["clientVersion"] != ytClientVersion {
		t.Errorf("clientVersion = %q, want the pinned %q", c["clientVersion"], ytClientVersion)
	}
	if body.BrowseID != "FE subscriptions" || body.Params != "tvm" {
		t.Errorf("browseId/params = %q/%q", body.BrowseID, body.Params)
	}

	// The signed-in recipe: cookies plus SAPISIDHASH plus the same-domain headers.
	names := map[string]bool{}
	for _, ck := range req.cookies {
		names[ck.Name] = true
	}
	for _, want := range []string{"LOGIN_INFO", "SAPISID", "VISITOR_INFO1_LIVE", "PREF"} {
		if !names[want] {
			t.Errorf("cookie %s was not sent", want)
		}
	}
	auth := req.header.Get("Authorization")
	if !strings.HasPrefix(auth, "SAPISIDHASH ") {
		t.Fatalf("Authorization = %q, want a SAPISIDHASH proof", auth)
	}
	// Recompute the digest from the timestamp the client chose: this pins that the
	// header is signed over the SID and origin we actually hold, not just formatted.
	tsAndHash := strings.TrimPrefix(auth, "SAPISIDHASH ")
	ts, hash, found := strings.Cut(tsAndHash, "_")
	if !found {
		t.Fatalf("Authorization = %q, want \"SAPISIDHASH <ts>_<hex>\"", auth)
	}
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		t.Fatalf("Authorization timestamp %q: %v", ts, err)
	}
	want := sha1.Sum([]byte(fmt.Sprintf("%d S3CR3T https://www.youtube.com", secs)))
	if hash != hex.EncodeToString(want[:]) {
		t.Errorf("Authorization digest does not match sha1(%d <SAPISID> <origin>)", secs)
	}
	for name, want := range map[string]string{
		"Origin":            "https://www.youtube.com",
		"Referer":           "https://www.youtube.com/",
		"X-Same-Domain":     "1",
		"X-Goog-AuthUser":   "0",
		"X-Goog-Visitor-Id": "VIS123",
	} {
		if got := req.header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if ua := req.header.Get("User-Agent"); !strings.HasPrefix(ua, "Mozilla/") {
		t.Errorf("User-Agent = %q, want a browser UA", ua)
	}
	if len(req.body) == 0 {
		t.Error("no request body was sent")
	}
}

func TestYtBrowseNoAuthWithoutSID(t *testing.T) {
	jar := testJar(t)
	jar.Auth.SID = ""
	req, _, _, err := captureBrowse(t, jar, "FE history", "", "", 200, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if got := req.header.Get("Authorization"); got != "" {
		t.Errorf("Authorization = %q, want none without a SID", got)
	}
	for _, name := range []string{"Origin", "Referer", "X-Same-Domain", "X-Goog-AuthUser"} {
		if got := req.header.Get(name); got != "" {
			t.Errorf("%s = %q, want none without a SID", name, got)
		}
	}
	if got := req.header.Get("X-Goog-Visitor-Id"); got != "VIS123" {
		t.Errorf("X-Goog-Visitor-Id = %q, want it even anonymously", got)
	}
}

func TestYtBrowseStatusPassthrough(t *testing.T) {
	for _, status := range []int{403, 429, 404} {
		_, raw, code, err := captureBrowse(t, testJar(t), "FE history", "", "", status, "blocked")
		if code != status || err != nil {
			t.Errorf("status %d: got (%d, %v), want passthrough with no error", status, code, err)
		}
		if string(raw) != "blocked" {
			t.Errorf("status %d: body = %q", status, raw)
		}
	}
}

func TestYtBrowseContinuation(t *testing.T) {
	jar := testJar(t)
	req, _, _, err := captureBrowse(t, jar, "FE history", "", "NEXT", 200, "{}")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(req.body, &body); err != nil {
		t.Fatal(err)
	}
	if body["continuation"] != "NEXT" {
		t.Fatalf("continuation = %#v", body["continuation"])
	}
}
func TestYtBrowseEmptyParamsOmitted(t *testing.T) {
	jar := testJar(t)
	prev := innertubeURL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := make([]byte, 4096)
		n, _ := r.Body.Read(raw)
		if strings.Contains(string(raw[:n]), `"params"`) {
			t.Errorf("empty params must not be sent: %s", raw[:n])
		}
		fmt.Fprint(w, "{}")
	}))
	defer srv.Close()
	innertubeURL = srv.URL
	defer func() { innertubeURL = prev }()

	if _, _, err := ytBrowse(context.Background(), jar, "FE history", "", ""); err != nil {
		t.Fatal(err)
	}
}
