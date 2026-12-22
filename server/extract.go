package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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
	FormatID string  `json:"format_id"`
	Ext      string  `json:"ext"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Vcodec   string  `json:"vcodec"`
	Acodec   string  `json:"acodec"`
	TBR      float64 `json:"tbr"`
}

// ytInfo mirrors the fields we use from yt-dlp's info JSON.
type ytInfo struct {
	ID               string     `json:"id"`
	Title            string     `json:"title"`
	Channel          string     `json:"channel"`
	ChannelID        string     `json:"channel_id"`
	Thumbnail        string     `json:"thumbnail"`
	ViewCount        int64      `json:"view_count"`
	UploadDate       string     `json:"upload_date"`
	Duration         float64    `json:"duration"`
	FormatID         string     `json:"format_id"`
	Ext              string     `json:"ext"`
	Width            int        `json:"width"`
	Height           int        `json:"height"`
	Vcodec           string     `json:"vcodec"`
	Acodec           string     `json:"acodec"`
	RequestedFormats []ytFormat `json:"requested_formats"`
}

// streamFormat describes the muxed video actually on disk: the video entry of the
// requested pair plus the audio entry's codec (or the single combined format's fields).
func (i *ytInfo) streamFormat() ytFormat {
	out := ytFormat{FormatID: i.FormatID, Ext: i.Ext, Height: i.Height, Width: i.Width, Vcodec: i.Vcodec, Acodec: i.Acodec}
	var video, audio *ytFormat
	for k := range i.RequestedFormats {
		f := &i.RequestedFormats[k]
		if video == nil && f.Vcodec != "" && f.Vcodec != "none" {
			video = f
		}
		if audio == nil && f.Acodec != "" && f.Acodec != "none" {
			audio = f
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

// ytFetch downloads the best H.264<=360p + AAC pair, lossless-merged by yt-dlp (needs ffmpeg).
// Web client no longer serves combined a+v streams (see NOTES.md). Must only get a validated ID.
func ytFetch(id string) (ytInfo, string, error) {
	var info ytInfo
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp",
		"--no-playlist", "--no-warnings",
		"-f", "bv*[ext=mp4][vcodec^=avc1][height<=360]+ba[ext=m4a]/b[ext=mp4]/b",
		"--merge-output-format", "mp4",
		"--write-info-json",
		"-o", "%(id)s.%(ext)s",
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
	infoPath := filepath.Join(videosDir, id+".info.json")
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
	filePath := filepath.Join(videosDir, id+".mp4")
	if fi, err := os.Stat(filePath); err != nil || fi.Size() == 0 {
		return info, "", fmt.Errorf("yt-dlp produced no media file")
	}
	return info, filePath, nil
}

// cleanupPartials removes leftover per-format fragments (ID.fNNN.*) from failed runs.
func cleanupPartials(id string) {
	entries, err := os.ReadDir(videosDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), id+".f") {
			os.Remove(filepath.Join(videosDir, e.Name()))
		}
	}
}

// ensureVideo returns (info, filePath); downloads once (double-checked under the mutex) when the file is absent.
func ensureVideo(store *Store, id string) (ytInfo, string, error) {
	if info, path, ok := store.cachedVideo(id); ok && fileExists(path) {
		return info, path, nil
	}
	ytdlpMu.Lock()
	defer ytdlpMu.Unlock()
	if info, path, ok := store.cachedVideo(id); ok && fileExists(path) {
		return info, path, nil
	}
	info, path, err := downloadFn(id)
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
	if err := store.putVideo(id, meta, path); err != nil {
		return info, path, err
	}
	evictLRU()
	return info, path, nil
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
