package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go, no cgo
)

type Store struct {
	db *sql.DB
	// clock is the time source for history. Tests replace it to place sessions at an exact
	// wall-clock hour, which is the only way to pin behaviour around midnight.
	clock func() time.Time
}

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
	// synced marks the playlists LanTube may rewrite from YouTube (Liked videos). A list the user
	// made by hand keeps 0, so no button press can delete what they saved. SQLite answers
	// "duplicate column name" once the column exists.
	if _, err := db.Exec(`ALTER TABLE playlists ADD COLUMN synced INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, err
		}
	} else if _, err := db.Exec(`UPDATE playlists SET synced=1 WHERE name=?`, likedPlaylistName); err != nil {
		// Only on the run that added the column: a "Liked videos" list already in the database can
		// only have come from the account sync, since LanTube's UI never creates a playlist - the
		// API does. Left at 0 it would read as the user's own and the sync would refuse on every
		// upgraded box. A list created from now on stays at 0 and is protected.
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
	// grp is part of the primary key: YouTube history holds one video once per date it was watched.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS yt_items(
		kind TEXT NOT NULL,
		video_id TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		thumbnail TEXT NOT NULL DEFAULT '',
		channel_id TEXT NOT NULL DEFAULT '',
		channel TEXT NOT NULL DEFAULT '',
		duration REAL NOT NULL DEFAULT 0,
		views INTEGER NOT NULL DEFAULT 0,
		published INTEGER NOT NULL DEFAULT 0,
		grp TEXT NOT NULL DEFAULT '',
		position INTEGER NOT NULL DEFAULT 0,
		fetched_at INTEGER NOT NULL,
		PRIMARY KEY(kind, video_id, grp))`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS watch_events(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		video_id TEXT NOT NULL,
		started_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		position REAL NOT NULL DEFAULT 0,
		completed INTEGER NOT NULL DEFAULT 0)`); err != nil {
		db.Close()
		return nil, err
	}
	// A heartbeat looks the newest session up by video every few seconds of playback, and History
	// reads the newest 50 sessions by date: without these the whole table is scanned either way.
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS watch_events_video ON watch_events(video_id)`,
		`CREATE INDEX IF NOT EXISTS watch_events_started ON watch_events(started_at)`,
	} {
		if _, err := db.Exec(idx); err != nil {
			db.Close()
			return nil, err
		}
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS account_state(
		id INTEGER PRIMARY KEY CHECK(id=1),
		state TEXT NOT NULL,
		message TEXT NOT NULL DEFAULT '',
		blocked_until INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, clock: time.Now}, nil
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

// countYTItems answers the account page's counts without reading every cached row.
func (s *Store) countYTItems(kind string) int {
	var n int
	if s.db.QueryRow(`SELECT COUNT(*) FROM yt_items WHERE kind=?`, kind).Scan(&n) != nil {
		return 0
	}
	return n
}

// playlistItemCount counts one playlist's entries without decoding them.
func (s *Store) playlistItemCount(name string) int {
	var n int
	if s.db.QueryRow(`SELECT COUNT(*) FROM playlist_items i JOIN playlists p ON p.id=i.playlist_id WHERE p.name=?`, name).Scan(&n) != nil {
		return 0
	}
	return n
}

// deleteHistory and clearHistory drop the resume rows; the watch events go through
// deleteWatchEvents and clearWatchEvents, so both views of history clear together.
func (s *Store) deleteHistory(videoID string) error {
	_, err := s.db.Exec(`DELETE FROM history WHERE video_id=?`, videoID)
	return err
}

func (s *Store) clearHistory() error {
	_, err := s.db.Exec(`DELETE FROM history`)
	return err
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
		// Watched to the end is over: the row stays for History, but there is nothing left to
		// resume here. Same rule as recommendations, so both screens agree on what is finished.
		if isFinished(pos, info.Duration) {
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
	out, _ := s.listSubsStrict()
	return out
}

// listSubsStrict retains the best-effort rows for existing callers while also
// reporting read failures so library export cannot silently omit subscriptions.
func (s *Store) listSubsStrict() ([]subEntry, error) {
	rows, err := s.db.Query(`SELECT s.channel_id, COALESCE(c.title,''), COALESCE(c.refreshed_at,0),
		(SELECT COUNT(*) FROM channel_videos v WHERE v.channel_id=s.channel_id)
		FROM subscriptions s LEFT JOIN channels c ON c.channel_id=s.channel_id ORDER BY s.added_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []subEntry
	var firstErr error
	for rows.Next() {
		var e subEntry
		if err := rows.Scan(&e.ChannelID, &e.Title, &e.RefreshedAt, &e.Videos); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil && firstErr == nil {
		firstErr = err
	}
	return out, firstErr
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
	ID     int64          `json:"id"`
	Name   string         `json:"name"`
	Synced bool           `json:"synced"` // written by the YouTube sync, so Library can tell it apart
	Items  []playlistItem `json:"items"`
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

// errPlaylistOwned is the YouTube sync meeting a playlist the user still has videos in: replacing
// its rows would delete what they saved there, so the sync says what to do instead.
var errPlaylistOwned = errors.New(`a playlist named "Liked videos" is yours — remove its videos in Library, then sync again`)

// ensureSyncedPlaylist returns the id of the playlist the YouTube sync owns under name, creating it
// when nothing has that name yet. A list no sync created is the user's: the sync takes it over only
// once it holds no rows, which is exactly what Library can do with its remove buttons.
func (s *Store) ensureSyncedPlaylist(name string, at time.Time) (int64, error) {
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO playlists(name, created_at, synced) VALUES(?,?,1)`, name, at.Unix()); err != nil {
		return 0, err
	}
	var id int64
	var synced int
	if err := s.db.QueryRow(`SELECT id, synced FROM playlists WHERE name=?`, name).Scan(&id, &synced); err != nil {
		return 0, err
	}
	if synced == 0 {
		var rows int
		if err := s.db.QueryRow(`SELECT count(*) FROM playlist_items WHERE playlist_id=?`, id).Scan(&rows); err != nil {
			return 0, err
		}
		if rows > 0 {
			return 0, errPlaylistOwned
		}
		if _, err := s.db.Exec(`UPDATE playlists SET synced=1 WHERE id=?`, id); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Store) listPlaylists() []playlistEntry {
	out, _ := s.listPlaylistsStrict()
	return out
}

// listPlaylistsStrict preserves the existing best-effort list behavior for UI
// callers, while export uses the error to avoid writing an incomplete backup.
func (s *Store) listPlaylistsStrict() ([]playlistEntry, error) {
	rows, err := s.db.Query(`SELECT id, name, synced FROM playlists ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []playlistEntry
	var firstErr error
	for rows.Next() {
		var p playlistEntry
		if err := rows.Scan(&p.ID, &p.Name, &p.Synced); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, p)
	}
	for i := range out {
		out[i].Items = []playlistItem{} // never null: the client reads items.length
		irows, err := s.db.Query(`SELECT video_id, title, thumbnail, channel, duration, position FROM playlist_items
			WHERE playlist_id=? ORDER BY position`, out[i].ID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for irows.Next() {
			var it playlistItem
			if err := irows.Scan(&it.ID, &it.Title, &it.Thumbnail, &it.Channel, &it.Duration, &it.Position); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			out[i].Items = append(out[i].Items, it)
		}
		if err := irows.Err(); err != nil && firstErr == nil {
			firstErr = err
		}
		irows.Close()
	}
	if err := rows.Err(); err != nil && firstErr == nil {
		firstErr = err
	}
	return out, firstErr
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

// replacePlaylistItems overwrites a whole playlist in the feed order YouTube gave it.
func (s *Store) replacePlaylistItems(playlistID int64, items []playlistItem, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id=?`, playlistID); err != nil {
		tx.Rollback()
		return err
	}
	for i, it := range items {
		if _, err := tx.Exec(`INSERT INTO playlist_items(playlist_id, video_id, title, thumbnail, channel, duration, position, added_at)
			VALUES(?,?,?,?,?,?,?,?)`, playlistID, it.ID, it.Title, it.Thumbnail, it.Channel, it.Duration, i, at.Unix()); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) replaceYTItems(kind string, items []ytItem, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM yt_items WHERE kind=?`, kind); err != nil {
		tx.Rollback()
		return err
	}
	for i, it := range items {
		if _, err := tx.Exec(`INSERT INTO yt_items(kind, video_id, title, thumbnail, channel_id, channel, duration, views, published, grp, position, fetched_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			kind, it.ID, it.Title, it.Thumbnail, it.ChannelID, it.Channel, it.Duration, it.Views, it.Published, it.Group, i, at.Unix()); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ytItems(kind string, limit int) []ytItem {
	rows, err := s.db.Query(`SELECT video_id, title, channel, channel_id, thumbnail, duration, views, published, grp
		FROM yt_items WHERE kind=? ORDER BY position LIMIT ?`, kind, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ytItem
	for rows.Next() {
		var it ytItem
		if rows.Scan(&it.ID, &it.Title, &it.Channel, &it.ChannelID, &it.Thumbnail, &it.Duration, &it.Views, &it.Published, &it.Group) != nil {
			continue
		}
		out = append(out, it)
	}
	return out
}

// watchEvent is one watching session: position reports closer than watchSessionGap keep updating
// the same row instead of writing one per heartbeat.
type watchEvent struct {
	ID        int64   `json:"id"`
	VideoID   string  `json:"videoId"`
	Title     string  `json:"title"`
	Channel   string  `json:"channel"`
	Thumbnail string  `json:"thumbnail"`
	Duration  float64 `json:"duration"`
	Position  float64 `json:"position"`
	StartedAt int64   `json:"startedAt"`
	Completed bool    `json:"completed"`
}

const watchSessionGap = 600 // seconds

// isFinished is the 95 % rule; a video whose duration is unknown is never finished.
func isFinished(position, duration float64) bool {
	return duration > 0 && position >= 0.95*duration
}

func (s *Store) recordWatch(videoID string, position, duration float64, at time.Time) error {
	var id int64
	var updatedAt int64
	openSession := s.db.QueryRow(`SELECT id, updated_at FROM watch_events WHERE video_id=? ORDER BY updated_at DESC LIMIT 1`,
		videoID).Scan(&id, &updatedAt) == nil
	done := 0
	if isFinished(position, duration) {
		done = 1
	}
	if openSession && at.Unix()-updatedAt <= watchSessionGap {
		_, err := s.db.Exec(`UPDATE watch_events SET position=?, completed=?, updated_at=? WHERE id=?`, position, done, at.Unix(), id)
		return err
	}
	if position < 5 { // a browse-and-leave is not a watch
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO watch_events(video_id, started_at, updated_at, position, completed) VALUES(?,?,?,?,?)`,
		videoID, at.Unix(), at.Unix(), position, done)
	return err
}

// watchEvents lists the newest sessions with the video metadata joined in, so a card still reads
// right after the LRU evicted the file. The order is by when a session started: that is the moment
// that decides which day it belongs to, so the History page's day groups come out newest day first
// and one session can never split a day in two.
func (s *Store) watchEvents(limit int) []watchEvent {
	rows, err := s.db.Query(`SELECT e.id, e.video_id, e.position, e.started_at, e.completed, v.metadata
		FROM watch_events e LEFT JOIN videos v ON v.video_id=e.video_id ORDER BY e.started_at DESC, e.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []watchEvent
	for rows.Next() {
		var e watchEvent
		var done int
		var meta []byte
		if rows.Scan(&e.ID, &e.VideoID, &e.Position, &e.StartedAt, &done, &meta) != nil {
			continue
		}
		e.Completed = done != 0
		var info ytInfo
		if json.Unmarshal(meta, &info) == nil {
			e.Title, e.Channel, e.Thumbnail, e.Duration = info.Title, info.Channel, info.Thumbnail, info.Duration
		}
		out = append(out, e)
	}
	return out
}

func (s *Store) deleteWatchEvents(videoID string) error {
	_, err := s.db.Exec(`DELETE FROM watch_events WHERE video_id=?`, videoID)
	return err
}

func (s *Store) clearWatchEvents() error {
	_, err := s.db.Exec(`DELETE FROM watch_events`)
	return err
}

// finishedVideoIDs is what the account pages must not recommend again: sessions YouTube or our own
// player saw to 95 %.
func (s *Store) finishedVideoIDs() map[string]bool {
	out := map[string]bool{}
	rows, err := s.db.Query(`SELECT DISTINCT video_id FROM watch_events WHERE completed=1`)
	if err != nil {
		return out
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT h.video_id, h.position, v.metadata FROM history h JOIN videos v ON v.video_id=h.video_id`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var pos float64
		var meta []byte
		if rows.Scan(&id, &pos, &meta) != nil {
			continue
		}
		var info ytInfo
		if json.Unmarshal(meta, &info) == nil && isFinished(pos, info.Duration) {
			out[id] = true
		}
	}
	return out
}

func (s *Store) setAccountState(st accountState, msg string, blockedUntil time.Time, at time.Time) error {
	blocked := blockedUntil.Unix()
	if blockedUntil.IsZero() { // time.Time{} would store year 1 as a real timestamp
		blocked = 0
	}
	_, err := s.db.Exec(`INSERT INTO account_state(id, state, message, blocked_until, updated_at) VALUES(1,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET state=excluded.state, message=excluded.message,
			blocked_until=excluded.blocked_until, updated_at=excluded.updated_at`,
		st, msg, blocked, at.Unix())
	return err
}

func (s *Store) accountStateRow() (st accountState, msg string, blockedUntil int64, updatedAt int64) {
	if s.db.QueryRow(`SELECT state, message, blocked_until, updated_at FROM account_state WHERE id=1`).
		Scan(&st, &msg, &blockedUntil, &updatedAt) != nil {
		return "", "", 0, 0
	}
	return st, msg, blockedUntil, updatedAt
}
