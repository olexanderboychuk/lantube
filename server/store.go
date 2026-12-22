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
