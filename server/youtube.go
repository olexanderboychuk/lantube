package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

const innertubeKey = "AIzaSyAO_FJ2SlqU8Q4STEHLGCilw_Y9_11qcW8"

// ytClientVersion is pinned to a version measured against the live account on
// 2026-12-22 (plan Task 1): an unpinned or stale version gets the anonymous shell.
const ytClientVersion = "2.20251201.01.00"

const ytUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// innertubeURL is swapped by tests, like searchFn and feedFetch.
var innertubeURL = "https://www.youtube.com/youtubei/v1/browse"

var ytClient = &http.Client{Timeout: 20 * time.Second}

const ytOrigin = "https://www.youtube.com"

// sidAuthorization builds the proof-of-possession header YouTube's own WEB client
// sends: SHA-1 over "<unix seconds> <sid> <origin>", rendered as lowercase hex.
func sidAuthorization(sid, origin string, ts int64) string {
	sum := sha1.Sum([]byte(fmt.Sprintf("%d %s %s", ts, sid, origin)))
	return "SAPISIDHASH " + strconv.FormatInt(ts, 10) + "_" + hex.EncodeToString(sum[:])
}

func cookieValue(jar *cookieJar, name string) string {
	for _, c := range jar.Cookies {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// ytBrowse POSTs one InnerTube browse request and returns the raw body, the HTTP
// status and a transport error only. A 403/429 is a status, not an error: Task 4
// decides whether it means "blocked".
func ytBrowse(ctx context.Context, jar *cookieJar, browseID, params string) ([]byte, int, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}

	client := map[string]string{
		"clientName":    "WEB",
		"clientVersion": ytClientVersion,
		"hl":            "en",
		"gl":            "US",
		"timeZone":      "UTC",
	}
	payload := map[string]any{"context": map[string]any{"client": client}, "browseId": browseID}
	if params != "" {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, innertubeURL+"?key="+innertubeKey, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Body = io.NopCloser(readerOf(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("User-Agent", ytUserAgent)
	req.Header.Set("X-Youtube-Client-Name", "1")
	req.Header.Set("X-Youtube-Client-Version", ytClientVersion)
	for _, c := range jar.Cookies {
		req.AddCookie(c)
	}
	if v := cookieValue(jar, "VISITOR_INFO1_LIVE"); v != "" {
		req.Header.Set("X-Goog-Visitor-Id", v)
	}
	// Measured (plan Task 1): cookies plus SAPISIDHASH are not enough on their
	// own - the same-domain headers are what make YouTube answer as signed in.
	if jar.Auth.SID != "" {
		req.Header.Set("Authorization", sidAuthorization(jar.Auth.SID, ytOrigin, time.Now().Unix()))
		req.Header.Set("Origin", ytOrigin)
		req.Header.Set("Referer", ytOrigin+"/")
		req.Header.Set("X-Same-Domain", "1")
		req.Header.Set("X-Goog-AuthUser", "0")
	}

	resp, err := ytClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return raw, resp.StatusCode, nil
}

func readerOf(b []byte) io.Reader { return &sliceReader{b: b} }

type sliceReader struct {
	b []byte
	i int
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}
