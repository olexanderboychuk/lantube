package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sort"
)

type formatResp struct {
	FormatID string  `json:"formatId"`
	Ext      string  `json:"ext"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Vcodec   string  `json:"vcodec"`
	Acodec   string  `json:"acodec"`
	TBR      float64 `json:"tbr"`
}

type videoResp struct {
	ID         string       `json:"id"`
	Title      string       `json:"title"`
	Channel    string       `json:"channel"`
	Thumbnail  string       `json:"thumbnail"`
	UploadDate string       `json:"uploadDate"`
	Duration   float64      `json:"duration"`
	ViewCount  int64        `json:"viewCount"`
	Formats    []formatResp `json:"formats"`
}

func playable(info *ytInfo) []ytFormat {
	var out []ytFormat
	for _, f := range info.Formats {
		if f.URL != "" && f.Vcodec != "none" && f.Acodec != "none" {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Height > out[j].Height })
	return out
}

func handleVideo(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		info, err := videoFor(store, id)
		if err != nil {
			log.Printf("extract %s: %v", id, err)
			httpErr(w, http.StatusBadGateway, "could not fetch video; try Retry")
			return
		}
		formats := playable(info)
		if len(formats) == 0 {
			httpErr(w, http.StatusUnprocessableEntity, "no combined audio+video stream available; try Retry")
			return
		}
		resp := videoResp{
			ID: id, Title: info.Title, Channel: info.Channel, Thumbnail: info.Thumbnail,
			UploadDate: info.UploadDate, Duration: info.Duration, ViewCount: info.ViewCount,
		}
		for _, f := range formats {
			resp.Formats = append(resp.Formats, formatResp{
				FormatID: f.FormatID, Ext: f.Ext, Width: f.Width, Height: f.Height,
				Vcodec: f.Vcodec, Acodec: f.Acodec, TBR: f.TBR,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}
