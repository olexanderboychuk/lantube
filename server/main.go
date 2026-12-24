package main

import (
	"encoding/json"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	addr := flag.String("addr", ":8060", "listen address")
	dbPath := flag.String("db", "lantube.db", "SQLite database path")
	cacheMB := flag.Int("cache-mb", 1500, "max disk cache for muxed videos, MB")
	// The deployed layout is binary + web/ in one directory, so the default is relative to the app
	// root; running from server/ (go run .) passes -web ../web/dist instead.
	webDir := flag.String("web", "web/dist", "frontend dist directory, relative to the working directory")
	flag.Parse()

	videosDir = filepath.Join(filepath.Dir(*dbPath), "videos")
	cacheMaxBytes = int64(*cacheMB) << 20
	if err := os.MkdirAll(videosDir, 0o755); err != nil {
		log.Fatal(err)
	}
	if _, err := os.Stat(*webDir); err != nil {
		// Without the dist the app is unreachable: an API nobody can see. Fail loudly.
		log.Fatalf("web dist not found at %s: run 'npm run build' in web/, or point -web at a built dist", *webDir)
	}

	store, err := openStore(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	acct := newAccountManager(store, filepath.Join(filepath.Dir(*dbPath), "cookies.txt"))
	mux := newMuxWith(store, acct)
	mux.Handle("GET /", staticHandler(os.DirFS(*webDir)))

	log.Printf("LanTube listening on %s (videos: %s, cache: %d MB, web: %s, cookies: %s)", *addr, videosDir, *cacheMB, *webDir, acct.cookiesPath)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

// newMux keeps the tests and any cookie-less run working: an account manager with no export just
// reports state "no_cookies".
func newMux(store *Store) *http.ServeMux {
	return newMuxWith(store, newAccountManager(store, "cookies.txt"))
}

func newMuxWith(store *Store, a *accountManager) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/videos/{id}", handleVideo(store))
	mux.HandleFunc("GET /api/videos/{id}/segments", handleSegments(store))
	mux.HandleFunc("GET /api/videos/{id}/captions", handleCaptions(store))
	mux.HandleFunc("GET /api/stream/{id}", handleStream(store))
	mux.HandleFunc("GET /api/hls/{id}", handleHls(store))
	mux.HandleFunc("GET /api/gp/{token}", handleGP())
	mux.HandleFunc("GET /api/search", handleSearch(store))
	mux.HandleFunc("GET /api/history", handleHistoryGet(store))
	mux.HandleFunc("PUT /api/history", handleHistoryPut(store))
	mux.HandleFunc("DELETE /api/history", handleHistoryDelete(store))
	mux.HandleFunc("DELETE /api/history/{videoID}", handleHistoryDelete(store))
	mux.HandleFunc("GET /api/subscriptions", handleSubs(store))
	mux.HandleFunc("POST /api/subscriptions", handleSubs(store))
	mux.HandleFunc("DELETE /api/subscriptions/{id}", handleSubs(store))
	mux.HandleFunc("GET /api/channels/{id}", handleChannel(store))
	mux.HandleFunc("GET /api/feed", handleFeed(store))
	mux.HandleFunc("GET /api/export", handleLibraryExport(store))
	mux.HandleFunc("POST /api/import", handleLibraryImport(store))
	mux.HandleFunc("GET /api/playlists", handlePlaylists(store))
	mux.HandleFunc("POST /api/playlists", handlePlaylists(store))
	mux.HandleFunc("PATCH /api/playlists/{pid}", handlePlaylists(store))
	mux.HandleFunc("DELETE /api/playlists/{pid}", handlePlaylists(store))
	mux.HandleFunc("DELETE /api/playlists/{pid}/{videoID}", handlePlaylists(store))
	mux.HandleFunc("GET /api/account", handleAccount(a))
	mux.HandleFunc("GET /api/recommended", handleRecommended(store, a))
	mux.HandleFunc("GET /api/youtube/history", handleYTHistory(store, a))
	mux.HandleFunc("POST /api/account/import", handleAccountImport(a))
	mux.HandleFunc("POST /api/account/try", handleAccountReset(a))
	mux.HandleFunc("POST /api/account/liked", handleAccountLiked(a))
	return mux
}

// staticHandler: hashed assets are immutable; index.html must always be revalidated
// so phones never run a stale bundle.
func staticHandler(dirFS fs.FS) http.Handler {
	fs := http.FileServerFS(dirFS)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.HasSuffix(r.URL.Path, ".webmanifest") {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		fs.ServeHTTP(w, r)
	})
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func statFile(path string) (int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}
