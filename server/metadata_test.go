package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVideoResponseDescriptionAndChapters(t *testing.T) {
	const present = `{"id":"dQw4w9WgXcQ","title":"cached","description":"A description","chapters":[{"start_time":30,"end_time":40,"title":"Later"},{"start_time":0,"end_time":10,"title":"Intro"}]}`
	tests := []struct {
		name            string
		metadata        string
		hls             bool
		wantDescription string
		wantTitles      []string
	}{
		{name: "MP4 present", metadata: present, wantDescription: "A description", wantTitles: []string{"Intro", "Later"}},
		{name: "HLS present", metadata: present, hls: true, wantDescription: "A description", wantTitles: []string{"Intro", "Later"}},
		{name: "old cached metadata", metadata: `{"id":"dQw4w9WgXcQ","title":"cached"}`},
		{name: "malformed chapters array", metadata: `{"id":"dQw4w9WgXcQ","title":"cached","description":"still available","chapters":"bad"}`, wantDescription: "still available"},
		{name: "malformed chapter entries", metadata: `{"id":"dQw4w9WgXcQ","title":"cached","chapters":[{"start_time":0,"end_time":10,"title":"Intro"},{"start_time":"bad","end_time":20,"title":"Bad"},{"start_time":20,"end_time":10,"title":"Backwards"}]}`, wantTitles: []string{"Intro"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			path := ""
			if !tc.hls {
				path = filepath.Join(t.TempDir(), "cached.mp4")
				if err := os.WriteFile(path, []byte("cached"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.putVideo(testID, []byte(tc.metadata), path); err != nil {
				t.Fatal(err)
			}
			if tc.hls {
				if err := store.putHls(testID, "https://manifest.googlevideo.com/master?x=1", "UA/1", time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			oldMetaFn, oldDownloadFn := metaFn, downloadFn
			metaFn = func(string) (ytInfo, error) { return ytInfo{}, errors.New("unexpected upstream metadata fetch") }
			downloadFn = func(string, int) (ytInfo, string, error) {
				return ytInfo{}, "", errors.New("unexpected media download")
			}
			t.Cleanup(func() { metaFn, downloadFn = oldMetaFn, oldDownloadFn })

			r := httptest.NewRequest(http.MethodGet, "/api/videos/"+testID, nil)
			w := httptest.NewRecorder()
			newMux(store).ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
			var resp struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				Chapters    []struct {
					Title string `json:"title"`
				} `json:"chapters"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Title != "cached" || resp.Description != tc.wantDescription {
				t.Fatalf("metadata = title %q description %q, want title cached description %q", resp.Title, resp.Description, tc.wantDescription)
			}
			if len(resp.Chapters) != len(tc.wantTitles) {
				t.Fatalf("chapters = %+v, want titles %v", resp.Chapters, tc.wantTitles)
			}
			for i, title := range tc.wantTitles {
				if resp.Chapters[i].Title != title {
					t.Errorf("chapter %d title = %q, want %q", i, resp.Chapters[i].Title, title)
				}
			}
		})
	}
}
