package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const libraryExportVersion = 1

var errLibraryImportConflict = errors.New("library import conflicts")

type libraryExport struct {
	Version       int                         `json:"version"`
	Playlists     []libraryExportPlaylist     `json:"playlists"`
	Subscriptions []libraryExportSubscription `json:"subscriptions"`
}

type libraryExportPlaylist struct {
	Name  string              `json:"name"`
	Items []libraryExportItem `json:"items"`
}

type libraryExportItem struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Thumbnail string  `json:"thumbnail"`
	Channel   string  `json:"channel"`
	Duration  float64 `json:"duration"`
}

type libraryExportSubscription struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// exportLibrary deliberately excludes YouTube-owned snapshots. Their rows remain in SQLite for
// account sync, while this file contains only data LanTube can safely recreate as local rows.
func (s *Store) exportLibrary() (libraryExport, error) {
	out := libraryExport{
		Version:       libraryExportVersion,
		Playlists:     make([]libraryExportPlaylist, 0),
		Subscriptions: make([]libraryExportSubscription, 0),
	}
	playlists, err := s.listPlaylistsStrict()
	if err != nil {
		return libraryExport{}, err
	}
	for _, p := range playlists {
		if p.Synced {
			continue
		}
		ep := libraryExportPlaylist{Name: p.Name, Items: make([]libraryExportItem, 0, len(p.Items))}
		for _, it := range p.Items {
			ep.Items = append(ep.Items, libraryExportItem{
				ID: it.ID, Title: it.Title, Thumbnail: it.Thumbnail, Channel: it.Channel, Duration: it.Duration,
			})
		}
		out.Playlists = append(out.Playlists, ep)
	}
	subs, err := s.listSubsStrict()
	if err != nil {
		return libraryExport{}, err
	}
	for _, sub := range subs {
		out.Subscriptions = append(out.Subscriptions, libraryExportSubscription{ID: sub.ChannelID, Title: sub.Title})
	}
	return out, nil
}

// validateLibraryExport normalizes and validates every row before the import transaction starts.
// In particular, a bad later row cannot leave earlier playlists or subscriptions behind.
func validateLibraryExport(in libraryExport) (libraryExport, error) {
	if in.Version != libraryExportVersion {
		return libraryExport{}, fmt.Errorf("unsupported library export version %d", in.Version)
	}
	out := libraryExport{
		Version:       libraryExportVersion,
		Playlists:     make([]libraryExportPlaylist, 0, len(in.Playlists)),
		Subscriptions: make([]libraryExportSubscription, 0, len(in.Subscriptions)),
	}
	playlistNames := make(map[string]struct{}, len(in.Playlists))
	for _, p := range in.Playlists {
		name, err := normalizePlaylistName(p.Name)
		if err != nil {
			return libraryExport{}, err
		}
		if _, ok := playlistNames[name]; ok {
			return libraryExport{}, fmt.Errorf("duplicate playlist name %q", name)
		}
		playlistNames[name] = struct{}{}
		ep := libraryExportPlaylist{Name: name, Items: make([]libraryExportItem, 0, len(p.Items))}
		videoIDs := make(map[string]struct{}, len(p.Items))
		for _, it := range p.Items {
			if !validVideoID(it.ID) {
				return libraryExport{}, fmt.Errorf("invalid video id %q", it.ID)
			}
			if _, ok := videoIDs[it.ID]; ok {
				return libraryExport{}, fmt.Errorf("duplicate video id %q in playlist %q", it.ID, name)
			}
			videoIDs[it.ID] = struct{}{}
			if math.IsNaN(it.Duration) || math.IsInf(it.Duration, 0) || it.Duration < 0 {
				return libraryExport{}, fmt.Errorf("invalid duration for video %q", it.ID)
			}
			thumbnail := strings.TrimSpace(it.Thumbnail)
			if thumbnail != "" && clampURL(thumbnail) == "" {
				return libraryExport{}, fmt.Errorf("invalid thumbnail for video %q", it.ID)
			}
			ep.Items = append(ep.Items, libraryExportItem{
				ID: it.ID, Title: clampStr(it.Title, 200), Thumbnail: thumbnail,
				Channel: clampStr(it.Channel, 100), Duration: it.Duration,
			})
		}
		out.Playlists = append(out.Playlists, ep)
	}
	subscriptionIDs := make(map[string]struct{}, len(in.Subscriptions))
	for _, sub := range in.Subscriptions {
		if !validChannelID(sub.ID) {
			return libraryExport{}, fmt.Errorf("invalid channel id %q", sub.ID)
		}
		if _, ok := subscriptionIDs[sub.ID]; ok {
			return libraryExport{}, fmt.Errorf("duplicate subscription %q", sub.ID)
		}
		subscriptionIDs[sub.ID] = struct{}{}
		out.Subscriptions = append(out.Subscriptions, libraryExportSubscription{ID: sub.ID, Title: clampStr(sub.Title, 200)})
	}
	return out, nil
}

// mergeWatchLaterItems appends missing imported rows without replacing existing Watch later data.
func mergeWatchLaterItems(tx *sql.Tx, playlistID int64, items []libraryExportItem, at time.Time) error {
	rows, err := tx.Query(`SELECT video_id FROM playlist_items WHERE playlist_id=?`, playlistID)
	if err != nil {
		return err
	}
	existing := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		existing[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), -1) + 1 FROM playlist_items WHERE playlist_id=?`, playlistID).Scan(&pos); err != nil {
		return err
	}
	for _, it := range items {
		if _, ok := existing[it.ID]; ok {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO playlist_items(playlist_id, video_id, title, thumbnail, channel, duration, position, added_at)
			VALUES(?,?,?,?,?,?,?,?)`, playlistID, it.ID, it.Title, it.Thumbnail, it.Channel, it.Duration, pos, at.Unix()); err != nil {
			return err
		}
		pos++
	}
	return nil
}

// importLibrary checks existing-name and subscription conflicts before inserting anything.
// The reserved local Watch later list is merged additively; every other conflict aborts the transaction.
// Existing channel titles are never replaced; an unknown channel is created with the imported title.
func (s *Store) importLibrary(doc libraryExport, at time.Time) ([]string, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	conflicts := make([]string, 0)
	watchLaterID := int64(0)
	watchLaterMerged := false
	for _, p := range doc.Playlists {
		var id int64
		var synced int
		err := tx.QueryRow(`SELECT id, synced FROM playlists WHERE name=?`, p.Name).Scan(&id, &synced)
		if err == nil {
			if p.Name == watchLaterName && synced == 0 {
				watchLaterID = id
				watchLaterMerged = true
				continue
			}
			conflicts = append(conflicts, "playlist "+p.Name)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	for _, sub := range doc.Subscriptions {
		var exists int
		err := tx.QueryRow(`SELECT 1 FROM subscriptions WHERE channel_id=?`, sub.ID).Scan(&exists)
		if err == nil {
			conflicts = append(conflicts, "subscription "+sub.ID)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	if len(conflicts) > 0 {
		return conflicts, false, errLibraryImportConflict
	}
	for _, p := range doc.Playlists {
		if p.Name == watchLaterName && watchLaterMerged {
			if err := mergeWatchLaterItems(tx, watchLaterID, p.Items, at); err != nil {
				return nil, false, err
			}
			continue
		}
		res, err := tx.Exec(`INSERT INTO playlists(name, created_at, synced) VALUES(?,?,0)`, p.Name, at.Unix())
		if err != nil {
			return nil, false, err
		}
		playlistID, err := res.LastInsertId()
		if err != nil {
			return nil, false, err
		}
		for pos, it := range p.Items {
			if _, err := tx.Exec(`INSERT INTO playlist_items(playlist_id, video_id, title, thumbnail, channel, duration, position, added_at)
				VALUES(?,?,?,?,?,?,?,?)`, playlistID, it.ID, it.Title, it.Thumbnail, it.Channel, it.Duration, pos, at.Unix()); err != nil {
				return nil, false, err
			}
		}
	}
	for _, sub := range doc.Subscriptions {
		var title string
		err := tx.QueryRow(`SELECT title FROM channels WHERE channel_id=?`, sub.ID).Scan(&title)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.Exec(`INSERT INTO channels(channel_id, title, refreshed_at) VALUES(?,?,0)`, sub.ID, sub.Title); err != nil {
				return nil, false, err
			}
		case err != nil:
			return nil, false, err
		case title == "" && sub.Title != "":
			if _, err := tx.Exec(`UPDATE channels SET title=? WHERE channel_id=?`, sub.Title, sub.ID); err != nil {
				return nil, false, err
			}
		}
		if _, err := tx.Exec(`INSERT INTO subscriptions(channel_id, added_at) VALUES(?,?)`, sub.ID, at.Unix()); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return nil, watchLaterMerged, nil
}

func handleLibraryExport(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		doc, err := store.exportLibrary()
		if err != nil {
			httpErr(w, http.StatusInternalServerError, "store error")
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="lantube-library.json"`)
		writeJSON(w, doc)
	}
}

func handleLibraryImport(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		dec := json.NewDecoder(r.Body)
		var in libraryExport
		if err := dec.Decode(&in); err != nil {
			httpErr(w, http.StatusBadRequest, "invalid library export JSON")
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			httpErr(w, http.StatusBadRequest, "invalid trailing library export data")
			return
		}
		doc, err := validateLibraryExport(in)
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		conflicts, watchLaterMerged, err := store.importLibrary(doc, time.Now())
		if errors.Is(err, errLibraryImportConflict) {
			httpErr(w, http.StatusConflict, "import conflicts: "+strings.Join(conflicts, ", "))
			return
		}
		if err != nil {
			httpErr(w, http.StatusInternalServerError, "store error")
			return
		}
		writeJSON(w, map[string]any{
			"ok": true, "playlists": len(doc.Playlists), "subscriptions": len(doc.Subscriptions), "watch_later_merged": watchLaterMerged,
		})
	}
}
