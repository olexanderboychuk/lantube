package main

import (
	"embed"
	"encoding/json"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

//go:embed static
var staticFS embed.FS

var staticRoot, _ = fs.Sub(staticFS, "static")

func main() {
	addr := flag.String("addr", ":8060", "listen address")
	dbPath := flag.String("db", "lantube.db", "SQLite database path")
	cacheMB := flag.Int("cache-mb", 1500, "max disk cache for muxed videos, MB")
	flag.Parse()

	videosDir = filepath.Join(filepath.Dir(*dbPath), "videos")
	cacheMaxBytes = int64(*cacheMB) << 20
	if err := os.MkdirAll(videosDir, 0o755); err != nil {
		log.Fatal(err)
	}

	store, err := openStore(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	log.Printf("LanTube listening on %s (videos: %s, cache: %d MB)", *addr, videosDir, *cacheMB)
	log.Fatal(http.ListenAndServe(*addr, newMux(store)))
}

func newMux(store *Store) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/videos/{id}", handleVideo(store))
	mux.HandleFunc("GET /api/stream/{id}", handleStream(store))
	mux.Handle("GET /", http.FileServerFS(staticRoot))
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
