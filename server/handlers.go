package main

import (
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// qualityFrom parses ?quality=360|720|1080 (default 360).
func qualityFrom(r *http.Request) (int, bool) {
	s := r.URL.Query().Get("quality")
	if s == "" {
		return 360, true
	}
	switch s {
	case "360", "720", "1080":
		q, _ := strconv.Atoi(s)
		return q, true
	}
	return 0, false
}

type streamResp struct {
	Ext    string `json:"ext"`
	Height int    `json:"height"`
	Width  int    `json:"width"`
	Vcodec string `json:"vcodec"`
	Acodec string `json:"acodec"`
	Size   int64  `json:"size"`
}

type videoResp struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Channel    string     `json:"channel"`
	Thumbnail  string     `json:"thumbnail"`
	UploadDate string     `json:"uploadDate"`
	Duration   float64    `json:"duration"`
	ViewCount  int64      `json:"viewCount"`
	Resume     float64    `json:"resume"`
	Stream     streamResp `json:"stream"`
	Qualities  []int      `json:"qualities"`
	HLS        string     `json:"hls,omitempty"`
	ChannelID  string     `json:"channelId,omitempty"`
	Subscribed bool       `json:"subscribed,omitempty"`
}

func handleVideo(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		quality, okQ := qualityFrom(r)
		if !okQ {
			httpErr(w, http.StatusBadRequest, "invalid quality")
			return
		}
		var info ytInfo
		var path string
		manifest := ""
		if hInfo, hManifest, err := ensureHls(store, id); err == nil {
			info, manifest = hInfo, hManifest
		}
		if manifest == "" {
			// Streaming unavailable: whole-file mp4 mode (download once, Range-serve).
			var err error
			info, path, err = ensureVideo(store, id, quality)
			if err != nil {
				log.Printf("fetch %s q%d: %v", id, quality, err)
				httpErr(w, http.StatusBadGateway, "could not fetch video; try Retry")
				return
			}
		}
		f := info.streamFormat(quality)
		size := int64(0)
		if path != "" {
			if fi, err := statFile(path); err == nil {
				size = fi
			}
		}
		resume, _ := store.historyPos(id)
		resp := videoResp{
			ID: id, Title: info.Title, Channel: info.Channel, Thumbnail: info.Thumbnail,
			UploadDate: info.UploadDate, Duration: info.Duration, ViewCount: info.ViewCount, Resume: resume,
			Stream:    streamResp{Ext: f.Ext, Height: f.Height, Width: f.Width, Vcodec: f.Vcodec, Acodec: f.Acodec, Size: size},
			Qualities: availableQualities(info),
		}
		if manifest != "" {
			resp.HLS = "/api/hls/" + id
		}
		if validChannelID(info.ChannelID) {
			resp.ChannelID = info.ChannelID
			resp.Subscribed = store.isSubscribed(info.ChannelID)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}

// handleStream serves the muxed file; ServeFile handles Range, 206, 416, Content-Length itself.
func handleStream(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		quality, okQ := qualityFrom(r)
		if !okQ {
			httpErr(w, http.StatusBadRequest, "invalid quality")
			return
		}
		_, path, err := ensureVideo(store, id, quality)
		if err != nil {
			log.Printf("fetch %s q%d: %v", id, quality, err)
			httpErr(w, http.StatusBadGateway, "could not fetch video; try Retry")
			return
		}
		http.ServeFile(w, r, path)
	}
}

func handleSearch(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if !searchQueryRe.MatchString(q) {
			httpErr(w, http.StatusBadRequest, "invalid query")
			return
		}
		results, err := searchVideos(store, q)
		if err != nil {
			log.Printf("search %q: %v", q, err)
			httpErr(w, http.StatusBadGateway, "search failed; try Retry")
			return
		}
		if results == nil {
			results = []searchEntry{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	}
}

func handleRecent(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		videos := store.recentVideos(20)
		if videos == nil {
			videos = []searchEntry{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"videos": videos})
	}
}

// PUT /api/history {"id": "...", "position": 123.4}
func handleHistoryPut(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			ID       string   `json:"id"`
			Position *float64 `json:"position"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 512)
		if json.NewDecoder(r.Body).Decode(&p) != nil || p.Position == nil {
			httpErr(w, http.StatusBadRequest, "bad request body")
			return
		}
		if !validVideoID(p.ID) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		pos := *p.Position
		if math.IsNaN(pos) || math.IsInf(pos, 0) || pos < 0 || pos > 86400*10 {
			httpErr(w, http.StatusBadRequest, "invalid position")
			return
		}
		at := store.clock()
		if err := store.putHistory(p.ID, pos, at); err != nil {
			log.Printf("history %s: %v", p.ID, err)
			httpErr(w, http.StatusInternalServerError, "could not save progress")
			return
		}
		duration := 0.0
		if info, ok := store.videoMeta(p.ID); ok {
			duration = info.Duration
		}
		if err := store.recordWatch(p.ID, pos, duration, at); err != nil {
			log.Printf("watch %s: %v", p.ID, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// watchGroup is one day of watching, newest day first.
type watchGroup struct {
	Label  string       `json:"label"`
	Events []watchEvent `json:"events"`
}

// groupWatchEvents buckets the events from watchEvents (ordered by session start, newest first) by
// local day, keeping the order they came in. Consecutive events sharing a label share a group, so a
// list in order yields one group per day and no empty groups.
func groupWatchEvents(events []watchEvent, now time.Time) []watchGroup {
	today := now.Local()
	// Noon, not now's own clock time: a DST transition can swallow the small hours, and
	// AddDate would then roll back two days and mislabel yesterday's watching with a date.
	yesterday := time.Date(today.Year(), today.Month(), today.Day()-1, 12, 0, 0, 0, today.Location())
	var groups []watchGroup
	for _, e := range events {
		at := time.Unix(e.StartedAt, 0).Local()
		label := at.Format("2 January 2006")
		switch {
		case at.Year() == today.Year() && at.YearDay() == today.YearDay():
			label = "Today"
		case at.Year() == yesterday.Year() && at.YearDay() == yesterday.YearDay():
			label = "Yesterday"
		}
		if n := len(groups); n > 0 && groups[n-1].Label == label {
			groups[n-1].Events = append(groups[n-1].Events, e)
			continue
		}
		groups = append(groups, watchGroup{Label: label, Events: []watchEvent{e}})
	}
	return groups
}

func handleHistoryGet(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		videos := store.continueWatching(12)
		if videos == nil {
			videos = []historyEntry{}
		}
		events := store.watchEvents(50)
		if events == nil {
			events = []watchEvent{}
		}
		groups := groupWatchEvents(events, store.clock())
		if groups == nil {
			groups = []watchGroup{}
		}
		fromYT := store.ytItems("yt_history", 50)
		if fromYT == nil {
			fromYT = []ytItem{}
		}
		state, _, _, _ := store.accountStateRow()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"videos":      videos,
			"events":      events,
			"groups":      groups,
			"fromYouTube": fromYT,
			"state":       string(state),
		})
	}
}

// DELETE /api/history/{videoID} and DELETE /api/history: the sessions and the resume row are the
// same piece of history, so they go together.
func handleHistoryDelete(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var err error
		if id := r.PathValue("videoID"); id != "" {
			if !validVideoID(id) {
				httpErr(w, http.StatusBadRequest, "invalid video id")
				return
			}
			err = errors.Join(store.deleteHistory(id), store.deleteWatchEvents(id))
		} else {
			err = errors.Join(store.clearHistory(), store.clearWatchEvents())
		}
		if err != nil {
			log.Printf("history delete: %v", err)
			httpErr(w, http.StatusInternalServerError, "could not clear history")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
