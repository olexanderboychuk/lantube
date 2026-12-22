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
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS video_files(
		video_id TEXT NOT NULL,
		quality INTEGER NOT NULL,
		file_path TEXT NOT NULL,
		PRIMARY KEY(video_id, quality))`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS hls(
		video_id TEXT PRIMARY KEY,
		manifest TEXT NOT NULL,
		ua TEXT NOT NULL,
		expire INTEGER NOT NULL,
		fetched_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS segments(
		video_id TEXT PRIMARY KEY,
		segments TEXT NOT NULL,
		fetched_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS history(
		video_id TEXT PRIMARY KEY,
		position REAL NOT NULL,
		updated_at INTEGER NOT NULL)`); err != nil {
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

func (s *Store) putHls(id, manifest, ua string, expire int64) error {
	_, err := s.db.Exec(`INSERT INTO hls(video_id, manifest, ua, expire, fetched_at) VALUES(?,?,?,?,?)
		ON CONFLICT(video_id) DO UPDATE SET manifest=excluded.manifest, ua=excluded.ua,
		expire=excluded.expire, fetched_at=excluded.fetched_at`, id, manifest, ua, expire, time.Now().Unix())
	return err
}

func (s *Store) hlsRow(id string) (manifest, ua string, expire int64, ok bool) {
	err := s.db.QueryRow(`SELECT manifest, ua, expire FROM hls WHERE video_id=?`, id).Scan(&manifest, &ua, &expire)
	return manifest, ua, expire, err == nil && manifest != ""
}

func (s *Store) deleteHls(id string) error {
	_, err := s.db.Exec(`DELETE FROM hls WHERE video_id=?`, id)
	return err
}

// updateMeta refreshes metadata from a later extraction (keeps the 360p file_path).
func (s *Store) updateMeta(id string, meta []byte) error {
	_, err := s.db.Exec(`UPDATE videos SET metadata=?, fetched_at=? WHERE video_id=?`, meta, time.Now().Unix(), id)
	return err
}

// putFile caches a non-default-quality file; 360p stays in videos.file_path.
func (s *Store) putFile(id string, quality int, path string) error {
	_, err := s.db.Exec(`INSERT INTO video_files(video_id, quality, file_path) VALUES(?,?,?)
		ON CONFLICT(video_id, quality) DO UPDATE SET file_path=excluded.file_path`, id, quality, path)
	return err
}

func (s *Store) cachedFile(id string, quality int) (string, bool) {
	var path string
	err := s.db.QueryRow(`SELECT file_path FROM video_files WHERE video_id=? AND quality=?`, id, quality).Scan(&path)
	return path, err == nil && path != ""
}

// videoMeta returns the metadata row regardless of whether a 360p file exists.
func (s *Store) videoMeta(id string) (ytInfo, bool) {
	var meta []byte
	err := s.db.QueryRow(`SELECT metadata FROM videos WHERE video_id=?`, id).Scan(&meta)
	if err != nil {
		return ytInfo{}, false
	}
	var info ytInfo
	if json.Unmarshal(meta, &info) != nil || info.ID != id {
		return ytInfo{}, false
	}
	return info, true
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

func (s *Store) putSegments(id string, segs []segment, at time.Time) error {
	b, err := json.Marshal(segs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO segments(video_id, segments, fetched_at) VALUES(?,?,?)
		ON CONFLICT(video_id) DO UPDATE SET segments=excluded.segments, fetched_at=excluded.fetched_at`,
		id, b, at.Unix())
	return err
}

func (s *Store) cachedSegments(id string, maxAge time.Duration, now time.Time) ([]segment, bool) {
	var meta []byte
	var at int64
	err := s.db.QueryRow(`SELECT segments, fetched_at FROM segments WHERE video_id=?`, id).Scan(&meta, &at)
	if err != nil || now.Unix()-at > int64(maxAge.Seconds()) {
		return nil, false
	}
	var segs []segment
	if json.Unmarshal(meta, &segs) != nil {
		return nil, false
	}
	return segs, true
}

func (s *Store) putHistory(id string, position float64, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO history(video_id, position, updated_at) VALUES(?,?,?)
		ON CONFLICT(video_id) DO UPDATE SET position=excluded.position, updated_at=excluded.updated_at`,
		id, position, at.Unix())
	return err
}

func (s *Store) historyPos(id string) (float64, bool) {
	var pos float64
	err := s.db.QueryRow(`SELECT position FROM history WHERE video_id=?`, id).Scan(&pos)
	return pos, err == nil
}

type historyEntry struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Channel   string  `json:"channel"`
	Duration  float64 `json:"duration"`
	Thumbnail string  `json:"thumbnail"`
	Position  float64 `json:"position"`
}

func (s *Store) continueWatching(limit int) []historyEntry {
	rows, err := s.db.Query(`SELECT h.position, v.metadata FROM history h
		JOIN videos v ON v.video_id = h.video_id ORDER BY h.updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []historyEntry
	for rows.Next() {
		var pos float64
		var meta []byte
		if rows.Scan(&pos, &meta) != nil {
			continue
		}
		var info ytInfo
		if json.Unmarshal(meta, &info) != nil || info.ID == "" {
			continue
		}
		out = append(out, historyEntry{
			ID: info.ID, Title: info.Title, Channel: info.Channel,
			Duration: info.Duration, Thumbnail: info.Thumbnail, Position: pos,
		})
	}
	return out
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
