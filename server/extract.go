package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// One yt-dlp job at a time (downloads AND searches); the rest queue on this mutex.
var (
	ytdlpMu       sync.Mutex
	downloadFn          = ytFetch // swapped in tests
	videosDir           = "videos"
	cacheMaxBytes int64 = 1500 << 20
)

type ytFormat struct {
	FormatID    string            `json:"format_id"`
	Ext         string            `json:"ext"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	Vcodec      string            `json:"vcodec"`
	Acodec      string            `json:"acodec"`
	TBR         float64           `json:"tbr"`
	Protocol    string            `json:"protocol"`
	ManifestURL string            `json:"manifest_url"`
	HTTPHeaders map[string]string `json:"http_headers"`
}

type ytChapter struct {
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
	Title     string  `json:"title"`
}

type ytChapters []ytChapter

// UnmarshalJSON keeps a bad chapter list from invalidating the rest of a cached video row.
func (c *ytChapters) UnmarshalJSON(data []byte) error {
	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		*c = nil
		return nil
	}
	out := make(ytChapters, 0, len(entries))
	for _, entry := range entries {
		var raw struct {
			StartTime *float64 `json:"start_time"`
			EndTime   *float64 `json:"end_time"`
			Title     string   `json:"title"`
		}
		if err := json.Unmarshal(entry, &raw); err != nil || raw.StartTime == nil || raw.EndTime == nil || *raw.StartTime < 0 || *raw.EndTime < *raw.StartTime {
			continue
		}
		out = append(out, ytChapter{StartTime: *raw.StartTime, EndTime: *raw.EndTime, Title: raw.Title})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartTime < out[j].StartTime })
	*c = out
	return nil
}

// ytInfo mirrors the fields we use from yt-dlp's info JSON.
type ytInfo struct {
	ID                string          `json:"id"`
	Title             string          `json:"title"`
	Channel           string          `json:"channel"`
	ChannelID         string          `json:"channel_id"`
	Thumbnail         string          `json:"thumbnail"`
	ViewCount         int64           `json:"view_count"`
	UploadDate        string          `json:"upload_date"`
	Duration          float64         `json:"duration"`
	Description       string          `json:"description"`
	Chapters          ytChapters      `json:"chapters"`
	Subtitles         ytCaptionTracks `json:"subtitles,omitempty"`
	AutomaticCaptions ytCaptionTracks `json:"automatic_captions,omitempty"`
	FormatID          string          `json:"format_id"`
	Ext               string          `json:"ext"`
	Width             int             `json:"width"`
	Height            int             `json:"height"`
	Vcodec            string          `json:"vcodec"`
	Acodec            string          `json:"acodec"`
	RequestedFormats  []ytFormat      `json:"requested_formats"`
	Formats           []ytFormat      `json:"formats"` // the full ladder, for availableQualities
}

// formatExpr picks the yt-dlp selector for a quality tier. 720 stays H.264 (plays
// on every phone); 1080 prefers H.264, falls back to AV1 (iOS 16+/Android; VP9 is
// excluded because iPhone cannot play it in any container).
func formatExpr(quality int) string {
	switch quality {
	case 720:
		return "bv*[vcodec^=avc1][ext=mp4][height<=720]+ba[ext=m4a]/b[ext=mp4][vcodec^=avc1][height<=720]"
	case 1080:
		return "bv*[vcodec^=avc1][ext=mp4][height<=1080]+ba[ext=m4a]/bv*[vcodec^=av01][height<=1080]+ba[ext=m4a]/b[ext=mp4][vcodec^=avc1][height<=1080]"
	default:
		return "bv*[ext=mp4][vcodec^=avc1][height<=360]+ba[ext=m4a]/b[ext=mp4]/b"
	}
}

// availableQualities lists tiers this video can plausibly serve (mirrors formatExpr).
// Videos cached before Formats existed advertise all tiers; the fetch itself decides.
func availableQualities(info ytInfo) []int {
	if len(info.Formats) == 0 {
		return []int{360, 720, 1080}
	}
	hasM4A, h720, h1080 := false, false, false
	for _, f := range info.Formats {
		if strings.HasPrefix(f.Acodec, "mp4a") { // HLS audio variants carry ext=mp4
			hasM4A = true
		}
		if f.Height >= 720 && strings.HasPrefix(f.Vcodec, "avc1") && f.Ext == "mp4" {
			h720 = true
		}
		if f.Height >= 1080 && (strings.HasPrefix(f.Vcodec, "avc1") && f.Ext == "mp4" || strings.HasPrefix(f.Vcodec, "av01")) {
			h1080 = true
		}
	}
	out := []int{360}
	if h720 && hasM4A {
		out = append(out, 720)
	}
	if h1080 && hasM4A {
		out = append(out, 1080)
	}
	return out
}

// streamFormat describes the muxed file served for a quality tier: the ladder's
// video entry for that height (H.264 preferred, AV1 fallback) plus its m4a audio.
// Rows cached without the ladder fall back to the extraction's own fields.
func (i *ytInfo) streamFormat(quality int) ytFormat {
	out := ytFormat{FormatID: i.FormatID, Ext: i.Ext, Height: i.Height, Width: i.Width, Vcodec: i.Vcodec, Acodec: i.Acodec}
	var video, audio *ytFormat
	for k := range i.Formats {
		f := &i.Formats[k]
		if video == nil && f.Height == quality && strings.HasPrefix(f.Vcodec, "avc1") {
			video = f
		}
		if audio == nil && strings.HasPrefix(f.Acodec, "mp4a") {
			audio = f
		}
	}
	if video == nil {
		var best, smallest *ytFormat
		for k := range i.Formats {
			f := &i.Formats[k]
			if f.Vcodec == "" || f.Vcodec == "none" || f.Height == 0 {
				continue
			}
			if smallest == nil || f.Height < smallest.Height {
				smallest = f
			}
			if f.Height <= quality && (best == nil || f.Height > best.Height) {
				best = f
			}
		}
		if best != nil {
			video = best
		} else if smallest != nil {
			video = smallest
		}
	}
	if video == nil && audio == nil {
		// rows cached before the ladder existed: describe from the extraction itself
		for k := range i.RequestedFormats {
			f := &i.RequestedFormats[k]
			if video == nil && f.Vcodec != "" && f.Vcodec != "none" {
				video = f
			}
			if audio == nil && f.Acodec != "" && f.Acodec != "none" {
				audio = f
			}
		}
	}
	if video != nil {
		out = *video
	}
	if audio != nil {
		out.Acodec = audio.Acodec
		if out.Ext == "" {
			out.Ext = audio.Ext
		}
	}
	return out
}

// ytFetch downloads the requested quality tier, lossless-merged by yt-dlp (needs ffmpeg).
// Must only get a validated ID.
func ytFetch(id string, quality int) (ytInfo, string, error) {
	var info ytInfo
	qSuffix := ""
	if quality != 360 {
		qSuffix = "." + strconv.Itoa(quality)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp",
		"--no-playlist", "--no-warnings",
		"-f", formatExpr(quality),
		"--merge-output-format", "mp4",
		"--write-info-json",
		"-o", "%(id)s"+qSuffix+".%(ext)s",
		"https://www.youtube.com/watch?v="+id,
	)
	cmd.Dir = videosDir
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
		cleanupPartials(id)
		return info, "", fmt.Errorf("yt-dlp failed: %s", msg)
	}
	cleanupPartials(id)
	_ = out
	infoPath := filepath.Join(videosDir, id+qSuffix+".info.json")
	defer os.Remove(infoPath)
	meta, err := os.ReadFile(infoPath)
	if err != nil {
		return info, "", fmt.Errorf("read info json: %w", err)
	}
	if err := json.Unmarshal(meta, &info); err != nil {
		return info, "", fmt.Errorf("parse yt-dlp output: %w", err)
	}
	if info.ID == "" {
		info.ID = id
	}
	filePath := filepath.Join(videosDir, id+qSuffix+".mp4")
	if fi, err := os.Stat(filePath); err != nil || fi.Size() == 0 {
		return info, "", fmt.Errorf("yt-dlp produced no media file")
	}
	return info, filePath, nil
}

var fragmentReCache = map[string]*regexp.Regexp{}

// cleanupPartials removes leftover per-format fragments (ID.fNNN.* and ID.720.fNNN.*)
// from failed runs.
func cleanupPartials(id string) {
	re := fragmentReCache[id]
	if re == nil {
		re = regexp.MustCompile(`^` + regexp.QuoteMeta(id) + `(\.\d+)?\.f\d+\.`)
		fragmentReCache[id] = re
	}
	entries, err := os.ReadDir(videosDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && re.MatchString(e.Name()) {
			os.Remove(filepath.Join(videosDir, e.Name()))
		}
	}
}

// ensureVideo returns (info, filePath) for a quality tier; downloads once
// (double-checked under the mutex) when that tier's file is absent. 360p files live
// in videos.file_path; HD tiers in video_files.
func ensureVideo(store *Store, id string, quality int) (ytInfo, string, error) {
	if quality == 360 {
		if info, path, ok := store.cachedVideo(id); ok && fileExists(path) {
			return info, path, nil
		}
	} else if path, ok := store.cachedFile(id, quality); ok && fileExists(path) {
		if info, ok := store.videoMeta(id); ok {
			return info, path, nil
		}
	}
	ytdlpMu.Lock()
	defer ytdlpMu.Unlock()
	if quality == 360 {
		if info, path, ok := store.cachedVideo(id); ok && fileExists(path) {
			return info, path, nil
		}
	} else if path, ok := store.cachedFile(id, quality); ok && fileExists(path) {
		if info, ok := store.videoMeta(id); ok {
			return info, path, nil
		}
	}
	info, path, err := downloadFn(id, quality)
	if err != nil {
		return info, "", err
	}
	if info.ID != id {
		return info, "", fmt.Errorf("unexpected video id %q", info.ID)
	}
	meta, err := json.Marshal(&info)
	if err != nil {
		return info, path, err
	}
	if quality == 360 {
		if err := store.putVideo(id, meta, path); err != nil {
			return info, path, err
		}
	} else if !qualityOffered(availableQualities(info), quality) {
		// The ladder tops out below the request (yt-dlp fell back to the best tier).
		// No "HD" row is recorded; the fresh meta stops the UI advertising that tier.
		_, cached360, had := store.cachedVideo(id)
		if had && fileExists(cached360) && cached360 != path {
			os.Remove(path) // redundant fallback download; keep the existing 360 file
			path = cached360
		} else if had && cached360 != "" && cached360 != path {
			os.Remove(cached360) // adopt the fresh download as the 360 file
		}
		if err := store.putVideo(id, meta, path); err != nil {
			return info, path, err
		}
	} else {
		if _, ok := store.videoMeta(id); !ok {
			// metadata anchor row so quality switches never re-fetch metadata
			if err := store.putVideo(id, meta, ""); err != nil {
				return info, path, err
			}
		} else if err := store.updateMeta(id, meta); err != nil {
			return info, path, err
		}
		if err := store.putFile(id, quality, path); err != nil {
			return info, path, err
		}
	}
	evictLRU()
	return info, path, nil
}

func qualityOffered(qualities []int, q int) bool {
	for _, v := range qualities {
		if v == q {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Size() > 0
}

// evictLRU drops oldest video files until the directory is under cacheMaxBytes.
func evictLRU() {
	entries, err := os.ReadDir(videosDir)
	if err != nil {
		return
	}
	type file struct {
		path string
		size int64
		mod  time.Time
	}
	var files []file
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{filepath.Join(videosDir, e.Name()), fi.Size(), fi.ModTime()})
		total += fi.Size()
	}
	if total <= cacheMaxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files {
		if total <= cacheMaxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}
