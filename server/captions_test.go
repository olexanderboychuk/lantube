package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCaptionTracksDiscovery(t *testing.T) {
	info := ytInfo{
		Subtitles: ytCaptionTracks{
			"en": {
				{Lang: "en", Name: "English VTT", Ext: "vtt", URL: "https://www.youtube.com/manual-vtt"},
				{Lang: "en", Name: "English SRT", Ext: "srt", URL: "https://www.youtube.com/manual-srt"},
			},
			"fr": {{Lang: "fr", Name: "French", Ext: "srt", URL: "https://www.youtube.com/french"}},
		},
		AutomaticCaptions: ytCaptionTracks{
			"en": {{Lang: "en", Name: "Automatic English", Ext: "srt", URL: "https://www.youtube.com/auto-en"}},
			"de": {{Lang: "de", Name: "Unsupported", Ext: "srv1", URL: "https://www.youtube.com/german"}},
			"it": {{Lang: "it", Name: "Italian", Ext: "vtt", URL: "https://www.youtube.com/italian"}},
		},
	}
	tracks := captionTracks(info)
	if len(tracks) != 3 {
		t.Fatalf("caption tracks = %+v, want three supported languages", tracks)
	}
	wantIDs := []string{"manual:en", "manual:fr", "auto:it"}
	for i, want := range wantIDs {
		if tracks[i].ID != want {
			t.Errorf("track %d ID = %q, want %q (all: %+v)", i, tracks[i].ID, want, tracks)
		}
	}
	if tracks[0].Name != "English SRT" || tracks[0].Automatic {
		t.Errorf("English track = %+v, want manual SRT name and manual kind", tracks[0])
	}
	if !tracks[2].Automatic {
		t.Errorf("Italian track = %+v, want automatic kind", tracks[2])
	}
}

func TestCaptionMetadataCompatibility(t *testing.T) {
	var info ytInfo
	err := json.Unmarshal([]byte(`{"id":"dQw4w9WgXcQ","subtitles":"bad","automatic_captions":{"en":[{"lang":"en","name":"Auto","ext":"srt","url":"https://www.youtube.com/auto"},{"ext":"srt"}],"fr":"bad"}}`), &info)
	if err != nil {
		t.Fatalf("malformed caption metadata invalidated video metadata: %v", err)
	}
	tracks := captionTracks(info)
	if len(tracks) != 1 || tracks[0].ID != "auto:en" || tracks[0].Name != "Auto" {
		t.Fatalf("tracks = %+v, want only the valid automatic English track", tracks)
	}

	var old ytInfo
	if err := json.Unmarshal([]byte(`{"id":"dQw4w9WgXcQ","title":"old cache"}`), &old); err != nil {
		t.Fatal(err)
	}
	if got := captionTracks(old); len(got) != 0 {
		t.Fatalf("old cached metadata tracks = %+v, want none", got)
	}
}

func TestSRTToWebVTT(t *testing.T) {
	input := "1\r\n00:00:00,320 --> 00:00:14,580\r\n[Music]\r\nWe're no strangers to\r\n\r\n" +
		"not a cue\r\n\r\n2\r\n01:02:03,004 --> 01:02:05,006 align:start\r\nSecond line\r\n"
	got, err := srtToWebVTT([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	want := "WEBVTT\n\n00:00:00.320 --> 00:00:14.580\n[Music]\nWe're no strangers to\n\n" +
		"01:02:03.004 --> 01:02:05.006\nSecond line\n\n"
	if string(got) != want {
		t.Fatalf("converted captions:\n%s\nwant:\n%s", got, want)
	}
	if _, err := srtToWebVTT([]byte("not an SRT caption")); err == nil {
		t.Fatal("invalid SRT returned no error")
	}
}

func TestCaptionURLAndRedirectValidation(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://www.youtube.com/api/timedtext?lang=en", true},
		{"http://www.youtube.com/api/timedtext", false},
		{"https://manifest.googlevideo.com/api/manifest/hls_variant/x", false},
		{"https://www.youtube.com.evil.example/api/timedtext", false},
		{"https://user@www.youtube.com/api/timedtext", false},
	} {
		if got := validCaptionURL(tc.url); got != tc.want {
			t.Errorf("validCaptionURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
	if err := captionRedirect(httptest.NewRequest(http.MethodGet, "https://www.youtube.com/api/timedtext", nil), []*http.Request{{}}); err != nil {
		t.Errorf("allowed caption redirect rejected: %v", err)
	}
	if err := captionRedirect(httptest.NewRequest(http.MethodGet, "https://manifest.googlevideo.com/playlist", nil), []*http.Request{{}}); err == nil {
		t.Error("hostile caption redirect was allowed")
	}
	if err := captionRedirect(httptest.NewRequest(http.MethodGet, "https://www.youtube.com/api/timedtext", nil), make([]*http.Request, 3)); err == nil {
		t.Error("redirect chain beyond the bound was allowed")
	}
	if captionHTTPClient.Timeout <= 0 || captionHTTPClient.Timeout > time.Minute {
		t.Errorf("caption HTTP timeout = %v, want a bounded positive timeout", captionHTTPClient.Timeout)
	}
}

func TestHandleCaptionsListAndDelivery(t *testing.T) {
	store := newTestStore(t)
	meta := []byte(`{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"lang":"en","name":"English","ext":"srt","url":"https://www.youtube.com/api/timedtext?lang=en"}]}}`)
	if err := store.putVideo(testID, meta, ""); err != nil {
		t.Fatal(err)
	}
	oldFetch := captionFetch
	fetches := 0
	captionFetch = func(u string) (*http.Response, error) {
		fetches++
		if u != "https://www.youtube.com/api/timedtext?lang=en" {
			t.Errorf("fetched URL = %q, want server-obtained caption URL", u)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("1\n00:00:00,320 --> 00:00:14,580\nHello\n"))}, nil
	}
	t.Cleanup(func() { captionFetch = oldFetch })

	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/videos/"+testID+"/captions", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", w.Code, w.Body.String())
	}
	var listed struct {
		Tracks []struct {
			ID        string `json:"id"`
			Lang      string `json:"lang"`
			Name      string `json:"name"`
			Automatic bool   `json:"automatic"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Tracks) != 1 || listed.Tracks[0].ID != "manual:en" || listed.Tracks[0].Lang != "en" || listed.Tracks[0].Name != "English" || listed.Tracks[0].Automatic {
		t.Fatalf("listed tracks = %+v", listed.Tracks)
	}
	if fetches != 0 {
		t.Fatalf("track discovery fetched upstream %d times, want cached metadata only", fetches)
	}

	w = httptest.NewRecorder()
	newMux(store).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/videos/"+testID+"/captions?track=manual:en", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("delivery status = %d, body = %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/vtt") {
		t.Errorf("delivery Content-Type = %q, want text/vtt", got)
	}
	if !strings.HasPrefix(w.Body.String(), "WEBVTT\n\n00:00:00.320 --> 00:00:14.580\nHello") {
		t.Errorf("delivery body = %q, want converted WebVTT", w.Body.String())
	}
	if fetches != 1 {
		t.Errorf("delivery fetches = %d, want one", fetches)
	}
}

func TestHandleCaptionsRejectsHostileURLBeforeFetch(t *testing.T) {
	store := newTestStore(t)
	metadata := `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"srt","url":"https://manifest.googlevideo.com/playlist"}]}}`
	if err := store.putVideo(testID, []byte(metadata), ""); err != nil {
		t.Fatal(err)
	}
	oldFetch := captionFetch
	fetched := false
	captionFetch = func(string) (*http.Response, error) {
		fetched = true
		return nil, errors.New("unexpected fetch")
	}
	t.Cleanup(func() { captionFetch = oldFetch })
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/videos/"+testID+"/captions?track=manual:en", nil))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusBadGateway, w.Body.String())
	}
	if fetched {
		t.Fatal("hostile caption URL was fetched before validation")
	}
}

func TestHandleCaptionsMissingAndUnavailable(t *testing.T) {
	tests := []struct {
		name     string
		metadata string
		track    string
		fetch    func(string) (*http.Response, error)
		want     int
	}{
		{name: "no tracks", metadata: `{"id":"dQw4w9WgXcQ"}`, want: http.StatusOK},
		{name: "unknown track", metadata: `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"srt","url":"https://www.youtube.com/caption"}]}}`, track: "manual:fr", want: http.StatusNotFound},
		{name: "upstream failure", metadata: `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"srt","url":"https://www.youtube.com/caption"}]}}`, track: "manual:en", fetch: func(string) (*http.Response, error) { return nil, errors.New("offline") }, want: http.StatusBadGateway},
		{name: "expired track", metadata: `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"srt","url":"https://www.youtube.com/caption?expire=1"}]}}`, track: "manual:en", fetch: func(string) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusGone, Body: io.NopCloser(strings.NewReader(""))}, nil
		}, want: http.StatusBadGateway},
		{name: "hostile URL", metadata: `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"srt","url":"https://manifest.googlevideo.com/playlist"}]}}`, track: "manual:en", fetch: func(string) (*http.Response, error) { return nil, errors.New("must not fetch") }, want: http.StatusBadGateway},
		{name: "VTT response is HLS", metadata: `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"vtt","url":"https://www.youtube.com/caption"}]}}`, track: "manual:en", fetch: func(string) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("#EXTM3U\n"))}, nil
		}, want: http.StatusBadGateway},
		{name: "oversized response", metadata: `{"id":"dQw4w9WgXcQ","subtitles":{"en":[{"ext":"srt","url":"https://www.youtube.com/caption"}]}}`, track: "manual:en", fetch: func(string) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", maxCaptionBytes+1)))}, nil
		}, want: http.StatusBadGateway},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			if err := store.putVideo(testID, []byte(tc.metadata), ""); err != nil {
				t.Fatal(err)
			}
			oldFetch := captionFetch
			captionFetch = tc.fetch
			if captionFetch == nil {
				captionFetch = func(string) (*http.Response, error) { return nil, errors.New("unexpected fetch") }
			}
			t.Cleanup(func() { captionFetch = oldFetch })
			url := "/api/videos/" + testID + "/captions"
			if tc.track != "" {
				url += "?track=" + tc.track
			}
			w := httptest.NewRecorder()
			newMux(store).ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d; body = %s", w.Code, tc.want, w.Body.String())
			}
			if tc.name == "no tracks" {
				var body struct {
					Tracks []any `json:"tracks"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Tracks == nil || len(body.Tracks) != 0 {
					t.Errorf("no-track response = %s, want an empty tracks array", w.Body.String())
				}
			}
		})
	}
}
