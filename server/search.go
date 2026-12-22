package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Queries may contain any printable text (incl. non-Latin), but no control chars; max 120.
var searchQueryRe = regexp.MustCompile(`^[^\x00-\x1F\x7F]{1,120}$`)

var searchFn = runSearch // swapped in tests

const searchTTL = 30 * time.Minute

type searchEntry struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Channel   string  `json:"channel"`
	Duration  float64 `json:"duration"`
	ViewCount int64   `json:"viewCount"`
	Thumbnail string  `json:"thumbnail"`
}

// runSearch must only ever be called with a validated query. Args array, never a shell.
func runSearch(q string) ([]searchEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp",
		"--flat-playlist", "-J", "--no-warnings",
		"ytsearch15:"+q,
	)
	out, err := cmd.Output()
	if err != nil {
		msg := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("yt-dlp search failed: %s", msg)
	}
	var o struct {
		Entries []struct {
			ID        string  `json:"id"`
			Title     string  `json:"title"`
			Channel   string  `json:"channel"`
			Duration  float64 `json:"duration"`
			ViewCount int64   `json:"view_count"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(out, &o); err != nil {
		return nil, fmt.Errorf("parse search output: %w", err)
	}
	var res []searchEntry
	for _, e := range o.Entries {
		if !validVideoID(e.ID) {
			continue
		}
		res = append(res, searchEntry{
			ID: e.ID, Title: e.Title, Channel: e.Channel, Duration: e.Duration, ViewCount: e.ViewCount,
			Thumbnail: "https://i.ytimg.com/vi/" + e.ID + "/mqdefault.jpg",
		})
	}
	return res, nil
}

// searchVideos returns fresh cached results or runs one search (double-checked under the shared mutex).
func searchVideos(store *Store, q string) ([]searchEntry, error) {
	if results, ok := store.cachedSearch(q, searchTTL); ok {
		return results, nil
	}
	ytdlpMu.Lock()
	defer ytdlpMu.Unlock()
	if results, ok := store.cachedSearch(q, searchTTL); ok {
		return results, nil
	}
	results, err := searchFn(q)
	if err != nil {
		return nil, err
	}
	filtered := results[:0]
	for _, e := range results {
		if validVideoID(e.ID) {
			filtered = append(filtered, e)
		}
	}
	results = filtered
	if len(results) > 0 {
		if err := store.putSearch(q, results, time.Now()); err != nil {
			return nil, err
		}
	}
	return results, nil
}
