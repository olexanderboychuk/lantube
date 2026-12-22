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
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS channels(
		channel_id TEXT PRIMARY KEY,
		title TEXT NOT NULL DEFAULT '',
		refreshed_at INTEGER NOT NULL DEFAULT 0)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS subscriptions(
		channel_id TEXT PRIMARY KEY,
		added_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS channel_videos(
		channel_id TEXT NOT NULL,
		video_id TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		thumbnail TEXT NOT NULL DEFAULT '',
		views INTEGER NOT NULL DEFAULT 0,
		published INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(channel_id, video_id))`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS playlists(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		created_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS playlist_items(
		playlist_id INTEGER NOT NULL,
		video_id TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		thumbnail TEXT NOT NULL DEFAULT '',
		channel TEXT NOT NULL DEFAULT '',
		duration REAL NOT NULL DEFAULT 0,
		position INTEGER NOT NULL,
		added_at INTEGER NOT NULL,
		PRIMARY KEY(playlist_id, video_id))`); err != nil {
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

type subEntry struct {
	ChannelID   string `json:"id"`
	Title       string `json:"title"`
	Videos      int    `json:"videos"`
	RefreshedAt int64  `json:"refreshedAt"`
}

type channelVideo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Thumbnail string `json:"thumbnail"`
	Views     int64  `json:"viewCount"`
	Published int64  `json:"published"`
}

func (s *Store) upsertChannel(id, title string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO channels(channel_id, title, refreshed_at) VALUES(?,?,?)
		ON CONFLICT(channel_id) DO UPDATE SET
			title=COALESCE(NULLIF(excluded.title,''), channels.title),
			refreshed_at=excluded.refreshed_at`, id, title, at.Unix())
	return err
}

func (s *Store) channelRow(id string) (title string, refreshedAt int64, ok bool) {
	err := s.db.QueryRow(`SELECT title, refreshed_at FROM channels WHERE channel_id=?`, id).Scan(&title, &refreshedAt)
	return title, refreshedAt, err == nil
}

func (s *Store) subscribe(id string, at time.Time) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO subscriptions(channel_id, added_at) VALUES(?,?)`, id, at.Unix())
	return err
}

func (s *Store) unsubscribe(id string) error {
	if _, err := s.db.Exec(`DELETE FROM subscriptions WHERE channel_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM channel_videos WHERE channel_id=?`, id)
	return err
}

func (s *Store) isSubscribed(id string) bool {
	var n int
	err := s.db.QueryRow(`SELECT 1 FROM subscriptions WHERE channel_id=?`, id).Scan(&n)
	return err == nil
}

func (s *Store) listSubs() []subEntry {
	rows, err := s.db.Query(`SELECT s.channel_id, COALESCE(c.title,''), COALESCE(c.refreshed_at,0),
		(SELECT COUNT(*) FROM channel_videos v WHERE v.channel_id=s.channel_id)
		FROM subscriptions s LEFT JOIN channels c ON c.channel_id=s.channel_id ORDER BY s.added_at`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []subEntry
	for rows.Next() {
		var e subEntry
		if rows.Scan(&e.ChannelID, &e.Title, &e.RefreshedAt, &e.Videos) != nil {
			continue
		}
		out = append(out, e)
	}
	return out
}

// staleSubs lists subscribed channels whose RSS cache is older than maxAge.
func (s *Store) staleSubs(maxAge time.Duration, now time.Time) []string {
	rows, err := s.db.Query(`SELECT s.channel_id FROM subscriptions s LEFT JOIN channels c ON c.channel_id=s.channel_id
		WHERE COALESCE(c.refreshed_at,0) < ?`, now.Add(-maxAge).Unix())
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) replaceChannelVideos(channelID string, vs []channelVideo, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM channel_videos WHERE channel_id=?`, channelID); err != nil {
		tx.Rollback()
		return err
	}
	for _, v := range vs {
		if _, err := tx.Exec(`INSERT INTO channel_videos(channel_id, video_id, title, thumbnail, views, published) VALUES(?,?,?,?,?,?)`,
			channelID, v.ID, v.Title, v.Thumbnail, v.Views, v.Published); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func scanChannelVideos(rows *sql.Rows) []channelVideo {
	defer rows.Close()
	var out []channelVideo
	for rows.Next() {
		var v channelVideo
		if rows.Scan(&v.ID, &v.Title, &v.Thumbnail, &v.Views, &v.Published) != nil {
			continue
		}
		out = append(out, v)
	}
	return out
}

func (s *Store) channelVideoList(channelID string, limit int) []channelVideo {
	rows, err := s.db.Query(`SELECT video_id, title, thumbnail, views, published FROM channel_videos
		WHERE channel_id=? ORDER BY published DESC LIMIT ?`, channelID, limit)
	if err != nil {
		return nil
	}
	return scanChannelVideos(rows)
}

type feedEntry struct {
	channelVideo
	Channel string `json:"channel"`
}

func (s *Store) feed(limit int) []feedEntry {
	rows, err := s.db.Query(`SELECT v.video_id, v.title, v.thumbnail, v.views, v.published, COALESCE(c.title,'')
		FROM channel_videos v JOIN subscriptions s ON s.channel_id=v.channel_id
		LEFT JOIN channels c ON c.channel_id=v.channel_id ORDER BY v.published DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []feedEntry
	for rows.Next() {
		var e feedEntry
		if rows.Scan(&e.ID, &e.Title, &e.Thumbnail, &e.Views, &e.Published, &e.Channel) != nil {
			continue
		}
		out = append(out, e)
	}
	return out
}

type playlistItem struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Thumbnail string  `json:"thumbnail"`
	Channel   string  `json:"channel"`
	Duration  float64 `json:"duration"`
	Position  int     `json:"position"`
}

type playlistEntry struct {
	ID    int64          `json:"id"`
	Name  string         `json:"name"`
	Items []playlistItem `json:"items"`
}

func (s *Store) ensurePlaylist(name string, at time.Time) (int64, error) {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO playlists(name, created_at) VALUES(?,?)`, name, at.Unix())
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM playlists WHERE name=?`, name).Scan(&id)
	return id, err
}

func (s *Store) listPlaylists() []playlistEntry {
	rows, err := s.db.Query(`SELECT id, name FROM playlists ORDER BY created_at`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []playlistEntry
	for rows.Next() {
		var p playlistEntry
		if rows.Scan(&p.ID, &p.Name) != nil {
			continue
		}
		out = append(out, p)
	}
	for i := range out {
		out[i].Items = []playlistItem{} // never null: the client reads items.length
		irows, err := s.db.Query(`SELECT video_id, title, thumbnail, channel, duration, position FROM playlist_items
			WHERE playlist_id=? ORDER BY position`, out[i].ID)
		if err != nil {
			continue
		}
		for irows.Next() {
			var it playlistItem
			if irows.Scan(&it.ID, &it.Title, &it.Thumbnail, &it.Channel, &it.Duration, &it.Position) != nil {
				continue
			}
			out[i].Items = append(out[i].Items, it)
		}
		irows.Close()
	}
	return out
}

func (s *Store) addToPlaylist(playlistID int64, it playlistItem, at time.Time) error {
	var pos int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(position),0)+1 FROM playlist_items WHERE playlist_id=?`, playlistID).Scan(&pos)
	_, err := s.db.Exec(`INSERT OR IGNORE INTO playlist_items(playlist_id, video_id, title, thumbnail, channel, duration, position, added_at)
		VALUES(?,?,?,?,?,?,?,?)`, playlistID, it.ID, it.Title, it.Thumbnail, it.Channel, it.Duration, pos, at.Unix())
	return err
}

func (s *Store) removeFromPlaylist(playlistID int64, videoID string) error {
	_, err := s.db.Exec(`DELETE FROM playlist_items WHERE playlist_id=? AND video_id=?`, playlistID, videoID)
	return err
}
