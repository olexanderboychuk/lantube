package main

import (
	"database/sql"
	"encoding/json"
	"time"

	_ "modernc.org/sqlite" // pure Go, no cgo
)

type Store struct{ db *sql.DB }

func openStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, p := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000"} {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, err
		}
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS videos(
		video_id TEXT PRIMARY KEY,
		metadata TEXT NOT NULL,
		fetched_at INTEGER NOT NULL,
		file_path TEXT NOT NULL DEFAULT '')`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS searches(
		query TEXT PRIMARY KEY,
		results TEXT NOT NULL,
		fetched_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) putVideo(id string, meta []byte, path string) error {
	_, err := s.db.Exec(`INSERT INTO videos(video_id, metadata, fetched_at, file_path) VALUES(?,?,?,?)
		ON CONFLICT(video_id) DO UPDATE SET metadata=excluded.metadata, fetched_at=excluded.fetched_at, file_path=excluded.file_path`,
		id, meta, time.Now().Unix(), path)
	return err
}

// cachedVideo returns the video row; the caller checks the file still exists.
func (s *Store) cachedVideo(id string) (ytInfo, string, bool) {
	var meta []byte
	var path string
	err := s.db.QueryRow(`SELECT metadata, file_path FROM videos WHERE video_id=?`, id).Scan(&meta, &path)
	if err != nil || path == "" {
		return ytInfo{}, "", false
	}
	var info ytInfo
	if json.Unmarshal(meta, &info) != nil || info.ID != id {
		return ytInfo{}, "", false
	}
	return info, path, true
}

func (s *Store) recentVideos(limit int) []searchEntry {
	rows, err := s.db.Query(`SELECT metadata FROM videos ORDER BY fetched_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []searchEntry
	for rows.Next() {
		var meta []byte
		if rows.Scan(&meta) != nil {
			continue
		}
		var info ytInfo
		if json.Unmarshal(meta, &info) != nil || info.ID == "" {
			continue
		}
		out = append(out, searchEntry{
			ID: info.ID, Title: info.Title, Channel: info.Channel,
			Duration: info.Duration, ViewCount: info.ViewCount, Thumbnail: info.Thumbnail,
		})
	}
	return out
}

func (s *Store) putSearch(q string, results []searchEntry, fetchedAt time.Time) error {
	b, err := json.Marshal(results)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO searches(query, results, fetched_at) VALUES(?,?,?)
		ON CONFLICT(query) DO UPDATE SET results=excluded.results, fetched_at=excluded.fetched_at`,
		q, b, fetchedAt.Unix())
	return err
}

func (s *Store) cachedSearch(q string, ttl time.Duration) ([]searchEntry, bool) {
	var results string
	var fetchedAt int64
	err := s.db.QueryRow(`SELECT results, fetched_at FROM searches WHERE query=?`, q).Scan(&results, &fetchedAt)
	if err != nil || time.Now().Unix()-fetchedAt > int64(ttl.Seconds()) {
		return nil, false
	}
	var out []searchEntry
	if json.Unmarshal([]byte(results), &out) != nil {
		return nil, false
	}
	return out, true
}
