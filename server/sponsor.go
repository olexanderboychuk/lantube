package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"time"
)

// sbBaseURL is a var so tests can point it at a fake SponsorBlock API.
var sbBaseURL = "https://sponsor.ajay.app"

const segTTL = time.Hour

// whitelisted categories; anything else from the API (dealings, exclusions, sr, …) is dropped.
var sbCategories = map[string]bool{
	"sponsor": true, "selfPromo": true, "interaction": true, "intro": true,
	"outro": true, "preview": true, "musicOfftopic": true, "filler": true,
}

type segment struct {
	Category string  `json:"category"`
	Start    float64 `json:"start"`
	End      float64 `json:"end"`
}

// sponsorSegments returns cached-or-fetched segments for id. SponsorBlock's prefix
// search sends only the first 4 hex chars of sha256(videoID); the exact ID is
// filtered here so a colliding prefix cannot leak another video's segments.
func sponsorSegments(store *Store, id string, now time.Time) ([]segment, error) {
	if segs, ok := store.cachedSegments(id, segTTL, now); ok {
		return segs, nil
	}
	sum := sha256.Sum256([]byte(id))
	prefix := hex.EncodeToString(sum[:])[:4]
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(sbBaseURL + "/api/skipSegments/" + prefix)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		// video has no segments; cache the empty answer too
		if err := store.putSegments(id, []segment{}, now); err != nil {
			return nil, err
		}
		return []segment{}, nil
	default:
		return nil, fmt.Errorf("sponsorblock API: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	// wire format: segments are [start, end] arrays
	var buckets []struct {
		VideoID  string `json:"videoID"`
		Segments []struct {
			Category string     `json:"category"`
			Segment  [2]float64 `json:"segment"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(body, &buckets); err != nil {
		return nil, err
	}
	out := []segment{}
	for _, b := range buckets {
		if b.VideoID != id {
			continue
		}
		for _, s := range b.Segments {
			if sbCategories[s.Category] && s.Segment[0] >= 0 && s.Segment[1] > s.Segment[0] {
				out = append(out, segment{Category: s.Category, Start: s.Segment[0], End: s.Segment[1]})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	if err := store.putSegments(id, out, now); err != nil {
		return nil, err
	}
	return out, nil
}

func handleSegments(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		segs, err := sponsorSegments(store, id, time.Now())
		if err != nil {
			// client falls back to plain playback; the segment bar just stays empty
			log.Printf("sponsorblock %s: %v", id, err)
			httpErr(w, http.StatusBadGateway, "sponsorblock unavailable")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"segments": segs})
	}
}
