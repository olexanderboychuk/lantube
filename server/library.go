package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const feedTTL = 30 * time.Minute
const watchLaterName = "Watch later"

// handleSubs: GET list, POST add (url/@handle/UC id), DELETE remove.
func handleSubs(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			subs := store.listSubs()
			if subs == nil {
				subs = []subEntry{}
			}
			writeJSON(w, map[string]any{"channels": subs})
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 2048)
			var body struct {
				URL string `json:"url"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				httpErr(w, http.StatusBadRequest, "expected {url}")
				return
			}
			target, err := parseChannelInput(body.URL)
			if err != nil {
				httpErr(w, http.StatusBadRequest, err.Error())
				return
			}
			id, title := target.id, ""
			if id == "" {
				var err error
				id, title, err = resolveChannel(target.url)
				if err != nil {
					log.Printf("channel resolve %q: %v", target.url, err)
					httpErr(w, http.StatusBadGateway, "could not resolve that channel; try a /channel/… link or UC… id")
					return
				}
			}
			if err := store.upsertChannel(id, title, time.Now()); err != nil {
				httpErr(w, 500, "store error")
				return
			}
			if err := store.subscribe(id, time.Now()); err != nil {
				httpErr(w, 500, "store error")
				return
			}
			if terr, _, ok := store.channelRow(id); !ok || terr == "" {
				if err := refreshChannel(store, id); err != nil {
					log.Printf("channel refresh %s: %v", id, err)
				}
			}
			name, _, _ := store.channelRow(id)
			writeJSON(w, map[string]any{"channel": map[string]any{"id": id, "title": name}})
		case http.MethodDelete:
			id := r.PathValue("id")
			if !validChannelID(id) {
				httpErr(w, http.StatusBadRequest, "invalid channel id")
				return
			}
			if err := store.unsubscribe(id); err != nil {
				httpErr(w, 500, "store error")
				return
			}
			writeJSON(w, map[string]any{"ok": true})
		default:
			httpErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// handleChannel: channel page — cached videos, refreshed when stale (>30 min).
func handleChannel(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validChannelID(id) {
			httpErr(w, http.StatusBadRequest, "invalid channel id")
			return
		}
		title, refreshedAt, known := store.channelRow(id)
		if !known || time.Since(time.Unix(refreshedAt, 0)) > feedTTL {
			if err := refreshChannel(store, id); err != nil {
				log.Printf("channel refresh %s: %v", id, err)
				if !known {
					httpErr(w, http.StatusBadGateway, "could not load that channel; try Retry")
					return
				}
			}
			title, _, known = store.channelRow(id)
		}
		videos := store.channelVideoList(id, 30)
		if videos == nil {
			videos = []channelVideo{}
		}
		if title == "" {
			title = id
		}
		writeJSON(w, map[string]any{
			"id": id, "title": title, "videos": videos,
			"subscribed": store.isSubscribed(id),
		})
	}
}

// handleFeed: merged subscription feed; ?refresh=1 refreshes up to 6 stale channels.
func handleFeed(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("refresh") == "1" {
			stale := store.staleSubs(feedTTL, time.Now())
			for i, id := range stale {
				if i >= 6 {
					break // one request must not fan out to the whole subscription list
				}
				if err := refreshChannel(store, id); err != nil {
					log.Printf("feed refresh %s: %v", id, err)
				}
			}
		}
		videos := store.feed(60)
		if videos == nil {
			videos = []feedEntry{}
		}
		writeJSON(w, map[string]any{"videos": videos, "refreshedAt": time.Now().Unix()})
	}
}

// handlePlaylists manages local lists and the existing save-to-Watch-later flow.
func handlePlaylists(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if _, err := store.ensurePlaylist(watchLaterName, time.Now()); err != nil {
				httpErr(w, 500, "store error")
				return
			}
			playlists := store.listPlaylists()
			if playlists == nil {
				playlists = []playlistEntry{}
			}
			writeJSON(w, map[string]any{"playlists": playlists})
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			var body struct {
				PlaylistID int64   `json:"playlist_id"`
				VideoID    string  `json:"video_id"`
				Name       string  `json:"name"`
				Title      string  `json:"title"`
				Thumbnail  string  `json:"thumbnail"`
				Channel    string  `json:"channel"`
				Duration   float64 `json:"duration"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				httpErr(w, http.StatusBadRequest, "invalid playlist request")
				return
			}
			if body.PlaylistID != 0 {
				if body.PlaylistID < 0 || !validVideoID(body.VideoID) {
					httpErr(w, http.StatusBadRequest, "invalid playlist or video id")
					return
				}
				it := playlistItem{
					ID: body.VideoID, Title: clampStr(body.Title, 200), Thumbnail: clampURL(body.Thumbnail),
					Channel: clampStr(body.Channel, 100), Duration: body.Duration,
				}
				if it.Title == "" {
					it.Title = body.VideoID
				}
				if err := store.addLocalPlaylistItem(body.PlaylistID, it, time.Now()); err != nil {
					playlistError(w, err)
					return
				}
				writeJSON(w, map[string]any{"ok": true, "playlist": body.PlaylistID})
				return
			}
			if body.VideoID == "" {
				name, err := normalizePlaylistName(body.Name)
				if err != nil {
					playlistError(w, err)
					return
				}
				pid, err := store.createLocalPlaylist(name, time.Now())
				if err != nil {
					playlistError(w, err)
					return
				}
				writeJSON(w, map[string]any{"ok": true, "playlist": pid})
				return
			}
			if !validVideoID(body.VideoID) {
				httpErr(w, http.StatusBadRequest, "invalid video id")
				return
			}
			name := strings.TrimSpace(body.Name)
			if name == "" {
				name = watchLaterName
			}
			if len(name) > 60 {
				name = name[:60]
			}
			pid, err := store.ensurePlaylist(name, time.Now())
			if err != nil {
				httpErr(w, 500, "store error")
				return
			}
			it := playlistItem{
				ID: body.VideoID, Title: clampStr(body.Title, 200), Thumbnail: clampURL(body.Thumbnail),
				Channel: clampStr(body.Channel, 100), Duration: body.Duration,
			}
			if it.Title == "" {
				it.Title = body.VideoID
			}
			// Keep the legacy name-based save idempotent; ownership is checked by addLocalPlaylistItem.
			if err := store.addLocalPlaylistItem(pid, it, time.Now()); err != nil && !errors.Is(err, errPlaylistItemExists) {
				playlistError(w, err)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "playlist": pid})
		case http.MethodPatch:
			pid, err := strconv.ParseInt(r.PathValue("pid"), 10, 64)
			if err != nil || pid <= 0 {
				httpErr(w, http.StatusBadRequest, "invalid playlist id")
				return
			}
			// A reorder contains every video ID, so allow the same bounded payload as library import.
			r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
			var body struct {
				Name     *string   `json:"name"`
				VideoIDs *[]string `json:"video_ids"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || (body.Name == nil) == (body.VideoIDs == nil) {
				httpErr(w, http.StatusBadRequest, "expected name or video_ids")
				return
			}
			if body.Name != nil {
				name, err := normalizePlaylistName(*body.Name)
				if err != nil {
					playlistError(w, err)
					return
				}
				err = store.renameLocalPlaylist(pid, name)
				if err != nil {
					playlistError(w, err)
					return
				}
			} else if err := store.reorderLocalPlaylist(pid, *body.VideoIDs); err != nil {
				playlistError(w, err)
				return
			}
			writeJSON(w, map[string]any{"ok": true})
		case http.MethodDelete:
			pid, err := strconv.ParseInt(r.PathValue("pid"), 10, 64)
			if err != nil || pid <= 0 {
				httpErr(w, http.StatusBadRequest, "invalid playlist id")
				return
			}
			videoID := r.PathValue("videoID")
			if videoID != "" {
				if !validVideoID(videoID) {
					httpErr(w, http.StatusBadRequest, "invalid video id")
					return
				}
				err = store.removeLocalPlaylistItem(pid, videoID)
			} else {
				err = store.deleteLocalPlaylist(pid)
			}
			if err != nil {
				playlistError(w, err)
				return
			}
			writeJSON(w, map[string]any{"ok": true})
		default:
			httpErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

func playlistError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPlaylistNotFound):
		httpErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errPlaylistExists), errors.Is(err, errPlaylistItemExists),
		errors.Is(err, errPlaylistSynced), errors.Is(err, errPlaylistReserved):
		httpErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, errInvalidPlaylistName), errors.Is(err, errPlaylistMembership):
		httpErr(w, http.StatusBadRequest, err.Error())
	default:
		httpErr(w, http.StatusInternalServerError, "store error")
	}
}

func clampStr(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return s[:max]
	}
	return s
}

func clampURL(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "https://") || len(s) > 512 {
		return ""
	}
	return s
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
