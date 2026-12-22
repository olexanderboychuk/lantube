package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

func main() {
	addr := flag.String("addr", ":8060", "listen address")
	dbPath := flag.String("db", "lantube.db", "SQLite database path")
	cacheMB := flag.Int("cache-mb", 1500, "max disk cache for muxed videos, MB")
	webDir := flag.String("web", "../web/dist", "frontend dist directory")
	flag.Parse()

	videosDir = filepath.Join(filepath.Dir(*dbPath), "videos")
	cacheMaxBytes = int64(*cacheMB) << 20
	if err := os.MkdirAll(videosDir, 0o755); err != nil {
		log.Fatal(err)
	}
	if _, err := os.Stat(*webDir); err != nil {
		log.Printf("warning: web dist not found at %s; run 'npm run build' in web/", *webDir)
	}

	store, err := openStore(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	mux := newMux(store)
	mux.Handle("GET /", http.FileServerFS(os.DirFS(*webDir)))

	log.Printf("LanTube listening on %s (videos: %s, cache: %d MB, web: %s)", *addr, videosDir, *cacheMB, *webDir)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

func newMux(store *Store) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/videos/{id}", handleVideo(store))
	mux.HandleFunc("GET /api/videos/{id}/segments", handleSegments(store))
	mux.HandleFunc("GET /api/stream/{id}", handleStream(store))
	mux.HandleFunc("GET /api/search", handleSearch(store))
	mux.HandleFunc("GET /api/recent", handleRecent(store))
	mux.HandleFunc("GET /api/history", handleHistoryGet(store))
	mux.HandleFunc("PUT /api/history", handleHistoryPut(store))
	return mux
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
