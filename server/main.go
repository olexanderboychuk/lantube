package main

import (
	"embed"
	"encoding/json"
	"flag"
	"io/fs"
	"log"
	"net/http"
)

//go:embed static
var staticFS embed.FS

var staticRoot, _ = fs.Sub(staticFS, "static")

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	dbPath := flag.String("db", "lantube.db", "SQLite database path")
	flag.Parse()

	store, err := openStore(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	log.Printf("LanTube listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, newMux(store)))
}

func newMux(store *Store) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/videos/{id}", handleVideo(store))
	mux.HandleFunc("GET /api/stream/{id}/{format}", handleStream(store))
	mux.Handle("GET /", http.FileServerFS(staticRoot))
	return mux
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
