package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
)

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
	Stream     streamResp `json:"stream"`
}

func handleVideo(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		info, path, err := ensureVideo(store, id)
		if err != nil {
			log.Printf("fetch %s: %v", id, err)
			httpErr(w, http.StatusBadGateway, "could not fetch video; try Retry")
			return
		}
		f := info.streamFormat()
		size := int64(0)
		if fi, err := statFile(path); err == nil {
			size = fi
		}
		resp := videoResp{
			ID: id, Title: info.Title, Channel: info.Channel, Thumbnail: info.Thumbnail,
			UploadDate: info.UploadDate, Duration: info.Duration, ViewCount: info.ViewCount,
			Stream: streamResp{Ext: f.Ext, Height: f.Height, Width: f.Width, Vcodec: f.Vcodec, Acodec: f.Acodec, Size: size},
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
		_, path, err := ensureVideo(store, id)
		if err != nil {
			log.Printf("fetch %s: %v", id, err)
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
