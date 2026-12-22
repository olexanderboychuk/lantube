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
		expires_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) putVideo(id string, meta []byte, fetchedAt, expiresAt int64) error {
	_, err := s.db.Exec(`INSERT INTO videos(video_id, metadata, fetched_at, expires_at) VALUES(?,?,?,?)
		ON CONFLICT(video_id) DO UPDATE SET metadata=excluded.metadata, fetched_at=excluded.fetched_at, expires_at=excluded.expires_at`,
		id, meta, fetchedAt, expiresAt)
	return err
}

// cachedVideo returns the video only if it is present and its stream URLs are still fresh.
func (s *Store) cachedVideo(id string) *ytInfo {
	var meta []byte
	var expiresAt int64
	err := s.db.QueryRow(`SELECT metadata, expires_at FROM videos WHERE video_id=?`, id).Scan(&meta, &expiresAt)
	if err != nil || expiresAt <= time.Now().Unix() {
		return nil
	}
	var info ytInfo
	if json.Unmarshal(meta, &info) != nil || info.ID != id {
		return nil
	}
	return &info
}
