package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

const fixtureMaster = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio_aac",LANGUAGE="en",NAME="English - original",AUTOSELECT=YES,DEFAULT=YES,URI="https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/234.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio_aac",LANGUAGE="uk",NAME="Deutsch",URI="https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/uk.m3u8"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",LANGUAGE="en",NAME="English",URI="https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/en.vtt"
#EXT-X-STREAM-INF:BANDWIDTH=395075,CODECS="avc1.4D4015,mp4a.40.2",RESOLUTION=426x240,AUDIO="audio_aac"
https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/240.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=3801024,CODECS="avc1.4D4020,mp4a.40.2",RESOLUTION=1280x720,AUDIO="audio_aac"
https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/720.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=7206106,CODECS="avc1.64002A,mp4a.40.2",RESOLUTION=1920x1080,AUDIO="audio_aac"
https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/1080.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=352742,CODECS="vp09.00.20.08,mp4a.40.2",RESOLUTION=426x240,AUDIO="audio_aac"
https://manifest.googlevideo.com/api/manifest/hls_playlist/expire/9999999999/id/xx/vp9-240.m3u8
`

const fixtureVariant = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:5
#EXT-X-MAP:URI="https://s2.googlevideo.com/init.mp4?sq=0"
#EXTINF:4.03,
https://s2.googlevideo.com/seg-1.m4s?sq=1
#EXTINF:4.03,
https://s2.googlevideo.com/seg-2.m4s?sq=2
#EXT-X-ENDLIST
`

var gpTokRe = regexp.MustCompile(`/api/gp/([A-Za-z0-9_.\-]+)`)

func fakeResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func fakeGoogle(t *testing.T, masterStatus int) *int {
	t.Helper()
	old := googleFetch
	fetches := 0
	googleFetch = func(u, ua string) (*http.Response, error) {
		switch {
		case strings.Contains(u, "/master"):
			fetches++
			if fetches == 1 && masterStatus != 200 {
				return fakeResponse(masterStatus, ""), nil
			}
			return fakeResponse(200, fixtureMaster), nil
		case strings.Contains(u, "hls_playlist"):
			return fakeResponse(200, fixtureVariant), nil
		case strings.Contains(u, "init.mp4"):
			return fakeResponse(200, "init-bytes"), nil
		default:
			return fakeResponse(200, "segment-bytes"), nil
		}
	}
	t.Cleanup(func() { googleFetch = old })
	return &fetches
}

func hlsMetaFn(id string) (ytInfo, error) {
	return ytInfo{ID: id, Title: "hls video", Duration: 100, Formats: []ytFormat{
		{FormatID: "231", Ext: "mp4", Height: 480, Vcodec: "avc1.4D401F", Protocol: "m3u8_native",
			ManifestURL: "https://manifest.googlevideo.com/master?x=1", HTTPHeaders: map[string]string{"User-Agent": "UA/1"}},
		{FormatID: "311", Ext: "mp4", Height: 720, Vcodec: "avc1.4D4020", Protocol: "m3u8_native"},
		{FormatID: "312", Ext: "mp4", Height: 1080, Vcodec: "avc1.64002A", Protocol: "m3u8_native"},
		{FormatID: "234", Ext: "mp4", Height: 0, Acodec: "mp4a.40.2", Protocol: "m3u8_native"},
	}}, nil
}

func TestGPTokenRoundTrip(t *testing.T) {
	u := "https://manifest.googlevideo.com/api/manifest/hls_variant/expire/9/x"
	tok := gpToken(u, "UA/1", true)
	gu, ua, playlist, ok := gpOpen(tok)
	if !ok || gu != u || ua != "UA/1" || !playlist {
		t.Fatalf("round trip: %s %s %v %v", gu, ua, playlist, ok)
	}
	if _, _, _, ok := gpOpen(tok[:len(tok)-2] + "aa"); ok {
		t.Fatal("tampered signature accepted")
	}
	if _, _, _, ok := gpOpen(gpToken("https://evil.example.com/x", "UA", false)); ok {
		t.Fatal("non-googlevideo host accepted")
	}
	if _, _, _, ok := gpOpen(gpToken("http://manifest.googlevideo.com/x", "UA", false)); ok {
		t.Fatal("non-https URL accepted")
	}
}

func TestRewriteManifestFiltersAndRewrites(t *testing.T) {
	out := string(rewriteManifest(fixtureMaster, "UA/1", 720, false, true, ""))
	if strings.Contains(out, "1920x1080") {
		t.Error("1080 variant not filtered out at cap 720")
	}
	if !strings.Contains(out, "1280x720") {
		t.Error("720 variant missing")
	}
	if strings.Contains(out, "googlevideo.com/api") {
		t.Error("raw Google URL left in manifest")
	}
	if n := strings.Count(out, "/api/gp/"); n != 6 { // 3 kept playlists + 2 audio + 1 subtitle
		t.Errorf("proxy rewrites = %d, want 6:\n%s", n, out)
	}
	if !strings.Contains(out, `URI="/api/gp/`) {
		t.Error("EXT-X-MEDIA URI not rewritten")
	}
	ios := string(rewriteManifest(fixtureMaster, "UA/1", 0, true, true, ""))
	if strings.Contains(ios, "vp09") {
		t.Error("VP9 variant left for iPhone")
	}
	if !strings.Contains(ios, "1920x1080") {
		t.Error("avc1 1080 wrongly filtered for iPhone")
	}
	variant := string(rewriteManifest(fixtureVariant, "UA/1", 0, false, false, ""))
	if strings.Contains(variant, "googlevideo.com") {
		t.Error("segment URLs not rewritten")
	}
	if n := strings.Count(variant, "/api/gp/"); n != 3 { // init + 2 segments
		t.Errorf("variant rewrites = %d, want 3:\n%s", n, variant)
	}
}

func TestRewriteManifestAudioLang(t *testing.T) {
	uk := string(rewriteManifest(fixtureMaster, "UA/1", 0, false, true, "uk"))
	if n := strings.Count(uk, "TYPE=AUDIO"); n != 1 {
		t.Errorf("audio renditions kept = %d, want 1:\n%s", n, uk)
	}
	if !strings.Contains(uk, `LANGUAGE="uk"`) {
		t.Error("wanted audio rendition dropped:\n" + uk)
	}
	if !strings.Contains(uk, "TYPE=SUBTITLES") {
		t.Error("subtitles must not be touched by the audio filter")
	}
	if n := strings.Count(uk, "#EXT-X-STREAM-INF"); n != 4 {
		t.Errorf("video variants changed by the audio filter: %d, want 4", n)
	}
	zz := string(rewriteManifest(fixtureMaster, "UA/1", 0, false, true, "zz"))
	if n := strings.Count(zz, "TYPE=AUDIO"); n != 2 {
		t.Errorf("unmatched alang filtered audio anyway: %d, want 2", n)
	}
}

func TestExpireFromManifest(t *testing.T) {
	if got := expireFromManifest("https://manifest.googlevideo.com/api/manifest/hls_variant/expire/1797962924/ei/x"); got != 1797962924 {
		t.Fatalf("expire = %d", got)
	}
	if got := expireFromManifest("https://manifest.googlevideo.com/nope"); got != 0 {
		t.Fatalf("expire = %d, want 0", got)
	}
}

func TestHlsModeStreamsWithoutDownloading(t *testing.T) {
	store := newTestStore(t)
	calls := setupFake(t, []byte("payload"), nil, testID)
	fakeGoogle(t, 200)
	metaFn = hlsMetaFn

	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		return w
	}

	w := get("/api/videos/" + testID)
	if w.Code != 200 {
		t.Fatalf("video: %d %s", w.Code, w.Body.String())
	}
	var vr videoResp
	if err := json.Unmarshal(w.Body.Bytes(), &vr); err != nil {
		t.Fatal(err)
	}
	if vr.HLS != "/api/hls/"+testID {
		t.Fatalf("hls field = %q", vr.HLS)
	}
	if len(vr.Qualities) != 3 {
		t.Fatalf("qualities = %v, want all three tiers", vr.Qualities)
	}
	if *calls != 0 {
		t.Fatalf("HLS mode downloaded mp4 (%d calls) — streaming must not download", *calls)
	}

	w = get("/api/hls/" + testID + "?quality=720")
	if w.Code != 200 {
		t.Fatalf("master: %d %s", w.Code, w.Body.String())
	}
	master := w.Body.String()
	if !strings.Contains(master, "RESOLUTION=1280x720") || strings.Contains(master, "1920x1080") {
		t.Fatalf("master cap filter wrong:\n%s", master)
	}
	tokens := gpTokRe.FindAllStringSubmatch(master, -1)
	if len(tokens) != 6 { // 3 kept playlists + 2 audio + 1 subtitle
		t.Fatalf("master tokens = %d, want 6", len(tokens))
	}

	w = get("/api/gp/" + tokens[0][1]) // first child: audio playlist -> fixtureVariant rewritten
	if w.Code != 200 {
		t.Fatalf("child playlist: %d %s", w.Code, w.Body.String())
	}
	child := w.Body.String()
	if strings.Contains(child, "googlevideo.com") || !strings.Contains(child, "/api/gp/") {
		t.Fatalf("child not rewritten:\n%s", child)
	}
	segs := gpTokRe.FindAllStringSubmatch(child, -1)
	if len(segs) != 3 {
		t.Fatalf("child tokens = %d, want 3", len(segs))
	}
	if w = get("/api/gp/" + segs[0][1]); w.Code != 200 || w.Body.String() != "init-bytes" {
		t.Fatalf("init: %d %q", w.Code, w.Body.String())
	}
	if w = get("/api/gp/" + segs[1][1]); w.Code != 200 || w.Body.String() != "segment-bytes" {
		t.Fatalf("segment: %d %q", w.Code, w.Body.String())
	}

	w = get("/api/gp/MQpVQS8xCmh0dHBzOi8vZXZpbC5leGFtcGxlLmNvbQ.e1e1e1e1e1e1e1e1")
	if w.Code != 403 {
		t.Fatalf("forged token: %d", w.Code)
	}
	if *calls != 0 {
		t.Fatalf("mp4 downloads = %d, want 0", *calls)
	}
}

func TestHlsExpiredManifestReExtractsOnce(t *testing.T) {
	store := newTestStore(t)
	setupFake(t, []byte("payload"), nil, testID)
	fetches := fakeGoogle(t, 403)
	metaFn = hlsMetaFn

	if err := store.putHls(testID, "https://manifest.googlevideo.com/master?x=1", "UA/1", 1); err != nil { // expired row
		t.Fatal(err)
	}
	if err := store.putVideo(testID, mustJSON(testID, "hls"), ""); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodGet, "/api/hls/"+testID, nil)
	w := httptest.NewRecorder()
	newMux(store).ServeHTTP(w, r)
	if w.Code != 200 || *fetches != 2 {
		t.Fatalf("status %d fetches %d, want 403 -> re-extract -> 200", w.Code, *fetches)
	}
}
