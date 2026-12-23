package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HLS streaming mode: yt-dlp -j returns metadata + Google's master manifest URL;
// the browser fetches manifests and segments through our same-origin signed proxy.
// Nothing is downloaded whole — the server only pipes Google's chunks, in 32 KB reads.

var gpKey = func() []byte {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}()

var metaFn = ytMeta // swapped in tests

// ytMeta runs yt-dlp with -j (metadata only, no media download).
func ytMeta(id string) (ytInfo, error) {
	var info ytInfo
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp",
		"--no-playlist", "--no-warnings", "-j",
		"https://www.youtube.com/watch?v="+id,
	)
	out, err := cmd.Output()
	if err != nil {
		msg := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if msg == "" {
			msg = err.Error()
		}
		return info, fmt.Errorf("yt-dlp meta failed: %s", msg)
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return info, fmt.Errorf("parse yt-dlp metadata: %w", err)
	}
	if info.ID == "" {
		info.ID = id
	}
	return info, nil
}

// pickHls returns the master manifest URL + User-Agent (every avc1 HLS variant of a
// video shares the same hls_variant master), or "" when the ladder has no HLS.
func pickHls(info ytInfo) (string, string) {
	for k := range info.Formats {
		f := &info.Formats[k]
		if !strings.HasPrefix(f.Protocol, "m3u8") || f.ManifestURL == "" || !strings.HasPrefix(f.Vcodec, "avc1") {
			continue
		}
		ua := f.HTTPHeaders["User-Agent"]
		if ua == "" {
			for _, g := range info.Formats {
				if v := g.HTTPHeaders["User-Agent"]; v != "" {
					ua = v
					break
				}
			}
		}
		if ua == "" {
			ua = "Mozilla/5.0"
		}
		return f.ManifestURL, ua
	}
	return "", ""
}

// ensureHls makes sure we have a fresh (unexpired) manifest URL + metadata row for id,
// without downloading any media. manifest=="" means streaming is unavailable and the
// caller should fall back to the whole-file mp4 mode.
func ensureHls(store *Store, id string) (ytInfo, string, error) {
	if manifest, _, expire, ok := store.hlsRow(id); ok && expire > time.Now().Unix()+60 {
		if info, ok := store.videoMeta(id); ok {
			return info, manifest, nil
		}
	}
	ytdlpMu.Lock()
	defer ytdlpMu.Unlock()
	if manifest, _, expire, ok := store.hlsRow(id); ok && expire > time.Now().Unix()+60 {
		if info, ok := store.videoMeta(id); ok {
			return info, manifest, nil
		}
	}
	info, err := metaFn(id)
	if err != nil {
		return info, "", err
	}
	manifest, ua := pickHls(info)
	meta, err := json.Marshal(&info)
	if err != nil {
		return info, "", err
	}
	_, oldPath, had := store.cachedVideo(id) // keep any already-downloaded file
	if !had {
		oldPath = ""
	}
	if err := store.putVideo(id, meta, oldPath); err != nil {
		return info, "", err
	}
	if manifest == "" {
		if err := store.deleteHls(id); err != nil {
			return info, "", err
		}
	} else if err := store.putHls(id, manifest, ua, expireFromManifest(manifest)); err != nil {
		return info, "", err
	}
	return info, manifest, nil
}

var expireRe = regexp.MustCompile(`/expire/(\d+)`)

func expireFromManifest(u string) int64 {
	m := expireRe.FindStringSubmatch(u)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n
}

func isIOSUA(ua string) bool {
	return strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad")
}

// --- signed same-origin proxy -------------------------------------------------
// Google's manifest/segment URLs are IP-bound and expire; the browser must not use
// them directly. gpToken wraps each URL we discovered during extraction so only
// those exact URLs (googlevideo hosts only) can be proxied, with yt-dlp's headers.

func gpToken(u, ua string, playlist bool) string {
	flag := "0"
	if playlist {
		flag = "1"
	}
	payload := flag + "\n" + ua + "\n" + u
	mac := hmac.New(sha256.New, gpKey)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + hex.EncodeToString(mac.Sum(nil)[:12])
}

func gpAllowedHost(u string) bool {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Scheme != "https" {
		return false
	}
	h := strings.ToLower(parsed.Hostname())
	return h == "googlevideo.com" || strings.HasSuffix(h, ".googlevideo.com")
}

func gpOpen(tok string) (u, ua string, playlist, ok bool) {
	i := strings.LastIndexByte(tok, '.')
	if i < 1 {
		return "", "", false, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(tok[:i])
	if err != nil {
		return "", "", false, false
	}
	want, err := hex.DecodeString(tok[i+1:])
	if err != nil {
		return "", "", false, false
	}
	mac := hmac.New(sha256.New, gpKey)
	mac.Write(payload)
	if !hmac.Equal(want, mac.Sum(nil)[:12]) {
		return "", "", false, false
	}
	parts := strings.SplitN(string(payload), "\n", 3)
	if len(parts) != 3 || (parts[0] != "0" && parts[0] != "1") {
		return "", "", false, false
	}
	u = parts[2]
	if !gpAllowedHost(u) {
		return "", "", false, false
	}
	return u, parts[1], parts[0] == "1", true
}

var googleClient = &http.Client{Timeout: 60 * time.Second}

var googleFetch = func(u, ua string) (*http.Response, error) { // swapped in tests
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	return googleClient.Do(req)
}

var uriRe = regexp.MustCompile(`URI="([^"]+)"`)
var resRe = regexp.MustCompile(`RESOLUTION=(\d+)x(\d+)`)
var codecsRe = regexp.MustCompile(`CODECS="([^"]+)"`)
var langRe = regexp.MustCompile(`LANGUAGE="([^"]+)"`)
var alangRe = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z]{2,4})?$`)

// audioLangIs matches an EXT-X-MEDIA AUDIO line's LANGUAGE to the wanted code,
// mirroring the client's langMatches (plain code covers en vs en-US).
func audioLangIs(line, want string) bool {
	m := langRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	lang, w := strings.ToLower(m[1]), strings.ToLower(want)
	return lang == w || strings.HasPrefix(lang, w+"-") || strings.HasPrefix(w, lang)
}

// rewriteManifest rewrites a master or variant m3u8 to same-origin proxy URLs.
// maxH>0 caps variant heights; avc1Only drops vp09/av01 video variants (iOS cannot
// play them in HLS). childrenArePlaylists marks URI targets as child m3u8s.
func rewriteManifest(text, ua string, maxH int, avc1Only, childrenArePlaylists bool, alang string) []byte {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	// Native players (iOS) cannot switch audio tracks from JS, so the dub
	// language is baked into the served master. Only when the video actually
	// has that language — otherwise keep everything and let the player default.
	keepLang := false
	if alang != "" {
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "TYPE=AUDIO") && audioLangIs(l, alang) {
				keepLang = true
				break
			}
		}
	}
	if maxH > 0 { // never filter the ladder empty: if every variant is above the cap, keep the smallest
		minH := 0
		for _, m := range resRe.FindAllStringSubmatch(text, -1) {
			if h, _ := strconv.Atoi(m[2]); minH == 0 || h < minH {
				minH = h
			}
		}
		if minH > maxH {
			maxH = minH
		}
	}
	var out []string
	skipURL := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if keepLang && strings.HasPrefix(t, "#EXT-X-MEDIA") && strings.Contains(t, "TYPE=AUDIO") && !audioLangIs(t, alang) {
			continue
		}
		switch {
		case strings.HasPrefix(t, "#EXT-X-STREAM-INF:"):
			keep := true
			if m := resRe.FindStringSubmatch(t); m != nil && maxH > 0 {
				if h, _ := strconv.Atoi(m[2]); h > maxH {
					keep = false
				}
			}
			if avc1Only {
				if m := codecsRe.FindStringSubmatch(t); m != nil {
					first := strings.SplitN(m[1], ",", 2)[0]
					if strings.HasPrefix(first, "vp09") || strings.HasPrefix(first, "av01") {
						keep = false
					}
				}
			}
			skipURL = !keep
			if keep {
				out = append(out, t)
			}
		case strings.HasPrefix(t, "#"):
			if m := uriRe.FindStringSubmatch(t); m != nil {
				t = strings.Replace(t, m[1], "/api/gp/"+gpToken(m[1], ua, childrenArePlaylists), 1)
			}
			out = append(out, t)
		case t != "":
			if skipURL {
				skipURL = false
				continue
			}
			out = append(out, "/api/gp/"+gpToken(t, ua, childrenArePlaylists))
		default:
			out = append(out, "")
		}
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

// hlsMaster fetches Google's master manifest and rewrites it; re-extracts once when
// Google says the stored manifest expired.
func hlsMaster(store *Store, id string, maxH int, avc1Only bool, alang string) ([]byte, error) {
	body, ua, status, err := fetchMasterManifest(store, id)
	if status == http.StatusForbidden || status == http.StatusGone {
		if err := store.deleteHls(id); err != nil {
			return nil, err
		}
		body, ua, status, err = fetchMasterManifest(store, id)
	}
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("manifest status %d", status)
	}
	return rewriteManifest(string(body), ua, maxH, avc1Only, true, alang), nil
}

func fetchMasterManifest(store *Store, id string) (string, string, int, error) {
	_, manifest, err := ensureHls(store, id)
	if err != nil {
		return "", "", 0, err
	}
	if manifest == "" {
		return "", "", 0, fmt.Errorf("no HLS manifest for %s", id)
	}
	_, ua, _, _ := store.hlsRow(id)
	resp, err := googleFetch(manifest, ua)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return string(body), ua, resp.StatusCode, err
}

func handleHls(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validVideoID(id) {
			httpErr(w, http.StatusBadRequest, "invalid video id")
			return
		}
		maxH, okQ := qualityFrom(r)
		if !okQ {
			httpErr(w, http.StatusBadRequest, "invalid quality")
			return
		}
		alang := r.URL.Query().Get("alang")
		if alang != "" && !alangRe.MatchString(alang) {
			alang = ""
		}
		body, err := hlsMaster(store, id, maxH, isIOSUA(r.UserAgent()), alang)
		if err != nil {
			log.Printf("hls %s: %v", id, err)
			httpErr(w, http.StatusBadGateway, "could not load stream; try Retry")
			return
		}
		w.Header().Set("Content-Type", "application/x-mpegURL")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(body)
	}
}

// handleGP proxies one tokenized Google URL: child playlists get rewritten,
// segments are piped in small buffers.
func handleGP() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ua, playlist, ok := gpOpen(r.PathValue("token"))
		if !ok {
			httpErr(w, http.StatusForbidden, "bad proxy token")
			return
		}
		resp, err := googleFetch(u, ua)
		if err != nil {
			log.Printf("proxy fetch: %v", err)
			httpErr(w, http.StatusBadGateway, "upstream unreachable")
			return
		}
		defer resp.Body.Close()
		switch {
		case playlist:
			body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
			if err != nil {
				httpErr(w, http.StatusBadGateway, "upstream read failed")
				return
			}
			if resp.StatusCode != http.StatusOK {
				httpErr(w, http.StatusBadGateway, "stream expired")
				return
			}
			w.Header().Set("Content-Type", "application/x-mpegURL")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(rewriteManifest(string(body), ua, 0, false, false, ""))
		case resp.StatusCode == http.StatusOK:
			w.Header().Set("Content-Type", "video/iso.segment")
			w.Header().Set("Cache-Control", "no-store")
			buf := make([]byte, 32*1024)
			io.CopyBuffer(w, resp.Body, buf)
		default:
			log.Printf("proxy status %d for %s", resp.StatusCode, redactURL(u))
			httpErr(w, http.StatusBadGateway, "stream expired")
		}
	}
}

func redactURL(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Host + p.Path
	}
	return "?"
}
