package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// No global client timeout: media downloads are long. r.Context() aborts them when the phone disconnects.
var streamClient = &http.Client{}

const copyBufSize = 64 * 1024

func handleStream(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, fid := r.PathValue("id"), r.PathValue("format")
		if !validVideoID(id) || !validFormatID(fid) {
			httpErr(w, http.StatusBadRequest, "invalid video or format id")
			return
		}
		info, err := videoFor(store, id)
		if err != nil {
			log.Printf("extract %s: %v", id, err)
			httpErr(w, http.StatusBadGateway, "could not fetch video; try Retry")
			return
		}
		var url string
		for _, f := range playable(info) {
			if f.FormatID == fid {
				url = f.URL
				break
			}
		}
		if url == "" {
			httpErr(w, http.StatusNotFound, "format not available for this video")
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
		if err != nil {
			httpErr(w, http.StatusInternalServerError, "bad stream url")
			return
		}
		if rng := r.Header.Get("Range"); rng != "" {
			req.Header.Set("Range", rng)
			// googlevideo 416s suffix ranges (bytes=-N); convert to open-ended using a HEAD
			if n, err := strconv.Atoi(strings.TrimPrefix(rng, "bytes=-")); err == nil && strings.HasPrefix(rng, "bytes=-") && rng != "bytes=-" {
				if total := upstreamSize(r.Context(), url); total > 0 {
					start := total - int64(n)
					if start < 0 {
						start = 0
					}
					req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
				}
			}
		}
		resp, err := streamClient.Do(req)
		if err != nil {
			log.Printf("stream %s/%s: %v", id, fid, err)
			httpErr(w, http.StatusBadGateway, "stream fetch failed; try Retry")
			return
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
		default:
			log.Printf("upstream %s for %s/%s", resp.Status, id, fid)
			httpErr(w, http.StatusBadGateway, "upstream refused the stream; try Retry")
			return
		}
		for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			return
		}
		io.CopyBuffer(w, resp.Body, make([]byte, copyBufSize))
	}
}

func upstreamSize(ctx context.Context, url string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0
	}
	resp, err := streamClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	n, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	return n
}
