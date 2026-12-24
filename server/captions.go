package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxCaptionBytes = 2 << 20 // 2 MiB; captions are text, not media.

// ytCaptionTrack is the subset of a yt-dlp subtitle variant needed for delivery.
// The URL stays server-side; clients receive only a stable track ID and label.
type ytCaptionTrack struct {
	Lang string `json:"lang"`
	Name string `json:"name"`
	Ext  string `json:"ext"`
	URL  string `json:"url"`
}

// ytCaptionTracks tolerates malformed subtitle metadata without invalidating the
// rest of a cached video row, as ytChapters does for chapter metadata.
type ytCaptionTracks map[string][]ytCaptionTrack

func (t *ytCaptionTracks) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		*t = nil
		return nil
	}
	out := make(ytCaptionTracks)
	for lang, rawLang := range raw {
		var entries []json.RawMessage
		if err := json.Unmarshal(rawLang, &entries); err != nil {
			continue
		}
		for _, entry := range entries {
			var track ytCaptionTrack
			if err := json.Unmarshal(entry, &track); err != nil {
				continue
			}
			if track.Lang == "" {
				track.Lang = lang
			}
			if track.Lang == "" {
				continue
			}
			out[lang] = append(out[lang], track)
		}
	}
	*t = out
	return nil
}

type captionTrack struct {
	ID        string `json:"id"`
	Lang      string `json:"lang"`
	Name      string `json:"name"`
	Automatic bool   `json:"automatic"`
	Ext       string `json:"-"`
	URL       string `json:"-"`
}

// captionTracks returns at most one track per language. SRT is preferred over
// direct VTT because some yt-dlp VTT URLs are actually HLS manifests; manual
// tracks win ties. Unsupported formats are not advertised to the client.
func captionTracks(info ytInfo) []captionTrack {
	byLang := make(map[string][]captionTrack)
	groups := []struct {
		automatic bool
		tracks    ytCaptionTracks
	}{
		{automatic: false, tracks: info.Subtitles},
		{automatic: true, tracks: info.AutomaticCaptions},
	}
	for _, group := range groups {
		for lang, variants := range group.tracks {
			if lang == "" {
				continue
			}
			for _, variant := range variants {
				ext := strings.ToLower(variant.Ext)
				if (ext != "srt" && ext != "vtt") || variant.URL == "" {
					continue
				}
				name := variant.Name
				if name == "" {
					name = lang
				}
				id := "manual:" + lang
				if group.automatic {
					id = "auto:" + lang
				}
				byLang[lang] = append(byLang[lang], captionTrack{
					ID: id, Lang: lang, Name: name, Automatic: group.automatic, Ext: ext, URL: variant.URL,
				})
			}
		}
	}
	langs := make([]string, 0, len(byLang))
	for lang := range byLang {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	out := make([]captionTrack, 0, len(langs))
	for _, lang := range langs {
		candidates := byLang[lang]
		sort.SliceStable(candidates, func(i, j int) bool {
			ri, rj := captionRank(candidates[i]), captionRank(candidates[j])
			if ri != rj {
				return ri < rj
			}
			return candidates[i].ID < candidates[j].ID
		})
		out = append(out, candidates[0])
	}
	return out
}

func captionRank(track captionTrack) int {
	rank := 0
	if track.Ext == "vtt" {
		rank += 2
	}
	if track.Automatic {
		rank++
	}
	return rank
}

func findCaptionTrack(info ytInfo, id string) (captionTrack, bool) {
	for _, track := range captionTracks(info) {
		if track.ID == id {
			return track, true
		}
	}
	return captionTrack{}, false
}

// validCaptionURL permits only the YouTube timedtext host, not arbitrary URLs
// or a redirect to a googlevideo media manifest.
func validCaptionURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	if !strings.EqualFold(u.Hostname(), "www.youtube.com") {
		return false
	}
	return u.Port() == "" || u.Port() == "443"
}

var captionHTTPClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: captionRedirect,
}

func captionRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("too many caption redirects")
	}
	if !validCaptionURL(req.URL.String()) {
		return errors.New("caption redirect host not allowed")
	}
	return nil
}

var captionFetch = func(raw string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Accept", "text/vtt, text/plain, application/x-subrip, */*")
	return captionHTTPClient.Do(req)
}

var srtTimeRe = regexp.MustCompile(`^(\d+):([0-5]\d):([0-5]\d),(\d{3})$`)

func srtTimestamp(value string) (string, bool) {
	m := srtTimeRe.FindStringSubmatch(value)
	if m == nil {
		return "", false
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	ms, _ := strconv.Atoi(m[4])
	return fmt.Sprintf("%02d:%02d:%02d.%03d", h, min, sec, ms), true
}

func srtCueTiming(line string) (string, string, bool) {
	if strings.Count(line, "-->") != 1 {
		return "", "", false
	}
	parts := strings.SplitN(line, "-->", 2)
	left, right := strings.Fields(parts[0]), strings.Fields(parts[1])
	if len(left) != 1 || len(right) == 0 {
		return "", "", false
	}
	start, ok := srtTimestamp(left[0])
	if !ok {
		return "", "", false
	}
	end, ok := srtTimestamp(right[0])
	if !ok {
		return "", "", false
	}
	return start, end, true
}

// srtToWebVTT converts the small, standard SRT subset emitted by YouTube. Bad
// blocks are skipped; a body with no usable cues is rejected instead of served
// as a broken native text track.
func srtToWebVTT(body []byte) ([]byte, error) {
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	cues := 0
	for i := 0; i < len(lines); {
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			break
		}
		// SRT cue numbers are optional identifiers, not caption text.
		if i+1 < len(lines) && strings.Contains(lines[i+1], "-->") {
			if _, err := strconv.Atoi(strings.TrimSpace(lines[i])); err == nil {
				i++
			}
		}
		if i >= len(lines) {
			break
		}
		start, end, ok := srtCueTiming(lines[i])
		if !ok {
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
				i++
			}
			continue
		}
		i++
		var cue []string
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			cue = append(cue, lines[i])
			i++
		}
		if len(cue) == 0 {
			continue
		}
		out.WriteString(start + " --> " + end + "\n")
		for _, line := range cue {
			out.WriteString(line)
			out.WriteByte('\n')
		}
		out.WriteByte('\n')
		cues++
	}
	if cues == 0 {
		return nil, errors.New("no valid SRT cues")
	}
	return []byte(out.String()), nil
}

func validWebVTT(body []byte) bool {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	if !bytes.HasPrefix(body, []byte("WEBVTT")) {
		return false
	}
	if len(body) == len("WEBVTT") {
		return true
	}
	switch body[len("WEBVTT")] {
	case '\n', '\r', ' ', '\t':
		return true
	default:
		return false
	}
}

func handleCaptions(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		info, ok := store.videoMeta(id)
		if !ok {
			httpErr(w, http.StatusNotFound, "caption metadata unavailable")
			return
		}
		trackID := r.URL.Query().Get("track")
		if trackID == "" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"tracks": captionTracks(info)})
			return
		}
		track, ok := findCaptionTrack(info, trackID)
		if !ok {
			httpErr(w, http.StatusNotFound, "caption track unavailable")
			return
		}
		if !validCaptionURL(track.URL) {
			httpErr(w, http.StatusBadGateway, "caption unavailable")
			return
		}
		resp, err := captionFetch(track.URL)
		if err != nil || resp == nil || resp.Body == nil {
			httpErr(w, http.StatusBadGateway, "caption unavailable")
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			httpErr(w, http.StatusBadGateway, "caption unavailable")
			return
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxCaptionBytes+1))
		if err != nil || len(body) > maxCaptionBytes {
			httpErr(w, http.StatusBadGateway, "caption unavailable")
			return
		}
		if track.Ext == "srt" {
			body, err = srtToWebVTT(body)
		} else {
			body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
			if !validWebVTT(body) {
				err = errors.New("caption response is not WebVTT")
			}
		}
		if err != nil {
			httpErr(w, http.StatusBadGateway, "caption unavailable")
			return
		}
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	}
}
