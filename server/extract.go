package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// One yt-dlp extraction at a time; the rest queue on this mutex.
var (
	extractMu sync.Mutex
	extractFn = runYtdlp // swapped in tests
)

type ytFormat struct {
	FormatID string  `json:"format_id"`
	Ext      string  `json:"ext"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Vcodec   string  `json:"vcodec"`
	Acodec   string  `json:"acodec"`
	TBR      float64 `json:"tbr"`
	URL      string  `json:"url"`
	Expire   int64   `json:"expire"`
}

type ytInfo struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Channel    string     `json:"channel"`
	ChannelID  string     `json:"channel_id"`
	Thumbnail  string     `json:"thumbnail"`
	ViewCount  int64      `json:"view_count"`
	UploadDate string     `json:"upload_date"`
	Duration   float64    `json:"duration"`
	Expires    int64      `json:"expires"`
	Formats    []ytFormat `json:"formats"`
}

const fallbackCacheTTL = 4 * time.Hour

// runYtdlp must only ever be called with a validated ID. Args array, never a shell.
func runYtdlp(id string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp",
		"-J", "--no-playlist", "--no-warnings",
		// Web client stopped serving combined a+v streams; the android client still has itag 18 (360p mp4).
		"-f", "18/b[ext=mp4][vcodec!=none][acodec!=none]/b",
		"--extractor-args", "youtube:player_client=android",
		"https://www.youtube.com/watch?v="+id,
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
		return nil, fmt.Errorf("yt-dlp failed: %s", msg)
	}
	return out, nil
}

// cacheExpiry caches until shortly before the earliest stream URL expire; 4h when unknown.
func cacheExpiry(info *ytInfo, fetched time.Time) int64 {
	best := info.Expires
	for _, f := range info.Formats {
		if f.Expire > 0 && (best == 0 || f.Expire < best) {
			best = f.Expire
		}
	}
	if best == 0 {
		return fetched.Add(fallbackCacheTTL).Unix()
	}
	return best - 60
}

// videoFor returns fresh cached metadata or extracts once (double-checked under the mutex).
func videoFor(store *Store, id string) (*ytInfo, error) {
	if info := store.cachedVideo(id); info != nil {
		return info, nil
	}
	extractMu.Lock()
	defer extractMu.Unlock()
	if info := store.cachedVideo(id); info != nil {
		return info, nil
	}
	raw, err := extractFn(id)
	if err != nil {
		return nil, err
	}
	var info ytInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("parse yt-dlp output: %w", err)
	}
	if info.ID == "" {
		info.ID = id
	}
	if info.ID != id {
		return nil, fmt.Errorf("unexpected video id %q", info.ID)
	}
	fetched := time.Now()
	meta, err := json.Marshal(&info)
	if err != nil {
		return nil, err
	}
	if err := store.putVideo(id, meta, fetched.Unix(), cacheExpiry(&info, fetched)); err != nil {
		return nil, err
	}
	return &info, nil
}
