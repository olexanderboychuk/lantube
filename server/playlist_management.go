package main

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	errInvalidPlaylistName = errors.New("playlist name must be 1-60 characters")
	errPlaylistNotFound    = errors.New("playlist not found")
	errPlaylistExists      = errors.New("a playlist with that name already exists")
	errPlaylistSynced      = errors.New("synced playlists are read-only")
	errPlaylistReserved    = errors.New("Watch later is reserved")
	errPlaylistItemExists  = errors.New("video is already in this playlist")
	errPlaylistMembership  = errors.New("reorder must contain exactly the current playlist items")
)

func normalizePlaylistName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 60 {
		return "", errInvalidPlaylistName
	}
	return name, nil
}

// mutablePlaylist returns the name and ownership marker while holding tx. Callers use it before
// every local mutation so a YouTube-sync list cannot be changed through the local API.
func mutablePlaylist(tx *sql.Tx, id int64) (string, bool, error) {
	var name string
	var synced int
	err := tx.QueryRow(`SELECT name, synced FROM playlists WHERE id=?`, id).Scan(&name, &synced)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, errPlaylistNotFound
	}
	if err != nil {
		return "", false, err
	}
	return name, synced != 0, nil
}

func (s *Store) createLocalPlaylist(name string, at time.Time) (int64, error) {
	name, err := normalizePlaylistName(name)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var existing int64
	err = tx.QueryRow(`SELECT id FROM playlists WHERE name=?`, name).Scan(&existing)
	if err == nil {
		return 0, errPlaylistExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO playlists(name, created_at, synced) VALUES(?,?,0)`, name, at.Unix())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Store) renameLocalPlaylist(id int64, name string) error {
	name, err := normalizePlaylistName(name)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	oldName, synced, err := mutablePlaylist(tx, id)
	if err != nil {
		return err
	}
	if synced {
		return errPlaylistSynced
	}
	if oldName == watchLaterName {
		return errPlaylistReserved
	}
	if oldName == name {
		return tx.Commit()
	}
	var existing int64
	err = tx.QueryRow(`SELECT id FROM playlists WHERE name=? AND id<>?`, name, id).Scan(&existing)
	if err == nil {
		return errPlaylistExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET name=? WHERE id=?`, name, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) deleteLocalPlaylist(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	name, synced, err := mutablePlaylist(tx, id)
	if err != nil {
		return err
	}
	if synced {
		return errPlaylistSynced
	}
	if name == watchLaterName {
		return errPlaylistReserved
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlists WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) addLocalPlaylistItem(id int64, it playlistItem, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, synced, err := mutablePlaylist(tx, id)
	if err != nil {
		return err
	}
	if synced {
		return errPlaylistSynced
	}
	var exists int
	err = tx.QueryRow(`SELECT 1 FROM playlist_items WHERE playlist_id=? AND video_id=?`, id, it.ID).Scan(&exists)
	if err == nil {
		return errPlaylistItemExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), -1) + 1 FROM playlist_items WHERE playlist_id=?`, id).Scan(&pos); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO playlist_items(playlist_id, video_id, title, thumbnail, channel, duration, position, added_at)
		VALUES(?,?,?,?,?,?,?,?)`, id, it.ID, it.Title, it.Thumbnail, it.Channel, it.Duration, pos, at.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) removeLocalPlaylistItem(id int64, videoID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, synced, err := mutablePlaylist(tx, id)
	if err != nil {
		return err
	}
	if synced {
		return errPlaylistSynced
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id=? AND video_id=?`, id, videoID); err != nil {
		return err
	}
	return tx.Commit()
}

// reorderLocalPlaylist changes positions only after checking the complete old membership. Any
// unknown, duplicate, missing or malformed ID rolls back every update in the transaction.
func (s *Store) reorderLocalPlaylist(id int64, videoIDs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, synced, err := mutablePlaylist(tx, id)
	if err != nil {
		return err
	}
	if synced {
		return errPlaylistSynced
	}
	rows, err := tx.Query(`SELECT video_id FROM playlist_items WHERE playlist_id=?`, id)
	if err != nil {
		return err
	}
	existing := make(map[string]struct{})
	for rows.Next() {
		var videoID string
		if err := rows.Scan(&videoID); err != nil {
			rows.Close()
			return err
		}
		existing[videoID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(videoIDs) != len(existing) {
		return errPlaylistMembership
	}
	seen := make(map[string]struct{}, len(videoIDs))
	for _, videoID := range videoIDs {
		if !validVideoID(videoID) {
			return errPlaylistMembership
		}
		if _, ok := existing[videoID]; !ok {
			return errPlaylistMembership
		}
		if _, ok := seen[videoID]; ok {
			return errPlaylistMembership
		}
		seen[videoID] = struct{}{}
	}
	for pos, videoID := range videoIDs {
		res, err := tx.Exec(`UPDATE playlist_items SET position=? WHERE playlist_id=? AND video_id=?`, pos, id, videoID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			return errPlaylistMembership
		}
	}
	return tx.Commit()
}
